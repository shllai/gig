package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sahil87/shll/src/telemetry"
	"github.com/sahil87/shll/src/telemetry/telemetrytest"
)

// The toolkit's usage telemetry, through gig's own wiring. gig records a use
// only where it launches an agent (start, run, the gig <role> shorthand) and
// never where it answers a question (Constitution III). gig itself makes no
// request: it writes the use to a local file and starts `shll telemetry
// flush`, which sends it.
//
// Two rigs cover that. The helper tests run gig in a child copy of the test
// binary under telemetrytest, where the upload runs inside the child and a
// local collector counts the pings. The child's endpoint and temporary HOME
// stay in place for its whole life, including if an upload outlives gig's
// wait. The built-binary tests run the real binary with a fake shll on PATH
// and check what it records, what it starts and that it opens no connection.

const (
	// releaseBuild is stamped the way release.yml stamps a tag; the sender
	// reports it without the leading v.
	releaseBuild   = "v1.2.3"
	releaseVersion = "1.2.3"

	// silentCollectorLimit bounds a launch whose telemetry stalls: a file
	// read that never returns, or in the helper rig a collector that never
	// answers. It leaves room for process startup and scheduling around the
	// 300 ms limit and is shorter than the uploader's 5 s request timeout.
	silentCollectorLimit = 3 * time.Second

	// uploaderStartLimit is how long a test waits for the detached uploader
	// gig started to record that it ran.
	uploaderStartLimit = 5 * time.Second
)

// collector is a local stand-in for the telemetry endpoint. It counts and
// never prints what it receives.
type collector struct {
	server *httptest.Server
	pings  atomic.Int64  // requests answered 204
	conns  atomic.Int64  // connections opened, whatever was sent on them
	silent chan struct{} // non-nil: requests get no answer until it is closed

	mu   sync.Mutex
	from []string // "<tool> <version>" of each ping
}

func newCollector(t *testing.T, silent bool) *collector {
	t.Helper()
	c := &collector{}
	c.server = httptest.NewUnstartedServer(http.HandlerFunc(c.serve))
	c.server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			c.conns.Add(1)
		}
	}
	t.Cleanup(c.server.Close)
	if silent {
		c.silent = make(chan struct{})
		t.Cleanup(func() { close(c.silent) }) // before Close, which waits for handlers
	}
	c.server.Start()
	return c
}

func (c *collector) serve(w http.ResponseWriter, r *http.Request) {
	if c.silent != nil {
		select {
		case <-c.silent:
		case <-r.Context().Done():
		}
		return
	}
	var ping struct{ Tool, Version string }
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &ping)
	c.mu.Lock()
	c.from = append(c.from, ping.Tool+" "+ping.Version)
	c.mu.Unlock()
	c.pings.Add(1)
	w.WriteHeader(http.StatusNoContent)
}

// wantPings checks how many pings arrived so far and that each is gig's.
func (c *collector) wantPings(t *testing.T, want int64, when string) {
	t.Helper()
	if got := c.pings.Load(); got != want {
		t.Fatalf("%s: %d pings, want %d", when, got, want)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, from := range c.from {
		if from != "gig "+releaseVersion {
			t.Errorf("%s: a ping came from %q, want %q", when, from, "gig "+releaseVersion)
		}
	}
}

// wantUntouched checks that nothing reached the collector and that no use, no
// attempt and no install ID were written under home.
func (c *collector) wantUntouched(t *testing.T, home, when string) {
	t.Helper()
	if conns := c.conns.Load(); conns != 0 {
		t.Errorf("%s: %d connections to the collector, want none", when, conns)
	}
	wantNoTelemetryFiles(t, home, when)
}

func wantNoTelemetryFiles(t *testing.T, home, when string) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(home, ".config", "shll", "telemetry.json"),
		filepath.Join(home, ".local", "state", "shll", "telemetry", "gig.json"),
	} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s: %s exists, want no use recorded and no attempt made", when, path)
		}
	}
}

// runTelemetryAgent checks the agent's output and exit code from `gig run`.
func runTelemetryAgent(t *testing.T, f *fakeEnv, c *collector, o telemetryHelperOptions) {
	t.Helper()
	r := startTelemetryHelper(t, f, c, o, "run", "fast", "summarise").wait()
	if r.exit != 0 || r.stdout != "out" || r.stderr != "err" {
		t.Fatalf("gig run fast = %+v, want the agent's own output and exit 0", r)
	}
	if !f.ran() {
		t.Fatal("gig run fast did not run the agent")
	}
}

// A release build pings once on the first run of a UTC day: the second run
// that day sends nothing, and the next day's first run sends again.
func TestTelemetry_RunPingsOncePerDay(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	c := newCollector(t, false)
	o := telemetryHelperOptions{now: time.Now().UTC(), build: releaseBuild}
	runTelemetryAgent(t, f, c, o)
	c.wantPings(t, 1, "first run of the day")
	runTelemetryAgent(t, f, c, o)
	c.wantPings(t, 1, "second run the same day")
	o.now = o.now.Add(24 * time.Hour)
	runTelemetryAgent(t, f, c, o)
	c.wantPings(t, 2, "first run of the next day")
	runTelemetryAgent(t, f, c, o)
	c.wantPings(t, 2, "second run of the next day")
}

// DO_NOT_TRACK=1 turns the ping off for a build that would otherwise send.
func TestTelemetry_DoNotTrackSendsNothing(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	c := newCollector(t, false)
	o := telemetryHelperOptions{now: time.Now().UTC(), build: releaseBuild, doNotTrack: true}
	runTelemetryAgent(t, f, c, o)
	c.wantUntouched(t, f.home, "run with DO_NOT_TRACK=1")
}

// A build whose version is not x.y.z never sends: an unstamped build, and
// what `git describe` gives a commit after a tag.
func TestTelemetry_DevelopmentBuildSendsNothing(t *testing.T) {
	for _, build := range []string{"dev", "v0.2.0-7-g367c086", ""} {
		t.Run(build, func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			c := newCollector(t, false)
			o := telemetryHelperOptions{now: time.Now().UTC(), build: build}
			runTelemetryAgent(t, f, c, o)
			c.wantUntouched(t, f.home, "run on build "+strconv.Quote(build))
		})
	}
}

// questionCommands are the commands that answer a question. None of them is a
// use.
var questionCommands = [][]string{
	{"who"},
	{"who", "fast"},
	{"who", "worker", "--json"},
	{"who", "--all"},
	{}, // bare gig off a terminal prints the roster
	{"clis"},
	{"clis", "show", "claude"},
	{"auth", "status"},
	{"auth", "status", "--json"},
	{"quota"},
	{"quota", "--json"},
	{"models", "--cached"},
	{"skills", "dirs"},
	{"preset", "ls"},
	{"preset", "show", "claude"},
	{"role", "ls"},
	{"role", "add", "triage", "--by", "fab"},
	{"alias", "ls"},
	{"hook", "ls"},
	{"hook", "add", "here", "--", "true"},
	{"chat", "ls"},
	{"chat", "export", "ls"},
	{"events", "ls"},
	{"doctor"},
	{"skill"},
	{"help-dump"},
	{"--version"},
	{"start", "--help"},
	{"run", "--help"},
}

// failedLaunches fail before the agent starts, so they are not a use either.
var failedLaunches = [][]string{
	{"run", "fast", "summarise", "--preset", "no-such-preset"},
	{"start", "fast", "--cli", "codex"}, // codex is not on PATH
	{"switch", "claude:" + claudeID, "--cli", "codex"},
}

// Constitution III: the commands that answer a question never record a use
// and never open a connection, on a release build with a ping due. The run at
// the end shows the rig would have sent.
func TestTelemetry_QuestionsNeverPing(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	c := newCollector(t, false)
	o := telemetryHelperOptions{now: time.Now().UTC(), build: releaseBuild}
	for _, args := range questionCommands {
		name := "gig " + strings.Join(args, " ")
		if r := startTelemetryHelper(t, f, c, o, args...).wait(); r.exit == 2 {
			t.Errorf("%s: usage error %q, want the command to run", name, r.stderr)
		}
		c.wantUntouched(t, f.home, name)
	}
	// A launch that fails before the agent starts is not a use either.
	for _, args := range failedLaunches {
		name := "gig " + strings.Join(args, " ")
		if r := startTelemetryHelper(t, f, c, o, args...).wait(); r.exit != 1 {
			t.Errorf("%s: exit %d, stderr %q, want a launch failure (exit 1)", name, r.exit, r.stderr)
		}
		f.wantNotRun()
		c.wantUntouched(t, f.home, name)
	}
	runTelemetryAgent(t, f, c, o)
	c.wantPings(t, 1, "the first launch after the questions")
}

const (
	helperEndpointEnv   = "GIG_TELEMETRY_HELPER_ENDPOINT"
	helperHomeEnv       = "GIG_TELEMETRY_HELPER_HOME"
	helperNowEnv        = "GIG_TELEMETRY_HELPER_NOW"
	helperBuildEnv      = "GIG_TELEMETRY_HELPER_BUILD"
	helperDoNotTrackEnv = "GIG_TELEMETRY_HELPER_DO_NOT_TRACK"
)

// TestTelemetryHelper runs gig in the child with the arguments after "--"
// and the telemetry settings supplied by the parent. Under telemetrytest the
// upload runs in this process, so the child starts no shll.
func TestTelemetryHelper(t *testing.T) {
	endpoint := os.Getenv(helperEndpointEnv)
	if endpoint == "" {
		t.Skip("runs only as the child process of the telemetry tests")
	}
	now, err := time.Parse(time.RFC3339Nano, os.Getenv(helperNowEnv))
	if err != nil {
		t.Fatal(err)
	}
	telemetrytest.SetNow(t, func() time.Time { return now })
	telemetrytest.Isolate(t, endpoint)
	// One home for every run of a test, so the day's marker carries over.
	t.Setenv("HOME", os.Getenv(helperHomeEnv))
	if os.Getenv(helperDoNotTrackEnv) == "true" {
		t.Setenv("DO_NOT_TRACK", "1")
	}
	if err := telemetry.MarkNoticeShown(now.Add(-2 * telemetry.NoticeGrace)); err != nil {
		t.Fatal(err)
	}
	version = os.Getenv(helperBuildEnv)
	os.Args = append([]string{os.Args[0]}, flag.Args()...)
	// Keep isolation in force until exit, even if gig panics. An upload can
	// still be running when gig stops waiting, so skip the testing cleanups.
	go func() {
		main()
		os.Exit(0)
	}()
	select {}
}

type telemetryHelperOptions struct {
	now        time.Time
	build      string
	doNotTrack bool
	agentExit  int
}

// startTelemetryHelper starts gig in the helper process against c.
func startTelemetryHelper(t *testing.T, f *fakeEnv, c *collector, o telemetryHelperOptions, args ...string) *proc {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"argv", "pid"} {
		if err := os.RemoveAll(filepath.Join(f.rec, file)); err != nil {
			t.Fatal(err)
		}
	}
	child := f.opts(
		helperEndpointEnv+"="+c.server.URL,
		helperHomeEnv+"="+f.home,
		helperNowEnv+"="+o.now.Format(time.RFC3339Nano),
		helperBuildEnv+"="+o.build,
		helperDoNotTrackEnv+"="+strconv.FormatBool(o.doNotTrack),
		"GIG_FAKE_EXIT="+strconv.Itoa(o.agentExit),
		"GODEBUG="+os.Getenv("GODEBUG"),
		"PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin",
		"TMPDIR="+t.TempDir(), // the helper's own temporary home, removed with this test
	)
	return startBinaryEnv(t, child, self, append([]string{"-test.run=^TestTelemetryHelper$", "--"}, args...)...)
}

// start, the gig <role> shorthand and an alias all ping once before the agent
// replaces gig, and not again that day. The agent keeps gig's PID.
func TestTelemetry_StartPingsOnceThenHandsOver(t *testing.T) {
	for _, args := range [][]string{{"start", "fast"}, {"fast"}, {"quick"}, {"start"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			c := newCollector(t, false)
			o := telemetryHelperOptions{now: time.Now().UTC(), build: releaseBuild}
			for _, when := range []string{"first start of the day", "second start the same day"} {
				p := startTelemetryHelper(t, f, c, o, args...)
				pid := p.pid()
				if r := p.wait(); r.exit != 0 {
					t.Fatalf("%s: exit %d, stderr %q", when, r.exit, r.stderr)
				}
				if got := strings.TrimSpace(f.read("pid")); got != strconv.Itoa(pid) {
					t.Errorf("%s: agent pid = %s, want gig's own %d (an exec, not a child)", when, got, pid)
				}
				c.wantPings(t, 1, when)
			}
		})
	}
}

// Constitution III: the limit on gig's wait holds. A released gig makes no
// request, so this needs the helper rig, where the upload runs inside gig's
// process: a collector that accepts the connection and never answers cannot
// stop the agent from starting, or hold it past the limit.
func TestTelemetry_StartIsNotHeldByASilentCollector(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	c := newCollector(t, true)
	began := time.Now()
	o := telemetryHelperOptions{now: began.UTC(), build: releaseBuild}
	p := startTelemetryHelper(t, f, c, o, "start", "fast")
	pid := p.pid()
	r := p.wait()
	elapsed := time.Since(began)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := strings.TrimSpace(f.read("pid")); got != strconv.Itoa(pid) {
		t.Errorf("agent pid = %s, want gig's own %d", got, pid)
	}
	if c.conns.Load() == 0 {
		t.Error("the collector saw no connection, so the test did not exercise a silent collector")
	}
	if elapsed > silentCollectorLimit {
		t.Errorf("start took %v against a silent collector, want under %v", elapsed, silentCollectorLimit)
	}
}

// Constitution III: a read of the telemetry state that never returns cannot
// stop start or run from launching the agent, or hold either past the limit.
// This is what the goroutine in startPing is for.
func TestTelemetry_LaunchIsNotHeldByAStalledRead(t *testing.T) {
	for _, args := range [][]string{{"start", "fast"}, {"run", "fast", "summarise"}} {
		t.Run(args[0], func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			c := newCollector(t, false)
			state := filepath.Join(f.home, ".local", "state", "shll", "telemetry", "gig.json")
			mkdir(t, filepath.Dir(state))
			// Opening this FIFO to read blocks because there is no writer.
			if err := syscall.Mkfifo(state, 0o600); err != nil {
				t.Fatal(err)
			}

			const agentExit = 37
			began := time.Now()
			o := telemetryHelperOptions{now: began.UTC(), build: releaseBuild, agentExit: agentExit}
			p := startTelemetryHelper(t, f, c, o, args...)
			timer := time.AfterFunc(time.Until(began.Add(silentCollectorLimit)), func() {
				_ = p.cmd.Process.Kill()
			})
			defer timer.Stop()
			r := p.wait()
			if elapsed := time.Since(began); elapsed > silentCollectorLimit {
				t.Errorf("gig %v took %v with a stalled telemetry read, want under %v", args, elapsed, silentCollectorLimit)
			}
			if !f.ran() {
				t.Errorf("gig %v did not run the agent", args)
			}
			if r.exit != agentExit || r.stdout != "out" || r.stderr != "err" {
				t.Errorf("gig %v = %+v, want the agent's own output and exit %d", args, r, agentExit)
			}
		})
	}
}

// tripwire is a local proxy that refuses everything and counts what tried to
// use it. A gig process given it as HTTPS_PROXY cannot reach the real
// collector, and a count above zero shows it tried to.
func tripwire(t *testing.T) (env []string, attempts *atomic.Int64) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	attempts = &atomic.Int64{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			attempts.Add(1)
			conn.Close()
		}
	}()
	proxy := "http://" + listener.Addr().String()
	return []string{"HTTPS_PROXY=" + proxy, "HTTP_PROXY=" + proxy, "ALL_PROXY=" + proxy}, attempts
}

// noticeShownLongAgo records the notice under home, so only the build and the
// environment decide whether a gig process run there records a use.
func noticeShownLongAgo(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	if err := telemetry.MarkNoticeShown(time.Now().Add(-2 * telemetry.NoticeGrace)); err != nil {
		t.Fatal(err)
	}
}

// fakeUploader stands in for the toolkit's shll. It appends its arguments to
// the record directory each time it is started, and prints to both streams so
// a test notices if any of it reaches gig's output.
const fakeUploader = `#!/bin/sh
printf '%s\n' "$*" >> "$GIG_FAKE_REC/shll"
echo "shll stdout"
echo "shll stderr" >&2
exit "${GIG_FAKE_SHLL_EXIT:-0}"
`

// uploader installs the fake shll in bin/, where it hides any real one.
func (f *fakeEnv) uploader() {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.bin, "shll"), []byte(fakeUploader), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

// uploaderStarts is the argument list of each start of the fake shll so far.
func (f *fakeEnv) uploaderStarts() []string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.rec, "shll"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// The two ways gig starts shll. It first asks shll to detach itself, which
// leaves gig (and the agent that replaces it) no child to collect. Only an
// shll that refuses the flag is then started on the upload directly.
const (
	detachStart = "telemetry flush --detach"
	directStart = "telemetry flush"
)

// wantUploaderStarts waits for the fake shll to record its starts and checks
// they are exactly want, in order.
func (f *fakeEnv) wantUploaderStarts(when string, want ...string) {
	f.t.Helper()
	deadline := time.Now().Add(uploaderStartLimit)
	for len(f.uploaderStarts()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := f.uploaderStarts(); !slices.Equal(got, want) {
		f.t.Fatalf("%s: shll was started with %q, want %q", when, got, want)
	}
}

// wantUploaderStartedOnce checks gig started shll once, asking it to detach.
func (f *fakeEnv) wantUploaderStartedOnce(when string) {
	f.t.Helper()
	f.wantUploaderStarts(when, detachStart)
}

// wantNoUploader checks gig has started no shll.
func (f *fakeEnv) wantNoUploader(when string) {
	f.t.Helper()
	if got := f.uploaderStarts(); len(got) != 0 {
		f.t.Errorf("%s: shll was started with %q, want no process started", when, got)
	}
}

// hermeticPath is a PATH of bin/ and the one program the fake agent needs.
// Nothing else can be found on it, so no shll can.
func (f *fakeEnv) hermeticPath() string {
	f.t.Helper()
	cat, err := exec.LookPath("cat")
	if err != nil {
		f.t.Fatal(err)
	}
	tools := f.t.TempDir()
	if err := os.Symlink(cat, filepath.Join(tools, "cat")); err != nil {
		f.t.Fatal(err)
	}
	return "PATH=" + f.bin + string(os.PathListSeparator) + tools
}

// recordedUse is a use gig left in its state file for the uploader.
type recordedUse struct {
	Day     string `json:"day"`
	Version string `json:"version"`
	Channel string `json:"channel"`
	Kicked  string `json:"kicked"` // when the uploader was last started for it
}

// readRecordedUse returns the use recorded under home and the state file's
// text. The use is nil when none is recorded.
func readRecordedUse(t *testing.T, home string) (*recordedUse, string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".local", "state", "shll", "telemetry", "gig.json"))
	if os.IsNotExist(err) {
		return nil, ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Pending *recordedUse `json:"pending"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("the telemetry state file is not JSON: %v\n%s", err, data)
	}
	return state.Pending, string(data)
}

func utcDay() string { return time.Now().UTC().Format("2006-01-02") }

var (
	releaseBinaryOnce sync.Once
	releaseBinaryPath string
	releaseBinaryErr  error
)

// releaseBinary is gig built and stamped as a release, once for the suite. A
// release build records a use wherever a ping is due, so every test that runs
// it uses a temporary HOME and either DO_NOT_TRACK=1 or a PATH whose only
// shll is the fake.
func releaseBinary(t *testing.T) string {
	t.Helper()
	releaseBinaryOnce.Do(func() {
		releaseBinaryPath = filepath.Join(filepath.Dir(gigBinary), "gig-release")
		build := exec.Command("go", "build", "-ldflags", "-X main.version="+releaseBuild, "-o", releaseBinaryPath, ".")
		if out, err := build.CombinedOutput(); err != nil {
			releaseBinaryErr = fmt.Errorf("cannot build a release-stamped gig: %v\n%s", err, out)
		}
	})
	if releaseBinaryErr != nil {
		t.Fatal(releaseBinaryErr)
	}
	if r := startBinaryEnv(t, opts{env: []string{"DO_NOT_TRACK=1"}}, releaseBinaryPath, "--version").wait(); !strings.Contains(r.stdout, releaseBuild) {
		t.Fatalf("gig --version = %q, want the stamped %s", r.stdout, releaseBuild)
	}
	return releaseBinaryPath
}

// wantBinarySendsNothing runs who, run and start on binary and checks each
// behaves as before, records no use, starts no uploader and opens no
// connection.
func wantBinarySendsNothing(t *testing.T, binary string, env ...string) {
	t.Helper()
	f := newFake(t)
	f.agent("claude")
	f.uploader()
	noticeShownLongAgo(t, f.home)
	proxy, attempts := tripwire(t)
	o := f.opts(append(proxy, env...)...)
	for _, tc := range []struct {
		args           []string
		stdout, stderr string
	}{
		{[]string{"run", "fast", "summarise"}, "out", "err"},
		{[]string{"start", "fast"}, "out", "err"},
		{[]string{"fast"}, "out", "err"},
		{[]string{"who", "fast", "--json"}, "", ""},
	} {
		name := "gig " + strings.Join(tc.args, " ")
		r := startBinaryEnv(t, o, binary, tc.args...).wait()
		if r.exit != 0 {
			t.Errorf("%s: exit %d, stderr %q", name, r.exit, r.stderr)
		}
		if tc.stdout != "" && (r.stdout != tc.stdout || r.stderr != tc.stderr) {
			t.Errorf("%s: stdout %q, stderr %q, want the agent's own %q and %q", name, r.stdout, r.stderr, tc.stdout, tc.stderr)
		}
		if n := attempts.Load(); n != 0 {
			t.Errorf("%s: %d connection attempts, want none", name, n)
		}
		wantNoTelemetryFiles(t, f.home, name)
		f.wantNoUploader(name)
	}
}

// The binary the suite builds is a development build: with a ping otherwise
// due, no command records a use or starts the uploader.
func TestTelemetry_Binary_DevelopmentBuildSendsNothing(t *testing.T) {
	wantBinarySendsNothing(t, gigBinary)
}

// A binary stamped as a release records nothing under DO_NOT_TRACK=1.
func TestTelemetry_Binary_DoNotTrackSendsNothing(t *testing.T) {
	wantBinarySendsNothing(t, releaseBinary(t), "DO_NOT_TRACK=1")
}

// gig makes no network request for telemetry, so it links no HTTP or TLS
// client. This fails if a dependency brings one back into the binary.
func TestTelemetry_BinaryLinksNoNetworkCode(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "net/http" || pkg == "crypto/tls" {
			t.Errorf("the gig binary links %s, want no network client in it", pkg)
		}
	}
}

// A released gig with a ping due: every way of launching an agent records the
// use in the state file and starts `shll telemetry flush` once, detached, and
// opens no connection itself. The agent's output and exit code are its own,
// whatever the uploader prints. A second launch that day changes nothing.
func TestTelemetry_Binary_LaunchRecordsTheUseAndStartsTheUploader(t *testing.T) {
	binary := releaseBinary(t)
	for _, args := range [][]string{{"run", "fast", "summarise"}, {"start", "fast"}, {"fast"}, {"quick"}, {"start"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			f.uploader()
			noticeShownLongAgo(t, f.home)
			proxy, attempts := tripwire(t)
			const agentExit = 37
			o := f.opts(append(proxy, "GIG_FAKE_EXIT="+strconv.Itoa(agentExit), "PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin")...)
			day := utcDay()

			launch := func(when string) {
				t.Helper()
				if err := os.RemoveAll(filepath.Join(f.rec, "argv")); err != nil {
					t.Fatal(err)
				}
				r := startBinaryEnv(t, o, binary, args...).wait()
				if r.exit != agentExit || r.stdout != "out" || r.stderr != "err" {
					t.Fatalf("%s: %+v, want the agent's own output and exit %d", when, r, agentExit)
				}
				if !f.ran() {
					t.Fatalf("%s: the agent did not run", when)
				}
				f.wantUploaderStartedOnce(when)
				if n := attempts.Load(); n != 0 {
					t.Errorf("%s: %d connection attempts, want gig to open none", when, n)
				}
			}

			launch("first launch of the day")
			use, first := readRecordedUse(t, f.home)
			if utcDay() != day {
				t.Skip("the UTC day changed during the test")
			}
			if use == nil || use.Day != day || use.Version != releaseVersion || use.Channel != "other" || use.Kicked == "" {
				t.Fatalf("recorded use = %+v, want day %s, version %s, channel other and the time the uploader was started\n%s", use, day, releaseVersion, first)
			}
			if _, err := os.Stat(filepath.Join(f.home, ".config", "shll", "telemetry.json")); err == nil {
				t.Error("gig created the install ID file, want that left to the uploader")
			}

			launch("second launch the same day")
			if _, second := readRecordedUse(t, f.home); second != first && utcDay() == day {
				t.Errorf("the second launch rewrote the state file:\n%s\nwant it unchanged:\n%s", second, first)
			}
		})
	}
}

// Constitution III: on a released gig with a ping due, the commands that
// answer a question record no use, start no process for telemetry and open
// no connection. Neither does a launch that fails before the agent starts.
// The launch at the end shows the rig would have started the uploader.
func TestTelemetry_Binary_QuestionsRecordNothingAndStartNoUploader(t *testing.T) {
	binary := releaseBinary(t)
	f := newFake(t)
	f.agent("claude")
	f.uploader()
	noticeShownLongAgo(t, f.home)
	proxy, attempts := tripwire(t)
	o := f.opts(append(proxy, "PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin")...)
	untouched := func(name string) {
		t.Helper()
		wantNoTelemetryFiles(t, f.home, name)
		f.wantNoUploader(name)
		if n := attempts.Load(); n != 0 {
			t.Errorf("%s: %d connection attempts, want none", name, n)
		}
	}
	for _, args := range questionCommands {
		name := "gig " + strings.Join(args, " ")
		if r := startBinaryEnv(t, o, binary, args...).wait(); r.exit == 2 {
			t.Errorf("%s: usage error %q, want the command to run", name, r.stderr)
		}
		untouched(name)
	}
	for _, args := range failedLaunches {
		name := "gig " + strings.Join(args, " ")
		if r := startBinaryEnv(t, o, binary, args...).wait(); r.exit != 1 {
			t.Errorf("%s: exit %d, stderr %q, want a launch failure (exit 1)", name, r.exit, r.stderr)
		}
		f.wantNotRun()
		untouched(name)
	}
	if r := startBinaryEnv(t, o, binary, "run", "fast", "summarise").wait(); r.exit != 0 || r.stdout != "out" || r.stderr != "err" {
		t.Fatalf("gig run fast = %+v, want the agent's own output and exit 0", r)
	}
	f.wantUploaderStartedOnce("the first launch after the questions")
}

// Constitution III: a machine with no shll, or one too old to know the
// command, costs a launch nothing and fails nothing. The agent starts, its
// output and exit code are its own, and the use stays recorded and unsent.
func TestTelemetry_Binary_MissingOrOldUploaderFailsNothing(t *testing.T) {
	binary := releaseBinary(t)
	for _, tc := range []struct {
		name string
		old  bool
	}{
		{"no shll on PATH", false},
		{"an shll that rejects the command", true},
	} {
		for _, args := range [][]string{{"run", "fast", "summarise"}, {"start", "fast"}} {
			t.Run(tc.name+"/"+args[0], func(t *testing.T) {
				f := newFake(t)
				f.agent("claude")
				noticeShownLongAgo(t, f.home)
				proxy, attempts := tripwire(t)
				const agentExit = 37
				env := append(proxy, "GIG_FAKE_EXIT="+strconv.Itoa(agentExit), f.hermeticPath())
				if tc.old {
					f.uploader()
					env = append(env, "GIG_FAKE_SHLL_EXIT=2")
				}
				day := utcDay()
				began := time.Now()
				r := startBinaryEnv(t, f.opts(env...), binary, args...).wait()
				if elapsed := time.Since(began); elapsed > silentCollectorLimit {
					t.Errorf("gig %v took %v, want under %v", args, elapsed, silentCollectorLimit)
				}
				if r.exit != agentExit || r.stdout != "out" || r.stderr != "err" {
					t.Fatalf("gig %v = %+v, want the agent's own output and exit %d", args, r, agentExit)
				}
				if tc.old {
					// Refused the flag: gig falls back to starting the upload itself.
					f.wantUploaderStarts(tc.name, detachStart, directStart)
				} else {
					f.wantNoUploader(tc.name)
				}
				use, raw := readRecordedUse(t, f.home)
				if utcDay() != day {
					t.Skip("the UTC day changed during the test")
				}
				if use == nil || use.Day != day || use.Version != releaseVersion {
					t.Errorf("recorded use = %+v, want today's use left for a later upload\n%s", use, raw)
				}
				if n := attempts.Load(); n != 0 {
					t.Errorf("%d connection attempts, want gig to open none", n)
				}
			})
		}
	}
}

// Constitution § Usage Telemetry: `gig switch --prepare` answers a question
// and never records a use or starts the uploader, whereas interactive
// `gig switch` records the use once before exec'ing the target CLI.
func TestTelemetry_SwitchPrepareNeverPingsAndExecPingsOnce(t *testing.T) {
	// Helper rig (in-process collector).
	t.Run("helper", func(t *testing.T) {
		f := newFake(t)
		f.agent("claude")
		f.agent("codex")
		setupRichClaudeChat(t, f.home, claudeID, f.dir, "ok")
		c := newCollector(t, false)
		o := telemetryHelperOptions{now: time.Now().UTC(), build: releaseBuild}

		prep := startTelemetryHelper(t, f, c, o, "switch", "claude:"+claudeID, "--cli", "codex", "--prepare", "--json").wait()
		if prep.exit != 0 {
			t.Fatalf("switch --prepare: exit=%d stderr=%q stdout=%q", prep.exit, prep.stderr, prep.stdout)
		}
		f.wantNotRun()
		c.wantUntouched(t, f.home, "gig switch --prepare --json")

		p := startTelemetryHelper(t, f, c, o, "switch", "claude:"+claudeID, "--cli", "codex")
		pid := p.pid()
		execRes := p.wait()
		if execRes.exit != 0 || execRes.stdout != "out" || execRes.stderr != "err" {
			t.Fatalf("switch exec: exit=%d stdout=%q stderr=%q", execRes.exit, execRes.stdout, execRes.stderr)
		}
		if got := strings.TrimSpace(f.read("pid")); got != strconv.Itoa(pid) {
			t.Errorf("agent pid = %s, want gig pid %d", got, pid)
		}
		c.wantPings(t, 1, "gig switch exec")
	})

	// Release binary rig (fake shll uploader).
	t.Run("binary", func(t *testing.T) {
		binary := releaseBinary(t)
		f := newFake(t)
		f.agent("claude")
		f.agent("codex")
		f.uploader()
		setupRichClaudeChat(t, f.home, claudeID, f.dir, "ok")
		noticeShownLongAgo(t, f.home)
		proxy, attempts := tripwire(t)
		o := f.opts(append(proxy, "PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin")...)

		prep := startBinaryEnv(t, o, binary, "switch", "claude:"+claudeID, "--cli", "codex", "--prepare").wait()
		if prep.exit != 0 {
			t.Fatalf("switch --prepare: exit=%d stderr=%q", prep.exit, prep.stderr)
		}
		f.wantNotRun()
		wantNoTelemetryFiles(t, f.home, "binary switch --prepare")
		f.wantNoUploader("binary switch --prepare")
		if n := attempts.Load(); n != 0 {
			t.Errorf("prepare opened %d connections", n)
		}

		execRes := startBinaryEnv(t, o, binary, "switch", "claude:"+claudeID, "--cli", "codex").wait()
		if execRes.exit != 0 || execRes.stdout != "out" || execRes.stderr != "err" {
			t.Fatalf("binary switch exec: %+v", execRes)
		}
		if !f.ran() {
			t.Fatal("switch did not exec codex")
		}
		f.wantUploaderStartedOnce("binary switch exec")
		if n := attempts.Load(); n != 0 {
			t.Errorf("binary switch opened %d connections", n)
		}
	})
}

func TestTelemetry_RunStreamRecordsUse(t *testing.T) {
	binary := releaseBinary(t)
	for _, tc := range []struct {
		name string
		cli  string
		acp  bool
	}{
		{"cli-fallback", "claude", false},
		{"acp", "opencode", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			if tc.acp {
				installFakeACP(t, f, tc.cli)
			} else {
				f.agent(tc.cli)
			}
			f.uploader()
			noticeShownLongAgo(t, f.home)
			proxy, attempts := tripwire(t)
			o := f.opts(append(proxy, "PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin")...)

			r := startBinaryEnv(t, o, binary, "run", "fast", "-c", tc.cli, "--stream", "summarise").wait()
			if r.exit != 0 {
				t.Fatalf("exit %d, stderr=%q stdout=%q", r.exit, r.stderr, r.stdout)
			}
			f.wantUploaderStartedOnce("run --stream " + tc.name)
			if n := attempts.Load(); n != 0 {
				t.Errorf("opened %d connections", n)
			}
			use, _ := readRecordedUse(t, f.home)
			if use == nil || use.Version != releaseVersion {
				t.Errorf("recorded use = %+v, want version %s", use, releaseVersion)
			}
		})
	}
}
