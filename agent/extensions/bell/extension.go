package bell

import (
	"sync"
	"time"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

const debounce = 500 * time.Millisecond

var (
	mu       sync.Mutex
	lastRing time.Time
)

func Extension() *sdk.Extension {
	e := sdk.New("bell")

	ring := func(ctx sdk.Context) {
		if ctx.Mode() != "tui" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		now := time.Now()
		if now.Sub(lastRing) < debounce {
			return
		}
		lastRing = now
		_ = ctx.Bell()
	}

	e.OnEvent(sdk.EventAgentSettled, func(ctx sdk.Context, event map[string]any) (any, error) {
		if aborted, _ := event["aborted"].(bool); aborted {
			return nil, nil
		}
		ring(ctx)
		return nil, nil
	})

	e.OnEvent(sdk.EventUIPromptStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		ring(ctx)
		return nil, nil
	})

	return e
}
