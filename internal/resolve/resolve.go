// Package resolve locates the filter that applies to a command line, and is the
// one implementation of that decision: the CLI's pipeline and the public
// pkg/filter API both call it, so a program embedding snip picks the same
// filter the snip binary would.
//
// Resolution is pure. It reads the registry and the transparent-prefix table
// and nothing else: no config, no package.json, no process state.
package resolve

import (
	"path/filepath"
	"strings"

	"github.com/edouard-claude/snip/internal/filter"
	"github.com/edouard-claude/snip/internal/hook"
)

// Match returns the filter for command and args. The global options a command
// accepts before its subcommand (git -C <dir> status) are split off first, so
// the subcommand match sees the subcommand rather than the option (issue #201):
// leading holds them, for the caller to replay in front of the subcommand at
// execution time, and rest is args without them.
func Match(reg *filter.Registry, command string, args []string) (f *filter.Filter, leading, rest []string) {
	leading, rest = filter.SplitGlobalFlags(command, args)
	subcommand, filterArgs := splitFirstArg(rest)
	return reg.Match(command, subcommand, filterArgs), leading, rest
}

// splitFirstArg returns the first arg (the subcommand) and the remaining args.
// Both are empty for a no-argument command.
func splitFirstArg(args []string) (first string, rest []string) {
	if len(args) > 0 {
		return args[0], args[1:]
	}
	return "", nil
}

// UnwrapTransparent detects a transparent runner prefix (e.g. "uv run") at the
// head of command+args and locates the inner command so its filter applies
// while the full wrapper still executes. It returns the inner command token,
// the inner command's own args, and the runner tokens within args that precede
// the inner command (e.g. ["run", "--python", "3.12"]). ok is false when no
// prefix matches or the first non-flag token is not a known snip command — fail
// closed, mirroring the hook's LocateInner so an argument is never mistaken for
// the inner command.
func UnwrapTransparent(reg *filter.Registry, prefixes []hook.TransparentPrefix, command string, args []string) (inner string, innerArgs, runnerArgs []string, ok bool) {
	full := make([]string, 0, len(args)+1)
	full = append(full, command)
	full = append(full, args...)

	for _, tp := range prefixes {
		pre := strings.Fields(tp.Prefix)
		if len(pre) == 0 || len(full) <= len(pre) || !prefixMatches(full, pre) {
			continue
		}
		for i := len(pre); i < len(full); i++ {
			t := full[i]
			if strings.HasPrefix(t, "-") {
				if !tp.SkipFlags {
					break // flag before the inner command: fail closed for this prefix
				}
				if tp.ValueFlags[t] && !strings.Contains(t, "=") {
					i++ // value-taking flag also consumes the next token
				}
				continue
			}
			// HasAnyFilterForCommand base-normalizes the token, so a path- or
			// ./-qualified inner command still matches its filter.
			if reg.HasAnyFilterForCommand(t) {
				// full[0] is command, so the args index is i-1.
				return t, full[i+1:], args[:i-1], true
			}
			break // first non-flag token is not a known command: fail closed
		}
	}
	return "", nil, nil, false
}

// prefixMatches reports whether full begins with the prefix tokens, comparing
// the leading runner by base name so /usr/bin/uv still matches the "uv" prefix.
func prefixMatches(full, pre []string) bool {
	if filepath.Base(full[0]) != pre[0] {
		return false
	}
	for i := 1; i < len(pre); i++ {
		if full[i] != pre[i] {
			return false
		}
	}
	return true
}

// Lookup returns the filter that applies to command and args, resolved the way
// the CLI resolves it: a transparent runner prefix is unwrapped first (the
// inner command's filter wins over the runner's own, issues #95 and #202), then
// the command itself is matched with its global options split off.
//
// A prefix whose inner command has no matching filter falls through to the
// command itself, exactly as Pipeline.Run does.
func Lookup(reg *filter.Registry, prefixes []hook.TransparentPrefix, command string, args []string) (*filter.Filter, bool) {
	if len(prefixes) > 0 {
		if inner, innerArgs, _, ok := UnwrapTransparent(reg, prefixes, command, args); ok {
			if f, _, _ := Match(reg, inner, innerArgs); f != nil {
				return f, true
			}
		}
	}
	f, _, _ := Match(reg, command, args)
	return f, f != nil
}
