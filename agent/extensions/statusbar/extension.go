// Statusbar: one-line replacement for the stock footer.
package statusbar

import (
	"fmt"
	"sort"
	"strings"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

const separator = " │ "

func Extension() *sdk.Extension {
	e := sdk.New("statusbar")

	// Session cost lives in the litellm-spend extension now, delivered as
	// an ordinary extension status and rendered from ExtensionStatuses()
	// below; the local per-session accumulator is gone.

	install := func(ctx sdk.Context) {
		// Ignored by the SDK when there is no UI or in RPC mode.
		_ = ctx.SetFooterRenderer(func(width int) []string {
			return renderLine(ctx, width)
		})
	}

	e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		install(ctx)
		_, _ = ctx.OnThemeChange(func(ctx sdk.Context, _ sdk.UITheme) {
			install(ctx)
		})
		return nil, nil
	})

	// Footer data only carries statuses, git branch and provider count, so
	// these events re-push for state it does not replicate.
	for _, event := range []string{
		sdk.EventTurnEnd,
		sdk.EventAgentStart,
		sdk.EventModelSelect,
		sdk.EventThinkingLevelSelect,
	} {
		e.OnEvent(event, func(ctx sdk.Context, _ map[string]any) (any, error) {
			install(ctx)
			return nil, nil
		})
	}

	return e
}

// segment is one footer field: the plain text, the theme token to color it
// with and whether it stands out bold. An empty token means the dim base.
type segment struct {
	text  string
	token string
	bold  bool
}

// renderLine builds the single footer row, segments ordered most to least
// valuable: extension statuses, model + thinking, context, git branch.
// The base is dim; statuses render bold and colored.
func renderLine(ctx sdk.Context, width int) []string {
	if width <= 0 {
		return nil // the host has not reported a size yet
	}
	theme := ctx.UITheme()

	var segs []segment

	statuses := ctx.FooterData().ExtensionStatuses()
	keys := make([]string, 0, len(statuses))
	for k, text := range statuses {
		if text != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		segs = append(segs, segment{text: statuses[k], token: statusToken(k), bold: true})
	}

	base := func(text string) segment { return segment{text: text} }

	if info, err := ctx.GetModelInfo(); err == nil && info != nil {
		name := info.Name
		if name == "" {
			name = info.ID
		}
		if level, err := ctx.GetThinkingLevel(); err == nil && level != "" && level != "none" {
			name += " · " + level
		}
		segs = append(segs, base(name))
	}

	if usage, err := ctx.GetContextUsage(); err == nil && usage != nil && usage.Percent != nil {
		segs = append(segs, base(fmt.Sprintf("ctx %.0f%%", *usage.Percent)))
	}

	if branch, ok := ctx.FooterData().GitBranch(); ok {
		segs = append(segs, base(branch))
	}

	parts := make([]string, 0, len(segs))
	for _, s := range segs {
		token := s.token
		if token == "" {
			token = "dim"
		}
		text := theme.Fg(token, s.text)
		if s.bold {
			text = theme.Bold(text)
		}
		parts = append(parts, text)
	}
	return []string{fit(parts, theme.Fg("dim", separator), width)}
}

// statusToken picks the theme color for a status: pace-over-budget is an
// error, the daily pace delta is dim, the read-only pin is a caution,
// everything else an accent. accent and warning are required theme roles,
// and the bundled themes also define error, so Fg cannot panic on a loaded
// theme.
func statusToken(key string) string {
	switch {
	case strings.Contains(key, "-over"):
		return "error"
	case strings.Contains(key, "-delta"):
		return "" // dim base
	}
	if strings.Contains(strings.ToLower(key), "plan") {
		return "warning"
	}
	return "accent"
}

// fit joins the segments with sep and drops trailing (least valuable)
// segments until the row fits the terminal width.
func fit(segs []string, sep string, width int) string {
	for len(segs) > 0 {
		line := strings.Join(segs, sep)
		if visibleWidth(line) <= width {
			return line
		}
		segs = segs[:len(segs)-1]
	}
	return ""
}

// visibleWidth measures display columns: escape sequences stripped, East
// Asian wide and fullwidth runes counted as two columns.
func visibleWidth(s string) int {
	w := 0
	inEsc := false
	for _, r := range s {
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false // final byte of a CSI sequence
			}
			continue
		}
		if r == 0x1b {
			inEsc = true
			continue
		}
		w += runeWidth(r)
	}
	return w
}

func runeWidth(r rune) int {
	switch {
	case r == 0 || r < 32 || (r >= 0x7f && r < 0xa0):
		return 0
	case (r >= 0x1100 && r <= 0x115f) || // Hangul Jamo
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) || // CJK radicals..Yi
		(r >= 0xac00 && r <= 0xd7a3) || // Hangul syllables
		(r >= 0xf900 && r <= 0xfaff) || // CJK compatibility ideographs
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) || // fullwidth forms
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1f64f) || // emoji
		(r >= 0x1f900 && r <= 0x1f9ff) ||
		(r >= 0x20000 && r <= 0x3fffd): // CJK extensions
		return 2
	}
	return 1
}
