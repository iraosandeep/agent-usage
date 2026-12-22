// Package ui is the Bubble Tea TUI, laid out like devsweep: a badge header,
// a left list of agents, a bordered detail pane, an info box and a key bar.
package ui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/iraosandeep/agent-usage/internal/config"
	"github.com/iraosandeep/agent-usage/internal/provider"
)

// ---- palette ----

var (
	cAccent = lipgloss.Color("#56B6DC")
	cText   = lipgloss.Color("#D7DAE0")
	cDim    = lipgloss.Color("#6E7681")
	cFaint  = lipgloss.Color("#3B4048")
	cGreen  = lipgloss.Color("#7EC16E")
	cYellow = lipgloss.Color("#E5A84B")
	cRed    = lipgloss.Color("#E06C75")
	cSelBg  = lipgloss.Color("#2C313A")

	sText   = lipgloss.NewStyle().Foreground(cText)
	sDim    = lipgloss.NewStyle().Foreground(cDim)
	sFaint  = lipgloss.NewStyle().Foreground(cFaint)
	sAccent = lipgloss.NewStyle().Foreground(cAccent)
	sBold   = lipgloss.NewStyle().Foreground(cText).Bold(true)
	sBadge  = lipgloss.NewStyle().Background(cAccent).Foreground(lipgloss.Color("#1B1D21")).Bold(true).Padding(0, 1)
	sKey    = lipgloss.NewStyle().Foreground(cText).Bold(true)
)

func levelColor(p float64) lipgloss.Color {
	switch {
	case p < 0:
		return cDim
	case p >= 50:
		return cGreen
	case p >= 20:
		return cYellow
	default:
		return cRed
	}
}

// ---- model ----

type slot struct {
	p       provider.Provider
	res     provider.Result
	loading bool
	fetched bool
	gen     int
}

type resultMsg struct {
	id  string
	gen int
	res provider.Result
}

type Model struct {
	slots      []slot // every agent, in configured order
	cfg        config.Config
	editable   bool // false when the agent list was filtered on the command line
	showHidden bool
	cursor     int // index into visible()
	w, h       int
	spin       spinner.Model
	booting    bool // first load: show the centered loading screen
	started    time.Time
	took       time.Duration
	updated    time.Time
	flash      string
}

// New builds the TUI. ps is the full agent list in display order; hidden
// agents (per cfg) are listed but not fetched until shown.
func New(ps []provider.Provider, cfg config.Config, editable bool) Model {
	sp := spinner.New()
	sp.Spinner = spinner.MiniDot
	sp.Style = sAccent
	m := Model{spin: sp, booting: true, started: time.Now(), cfg: cfg, editable: editable}
	for _, p := range ps {
		m.slots = append(m.slots, slot{p: p, loading: !cfg.IsHidden(p.ID)})
	}
	if m.pending() == 0 {
		m.booting = false
	}
	return m
}

func fetchCmd(gen int, p provider.Provider) tea.Cmd {
	return func() tea.Msg {
		return resultMsg{p.ID, gen, p.Run(context.Background())}
	}
}

// visible returns indexes into m.slots that are currently listed.
func (m Model) visible() []int {
	var out []int
	for i, s := range m.slots {
		if m.showHidden || !m.cfg.IsHidden(s.p.ID) {
			out = append(out, i)
		}
	}
	return out
}

// sel returns the selected slot index, or -1 if nothing is listed.
func (m Model) sel() int {
	v := m.visible()
	if len(v) == 0 {
		return -1
	}
	return v[min(m.cursor, len(v)-1)]
}

func (m *Model) fetchSlot(i int) tea.Cmd {
	m.slots[i].loading = true
	m.slots[i].gen++
	return fetchCmd(m.slots[i].gen, m.slots[i].p)
}

func (m *Model) refresh(only int) tea.Cmd {
	m.started = time.Now()
	var cmds []tea.Cmd
	for i, s := range m.slots {
		if (only >= 0 && i != only) || m.cfg.IsHidden(s.p.ID) {
			continue
		}
		cmds = append(cmds, m.fetchSlot(i))
	}
	return tea.Batch(cmds...)
}

func (m Model) pending() int {
	n := 0
	for _, s := range m.slots {
		if s.loading {
			n++
		}
	}
	return n
}

func (m *Model) save() {
	if err := m.cfg.Save(); err != nil {
		m.flash = "couldn't save config: " + err.Error()
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spin.Tick}
	for _, s := range m.slots {
		if s.loading {
			cmds = append(cmds, fetchCmd(s.gen, s.p))
		}
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case resultMsg:
		for i := range m.slots {
			s := &m.slots[i]
			if s.p.ID != msg.id || s.gen != msg.gen {
				continue
			}
			s.res, s.loading, s.fetched = msg.res, false, true
		}
		if m.pending() == 0 {
			m.booting = false
			m.updated = time.Now()
			if !m.started.IsZero() {
				m.took = time.Since(m.started)
			}
		}
	case tea.KeyMsg:
		m.flash = ""
		n := len(m.visible())
		switch key := msg.String(); key {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up", "k", "shift+tab":
			if n > 0 {
				m.cursor = (m.cursor - 1 + n) % n
			}
		case "down", "j", "tab":
			if n > 0 {
				m.cursor = (m.cursor + 1) % n
			}
		case "g", "home":
			m.cursor = 0
		case "G", "end":
			m.cursor = max(0, n-1)
		case "r", "enter":
			return m, m.refresh(-1)
		case "R":
			if i := m.sel(); i >= 0 && !m.cfg.IsHidden(m.slots[i].p.ID) {
				return m, m.refresh(i)
			}
		case "o":
			if i := m.sel(); i >= 0 && m.slots[i].p.URL != "" {
				_ = exec.Command("open", m.slots[i].p.URL).Start()
				m.flash = "opened " + m.slots[i].p.URL
			}
		case "K", "shift+up", "J", "shift+down":
			if !m.editable {
				m.flash = "reordering is off while filtering agents"
				break
			}
			d := 1
			if key == "K" || key == "shift+up" {
				d = -1
			}
			v := m.visible()
			c := min(m.cursor, len(v)-1)
			if c < 0 || c+d < 0 || c+d >= len(v) {
				break
			}
			a, b := v[c], v[c+d]
			m.slots[a], m.slots[b] = m.slots[b], m.slots[a]
			m.cfg.Order = m.cfg.Order[:0]
			for _, s := range m.slots {
				m.cfg.Order = append(m.cfg.Order, s.p.ID)
			}
			m.cursor = c + d
			m.save()
		case "x", "delete", "backspace":
			if !m.editable {
				m.flash = "hiding is off while filtering agents"
				break
			}
			i := m.sel()
			if i < 0 {
				break
			}
			id := m.slots[i].p.ID
			hide := !m.cfg.IsHidden(id)
			m.cfg.SetHidden(id, hide)
			m.save()
			if hide {
				m.slots[i].loading = false
				m.slots[i].gen++ // drop any in-flight result
				m.flash = m.slots[i].p.Name + " hidden · h to show hidden agents"
				if !m.showHidden {
					m.cursor = max(0, min(m.cursor, len(m.visible())-1))
				}
				break
			}
			m.flash = m.slots[i].p.Name + " restored"
			if !m.slots[i].fetched {
				return m, m.fetchSlot(i)
			}
		case "h":
			if !m.editable {
				break
			}
			cur := m.sel()
			m.showHidden = !m.showHidden
			m.cursor = 0
			for vi, si := range m.visible() {
				if si == cur {
					m.cursor = vi
				}
			}
			if m.showHidden {
				m.flash = "showing hidden agents · x to restore one"
			}
		default:
			if len(key) == 1 && key >= "1" && key <= "9" {
				if i := int(key[0] - '1'); i < n {
					m.cursor = i
				}
			}
		}
	}
	return m, nil
}

// ---- view ----

func (m Model) View() string {
	if m.w == 0 {
		return ""
	}
	if m.booting {
		return m.bootView()
	}
	return m.mainView()
}

func (m Model) bootView() string {
	total := 0
	for _, sl := range m.slots {
		if !m.cfg.IsHidden(sl.p.ID) {
			total++
		}
	}
	done := total - m.pending()
	lines := []string{
		sBadge.Render("agent usage"),
		"",
		m.spin.View() + " " + sText.Render("fetching usage"),
		"",
	}
	for _, s := range m.slots {
		if m.cfg.IsHidden(s.p.ID) {
			continue
		}
		mark := m.spin.View()
		if !s.loading {
			mark = lipgloss.NewStyle().Foreground(statusColor(s.res)).Render("●")
		}
		lines = append(lines, fmt.Sprintf("%s %s", mark, padRight(sDim.Render(s.p.Name), 10)))
	}
	lines = append(lines, "", sDim.Render(fmt.Sprintf("%d / %d", done, total)), "", sDim.Render("q to quit"))
	block := lipgloss.JoinVertical(lipgloss.Center, lines...)
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, block)
}

func statusColor(r provider.Result) lipgloss.Color {
	switch r.Status {
	case provider.StatusError:
		return cRed
	case provider.StatusNotConfigured:
		return cFaint
	}
	return levelColor(r.Remaining)
}

func (m Model) mainView() string {
	header := m.headerView()
	footer := m.footerView()

	leftW := 28
	rightW := m.w - leftW - 1
	infoH := 8
	bodyH := m.h - 2 - 1 - infoH // header+gap, footer
	if bodyH < 8 {
		bodyH, infoH = m.h-3, 0
	}

	left := m.listView(leftW, bodyH+infoH)
	detail := m.detailView(rightW-2, bodyH-2)
	right := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).
		Width(rightW - 2).Height(bodyH - 2).Render(detail)
	if infoH > 0 {
		info := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFaint).
			Padding(0, 1).Width(rightW - 2).Height(infoH - 2).Render(m.infoView(rightW - 4))
		right = lipgloss.JoinVertical(lipgloss.Left, right, info)
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
	return lipgloss.JoinVertical(lipgloss.Left, header, "", body, footer)
}

func (m Model) headerView() string {
	ok, shown, hidden := 0, 0, 0
	for _, s := range m.slots {
		if m.cfg.IsHidden(s.p.ID) {
			hidden++
			continue
		}
		shown++
		if s.res.Status == provider.StatusOK && !s.loading {
			ok++
		}
	}
	l := sBadge.Render("agent usage") + " " + sDim.Render("fetched ") + sText.Render(fmt.Sprint(shown)) +
		sDim.Render(" agents")
	if m.took > 0 {
		l += sDim.Render(" in ") + sText.Render(fmt.Sprintf("%.1fs", m.took.Seconds()))
	}
	l += sDim.Render(" · ") + sText.Render(fmt.Sprint(ok)) + sDim.Render(" connected")
	if hidden > 0 {
		l += sDim.Render(" · ") + sText.Render(fmt.Sprint(hidden)) + sDim.Render(" hidden")
	}
	r := ""
	if n := m.pending(); n > 0 {
		r = m.spin.View() + sDim.Render(fmt.Sprintf(" refreshing %d ", n))
	}
	if !m.updated.IsZero() {
		r += sDim.Render("updated ") + sAccent.Render(m.updated.Format("15:04:05"))
	}
	return spread(l, r, m.w)
}

func (m Model) listView(w, h int) string {
	var b []string
	b = append(b, sDim.Render(" AGENTS"))
	if len(m.visible()) == 0 {
		b = append(b, "", sDim.Render("  all agents hidden"))
	}
	cur := m.sel()
	for _, i := range m.visible() {
		s := m.slots[i]
		hidden := m.cfg.IsHidden(s.p.ID)
		glyph := lipgloss.NewStyle().Foreground(lipgloss.Color(s.p.Color)).Render(s.p.Glyph)
		name := s.p.Name
		var val string
		switch {
		case hidden:
			val = sFaint.Render("hidden")
		case s.loading:
			val = m.spin.View()
		case s.res.Status == provider.StatusNotConfigured:
			val = sFaint.Render("not set up")
		case s.res.Status == provider.StatusError:
			val = lipgloss.NewStyle().Foreground(cRed).Render("error")
		case s.res.Remaining < 0:
			val = sDim.Render("—")
		default:
			c := levelColor(s.res.Remaining)
			val = lipgloss.NewStyle().Foreground(c).Render("● " + provider.FmtPct(s.res.Remaining))
		}
		marker := "  "
		nameStyle := sText
		if hidden {
			nameStyle = sFaint
			glyph = sFaint.Render(s.p.Glyph)
		}
		if i == cur {
			marker = sAccent.Render("› ")
			nameStyle = sBold
		}
		row := spread(marker+glyph+" "+nameStyle.Render(name), val+" ", w)
		if i == cur {
			row = lipgloss.NewStyle().Background(cSelBg).Width(w).Render(row)
		}
		b = append(b, "", row, sFaint.Render(" "+strings.Repeat("─", w-2)))
	}
	legend := []string{
		sFaint.Render(" " + strings.Repeat("─", w-2)),
		lipgloss.NewStyle().Foreground(cGreen).Render(" ●") + sDim.Render(" plenty — over 50% left"),
		lipgloss.NewStyle().Foreground(cYellow).Render(" ●") + sDim.Render(" watch — 20–50% left"),
		lipgloss.NewStyle().Foreground(cRed).Render(" ●") + sDim.Render(" low — under 20% left"),
	}
	top := strings.Join(b, "\n")
	gap := h - lipgloss.Height(top) - len(legend)
	if gap < 1 {
		return lipgloss.NewStyle().Width(w).Height(h).MaxHeight(h).Render(top)
	}
	return lipgloss.NewStyle().Width(w).Render(top + strings.Repeat("\n", gap+1) + strings.Join(legend, "\n"))
}

func (m Model) detailView(w, h int) string {
	i := m.sel()
	if i < 0 {
		return "\n" + wrap("Every agent is hidden. Press h to list them, then x to restore one.", w)
	}
	s := m.slots[i]
	title := lipgloss.NewStyle().Foreground(lipgloss.Color(s.p.Color)).Render(s.p.Glyph) + " " + sBold.Render(s.p.Name)
	right := ""
	if s.res.Account != "" {
		right = sDim.Render(s.res.Account)
	}
	lines := []string{spread(" "+title, right+" ", w), ""}

	switch {
	case m.cfg.IsHidden(s.p.ID):
		lines = append(lines, " "+sDim.Render("Hidden."), "", wrap("This agent isn't fetched or shown. Press x to restore it.", w))
	case s.loading && !s.fetched:
		lines = append(lines, " "+m.spin.View()+sDim.Render(" fetching…"))
	case s.res.Status == provider.StatusNotConfigured:
		lines = append(lines, " "+sDim.Render("Not set up."), "", wrap(s.res.Err, w))
	case s.res.Status == provider.StatusError:
		lines = append(lines, " "+lipgloss.NewStyle().Foreground(cRed).Render("Couldn't fetch usage."), "",
			wrap(s.res.Err, w))
	default:
		barW := 20
		if w < 60 {
			barW = 10
		}
		for gi, g := range s.res.Groups {
			if gi > 0 {
				lines = append(lines, " "+sFaint.Render(strings.Repeat("─", w-2)))
			}
			for _, r := range g {
				val := sText.Render(r.Value)
				if r.IsBar {
					val = bar(r.Pct, barW) + " " + lipgloss.NewStyle().Foreground(levelColor(r.Pct)).Render(provider.FmtPct(r.Pct)) +
						sDim.Render(" remaining")
				}
				lines = append(lines, spread(" "+sText.Render(r.Label), val+" ", w))
			}
		}
	}
	out := strings.Join(lines, "\n")
	return lipgloss.NewStyle().MaxHeight(h).Render(out)
}

func wrap(text string, w int) string {
	return lipgloss.NewStyle().Foreground(cText).PaddingLeft(1).Width(w - 1).Render(text)
}

func bar(pct float64, w int) string {
	filled := int(pct/100*float64(w) + 0.5)
	filled = max(0, min(w, filled))
	return lipgloss.NewStyle().Foreground(levelColor(pct)).Render(strings.Repeat("━", filled)) +
		sFaint.Render(strings.Repeat("━", w-filled))
}

func (m Model) infoView(w int) string {
	i := m.sel()
	if i < 0 {
		return sDim.Render("config  ") + sText.Render(config.Path())
	}
	s := m.slots[i]
	state := lipgloss.NewStyle().Foreground(statusColor(s.res)).Render("●")
	label := map[provider.Status]string{provider.StatusOK: "connected", provider.StatusError: "error", provider.StatusNotConfigured: "not set up"}[s.res.Status]
	if s.loading {
		label = "refreshing"
	}
	if m.cfg.IsHidden(s.p.ID) {
		label, state = "hidden", sFaint.Render("●")
	}
	right := state + " " + sDim.Render(label)
	if s.res.Took > 0 {
		right += sDim.Render(fmt.Sprintf(" · %dms", s.res.Took.Milliseconds()))
	}
	kv := func(k, v string) string { return padRight(sDim.Render(k), 10) + sText.Render(v) }
	lines := []string{spread(sBold.Render(s.p.Name), right, w)}
	if s.res.Plan != "" {
		lines = append(lines, kv("plan", s.res.Plan))
	}
	if s.res.Account != "" {
		lines = append(lines, kv("account", s.res.Account))
	}
	if s.res.Source != "" {
		lines = append(lines, kv("source", s.res.Source))
	}
	if s.res.Remaining >= 0 {
		lines = append(lines, kv("headroom", provider.FmtPct(s.res.Remaining)+" left on the tightest limit"))
	}
	if s.res.Note != "" {
		lines = append(lines, kv("note", "")+lipgloss.NewStyle().Foreground(cYellow).Render(s.res.Note))
	}
	lines = append(lines, kv("url", "")+sAccent.Render(s.p.URL))
	return strings.Join(lines, "\n")
}

func (m Model) footerView() string {
	keys := [][2]string{{"↑↓", "move"}, {"J/K", "reorder"}, {"x", "hide"}, {"h", "show hidden"}, {"r", "refresh"}, {"o", "open"}, {"q", "quit"}}
	if !m.editable {
		keys = [][2]string{{"↑↓", "move"}, {"r", "refresh"}, {"R", "refresh one"}, {"o", "open"}, {"q", "quit"}}
	}
	var parts []string
	for _, k := range keys {
		parts = append(parts, sKey.Render(k[0])+" "+sDim.Render(k[1]))
	}
	l := strings.Join(parts, "   ")
	r := ""
	if m.flash != "" {
		r = sDim.Render(m.flash)
	}
	return spread(l, r, m.w)
}

// ---- layout helpers ----

func spread(l, r string, w int) string {
	gap := w - lipgloss.Width(l) - lipgloss.Width(r)
	if gap < 1 {
		gap = 1
	}
	return l + strings.Repeat(" ", gap) + r
}

func padRight(s string, w int) string {
	if d := w - lipgloss.Width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}
