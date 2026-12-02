// Package engine applies a snip filter to output you already captured.
//
// It is the pure half of the snip binary: parse and look up a filter with
// [github.com/edouard-claude/snip/pkg/filter], run it here, and print, store or
// forward the result however your program wants. Nothing is executed and
// nothing is written to stdout — snip's own executor, terminal handling,
// tracking and config are all out of scope.
//
//	fset, err := filter.LoadEmbedded(filters.FS)
//	f, ok := filter.Lookup(fset, "git", []string{"log"})
//	out, err := engine.Apply(f, rawStdout)
//
// [github.com/edouard-claude/snip/filters.FS] is the built-in set; the root
// package exports the same files as snip.EmbeddedFilters, and importing that
// one links the CLI instead.
//
// # The input has to be what the filter was written for
//
// Apply runs the pipeline and nothing else, so the arguments the CLI injects
// are not there unless the caller ran the command with them: git-status reads
// `git status --porcelain` output, pytest reads `pytest --tb=line -q`. Take them
// from Filter.Inject, which is exported for this, and pass the selected streams
// (stdout, plus stderr for a filter that lists both) in the order the CLI does:
// stdout first.
//
// # Experimental
//
// This package and [github.com/edouard-claude/snip/pkg/filter] may change in a
// minor release until snip reaches v1. Pin the module version if that matters.
package engine

import (
	"github.com/edouard-claude/snip/internal/pipeline"
	"github.com/edouard-claude/snip/pkg/filter"
)

// Apply runs f's pipeline over input and returns the filtered text.
//
// It is the same pipeline the CLI runs, without the CLI's policy around it: no
// summary line is prepended, no tracking is recorded, no arguments are injected,
// and the "this filter emptied the output, so use the raw text instead" fallback
// is not applied (issue #85 — a filter can legitimately return nothing). Pass
// the text the filter selects: stdout for a filter that only streams stdout,
// stdout and then stderr for one that lists both (see [filter.Filter.HasStream]).
//
// An error means an action failed — an unknown action name, or a parameter the
// action rejected — and the returned text is then empty. The CLI falls back to
// the raw output in that case; a caller that wants the same should use input
// instead of the returned text.
func Apply(f *filter.Filter, input string) (string, error) {
	return pipeline.Apply(f, input)
}
