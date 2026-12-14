// Minimal compact tool rows.
//
// Each call is drawn as one call line plus one status line. Tool output stays
// hidden until the row is expanded. UI only: tool execution, model input, and
// session records are untouched.

package compact_tools_mini

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

type status int

const (
	statusPending status = iota
	statusRunning
	statusSuccess
	statusError
)

// Plain ASCII markers, one per status.
var markerText = map[status]string{
	statusPending: "-",
	statusRunning: "*",
	statusSuccess: "+",
	statusError:   "x",
}

var summaryKeys = []string{
	"command", "query", "queries", "q", "url", "urls", "path", "file_path", "paths",
	"pattern", "prompt", "question", "claim", "name", "id", "tool",
}

const summaryMax = 120

var (
	whitespaceRe  = regexp.MustCompile(`\s+`)
	cdLikeRe      = regexp.MustCompile(`^\s*(?:cd|pushd|popd)\b`)
	envAssignRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z\d_]*=`)
	leadingPathRe = regexp.MustCompile(`^.*[\\/]`)
	windowsExtRe  = regexp.MustCompile(`(?i)\.(?:cmd|exe|ps1)$`)
	shellSplitRe  = regexp.MustCompile(`&&|\|\||;|\n|\|`)
	trailingNLRe  = regexp.MustCompile(`\n+$`)
	crlfRe        = regexp.MustCompile(`\r\n?`)
)

func statusOf(render sdk.ToolRenderContext) status {
	if render.IsError {
		return statusError
	}
	if render.ArgsComplete && !render.IsPartial {
		return statusSuccess
	}
	if render.ExecutionStarted {
		return statusRunning
	}
	return statusPending
}

func marker(theme sdk.UITheme, s status) string {
	text := markerText[s]
	switch s {
	case statusSuccess:
		return theme.Fg("success", text)
	case statusError:
		return theme.Fg("error", text)
	case statusRunning:
		return theme.Fg("warning", text)
	default:
		return theme.Fg("muted", text)
	}
}

// oneLine collapses whitespace so a multi-line argument stays on one logical line.
func oneLine(value string) string {
	return strings.TrimSpace(whitespaceRe.ReplaceAllString(value, " "))
}

func shorten(value string, max int) string {
	line := oneLine(value)
	runes := []rune(line)
	if len(runes) > max {
		return strings.TrimRight(string(runes[:max-3]), " \t") + "..."
	}
	return line
}

func scalar(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case float64:
		return trimFloat(v), true
	case bool:
		if v {
			return "true", true
		}
		return "false", true
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			switch item.(type) {
			case string, float64, bool:
				s, _ := scalar(item)
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", "), true
		}
	}
	return "", false
}

func trimFloat(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%g", v)
}

func pathOf(args map[string]any) string {
	for _, key := range []string{"path", "file_path"} {
		if v, ok := args[key].(string); ok {
			return v
		}
	}
	return ""
}

var wrapperCommands = map[string]bool{"command": true, "env": true, "sudo": true, "time": true}

// shellSegments splits a shell line at unquoted separators, keeping
// pipelines as steps too.
func shellSegments(command string) []string {
	segments := []string{}
	var current strings.Builder
	var quote rune
	runes := []rune(command)
	for index := 0; index < len(runes); index++ {
		character := runes[index]
		if character == '\\' && quote != '\'' {
			current.WriteRune(character)
			if index+1 < len(runes) {
				index++
				current.WriteRune(runes[index])
			}
			continue
		}
		if quote != 0 {
			current.WriteRune(character)
			if character == quote {
				quote = 0
			}
			continue
		}
		if character == '\'' || character == '"' || character == '`' {
			quote = character
			current.WriteRune(character)
			continue
		}
		pair := ""
		if index+1 < len(runes) {
			pair = string(character) + string(runes[index+1])
		}
		if character == '\n' || character == ';' || character == '|' || pair == "&&" || pair == "||" {
			if strings.TrimSpace(current.String()) != "" {
				segments = append(segments, strings.TrimSpace(current.String()))
			}
			current.Reset()
			if pair == "&&" || pair == "||" || (character == '|' && index+1 < len(runes) && runes[index+1] == '&') {
				index++
			}
			continue
		}
		current.WriteRune(character)
	}
	if strings.TrimSpace(current.String()) != "" {
		segments = append(segments, strings.TrimSpace(current.String()))
	}
	filtered := []string{}
	for _, segment := range segments {
		if !cdLikeRe.MatchString(segment) {
			filtered = append(filtered, segment)
		}
	}
	return filtered
}

func executableOf(segment string) string {
	words := strings.Fields(strings.TrimSpace(segment))
	for len(words) > 0 {
		word := words[0]
		lower := strings.ToLower(word)
		if envAssignRe.MatchString(word) || wrapperCommands[lower] {
			words = words[1:]
			continue
		}
		break
	}
	first := ""
	if len(words) > 0 {
		first = words[0]
	}
	first = leadingPathRe.ReplaceAllString(first, "")
	return windowsExtRe.ReplaceAllString(first, "")
}

// summarizeCommand renders "Run set + 58 more steps" for a chain; the plain
// command for a single step.
func summarizeCommand(command string) string {
	segments := shellSegments(command)
	if len(segments) == 0 {
		return oneLine(command)
	}
	if len(segments) == 1 {
		return oneLine(segments[0])
	}
	executable := executableOf(segments[0])
	label := oneLine(segments[0])
	if executable != "" {
		label = fmt.Sprintf("Run %s", executable)
	}
	more := len(segments) - 1
	step := "steps"
	if more == 1 {
		step = "step"
	}
	return fmt.Sprintf("%s + %d more %s", label, more, step)
}

func summarize(name string, args map[string]any) string {
	switch name {
	case "bash", "powershell":
		if command, ok := args["command"].(string); ok {
			return summarizeCommand(command)
		}
		return ""
	case "read", "write", "edit":
		return pathOf(args)
	case "ls":
		if p := pathOf(args); p != "" {
			return p
		}
		return "."
	case "grep", "find":
		pattern, _ := args["pattern"].(string)
		path := pathOf(args)
		if path == "" {
			path = "."
		}
		if pattern == "" {
			return path
		}
		if name == "grep" {
			return fmt.Sprintf("/%s/ in %s", pattern, path)
		}
		return fmt.Sprintf("%q in %s", pattern, path)
	}
	for _, key := range summaryKeys {
		if value, ok := scalar(args[key]); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	// Last resort: any scalar argument. Sorted for determinism (Go map order
	// is random; the TypeScript original relied on object insertion order).
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if value, ok := scalar(args[key]); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func outputText(result sdk.ToolRenderResult) string {
	parts := []string{}
	for _, block := range result.Content {
		if block["type"] == "text" {
			if text, ok := block["text"].(string); ok {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func lineCount(text string) int {
	trimmed := strings.TrimRight(crlfRe.ReplaceAllString(text, "\n"), "\n")
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}

func firstLine(text string) string {
	for _, row := range strings.Split(crlfRe.ReplaceAllString(text, "\n"), "\n") {
		if strings.TrimSpace(row) != "" {
			return oneLine(row)
		}
	}
	return ""
}

func editChanges(result sdk.ToolRenderResult) (added, removed int, ok bool) {
	details, _ := result.Details.(map[string]any)
	diff, ok := details["diff"].(string)
	if !ok {
		return 0, 0, false
	}
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			added++
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			removed++
		}
	}
	return added, removed, true
}

func formatDuration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	seconds := float64(ms) / 1000
	if seconds < 60 {
		return fmt.Sprintf("%.1fs", seconds)
	}
	whole := int64(seconds)
	minutes := whole / 60
	rest := whole % 60
	if minutes < 60 {
		return fmt.Sprintf("%dm %ds", minutes, rest)
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}

func expandHint() string {
	key := sdk.KeyText("app.tools.expand")
	if key != "" {
		return fmt.Sprintf("(%s to expand)", key)
	}
	return "(expand to view)"
}

func shellCommand(args map[string]any) (string, bool) {
	value, ok := args["command"].(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(crlfRe.ReplaceAllString(value, "\n")), true
}

func renderCall(name string, rawArgs map[string]any, theme sdk.UITheme, render sdk.ToolRenderContext) []string {
	args := rawArgs
	if args == nil {
		args = map[string]any{}
	}
	head := fmt.Sprintf("%s %s", marker(theme, statusOf(render)), theme.Fg("toolTitle", theme.Bold(name)))

	// Expanded shell rows show the command in full, including every chained step.
	command := ""
	isShell := name == "bash" || name == "powershell"
	if isShell {
		command, _ = shellCommand(args)
	}
	if render.Expanded && isShell && command != "" {
		lines := strings.Split(command, "\n")
		out := []string{fmt.Sprintf("%s  %s", head, theme.Fg("toolOutput", lines[0]))}
		for _, line := range lines[1:] {
			out = append(out, fmt.Sprintf("  %s", theme.Fg("toolOutput", line)))
		}
		return out
	}

	detail := summarize(name, args)
	shown := oneLine(detail)
	if !render.Expanded {
		shown = shorten(detail, summaryMax)
	}
	if shown == "" {
		return []string{head}
	}
	return []string{fmt.Sprintf("%s  %s", head, theme.Fg("toolOutput", shown))}
}

func statusLine(result sdk.ToolRenderResult, options sdk.ToolRenderResultOptions, theme sdk.UITheme, render sdk.ToolRenderContext) string {
	rail := theme.Fg("muted", "`-")
	if options.IsPartial {
		return fmt.Sprintf("%s %s", rail, theme.Fg("warning", "Running..."))
	}

	duration := ""
	if render.DurationMs != nil {
		duration = formatDuration(*render.DurationMs)
	}
	parts := []string{}
	if render.IsError {
		if duration != "" {
			parts = append(parts, theme.Fg("error", fmt.Sprintf("Failed in %s", duration)))
		} else {
			parts = append(parts, theme.Fg("error", "Failed"))
		}
		if reason := firstLine(outputText(result)); reason != "" {
			parts = append(parts, theme.Fg("error", shorten(reason, 100)))
		}
	} else {
		if duration != "" {
			parts = append(parts, theme.Fg("muted", fmt.Sprintf("Done in %s", duration)))
		} else {
			parts = append(parts, theme.Fg("muted", "Done"))
		}
		added, removed, hasDiff := editChanges(result)
		text := outputText(result)
		hasOutput := text != "" && strings.TrimSpace(text) != "(no output)"
		if hasDiff {
			parts = append(parts,
				theme.Fg("toolDiffAdded", fmt.Sprintf("+%d", added))+" "+
					theme.Fg("toolDiffRemoved", fmt.Sprintf("-%d", removed)))
		} else {
			lines := 0
			if hasOutput {
				lines = lineCount(text)
			}
			if lines > 0 {
				noun := "lines"
				if lines == 1 {
					noun = "line"
				}
				parts = append(parts, theme.Fg("muted", fmt.Sprintf("%d %s", lines, noun)))
			}
		}
		if hasOutput || hasDiff {
			parts = append(parts, theme.Fg("dim", expandHint()))
		}
	}
	return fmt.Sprintf("%s %s", rail, strings.Join(parts, theme.Fg("muted", "  ")))
}

// bgWrap applies the tool card's background tint that the default shell's
// content box would have painted: pending while partial, error on error,
// success otherwise. A theme without the token leaves the line untouched.
func bgWrap(theme sdk.UITheme, render sdk.ToolRenderContext, line string) string {
	token := "toolSuccessBg"
	switch {
	case render.IsPartial:
		token = "toolPendingBg"
	case render.IsError:
		token = "toolErrorBg"
	}
	open, err := theme.GetBgAnsi(token)
	if err != nil || open == "" {
		return line
	}
	return open + line + "\x1b[49m"
}

func Extension() *sdk.Extension {
	e := sdk.New("compact-tools-mini")

	e.ToolRenderer(func(toolName string, next func() *sdk.ToolRenderers) *sdk.ToolRenderers {
		base := next()
		// renderShell "self": these renderers draw the whole card. The
		// default tool shell hard-codes one blank line above and below the
		// row (the vertical padding the TypeScript original patched away);
		// drawing our own framing removes it.
		return &sdk.ToolRenderers{
			Shell: sdk.ToolRenderShellSelf,
			Call: func(ctx sdk.Context, args map[string]any, render sdk.ToolRenderContext, width int) ([]string, error) {
				theme := ctx.UITheme()
				prefix := strings.Repeat(" ", render.OutputPad)
				lines := renderCall(toolName, args, theme, render)
				out := make([]string, len(lines))
				for i, line := range lines {
					out[i] = bgWrap(theme, render, prefix+line)
				}
				return out, nil
			},
			Result: func(ctx sdk.Context, result sdk.ToolRenderResult, options sdk.ToolRenderResultOptions, render sdk.ToolRenderContext, width int) ([]string, error) {
				theme := ctx.UITheme()
				prefix := strings.Repeat(" ", render.OutputPad)
				if !options.Expanded {
					return []string{bgWrap(theme, render, prefix + statusLine(result, options, theme, render))}, nil
				}
				// Expanded: let the tool's own renderer show its normal output.
				if base != nil && base.Result != nil {
					lines, err := base.Result(ctx, result, options, render, width)
					if err != nil {
						return nil, err
					}
					out := make([]string, len(lines))
					for i, line := range lines {
						out[i] = bgWrap(theme, render, prefix+line)
					}
					return out, nil
				}
				output := outputText(result)
				if output == "" {
					output = "(no output)"
				}
				token := "toolOutput"
				if render.IsError {
					token = "error"
				}
				out := []string{}
				for _, line := range strings.Split(theme.Fg(token, output), "\n") {
					out = append(out, bgWrap(theme, render, prefix+line))
				}
				return out, nil
			},
		}
	})

	return e
}
