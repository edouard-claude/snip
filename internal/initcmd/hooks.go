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

// setSnipHook makes command the only snip hook in the matcher groups. The
// entry is updated where it sits, preferring one already under matcher, so the
// user's hooks in the same group stay. A group is added when snip has none.
func setSnipHook(groups []any, matcher, command, sub string) []any {
	var group, entry map[string]any
	at := noHook
	for i, g := range groups {
		m, _ := g.(map[string]any)
		hooks, _ := m["hooks"].([]any)
		for j, h := range hooks {
			if isSnipHook(h, sub) && (group == nil || (group["matcher"] != matcher && m["matcher"] == matcher)) {
				group, entry, at = m, h.(map[string]any), [2]int{i, j}
			}
		}
	}
	if group == nil {
		return append(groups, map[string]any{
			"matcher": matcher,
			"hooks":   []any{map[string]any{"type": "command", "command": command}},
		})
	}
	entry["type"], entry["command"] = "command", command
	groups, _ = removeSnipHooks(groups, sub, at)
	// The matcher is snip's to set only while no other hook depends on it.
	if len(group["hooks"].([]any)) == 1 {
		group["matcher"] = matcher
	}
	return groups
}

// noHook is the keep argument of removeSnipHooks when no snip hook is kept.
var noHook = [2]int{-1, -1}

// removeSnipHooks takes snip's hooks out of the matcher groups, except the one
// at keep (group index, hook index). A group is dropped only if that leaves it
// with no hook. It reports whether anything was removed.
func removeSnipHooks(groups []any, sub string, keep [2]int) (rest []any, removed bool) {
	for i, g := range groups {
		m, _ := g.(map[string]any)
		hooks, _ := m["hooks"].([]any)
		var others []any
		for j, h := range hooks {
			if keep == [2]int{i, j} || !isSnipHook(h, sub) {
				others = append(others, h)
			}
		}
		if len(others) < len(hooks) {
			removed = true
			if len(others) == 0 {
				continue
			}
			m["hooks"] = others
		}
		rest = append(rest, g)
	}
	return rest, removed
}

// isSnipHook reports whether a single hook of a matcher group is snip's.
func isSnipHook(h any, sub string) bool {
	m, _ := h.(map[string]any)
	command, _ := m["command"].(string)
	return isSnipCommand(command, sub)
}
