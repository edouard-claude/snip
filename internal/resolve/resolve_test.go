package resolve

import (
	"testing"

	"github.com/edouard-claude/snip/internal/filter"
	"github.com/edouard-claude/snip/internal/hook"
)

// testRegistry builds a registry with the three shapes Lookup has to tell
// apart: a subcommand filter, a bare command filter and a runner that has a
// filter of its own.
func testRegistry(t *testing.T) *filter.Registry {
	t.Helper()
	yaml := []string{
		`name: "git-log"
version: 1
match:
  command: "git"
  subcommand: "log"
  exclude_flags: ["--stat"]
pipeline:
  - action: "head"
    n: 5
`,
		`name: "git-status"
version: 1
match:
  command: "git"
  subcommand: "status"
pipeline:
  - action: "head"
    n: 5
`,
		`name: "pytest"
version: 1
match:
  command: "pytest"
pipeline:
  - action: "head"
    n: 5
`,
		`name: "uv"
version: 1
match:
  command: "uv"
pipeline:
  - action: "head"
    n: 5
`,
	}
	filters := make([]filter.Filter, 0, len(yaml))
	for _, doc := range yaml {
		f, err := filter.ParseFilter([]byte(doc))
		if err != nil {
			t.Fatalf("parse test filter: %v", err)
		}
		filters = append(filters, *f)
	}
	return filter.NewRegistry(filters)
}

func TestLookupTransparentPrefixWins(t *testing.T) {
	reg := testRegistry(t)

	f, ok := Lookup(reg, hook.MergeTransparentPrefixes(nil), "uv", []string{"run", "--python", "3.12", "pytest"})
	if !ok {
		t.Fatal("Lookup(uv run --python 3.12 pytest) found no filter")
	}
	if f.Name != "pytest" {
		t.Fatalf("Lookup = %q, want pytest: the inner command's filter beats the runner's", f.Name)
	}
}

func TestLookupGlobalFlags(t *testing.T) {
	reg := testRegistry(t)

	f, ok := Lookup(reg, nil, "git", []string{"-C", "../repo", "status"})
	if !ok || f.Name != "git-status" {
		t.Fatalf("Lookup(git -C ../repo status) = %v, %v, want git-status", f, ok)
	}
}

// TestLookupFlagExclusion pins that Lookup reports the filter that would run:
// a filter excluded by its own exclude_flags is no match.
func TestLookupFlagExclusion(t *testing.T) {
	reg := testRegistry(t)

	if f, ok := Lookup(reg, nil, "git", []string{"log", "--stat"}); ok {
		t.Fatalf("Lookup(git log --stat) = %q, want no match", f.Name)
	}
}

func TestLookupFallbackToRunner(t *testing.T) {
	reg := testRegistry(t)

	// "uv run echo" has no inner filter (echo is unknown), so the runner's own
	// filter applies, mirroring Pipeline.Run's fallthrough.
	f, ok := Lookup(reg, hook.MergeTransparentPrefixes(nil), "uv", []string{"run", "echo", "hi"})
	if !ok || f.Name != "uv" {
		t.Fatalf("Lookup(uv run echo hi) = %v, %v, want the uv filter", f, ok)
	}
}

func TestUnwrapTransparentRunnerArgs(t *testing.T) {
	reg := testRegistry(t)

	inner, innerArgs, runnerArgs, ok := UnwrapTransparent(reg, hook.MergeTransparentPrefixes(nil), "uv", []string{"run", "--python", "3.12", "pytest", "-q"})
	if !ok {
		t.Fatal("UnwrapTransparent found no inner command")
	}
	if inner != "pytest" {
		t.Errorf("inner = %q, want pytest", inner)
	}
	if len(innerArgs) != 1 || innerArgs[0] != "-q" {
		t.Errorf("innerArgs = %v, want [-q]", innerArgs)
	}
	// The runner tokens are replayed in front of the inner command at exec time.
	wantRunner := []string{"run", "--python", "3.12"}
	if len(runnerArgs) != len(wantRunner) {
		t.Fatalf("runnerArgs = %v, want %v", runnerArgs, wantRunner)
	}
	for i := range wantRunner {
		if runnerArgs[i] != wantRunner[i] {
			t.Fatalf("runnerArgs = %v, want %v", runnerArgs[:], wantRunner)
		}
	}
}
