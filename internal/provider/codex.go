package provider

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type codexWindow struct {
	UsedPercent        float64  `json:"used_percent"`
	LimitWindowSeconds float64  `json:"limit_window_seconds"`
	ResetAfterSeconds  *float64 `json:"reset_after_seconds"`
	ResetAt            *float64 `json:"reset_at"`
}

func (w *codexWindow) resetsIn() string {
	if w.ResetAfterSeconds != nil {
		return FmtDur(time.Duration(*w.ResetAfterSeconds) * time.Second)
	}
	if w.ResetAt != nil {
		return FmtDur(time.Until(time.Unix(int64(*w.ResetAt), 0)))
	}
	return "—"
}

func codexWindowName(w *codexWindow) string {
	switch s := int(w.LimitWindowSeconds); {
	case s <= 0:
		return "Limit"
	case s == 5*3600:
		return "5h Limit"
	case s >= 6*86400 && s <= 8*86400:
		return "Weekly Limit"
	case s%86400 == 0:
		return fmt.Sprintf("%dd Limit", s/86400)
	case s%3600 == 0:
		return fmt.Sprintf("%dh Limit", s/3600)
	default:
		return "Limit"
	}
}

var codexPlans = map[string]string{
	"plus": "Plus", "pro": "Pro 20x", "prolite": "Pro 5x", "team": "Team",
	"business": "Business", "enterprise": "Enterprise", "free": "Free", "edu": "Edu",
}

func fetchCodex(ctx context.Context) Result {
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		dir = home(".codex")
	}
	path := filepath.Join(dir, "auth.json")
	var auth struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	if err := readJSONFile(path, &auth); err != nil || auth.Tokens.AccessToken == "" {
		return notConfigured("Run `codex login` with your ChatGPT account.")
	}

	headers := map[string]string{
		"Authorization": "Bearer " + auth.Tokens.AccessToken,
		"User-Agent":    browserUA,
	}
	if auth.Tokens.AccountID != "" {
		headers["ChatGPT-Account-ID"] = auth.Tokens.AccountID
	}

	var resp struct {
		PlanType  string `json:"plan_type"`
		RateLimit *struct {
			Primary   *codexWindow `json:"primary_window"`
			Secondary *codexWindow `json:"secondary_window"`
		} `json:"rate_limit"`
		CodeReview *struct {
			Primary *codexWindow `json:"primary_window"`
		} `json:"code_review_rate_limit"`
		Additional []struct {
			LimitName string `json:"limit_name"`
			RateLimit *struct {
				Primary   *codexWindow `json:"primary_window"`
				Secondary *codexWindow `json:"secondary_window"`
			} `json:"rate_limit"`
		} `json:"additional_rate_limits"`
		Credits *struct {
			HasCredits bool `json:"has_credits"`
			Unlimited  bool `json:"unlimited"`
			Balance    any  `json:"balance"`
		} `json:"credits"`
	}
	if err := doJSON(ctx, "GET", "https://chatgpt.com/backend-api/wham/usage", headers, nil, &resp); err != nil {
		if s := httpStatus(err); s == 401 || s == 403 {
			return failed("Token expired or invalid. Run `codex login` to refresh.")
		}
		return failed("%v", err)
	}

	plan := codexPlans[strings.ToLower(resp.PlanType)]
	if plan == "" {
		plan = titleCase(resp.PlanType)
	}
	res := Result{Status: StatusOK, Plan: plan, Source: path}
	res.Groups = append(res.Groups, Group{Text("Plan", plan)})

	var pcts []float64
	if rl := resp.RateLimit; rl != nil {
		ws := []*codexWindow{rl.Primary, rl.Secondary}
		// shorter window first
		if ws[0] != nil && ws[1] != nil && ws[0].LimitWindowSeconds > ws[1].LimitWindowSeconds {
			ws[0], ws[1] = ws[1], ws[0]
		}
		for _, w := range ws {
			if w == nil {
				continue
			}
			p := 100 - w.UsedPercent
			pcts = append(pcts, p)
			res.Groups = append(res.Groups, Group{Bar(codexWindowName(w), p), Text("Resets In", w.resetsIn())})
		}
	}
	if len(pcts) == 0 {
		return failed("Missing rate-limit data in Codex response.")
	}
	if cr := resp.CodeReview; cr != nil && cr.Primary != nil {
		res.Groups = append(res.Groups, Group{Bar("Code Review", 100-cr.Primary.UsedPercent), Text("Resets In", cr.Primary.resetsIn())})
	}
	for _, a := range resp.Additional {
		if a.RateLimit == nil || strings.TrimSpace(a.LimitName) == "" {
			continue
		}
		g := Group{}
		for _, w := range []*codexWindow{a.RateLimit.Primary, a.RateLimit.Secondary} {
			if w == nil || w.LimitWindowSeconds <= 0 {
				continue
			}
			g = append(g, Bar(titleCase(a.LimitName)+" · "+strings.TrimSuffix(codexWindowName(w), " Limit"), 100-w.UsedPercent), Text("Resets In", w.resetsIn()))
		}
		if len(g) > 0 {
			res.Groups = append(res.Groups, g)
		}
	}
	if c := resp.Credits; c != nil && (c.HasCredits || c.Unlimited) {
		v := fmt.Sprint(c.Balance)
		if c.Unlimited {
			v = "Unlimited"
		}
		res.Groups = append(res.Groups, Group{Text("Credits", v)})
	}
	res.Remaining = headline(pcts...)
	return res
}
