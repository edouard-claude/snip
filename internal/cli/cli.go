package cli

import (
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"

	"path/filepath"

	"github.com/edouard-claude/snip/internal/config"
	"github.com/edouard-claude/snip/internal/discover"
	"github.com/edouard-claude/snip/internal/display"
	"github.com/edouard-claude/snip/internal/economics"
	"github.com/edouard-claude/snip/internal/engine"
	"github.com/edouard-claude/snip/internal/filter"
	"github.com/edouard-claude/snip/internal/hook"
	"github.com/edouard-claude/snip/internal/hookaudit"
	"github.com/edouard-claude/snip/internal/initcmd"
	"github.com/edouard-claude/snip/internal/inspect"
	"github.com/edouard-claude/snip/internal/learn"
	"github.com/edouard-claude/snip/internal/tee"
	"github.com/edouard-claude/snip/internal/tracking"
	"github.com/edouard-claude/snip/internal/trust"
	"github.com/edouard-claude/snip/internal/verify"
)

// version is set at build time via -ldflags "-X ...". Do not reassign.
var version = "dev"

// Run is the main entry point. Returns exit code. fsys supplies the embedded
// filter set (nil loads none): go:embed cannot reach an internal package, so
// the root package embeds filters/*.yaml and hands it down here.
func Run(args []string, fsys fs.FS) int {
	if len(args) < 2 {
		printUsage()
		return 0
	}

	flags, remaining := ParseFlags(args[1:])

	if flags.Version {
		fmt.Printf("snip v%s\n", version)
		return 0
	}
	if flags.Help || len(remaining) == 0 {
		printUsage()
		return 0
	}

	// A hook-rewritten command carries the plugin config as a flag because
	// the agent's shell does not inherit the hook's environment (#169).
	// Export it so every config.Load* call below sees the plugin layer.
	if flags.PluginConfig != "" {
		_ = os.Setenv("SNIP_PLUGIN_CONFIG", flags.PluginConfig)
	}

	command := remaining[0]
	cmdArgs := remaining[1:]

	// Commands that cannot be proxied: they must run in the parent shell
	// to have any effect. Running them in a subprocess is a silent no-op.
	if reason := unproxyableReason(command); reason != "" {
		display.PrintError(fmt.Sprintf("%s cannot be proxied (%s)", command, reason))
		return 1
	}

	// Built-in commands
	switch command {
	case "hook":
		if len(cmdArgs) > 0 && cmdArgs[0] == "codex" {
			return runHookCodex(fsys)
		}
		if len(cmdArgs) > 0 && cmdArgs[0] == "pi" {
			return runHookPi(fsys)
		}
		if len(cmdArgs) > 0 && cmdArgs[0] == "copilot" {
			return runHookCopilot(fsys)
		}
		if len(cmdArgs) > 0 && cmdArgs[0] == "grok" {
			return runHookGrok(fsys)
		}
		if len(cmdArgs) > 0 && cmdArgs[0] == "antigravity" {
			return runHookAntigravity(fsys)
		}
		return runHook(fsys)

	case "hook-audit":
		if err := hookaudit.Run(cmdArgs); err != nil {
			display.PrintError(err.Error())
			return 1
		}
		return 0

	case "init":
		if err := initcmd.Run(cmdArgs); err != nil {
			display.PrintError(err.Error())
			return 1
		}
		return 0

	case "gain":
		if !tracking.DriverAvailable {
			display.PrintError("gain requires full build (this binary was built with -tags lite)")
			return 1
		}
		cfg, cfgErr := config.Load()
		if cfgErr != nil {
			cfg = config.DefaultConfig()
		}
		dbPath := tracking.DBPath(cfg.Tracking.DBPath)
		tracker, err := tracking.NewTracker(dbPath)
		if err != nil {
			display.PrintError(err.Error())
			return 1
		}
		defer func() { _ = tracker.Close() }()
		if err := display.RunGain(tracker, cfg.Economics, cmdArgs); err != nil {
			display.PrintError(err.Error())
			return 1
		}
		return 0

	case "cc-economics":
		if !tracking.DriverAvailable {
			display.PrintError("cc-economics requires full build (this binary was built with -tags lite)")
			return 1
		}
		cfg, cfgErr := config.Load()
		if cfgErr != nil {
			cfg = config.DefaultConfig()
		}
		dbPath := tracking.DBPath(cfg.Tracking.DBPath)
		tracker, err := tracking.NewTracker(dbPath)
		if err != nil {
			display.PrintError(err.Error())
			return 1
		}
		defer func() { _ = tracker.Close() }()
		if err := economics.Run(tracker, cfg.Economics, cmdArgs); err != nil {
			display.PrintError(err.Error())
			return 1
		}
		return 0

	case "config":
		return runConfigCmd()

	case "discover":
		if err := discover.Run(cmdArgs, fsys); err != nil {
			display.PrintError(err.Error())
			return 1
		}
		return 0

	case "learn":
		if err := learn.Run(cmdArgs); err != nil {
			display.PrintError(err.Error())
			return 1
		}
		return 0

	case "verify":
		return verify.Run(cmdArgs, fsys)

	case "inspect":
		return inspect.Run(cmdArgs)

	case "trust":
		return runTrust(cmdArgs)

	case "untrust":
		return runUntrust(cmdArgs)

	case "run":
		targetCmd, targetArgs, errMsg := parseSeparatorArgs(cmdArgs, "run")
		if errMsg != "" {
			display.PrintError(errMsg)
			return 1
		}
		if reason := unproxyableReason(targetCmd); reason != "" {
			display.PrintError(fmt.Sprintf("%s cannot be proxied (%s)", targetCmd, reason))
			return 1
		}
		return runPipeline(targetCmd, targetArgs, flags, fsys)

	case "check":
		targetCmd, targetArgs, errMsg := parseSeparatorArgs(cmdArgs, "check")
		if errMsg != "" {
			display.PrintError(errMsg)
			return 1
		}
		if reason := unproxyableReason(targetCmd); reason != "" {
			display.PrintError(fmt.Sprintf("%s cannot be proxied (%s)", targetCmd, reason))
			return 1
		}
		return runCheck(targetCmd, targetArgs, flags, fsys)

	case "proxy":
		// Direct passthrough without filtering. The "--" separator is
		// optional (unlike run/check) to keep "snip proxy <cmd>" working.
		if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
			cmdArgs = cmdArgs[1:]
		}
		if len(cmdArgs) == 0 {
			display.PrintError("proxy requires a command argument")
			return 1
		}
		p := &engine.Pipeline{}
		return p.Passthrough(cmdArgs[0], cmdArgs[1:])
	}

	// Filter pipeline
	return runPipeline(command, cmdArgs, flags, fsys)
}

func parseSeparatorArgs(args []string, cmdName string) (string, []string, string) {
	sepIdx := -1
	for i, a := range args {
		if a == "--" {
			sepIdx = i
			break
		}
	}
	if sepIdx < 0 {
		return "", nil, fmt.Sprintf("%s requires -- separator: snip %s -- <command> [args...]", cmdName, cmdName)
	}
	if sepIdx > 0 {
		return "", nil, fmt.Sprintf("%s: unexpected arguments before -- (%s)", cmdName, strings.Join(args[:sepIdx], " "))
	}
	after := args[sepIdx+1:]
	if len(after) == 0 {
		return "", nil, fmt.Sprintf("%s requires a command after --", cmdName)
	}
	return after[0], after[1:], ""
}

// runHook handles the "snip hook" subcommand for Claude Code PreToolUse.
// Always returns 0 (graceful degradation).
func runHook(fsys fs.FS) int {
	snipBin, commands, prefixes, ok := loadHookContext(fsys)
	if !ok {
		return 0
	}
	_ = hook.Run(os.Stdin, os.Stdout, commands, prefixes, snipBin)
	return 0
}

// runHookCodex handles "snip hook codex" — Codex's PreToolUse hook entry.
// Fully attestable commands are rewritten through updatedInput and allowed;
// mixed or unverifiable commands pass through unchanged. Always returns 0
// (graceful degradation).
func runHookCodex(fsys fs.FS) int {
	snipBin, commands, prefixes, ok := loadHookContext(fsys)
	if !ok {
		return 0
	}
	_ = hook.RunCodex(os.Stdin, os.Stdout, commands, prefixes, snipBin)
	return 0
}

// runHookPi handles "snip hook pi" — Pi's PreToolUse hook entry. Pi's
// runtime hook system is provided by the @hsingjui/pi-hooks extension,
// which mirrors Claude Code's hookSpecificOutput format. Always returns 0
// (graceful degradation).
func runHookPi(fsys fs.FS) int {
	snipBin, commands, prefixes, ok := loadHookContext(fsys)
	if !ok {
		return 0
	}
	_ = hook.RunPi(os.Stdin, os.Stdout, commands, prefixes, snipBin)
	return 0
}

// runHookCopilot handles "snip hook copilot" — the GitHub Copilot CLI / VS Code
// PreToolUse hook entry. It parses both the VS Code object shape (tool_input)
// and the Copilot CLI toolArgs shape (an object, or a JSON-encoded string), and
// emits the response envelope the detected host expects: hookSpecificOutput
// (rewrite in updatedInput) for the VS Code object shape, or a flat object whose
// rewrite lives in modifiedArgs for the Copilot CLI shape.
// Always returns 0 (graceful degradation).
func runHookCopilot(fsys fs.FS) int {
	snipBin, commands, prefixes, ok := loadHookContext(fsys)
	if !ok {
		return 0
	}
	_ = hook.RunCopilot(os.Stdin, os.Stdout, commands, prefixes, snipBin)
	return 0
}

// grokDenyExitCode is the exit code Grok Build requires for a PreToolUse deny
// to take effect (exit 0 allows; anything else but 2 is fail-open).
const grokDenyExitCode = 2

// runHookGrok handles "snip hook grok" — Grok Build's PreToolUse hook entry.
// Grok Build cannot rewrite the command in place, so the handler responds with
// a deny + suggested rewrite; the deny only takes effect with exit code 2.
// Every other path returns 0 (graceful degradation: Grok Build hooks are
// fail-open, so the command runs unfiltered).
func runHookGrok(fsys fs.FS) int {
	snipBin, commands, prefixes, ok := loadHookContext(fsys)
	if !ok {
		return 0
	}
	denied, _ := hook.RunGrok(os.Stdin, os.Stdout, commands, prefixes, snipBin)
	if denied {
		return grokDenyExitCode
	}
	return 0
}

// runHookAntigravity handles the "snip hook" subcommand for Antigravity PreToolUse.
// Always returns 0 (graceful degradation).
func runHookAntigravity(fsys fs.FS) int {
	snipBin, commands, prefixes, ok := loadHookContext(fsys)
	if !ok {
		return 0
	}
	_ = hook.RunAntigravity(os.Stdin, os.Stdout, commands, prefixes, snipBin)
	return 0
}

// loadHookContext resolves the snip binary path and loads the filter
// registry. Returns ok=false on any failure so callers can exit 0 silently.
func loadHookContext(fsys fs.FS) (snipBin string, commands []string, prefixes []hook.TransparentPrefix, ok bool) {
	bin, err := os.Executable()
	if err != nil {
		return "", nil, nil, false
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return "", nil, nil, false
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return "", nil, nil, false
	}

	// Plugin layer included: a filter shipped by an agent plugin must be
	// visible here, or its commands would never be rewritten. Project
	// configs stay out of the hook path (no directory walk-up).
	cfg, err := config.LoadWithPlugin()
	if err != nil {
		cfg = config.DefaultConfig()
	}

	filters, err := filter.LoadAll(fsys, cfg.Filters.Dirs())
	if err != nil {
		return "", nil, nil, false
	}

	registry := filter.NewRegistry(filters)
	prefixes = hook.MergeTransparentPrefixes(cfg.Filters.TransparentPrefixes)
	return bin, registry.Commands(), prefixes, true
}

func runPipeline(command string, args []string, flags Flags, fsys fs.FS) int {
	cfg, err := config.Load()
	if err != nil {
		if flags.Verbose > 0 {
			fmt.Fprintf(os.Stderr, "snip: config error: %v, using defaults\n", err)
		}
		cfg = config.DefaultConfig()
	}

	// Load merged plugin+user+project config for filter overrides, bypass,
	// and global limits. Gracefully defaults to user-only if no plugin or
	// .snip/config.toml exists.
	projectCfg, err := config.LoadMerged()
	if err != nil && flags.Verbose > 0 {
		fmt.Fprintf(os.Stderr, "snip: project config error: %v\n", err)
	}
	if projectCfg == nil {
		projectCfg = cfg
	}

	// Merged dirs so plugin-shipped filters load too (plugin < user by name).
	filters, err := filter.LoadAll(fsys, projectCfg.Filters.Dirs())
	if err != nil {
		display.PrintError(fmt.Sprintf("load filters: %v", err))
		return 1
	}

	registry := filter.NewRegistry(filters)

	// Lazy tracker: DB opens on first use (concurrently with command execution)
	var tracker *tracking.Tracker
	if tracking.DriverAvailable {
		dbPath := tracking.DBPath(cfg.Tracking.DBPath)
		tracker = tracking.NewLazyTracker(dbPath)
		defer func() { _ = tracker.Close() }()
	}

	teeCfg := tee.DefaultConfig()
	teeCfg.Enabled = cfg.Tee.Enabled
	teeCfg.Mode = cfg.Tee.Mode
	teeCfg.MaxFiles = cfg.Tee.MaxFiles
	teeCfg.MaxFileSize = cfg.Tee.MaxFileSize
	teeCfg.ProjectMarker = cfg.Tee.ProjectMarker

	pipeline := &engine.Pipeline{
		Registry:            registry,
		Tracker:             tracker,
		TeeConfig:           teeCfg,
		Verbose:             flags.Verbose,
		UltraCompact:        flags.UltraCompact,
		QuietNoFilter:       cfg.Display.QuietNoFilter,
		FilterEnabled:       projectCfg.Filters.Enable,
		Config:              projectCfg,
		TransparentPrefixes: hook.MergeTransparentPrefixes(projectCfg.Filters.TransparentPrefixes),
		TrackUnfiltered:     cfg.Tracking.TrackUnfiltered,
	}

	return pipeline.Run(command, args)
}

func runCheck(command string, args []string, flags Flags, fsys fs.FS) int {
	cfg, err := config.Load()
	if err != nil {
		if flags.Verbose > 0 {
			fmt.Fprintf(os.Stderr, "snip: config error: %v, using defaults\n", err)
		}
		cfg = config.DefaultConfig()
	}

	filters, err := filter.LoadAll(fsys, cfg.Filters.Dirs())
	if err != nil {
		display.PrintError(fmt.Sprintf("load filters: %v", err))
		return 1
	}

	registry := filter.NewRegistry(filters)

	// Same resolution as the pipeline: global options (git -C <dir>) precede
	// the subcommand and are not part of the match (issue #201).
	_, rest := filter.SplitGlobalFlags(command, args)
	subcommand := ""
	filterArgs := rest
	if len(rest) > 0 {
		subcommand = rest[0]
		filterArgs = rest[1:]
	}

	f := registry.Match(command, subcommand, filterArgs)
	if f == nil {
		if registry.HasAnyFilter(command, subcommand) {
			fmt.Println("no filter: excluded by flags")
		} else {
			fmt.Println("no filter")
		}
		return 1
	}

	if !isFilterEnabled(cfg, f.Name) {
		fmt.Printf("filter disabled: %s\n", f.Name)
		return 1
	}

	fmt.Printf("filter: %s\n", f.Name)
	return 0
}

// isFilterEnabled returns whether a filter is enabled. A nil map means all
// enabled; a missing entry defaults to enabled; only explicit false disables.
func isFilterEnabled(cfg *config.Config, name string) bool {
	if cfg.Filters.Enable == nil {
		return true
	}
	enabled, ok := cfg.Filters.Enable[name]
	if !ok {
		return true
	}
	return enabled
}

// runConfigCmd prints the effective merged configuration (plugin < user <
// project) and labels where each layer came from (issue #161).
func runConfigCmd() int {
	cfg, sources, err := config.LoadMergedWithSources()
	if err != nil {
		display.PrintError(err.Error())
		return 1
	}

	fmt.Println("sources:")
	if len(sources) == 0 {
		fmt.Println("  (built-in defaults only)")
	}
	for _, s := range sources {
		status := "applied"
		if !s.Applied {
			status = "ignored: " + s.Reason
		}
		fmt.Printf("  %s: %s (%s)\n", s.Layer, s.Path, status)
	}
	fmt.Println()

	mode := cfg.Mode
	if mode == "" {
		mode = "user"
	}
	fmt.Printf("mode: %s\n", mode)
	fmt.Printf("tracking.db_path: %s\n", cfg.Tracking.DBPath)
	fmt.Printf("tracking.track_unfiltered: %v\n", cfg.Tracking.TrackUnfiltered)
	fmt.Printf("display.color: %v\n", cfg.Display.Color)
	fmt.Printf("display.emoji: %v\n", cfg.Display.Emoji)
	fmt.Printf("display.quiet_no_filter: %v\n", cfg.Display.QuietNoFilter)
	fmt.Printf("display.summary: %v\n", cfg.Display.Summary)
	fmt.Printf("filters.dir: %s\n", strings.Join(cfg.Filters.Dirs(), ", "))
	if len(cfg.Filters.Enable) == 0 {
		fmt.Println("filters.enable: (all enabled)")
	} else {
		names := make([]string, 0, len(cfg.Filters.Enable))
		for k := range cfg.Filters.Enable {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Printf("filters.enable.%s: %v\n", name, cfg.Filters.Enable[name])
		}
	}
	fmt.Printf("filters.global.max_lines: %d\n", cfg.Filters.Global.MaxLines)
	fmt.Printf("filters.global.max_line_length: %d\n", cfg.Filters.Global.MaxLineLength)
	fmt.Printf("filters.global.max_output_bytes: %d\n", cfg.Filters.Global.MaxOutputBytes)
	if len(cfg.Filters.Override) > 0 {
		names := make([]string, 0, len(cfg.Filters.Override))
		for k := range cfg.Filters.Override {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Printf("filters.override.%s: %s\n", name, overrideSummary(cfg.Filters.Override[name]))
		}
	}
	fmt.Printf("filters.bypass.commands: %s\n", listOrNone(cfg.Filters.Bypass.Commands))
	// Built-in prefixes (uv run, poetry run, ...) always apply on top of the
	// configured ones, so "(none)" alone would misstate effective behavior.
	if len(cfg.Filters.TransparentPrefixes) == 0 {
		fmt.Println("filters.transparent_prefixes: (none configured; built-ins always apply)")
	} else {
		fmt.Printf("filters.transparent_prefixes: %s (+ built-ins)\n", strings.Join(cfg.Filters.TransparentPrefixes, ", "))
	}
	fmt.Printf("tee.enabled: %v\n", cfg.Tee.Enabled)
	fmt.Printf("tee.mode: %s\n", cfg.Tee.Mode)
	fmt.Printf("tee.max_files: %d\n", cfg.Tee.MaxFiles)
	fmt.Printf("tee.max_file_size: %d\n", cfg.Tee.MaxFileSize)
	fmt.Printf("tee.project_marker: %s\n", cfg.Tee.ProjectMarker)
	if len(cfg.Economics.Tiers) == 0 {
		fmt.Println("economics.tiers: (built-in defaults)")
	} else {
		names := make([]string, 0, len(cfg.Economics.Tiers))
		for k := range cfg.Economics.Tiers {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Printf("economics.tiers.%s: %g\n", name, cfg.Economics.Tiers[name])
		}
	}
	return 0
}

// overrideSummary renders the non-zero fields of a filter override as
// "key=value" pairs, in the field order of the TOML section.
func overrideSummary(o config.FilterOverride) string {
	var parts []string
	if o.Head > 0 {
		parts = append(parts, fmt.Sprintf("head=%d", o.Head))
	}
	if o.Tail > 0 {
		parts = append(parts, fmt.Sprintf("tail=%d", o.Tail))
	}
	if o.TruncateLines > 0 {
		parts = append(parts, fmt.Sprintf("truncate_lines=%d", o.TruncateLines))
	}
	// Regex values may contain spaces; quote them so field boundaries stay
	// unambiguous.
	if o.KeepLines != "" {
		parts = append(parts, fmt.Sprintf("keep_lines=%q", o.KeepLines))
	}
	if o.RemoveLines != "" {
		parts = append(parts, fmt.Sprintf("remove_lines=%q", o.RemoveLines))
	}
	if o.StreamMode != "" {
		parts = append(parts, "stream_mode="+o.StreamMode)
	}
	if len(parts) == 0 {
		return "(empty)"
	}
	return strings.Join(parts, " ")
}

// listOrNone joins values with commas, or "(none)" for an empty list.
func listOrNone(values []string) string {
	if len(values) == 0 {
		return "(none)"
	}
	return strings.Join(values, ", ")
}

func printUsage() {
	usage := `snip v%s — CLI Token Killer

Usage: snip [flags] <command> [args...]

Commands:
  run             Run command through snip filter pipeline (use -- to separate)
  check           Check if a command would be filtered (use -- to separate)
  <command>       Run command through snip filter pipeline (implicit)
  init            Install agent integration (default: claude-code)
  hook            Handle agent PreToolUse/shell hook
  hook-audit      Show recent hook activity (set SNIP_HOOK_AUDIT=1 to log)
  gain            Show token savings report
  cc-economics    Show financial impact of token savings by API tier
  discover        Scan sessions for missed filter opportunities
  learn           Detect CLI error-correction patterns in sessions
  verify          Run inline filter tests (--require-all to enforce coverage)
  config          Show current configuration
  trust           Trust project-local filter file(s) by SHA-256 hash
  untrust         Remove filter file(s) from the trust store
  proxy           Passthrough without filtering (optional -- separator)
  inspect         Code quality checks for snip's own source
                  --dead-fields   find tagged struct fields never read
                  --append-safety find shared-state append() calls
                  --all           run both checks
                  --json          output as JSON (for CI)

Init flags:
  --agent <name>  Agent to configure:
                  claude-code (default), cursor, codex, pi, windsurf, cline,
                  copilot, gemini, kilocode, antigravity, grok
  --mode <mode>   Integration mode for codex, copilot, grok:
                  hook (default) or prompt (instructions-file injection
                  for releases without PreToolUse hook support)
  --uninstall     Remove snip integration for the agent

Flags:
  -v, -vv      Verbose output (stackable)
  -u            Ultra-compact mode
  --skip-env    Skip environment loading
  --version     Show version
  --help        Show this help

Examples:
  snip run -- git log -10
  snip run -- docker build -t app .
  snip git log -10
  snip go test ./...
  snip gain --daily
  snip gain --weekly
  snip gain --monthly
  snip gain --top 10
  snip gain --history 20
  snip gain --no-truncate
  snip gain --quota
  snip cc-economics
  snip cc-economics --tier sonnet
  snip init
  snip init --agent cursor
  snip init --agent copilot
  snip init --agent gemini
  snip init --agent kilocode
`
	fmt.Printf(usage, version)
}

// unproxyableReason returns a human-readable reason if the command cannot be
// proxied through an external process, or "" if it can.
// Commands are grouped by the shell feature they affect; each group covers
// bash, zsh, and fish builtins that would be a silent no-op in a subprocess.
func unproxyableReason(command string) string {
	switch command {
	case "cd", "chdir", "pushd", "popd":
		return "it must run in the parent shell to change directory"
	case "source", ".":
		return "it must run in the parent shell to execute in the current context"
	case "export", "unset", "alias", "unalias", "readonly", "declare", "typeset", "local", "shift", "read", "mapfile", "readarray", "let", "getopts":
		return "it must run in the parent shell to modify the environment"
	case "set", "shopt", "setopt", "unsetopt", "emulate":
		return "it must run in the parent shell to set shell options"
	case "eval":
		return "it must run in the parent shell to evaluate in current context"
	case "exec":
		return "it must run in the parent shell to replace the current process"
	case "exit", "logout", "return", "break", "continue":
		return "it must run in the parent shell to control flow"
	case "for", "while", "until", "select":
		return "it is a shell keyword construct (use snip on individual commands inside the loop)"
	case "if", "case", "fi", "esac", "then", "elif", "else", "do", "done":
		return "it is a shell keyword construct (use snip on individual commands inside the block)"
	case "wait", "bg", "fg", "disown", "jobs", "suspend":
		return "it must run in the parent shell to access the job table"
	case "bindkey", "bind", "complete", "compopt", "compinit", "zstyle", "autoload", "zmodload", "enable", "disable", "abbr", "functions", "hash", "trap", "umask", "ulimit":
		return "it must run in the parent shell to configure the shell"
	}
	return ""
}

// runTrust handles the "snip trust [path]" subcommand.
func runTrust(args []string) int {
	var paths []string

	if len(args) == 0 {
		// Default: trust all YAML files in .snip/filters/ relative to cwd
		cwd, err := os.Getwd()
		if err != nil {
			display.PrintError(fmt.Sprintf("get working directory: %v", err))
			return 1
		}
		dir := filepath.Join(cwd, ".snip", "filters")
		found, err := trust.FindFilterFiles(dir)
		if err != nil {
			display.PrintError(fmt.Sprintf("find filters in %s: %v", dir, err))
			return 1
		}
		if len(found) == 0 {
			display.PrintError(fmt.Sprintf("no YAML filter files found in %s", dir))
			return 1
		}
		paths = found
	} else {
		for _, arg := range args {
			info, err := os.Stat(arg)
			if err != nil {
				display.PrintError(fmt.Sprintf("stat %s: %v", arg, err))
				return 1
			}
			if info.IsDir() {
				found, err := trust.FindFilterFiles(arg)
				if err != nil {
					display.PrintError(fmt.Sprintf("find filters in %s: %v", arg, err))
					return 1
				}
				paths = append(paths, found...)
			} else {
				paths = append(paths, arg)
			}
		}
	}

	if len(paths) == 0 {
		display.PrintError("no filter files to trust")
		return 1
	}

	store, err := trust.Load()
	if err != nil {
		display.PrintError(err.Error())
		return 1
	}

	results, err := trust.Trust(store, paths)
	if err != nil {
		display.PrintError(err.Error())
		return 1
	}

	if err := trust.Save(store); err != nil {
		display.PrintError(err.Error())
		return 1
	}

	for _, r := range results {
		fmt.Printf("trusted: %s (sha256:%s)\n", r.Path, r.Hash)
	}
	return 0
}

// runUntrust handles the "snip untrust [path]" subcommand.
func runUntrust(args []string) int {
	var paths []string

	if len(args) == 0 {
		// Default: untrust all YAML files in .snip/filters/ relative to cwd
		cwd, err := os.Getwd()
		if err != nil {
			display.PrintError(fmt.Sprintf("get working directory: %v", err))
			return 1
		}
		dir := filepath.Join(cwd, ".snip", "filters")
		found, err := trust.FindFilterFiles(dir)
		if err != nil {
			display.PrintError(fmt.Sprintf("find filters in %s: %v", dir, err))
			return 1
		}
		if len(found) == 0 {
			display.PrintError(fmt.Sprintf("no YAML filter files found in %s", dir))
			return 1
		}
		paths = found
	} else {
		for _, arg := range args {
			info, err := os.Stat(arg)
			if err != nil {
				// File might not exist on disk but could still be in the trust store
				abs, absErr := filepath.Abs(arg)
				if absErr == nil {
					paths = append(paths, abs)
				}
				continue
			}
			if info.IsDir() {
				found, err := trust.FindFilterFiles(arg)
				if err != nil {
					display.PrintError(fmt.Sprintf("find filters in %s: %v", arg, err))
					return 1
				}
				paths = append(paths, found...)
			} else {
				paths = append(paths, arg)
			}
		}
	}

	if len(paths) == 0 {
		display.PrintError("no filter files to untrust")
		return 1
	}

	store, err := trust.Load()
	if err != nil {
		display.PrintError(err.Error())
		return 1
	}

	removed, err := trust.Untrust(store, paths)
	if err != nil {
		display.PrintError(err.Error())
		return 1
	}

	if err := trust.Save(store); err != nil {
		display.PrintError(err.Error())
		return 1
	}

	if len(removed) == 0 {
		fmt.Println("no matching entries found in trust store")
		return 0
	}

	for _, p := range removed {
		fmt.Printf("untrusted: %s\n", p)
	}
	return 0
}

// Version returns the current version string.
func Version() string {
	return version
}

// BuildCommandString joins command and args for display.
func BuildCommandString(command string, args []string) string {
	if len(args) == 0 {
		return command
	}
	return command + " " + strings.Join(args, " ")
}
