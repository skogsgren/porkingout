// Permissions: allow / ask / deny rules for tool calls.
//   - rule surfaces: "*"(default), "bash", "mcp", "path";
//   - last matching rule wins inside a surface; no match falls to "*";
//   - values are "allow" | "deny" | "ask", or
//     { "action": "...", "reason": "..." };
//   - patterns: "*" matches anything, "?" one char, a trailing "*" also
//     matches the bare prefix ("git push *" matches "git push").
package permissions

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

const configFileName = "config.json"

// legacyConfigRelPath is where the TypeScript original read its config;
// kept as a fallback.
const legacyConfigRelPath = "extensions/pi-permission-system/config.json"

// rule is one decoded surface rule, in file order.
type rule struct {
	pattern string
	action  string // "allow" | "deny" | "ask"
	reason  string
}

// orderedRules preserves the JSON object key order of a rule surface.
type orderedRules struct {
	rules []rule
}

// decodeRuleValue handles both plain strings and {action, reason} objects.
func decodeRuleValue(raw json.RawMessage) (action, reason string, err error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, "", nil
	}
	var obj struct {
		Action  string `json:"action"`
		Reason  string `json:"reason"`
		Unknown map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", "", err
	}
	return obj.Action, obj.Reason, nil
}

// orderedMap keeps the permission map's surface order (not strictly needed —
// surfaces are consulted by name — but decoding both keys and values in one
// pass keeps "*" where the file put it).
type permissionConfig struct {
	yolo   bool
	surfaces map[string]*orderedRules
}

type rawPermission struct {
	Permission map[string]json.RawMessage `json:"permission"`
	YoloMode   *bool                      `json:"yoloMode"`
}

func loadConfig(agentDir string) (*permissionConfig, error) {
	path := configPath(agentDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &permissionConfig{surfaces: map[string]*orderedRules{}}, nil
		}
		return nil, err
	}
	var parsed rawPermission
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg := &permissionConfig{surfaces: map[string]*orderedRules{}}
	if parsed.YoloMode != nil {
		cfg.yolo = *parsed.YoloMode
	}
	for surface, body := range parsed.Permission {
		// Plain string surface ("path": "allow") behaves as one rule.
		var s string
		if err := json.Unmarshal(body, &s); err == nil {
			cfg.surfaces[surface] = &orderedRules{rules: []rule{{pattern: "*", action: s}}}
			continue
		}
		ordered := &orderedRules{}
		dec := json.NewDecoder(strings.NewReader(string(body)))
		if _, err := dec.Token(); err != nil { // {
			continue
		}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				break
			}
			key, _ := keyTok.(string)
			valTok, err := dec.Token()
			if err != nil {
				break
			}
			valRaw, err := json.Marshal(valTok)
			if err != nil {
				break
			}
			action, reason, err := decodeRuleValue(valRaw)
			if err != nil {
				continue
			}
			ordered.rules = append(ordered.rules, rule{pattern: key, action: action, reason: reason})
		}
		cfg.surfaces[surface] = ordered
	}
	return cfg, nil
}

// configPath resolves the config: next to this extension's source under
// the agent dir (the normal install), else the TypeScript original's
// location.
func configPath(agentDir string) string {
	candidate := filepath.Join(agentDir, "extensions", "permissions", configFileName)
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return filepath.Join(agentDir, legacyConfigRelPath)
}

// match reports whether pattern matches s. "*" matches anything, "?" one
// character, and a trailing " *" (or trailing "*") also matches the bare
// prefix, as the original's matcher does.
func match(pattern, s string) bool {
	if matchGlob(pattern, s) {
		return true
	}
	trimmed := pattern
	if strings.HasSuffix(trimmed, " *") {
		trimmed = strings.TrimSuffix(trimmed, " *")
	} else if strings.HasSuffix(trimmed, "*") {
		trimmed = strings.TrimSuffix(trimmed, "*")
	} else {
		return false
	}
	return s == trimmed || matchGlob(trimmed+" *", s)
}

var globCache = map[string]*regexp.Regexp{}

func matchGlob(pattern, s string) bool {
	re, ok := globCache[pattern]
	if !ok {
		var b strings.Builder
		b.WriteString("^")
		for _, r := range pattern {
			switch r {
			case '*':
				b.WriteString(".*")
			case '?':
				b.WriteString("[^ ]")
			default:
				b.WriteString(regexp.QuoteMeta(string(r)))
			}
		}
		b.WriteString("$")
		re = regexp.MustCompile(b.String())
		globCache[pattern] = re
	}
	return re.MatchString(s)
}

// decide returns the action of the last rule matching s, or "" when none.
// A nil surface decides nothing.
func (o *orderedRules) decide(s string) (action, reason string) {
	if o == nil {
		return "", ""
	}
	action, reason = "", ""
	for _, r := range o.rules {
		if match(r.pattern, s) {
			action, reason = r.action, r.reason
		}
	}
	return action, reason
}

// decideAny returns the action of the last rule matching any candidate —
// rule order decides, not candidate order.
func (o *orderedRules) decideAny(candidates []string) (action, reason string) {
	if o == nil {
		return "", ""
	}
	action, reason = "", ""
	for _, r := range o.rules {
		for _, candidate := range candidates {
			if match(r.pattern, candidate) {
				action, reason = r.action, r.reason
				break
			}
		}
	}
	return action, reason
}

// pathBearingTools are the tools whose string arguments name files.
var pathBearingTools = map[string]bool{
	"read": true, "write": true, "edit": true, "ls": true, "grep": true, "find": true,
}

// mcpCandidates derives the names a rule may match for an MCP tool call,
// mirroring the original's candidate set. The tool name is the first
// segment after "mcp__" plus everything after the second "__"; servers and
// tools may both carry underscores.
func mcpCandidates(toolName string) []string {
	candidates := []string{toolName}
	parts := strings.SplitN(strings.TrimPrefix(toolName, "mcp__"), "__", 2)
	if len(parts) == 2 {
		server, tool := parts[0], parts[1]
		candidates = append(candidates,
			server+":"+tool,
			server+"__"+tool,
			server+"_"+tool,
			server,
			tool,
		)
	}
	return candidates
}

// shellSegments splits a command at unquoted separators, quote-aware.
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
		if character == ';' || character == '\n' {
			segments = append(segments, strings.TrimSpace(current.String()))
			current.Reset()
			continue
		}
		if character == '&' || character == '|' {
			if index+1 < len(runes) && runes[index+1] == character {
				index++
			}
			segments = append(segments, strings.TrimSpace(current.String()))
			current.Reset()
			continue
		}
		current.WriteRune(character)
	}
	if tail := strings.TrimSpace(current.String()); tail != "" {
		segments = append(segments, tail)
	}
	return segments
}

// stringArgs collects the string arguments that look like paths.
func stringArgs(input map[string]any) []string {
	paths := []string{}
	for _, key := range []string{"path", "file_path", "paths"} {
		switch v := input[key].(type) {
		case string:
			paths = append(paths, v)
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					paths = append(paths, s)
				}
			}
		}
	}
	return paths
}

// sessionGrants records "Approve for this session" answers per surface text.
type sessionGrants map[string]bool

func Extension() *sdk.Extension {
	e := sdk.New("permissions")

	grants := sessionGrants{}
	var cfg *permissionConfig

	e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		dir, err := sdk.AgentDir()
		if err != nil {
			dir, _ = os.UserHomeDir()
			dir = filepath.Join(dir, ".pig", "agent")
		}
		cfg, err = loadConfig(dir)
		if err != nil {
			ctx.Notify("permissions: " + err.Error() + " — all calls fail closed to ask", "error")
			cfg = &permissionConfig{surfaces: map[string]*orderedRules{}}
		}
		grants = sessionGrants{}
		return nil, nil
	})

	ask := func(ctx sdk.Context, surface, text string) (allowed bool, reason string) {
		if cfg.yolo {
			return true, ""
		}
		if grants[surface+"\x00"+text] {
			return true, ""
		}
		if ctx.Mode() != "tui" {
			return false, "permission ask is required and no UI is available"
		}
		// The select dialog has no message field, so the command rides in
		// the title, collapsed to one line. Not truncated: the user should
		// see the full command they are approving.
		oneline := strings.Join(strings.Fields(text), " ")
		choice, ok, err := ctx.Select(fmt.Sprintf("Allow %s?  %s", surface, oneline), []string{
			"Approve",
			"Approve for this session",
			"Deny",
		})
		if err != nil || !ok || choice == nil {
			return false, "permission dialog was dismissed"
		}
		// Pi's select() resolves to the option's text (a string); some RPC
		// clients answer with the index instead. Accept both.
		switch answer := choice.(type) {
		case string:
			switch answer {
			case "Approve":
				return true, ""
			case "Approve for this session":
				grants[surface+"\x00"+text] = true
				return true, ""
			case "Deny":
				return false, "denied by the user"
			}
			return false, "permission dialog returned an unexpected answer"
		case float64:
			switch int(answer) {
			case 0:
				return true, ""
			case 1:
				grants[surface+"\x00"+text] = true
				return true, ""
			default:
				return false, "denied by the user"
			}
		default:
			return false, "permission dialog returned an unexpected answer"
		}
	}

	e.OnEvent(sdk.EventToolCall, func(ctx sdk.Context, event map[string]any) (any, error) {
		if cfg == nil {
			return nil, nil
		}
		toolName, _ := event["toolName"].(string)
		input, _ := event["input"].(map[string]any)

		// ── bash surface: every quote-aware segment must pass ──
		if toolName == "bash" || toolName == "powershell" {
			command, _ := input["command"].(string)
			surface := cfg.surfaces[toolName]
			for _, segment := range shellSegments(command) {
				action, reason := "", ""
				if surface != nil {
					action, reason = surface.decide(segment)
				}
				if action == "" {
					if def := cfg.surfaces["*"]; def != nil {
						action, _ = def.decide("*")
					}
				}
				switch action {
				case "allow":
					continue
				case "ask":
					allowed, denyReason := ask(ctx, toolName, segment)
					if !allowed {
						return map[string]any{
							"block":  true,
							"reason": fmt.Sprintf("Permission rules require approval for: %s\n%s", segment, orDefault(reason, denyReason)),
						}, nil
					}
				default: // deny or unknown action: fail closed
					return map[string]any{
						"block":  true,
						"reason": denyMessage(toolName, segment, reason),
					}, nil
				}
			}
			return nil, nil
		}

		// ── mcp surface: candidates decide; rule order wins over candidate order ──
		if strings.HasPrefix(toolName, "mcp__") {
			surface := cfg.surfaces["mcp"]
			action, reason := surface.decideAny(mcpCandidates(toolName))
			if action == "" {
				if def := cfg.surfaces["*"]; def != nil {
					action, _ = def.decide("*")
				}
			}
			if action == "deny" || action != "allow" && action != "ask" && action != "" {
				return map[string]any{"block": true, "reason": denyMessage(toolName, toolName, reason)}, nil
			}
			if action == "ask" {
				if allowed, denyReason := ask(ctx, toolName, toolName); !allowed {
					return map[string]any{"block": true, "reason": denyMessage(toolName, toolName, denyReason)}, nil
				}
			}
			return nil, nil
		}

		// ── path surface: path-bearing tools check every path argument ──
		if pathBearingTools[toolName] {
			pathSurface := cfg.surfaces["path"]
			for _, p := range stringArgs(input) {
				action, reason := "", ""
				if pathSurface != nil {
					action, reason = pathSurface.decide(p)
				}
				if action == "deny" {
					return map[string]any{"block": true, "reason": denyMessage(toolName, p, reason)}, nil
				}
			}
		}

		return nil, nil
	})

	return e
}

func denyMessage(tool, target, reason string) string {
	msg := fmt.Sprintf("Blocked by permission rules: %s %s", tool, target)
	if reason != "" {
		msg += "\n" + reason
	}
	return msg
}

func orDefault(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}
