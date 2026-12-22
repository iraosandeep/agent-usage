// Package config persists which agents are shown and in what order.
// Stored at $XDG_CONFIG_HOME/au/config.json (default ~/.config/au/config.json).
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/iraosandeep/agent-usage/internal/provider"
)

type Config struct {
	Order  []string `json:"order"`  // agent ids, first shown first
	Hidden []string `json:"hidden"` // agent ids never shown or fetched
}

func Path() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		h, _ := os.UserHomeDir()
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "au", "config.json")
}

// Load reads the config; a missing or broken file yields the defaults.
func Load() Config {
	var c Config
	if data, err := os.ReadFile(Path()); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	c.normalize()
	return c
}

func (c *Config) Save() error {
	c.normalize()
	if err := os.MkdirAll(filepath.Dir(Path()), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	tmp := Path() + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, Path())
}

// normalize drops unknown ids and appends agents missing from Order (e.g.
// ones added in a newer version) at the end.
func (c *Config) normalize() {
	known := map[string]bool{}
	for _, p := range provider.All() {
		known[p.ID] = true
	}
	seen := map[string]bool{}
	var order []string
	for _, id := range c.Order {
		if known[id] && !seen[id] {
			order, seen[id] = append(order, id), true
		}
	}
	for _, p := range provider.All() {
		if !seen[p.ID] {
			order = append(order, p.ID)
		}
	}
	c.Order = order
	hidden := []string{}
	for _, id := range c.Hidden {
		if known[id] && !slices.Contains(hidden, id) {
			hidden = append(hidden, id)
		}
	}
	c.Hidden = hidden
}

func (c Config) IsHidden(id string) bool { return slices.Contains(c.Hidden, id) }

func (c *Config) SetHidden(id string, hidden bool) {
	c.Hidden = slices.DeleteFunc(c.Hidden, func(s string) bool { return s == id })
	if hidden {
		c.Hidden = append(c.Hidden, id)
	}
}

// Move shifts id by delta positions within Order.
func (c *Config) Move(id string, delta int) {
	i := slices.Index(c.Order, id)
	j := i + delta
	if i < 0 || j < 0 || j >= len(c.Order) {
		return
	}
	c.Order[i], c.Order[j] = c.Order[j], c.Order[i]
}

// Providers returns all agents in configured order (hidden ones included).
func (c Config) Providers() []provider.Provider {
	byID := map[string]provider.Provider{}
	for _, p := range provider.All() {
		byID[p.ID] = p
	}
	out := make([]provider.Provider, 0, len(c.Order))
	for _, id := range c.Order {
		out = append(out, byID[id])
	}
	return out
}

// Visible returns the non-hidden agents in configured order.
func (c Config) Visible() []provider.Provider {
	var out []provider.Provider
	for _, p := range c.Providers() {
		if !c.IsHidden(p.ID) {
			out = append(out, p)
		}
	}
	return out
}
