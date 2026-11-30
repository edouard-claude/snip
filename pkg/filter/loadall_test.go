package filter_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/edouard-claude/snip/filters"
	"github.com/edouard-claude/snip/internal/testutil"
	"github.com/edouard-claude/snip/pkg/filter"
)

// overrideYAML is a user filter that reuses git-log's name, so LoadAll's
// merge-by-name decides which one survives.
const overrideYAML = `name: "git-log"
version: 99
description: "user override"
match:
  command: "git"
  subcommand: "log"
pipeline:
  - action: "head"
    n: 1
`

// byName returns the single filter with that name, failing if it is missing or
// duplicated (a merge that appends instead of overriding would duplicate).
func byName(t *testing.T, filters []filter.Filter, name string) filter.Filter {
	t.Helper()
	var found []filter.Filter
	for _, f := range filters {
		if f.Name == name {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("found %d filters named %q, want 1", len(found), name)
	}
	return found[0]
}

// TestLoadAllUserOverridesEmbedded pins the precedence LoadAll exists for: a
// user filter with a built-in filter's name replaces it rather than being
// appended behind it, which is what makes an override reachable at all.
func TestLoadAllUserOverridesEmbedded(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)

	// ~/.config/snip/filters is a global dir: no trust entry needed.
	dir := filepath.Join(home, ".config", "snip", "filters")
	writeFilter(t, dir, "git-log.yaml", overrideYAML)

	all, err := filter.LoadAll(filters.FS, []string{dir})
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}

	got := byName(t, all, "git-log")
	if got.Version != 99 {
		t.Fatalf("git-log version = %d, want the user override's 99", got.Version)
	}
	if got.Description != "user override" {
		t.Fatalf("git-log description = %q, want the user override's", got.Description)
	}
}

// TestLoadAllTrustSkipsProjectLocal covers the other half of LoadAll: a filter
// dir outside ~/.config/snip is a project-local dir, so its files load only once
// their SHA-256 is in the trust store — the state `snip trust` leaves on disk.
func TestLoadAllTrustSkipsProjectLocal(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)

	dir := filepath.Join(t.TempDir(), "filters")
	writeFilter(t, dir, "git-log.yaml", overrideYAML)

	untrusted, err := filter.LoadAll(filters.FS, []string{dir})
	if err != nil {
		t.Fatalf("LoadAll (untrusted): %v", err)
	}
	if got := byName(t, untrusted, "git-log"); got.Version == 99 {
		t.Fatal("untrusted project-local filter was loaded, want the embedded one")
	}

	// Trust it the way the CLI does: hash the file into trusted.json.
	writeTrustStore(t, home, filepath.Join(dir, "git-log.yaml"))

	trusted, err := filter.LoadAll(filters.FS, []string{dir})
	if err != nil {
		t.Fatalf("LoadAll (trusted): %v", err)
	}
	if got := byName(t, trusted, "git-log"); got.Version != 99 {
		t.Fatalf("git-log version = %d after trusting the file, want 99", got.Version)
	}
}

// writeTrustStore writes <home>/.config/snip/trusted.json — the CLI's store
// format, an absolute path to SHA-256 hex — with one entry per path.
func writeTrustStore(t *testing.T, home string, paths ...string) {
	t.Helper()
	store := make(map[string]string, len(paths))
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			t.Fatalf("abs %s: %v", p, err)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		sum := sha256.Sum256(data)
		store[abs] = hex.EncodeToString(sum[:])
	}
	body, err := json.Marshal(store)
	if err != nil {
		t.Fatalf("marshal trust store: %v", err)
	}
	path := filepath.Join(home, ".config", "snip", "trusted.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir trust store: %v", err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write trust store: %v", err)
	}
}
