// Grill: read-only Socratic interview loop with the original plugin's prompt.
//
// /grill <topic>  start a session
// /grill stop     end it
package grill

import (
	"encoding/json"
	"fmt"
	"strings"

	"example.com/readonly"
	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

type grillState struct {
	active bool
	topic  string
}

const stateEntry = "grill-state"

var mutatingTools = map[string]bool{
	"edit": true, "write": true, "multiedit": true,
	"bg_run": true, "bg_run_pi_attested": true,
}

const outputCatalog = "GitHub issues, design doc, README.md, ADR, PRD, implementation plan, research brief, summary/decision memo, tutorial/content outline, test plan/QA checklist, changelog/release notes"

func persist(ctx sdk.Context, s grillState) {
	_ = ctx.AppendEntry(stateEntry, map[string]any{"active": s.active, "topic": s.topic})
}

func updateUi(ctx sdk.Context, s grillState) {
	if !s.active {
		ctx.ClearStatus("grill")
		return
	}
	topic := s.topic
	if len(topic) > 60 {
		topic = topic[:57] + "..."
	}
	ctx.SetStatus("grill", fmt.Sprintf("grill: %s", topic))
}

func grillSection(topic string) string {
	return fmt.Sprintf(`
[GRILL ME EXTENSION ACTIVE]
Topic:
%s

Configuration:
- Grilling style: thorough default
- Research mode: auto
- Phase: interview; read-only enforcement active

Behavior:
- Apply the Socratic method to reach shared understanding of the topic.
- Avoid hardcoded interview phases. Adapt the dimensions you explore to the subject and to the user's expertise.
- Use one thorough default style throughout the interview.
- Be relentlessly curious but collaborative: challenge vague answers, surface contradictions, and test assumptions without changing persona.
- Ask mostly one focused question at a time, then stop and wait. Small grouped questions are allowed only when inseparable.
- Ask more than the minimum needed for a shallow summary: keep drilling until the meaningful dependency branches are resolved, contradicted, or intentionally deferred. Prefer one more high-value question over premature readiness.
- Walk dependent branches one at a time. If an answer changes upstream assumptions, revisit affected downstream decisions before moving on.
- With every question, present 2-5 concrete answer options in chat and mark your recommended option as recommended. The user may pick one, edit one, or answer freely.
- Keep a coverage checklist and decision-branch ledger in the checkpoint; mark branches resolved, deferred, or still open as understanding evolves.
- For coding/project contexts, if a question can be answered by inspecting available files or code, inspect with read-only tools instead of asking.

Read-only:
- Do not implement, edit files, create issues, install packages, or run mutating commands during a grill session.
- Read-only tools are allowed: file reads, searches, read-only git/npm commands, and web research. gh is not permitted at all.
- If the user asks for changes while the session is active, tell them to run /grill stop first.

Checkpoint rule:
- The checkpoint is the durable shared understanding, and it lives in the conversation rather than in a tool.
- Maintain it as a compact Markdown block (topic, current understanding, decisions, assumptions, risks/open questions, coverage checklist). Reprint the full block whenever it meaningfully changes, then ask the next question; otherwise just ask the next question without restating it.
- Keep it adaptive: add or drop sections as the subject requires.

Readiness/output rule:
- When the major coverage branches are resolved or explicitly deferred, stop asking questions and reply with the final checkpoint plus a short summary of decisions, assumptions, and open questions.
- Before declaring the session finished, explicitly ask which output(s) to produce, naming concrete options: %s. Recommend a destination and a strategy, and make clear the user can choose one, several, or none.
- Grill mode itself stays read-only: producing the chosen artifacts happens after /grill stop. Do not start writing them inside the session.
[/GRILL ME EXTENSION ACTIVE]`, topic, outputCatalog)
}

// savedState is the JSON of a persisted grill-state custom entry.
type savedState struct {
	Type       string `json:"type"`
	CustomType string `json:"customType"`
	Data       *struct {
		Active *bool  `json:"active"`
		Topic  string `json:"topic"`
	} `json:"data"`
}

// restoreState scans the raw session entries newest-last and takes the last
// grill-state entry, as the TypeScript original did over getBranch().
func restoreState(ctx sdk.Context) grillState {
	s := grillState{active: false, topic: ""}
	entries, err := ctx.GetEntries()
	if err != nil {
		return s
	}
	for _, raw := range entries {
		var entry savedState
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		if entry.Type != "custom" || entry.CustomType != stateEntry || entry.Data == nil {
			continue
		}
		s.active = entry.Data.Active != nil && *entry.Data.Active
		s.topic = entry.Data.Topic
	}
	return s
}

func Extension() *sdk.Extension {
	e := sdk.New("grill")
	state := grillState{active: false, topic: ""}

	e.Command("grill", "Start a read-only Socratic grilling session", func(ctx sdk.Context, args string) error {
		topic := strings.TrimSpace(args)
		if topic == "stop" {
			state = grillState{active: false}
			persist(ctx, state)
			updateUi(ctx, state)
			ctx.Notify("Grill session ended.", "info")
			return nil
		}
		if topic == "" {
			ctx.Notify("Usage: /grill <topic> | /grill stop", "warning")
			return nil
		}
		state = grillState{active: true, topic: topic}
		persist(ctx, state)
		updateUi(ctx, state)
		_ = ctx.SendUserMessage(fmt.Sprintf("Grill me on this topic:\n\n%s\n\nAsk the first question.", topic), "")
		return nil
	})

	e.OnEvent(sdk.EventBeforeAgentStart, func(ctx sdk.Context, event map[string]any) (any, error) {
		if !state.active {
			return nil, nil
		}
		base, _ := event["systemPrompt"].(string)
		return map[string]any{"systemPrompt": base + grillSection(state.topic)}, nil
	})

	e.OnEvent(sdk.EventToolCall, func(ctx sdk.Context, event map[string]any) (any, error) {
		if !state.active {
			return nil, nil
		}
		toolName, _ := event["toolName"].(string)

		if mutatingTools[toolName] {
			return map[string]any{
				"block":  true,
				"reason": "Grill session is read-only. Run /grill stop before mutating anything.",
			}, nil
		}

		if toolName == "bash" {
			input, _ := event["input"].(map[string]any)
			command, _ := input["command"].(string)
			if !readonly.IsReadOnlyBash(command) {
				return map[string]any{
					"block":  true,
					"reason": fmt.Sprintf("Grill session is read-only and this command may mutate state: %s\nUse read-only commands, or /grill stop first.", command),
				}, nil
			}
			return nil, nil
		}

		if readonly.IsSharedReadOnlyTool(toolName) {
			return nil, nil
		}
		tools, err := ctx.GetAllTools()
		if err != nil {
			return nil, nil
		}
		for _, tool := range tools {
			if tool.Name == toolName && tool.Annotations != nil && tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
				return map[string]any{
					"block":  true,
					"reason": fmt.Sprintf("Grill session is read-only; %s is destructive. /grill stop first.", toolName),
				}, nil
			}
		}
		return nil, nil
	})

	e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		state = restoreState(ctx)
		updateUi(ctx, state)
		return nil, nil
	})

	return e
}
