package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"github.com/xy200303/runbox/internal/shared/docker"
)

var (
	colorBrand   = lipgloss.AdaptiveColor{Light: "#1C50F6", Dark: "#5B8CFF"}
	colorSuccess = lipgloss.AdaptiveColor{Light: "#059669", Dark: "#34D399"}
	colorWarn    = lipgloss.AdaptiveColor{Light: "#D97706", Dark: "#FBBF24"}
	colorDanger  = lipgloss.AdaptiveColor{Light: "#DC2626", Dark: "#F87171"}
	colorMuted   = lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"}
	colorBorder  = lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#334155"}
)

type uiStyles struct {
	renderer *lipgloss.Renderer
	card     lipgloss.Style
	title    lipgloss.Style
	label    lipgloss.Style
	ok       lipgloss.Style
	warn     lipgloss.Style
	err      lipgloss.Style
	muted    lipgloss.Style
	code     lipgloss.Style
}

func newUIStyles(w io.Writer) uiStyles {
	r := lipgloss.NewRenderer(w)
	return uiStyles{
		renderer: r,
		card: r.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(0, 2),
		title: r.NewStyle().Foreground(colorBrand).Bold(true),
		label: r.NewStyle().Foreground(colorMuted),
		ok:    r.NewStyle().Foreground(colorSuccess).Bold(true),
		warn:  r.NewStyle().Foreground(colorWarn).Bold(true),
		err:   r.NewStyle().Foreground(colorDanger).Bold(true),
		muted: r.NewStyle().Foreground(colorMuted),
		code:  r.NewStyle().Foreground(colorBrand),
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
		lines = append(lines, s.title.Render(heading))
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

func runboxHuhTheme() *huh.Theme {
	t := huh.ThemeCharm()
	t.Focused.Title = t.Focused.Title.Foreground(colorBrand).Bold(true)
	t.Focused.SelectSelector = t.Focused.SelectSelector.Foreground(colorBrand)
	t.Focused.SelectedOption = t.Focused.SelectedOption.Foreground(colorBrand).Bold(true)
	t.Focused.FocusedButton = t.Focused.FocusedButton.Background(colorBrand).Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
	return t
}

func newGradientBar() progress.Model {
	return progress.New(
		progress.WithScaledGradient("#1C50F6", "#10B981"),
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
