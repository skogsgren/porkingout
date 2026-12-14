// Plan mode: a keypress toggles the session between read-only and
// implementation.
//   - ctrl+r (or /plan) pins the active tool set to the read-only tools
//     (plus bash, gated per-command) and remembers the previous set;
//   - a tool_call handler blocks anything else as a backstop (e.g. tools
//     reached through codemode while the pin is not yet re-resolved);
//   - toggling again restores the saved tool set.
package planmode

import (
	"fmt"

	"example.com/readonly"
	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

func Extension() *sdk.Extension {
	e := sdk.New("plan-mode")

	var plan bool
	var saved []string

	apply := func(ctx sdk.Context, on bool) {
		if on {
			if list, err := ctx.GetActiveTools(); err == nil && len(list) > 0 {
				saved = list
			}
			ctx.SetActiveTools(allowlisted())
			ctx.SetStatus("plan-mode", "READONLY")
			ctx.Notify("plan mode ON: write tools pinned off", "info")
		} else {
			if len(saved) > 0 {
				ctx.SetActiveTools(saved)
				saved = nil
			} else {
				ctx.RefreshTools()
			}
			ctx.ClearStatus("plan-mode")
			ctx.Notify("plan mode OFF: full tool set restored", "info")
		}
	}

	toggle := func(ctx sdk.Context) error {
		plan = !plan
		apply(ctx, plan)
		return nil
	}

	e.Shortcut("ctrl+r", "Toggle plan (read-only) mode", toggle)
	e.Command("plan", "Toggle plan (read-only) mode", func(ctx sdk.Context, _ string) error {
		return toggle(ctx)
	})

	e.OnEvent(sdk.EventToolCall, func(ctx sdk.Context, event map[string]any) (any, error) {
		if !plan {
			return nil, nil
		}
		tool, _ := event["toolName"].(string)
		if tool == "bash" {
			input, _ := event["input"].(map[string]any)
			command, _ := input["command"].(string)
			if readonly.IsReadOnlyBash(command) {
				return nil, nil
			}
			return map[string]any{
				"block": true,
				"reason": fmt.Sprintf(
					"Blocked: plan mode is on and %q may change state (ctrl+r or /plan to toggle).",
					command,
				),
			}, nil
		}
		if readonly.IsSharedReadOnlyTool(tool) {
			return nil, nil
		}
		return map[string]any{
			"block": true,
			"reason": fmt.Sprintf(
				"Blocked: plan mode is on (ctrl+r or /plan to toggle). Tool %q can change state.", tool,
			),
		}, nil
	})

	return e
}

// allowlisted intersects the read-only set with a stable order. bash rides
// along but every invocation is vetted by readonly.IsReadOnlyBash in the
// tool_call handler; codemode rides along because its nested tool calls are
// individually vetted by the same handler.
func allowlisted() []string {
	out := append([]string{}, readonly.ReadOnlyTools...)
	return append(out, "bash", "codemode")
}
