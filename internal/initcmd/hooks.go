package initcmd

import (
	"path"
	"strings"
)

// isSnipCommand reports whether command runs sub ("hook", "hook codex", ...)
// with snip. The program has to be snip itself, under its own name or the name
// of the running binary: a path or argument that only contains the word, or a
// command with something added after it, belongs to the user.
func isSnipCommand(command, sub string) bool {
	command = strings.TrimSpace(strings.NewReplacer(`"`, "", `'`, "", `\`, "/").Replace(command))
	if sub == claudeHookSubcommand && path.Base(command) == legacyHookFile {
		return true
	}
	program, ok := strings.CutSuffix(command, " "+sub)
	if !ok || strings.ContainsAny(program, ";|\n") || strings.Contains(program, "&&") {
		return false
	}
	name := program[strings.LastIndex(program, "/")+1:]
	if name == "snip" || name == "snip.exe" {
		return true
	}
	self, err := resolveSnipBin()
	return err == nil && name == path.Base(self)
}

// isSnipEntry reports whether a matcher group holds a snip hook.
func isSnipEntry(entry any, sub string) bool {
	m, _ := entry.(map[string]any)
	hooks, _ := m["hooks"].([]any)
	for _, h := range hooks {
		if isSnipHook(h, sub) {
			return true
		}
	}
	return false
}

// isSnipHook reports whether a single hook of a matcher group is snip's.
func isSnipHook(h any, sub string) bool {
	m, _ := h.(map[string]any)
	command, _ := m["command"].(string)
	return isSnipCommand(command, sub)
}
