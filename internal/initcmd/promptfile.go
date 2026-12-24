package initcmd

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Snip's instructions sit between these lines in the agent's instruction file,
// which usually holds the user's own rules too.
const (
	snipBlockStart = "<!-- snip:start -->"
	snipBlockEnd   = "<!-- snip:end -->"
	utf8BOM        = "\ufeff"
)

var (
	snipBlockStartPattern = `(?m)^` + snipBlockStart + `\r?$`
	snipBlockEndPattern   = `(?m)^` + snipBlockEnd + `(?:\r?\n|\r?\z)`
)

// findSnipPrompt returns the position of snip's instructions in s, or nil:
// the marked block, else the unmarked text earlier releases wrote.
func findSnipPrompt(s string) []int {
	starts := regexp.MustCompile(snipBlockStartPattern)
	for _, end := range regexp.MustCompile(snipBlockEndPattern).FindAllStringIndex(s, -1) {
		// The nearest start wins, so a stray marker takes no user text with it.
		if found := starts.FindAllStringIndex(s[:end[0]], -1); found != nil {
			return []int{found[len(found)-1][0], end[1]}
		}
	}
	// Any binary path, either line ending, with or without the last newline.
	old := regexp.QuoteMeta(strings.TrimSuffix(promptContent("\x00"), "\n"))
	old = strings.NewReplacer("\x00", `[^\r\n]+`, "\n", `\r?\n`).Replace(old)
	return regexp.MustCompile(`(?m)^` + old + `(?:\r?\n|\z)`).FindStringIndex(s)
}

// readPromptFile returns the text of an instruction file without its byte
// order mark, which is returned apart. A missing file reads as empty.
func readPromptFile(path string) (bom, text string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", nil
		}
		return "", "", err
	}
	text = string(data)
	if strings.HasPrefix(text, "\xff\xfe") || strings.HasPrefix(text, "\xfe\xff") {
		return "", "", fmt.Errorf("%s is UTF-16, save it as UTF-8 first", path)
	}
	if rest, ok := strings.CutPrefix(text, utf8BOM); ok {
		return utf8BOM, rest, nil
	}
	return "", text, nil
}

// addSnipPrompt puts snip's instructions into the file at path, replacing an
// earlier copy where it sits and keeping everything else.
func addSnipPrompt(path, snipBin string) error {
	bom, text, err := readPromptFile(path)
	if err != nil {
		return err
	}

	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	block := snipBlockStart + "\n" + promptContent(snipBin) + snipBlockEnd + "\n"
	block = strings.ReplaceAll(block, "\n", newline)

	switch loc := findSnipPrompt(text); {
	case loc != nil:
		text = text[:loc[0]] + block + text[loc[1]:]
	case text == "":
		text = block
	default:
		if !strings.HasSuffix(text, "\n") {
			text += newline
		}
		text += newline + block
	}
	// WriteFile keeps the mode of an existing file and writes through a symlink.
	return os.WriteFile(path, []byte(bom+text), 0o644)
}

// removeSnipPrompt takes snip's instructions out of the file at path, and
// deletes a file that held nothing else. Text snip does not recognise stays.
func removeSnipPrompt(path string) (bool, error) {
	bom, text, err := readPromptFile(path)
	if err != nil {
		return false, err
	}

	removed := false
	for loc := findSnipPrompt(text); loc != nil; loc = findSnipPrompt(text) {
		before, after := text[:loc[0]], text[loc[1]:]
		// At the end of the file, drop the blank line init put in front.
		if after == "" {
			for _, newline := range []string{"\r\n", "\n"} {
				if rest, ok := strings.CutSuffix(before, newline); ok && strings.HasSuffix(rest, "\n") {
					before = rest
					break
				}
			}
		}
		text, removed = before+after, true
	}
	if !removed {
		if strings.Contains(text, snipPromptMarker) {
			fmt.Printf("  kept %s: snip's text there was changed, remove it by hand\n", path)
		}
		return false, nil
	}

	// A symlink is the user's own, so it is emptied rather than deleted.
	if bom+text == "" {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			return true, os.Remove(path)
		}
	}
	return true, os.WriteFile(path, []byte(bom+text), 0o644)
}
