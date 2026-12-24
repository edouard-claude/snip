package initcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edouard-claude/snip/internal/testutil"
)

// promptBlock is what init adds to a file.
func promptBlock(snipBin string) string {
	return "<!-- snip:start -->\n" + promptContent(snipBin) + "<!-- snip:end -->\n"
}

func TestInitPromptAgentKeepsUserText(t *testing.T) {
	const bin = "/new/snip"
	block := promptBlock(bin)
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	old := promptContent("C:/Program Files/snip/snip.exe")

	tests := []struct{ name, before, want string }{
		{"no file", "", block},
		{"user file", "# Rules\n\nNever delete prod.\n", "# Rules\n\nNever delete prod.\n\n" + block},
		{"no final newline", "# Rules", "# Rules\n\n" + block},
		{"windows line endings", "# Rules\r\n", "# Rules\r\n\r\n" + crlf(block)},
		{"byte order mark", "\ufeff# Rules\n", "\ufeff# Rules\n\n" + block},
		{"block updated in place", "a\n\n" + promptBlock("/old/snip") + "b\n", "a\n\n" + block + "b\n"},
		{"text of an earlier release", old, block},
		{"earlier text with user lines around it", "a\n\n" + old + "b\n", "a\n\n" + block + "b\n"},
		{"earlier text, windows line endings", crlf(old), crlf(block)},
		{"earlier text, final newline stripped", strings.TrimSuffix(old, "\n"), block},
		{"edited earlier text is the user's",
			strings.Replace(old, "all shell", "most shell", 1),
			strings.Replace(old, "all shell", "most shell", 1) + "\n" + block},
		{"stray marker", "<!-- snip:start -->\nkeep\n", "<!-- snip:start -->\nkeep\n\n" + block},
		{"marker named in a sentence", "Do not touch <!-- snip:start --> lines.\n", "Do not touch <!-- snip:start --> lines.\n\n" + block},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tt.before != "" {
				if err := os.WriteFile("GEMINI.md", []byte(tt.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := initPromptAgent("gemini", bin, "/tmp/filters"); err != nil {
					t.Fatal(err)
				}
				assertFile(t, "GEMINI.md", tt.want)
			}
		})
	}
}

func TestInitPromptAgentKeepsSymlinkAndRefusesUTF16(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shared.md", []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("shared.md", "GEMINI.md"); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := initPromptAgent("gemini", "/new/snip", "/tmp/filters"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat("GEMINI.md"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("GEMINI.md is no longer a symlink: %v %v", info, err)
	}
	assertFile(t, "shared.md", "mine\n\n"+promptBlock("/new/snip"))

	utf16 := "\xff\xfem\x00"
	if err := os.WriteFile(".windsurfrules", []byte(utf16), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := initPromptAgent("windsurf", "/new/snip", "/tmp/filters"); err == nil {
		t.Error("want an error for a UTF-16 file")
	}
	assertFile(t, ".windsurfrules", utf16)
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s:\ngot  %q\nwant %q", path, got, want)
	}
}

func TestUninstallPromptAgentKeepsUserText(t *testing.T) {
	old := promptContent("/old/snip")
	block := promptBlock("/old/snip")
	edited := strings.Replace(old, "all shell", "most shell", 1)

	// An empty want means the file is deleted.
	tests := []struct{ name, before, want string }{
		{"only the block", block, ""},
		{"only the text of an earlier release", old, ""},
		{"block added after user text", "# Rules\n\n" + block, "# Rules\n"},
		{"user text ending in a blank line", "# Rules\n\n\n" + block, "# Rules\n\n"},
		{"windows line endings", "# Rules\r\n\r\n" + strings.ReplaceAll(block, "\n", "\r\n"), "# Rules\r\n"},
		{"byte order mark", "\ufeff# Rules\n\n" + block, "\ufeff# Rules\n"},
		{"user text on both sides", "a\n\n" + block + "b\n", "a\n\nb\n"},
		{"two copies", block + "a\n\n" + block, "a\n"},
		{"earlier text with a line added", old + "mine\n", "mine\n"},
		{"edited earlier text", edited, edited},
		{"no snip text", "# Rules\n", "# Rules\n"},
		{"empty file of the user's", "\n", "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile("GEMINI.md", []byte(tt.before), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := uninstallPromptAgent("gemini"); err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if _, err := os.Stat("GEMINI.md"); !os.IsNotExist(err) {
					t.Errorf("file should be deleted: %v", err)
				}
				return
			}
			assertFile(t, "GEMINI.md", tt.want)
		})
	}
}

func TestPromptInitThenUninstallRestoresFile(t *testing.T) {
	for _, agent := range []string{"gemini", "windsurf", "cline", "kilocode"} {
		for _, before := range []string{"", "mine\n", "mine\n\n", "mine\r\n", "\n"} {
			t.Run(agent, func(t *testing.T) {
				t.Chdir(t.TempDir())
				path := promptAgentFiles[agent]
				if before != "" {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := initPromptAgent(agent, "/new/snip", "/tmp/filters"); err != nil {
					t.Fatal(err)
				}
				if err := uninstallPromptAgent(agent); err != nil {
					t.Fatal(err)
				}
				if before != "" {
					assertFile(t, path, before)
				} else if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("%s should be gone: %v", path, err)
				}
			})
		}
	}
}

func TestUninstallPromptAgentKeepsSymlink(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shared.md", []byte(promptBlock("/old/snip")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("shared.md", "GEMINI.md"); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := uninstallPromptAgent("gemini"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat("GEMINI.md"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("GEMINI.md is no longer a symlink: %v %v", info, err)
	}
	assertFile(t, "shared.md", "")
}

func TestUninstallCopilotKeepsUserInstructions(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	t.Chdir(t.TempDir())
	path := promptAgentFiles["copilot"]
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := initPromptAgent("copilot", "/new/snip", "/tmp/filters"); err != nil {
		t.Fatal(err)
	}
	if err := uninstallCopilot(); err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "mine\n")
}
