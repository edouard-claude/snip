package snip

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/edouard-claude/snip/internal/testutil"
)

// TestRun_VersionFlag is a smoke test verifying that Run forwards to cli.Run,
// returning a clean exit code for the --version short-circuit path.
func TestRun_VersionFlag(t *testing.T) {
	if code := Run([]string{"snip", "--version"}); code != 0 {
		t.Fatalf("Run(--version) = %d, want 0", code)
	}
}

// TestRun_NoArgs verifies the usage path returns 0, matching the cli.Run
// contract for an argv that contains only the program name.
func TestRun_NoArgs(t *testing.T) {
	if code := Run([]string{"snip"}); code != 0 {
		t.Fatalf("Run([snip]) = %d, want 0", code)
	}
}

// TestRun_EmbeddedFilters checks that Run passes EmbeddedFilters down: the
// filter for a built-in command must resolve, which can only happen if the
// embedded YAML reached the registry.
//
// The home directory is a temp dir so the machine's own config cannot decide
// the answer: a ~/.config/snip/config.toml that disables git-log, or a filter of
// that name in ~/.config/snip/filters, would otherwise change the output.
func TestRun_EmbeddedFilters(t *testing.T) {
	testutil.SetHome(t, t.TempDir())

	out := captureStdout(t, func() {
		if code := Run([]string{"snip", "check", "--", "git", "log"}); code != 0 {
			t.Errorf("Run(check git log) = %d, want 0", code)
		}
	})
	if !strings.Contains(out, "filter: git-log") {
		t.Fatalf("Run(check git log) printed %q, want it to name the git-log filter", out)
	}
}

// captureStdout runs fn with os.Stdout redirected and returns what it printed.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	fn()
	os.Stdout = old
	_ = w.Close()

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	return buf.String()
}
