package ascii_spinner

import sdk "github.com/MichaelKinsy/PiG/extensions/sdk"

var frames = []string{"|", "/", "-", "\\"}

const intervalMs = 120

func Extension() *sdk.Extension {
	e := sdk.New("ascii-spinner")

	e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		_ = ctx.SetWorkingIndicator(map[string]any{
			"frames":     frames,
			"intervalMs": intervalMs,
		})
		return nil, nil
	})

	return e
}
