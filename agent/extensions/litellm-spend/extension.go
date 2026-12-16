// litellm-spend: reports the user's LiteLLM spend for the current month as
// a status line entry (ui.setStatus), which the statusbar extension renders
// as a bold accent segment. Read-only against the sardine gateway, which
// injects the master key, so no credentials live here.
//
// Endpoint (LiteLLM proxy): the date-ranged route is
// GET /user/daily/activity?start_date=YYYY-MM-DD&end_date=YYYY-MM-DD[&user_id=...]
// returning SpendAnalyticsPaginatedResponse with metadata.total_spend.
// An unknown gateway or LiteLLM failure clears the status, never blocks
// the session.
//
// Scope: SARDINE_LITELLM_USER_ID (or LITELLM_USER_ID) names the user. When
// unset the request omits user_id, which an admin key resolves to the
// whole-proxy view — right for a single-user deployment, so set the variable
// on shared proxies.
package litellm_spend

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

const gateway = "http://127.0.0.1:8080"
const statusKey = "litellm-spend"
const deltaKey = "litellm-spend-delta" // the statusbar renders this dim
const overKey = "litellm-spend-over"  // the statusbar renders this error-red

// monthlyLimit is the hard monthly spend budget (dollars) the daily pace
// indicator tracks against.
const monthlyLimit = 300.0

var httpClient = &http.Client{Timeout: 5 * time.Second}

func Extension() *sdk.Extension {
	e := sdk.New("litellm-spend")

	userID := os.Getenv("SARDINE_LITELLM_USER_ID")
	if userID == "" {
		userID = os.Getenv("LITELLM_USER_ID")
	}

	refresh := func(ctx sdk.Context, _ map[string]any) (any, error) {
		spend, ok := monthlySpend(userID)
		if !ok {
			ctx.SetStatus(statusKey, "")
			ctx.SetStatus(deltaKey, "")
			ctx.SetStatus(overKey, "")
			return nil, nil
		}
		ctx.SetStatus(statusKey, formatSpend(spend))
		paceKeys(ctx, spend, time.Now())
		return nil, nil
	}
	// Same cadence as statusbar's re-push events, so the footer repaints
	// with fresh spend after startup and every turn.
	e.OnEvent(sdk.EventSessionStart, refresh)
	e.OnEvent(sdk.EventTurnEnd, refresh)

	return e
}

// monthlySpend sums the month-to-date spend through the gateway.
func monthlySpend(userID string) (float64, bool) {
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return fetchDailyActivity(userID, start, now)
}

// paceKeys publishes the daily pace delta against monthlyLimit, measured in
// local time. The delta assumes a linear burn: budget-through-today minus
// actual month-to-date spend. Negative means you may still spend that much
// today and finish exactly on limit (dim); positive means you are that much
// over pace (error-red).
func paceKeys(ctx sdk.Context, spend float64, now time.Time) {
	days := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()).Day()
	delta := monthlyLimit*float64(now.Day())/float64(days) - spend
	if delta >= 0 {
		ctx.SetStatus(overKey, "")
		ctx.SetStatus(deltaKey, fmt.Sprintf("-$%.2f d", delta))
	} else {
		ctx.SetStatus(deltaKey, "")
		ctx.SetStatus(overKey, fmt.Sprintf("+$%.2f d", -delta))
	}
}

// fetchDailyActivity reads GET /user/daily/activity and returns the
// month-to-date spend. The route is paginated with a small server-side page
// size (and metadata.total_spend is per-page, not per-window), so sum
// total_spend across pages until has_more is false.
func fetchDailyActivity(userID string, start, end time.Time) (float64, bool) {
	q := url.Values{}
	q.Set("start_date", start.Format("2006-01-02"))
	q.Set("end_date", end.Format("2006-01-02"))
	q.Set("page_size", "100")
	if userID != "" {
		q.Set("user_id", userID)
	}
	var total float64
	// A month has at most 31 daily rows; even one row per page cannot need
	// more pages than this, so the cap doubles as a runaway guard.
	for page := 1; page <= 31; page++ {
		q.Set("page", strconv.Itoa(page))
		res, err := httpClient.Get(gateway + "/litellm/user/daily/activity?" + q.Encode())
		if err != nil {
			return 0, false
		}
		var payload struct {
			Metadata struct {
				TotalSpend float64 `json:"total_spend"`
				HasMore    bool    `json:"has_more"`
			} `json:"metadata"`
		}
		err = json.NewDecoder(res.Body).Decode(&payload)
		res.Body.Close()
		if err != nil || res.StatusCode < 200 || res.StatusCode >= 300 {
			return 0, false
		}
		total += payload.Metadata.TotalSpend
		if !payload.Metadata.HasMore {
			return total, true
		}
	}
	return total, true
}

// formatSpend renders dollars with cent precision, widening only below one
// cent so tiny amounts still show.
func formatSpend(spend float64) string {
	if spend >= 0.01 {
		return fmt.Sprintf("$%.2f mo", spend)
	}
	return fmt.Sprintf("$%.4f mo", spend)
}
