// Package pipeline applies a filter's declarative pipeline to text.
//
// It is the pure half of the engine: no exec, no config, no tracking, no
// terminal. That keeps the public pkg/engine API — which only ever wants this
// half — from linking the CLI's dependencies (SQLite above all) into a program
// that just wants to filter a string.
package pipeline

import (
	"fmt"
	"strings"

	"github.com/edouard-claude/snip/internal/filter"
)

// Apply executes filter actions sequentially.
func Apply(f *filter.Filter, input string) (string, error) {
	lines := strings.Split(input, "\n")
	// Remove trailing empty line from split
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	// Strip CR from CRLF line endings so anchors like $ and patterns like \.\.?$
	// behave correctly when the wrapped tool emits Windows-style line endings
	// (e.g. cygwin's ls.exe under cmd.exe).
	for i, l := range lines {
		if len(l) > 0 && l[len(l)-1] == '\r' {
			lines[i] = l[:len(l)-1]
		}
	}

	result := filter.ActionResult{
		Lines:    lines,
		Metadata: make(map[string]any),
	}

	for i, action := range f.Pipeline {
		fn, ok := filter.GetAction(action.ActionName)
		if !ok {
			return "", fmt.Errorf("unknown action %q at pipeline[%d]", action.ActionName, i)
		}

		var err error
		result, err = fn(result, action.Params)
		if err != nil {
			return "", fmt.Errorf("pipeline[%d] %s: %w", i, action.ActionName, err)
		}
	}

	return strings.Join(result.Lines, "\n") + "\n", nil
}
