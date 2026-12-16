// Package model_agents_md overrides AGENTS.md-style context files per model.
//
// Configuration, merged in this order — first match wins:
//
//  1. the "modelAgentsMd" key of settings.json (global or project, as
//     merged by the host);
//  2. <cwd>/.pig/model-agents-md.json      (project file);
//  3. <configHome>/agent/model-agents-md.json  (global file;
//     <configHome> itself is also checked).
//
// Shape (the settings key holds the same object as the file):
//
//	{
//	  "modelAgentsMd": {
//	    "overrides": [
//	      { "model": "anthropic/claude-*", "file": "agents/claude.md" },
//	      { "model": "*gpt-5*", "file": "~/agents/gpt.md" }
//	    ],
//	    "default": "agents/fallback.md"
//	  }
//	}
//
// A pattern containing * or ? is matched whole-string, case folded (a * also
// matches "/"), against both "provider/model" and the bare model id; any
// other pattern is a case-folded substring match against both. Relative file
// paths resolve against the directory of the config that defined them: the
// config file's directory for files, <configHome>/agent for the settings key.
package model_agents_md

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// rule maps one model pattern to one override file.
type rule struct {
	Model string `json:"model"`
	File  string `json:"file"`
}

// config is the JSON shape shared by the settings key and the config files.
type config struct {
	Overrides []rule  `json:"overrides"`
	Default   *string `json:"default"`
}

// configSource pairs one decoded config with the directory its relative
// override paths resolve against.
type configSource struct {
	dir string
	cfg *config
}

const configName = "model-agents-md.json"

// statusKey is the statusbar line the extension owns.
const statusKey = "model-agents-md"

// agentsFamilies are the context-file basenames the extension may override,
// lowercased. Mirrors PiG's context-file discovery (AGENTS.override.md,
// AGENTS.md/AGENTS.MD, CLAUDE.md/CLAUDE.MD).
var agentsFamilies = map[string]bool{
	"agents.override.md": true,
	"agents.md":          true,
	"claude.md":          true,
}

func Extension() *sdk.Extension {
	e := sdk.New("model-agents-md")

	e.Command("agents-md", "Show the active model and which AGENTS.md override applies.",
		func(ctx sdk.Context, _ string) error {
			model := ctx.ModelQualified()
			if model == "" {
				ctx.Notify("no model selected", "warn")
				return nil
			}
			override, err := resolveOverride(ctx, model)
			if err != nil {
				ctx.Notify(fmt.Sprintf("model-agents-md: %v", err), "error")
				return nil
			}
			if override == "" {
				ctx.Notify(fmt.Sprintf("model %s: no override, stock context files", model), "info")
				return nil
			}
			ctx.Notify(fmt.Sprintf("model %s: AGENTS.md override -> %s", model, override), "info")
			return nil
		})

	// Show a status line only while a per-model override applies: a clear
	// text removes the line, so a session on the stock AGENTS.md stays
	// silent. Runs without a matching rule clear a stale line too.
	setOverrideStatus := func(ctx sdk.Context, override string, err error) {
		switch {
		case err != nil:
			msg := fmt.Sprintf("agents-md: %v", err)
			if len(msg) > 64 {
				msg = msg[:61] + "..."
			}
			ctx.SetStatus(statusKey, msg)
		case override == "":
			ctx.SetStatus(statusKey, "")
		default:
			ctx.SetStatus(statusKey, "agents-md: "+filepath.Base(override))
		}
	}

	// Re-evaluate when the user switches models mid-session.
	e.OnEvent("model_select", func(ctx sdk.Context, data map[string]any) (any, error) {
		model := ctx.ModelQualified()
		if model == "" {
			return nil, nil
		}
		override, err := resolveOverride(ctx, model)
		setOverrideStatus(ctx, override, err)
		return nil, nil
	})

	e.OnEvent("before_agent_start", func(ctx sdk.Context, data map[string]any) (any, error) {
		model := ctx.ModelQualified()
		if model == "" {
			return nil, nil
		}
		override, err := resolveOverride(ctx, model)
		setOverrideStatus(ctx, override, err)
		if err != nil {
			return nil, err
		}
		if override == "" {
			return nil, nil
		}
		return nil, applyOverride(data, override)
	})

	return e
}

// resolveOverride returns the override file for model, or "" when the model
// matches nothing. The settings key precedes config files, project precedes
// global; the first matching rule wins; "default" applies only when no rule
// matches.
func resolveOverride(ctx sdk.Context, model string) (string, error) {
	configHome, err := ctx.ConfigHome()
	if err != nil {
		return "", fmt.Errorf("config home: %w", err)
	}
	agentDir := filepath.Join(configHome, "agent")

	sources := make([]configSource, 0, 4)
	// ConfigHome is the config root (~/.pig); the agent directory lives
	// directly below it.
	if cfg, err := settingsConfig(ctx, agentDir); err != nil {
		return "", err
	} else if cfg != nil {
		sources = append(sources, configSource{agentDir, cfg})
	}
	for _, dir := range []string{
		filepath.Join(ctx.Cwd(), ".pig"),
		agentDir,
		configHome,
	} {
		cfg, err := fileConfig(dir)
		if err != nil {
			return "", err
		}
		if cfg != nil {
			sources = append(sources, configSource{dir, cfg})
		}
	}
	return resolveFromSources(sources, model)
}

// settingsConfig extracts the "modelAgentsMd" key from the effective
// settings. It returns nil (no source) when the host sent no settings or the
// key is absent, and an error when the key is present but malformed.
func settingsConfig(ctx sdk.Context, base string) (*config, error) {
	settings, err := ctx.GetSettings()
	if err != nil {
		return nil, nil //nolint:nilerr // no settings from the host: files still apply
	}
	raw, ok := settings["modelAgentsMd"]
	if !ok || raw == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("modelAgentsMd in settings: %w", err)
	}
	var cfg config
	if err := json.Unmarshal(encoded, &cfg); err != nil {
		return nil, fmt.Errorf("modelAgentsMd in settings: %w", err)
	}
	return &cfg, nil
}

// fileConfig reads <dir>/<configName>. It returns nil (no source) when the
// file does not exist.
func fileConfig(dir string) (*config, error) {
	raw, err := os.ReadFile(filepath.Join(dir, configName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var cfg config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", dir, err)
	}
	return &cfg, nil
}

// resolveFromSources is the pure lookup core of resolveOverride.
func resolveFromSources(sources []configSource, model string) (string, error) {
	for _, src := range sources {
		for _, r := range src.cfg.Overrides {
			if r.Model != "" && r.File != "" && matchModel(r.Model, model) {
				return expandPath(r.File, src.dir), nil
			}
		}
		if src.cfg.Default != nil && *src.cfg.Default != "" {
			return expandPath(*src.cfg.Default, src.dir), nil
		}
	}
	return "", nil
}

// matchModel: glob patterns match whole strings, plain patterns are
// substrings, both case-folded, against the qualified and bare model id.
// Unlike path.Match, * also matches "/", so "deepseek-*" matches ids such as
// "openrouter/deepseek/deepseek-chat".
func matchModel(pattern, model string) bool {
	p := strings.ToLower(pattern)
	qualified := strings.ToLower(model)
	bare := qualified
	if i := strings.Index(qualified, "/"); i >= 0 {
		bare = qualified[i+1:]
	}
	if strings.ContainsAny(p, "*?") {
		re, err := globRegexp(p)
		if err != nil {
			return false
		}
		return re.MatchString(qualified) || re.MatchString(bare)
	}
	return strings.Contains(qualified, p) || strings.Contains(bare, p)
}

// globRegexp compiles a case-folded glob: * matches any run of characters
// including "/", ? matches one character, everything else is literal.
func globRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range glob {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// applyOverride rewrites the last AGENTS.md-family entry of
// systemPromptOptions.contextFiles with the override file's path and content,
// or appends such an entry when the prompt has none. Edits to this map are
// shipped back to the host with the handler reply.
func applyOverride(data map[string]any, overridePath string) error {
	content, err := os.ReadFile(overridePath)
	if err != nil {
		return fmt.Errorf("read override %s: %w", overridePath, err)
	}
	options, _ := data["systemPromptOptions"].(map[string]any)
	if options == nil {
		return fmt.Errorf("before_agent_start: no systemPromptOptions")
	}
	files, _ := options["contextFiles"].([]any)
	entry := map[string]any{"path": overridePath, "content": string(content)}
	for i := len(files) - 1; i >= 0; i-- {
		file, _ := files[i].(map[string]any)
		if file == nil {
			continue
		}
		if agentsFamilies[strings.ToLower(filepath.Base(fmt.Sprint(file["path"])))] {
			files[i] = entry
			options["contextFiles"] = files
			return nil
		}
	}
	options["contextFiles"] = append(files, entry)
	return nil
}

// expandPath resolves ~ and makes relative paths relative to base (the config
// file's directory).
func expandPath(p, base string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}
