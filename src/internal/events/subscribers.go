package events

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/hooks"
)

// RelayTool is the tool mark used for gig's own lifecycle hook relay entries.
const RelayTool = "gig"

const (
	subscriberDirName     = "subscribers.d"
	subscriberKeyArgv     = "argv"
	subscriberKeyMoments  = "moments"
	subscriberKeyCLIs     = "clis"
)

// Subscriber is one tool's normalized event subscription stored in
// ~/.config/gig/subscribers.d/<tool>.yaml.
type Subscriber struct {
	Tool    string   `yaml:"-"`
	Argv    []string `yaml:"argv"`
	Moments []string `yaml:"moments"`
	CLIs    []string `yaml:"clis"`
}

// SubscriberStatus is one subscriber row reported by `gig hooks status`.
type SubscriberStatus struct {
	Tool     string   `json:"tool"`
	Argv     []string `json:"argv"`
	Moments  []string `json:"moments"`
	CLIs     []string `json:"clis"`
	Runnable bool     `json:"runnable"`
	Detail   string   `json:"detail"`
}

// SubscriberPath is where a tool's subscriber registration lives under root.
func SubscriberPath(root, tool string) string {
	return filepath.Join(root, subscriberDirName, tool+recordExt)
}

// ValidateSubscriberArgv validates a subscriber command before storing it.
// Unlike ValidateArgv, it allows `{...}` tokens verbatim because subscribers
// receive normalized JSON on stdin rather than placeholder-substituted argv.
func ValidateSubscriberArgv(argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return usagef("a command is required after --")
	}
	for _, a := range argv {
		if hasControlChar(a) {
			return usagef("the command %q contains a control character", a)
		}
	}
	return nil
}

// ValidateMoments splits comma-separated moment lists, validates every item
// against clis.Moments, deduplicates, and returns them in canonical
// clis.Moments order.
func ValidateMoments(moments []string) ([]string, error) {
	if len(moments) == 0 {
		return []string{}, nil
	}
	want := map[string]bool{}
	for _, raw := range moments {
		if raw == "" {
			return nil, usagef("empty moment name (allowed: %s)", strings.Join(clis.Moments, ", "))
		}
		for _, part := range strings.Split(raw, ",") {
			if part == "" {
				return nil, usagef("empty moment name in %q (allowed: %s)", raw, strings.Join(clis.Moments, ", "))
			}
			if !slices.Contains(clis.Moments, part) {
				return nil, usagef("unknown moment %q (allowed: %s)", part, strings.Join(clis.Moments, ", "))
			}
			want[part] = true
		}
	}
	out := make([]string, 0, len(want))
	for _, m := range clis.Moments {
		if want[m] {
			out = append(out, m)
		}
	}
	return out, nil
}

// ReadSubscribers reads every subscribers.d/<tool>.yaml file fail-open, sorted
// by tool name. Missing directory returns empty slice with no warnings;
// directories, dotfiles, non-.yaml files, and unreadable/malformed/non-regular
// files are skipped (malformed/non-regular with a warning, never blocking).
func ReadSubscribers(root string) ([]Subscriber, []string) {
	dir := filepath.Join(root, subscriberDirName)
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	var subs []Subscriber
	var warnings []string
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), recordExt) || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		tool := strings.TrimSuffix(f.Name(), recordExt)
		path := filepath.Join(dir, f.Name())
		if !ValidTool(tool) || tool == RelayTool {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %q is not a valid subscriber tool name", path, tool))
			continue
		}
		sub, err := readSubscriber(path, tool)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %v", path, err))
			continue
		}
		subs = append(subs, sub)
	}
	slices.SortFunc(subs, func(a, b Subscriber) int { return strings.Compare(a.Tool, b.Tool) })
	return subs, warnings
}

func readSubscriber(path, tool string) (Subscriber, error) {
	body, exists, err := readConfig(path)
	if err != nil {
		return Subscriber{}, err
	}
	if !exists || strings.TrimSpace(body) == "" {
		return Subscriber{}, fmt.Errorf("no %q list", subscriberKeyArgv)
	}
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader([]byte(body))).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return Subscriber{}, fmt.Errorf("no %q list", subscriberKeyArgv)
		}
		line, _, _ := strings.Cut(err.Error(), "\n")
		return Subscriber{}, fmt.Errorf("invalid YAML: %s", line)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return Subscriber{}, fmt.Errorf("expected a mapping with the key %q", subscriberKeyArgv)
	}
	sub := Subscriber{Tool: tool, Moments: []string{}, CLIs: []string{}}
	var hasArgv bool
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		key, val := pairs[i].Value, pairs[i+1]
		switch key {
		case subscriberKeyArgv:
			argv, err := hooks.ArgvList(val)
			if err != nil {
				return Subscriber{}, err
			}
			for _, a := range argv {
				if hasControlChar(a) {
					return Subscriber{}, fmt.Errorf("argv contains a control character")
				}
			}
			sub.Argv = argv
			hasArgv = true
		case subscriberKeyMoments:
			rawMoments, err := stringList(val, subscriberKeyMoments)
			if err != nil {
				return Subscriber{}, err
			}
			moments, err := ValidateMoments(rawMoments)
			if err != nil {
				return Subscriber{}, err
			}
			sub.Moments = moments
		case subscriberKeyCLIs:
			rawCLIs, err := stringList(val, subscriberKeyCLIs)
			if err != nil {
				return Subscriber{}, err
			}
			sub.CLIs = dedupeSorted(rawCLIs)
		}
	}
	if !hasArgv {
		return Subscriber{}, fmt.Errorf("no %q list", subscriberKeyArgv)
	}
	return sub, nil
}

func stringList(node *yaml.Node, key string) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%q must be a list of strings", key)
	}
	out := make([]string, len(node.Content))
	for i, n := range node.Content {
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || n.Value == "" {
			return nil, fmt.Errorf("%q must be a list of non-empty strings", key)
		}
		out[i] = n.Value
	}
	return out, nil
}

func dedupeSorted(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// WriteSubscriber encodes and writes tool's subscriber file atomically.
func WriteSubscriber(root, tool string, sub Subscriber) error {
	if sub.Moments == nil {
		sub.Moments = []string{}
	}
	if sub.CLIs == nil {
		sub.CLIs = []string{}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(sub); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return config.AtomicWrite(SubscriberPath(root, tool), buf.Bytes())
}

// RemoveSubscriber deletes subscribers.d/<tool>.yaml; returns (false, nil)
// when the file does not exist.
func RemoveSubscriber(root, tool string) (bool, error) {
	err := os.Remove(SubscriberPath(root, tool))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// SubscribersStatus reads all subscribers and reports each one's runnability.
func SubscribersStatus(root string) ([]SubscriberStatus, []string) {
	subs, warnings := ReadSubscribers(root)
	out := make([]SubscriberStatus, 0, len(subs))
	for _, sub := range subs {
		runnable := isRunnable(sub.Argv)
		detail := ""
		if !runnable {
			if strings.ContainsRune(sub.Argv[0], '/') {
				detail = fmt.Sprintf("command %q is not an executable file", sub.Argv[0])
			} else {
				detail = fmt.Sprintf("command %q not found on PATH", sub.Argv[0])
			}
		}
		moments := sub.Moments
		if moments == nil {
			moments = []string{}
		}
		clisList := sub.CLIs
		if clisList == nil {
			clisList = []string{}
		}
		out = append(out, SubscriberStatus{
			Tool:     sub.Tool,
			Argv:     sub.Argv,
			Moments:  moments,
			CLIs:     clisList,
			Runnable: runnable,
			Detail:   detail,
		})
	}
	return out, warnings
}

// RelayInstalled reports whether gig's own relay record (events.d/gig.yaml)
// exists and is readable.
func RelayInstalled(root string) bool {
	_, err := readFullRecord(RecordPath(root, RelayTool))
	return err == nil
}
