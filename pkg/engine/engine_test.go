package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/edouard-claude/snip/filters"
	"github.com/edouard-claude/snip/pkg/engine"
	"github.com/edouard-claude/snip/pkg/filter"
)

// lookup loads the built-in filters and resolves one by command line, the way
// an embedding program does.
func lookup(t *testing.T, command string, args ...string) *filter.Filter {
	t.Helper()
	all, err := filter.LoadEmbedded(filters.FS)
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	f, ok := filter.Lookup(all, command, args)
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

// porcelainStatus is the shape git-status is written for: `git status
// --porcelain`, which the CLI gets by injecting the flag (see the filter's
// inject.args) rather than by the user typing it.
const porcelainStatus = `M  internal/cli/cli.go
M  internal/engine/pipeline.go
A  internal/filter/kubectl.go
?? filters/kubectl-get-pods.yaml
?? docs/kubectl-filters.md
`

// TestApplyNeedsTheInjectedArguments covers the documented requirement that the
// library injects nothing: the filter is bound to one output format, the caller
// has to produce it, and Filter.Inject is where the arguments live.
func TestApplyNeedsTheInjectedArguments(t *testing.T) {
	f := lookup(t, "git", "status")

	if f.Inject == nil || !slices.Contains(f.Inject.Args, "--porcelain") {
		t.Fatalf("git-status Inject.Args = %v, want it to carry --porcelain", f.Inject)
	}

	out, err := engine.Apply(f, porcelainStatus)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// The pipeline keeps the porcelain lines and appends the per-status counts;
	// over the human-readable form of `git status` those lines do not exist.
	for _, want := range []string{"M  internal/cli/cli.go", "M : 2", "??: 2", "A : 1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("Apply(porcelain) = %q, want it to contain %q", out, want)
		}
	}
}

// TestLookupWithInjectedFlagDoesNotMatch pins the other half of that contract: a
// filter may exclude the flag it injects, so the command line that already
// carries it resolves to no filter at all — resolve from the command line as
// typed, not from the one you are about to run.
func TestLookupWithInjectedFlagDoesNotMatch(t *testing.T) {
	all, err := filter.LoadEmbedded(filters.FS)
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	if f, ok := filter.Lookup(all, "git", []string{"status", "--porcelain"}); ok {
		t.Fatalf("Lookup(git status --porcelain) = %q, want no match: git-status excludes its own injected flag", f.Name)
	}
}
