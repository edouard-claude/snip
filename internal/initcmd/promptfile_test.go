package initcmd

import (
	"os"
	"strings"
	"testing"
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
