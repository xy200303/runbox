package cli

import (
	"fmt"
	"image/color"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/xy200303/runbox/internal/shared/docker"
)

// ansiPalette defines a terminal-native ANSI Base16 semantic palette.
// Primary text (ink) intentionally leaves foreground unset (using the terminal's
// own native foreground color + Bold), while accents use standard ANSI 16-color
// slots (Cyan=6, Green=2, Yellow=3, Red=1, Gray=8) that every terminal theme
// (Windows Terminal, VS Code, macOS Terminal, iTerm2, Linux, SSH) already
// calibrates against its own background—eliminating OSC 11 probing lag and
// preventing black-on-black text when huh/v2 defaults hasDarkBg to false on Windows.
type uiPalette struct {
	brand   color.Color
	muted   color.Color
	subtle  color.Color
	rail    color.Color
	success color.Color
	warn    color.Color
	danger  color.Color
}

func nativePalette() uiPalette {
	return uiPalette{
		brand:   lipgloss.Cyan,        // ANSI 6: crisp sky-blue/cyan on both dark & light themes
		muted:   lipgloss.BrightBlack, // ANSI 8: terminal-calibrated secondary gray
		subtle:  lipgloss.BrightBlack, // ANSI 8: subtle hints & key help
		rail:    lipgloss.BrightBlack, // ANSI 8: timeline rail border
		success: lipgloss.Green,       // ANSI 2: calibrated green
		warn:    lipgloss.Yellow,      // ANSI 3: calibrated yellow/amber
		danger:  lipgloss.Red,         // ANSI 1: calibrated red
	}
}

type uiStyles struct {
	card   lipgloss.Style
	title  lipgloss.Style
	ink    lipgloss.Style
	label  lipgloss.Style
	rail   lipgloss.Style
	ok     lipgloss.Style
	warn   lipgloss.Style
	err    lipgloss.Style
	muted  lipgloss.Style
	subtle lipgloss.Style
	code   lipgloss.Style
}

func newUIStyles(w io.Writer) uiStyles {
	pal := nativePalette()
	if !isTerminalWriter(w) || os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		plain := lipgloss.NewStyle()
		return uiStyles{
			card: plain.
				Border(lipgloss.RoundedBorder()).
				Padding(0, 2),
			title:  plain,
			ink:    plain,
			label:  plain,
			rail:   plain,
			ok:     plain,
			warn:   plain,
			err:    plain,
			muted:  plain,
			subtle: plain,
			code:   plain,
		}
	}
	return uiStyles{
		card: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(pal.rail).
			Padding(0, 2),
		title:  lipgloss.NewStyle().Foreground(pal.brand).Bold(true),
		ink:    lipgloss.NewStyle().Bold(true),
		label:  lipgloss.NewStyle().Foreground(pal.muted),
		rail:   lipgloss.NewStyle().Foreground(pal.rail),
		ok:     lipgloss.NewStyle().Foreground(pal.success).Bold(true),
		warn:   lipgloss.NewStyle().Foreground(pal.warn).Bold(true),
		err:    lipgloss.NewStyle().Foreground(pal.danger).Bold(true),
		muted:  lipgloss.NewStyle().Foreground(pal.muted),
		subtle: lipgloss.NewStyle().Foreground(pal.subtle),
		code:   lipgloss.NewStyle().Foreground(pal.brand),
	}
}

func (s uiStyles) renderCard(heading string, rows [][2]string, footer ...string) string {
	maxKey := 0
	for _, kv := range rows {
		w := lipgloss.Width(kv[0])
		if w > maxKey {
			maxKey = w
		}
	}
	var lines []string
	if heading != "" {
		lines = append(lines, s.ink.Render(heading))
	}
	for _, kv := range rows {
		pad := strings.Repeat(" ", max(1, maxKey-lipgloss.Width(kv[0])+2))
		lines = append(lines, s.label.Render(kv[0])+pad+kv[1])
	}
	for _, f := range footer {
		if f != "" {
			lines = append(lines, f)
		}
	}
	return s.card.Render(strings.Join(lines, "\n"))
}

// Single-axis timeline stepper helpers (`┌` -> `│` -> `◇` -> `├` -> `└`).
// Content column is strictly locked at column 5 (`"  │  "`), matching `runboxHuhTheme()`.
func (s uiStyles) printRailHeader(w io.Writer, title, subtitle string, rows [][2]string) {
	head := s.ink.Render(title)
	if subtitle != "" {
		head += "  " + s.muted.Render(subtitle)
	}
	fmt.Fprintf(w, "\n  %s  %s\n", s.title.Render("┌"), head)
	s.printRailRows(w, rows)
	fmt.Fprintf(w, "  %s\n", s.rail.Render("│"))
}

func (s uiStyles) printRailRows(w io.Writer, rows [][2]string) {
	maxKey := 0
	for _, kv := range rows {
		if kw := lipgloss.Width(kv[0]); kw > maxKey {
			maxKey = kw
		}
	}
	bar := s.rail.Render("│")
	for _, kv := range rows {
		pad := strings.Repeat(" ", max(1, maxKey-lipgloss.Width(kv[0])+3))
		fmt.Fprintf(w, "  %s  %s%s%s\n", bar, s.muted.Render(kv[0]), pad, kv[1])
	}
}

func (s uiStyles) printRailStep(w io.Writer, label, value string) {
	fmt.Fprintf(w, "  %s  %s %s %s\n  %s\n",
		s.ok.Render("◇"),
		s.muted.Render(label),
		s.subtle.Render("·"),
		s.ink.Render(value),
		s.rail.Render("│"),
	)
}

func (s uiStyles) printRailNote(w io.Writer, warn bool, text string) {
	glyph := s.ok.Render("◇")
	if warn {
		glyph = s.warn.Render("◆")
	}
	fmt.Fprintf(w, "  %s  %s\n  %s\n", glyph, s.muted.Render(text), s.rail.Render("│"))
}

func (s uiStyles) printRailSection(w io.Writer, heading string, rows [][2]string) {
	fmt.Fprintf(w, "  %s  %s\n", s.title.Render("├"), s.ink.Render(heading))
	s.printRailRows(w, rows)
	fmt.Fprintf(w, "  %s\n", s.rail.Render("│"))
}

func (s uiStyles) printRailEnd(w io.Writer, ok bool, text string) {
	glyph := s.ok.Render("✓")
	if !ok {
		glyph = s.muted.Render("·")
	}
	fmt.Fprintf(w, "  %s  %s %s\n", s.rail.Render("└"), glyph, text)
}

func isTerminalReader(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func isInteractiveTTY(in io.Reader, out io.Writer) bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") || os.Getenv("RUNBOX_PLAIN_TUI") == "1" {
		return false
	}
	if os.Getenv("RUNBOX_INSTALL_TTY") != "" && isTerminalReader(in) {
		return true
	}
	return isTerminalReader(in) && isTerminalWriter(out)
}

// runboxHuhTheme builds a terminal-native ANSI Base16 charm.land/huh/v2 theme
// aligned onto column 2's single-axis timeline rail (`"  │  "`).
// By inheriting the terminal's native foreground for primary text and using
// ANSI Base16 semantic accents, it stays high-contrast on both dark and light
// terminals even when Windows ConPTY / SSH does not emit tea.BackgroundColorMsg.
func runboxHuhTheme() huh.Theme {
	return huh.ThemeFunc(func(isDark bool) *huh.Styles {
		t := huh.ThemeBase(isDark)
		pal := nativePalette()
		railBorder := lipgloss.Border{Left: "│"}

		// Put the left timeline rail on Form.Base so the field title, options/input,
		// spacer line, and keyboard help/error footer form one continuous column-2 rail.
		t.Form.Base = lipgloss.NewStyle().
			MarginLeft(2).
			BorderStyle(railBorder).
			BorderLeft(true).
			BorderForeground(pal.brand).
			PaddingLeft(2)
		t.Group.Base = lipgloss.NewStyle()

		t.Focused.Base = lipgloss.NewStyle()
		t.Focused.Card = lipgloss.NewStyle()
		t.Focused.Title = lipgloss.NewStyle().Bold(true)
		t.Focused.NoteTitle = lipgloss.NewStyle().Bold(true).MarginBottom(1)
		t.Focused.Description = lipgloss.NewStyle().Foreground(pal.muted)
		t.Focused.ErrorIndicator = lipgloss.NewStyle().Foreground(pal.danger).SetString(" *")
		t.Focused.ErrorMessage = lipgloss.NewStyle().Foreground(pal.danger).SetString("× ")

		t.Focused.SelectSelector = lipgloss.NewStyle().Foreground(pal.brand).Bold(true).SetString("› ")
		t.Focused.NextIndicator = lipgloss.NewStyle().Foreground(pal.brand).MarginLeft(1).SetString("→")
		t.Focused.PrevIndicator = lipgloss.NewStyle().Foreground(pal.brand).MarginRight(1).SetString("←")
		t.Focused.Option = lipgloss.NewStyle()
		t.Focused.SelectedOption = lipgloss.NewStyle().Foreground(pal.brand).Bold(true)
		t.Focused.UnselectedOption = lipgloss.NewStyle()

		t.Focused.MultiSelectSelector = lipgloss.NewStyle().Foreground(pal.brand).Bold(true).SetString("› ")
		t.Focused.SelectedPrefix = lipgloss.NewStyle().Foreground(pal.brand).Bold(true).SetString("[✓] ")
		t.Focused.UnselectedPrefix = lipgloss.NewStyle().Foreground(pal.subtle).SetString("[ ] ")

		t.Focused.TextInput.Prompt = lipgloss.NewStyle().Foreground(pal.brand).Bold(true)
		t.Focused.TextInput.Cursor = lipgloss.NewStyle().Foreground(pal.brand)
		t.Focused.TextInput.CursorText = lipgloss.NewStyle().Bold(true)
		t.Focused.TextInput.Text = lipgloss.NewStyle()
		t.Focused.TextInput.Placeholder = lipgloss.NewStyle().Foreground(pal.subtle)

		btnBase := lipgloss.NewStyle().Padding(0, 2).MarginRight(1)
		t.Focused.FocusedButton = btnBase.Background(lipgloss.Color("#0284C7")).Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
		t.Focused.BlurredButton = btnBase.Foreground(pal.muted)
		t.Focused.Next = t.Focused.FocusedButton

		t.Blurred = t.Focused
		t.Blurred.Base = lipgloss.NewStyle()
		t.Blurred.Card = lipgloss.NewStyle()
		t.Blurred.Title = lipgloss.NewStyle().Foreground(pal.muted)
		t.Blurred.SelectSelector = lipgloss.NewStyle().SetString("  ")
		t.Blurred.MultiSelectSelector = lipgloss.NewStyle().SetString("  ")
		t.Blurred.NextIndicator = lipgloss.NewStyle()
		t.Blurred.PrevIndicator = lipgloss.NewStyle()

		t.Help.ShortKey = lipgloss.NewStyle().Foreground(pal.subtle).Bold(true)
		t.Help.ShortDesc = lipgloss.NewStyle().Foreground(pal.subtle)
		t.Help.ShortSeparator = lipgloss.NewStyle().Foreground(pal.rail)
		t.Help.FullKey = t.Help.ShortKey
		t.Help.FullDesc = t.Help.ShortDesc
		t.Help.FullSeparator = t.Help.ShortSeparator
		t.Help.Ellipsis = lipgloss.NewStyle().Foreground(pal.subtle)
		return t
	})
}

// runHuhField executes a single wizard prompt step on its own focused page so completed
// prompts collapse cleanly into single-line timeline entries instead of stacking cluttered fields.
func runHuhField(in io.Reader, out io.Writer, field huh.Field) error {
	return huh.NewForm(huh.NewGroup(field)).
		WithTheme(runboxHuhTheme()).
		WithInput(in).
		WithOutput(out).
		Run()
}

func newGradientBar() progress.Model {
	return progress.New(
		progress.WithColors(lipgloss.Color("#1C50F6"), lipgloss.Color("#10B981")),
		progress.WithScaled(true),
		progress.WithWidth(26),
		progress.WithoutPercentage(),
	)
}

// newByteProgressPrinter renders a smooth Charm gradient progress bar for HTTP
// package downloads (`runbox upgrade`).
func newByteProgressPrinter(w io.Writer, label string, forceTTY bool) (func(downloaded, total int64), func()) {
	tty := forceTTY || isTerminalWriter(w)
	ui := newUIStyles(w)
	bar := newGradientBar()

	var mu sync.Mutex
	var lastRender time.Time
	startTime := time.Now()
	lastBucket := -1
	rendered := false

	update := func(downloaded, total int64) {
		mu.Lock()
		defer mu.Unlock()

		ratio := 0.0
		pct := 0
		if total > 0 {
			ratio = float64(downloaded) / float64(total)
			if ratio > 1 {
				ratio = 1
			}
			pct = int(ratio * 100)
		}

		now := time.Now()
		elapsed := max(0.05, now.Sub(startTime).Seconds())
		mbps := (float64(downloaded) / (1024 * 1024)) / elapsed

		if tty {
			if now.Sub(lastRender) < 80*time.Millisecond && pct < 100 {
				return
			}
			lastRender = now
			if total > 0 {
				fmt.Fprintf(w, "\r  %s %s %3d%%  %5.1f/%5.1f MB  %s   ",
					ui.muted.Render(label),
					bar.ViewAs(ratio),
					pct,
					float64(downloaded)/(1024*1024),
					float64(total)/(1024*1024),
					ui.muted.Render(fmt.Sprintf("%.1f MB/s", mbps)),
				)
			} else {
				fmt.Fprintf(w, "\r  %s %5.1f MB  %s   ",
					ui.muted.Render(label),
					float64(downloaded)/(1024*1024),
					ui.muted.Render(fmt.Sprintf("%.1f MB/s", mbps)),
				)
			}
			rendered = true
			return
		}

		bucket := pct / 25
		if total > 0 && bucket != lastBucket {
			lastBucket = bucket
			fmt.Fprintf(w, "  %s: %d%% (%.1f / %.1f MB)\n",
				label, pct, float64(downloaded)/(1024*1024), float64(total)/(1024*1024))
		}
	}

	finish := func() {
		mu.Lock()
		defer mu.Unlock()
		if tty && rendered {
			fmt.Fprintln(w)
			rendered = false
		}
	}
	return update, finish
}

// newStyledPullProgressPrinter renders a smooth Charm gradient progress bar for
// Docker image layer streams (`runbox pull`, `runbox setup`, `runbox upgrade`).
func newStyledPullProgressPrinter(w io.Writer, forceTTY bool) (func(docker.PullProgress), func()) {
	tty := forceTTY || isTerminalWriter(w)
	ui := newUIStyles(w)
	bar := newGradientBar()

	var mu sync.Mutex
	var lastRender time.Time
	lastBucket := -1
	lastSource := ""
	renderedLine := false

	onProgress := func(p docker.PullProgress) {
		mu.Lock()
		defer mu.Unlock()

		if p.Source != "" && p.Source != lastSource {
			if tty && renderedLine {
				fmt.Fprintln(w)
				renderedLine = false
			}
			if lastSource != "" {
				fmt.Fprintf(w, "  %s %s\n", ui.warn.Render("↻"), ui.muted.Render("Fallback mirror: "+p.Source))
			}
			lastSource = p.Source
			lastBucket = -1
		}

		ratio := 0.0
		pct := 0
		if p.Total > 0 {
			ratio = float64(p.Downloaded) / float64(p.Total)
			if ratio > 1 {
				ratio = 1
			}
			pct = int(ratio * 100)
		} else if p.TotalLayers > 0 {
			ratio = float64(p.DoneLayers) / float64(p.TotalLayers)
			pct = int(ratio * 100)
		}

		now := time.Now()
		if tty {
			if now.Sub(lastRender) < 85*time.Millisecond && pct < 100 && p.DoneLayers < p.TotalLayers {
				return
			}
			lastRender = now
			if p.Total > 0 {
				fmt.Fprintf(w, "\r  %s %3d%%  %6.1f / %6.1f MB  %s   ",
					bar.ViewAs(ratio),
					pct,
					float64(p.Downloaded)/(1024*1024),
					float64(p.Total)/(1024*1024),
					ui.muted.Render(fmt.Sprintf("layers %d/%d", p.DoneLayers, p.TotalLayers)),
				)
			} else if p.TotalLayers > 0 {
				fmt.Fprintf(w, "\r  %s %3d%%  %s   ",
					bar.ViewAs(ratio),
					pct,
					ui.muted.Render(fmt.Sprintf("layers %d/%d (%s)", p.DoneLayers, p.TotalLayers, p.Status)),
				)
			} else if p.Status != "" {
				fmt.Fprintf(w, "\r  %s   ", ui.muted.Render(p.Status+"..."))
			}
			renderedLine = true
			return
		}

		bucket := pct / 20
		if bucket != lastBucket && (p.Total > 0 || p.TotalLayers > 0) {
			lastBucket = bucket
			if p.Total > 0 {
				fmt.Fprintf(w, "  Progress: %d%% (%.1f / %.1f MB, layers %d/%d)\n",
					pct, float64(p.Downloaded)/(1024*1024), float64(p.Total)/(1024*1024), p.DoneLayers, p.TotalLayers)
			} else {
				fmt.Fprintf(w, "  Progress: layers %d/%d\n", p.DoneLayers, p.TotalLayers)
			}
		}
	}

	finish := func() {
		mu.Lock()
		defer mu.Unlock()
		if tty && renderedLine {
			fmt.Fprintln(w)
			renderedLine = false
		}
	}
	return onProgress, finish
}
