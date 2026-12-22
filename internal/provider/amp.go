package provider

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var (
	ampFreeRe   = regexp.MustCompile(`(?i)Amp Free:\s*([\d.]+)%\s*remaining(?:\s+today)?(?:\s+\(([^)]+)\))?`)
	ampSubRe    = regexp.MustCompile(`(?i)(?:Amp\s+(.+?)\s+Subscription|Subscription\s+(.+?)):\s*([\d.]+)%\s+other\s+usage\s+and\s+([\d.]+)%\s+orb\s+usage\s+remaining(?:\s+-\s+(.+))?`)
	ampCredRe   = regexp.MustCompile(`(?i)Individual credits:\s*\$([\d.]+)`)
	ampSignedRe = regexp.MustCompile(`Signed in as\s+(\S+)\s+\(([^)]+)\)`)
	ampURLTail  = regexp.MustCompile(`(?i)\s+-\s+https?://\S+\s*$`)
)

func findBinary(name string, fallbacks ...string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, f := range fallbacks {
		if fileExists(f) {
			return f
		}
	}
	return ""
}

func fetchAmp(ctx context.Context) Result {
	bin := findBinary("amp", home(".local", "bin", "amp"), home(".amp", "bin", "amp"), "/opt/homebrew/bin/amp", "/usr/local/bin/amp")
	if bin == "" {
		return notConfigured("Amp CLI not found. Install it from ampcode.com.")
	}
	out, err := exec.CommandContext(ctx, bin, "usage").CombinedOutput()
	text := strings.ReplaceAll(string(out), "**", "")
	low := strings.ToLower(text)
	for _, s := range []string{"not logged in", "please sign in", "unauthenticated", "login required"} {
		if strings.Contains(low, s) {
			return notConfigured("Run `amp login` first.")
		}
	}
	if err != nil && strings.TrimSpace(text) == "" {
		return failed("amp usage: %v", err)
	}

	m := ampSignedRe.FindStringSubmatch(text)
	if m == nil {
		return failed("Couldn't parse `amp usage` output.")
	}
	res := Result{Status: StatusOK, Account: m[1], Source: bin}
	res.Groups = append(res.Groups, Group{Text("Account", m[1])})

	var pcts []float64
	if f := ampFreeRe.FindStringSubmatch(text); f != nil {
		p, _ := strconv.ParseFloat(f[1], 64)
		pcts = append(pcts, p)
		g := Group{Bar("Amp Free", p)}
		if f[2] != "" {
			g = append(g, Text("Resets", f[2]))
		}
		res.Plan = "Amp Free"
		res.Groups = append(res.Groups, g)
	}
	if s := ampSubRe.FindStringSubmatch(text); s != nil {
		plan := strings.TrimSpace(s[1] + s[2])
		other, _ := strconv.ParseFloat(s[3], 64)
		orb, _ := strconv.ParseFloat(s[4], 64)
		pcts = append(pcts, other)
		res.Plan = "Amp " + plan
		g := Group{Text("Subscription", plan), Bar("Other Usage", other), Bar("Orb Usage", orb)}
		if note := strings.TrimSpace(ampURLTail.ReplaceAllString(s[5], "")); note != "" {
			g = append(g, Text("Resets", note))
		}
		res.Groups = append(res.Groups, g)
	}
	if len(pcts) == 0 {
		return failed("Couldn't parse `amp usage` output.")
	}
	if c := ampCredRe.FindStringSubmatch(text); c != nil {
		v, _ := strconv.ParseFloat(c[1], 64)
		res.Groups = append(res.Groups, Group{Text("Individual Credits", fmt.Sprintf("$%.2f", v))})
	}
	res.Remaining = pcts[0]
	return res
}
