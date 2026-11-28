package filter_test

import (
	"os"
	"path/filepath"
	"testing"

	snip "github.com/edouard-claude/snip"
	"github.com/edouard-claude/snip/pkg/filter"
)

// embedded loads the binary's built-in filter set, the way an embedding
// program would.
func embedded(t *testing.T) []filter.Filter {
	t.Helper()
	filters, err := filter.LoadEmbedded(snip.EmbeddedFilters)
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	if len(filters) == 0 {
		t.Fatal("LoadEmbedded returned no filters")
	}
	return filters
}

func names(filters []filter.Filter) []string {
	out := make([]string, 0, len(filters))
	for _, f := range filters {
		out = append(out, f.Name)
	}
	return out
}

func TestLoadEmbedded(t *testing.T) {
	filters := embedded(t)
	for _, want := range []string{"git-log", "git-status", "pytest"} {
		found := false
		for _, f := range filters {
			if f.Name == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("embedded set has no %q filter (has %v)", want, names(filters))
		}
	}
}

// TestLoadEmbeddedNil pins the documented nil-fs behaviour: no filters, no
// error, so a caller with no embedded set (a test, a CLI without the go:embed
// of the root package) can pass nil through.
func TestLoadEmbeddedNil(t *testing.T) {
	filters, err := filter.LoadEmbedded(nil)
	if err != nil {
		t.Fatalf("LoadEmbedded(nil): %v", err)
	}
	if filters != nil {
		t.Fatalf("LoadEmbedded(nil) = %v, want nil", filters)
	}
}

func TestLoadUserFilters(t *testing.T) {
	dir := t.TempDir()
	writeFilter(t, dir, "minimal.yaml", `name: "test-min"
version: 1
match:
  command: "testmin"
pipeline:
  - action: "head"
    n: 5
`)

	filters, err := filter.LoadUserFilters(dir)
	if err != nil {
		t.Fatalf("LoadUserFilters: %v", err)
	}
	if len(filters) != 1 || filters[0].Name != "test-min" {
		t.Fatalf("LoadUserFilters = %v, want one filter named test-min", names(filters))
	}
	if filters[0].Match.Command != "testmin" {
		t.Errorf("match.command = %q, want testmin", filters[0].Match.Command)
	}
}

func TestLoadUserFiltersMissingDir(t *testing.T) {
	filters, err := filter.LoadUserFilters(filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatalf("LoadUserFilters(missing): %v", err)
	}
	if filters != nil {
		t.Fatalf("LoadUserFilters(missing) = %v, want nil", filters)
	}
}

func TestLookup(t *testing.T) {
	filters := embedded(t)
	tests := []struct {
		name    string
		command string
		args    []string
		want    string // "" means no filter
	}{
		{
			name:    "plain command",
			command: "git",
			args:    []string{"log"},
			want:    "git-log",
		},
		{
			// A global option before the subcommand must not hide it (issue #201).
			name:    "global option before subcommand",
			command: "git",
			args:    []string{"-C", "../repo", "status"},
			want:    "git-status",
		},
		{
			// The inner command's filter wins over the runner's (issues #95, #202).
			name:    "transparent runner prefix",
			command: "uv",
			args:    []string{"run", "pytest"},
			want:    "pytest",
		},
		{
			name:    "runner prefix with a value flag",
			command: "uv",
			args:    []string{"run", "--python", "3.12", "pytest"},
			want:    "pytest",
		},
		{
			// git-log excludes --stat, so a plain match must not happen (#125).
			name:    "excluded by flags",
			command: "git",
			args:    []string{"log", "--stat"},
			want:    "",
		},
		{
			name:    "no filter for the command",
			command: "definitely-not-a-snip-command",
			args:    nil,
			want:    "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, ok := filter.Lookup(filters, tt.command, tt.args)
			if tt.want == "" {
				if ok {
					t.Fatalf("Lookup(%q %v) = %q, want no match", tt.command, tt.args, f.Name)
				}
				return
			}
			if !ok {
				t.Fatalf("Lookup(%q %v) found no filter, want %q", tt.command, tt.args, tt.want)
			}
			if f.Name != tt.want {
				t.Fatalf("Lookup(%q %v) = %q, want %q", tt.command, tt.args, f.Name, tt.want)
			}
		})
	}
}

// TestLookupWithPrefixes covers the user-configured side of the CLI's prefix
// table: a prefix snip does not ship, supplied by the caller as config's
// transparent_prefixes would.
func TestLookupWithPrefixes(t *testing.T) {
	filters := embedded(t)
	prefixes := []string{"docker exec ctr"}

	f, ok := filter.LookupWithPrefixes(filters, prefixes, "docker", []string{"exec", "ctr", "git", "status"})
	if !ok || f.Name != "git-status" {
		t.Fatalf("LookupWithPrefixes(docker exec ctr git status) = %v, %v, want git-status", f, ok)
	}

	// The same command line without the prefix is a docker invocation snip has
	// no filter for.
	if f, ok := filter.Lookup(filters, "docker", []string{"exec", "ctr", "git", "status"}); ok {
		t.Fatalf("Lookup(docker exec ctr git status) = %q, want no match", f.Name)
	}
}

func writeFilter(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
