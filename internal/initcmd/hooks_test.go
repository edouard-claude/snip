package initcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

// Every installer that merges into a file the user also edits.
var mergingInstallers = []struct {
	name, command, matcher, section, event string
	patch                                  func(path, command string) error
	unpatch                                func(path string) error
}{
	{"claude", "/new/snip hook", "Bash", "hooks", "PreToolUse", patchClaudeSettings, unpatchClaudeSettings},
	{"cursor", "/new/snip hook", ".*", "hooks", "beforeShellExecution", patchCursorHooks, unpatchCursorHooks},
	{"codex", "/new/snip hook codex", "Bash", "hooks", "PreToolUse", patchCodexHooks, unpatchCodexHooks},
	{"pi", "/new/snip hook pi", piMatcher, "hooks", "PreToolUse", patchPiSettings, unpatchPiSettings},
	{"antigravity", "/new/snip hook antigravity", "run_command", "snip-hooks", "PreToolUse", patchAntigravityHooks, unpatchAntigravityHooks},
}

func TestUserHooksSurviveInitAndUninstall(t *testing.T) {
	// {M} is the agent's matcher, {S} snip's old hook, {N} the one init writes.
	tests := []struct {
		name, before, afterInit, afterUninstall string
	}{
		{
			name:           "user hook after snip",
			before:         `[{"matcher":"{M}","hooks":[{S},{"command":"audit"}]}]`,
			afterInit:      `[{"matcher":"{M}","hooks":[{N},{"command":"audit"}]}]`,
			afterUninstall: `[{"matcher":"{M}","hooks":[{"command":"audit"}]}]`,
		},
		{
			name:           "user hook before snip, under the user's matcher",
			before:         `[{"matcher":"Mine","hooks":[{"command":"audit"},{S}]}]`,
			afterInit:      `[{"matcher":"Mine","hooks":[{"command":"audit"},{N}]}]`,
			afterUninstall: `[{"matcher":"Mine","hooks":[{"command":"audit"}]}]`,
		},
		{
			name:           "duplicates",
			before:         `[{"matcher":"{M}","hooks":[{S}]},{"matcher":"{M}","hooks":[{S},{S}]},{"matcher":"Mine","hooks":[{"command":"audit"}]}]`,
			afterInit:      `[{"matcher":"{M}","hooks":[{N}]},{"matcher":"Mine","hooks":[{"command":"audit"}]}]`,
			afterUninstall: `[{"matcher":"Mine","hooks":[{"command":"audit"}]}]`,
		},
		{
			name:           "the entry under snip's matcher is the one kept",
			before:         `[{"matcher":"Mine","hooks":[{S},{"command":"audit"}]},{"matcher":"{M}","hooks":[{S}]}]`,
			afterInit:      `[{"matcher":"Mine","hooks":[{"command":"audit"}]},{"matcher":"{M}","hooks":[{N}]}]`,
			afterUninstall: `[{"matcher":"Mine","hooks":[{"command":"audit"}]}]`,
		},
		{
			name:           "user groups without snip",
			before:         `[{"matcher":"Mine","hooks":[]},{"matcher":"{M}","hooks":[{"command":"/opt/snip/audit hook"}]}]`,
			afterInit:      `[{"matcher":"Mine","hooks":[]},{"matcher":"{M}","hooks":[{"command":"/opt/snip/audit hook"}]},{"matcher":"{M}","hooks":[{N}]}]`,
			afterUninstall: `[{"matcher":"Mine","hooks":[]},{"matcher":"{M}","hooks":[{"command":"/opt/snip/audit hook"}]}]`,
		},
	}
	for _, in := range mergingInstallers {
		for _, tt := range tests {
			t.Run(in.name+"/"+tt.name, func(t *testing.T) {
				old := strings.Replace(in.command, "/new/", "/old/", 1)
				r := strings.NewReplacer("{M}", in.matcher,
					"{S}", `{"type":"command","command":"`+old+`","timeout":5}`,
					"{N}", `{"type":"command","command":"`+in.command+`","timeout":5}`)
				// A fresh group has none of the user's keys.
				if tt.name == "user groups without snip" {
					r = strings.NewReplacer("{M}", in.matcher, "{N}", `{"type":"command","command":"`+in.command+`"}`)
				}
				file := func(groups string) string {
					return `{"env":{"A":"1"},"` + in.section + `":{"Stop":[],"` + in.event + `":` + r.Replace(groups) + `}}`
				}
				path := filepath.Join(t.TempDir(), "settings.json")
				if err := os.WriteFile(path, []byte(file(tt.before)), 0o600); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := in.patch(path, in.command); err != nil {
						t.Fatal(err)
					}
					assertJSON(t, path, file(tt.afterInit))
				}
				if err := in.unpatch(path); err != nil {
					t.Fatal(err)
				}
				assertJSON(t, path, file(tt.afterUninstall))
			})
		}
	}
}

func TestUninstallWithoutSnipLeavesFileUntouched(t *testing.T) {
	for _, in := range mergingInstallers {
		t.Run(in.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			before := `{"` + in.section + `": {"` + in.event + `": []}, "z": 1, "a": "x && y"}`
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := in.unpatch(path); err != nil {
				t.Fatal(err)
			}
			if after, _ := os.ReadFile(path); string(after) != before {
				t.Errorf("file rewritten: %s", after)
			}
		})
	}
}

func assertJSON(t *testing.T, path, want string) {
	t.Helper()
	var expected map[string]any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("bad expectation %s: %v", want, err)
	}
	if got := readSettings(t, path); !reflect.DeepEqual(got, expected) {
		out, _ := json.Marshal(got)
		t.Errorf("got  %s\nwant %s", out, want)
	}
}
