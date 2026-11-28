package engine_test

import (
	"strings"
	"testing"

	snip "github.com/edouard-claude/snip"
	"github.com/edouard-claude/snip/pkg/engine"
	"github.com/edouard-claude/snip/pkg/filter"
)

// lookup loads the built-in filters and resolves one by command line, the way
// an embedding program does.
func lookup(t *testing.T, command string, args ...string) *filter.Filter {
	t.Helper()
	filters, err := filter.LoadEmbedded(snip.EmbeddedFilters)
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	f, ok := filter.Lookup(filters, command, args)
	if !ok {
		t.Fatalf("no filter for %s %v", command, args)
	}
	return f
}

// TestApplyGitLog runs the pipeline of a real embedded filter over captured
// output, without executing anything.
func TestApplyGitLog(t *testing.T) {
	f := lookup(t, "git", "log")
	input := strings.Join([]string{
		"25b7589 Merge pull request #131 from user/pin (16 minutes ago) <Edouard>",
		"eb5fc8c refactor(engine): extract resultFrom (41 minutes ago) <Edouard>",
		"",
	}, "\n")

	out, err := engine.Apply(f, input)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	want := "2 commits:\n" +
		"25b7589 Merge pull request #131 from user/pin (16 minutes ago) <Edouard>\n" +
		"eb5fc8c refactor(engine): extract resultFrom (41 minutes ago) <Edouard>\n"
	if out != want {
		t.Fatalf("Apply() =\n%q\nwant\n%q", out, want)
	}
}

// TestApplyStripsCRLF pins the CRLF handling an embedding caller gets for free
// from the CLI's pipeline: Windows output filtered as if it were LF.
func TestApplyStripsCRLF(t *testing.T) {
	f := lookup(t, "git", "log")
	out, err := engine.Apply(f, "abc1234 a commit (1 day ago) <A>\r\n")
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if strings.Contains(out, "\r") {
		t.Fatalf("Apply() = %q, want no carriage returns", out)
	}
	if !strings.Contains(out, "1 commits:") {
		t.Fatalf("Apply() = %q, want a one-commit count", out)
	}
}

// TestApplyActionError covers the documented failure shape: an error and no
// output, so the caller can fall back to the raw text itself.
func TestApplyActionError(t *testing.T) {
	f := lookup(t, "git", "log")
	f.Pipeline[0].ActionName = "no_such_action"

	out, err := engine.Apply(f, "input\n")
	if err == nil {
		t.Fatal("Apply() error = nil, want an unknown-action error")
	}
	if out != "" {
		t.Fatalf("Apply() = %q, want empty output on error", out)
	}
	if !strings.Contains(err.Error(), "no_such_action") {
		t.Fatalf("Apply() error = %v, want it to name the action", err)
	}
}
