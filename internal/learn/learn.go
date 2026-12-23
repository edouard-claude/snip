package learn

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edouard-claude/snip/internal/config"
	"github.com/edouard-claude/snip/internal/hook"
)

// sessionLine represents a single JSONL entry from a Claude Code session file.
type sessionLine struct {
	Type    string `json:"type"`
	Message *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

// contentItem represents one element of the message content array.
type contentItem struct {
	Type      string          `json:"type"`
	Name      string          `json:"name,omitempty"`
	ID        string          `json:"id,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Content   stringOrArray   `json:"content,omitempty"`
	IsError   *bool           `json:"is_error,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
}

// stringOrArray handles the content field which can be a string or an array.
type stringOrArray struct {
	Value string
}

func (s *stringOrArray) UnmarshalJSON(data []byte) error {
	// Try string first
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		s.Value = str
		return nil
	}
	// Try array of objects with text field
	var items []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &items); err == nil {
		var parts []string
		for _, item := range items {
			if item.Text != "" {
				parts = append(parts, item.Text)
			}
		}
		s.Value = strings.Join(parts, "\n")
		return nil
	}
	return nil
}

// bashInput holds the command field from a Bash tool_use input.
type bashInput struct {
	Command string `json:"command"`
}

// notRunMarkers identify tool results for commands that never executed: the
// user rejected the call or interrupted the turn. They are flagged is_error,
// but nothing failed, so such an entry is neither a failure nor a fix.
var notRunMarkers = []string{
	"The user doesn't want to proceed with this tool use",
	"[Request interrupted by user",
}

// commandEntry represents a Bash command extracted from a session with its result.
type commandEntry struct {
	Command   string // full command string
	BaseCmd   string // extracted base command name
	ToolUseID string // tool_use id for matching results
	Output    string // tool result content (if found)
	IsError   bool   // whether the tool result indicated an error
	HasResult bool   // whether a result was matched
	NotRun    bool   // whether the command was rejected or interrupted
	Timestamp string // timestamp from the JSONL entry
}

// ErrorPattern represents a detected error-correction pattern.
type ErrorPattern struct {
	BaseCommand  string // base command name (e.g. "go", "git")
	ErrorCommand string // the command that failed
	ErrorOutput  string // truncated error output
	FixCommand   string // the command that succeeded
	Count        int    // number of times this pattern occurred
}

// PatternGroup aggregates similar error patterns by base command.
type PatternGroup struct {
	BaseCommand string
	Patterns    []ErrorPattern
	TotalCount  int
}

// Result holds the learn analysis output.
type Result struct {
	SessionsScanned int
	TotalErrors     int
	Groups          []PatternGroup
}

// Options configures the learn scan.
type Options struct {
	Since    int  // days (default 30)
	Generate bool // write rules file
	All      bool // scan all projects
}

// errorIndicators are substrings that suggest a command output contains an error.
var errorIndicators = []string{
	"command not found",
	"No such file or directory",
	"permission denied",
	"Permission denied",
	"Error:",
	"error:",
	"FAIL",
	"FATAL",
	"fatal:",
	"panic:",
	"cannot find",
	"not found",
	"undefined:",
	"syntax error",
	"SyntaxError",
	"TypeError",
	"ReferenceError",
	"ModuleNotFoundError",
	"ImportError",
	"ERESOLVE",
	"ENOENT",
	"exit status",
	"compilation failed",
	"build failed",
}

// Run executes the learn command with the given CLI args.
func Run(args []string) error {
	opts := parseArgs(args)

	projectDirs, err := findProjectDirs(opts)
	if err != nil {
		return fmt.Errorf("find project dirs: %w", err)
	}

	if len(projectDirs) == 0 {
		fmt.Fprintln(os.Stderr, "snip learn: no Claude Code session directories found")
		return nil
	}

	cutoff := time.Now().AddDate(0, 0, -opts.Since)
	result := scan(projectDirs, cutoff)
	printResult(result)

	if opts.Generate {
		return generateRules(result)
	}

	if !opts.Generate && result.TotalErrors > 0 {
		fmt.Println("Use --generate to create .claude/rules/cli-corrections.md")
	}

	return nil
}

// parseArgs extracts flags from args.
func parseArgs(args []string) Options {
	opts := Options{Since: 30}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--since":
			if i+1 < len(args) {
				n := 0
				for _, c := range args[i+1] {
					if c >= '0' && c <= '9' {
						n = n*10 + int(c-'0')
					} else {
						break
					}
				}
				if n > 0 {
					opts.Since = n
				}
				i++
			}
		case "--generate":
			opts.Generate = true
		case "--all":
			opts.All = true
		}
	}
	return opts
}

// cwdToProjectName converts a working directory path to the Claude Code
// project directory name format: every non-alphanumeric rune becomes a dash.
func cwdToProjectName(cwd string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, cwd)
}

// findProjectDirs returns the list of Claude Code project directories to scan.
func findProjectDirs(opts Options) ([]string, error) {
	base := config.ClaudeProjectsDir()
	if base == "" {
		return nil, nil
	}

	if opts.All {
		entries, err := os.ReadDir(base)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, fmt.Errorf("read projects dir: %w", err)
		}
		var dirs []string
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(base, e.Name()))
			}
		}
		return dirs, nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("get working directory: %w", err)
	}
	projectName := cwdToProjectName(cwd)
	projectDir := filepath.Join(base, projectName)
	if _, err := os.Stat(projectDir); os.IsNotExist(err) {
		return nil, nil
	}
	return []string{projectDir}, nil
}

// findSessionFiles returns all JSONL files under the given project directories,
// including subagent files nested in session subdirectories.
func findSessionFiles(projectDirs []string) []string {
	var files []string
	for _, dir := range projectDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				files = append(files, path)
			}
			if e.IsDir() {
				subagentDir := filepath.Join(path, "subagents")
				subEntries, err := os.ReadDir(subagentDir)
				if err != nil {
					continue
				}
				for _, se := range subEntries {
					if !se.IsDir() && strings.HasSuffix(se.Name(), ".jsonl") {
						files = append(files, filepath.Join(subagentDir, se.Name()))
					}
				}
			}
		}
	}
	return files
}

// scan processes all session files and detects error-correction patterns.
func scan(projectDirs []string, cutoff time.Time) Result {
	files := findSessionFiles(projectDirs)

	allPatterns := make(map[string][]ErrorPattern)
	sessions := 0
	totalErrors := 0

	for _, file := range files {
		entries := extractCommandEntries(file, cutoff)
		if len(entries) == 0 {
			continue
		}
		sessions++

		patterns := detectPatterns(entries)
		totalErrors += len(patterns)
		for _, p := range patterns {
			allPatterns[p.BaseCommand] = append(allPatterns[p.BaseCommand], p)
		}
	}

	// Aggregate patterns by base command and similar error messages
	groups := aggregatePatterns(allPatterns)

	return Result{
		SessionsScanned: sessions,
		TotalErrors:     totalErrors,
		Groups:          groups,
	}
}

// extractCommandEntries reads a JSONL file and returns an ordered list of
// command entries with their results. It correlates tool_use and tool_result
// entries by tool_use_id.
func extractCommandEntries(path string, cutoff time.Time) []commandEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var entries []commandEntry
	// Map tool_use_id to index in entries slice for result matching
	idToIndex := make(map[string]int)

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 256*1024), 2*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()

		var sl sessionLine
		if err := json.Unmarshal(line, &sl); err != nil {
			continue
		}

		if sl.Message == nil {
			continue
		}

		// Check timestamp
		if sl.Timestamp != "" {
			ts, err := time.Parse(time.RFC3339Nano, sl.Timestamp)
			if err == nil && ts.Before(cutoff) {
				continue
			}
		}

		var content []contentItem
		if err := json.Unmarshal(sl.Message.Content, &content); err != nil {
			continue
		}

		for _, item := range content {
			switch {
			case item.Type == "tool_use" && item.Name == "Bash":
				var bi bashInput
				if err := json.Unmarshal(item.Input, &bi); err != nil || bi.Command == "" {
					continue
				}
				entry := commandEntry{
					Command:   bi.Command,
					BaseCmd:   extractBaseCommand(bi.Command),
					ToolUseID: item.ID,
					Timestamp: sl.Timestamp,
				}
				idToIndex[item.ID] = len(entries)
				entries = append(entries, entry)

			case item.Type == "tool_result" && item.ToolUseID != "":
				idx, ok := idToIndex[item.ToolUseID]
				if !ok {
					continue
				}
				entries[idx].HasResult = true
				entries[idx].Output = item.Content.Value
				entries[idx].IsError = resultIsError(item)
				entries[idx].NotRun = isNotRun(item.Content.Value)
			}
		}
	}

	return dropNotRun(entries)
}

// resultIsError reports whether a tool result describes a failed command. The
// explicit is_error flag is authoritative when present; the output heuristic is
// only a fallback, because it cannot tell a failure from a command that merely
// prints an error message (a grep hit, a file listing).
func resultIsError(item contentItem) bool {
	if item.IsError != nil {
		return *item.IsError
	}
	return looksLikeError(item.Content.Value)
}

// isNotRun reports whether a tool result means the command never executed.
func isNotRun(output string) bool {
	for _, marker := range notRunMarkers {
		if strings.Contains(output, marker) {
			return true
		}
	}
	return false
}

// dropNotRun removes the commands that never executed, keeping session order.
func dropNotRun(entries []commandEntry) []commandEntry {
	kept := entries[:0]
	for _, e := range entries {
		if !e.NotRun {
			kept = append(kept, e)
		}
	}
	return kept
}

// navigationPrefixes are commands that only move around or set up the shell.
// They carry no failure of their own, so attributing an error to them hides
// the command that actually ran (e.g. "cd /path && npx ..." is about npx).
var navigationPrefixes = map[string]bool{
	"cd":     true,
	"pushd":  true,
	"popd":   true,
	"export": true,
	"source": true,
	".":      true,
}

// extractBaseCommand parses a shell command string to extract the base command
// name. It walks past leading segments that carry no command, so a chained
// command reports the tool that really ran rather than its shell scaffolding.
// The walk crosses newlines only while no command has been seen yet, which
// keeps heredoc bodies out: they always follow the command that opens them.
func extractBaseCommand(cmd string) string {
	var first string
	rest := cmd
	for {
		segment := hook.ExtractFirstSegment(rest)
		base := segmentBase(segment)
		if isCommandName(base) {
			if first == "" {
				first = base
			}
			if !navigationPrefixes[base] {
				return base
			}
		}
		if len(segment) >= len(rest) {
			break
		}
		rest = strings.TrimLeft(rest[len(segment):], ";|&\n \t")
		if rest == "" {
			break
		}
	}

	// Every segment was scaffolding: keep the first one rather than nothing.
	return first
}

// segmentBase reduces a single command segment to its executable name, or to
// the empty string when the segment holds no command at all.
func segmentBase(segment string) string {
	_, _, bareCmd := hook.ParseSegment(segment)
	base := hook.BaseCommand(bareCmd)
	if looksLikeAssignment(base) {
		return ""
	}

	if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
		base = base[idx+1:]
	}
	return strings.Trim(base, "'\"")
}

// isCommandName reports whether a word can be an executable name. Walking past
// scaffolding can land in the middle of a command substitution or a redirection
// (e.g. "$(cat /tmp/jwt.txt)"), and such fragments must not be reported as
// commands.
func isCommandName(word string) bool {
	if word == "" {
		return false
	}
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-', c == '+':
		default:
			return false
		}
	}
	return true
}

// looksLikeAssignment reports whether a word is a KEY=VALUE assignment rather
// than a command. ParseSegment only strips assignments followed by a command,
// so a segment made of assignments alone reaches here intact.
func looksLikeAssignment(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := word[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// looksLikeError checks if command output contains common error indicators.
func looksLikeError(output string) bool {
	for _, indicator := range errorIndicators {
		if strings.Contains(output, indicator) {
			return true
		}
	}
	return false
}

// detectPatterns finds error-correction sequences within a session's commands.
// An error-correction pattern is when:
// 1. Command A fails (is_error or error indicators in output)
// 2. Command B follows within the next 5 commands
// 3. Command B has the same base command and succeeds
func detectPatterns(entries []commandEntry) []ErrorPattern {
	var patterns []ErrorPattern

	for i, entry := range entries {
		if !entry.IsError || entry.BaseCmd == "" {
			continue
		}

		// Look ahead up to 5 commands for a successful retry
		limit := i + 6
		if limit > len(entries) {
			limit = len(entries)
		}

		for j := i + 1; j < limit; j++ {
			fix := entries[j]
			if fix.BaseCmd != entry.BaseCmd {
				continue
			}
			if fix.IsError {
				continue
			}
			// Found a correction: same base command, succeeded
			patterns = append(patterns, ErrorPattern{
				BaseCommand:  entry.BaseCmd,
				ErrorCommand: entry.Command,
				ErrorOutput:  truncateOutput(entry.Output, 200),
				FixCommand:   fix.Command,
				Count:        1,
			})
			break
		}
	}

	return patterns
}

// truncateOutput keeps the first maxLen characters of s and appends "..." if it
// is longer. It cuts on a rune boundary: a byte offset can land inside a
// multi-byte rune and leave invalid UTF-8 in the output.
func truncateOutput(s string, maxLen int) string {
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	return string([]rune(s)[:maxLen]) + "..."
}

// aggregatePatterns groups error patterns by base command and merges similar ones.
func aggregatePatterns(byCmd map[string][]ErrorPattern) []PatternGroup {
	var groups []PatternGroup

	for baseCmd, patterns := range byCmd {
		// Deduplicate by grouping patterns with identical error commands
		merged := make(map[string]*ErrorPattern)
		for i := range patterns {
			p := patterns[i]
			key := p.ErrorCommand
			if existing, ok := merged[key]; ok {
				existing.Count++
			} else {
				cp := p
				merged[key] = &cp
			}
		}

		var groupPatterns []ErrorPattern
		total := 0
		for _, p := range merged {
			groupPatterns = append(groupPatterns, *p)
			total += p.Count
		}

		sort.Slice(groupPatterns, func(i, j int) bool {
			if groupPatterns[i].Count != groupPatterns[j].Count {
				return groupPatterns[i].Count > groupPatterns[j].Count
			}
			return groupPatterns[i].ErrorCommand < groupPatterns[j].ErrorCommand
		})

		groups = append(groups, PatternGroup{
			BaseCommand: baseCmd,
			Patterns:    groupPatterns,
			TotalCount:  total,
		})
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].TotalCount != groups[j].TotalCount {
			return groups[i].TotalCount > groups[j].TotalCount
		}
		return groups[i].BaseCommand < groups[j].BaseCommand
	})

	return groups
}

// printResult outputs the learn report to stdout.
func printResult(r Result) {
	fmt.Println("snip learn - CLI error pattern analysis")
	fmt.Println()
	fmt.Printf("Scanned: %d sessions, %d errors with corrections\n", r.SessionsScanned, r.TotalErrors)
	fmt.Println()

	if r.TotalErrors == 0 {
		fmt.Println("No error-correction patterns found.")
		return
	}

	fmt.Println("Common patterns:")
	for _, g := range r.Groups {
		fmt.Printf("  %s (%d occurrences)\n", g.BaseCommand, g.TotalCount)
		for _, p := range g.Patterns {
			errorSummary := summarizeError(p.ErrorOutput)
			fixSummary := summarizeFix(p.ErrorCommand, p.FixCommand)
			fmt.Printf("    Error: %s -> fixed by %s\n", errorSummary, fixSummary)
		}
		fmt.Println()
	}
}

// summarizeError extracts a short error description from output.
func summarizeError(output string) string {
	if output == "" {
		return "command failed"
	}

	// Look for the first line that contains an error indicator
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, indicator := range errorIndicators {
			if strings.Contains(line, indicator) {
				return truncateOutput(line, 80)
			}
		}
	}

	// Fall back to first non-empty line
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			return truncateOutput(line, 80)
		}
	}

	return "command failed"
}

// summarizeFix compares the error and fix commands to describe the correction.
func summarizeFix(errorCmd, fixCmd string) string {
	if errorCmd == fixCmd {
		return "retrying the same command"
	}
	// Show the fix command, truncated
	return truncateOutput(fixCmd, 60)
}

// generateRules writes a .claude/rules/cli-corrections.md file.
func generateRules(r Result) error {
	if r.TotalErrors == 0 {
		fmt.Println("No patterns to generate rules from.")
		return nil
	}

	// Project-relative, not CLAUDE_CONFIG_DIR: rules live with the project, not user config.
	dir := filepath.Join(".claude", "rules")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create rules directory: %w", err)
	}

	path := filepath.Join(dir, "cli-corrections.md")

	var b strings.Builder
	b.WriteString("# CLI Corrections (auto-generated by snip learn)\n\n")
	b.WriteString("## Common patterns detected in your coding sessions\n\n")

	for _, g := range r.Groups {
		fmt.Fprintf(&b, "### %s failures\n", g.BaseCommand)

		for _, p := range g.Patterns {
			errorSummary := summarizeError(p.ErrorOutput)
			fmt.Fprintf(&b, "- When `%s` fails with: %s\n", g.BaseCommand, errorSummary)
			fmt.Fprintf(&b, "  - Fix: `%s`\n", truncateOutput(p.FixCommand, 120))
		}

		b.WriteString("\n")
	}

	if err := os.WriteFile(path, []byte(b.String()), 0644); err != nil {
		return fmt.Errorf("write rules file: %w", err)
	}

	fmt.Printf("Generated %s\n", path)
	return nil
}
