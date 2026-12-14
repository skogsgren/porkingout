// Pick a fenced code block the agent wrote and copy it to the clipboard.
//
// `alt+c` or `/codeblocks` (plus terminal-friendly fallbacks
// `ctrl+shift+c` and `f8`) opens a newest-first list. Enter copies, Escape
// cancels. Fence indentation and the common indentation of the block are
// removed, so pasted code starts at column 0.

package codeblocks

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

type codeBlock struct {
	code      string
	language  string
	timestamp int64
}

var fenceRe = regexp.MustCompile("^([ \\t]*)(`{3,}|~{3,})(.*)$")
var crRe = regexp.MustCompile(`\r\n?`)
var controlRe = regexp.MustCompile(`[\x{0000}-\x{0008}\x{000b}\x{000c}\x{000e}-\x{001f}\x{007f}]`)
var langBracesRe = regexp.MustCompile(`^\{?\.?`)

// closingFencePatterns caches the compiled closing-fence matcher per fence
// string. The closing fence is the same character run, at least as long.
var closingFencePatterns sync.Map

func closingFencePattern(fence string) *regexp.Regexp {
	if cached, ok := closingFencePatterns.Load(fence); ok {
		return cached.(*regexp.Regexp)
	}
	pattern := regexp.MustCompile("^[ \\t]*" + regexp.QuoteMeta(fence[:1]) + "{" + strconv.Itoa(len(fence)) + ",}[ \\t]*$")
	closingFencePatterns.Store(fence, pattern)
	return pattern
}

func leadingWhitespace(line string) string {
	for i, r := range line {
		if r != ' ' && r != '\t' {
			return line[:i]
		}
	}
	return line
}

// safeLine keeps escape sequences and raw control bytes out of the picker.
func safeLine(line string) string {
	return controlRe.ReplaceAllString(strings.TrimSpace(line), " ")
}

// commonIndent is the longest indentation prefix shared by every non-blank line.
func commonIndent(lines []string) string {
	nonBlank := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonBlank = append(nonBlank, line)
		}
	}
	if len(nonBlank) == 0 {
		return ""
	}
	prefix := leadingWhitespace(nonBlank[0])
	for i := 1; i < len(nonBlank) && prefix != ""; i++ {
		next := leadingWhitespace(nonBlank[i])
		n := 0
		for n < len(prefix) && n < len(next) && prefix[n] == next[n] {
			n++
		}
		prefix = prefix[:n]
	}
	return prefix
}

// stripFenceIndent removes up to the opening fence's indentation, as CommonMark does.
func stripFenceIndent(line, indent string) string {
	n := 0
	for n < len(indent) && (line[n] == ' ' || line[n] == '\t') {
		n++
	}
	return line[n:]
}

func trimBlankEdges(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

func extractCodeBlocks(markdown string, timestamp int64) []codeBlock {
	lines := strings.Split(crRe.ReplaceAllString(markdown, "\n"), "\n")
	blocks := []codeBlock{}

	for index := 0; index < len(lines); index++ {
		match := fenceRe.FindStringSubmatch(lines[index])
		if match == nil {
			continue
		}
		indent, fence, info := match[1], match[2], match[3]
		if strings.HasPrefix(fence, "`") && strings.Contains(info, "`") {
			continue
		}

		// A closing fence is the same character run, at least as long.
		fencePattern := closingFencePattern(fence)
		body := []string{}
		end := index + 1
		for end < len(lines) && !fencePattern.MatchString(lines[end]) {
			body = append(body, stripFenceIndent(lines[end], indent))
			end++
		}
		if end >= len(lines) {
			break
		}

		dedented := trimBlankEdges(body)
		shared := commonIndent(dedented)
		var codeLines []string
		if shared == "" {
			codeLines = dedented
		} else {
			for _, line := range dedented {
				if strings.HasPrefix(line, shared) {
					codeLines = append(codeLines, line[len(shared):])
				} else {
					codeLines = append(codeLines, line)
				}
			}
		}
		code := strings.Join(codeLines, "\n")
		if strings.TrimSpace(code) != "" {
			fields := strings.Fields(strings.TrimSpace(info))
			rawLanguage := ""
			if len(fields) > 0 {
				rawLanguage = fields[0]
			}
			rawLanguage = strings.TrimSuffix(langBracesRe.ReplaceAllString(rawLanguage, ""), "}")
			blocks = append(blocks, codeBlock{code: code, language: rawLanguage, timestamp: timestamp})
		}
		index = end
	}

	return blocks
}

// messageEntry is the part of a session entry the collector needs.
type messageEntry struct {
	Type    string `json:"type"`
	Message *struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		Timestamp any             `json:"timestamp"`
	} `json:"message"`
	Timestamp string `json:"timestamp"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// collectCodeBlocks returns assistant text blocks from the session, newest
// message first.
func collectCodeBlocks(ctx sdk.Context) []codeBlock {
	entries, err := ctx.GetEntries()
	if err != nil {
		return nil
	}
	blocks := []codeBlock{}
	for i := len(entries) - 1; i >= 0; i-- {
		var entry messageEntry
		if json.Unmarshal(entries[i], &entry) != nil {
			continue
		}
		if entry.Type != "message" || entry.Message == nil || entry.Message.Role != "assistant" {
			continue
		}
		var timestamp int64
		switch v := entry.Message.Timestamp.(type) {
		case float64:
			timestamp = int64(v)
		default:
			if parsed, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err == nil {
				timestamp = parsed.UnixMilli()
			} else {
				timestamp = time.Now().UnixMilli()
			}
		}
		var content []contentBlock
		if json.Unmarshal(entry.Message.Content, &content) != nil {
			continue
		}
		for j := len(content) - 1; j >= 0; j-- {
			if content[j].Type != "text" {
				continue
			}
			found := extractCodeBlocks(content[j].Text, timestamp)
			for k := len(found) - 1; k >= 0; k-- {
				blocks = append(blocks, found[k])
			}
		}
	}
	return blocks
}

func countLines(code string) int {
	return len(strings.Split(code, "\n"))
}

func lineLabel(count int) string {
	plural := "lines"
	if count == 1 {
		plural = "line"
	}
	return fmt.Sprintf("%d %s", count, plural)
}

func firstLine(code string) string {
	for _, line := range strings.Split(safeLine(code), "\n") {
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func relativeTime(timestamp int64) string {
	seconds := int64(0)
	if delta := time.Now().UnixMilli() - timestamp; delta > 0 {
		seconds = delta / 1000
	}
	switch {
	case seconds < 60:
		return "now"
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%dh", seconds/3600)
	default:
		return fmt.Sprintf("%dd", seconds/86400)
	}
}

func pickAndCopy(ctx sdk.Context) error {
	if ctx.Mode() != "tui" {
		ctx.Notify("Codeblock picker requires interactive mode", "error")
		return nil
	}

	blocks := collectCodeBlocks(ctx)
	if len(blocks) == 0 {
		ctx.Notify("No fenced code blocks in this session", "info")
		return nil
	}

	options := make([]string, len(blocks))
	for i, block := range blocks {
		language := safeLine(block.language)
		if language == "" {
			language = "text"
		}
		options[i] = fmt.Sprintf("%s · %s · %s  |  %s",
			language, lineLabel(countLines(block.code)), relativeTime(block.timestamp), firstLine(block.code))
	}

	chosen, ok, err := ctx.Select("Codeblocks (newest first)", options)
	if err != nil || !ok || chosen == nil {
		return nil
	}
	// Pi's select() resolves to the option's text (a string); some RPC
	// clients answer with the index instead. Accept both.
	index := -1
	switch answer := chosen.(type) {
	case string:
		for i, option := range options {
			if option == answer {
				index = i
				break
			}
		}
	case float64:
		index = int(answer)
	}
	if index < 0 || index >= len(blocks) {
		return nil
	}
	block := blocks[index]

	if err := ctx.CopyToClipboard(block.code); err != nil {
		ctx.Notify(err.Error(), "error")
		return nil
	}
	language := safeLine(block.language)
	if language == "" {
		language = "code"
	}
	ctx.Notify(fmt.Sprintf("Copied %s (%s)", language, lineLabel(countLines(block.code))), "info")
	return nil
}

func Extension() *sdk.Extension {
	e := sdk.New("codeblocks")

	e.Command("codeblocks", "Copy a fenced code block written by the agent", func(ctx sdk.Context, _ string) error {
		return pickAndCopy(ctx)
	})

	for _, key := range []string{"alt+c", "ctrl+shift+c", "f8"} {
		description := "Copy a fenced code block written by the agent"
		e.Shortcut(key, description, func(ctx sdk.Context) error {
			return pickAndCopy(ctx)
		})
	}

	return e
}
