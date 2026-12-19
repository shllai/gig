// Package models discovers the models an agent CLI offers, merges them with
// the models its definition names, and caches what discovery found for
// `gig models`. Shell completion and preset writes read the cache without
// refreshing it. Resolving a role (who, start, run) never discovers anything
// or reads the cache (Constitution III).
//
// The readers are ported from fab-kit's agentmodels package. They are chosen
// by a CLI definition's `discover` key, never by the CLI's name
// (Constitution V).
package models

import (
	"context"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

// DiscoveryTimeout bounds every process-based discovery (fab-kit's value).
const DiscoveryTimeout = 3 * time.Second

// readerTimeouts holds the readers whose discovery needs longer than
// DiscoveryTimeout. `agy models` fetches its list over the network and took
// 4.15 s, so its reader gets 10 s; every other reader and `discover.argv` keeps
// the shared bound. CLIs are discovered concurrently, so a slow one delays only
// its own answer.
var readerTimeouts = map[string]time.Duration{
	clis.ReaderACP: 10 * time.Second,
	clis.ReaderAgy: 10 * time.Second,
}

// The source of a model row, in rank order: a model the tool reports beats a
// built-in alias, which beats one only the CLI definition names.
const (
	SourceTool       = "tool"
	SourceAlias      = "alias"
	SourceDefinition = "definition"
)

// Row is one model a CLI offers. Efforts is never nil in a merged row.
type Row struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Efforts []string `json:"efforts"`
	Default bool     `json:"default"`
	Source  string   `json:"source"`
	// ContextWindow is the capacity in tokens a source reported, nil when none
	// did. Merge never invents one; ContextWindowFor is the stats fallback.
	ContextWindow *int `json:"context_window,omitempty"`
}

// Found is what discovery returned, before the merge: the rows and the id the
// tool says is its default ("" when it does not say).
type Found struct {
	Default string
	Models  []Row
}

// reader is one way to discover models: rows in the tool's order, the default
// id, and an error. A reader may return rows together with an error.
type reader func(environment) ([]Row, string, error)

// readers are the built-in readers, by the name a definition gives them.
var readers = map[string]reader{
	clis.ReaderACP:    discoverACP,
	clis.ReaderAgy:    discoverAgy,
	clis.ReaderClaude: discoverClaude,
	clis.ReaderCodex:  discoverCodex,
	clis.ReaderKimi:   discoverKimi,
	clis.ReaderPi:     discoverPi,
}

func discoverWith(spec clis.Discover, env environment) (Found, error) {
	var read reader
	switch {
	case spec.Reader != "":
		var ok bool
		if read, ok = readers[spec.Reader]; !ok {
			return Found{}, fmt.Errorf("unknown discovery reader %q", spec.Reader)
		}
	case spec.Argv != nil:
		read = argvReader(spec.Argv)
	default:
		return Found{}, fmt.Errorf("no discovery is configured")
	}
	rows, defaultID, err := read(env)
	return Found{Default: defaultID, Models: rows}, err
}

// Merge is the list of models to show for def: what discovery found, then one
// row per distinct model its roles name that discovery did not report (sorted,
// source definition). Rows are merged by id, the higher-ranked source winning
// and filling an empty label, efforts or context window from the other. The default is the id
// the reader named, added as a tool row when it is not otherwise listed.
// A row without efforts of its own gets the definition's can.effort.
func Merge(found Found, def *clis.Definition) []Row {
	discovered := make([]Row, 0, len(found.Models))
	for _, row := range found.Models {
		row.Default = false // only the reader's default id is the default
		discovered = append(discovered, row)
	}
	rows := mergeRows(append(mergeRows(discovered, found.Default), definitionRows(def)...), "")
	for i := range rows {
		if rows[i].Label == "" {
			rows[i].Label = rows[i].ID
		}
		if len(rows[i].Efforts) == 0 {
			rows[i].Efforts = append([]string{}, def.Can.Effort...)
		}
	}
	return rows
}

// definitionRows is one row per distinct non-empty model in def's roles, sorted.
func definitionRows(def *clis.Definition) []Row {
	seen := map[string]bool{}
	var ids []string
	for _, entry := range def.Roles {
		if entry.Model != "" && !seen[entry.Model] {
			seen[entry.Model] = true
			ids = append(ids, entry.Model)
		}
	}
	sort.Strings(ids)
	rows := make([]Row, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, Row{ID: id, Source: SourceDefinition})
	}
	return rows
}

// mergeRows merges rows that share an id, at the position of the first. When
// defaultID is not among them it is appended as a tool row.
func mergeRows(input []Row, defaultID string) []Row {
	if defaultID != "" {
		input = append(input, Row{ID: defaultID, Default: true, Source: SourceTool})
	}
	rows := make([]Row, 0, len(input))
	positions := make(map[string]int, len(input))
	for _, row := range input {
		if row.ID == "" {
			continue
		}
		index, exists := positions[row.ID]
		if !exists {
			positions[row.ID] = len(rows)
			rows = append(rows, row)
			continue
		}
		rows[index] = mergePair(rows[index], row)
	}
	return rows
}

// mergePair merges two rows with one id: the higher-ranked source wins and an
// empty label, efforts or context window is filled from the other.
func mergePair(current, row Row) Row {
	winner, other := current, row
	if sourceRank(row.Source) > sourceRank(current.Source) {
		winner, other = row, current
	}
	if winner.Label == "" {
		winner.Label = other.Label
	}
	if len(winner.Efforts) == 0 {
		winner.Efforts = other.Efforts
	}
	if winner.ContextWindow == nil {
		winner.ContextWindow = other.ContextWindow
	}
	winner.Default = current.Default || row.Default
	return winner
}

func sourceRank(source string) int {
	switch source {
	case SourceTool:
		return 3
	case SourceAlias:
		return 2
	case SourceDefinition:
		return 1
	}
	return 0
}

// environment is what the readers read from, so tests can substitute it.
type environment struct {
	home      func() (string, error)
	lookupEnv func(string) (string, bool)
	run       runFunc
	timeout   time.Duration
	ctx       context.Context // the lookup's own end, on top of timeout
	reaper    *proc.Reaper    // counts discovery processes; nil counts none
	cliName   string
	cliEnv    map[string]string
	acp       *clis.ACP
}

// discoveryEnvironment is the environment a lookup runs spec's discovery in:
// the default one, with the reader's own timeout when it has one.
func discoveryEnvironment(spec clis.Discover) environment {
	env := defaultEnvironment()
	if timeout, ok := readerTimeouts[spec.Reader]; ok {
		env.timeout = timeout
	}
	return env
}

func defaultEnvironment() environment {
	return environment{
		home:      os.UserHomeDir,
		lookupEnv: os.LookupEnv,
		run:       runProcess,
		timeout:   DiscoveryTimeout,
		ctx:       context.Background(),
	}
}
