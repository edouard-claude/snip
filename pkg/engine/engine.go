// Package engine applies a snip filter to output you already captured.
//
// It is the pure half of the snip binary: parse and look up a filter with
// [github.com/edouard-claude/snip/pkg/filter], run it here, and print, store or
// forward the result however your program wants. Nothing is executed and
// nothing is written to stdout — snip's own executor, terminal handling,
// tracking and config are all out of scope.
//
//	filters, err := filter.LoadEmbedded(snip.EmbeddedFilters)
//	f, ok := filter.Lookup(filters, "git", []string{"log"})
//	out, err := engine.Apply(f, rawStdout)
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
// summary line is prepended, no tracking is recorded, and the "this filter
// emptied the output, so use the raw text instead" fallback is not applied
// (issue #85 — a filter can legitimately return nothing). Pass the text the
// filter selects: stdout for a filter that only streams stdout, stdout and then
// stderr for one that lists both (see [filter.Filter.HasStream]).
//
// An error means an action failed — an unknown action name, or a parameter the
// action rejected — and the returned text is then empty. The CLI falls back to
// the raw output in that case; a caller that wants the same should use input
// instead of the returned text.
func Apply(f *filter.Filter, input string) (string, error) {
	return pipeline.Apply(f, input)
}
