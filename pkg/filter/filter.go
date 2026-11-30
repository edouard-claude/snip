// Package filter parses snip's declarative YAML filters and resolves which one
// applies to a command line, for Go programs that capture command output
// themselves and want snip's filtering applied to it.
//
// Filters are data, not code: the same YAML files the snip binary ships and
// reads (a name, a match block, a pipeline of actions). This package adds no
// format of its own — [github.com/edouard-claude/snip/filters.FS] is the built-in set —
// and the snip binary reaches the same code through internal/, so a command line
// resolves to the same filter either way.
//
// # Experimental
//
// This package and [github.com/edouard-claude/snip/pkg/engine] may change in a
// minor release until snip reaches v1. Pin the module version if that matters.
//
// # What this package does not do
//
// Loading and looking up are the pure half of the binary's job. Config files
// (overrides, global limits, bypass lists, per-filter enable) are the CLI's;
// so is resolving `npm run <script>` to the script's command, which reads
// package.json from the working directory — an embedding program owns its
// working directory, and should resolve that itself.
//
// # Arguments are not injected
//
// The snip binary runs the command and injects the flags a filter is written
// for: git-status gets --porcelain, pytest gets --tb=line -q. Nothing here runs
// anything, so nothing is injected: [Lookup] matches the command line as typed,
// and the caller runs it. [Filter] exposes Inject, the arguments the CLI would
// have added, and the caller should add them too — engine.Apply otherwise sees
// output the pipeline was not written for. Note the consequence for matching: a
// filter can exclude its own injected flag (git-status excludes --porcelain),
// so `git status` matches and `git status --porcelain` does not, exactly as in
// the CLI.
package filter

import (
	"io/fs"

	snipfilter "github.com/edouard-claude/snip/internal/filter"
	"github.com/edouard-claude/snip/internal/hook"
	"github.com/edouard-claude/snip/internal/resolve"
)

// Filter is one parsed filter: its name, the command line it matches, the
// arguments the CLI injects (Inject, which a caller has to supply itself) and
// the pipeline to run over the output. It is exactly the type the snip binary
// uses, so the YAML shape is the documented one (see the repository's
// filters/*.yaml).
type Filter = snipfilter.Filter

// LoadEmbedded parses every YAML filter in fsys. Pass the built-in set's
// [github.com/edouard-claude/snip/filters.FS], not the root package: importing
// the root package links the CLI and its SQLite driver. A nil fsys loads
// nothing and is not an error.
func LoadEmbedded(fsys fs.FS) ([]Filter, error) {
	return snipfilter.LoadEmbedded(fsys)
}

// LoadUserFilters parses the YAML filters in dir, e.g. ~/.config/snip/filters.
// A missing directory yields no filters and no error. Invalid files are skipped
// with a warning on stderr, as in the CLI.
func LoadUserFilters(dir string) ([]Filter, error) {
	return snipfilter.LoadUserFilters(dir)
}

// LoadAll loads fsys plus every directory in userDirs, merging by name: a later
// directory overrides an earlier one, and any user filter overrides the
// embedded filter of the same name. Directories outside ~/.config/snip are
// checked against snip's trust store (<home>/.config/snip/trusted.json, the
// CLI's own file — there is no way to pass another) and untrusted files are
// skipped, so a project-local filter only loads once `snip trust` has hashed it.
func LoadAll(fsys fs.FS, userDirs []string) ([]Filter, error) {
	return snipfilter.LoadAll(fsys, userDirs)
}

// Lookup returns the filter snip would apply to command with args, and false
// when no filter matches.
//
// It resolves the way the binary does: a transparent runner prefix is unwrapped
// first, so `uv run pytest` resolves to the pytest filter rather than to a
// filter on uv (issues #95, #202), and a command's global options are skipped
// before the subcommand is matched, so `git -C ../repo status` resolves to
// git-status (issue #201). Built-in prefixes only; see [LookupWithPrefixes] for
// the user-configured ones a config file would add.
//
// A filter excluded by its own flag rules (git-log with --stat, git-status with
// --porcelain) does not match, exactly as in the CLI: Lookup reports the filter
// that would run, not the one that would have applied to a plainer command
// line. Nothing is injected either — see the package doc.
func Lookup(filters []Filter, command string, args []string) (*Filter, bool) {
	return LookupWithPrefixes(filters, nil, command, args)
}

// LookupWithPrefixes is [Lookup] with extra transparent runner prefixes on top
// of the built-in ones, the way the config key transparent_prefixes does. Each
// entry is the literal wrapper, e.g. "docker exec ctr".
func LookupWithPrefixes(filters []Filter, prefixes []string, command string, args []string) (*Filter, bool) {
	return resolve.Lookup(snipfilter.NewRegistry(filters), hook.MergeTransparentPrefixes(prefixes), command, args)
}
