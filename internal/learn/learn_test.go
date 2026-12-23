package learn

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edouard-claude/snip/internal/testutil"
)

func TestExtractCommandEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	lines := []string{
		// Assistant sends a Bash tool_use
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		// User returns tool_result with error
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"FAIL: TestFoo","is_error":true}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
		// Assistant retries with a fix
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"Bash","input":{"command":"go test -run TestFoo ./..."}}]},"timestamp":"2026-04-01T10:00:10.000Z"}`,
		// User returns success
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"ok  \tgithub.com/example/pkg\t0.5s"}]},"timestamp":"2026-04-01T10:00:15.000Z"}`,
	}

	writeLines(t, path, lines)

	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := extractCommandEntries(path, cutoff)

	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	// First entry should be an error
	if entries[0].Command != "go test ./..." {
		t.Errorf("entries[0].Command = %q, want %q", entries[0].Command, "go test ./...")
	}
	if entries[0].BaseCmd != "go" {
		t.Errorf("entries[0].BaseCmd = %q, want %q", entries[0].BaseCmd, "go")
	}
	if !entries[0].IsError {
		t.Error("entries[0].IsError = false, want true")
	}
	if !entries[0].HasResult {
		t.Error("entries[0].HasResult = false, want true")
	}
	if entries[0].Output != "FAIL: TestFoo" {
		t.Errorf("entries[0].Output = %q, want %q", entries[0].Output, "FAIL: TestFoo")
	}

	// Second entry should be success
	if entries[1].Command != "go test -run TestFoo ./..." {
		t.Errorf("entries[1].Command = %q, want %q", entries[1].Command, "go test -run TestFoo ./...")
	}
	if entries[1].IsError {
		t.Error("entries[1].IsError = true, want false")
	}
}

func TestExtractCommandEntriesTimestamp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	lines := []string{
		// Old command (before cutoff)
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_old","name":"Bash","input":{"command":"go test ./..."}}]},"timestamp":"2026-01-01T10:00:00.000Z"}`,
		// Recent command (after cutoff)
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_new","name":"Bash","input":{"command":"git status"}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
	}

	writeLines(t, path, lines)

	cutoff := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	entries := extractCommandEntries(path, cutoff)

	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].Command != "git status" {
		t.Errorf("expected git status, got %q", entries[0].Command)
	}
}

func TestDetectPatterns(t *testing.T) {
	entries := []commandEntry{
		{Command: "go test ./...", BaseCmd: "go", IsError: true, HasResult: true, Output: "FAIL: build errors"},
		{Command: "go vet ./...", BaseCmd: "go", IsError: false, HasResult: true, Output: ""},
		{Command: "go test ./...", BaseCmd: "go", IsError: false, HasResult: true, Output: "ok"},
	}

	patterns := detectPatterns(entries)

	if len(patterns) != 1 {
		t.Fatalf("expected 1 pattern, got %d", len(patterns))
	}

	p := patterns[0]
	if p.BaseCommand != "go" {
		t.Errorf("BaseCommand = %q, want %q", p.BaseCommand, "go")
	}
	if p.ErrorCommand != "go test ./..." {
		t.Errorf("ErrorCommand = %q, want %q", p.ErrorCommand, "go test ./...")
	}
	if p.FixCommand != "go vet ./..." {
		t.Errorf("FixCommand = %q, want %q", p.FixCommand, "go vet ./...")
	}
}

func TestDetectPatternsNoMatch(t *testing.T) {
	// All commands succeed - no patterns
	entries := []commandEntry{
		{Command: "go test ./...", BaseCmd: "go", IsError: false, HasResult: true},
		{Command: "git status", BaseCmd: "git", IsError: false, HasResult: true},
	}

	patterns := detectPatterns(entries)

	if len(patterns) != 0 {
		t.Errorf("expected 0 patterns, got %d", len(patterns))
	}
}

func TestDetectPatternsLookAheadLimit(t *testing.T) {
	// Error command followed by 5 unrelated commands, then a fix (too far)
	entries := []commandEntry{
		{Command: "go test ./...", BaseCmd: "go", IsError: true, HasResult: true, Output: "FAIL"},
		{Command: "git status", BaseCmd: "git", IsError: false, HasResult: true},
		{Command: "git diff", BaseCmd: "git", IsError: false, HasResult: true},
		{Command: "git log", BaseCmd: "git", IsError: false, HasResult: true},
		{Command: "git add .", BaseCmd: "git", IsError: false, HasResult: true},
		{Command: "ls -la", BaseCmd: "ls", IsError: false, HasResult: true},
		{Command: "go test ./...", BaseCmd: "go", IsError: false, HasResult: true}, // Too far (index 6, beyond window of 5)
	}

	patterns := detectPatterns(entries)

	if len(patterns) != 0 {
		t.Errorf("expected 0 patterns (fix too far away), got %d", len(patterns))
	}
}

func TestDetectPatternsWithinLimit(t *testing.T) {
	// Error followed by fix within the 5-command window
	entries := []commandEntry{
		{Command: "npm install", BaseCmd: "npm", IsError: true, HasResult: true, Output: "ERESOLVE"},
		{Command: "git status", BaseCmd: "git", IsError: false, HasResult: true},
		{Command: "git diff", BaseCmd: "git", IsError: false, HasResult: true},
		{Command: "npm install --legacy-peer-deps", BaseCmd: "npm", IsError: false, HasResult: true},
	}

	patterns := detectPatterns(entries)

	if len(patterns) != 1 {
		t.Fatalf("expected 1 pattern, got %d", len(patterns))
	}
	if patterns[0].FixCommand != "npm install --legacy-peer-deps" {
		t.Errorf("FixCommand = %q, want %q", patterns[0].FixCommand, "npm install --legacy-peer-deps")
	}
}

func TestDetectPatternsSkipsErrorFix(t *testing.T) {
	// Error followed by another error with same base - should not match
	entries := []commandEntry{
		{Command: "go test ./...", BaseCmd: "go", IsError: true, HasResult: true, Output: "FAIL"},
		{Command: "go test -v ./...", BaseCmd: "go", IsError: true, HasResult: true, Output: "FAIL again"},
	}

	patterns := detectPatterns(entries)

	if len(patterns) != 0 {
		t.Errorf("expected 0 patterns (fix also failed), got %d", len(patterns))
	}
}

func TestAggregatePatterns(t *testing.T) {
	byCmd := map[string][]ErrorPattern{
		"go": {
			{BaseCommand: "go", ErrorCommand: "go test ./...", ErrorOutput: "FAIL", FixCommand: "go test -run Foo ./...", Count: 1},
			{BaseCommand: "go", ErrorCommand: "go test ./...", ErrorOutput: "FAIL", FixCommand: "go test -run Bar ./...", Count: 1},
			{BaseCommand: "go", ErrorCommand: "go build ./cmd/...", ErrorOutput: "undefined: X", FixCommand: "go build ./cmd/...", Count: 1},
		},
		"git": {
			{BaseCommand: "git", ErrorCommand: "git push", ErrorOutput: "rejected", FixCommand: "git pull --rebase && git push", Count: 1},
		},
	}

	groups := aggregatePatterns(byCmd)

	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(groups))
	}

	// "go" should be first (3 total vs 1)
	if groups[0].BaseCommand != "go" {
		t.Errorf("groups[0].BaseCommand = %q, want %q", groups[0].BaseCommand, "go")
	}
	if groups[0].TotalCount != 3 {
		t.Errorf("groups[0].TotalCount = %d, want 3", groups[0].TotalCount)
	}

	// "go test ./..." should have count 2 after merge
	found := false
	for _, p := range groups[0].Patterns {
		if p.ErrorCommand == "go test ./..." && p.Count == 2 {
			found = true
		}
	}
	if !found {
		t.Error("expected merged pattern for 'go test ./...' with count 2")
	}

	if groups[1].BaseCommand != "git" {
		t.Errorf("groups[1].BaseCommand = %q, want %q", groups[1].BaseCommand, "git")
	}
}

func TestLooksLikeError(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"FAIL: TestFoo", true},
		{"error: cannot find module", true},
		{"command not found: xyz", true},
		{"No such file or directory", true},
		{"permission denied", true},
		{"ok  \tgithub.com/example/pkg\t0.5s", false},
		{"PASS", false},
		{"", false},
		{"Everything is fine", false},
		{"ERESOLVE unable to resolve dependency tree", true},
		{"exit status 1", true},
		{"panic: runtime error", true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := looksLikeError(tt.input)
			if got != tt.want {
				t.Errorf("looksLikeError(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestSummarizeError(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", "command failed"},
		{"simple error", "Error: build failed", "Error: build failed"},
		{"multiline", "some preamble\nError: the real error\nmore stuff", "Error: the real error"},
		{"long line", "Error: " + strings.Repeat("x", 100), "Error: " + strings.Repeat("x", 73) + "..."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summarizeError(tt.input)
			if got != tt.want {
				t.Errorf("summarizeError() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSummarizeFix(t *testing.T) {
	// Same command = retry
	got := summarizeFix("go test ./...", "go test ./...")
	if got != "retrying the same command" {
		t.Errorf("expected retry message, got %q", got)
	}

	// Different command
	got = summarizeFix("go test ./...", "go test -run TestFoo ./...")
	if got != "go test -run TestFoo ./..." {
		t.Errorf("expected fix command, got %q", got)
	}
}

func TestTruncateOutput(t *testing.T) {
	short := "hello"
	if truncateOutput(short, 10) != "hello" {
		t.Error("should not truncate short string")
	}

	long := strings.Repeat("x", 50)
	got := truncateOutput(long, 20)
	if got != strings.Repeat("x", 20)+"..." {
		t.Errorf("truncateOutput() = %q, want %q", got, strings.Repeat("x", 20)+"...")
	}
}

func TestTruncationKeepsRunesWhole(t *testing.T) {
	long := strings.Repeat("é", 100)
	cases := map[string]string{
		"truncateOutput":       truncateOutput(long, 21),
		"summarizeError":       summarizeError("Error: " + long),
		"summarizeError/first": summarizeError("  x" + long),
		"summarizeFix":         summarizeFix("go test", "go test x"+long),
	}
	for name, got := range cases {
		if !strings.HasSuffix(got, "...") {
			t.Errorf("%s() = %q, expected a truncated value", name, got)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s() = %q, a multi-byte rune was cut in half", name, got)
		}
	}
}

func TestScanIntegration(t *testing.T) {
	dir := t.TempDir()

	// Session with error-correction pattern
	session1 := filepath.Join(dir, "session1.jsonl")
	writeLines(t, session1, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"FAIL: TestFoo - undefined: bar","is_error":true}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"Bash","input":{"command":"go test -run TestFoo ./..."}}]},"timestamp":"2026-04-01T10:00:10.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"ok  \tgithub.com/example/pkg"}]},"timestamp":"2026-04-01T10:00:15.000Z"}`,
	})

	// Session with no errors
	session2 := filepath.Join(dir, "session2.jsonl")
	writeLines(t, session2, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_3","name":"Bash","input":{"command":"git status"}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_3","content":"On branch master"}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
	})

	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	result := scan([]string{dir}, cutoff)

	if result.SessionsScanned != 2 {
		t.Errorf("sessions scanned = %d, want 2", result.SessionsScanned)
	}
	if result.TotalErrors != 1 {
		t.Errorf("total errors = %d, want 1", result.TotalErrors)
	}
	if len(result.Groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(result.Groups))
	}
	if result.Groups[0].BaseCommand != "go" {
		t.Errorf("group base command = %q, want %q", result.Groups[0].BaseCommand, "go")
	}
}

func TestGenerateRules(t *testing.T) {
	dir := t.TempDir()
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(originalDir) }()

	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	result := Result{
		SessionsScanned: 5,
		TotalErrors:     3,
		Groups: []PatternGroup{
			{
				BaseCommand: "go",
				TotalCount:  2,
				Patterns: []ErrorPattern{
					{
						BaseCommand:  "go",
						ErrorCommand: "go test ./...",
						ErrorOutput:  "FAIL: undefined: bar",
						FixCommand:   "go test -run TestFoo ./...",
						Count:        2,
					},
				},
			},
			{
				BaseCommand: "git",
				TotalCount:  1,
				Patterns: []ErrorPattern{
					{
						BaseCommand:  "git",
						ErrorCommand: "git push",
						ErrorOutput:  "error: rejected",
						FixCommand:   "git pull --rebase && git push",
						Count:        1,
					},
				},
			},
		},
	}

	if err := generateRules(result); err != nil {
		t.Fatalf("generateRules() error: %v", err)
	}

	path := filepath.Join(dir, ".claude", "rules", "cli-corrections.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}

	content := string(data)

	// Check structure
	if !strings.Contains(content, "# CLI Corrections (auto-generated by snip learn)") {
		t.Error("missing header")
	}
	if !strings.Contains(content, "### go failures") {
		t.Error("missing go failures section")
	}
	if !strings.Contains(content, "### git failures") {
		t.Error("missing git failures section")
	}
	if !strings.Contains(content, "go test -run TestFoo ./...") {
		t.Error("missing fix command for go")
	}
	if !strings.Contains(content, "git pull --rebase && git push") {
		t.Error("missing fix command for git")
	}
}

func TestGenerateRulesEmpty(t *testing.T) {
	result := Result{TotalErrors: 0}
	if err := generateRules(result); err != nil {
		t.Fatalf("generateRules() error: %v", err)
	}
	// Should not create a file
	if _, err := os.Stat(filepath.Join(".claude", "rules", "cli-corrections.md")); err == nil {
		t.Error("should not create file with no patterns")
	}
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		since    int
		generate bool
		all      bool
	}{
		{"defaults", nil, 30, false, false},
		{"since flag", []string{"--since", "14"}, 14, false, false},
		{"generate flag", []string{"--generate"}, 30, true, false},
		{"all flag", []string{"--all"}, 30, false, true},
		{"all flags", []string{"--all", "--since", "7", "--generate"}, 7, true, true},
		{"since without value", []string{"--since"}, 30, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := parseArgs(tt.args)
			if opts.Since != tt.since {
				t.Errorf("Since = %d, want %d", opts.Since, tt.since)
			}
			if opts.Generate != tt.generate {
				t.Errorf("Generate = %v, want %v", opts.Generate, tt.generate)
			}
			if opts.All != tt.all {
				t.Errorf("All = %v, want %v", opts.All, tt.all)
			}
		})
	}
}

func TestExtractBaseCommand(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"go test ./...", "go"},
		{"git status", "git"},
		{"CGO_ENABLED=0 go build", "go"},
		{"/usr/bin/git status", "git"},
		{"npm install", "npm"},
		// Navigation prefixes and standalone assignments hide the real command.
		{"cd /Users/e/app && npx react-native run-ios", "npx"},
		{"cd ~/Code/app && sed -i '' 's|a|b|' f.yaml", "sed"},
		{"SCRATCH=/tmp/x/scratchpad && python3 -c 'print(1)'", "python3"},
		{"SP=/tmp/y/scratchpad; git diff --stat", "git"},
		{"cd /tmp && gh pr view 18 --repo o/r", "gh"},
		{"pushd /tmp && make build", "make"},
		{"git log | grep x", "git"},
		{"cd /tmp", "cd"},
		{"SP=/tmp/x/scratchpad\npython3 - <<'PY'\nimport io\nPY", "python3"},
		{"go test ./... 2>&1 | tail -3", "go"},
		{"TOKEN=$(cat /tmp/jwt.txt) && curl -s http://x", "curl"},
		{"SP=/tmp/x; TOKEN=$(cat $SP/jwt.txt)", ""},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := extractBaseCommand(tt.input)
			if got != tt.want {
				t.Errorf("extractBaseCommand(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestEmptyScan(t *testing.T) {
	dir := t.TempDir()
	cutoff := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	result := scan([]string{dir}, cutoff)

	if result.SessionsScanned != 0 {
		t.Errorf("sessions scanned = %d, want 0", result.SessionsScanned)
	}
	if result.TotalErrors != 0 {
		t.Errorf("total errors = %d, want 0", result.TotalErrors)
	}
}

func TestStringOrArrayUnmarshal(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"string", `"hello world"`, "hello world"},
		{"array", `[{"type":"text","text":"line1"},{"type":"text","text":"line2"}]`, "line1\nline2"},
		{"empty array", `[]`, ""},
		{"null", `null`, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s stringOrArray
			if err := s.UnmarshalJSON([]byte(tt.input)); err != nil {
				t.Fatalf("UnmarshalJSON error: %v", err)
			}
			if s.Value != tt.want {
				t.Errorf("Value = %q, want %q", s.Value, tt.want)
			}
		})
	}
}

func TestCwdToProjectName(t *testing.T) {
	tests := []struct {
		name string
		cwd  string
		want string
	}{
		{
			name: "unix path",
			cwd:  "/Users/edouard/Code/go/snip",
			want: "-Users-edouard-Code-go-snip",
		},
		{
			name: "windows drive colon and dashes in project dir",
			cwd:  `C:\dev\acme\agentic-acme-polishing`,
			want: "C--dev-acme-agentic-acme-polishing",
		},
		{
			name: "windows path with underscore and space",
			cwd:  `C:\dev\_lab\my project`,
			want: "C--dev--lab-my-project",
		},
		{
			name: "windows home dir with whitespace and dot dir",
			cwd:  `C:\Users\Jane Doe\.claude`,
			want: "C--Users-Jane-Doe--claude",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cwdToProjectName(tt.cwd); got != tt.want {
				t.Errorf("cwdToProjectName(%q) = %q, want %q", tt.cwd, got, tt.want)
			}
		})
	}
}

func TestFindProjectDirsRespectsClaudeConfigDir(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Chdir(t.TempDir())

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(claudeDir, "projects", cwdToProjectName(cwd))
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}

	dirs, err := findProjectDirs(Options{})
	if err != nil {
		t.Fatalf("findProjectDirs: %v", err)
	}
	if len(dirs) != 1 || dirs[0] != projectDir {
		t.Errorf("findProjectDirs() = %v, want [%s]", dirs, projectDir)
	}
}

func TestRunWithData(t *testing.T) {
	tmpHome := t.TempDir()
	testutil.SetHome(t, tmpHome)

	cwd, _ := os.Getwd()
	projectDir := filepath.Join(tmpHome, ".claude", "projects", cwdToProjectName(cwd))
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}

	sessionFile := filepath.Join(projectDir, "session.jsonl")
	writeLines(t, sessionFile, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"git status"}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"error: command not found","is_error":true}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"b","name":"Bash","input":{"command":"git branch"}}]},"timestamp":"2026-04-01T10:00:10.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"b","content":"* main"}]},"timestamp":"2026-04-01T10:00:15.000Z"}`,
	})

	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	err := Run([]string{"--since", "365"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	_ = w.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	os.Stderr = old
}

func TestRunGenerate(t *testing.T) {
	tmpHome := t.TempDir()
	testutil.SetHome(t, tmpHome)

	cwd, _ := os.Getwd()
	projectDir := filepath.Join(tmpHome, ".claude", "projects", cwdToProjectName(cwd))
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}

	sessionFile := filepath.Join(projectDir, "session.jsonl")
	writeLines(t, sessionFile, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"git status"}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"error: command not found","is_error":true}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"b","name":"Bash","input":{"command":"git branch"}}]},"timestamp":"2026-04-01T10:00:10.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"b","content":"* main"}]},"timestamp":"2026-04-01T10:00:15.000Z"}`,
	})

	// Clean up the rules file that generateRules creates in CWD.
	ruleFile := filepath.Join(".claude", "rules", "cli-corrections.md")
	t.Cleanup(func() { _ = os.RemoveAll(ruleFile) })

	// Capture stdout for the print result
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err := Run([]string{"--since", "365", "--generate"})
	if err != nil {
		t.Fatalf("Run --generate: %v", err)
	}

	_ = w.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	os.Stdout = old
}

func writeLines(t *testing.T, path string, lines []string) {
	t.Helper()
	data := ""
	for _, l := range lines {
		data += l + "\n"
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestExtractCommandEntriesTrustsExplicitFlag(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	// The output quotes an error marker, but the tool reported success.
	writeLines(t, path, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"grep -n \"undefined:\" main.go"}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"12: // undefined: reflect","is_error":false}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
	})

	entries := extractCommandEntries(path, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].IsError {
		t.Error("entries[0].IsError = true, want false: an explicit is_error:false must win over the output heuristic")
	}
}

func TestExtractCommandEntriesFallsBackWithoutFlag(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	// No is_error field at all: the output heuristic is the only signal left.
	writeLines(t, path, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"foo --bar"}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"foo: command not found"}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
	})

	entries := extractCommandEntries(path, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if !entries[0].IsError {
		t.Error("entries[0].IsError = false, want true")
	}
}

func TestExtractCommandEntriesDropsRejections(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	// A rejected command never ran: it is neither a failure nor a fix.
	writeLines(t, path, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}}]},"timestamp":"2026-04-01T10:00:00.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"The user doesn't want to proceed with this tool use. The tool use was rejected (e.g. if it was a file edit).","is_error":true}]},"timestamp":"2026-04-01T10:00:05.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"Bash","input":{"command":"go build ./..."}}]},"timestamp":"2026-04-01T10:00:10.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"ok"}]},"timestamp":"2026-04-01T10:00:15.000Z"}`,
	})

	entries := extractCommandEntries(path, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if len(entries) != 1 {
		t.Fatalf("expected the rejected command to be dropped, got %d entries", len(entries))
	}
	if entries[0].Command != "go build ./..." {
		t.Errorf("entries[0].Command = %q, want %q", entries[0].Command, "go build ./...")
	}
	if patterns := detectPatterns(entries); len(patterns) != 0 {
		t.Errorf("expected no pattern from a rejection, got %d", len(patterns))
	}
}

func TestPrintResultEmpty(t *testing.T) {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	printResult(Result{})

	_ = w.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	os.Stdout = old

	output := buf.String()
	if !strings.Contains(output, "No error-correction patterns found") {
		t.Error("expected 'No error-correction patterns found' message")
	}
}

func TestPrintResultWithData(t *testing.T) {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	printResult(Result{
		SessionsScanned: 5,
		TotalErrors:     3,
		Groups: []PatternGroup{
			{
				BaseCommand: "go",
				TotalCount:  2,
				Patterns: []ErrorPattern{
					{
						BaseCommand:  "go",
						ErrorCommand: "go tes ./...",
						ErrorOutput:  "go: unknown subcommand",
						FixCommand:   "go test ./...",
					},
				},
			},
		},
	})

	_ = w.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	os.Stdout = old

	output := buf.String()
	if !strings.Contains(output, "Scanned: 5 sessions") {
		t.Error("expected session count")
	}
	if !strings.Contains(output, "3 errors with corrections") {
		t.Error("expected error count")
	}
	if !strings.Contains(output, "Common patterns") {
		t.Error("expected 'Common patterns' section")
	}
	if !strings.Contains(output, "go") {
		t.Error("expected 'go' base command")
	}
	if !strings.Contains(output, "2 occurrences") {
		t.Error("expected '2 occurrences'")
	}
}
