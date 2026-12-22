package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Claude Code stores its OAuth token in the macOS Keychain (or
// ~/.claude/.credentials.json on Linux). We only read it: refreshing would
// rotate the refresh token and could log Claude Code out.

type claudeCreds struct {
	ClaudeAiOauth struct {
		AccessToken      string `json:"accessToken"`
		ExpiresAt        int64  `json:"expiresAt"`
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
	} `json:"claudeAiOauth"`
}

type claudeWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

func loadClaudeCreds() (*claudeCreds, string, error) {
	var c claudeCreds
	if out, err := exec.Command("security", "find-generic-password", "-s", "Claude Code-credentials", "-w").Output(); err == nil {
		if json.Unmarshal([]byte(strings.TrimSpace(string(out))), &c) == nil && c.ClaudeAiOauth.AccessToken != "" {
			return &c, "Keychain", nil
		}
	}
	dirs := []string{}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	dirs = append(dirs, home(".claude"))
	for _, d := range dirs {
		p := filepath.Join(d, ".credentials.json")
		if readJSONFile(p, &c) == nil && c.ClaudeAiOauth.AccessToken != "" {
			return &c, p, nil
		}
	}
	return nil, "", fmt.Errorf("not signed in")
}

func claudePlan(sub, tier string) string {
	s := strings.ToLower(sub + " " + tier)
	switch {
	case strings.Contains(s, "max"):
		return "Claude Max"
	case strings.Contains(s, "pro"):
		return "Claude Pro"
	case strings.Contains(s, "team"):
		return "Claude Team"
	case strings.Contains(s, "enterprise"):
		return "Claude Enterprise"
	}
	return "Claude"
}

func fetchClaude(ctx context.Context) Result {
	creds, source, err := loadClaudeCreds()
	if err != nil {
		return notConfigured("Run `claude` and log in with a Claude subscription.")
	}
	o := creds.ClaudeAiOauth
	if o.ExpiresAt > 0 && time.UnixMilli(o.ExpiresAt).Before(time.Now()) {
		r := failed("OAuth token expired. Run `claude` once to refresh it.")
		r.Source = source
		return r
	}

	var raw map[string]json.RawMessage
	err = doJSON(ctx, "GET", "https://api.anthropic.com/api/oauth/usage", map[string]string{
		"Authorization":  "Bearer " + o.AccessToken,
		"anthropic-beta": "oauth-2025-04-20",
		"User-Agent":     "claude-code/2.1.0",
	}, nil, &raw)
	if err != nil {
		if s := httpStatus(err); s == 401 || s == 403 {
			return failed("Token rejected (HTTP %d). Run `claude` to re-authenticate.", s)
		}
		return failed("%v", err)
	}

	win := func(key string) *claudeWindow {
		var w claudeWindow
		if b, ok := raw[key]; ok && json.Unmarshal(b, &w) == nil && w.Utilization != nil {
			return &w
		}
		return nil
	}

	res := Result{Status: StatusOK, Plan: claudePlan(o.SubscriptionType, o.RateLimitTier), Source: source}
	res.Groups = append(res.Groups, Group{Text("Plan", res.Plan)})

	five, week := -1.0, -1.0
	if w := win("five_hour"); w != nil {
		five = 100 - *w.Utilization
		res.Groups = append(res.Groups, Group{Bar("5h Limit", five), Text("Resets In", untilRFC3339(w.ResetsAt))})
	}
	if w := win("seven_day"); w != nil {
		week = 100 - *w.Utilization
		res.Groups = append(res.Groups, Group{Bar("Weekly Limit", week), Text("Resets In", untilRFC3339(w.ResetsAt))})
	}

	// Per-model weekly windows: seven_day_sonnet, seven_day_opus, ...
	type modelWin struct {
		name string
		w    claudeWindow
	}
	models := map[string]modelWin{}
	for k := range raw {
		if !strings.HasPrefix(k, "seven_day_") {
			continue
		}
		if w := win(k); w != nil {
			name := strings.TrimPrefix(k, "seven_day_")
			models[strings.ToLower(name)] = modelWin{titleCase(name), *w}
		}
	}
	// Newer structured limits array (model-scoped weekly limits).
	var limits []struct {
		Kind     string   `json:"kind"`
		Percent  *float64 `json:"percent"`
		ResetsAt string   `json:"resets_at"`
		IsActive *bool    `json:"is_active"`
		Scope    *struct {
			Model *struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	}
	if b, ok := raw["limits"]; ok {
		_ = json.Unmarshal(b, &limits)
	}
	for _, l := range limits {
		if l.Kind != "weekly_scoped" || l.Percent == nil || (l.IsActive != nil && !*l.IsActive) || l.Scope == nil || l.Scope.Model == nil {
			continue
		}
		name := l.Scope.Model.DisplayName
		if name == "" {
			name = l.Scope.Model.ID
		}
		u := *l.Percent
		models[strings.ToLower(name)] = modelWin{titleCase(name), claudeWindow{Utilization: &u, ResetsAt: l.ResetsAt}}
	}
	keys := make([]string, 0, len(models))
	for k := range models {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m := models[k]
		res.Groups = append(res.Groups, Group{
			Bar("Weekly "+m.name, 100-*m.w.Utilization),
			Text("Resets In", untilRFC3339(m.w.ResetsAt)),
		})
	}

	var extra struct {
		IsEnabled    bool     `json:"is_enabled"`
		MonthlyLimit *float64 `json:"monthly_limit"`
		UsedCredits  *float64 `json:"used_credits"`
		Currency     string   `json:"currency"`
	}
	if b, ok := raw["extra_usage"]; ok && json.Unmarshal(b, &extra) == nil && extra.IsEnabled && extra.MonthlyLimit != nil && extra.UsedCredits != nil {
		cur := strings.ToUpper(extra.Currency)
		if cur == "" {
			cur = "USD"
		}
		lim, used := *extra.MonthlyLimit/100, *extra.UsedCredits/100
		g := Group{Text("Extra Usage", fmt.Sprintf("%.2f / %.2f %s", used, lim, cur))}
		if lim > 0 {
			g = append(Group{Bar("Extra Usage Budget", 100-used/lim*100)}, Text("Spent", fmt.Sprintf("%.2f / %.2f %s", used, lim, cur)))
		}
		res.Groups = append(res.Groups, g)
	}

	res.Remaining = headline(five, week)
	return res
}
