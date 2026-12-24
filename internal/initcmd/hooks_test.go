package initcmd

import (
	"path/filepath"
	"testing"
)

func TestIsSnipCommand(t *testing.T) {
	tests := []struct {
		command, sub string
		want         bool
	}{
		{"snip hook", "hook", true},
		{"/usr/local/bin/snip hook", "hook", true},
		{"C:/Users/me/bin/snip.exe hook", "hook", true},
		{"C:/Program Files/snip/snip.exe hook", "hook", true},
		{`"C:\Program Files\snip\snip.exe" hook antigravity`, "hook antigravity", true},
		{`"C:\\Users\\me\\snip.exe" hook codex`, "hook codex", true},
		{`'/Users/a b/snip' hook pi`, "hook pi", true},
		{"SNIP_HOOK_AUDIT=1 /usr/local/bin/snip hook", "hook", true},
		{"/home/me/.claude/hooks/snip-rewrite.sh", "hook", true},
		{"/usr/local/bin/mysnip hook", "hook", false},
		{"/opt/snip/audit hook", "hook", false},
		{"/usr/bin/other-tool hook codex", "hook codex", false},
		{"/usr/local/bin/snip hook-audit", "hook", false},
		{"/usr/local/bin/snip hook codex", "hook", false},
		{"/usr/local/bin/snip hook && /usr/bin/audit-log", "hook", false},
		{"/usr/bin/audit-log && /usr/local/bin/snip hook", "hook", false},
		{`echo "remember to run snip hook"`, "hook", false},
		{"/home/me/my-snip-rewrite.sh", "hook", false},
		{"", "hook", false},
	}
	for _, tt := range tests {
		if got := isSnipCommand(tt.command, tt.sub); got != tt.want {
			t.Errorf("isSnipCommand(%q, %q) = %v, want %v", tt.command, tt.sub, got, tt.want)
		}
	}
}

func TestSnipExeInstalledOnceAndRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const command = "C:/Users/me/bin/snip.exe hook"
	for range 2 {
		if err := patchClaudeSettings(path, command); err != nil {
			t.Fatal(err)
		}
	}
	groups := readSettings(t, path)["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(groups) != 1 {
		t.Fatalf("got %d matcher groups, want 1", len(groups))
	}
	if err := unpatchClaudeSettings(path); err != nil {
		t.Fatal(err)
	}
	if settings := readSettings(t, path); settings["hooks"] != nil {
		t.Errorf("snip.exe hook left behind: %v", settings["hooks"])
	}
}
