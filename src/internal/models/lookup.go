package models

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

// Where an answer came from.
const (
	FromDiscovered = "discovered"  // discovery ran now
	FromCache      = "cache"       // a fresh cache entry
	FromStaleCache = "stale-cache" // an entry for the current spec that is no longer fresh
	FromDefinition = "definition"  // the definition is the fallback
)

// What an answer reports as its discovery.
const (
	DiscoveryNone    = "none"
	DiscoveryCommand = "command"
)

// Options are the knobs of one lookup.
type Options struct {
	Cached  bool      // answer from the cache or definition without discovery
	Refresh bool      // ignore freshness and discover again
	Now     time.Time // the clock; zero means time.Now()
	// Context ends discovery early: its processes are killed and reaped
	// before Lookup returns. Nil means none.
	Context context.Context
	// Reaper, when set, counts the discovery processes running, and once
	// stopped lets no more start.
	Reaper *proc.Reaper
}

// Answer is the models of one CLI and how they were found.
type Answer struct {
	CLI       string `json:"cli"`
	Discovery string `json:"discovery"`
	From      string `json:"from"`
	FetchedAt string `json:"fetched_at,omitempty"`
	Models    []Row  `json:"models"`

	Warnings []string `json:"-"`
	// Answered is true after successful discovery, when a cache entry is served,
	// or when the definition alone answers (cached mode or no discovery).
	Answered bool  `json:"-"`
	Err      error `json:"-"` // why discovery failed, when it did
}

// Lookup answers for each definition, in order. CLIs that need discovery are
// discovered concurrently, each bounded by DiscoveryTimeout (or its reader's own timeout), so one slow or
// broken CLI never holds up or hides the others; a failure is a warning on
// that CLI's answer.
func Lookup(defs []*clis.Definition, opt Options) []Answer {
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	dir, dirErr := stateDirFor(defs)
	answers := make([]Answer, len(defs))
	var wg sync.WaitGroup
	for i, def := range defs {
		if !def.Discover.Configured() {
			answers[i] = definitionAnswer(def)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = discoverOne(def, dir, dirErr, opt)
		}()
	}
	wg.Wait()
	return answers
}

// stateDirFor locates the state dir only when some definition will use it.
func stateDirFor(defs []*clis.Definition) (string, error) {
	for _, def := range defs {
		if def.Discover.Configured() {
			return StateDir()
		}
	}
	return "", nil
}

// definitionAnswer is the answer for a CLI with no discovery: the models its
// definition names.
func definitionAnswer(def *clis.Definition) Answer {
	return Answer{
		CLI: def.Name, Discovery: DiscoveryNone, From: FromDefinition,
		Models: Merge(Found{}, def), Answered: true,
	}
}

func discoveryName(spec clis.Discover) string {
	if spec.Reader != "" {
		return spec.Reader
	}
	return DiscoveryCommand
}

// discoverOne answers for one CLI that has discovery. Cached mode serves a
// matching entry of any age or the definition alone. Normal lookup attempts
// discovery on a cache miss and warns if it falls back to older data.
func discoverOne(def *clis.Definition, dir string, dirErr error, opt Options) Answer {
	spec := *def.Discover
	a := Answer{CLI: def.Name, Discovery: discoveryName(spec)}
	var path string
	var entry *Entry
	if dirErr != nil {
		a.warn("%s: not using the model cache: %v", def.Name, dirErr)
	} else {
		path = entryPath(dir, def.Name)
		var err error
		if entry, err = readEntry(path); err != nil {
			a.warn("%s: %v", def.Name, err)
		}
	}
	if entry != nil && (opt.Cached || !opt.Refresh) && entry.fresh(spec, opt.Now) {
		return a.served(def, FromCache, entry)
	}
	if opt.Cached {
		if entry != nil && entry.sameSpec(spec) {
			return a.served(def, FromStaleCache, entry)
		}
		a.From, a.Models, a.Answered = FromDefinition, Merge(Found{}, def), true
		return a
	}
	env := discoveryEnvironment(spec)
	if opt.Context != nil {
		env.ctx = opt.Context
	}
	env.reaper = opt.Reaper
	env.cliName = def.Name
	env.cliEnv = def.Env
	env.acp = def.ACP
	found, err := discoverWith(spec, env)
	if err == nil {
		entry := Entry{CLI: def.Name, FetchedAt: opt.Now, Discover: spec, Default: found.Default, Models: found.Models}
		if spec.Reader == clis.ReaderClaude {
			entry.ContextWindows = claudeCatalogWindows(env)
		}
		a.cache(def.Name, path, entry)
		a.From, a.Answered, a.FetchedAt = FromDiscovered, true, opt.Now.UTC().Truncate(time.Second).Format(time.RFC3339)
		a.Models = Merge(found, def)
		return a
	}
	a.Err = err
	if entry != nil && entry.sameSpec(spec) {
		at := entry.FetchedAt.UTC().Format(time.RFC3339)
		a.warn("%s: model discovery failed: %v; using models cached at %s", def.Name, err, at)
		return a.served(def, FromStaleCache, entry)
	}
	a.From, a.Models = FromDefinition, Merge(found, def)
	if len(found.Models) > 0 {
		a.warn("%s: model discovery failed: %v; showing what it returned and the models in its definition", def.Name, err)
	} else {
		a.warn("%s: model discovery failed: %v; showing the models in its definition", def.Name, err)
	}
	return a
}

// served fills a from a cache entry.
func (a Answer) served(def *clis.Definition, from string, e *Entry) Answer {
	a.From, a.Answered = from, true
	a.FetchedAt = e.FetchedAt.UTC().Format(time.RFC3339)
	a.Models = Merge(e.found(), def)
	return a
}

// cache stores e at path after a successful discovery; a failure to write is a
// warning, never an error. path is empty when there is no usable state dir.
func (a *Answer) cache(cli, path string, e Entry) {
	if path == "" {
		return
	}
	if err := writeEntry(path, e); err != nil {
		a.warn("%s: cannot write the model cache: %v", cli, err)
	}
}

func (a *Answer) warn(format string, args ...any) {
	a.Warnings = append(a.Warnings, strings.TrimSpace(fmt.Sprintf(format, args...)))
}
