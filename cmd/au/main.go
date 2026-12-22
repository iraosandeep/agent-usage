// Command au checks usage limits for all your AI coding agents from the terminal.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"github.com/iraosandeep/agent-usage/internal/config"
	"github.com/iraosandeep/agent-usage/internal/provider"
	"github.com/iraosandeep/agent-usage/internal/ui"
)

const usage = `au — check usage limits for all your AI coding agents

usage:
  au [flags] [agent...]     open the dashboard (or only the named agents)
  au hide <agent...>        stop showing and fetching agents
  au show <agent...>        show hidden agents again
  au order <agent...>       put these agents first, in this order
  au reset                  show every agent in the default order
  au config                 print the saved order, hidden agents and config path

flags:
`

// version is set by GoReleaser; other builds fall back to the module version.
var version string

func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "dev"
}

func main() {
	plain := flag.Bool("plain", false, "print a one-shot summary instead of the TUI")
	asJSON := flag.Bool("json", false, "print results as JSON")
	only := flag.String("only", "", "comma-separated agents to show, e.g. claude,codex")
	all := flag.Bool("all", false, "include hidden agents")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, usage)
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nagents: %s\n", strings.Join(agentIDs(), ", "))
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("au", versionString())
		return
	}
	args := flag.Args()
	cfg := config.Load()

	if len(args) > 0 {
		if handled := runSubcommand(&cfg, args[0], args[1:]); handled {
			return
		}
	}

	filter := parseIDs(append(strings.Split(*only, ","), args...))
	var ps []provider.Provider
	if len(filter) > 0 {
		for _, id := range filter {
			for _, p := range cfg.Providers() {
				if p.ID == id {
					ps = append(ps, p)
				}
			}
		}
		cfg.Hidden = nil // explicitly asked for
	} else if *all {
		ps = cfg.Providers()
		cfg.Hidden = nil
	} else {
		ps = cfg.Visible()
	}

	if *asJSON || *plain || !term.IsTerminal(int(os.Stdout.Fd())) {
		if len(ps) == 0 {
			fmt.Fprintln(os.Stderr, "no agents to show (all hidden? try: au --all, or au reset)")
			os.Exit(2)
		}
		results := fetchAll(ps)
		if *asJSON {
			printJSON(ps, results)
		} else {
			printPlain(ps, results)
		}
		return
	}

	// The TUI lists every agent (hidden ones can be revealed with "h")
	// unless the list was filtered on the command line.
	editable := len(filter) == 0 && !*all
	if editable {
		ps = cfg.Providers()
	}
	if _, err := tea.NewProgram(ui.New(ps, cfg, editable), tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func agentIDs() []string {
	var ids []string
	for _, p := range provider.All() {
		ids = append(ids, p.ID)
	}
	return ids
}

// parseIDs lower-cases, splits on commas and validates agent names.
func parseIDs(raw []string) []string {
	valid := map[string]bool{}
	for _, id := range agentIDs() {
		valid[id] = true
	}
	var out []string
	for _, r := range raw {
		for _, s := range strings.Split(r, ",") {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "" {
				continue
			}
			if !valid[s] {
				fmt.Fprintf(os.Stderr, "unknown agent %q (agents: %s)\n", s, strings.Join(agentIDs(), ", "))
				os.Exit(2)
			}
			out = append(out, s)
		}
	}
	return out
}

func runSubcommand(cfg *config.Config, cmd string, args []string) bool {
	save := func() {
		if err := cfg.Save(); err != nil {
			fmt.Fprintln(os.Stderr, "couldn't save config:", err)
			os.Exit(1)
		}
		printConfig(*cfg)
	}
	switch cmd {
	case "hide", "remove", "rm":
		ids := parseIDs(args)
		if len(ids) == 0 {
			fmt.Fprintln(os.Stderr, "usage: au hide <agent...>")
			os.Exit(2)
		}
		for _, id := range ids {
			cfg.SetHidden(id, true)
		}
		save()
	case "show", "unhide", "add":
		ids := parseIDs(args)
		if len(ids) == 0 {
			fmt.Fprintln(os.Stderr, "usage: au show <agent...>")
			os.Exit(2)
		}
		for _, id := range ids {
			cfg.SetHidden(id, false)
		}
		save()
	case "order":
		ids := parseIDs(args)
		if len(ids) == 0 {
			fmt.Fprintln(os.Stderr, "usage: au order <agent...>   e.g. au order claude codex cursor")
			os.Exit(2)
		}
		cfg.Order = ids // the rest are appended in default order on save
		save()
	case "reset":
		*cfg = config.Config{}
		save()
	case "config":
		printConfig(*cfg)
	default:
		return false
	}
	return true
}

func printConfig(c config.Config) {
	for i, p := range c.Providers() {
		state := ""
		if c.IsHidden(p.ID) {
			state = "  (hidden)"
		}
		fmt.Printf("%d. %s %s%s\n", i+1, p.Glyph, p.ID, state)
	}
	fmt.Printf("\nconfig: %s\n", config.Path())
}

func fetchAll(ps []provider.Provider) []provider.Result {
	out := make([]provider.Result, len(ps))
	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = p.Run(context.Background())
		}()
	}
	wg.Wait()
	return out
}

func printJSON(ps []provider.Provider, rs []provider.Result) {
	type row struct {
		Label     string   `json:"label"`
		Value     string   `json:"value,omitempty"`
		Remaining *float64 `json:"remaining,omitempty"`
	}
	type item struct {
		Agent     string   `json:"agent"`
		Status    string   `json:"status"`
		Error     string   `json:"error,omitempty"`
		Plan      string   `json:"plan,omitempty"`
		Account   string   `json:"account,omitempty"`
		Remaining *float64 `json:"remaining,omitempty"`
		Rows      []row    `json:"rows,omitempty"`
	}
	var items []item
	for i, r := range rs {
		it := item{Agent: ps[i].ID, Status: []string{"ok", "error", "not_configured"}[r.Status], Error: r.Err, Plan: r.Plan, Account: r.Account}
		if r.Remaining >= 0 {
			v := r.Remaining
			it.Remaining = &v
		}
		for _, g := range r.Groups {
			for _, x := range g {
				rw := row{Label: x.Label, Value: x.Value}
				if x.IsBar {
					v := x.Pct
					rw.Remaining = &v
				}
				it.Rows = append(it.Rows, rw)
			}
		}
		items = append(items, it)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(items)
}

func printPlain(ps []provider.Provider, rs []provider.Result) {
	color := term.IsTerminal(int(os.Stdout.Fd()))
	st := func(c string) lipgloss.Style {
		if !color {
			return lipgloss.NewStyle()
		}
		return lipgloss.NewStyle().Foreground(lipgloss.Color(c))
	}
	lvl := func(p float64) lipgloss.Style {
		switch {
		case p >= 50:
			return st("#7EC16E")
		case p >= 20:
			return st("#E5A84B")
		}
		return st("#E06C75")
	}
	dim := st("#6E7681")
	for i, r := range rs {
		p := ps[i]
		head := st(p.Color).Render(p.Glyph) + " " + lipgloss.NewStyle().Bold(color).Render(fmt.Sprintf("%-8s", p.Name))
		switch r.Status {
		case provider.StatusNotConfigured:
			fmt.Println(head + dim.Render("not set up — "+r.Err))
			continue
		case provider.StatusError:
			fmt.Println(head + st("#E06C75").Render("error — "+r.Err))
			continue
		}
		summary := dim.Render(r.Plan)
		if r.Remaining >= 0 {
			summary = lvl(r.Remaining).Render(fmt.Sprintf("%6s", provider.FmtPct(r.Remaining))) + "  " + summary
		}
		if r.Note != "" {
			summary += dim.Render("  (" + r.Note + ")")
		}
		fmt.Println(head + summary)
		for _, g := range r.Groups {
			for _, x := range g {
				if x.IsBar {
					n := int(x.Pct/10 + 0.5)
					b := lvl(x.Pct).Render(strings.Repeat("━", n)) + dim.Render(strings.Repeat("━", 10-n))
					fmt.Printf("    %-22s %s %s\n", x.Label, b, lvl(x.Pct).Render(provider.FmtPct(x.Pct)+" left"))
				} else if x.Label != "Plan" {
					fmt.Printf("    %s %s\n", dim.Render(fmt.Sprintf("%-22s", x.Label)), x.Value)
				}
			}
		}
	}
}
