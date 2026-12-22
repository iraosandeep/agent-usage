package provider

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Cursor keeps its session JWT in a SQLite store; we read it with the system
// sqlite3 binary (read-only) and build the cookie cursor.com expects.

func cursorToken() string {
	db := home("Library", "Application Support", "Cursor", "User", "globalStorage", "state.vscdb")
	if !fileExists(db) {
		return ""
	}
	out, err := exec.Command("/usr/bin/sqlite3", "-readonly", db,
		"SELECT value FROM ItemTable WHERE key = 'cursorAuth/accessToken' LIMIT 1;").Output()
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(string(out)), `"`)
}

var cursorIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

type cursorMoney struct {
	Enabled *bool    `json:"enabled"`
	Used    *float64 `json:"used"`
	Limit   *float64 `json:"limit"`
}

func fetchCursor(ctx context.Context) Result {
	token := cursorToken()
	if token == "" {
		return notConfigured("Open Cursor and sign in.")
	}
	claims := jwtClaims(token)
	sub, _ := claims["sub"].(string)
	parts := strings.Split(sub, "|")
	userID := parts[len(parts)-1]
	if claims == nil || !cursorIDRe.MatchString(userID) {
		return failed("Unsupported Cursor token format.")
	}
	if exp := jwtExpiry(token); !exp.IsZero() && exp.Before(time.Now()) {
		return failed("Cursor session expired. Open Cursor to refresh it.")
	}
	hdr := map[string]string{
		"Cookie":     "WorkosCursorSessionToken=" + userID + "%3A%3A" + token,
		"User-Agent": browserUA,
	}

	var sum struct {
		BillingCycleStart string `json:"billingCycleStart"`
		BillingCycleEnd   string `json:"billingCycleEnd"`
		MembershipType    string `json:"membershipType"`
		IsUnlimited       bool   `json:"isUnlimited"`
		IndividualUsage   *struct {
			Plan *struct {
				cursorMoney
				AutoPercentUsed  *float64 `json:"autoPercentUsed"`
				APIPercentUsed   *float64 `json:"apiPercentUsed"`
				TotalPercentUsed *float64 `json:"totalPercentUsed"`
			} `json:"plan"`
			OnDemand *cursorMoney `json:"onDemand"`
		} `json:"individualUsage"`
	}
	if err := doJSON(ctx, "GET", "https://cursor.com/api/usage-summary", hdr, nil, &sum); err != nil {
		if s := httpStatus(err); s == 401 || s == 403 {
			return failed("Cursor session rejected. Sign in to Cursor again.")
		}
		return failed("%v", err)
	}
	var me struct {
		Email string `json:"email"`
	}
	_ = doJSON(ctx, "GET", "https://cursor.com/api/auth/me", hdr, nil, &me)

	plan := "Cursor"
	if sum.MembershipType != "" {
		plan = "Cursor " + titleCase(sum.MembershipType)
	}
	res := Result{Status: StatusOK, Plan: plan, Account: me.Email, Source: "Cursor app"}
	g := Group{Text("Plan", plan)}
	if s, e := parseISODate(sum.BillingCycleStart), parseISODate(sum.BillingCycleEnd); s != "" && e != "" {
		g = append(g, Text("Billing Period", s+" - "+e))
	}
	res.Groups = append(res.Groups, g)

	resets := "—"
	if t, err := time.Parse(time.RFC3339, sum.BillingCycleEnd); err == nil {
		resets = FmtDur(time.Until(t))
	}

	res.Remaining = -1
	if iu := sum.IndividualUsage; iu != nil && iu.Plan != nil {
		p := iu.Plan
		total := -1.0
		switch {
		case p.TotalPercentUsed != nil:
			total = *p.TotalPercentUsed
		case p.Used != nil && p.Limit != nil && *p.Limit > 0:
			total = *p.Used / *p.Limit * 100
		}
		ug := Group{}
		if total >= 0 {
			res.Remaining = clamp(100 - total)
			ug = append(ug, Bar("Total", 100-total))
		}
		if p.AutoPercentUsed != nil {
			ug = append(ug, Bar("Auto", 100-*p.AutoPercentUsed))
		}
		if p.APIPercentUsed != nil {
			ug = append(ug, Bar("API", 100-*p.APIPercentUsed))
		}
		if p.Used != nil && p.Limit != nil && *p.Limit > 0 {
			ug = append(ug, Text("Included Usage", fmt.Sprintf("$%.2f / $%.2f", *p.Used/100, *p.Limit/100)))
		}
		ug = append(ug, Text("Resets In", resets))
		res.Groups = append(res.Groups, ug)
		if od := iu.OnDemand; od != nil && od.Used != nil && *od.Used > 0 {
			v := fmt.Sprintf("$%.2f", *od.Used/100)
			if od.Limit != nil && *od.Limit > 0 {
				v += fmt.Sprintf(" / $%.2f", *od.Limit/100)
			}
			res.Groups = append(res.Groups, Group{Text("On-Demand", v)})
		}
	} else if sum.IsUnlimited {
		res.Groups = append(res.Groups, Group{Text("Usage", "Unlimited")})
		res.Remaining = 100
	}
	return res
}

func parseISODate(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return t.Local().Format("Jan 2, 2006")
}
