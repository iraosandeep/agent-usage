package provider

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const cloudCode = "https://cloudcode-pa.googleapis.com/v1internal"

// geminiClientCreds pulls the public OAuth client id/secret out of the
// installed gemini-cli package so we can refresh an expired access token.
func geminiClientCreds() (string, string) {
	if id, sec := os.Getenv("GEMINI_OAUTH_CLIENT_ID"), os.Getenv("GEMINI_OAUTH_CLIENT_SECRET"); id != "" && sec != "" {
		return id, sec
	}
	bin := findBinary("gemini", "/opt/homebrew/bin/gemini", "/usr/local/bin/gemini")
	if bin == "" {
		return "", ""
	}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return "", ""
	}
	rel := filepath.Join("node_modules", "@google", "gemini-cli-core", "dist", "src", "code_assist", "oauth2.js")
	dir := filepath.Dir(real)
	for i := 0; i < 8; i++ {
		for _, p := range []string{
			filepath.Join(dir, rel),
			filepath.Join(dir, "@google", "gemini-cli", rel),
			filepath.Join(dir, "libexec", "lib", "node_modules", "@google", "gemini-cli", rel),
		} {
			if data, err := os.ReadFile(p); err == nil {
				id := regexp.MustCompile(`OAUTH_CLIENT_ID\s*=\s*["']([^"']+)["']`).FindSubmatch(data)
				sec := regexp.MustCompile(`OAUTH_CLIENT_SECRET\s*=\s*["']([^"']+)["']`).FindSubmatch(data)
				if id != nil && sec != nil {
					return string(id[1]), string(sec[1])
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", ""
}

func fetchGemini(ctx context.Context) Result {
	var settings struct {
		AuthType string `json:"authType"`
		Security struct {
			Auth struct {
				SelectedType string `json:"selectedType"`
			} `json:"auth"`
		} `json:"security"`
	}
	_ = readJSONFile(home(".gemini", "settings.json"), &settings)
	authType := settings.Security.Auth.SelectedType
	if authType == "" {
		authType = settings.AuthType
	}
	if authType == "gemini-api-key" || authType == "vertex-ai" {
		return notConfigured("Gemini uses an API key; quota is only tracked for Google login.")
	}

	credPath := home(".gemini", "oauth_creds.json")
	var creds struct {
		AccessToken  string  `json:"access_token"`
		RefreshToken string  `json:"refresh_token"`
		ExpiryDate   float64 `json:"expiry_date"`
	}
	if err := readJSONFile(credPath, &creds); err != nil || (creds.AccessToken == "" && creds.RefreshToken == "") {
		return notConfigured("Run `gemini` and sign in with Google.")
	}

	token := creds.AccessToken
	if creds.ExpiryDate > 0 && time.UnixMilli(int64(creds.ExpiryDate)).Before(time.Now().Add(time.Minute)) {
		// Google refresh tokens don't rotate, so refreshing in memory is safe.
		id, sec := geminiClientCreds()
		if id == "" || creds.RefreshToken == "" {
			return failed("OAuth token expired. Run `gemini` once to refresh it.")
		}
		form := url.Values{"client_id": {id}, "client_secret": {sec}, "refresh_token": {creds.RefreshToken}, "grant_type": {"refresh_token"}}
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		if err := doJSON(ctx, "POST", "https://oauth2.googleapis.com/token",
			map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, form.Encode(), &tok); err != nil || tok.AccessToken == "" {
			return failed("OAuth refresh failed. Run `gemini` to re-authenticate.")
		}
		token = tok.AccessToken
	}
	hdr := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}

	var load struct {
		CurrentTier struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"currentTier"`
		Project string `json:"cloudaicompanionProject"`
	}
	err := doJSON(ctx, "POST", cloudCode+":loadCodeAssist", hdr,
		map[string]any{"metadata": map[string]string{"ideType": "GEMINI_CLI", "pluginType": "GEMINI"}}, &load)
	if s := httpStatus(err); s == 401 || s == 403 {
		return failed("Token rejected. Run `gemini` to re-authenticate.")
	}
	tier := map[string]string{"standard-tier": "Paid", "g1-pro-tier": "Paid", "free-tier": "Free", "legacy-tier": "Legacy"}[load.CurrentTier.ID]
	if tier == "" {
		tier = load.CurrentTier.Name
	}
	if tier == "" {
		tier = "Unknown"
	}

	body := map[string]any{}
	if load.Project != "" {
		body["project"] = load.Project
	}
	var quota struct {
		Buckets []struct {
			RemainingFraction float64 `json:"remainingFraction"`
			ResetTime         string  `json:"resetTime"`
			ModelID           string  `json:"modelId"`
		} `json:"buckets"`
	}
	if err := doJSON(ctx, "POST", cloudCode+":retrieveUserQuota", hdr, body, &quota); err != nil {
		return failed("%v", err)
	}

	verRe := regexp.MustCompile(`gemini-(\d+(?:\.\d+)?)`)
	version := func(id string) float64 {
		if m := verRe.FindStringSubmatch(id); m != nil {
			v, _ := strconv.ParseFloat(m[1], 64)
			return v
		}
		return 0
	}
	type pick struct {
		ver  float64
		pct  float64
		id   string
		resz string
	}
	var pro, flash *pick
	for _, b := range quota.Buckets {
		id := strings.ToLower(b.ModelID)
		p := &pick{version(id), b.RemainingFraction * 100, b.ModelID, untilRFC3339(b.ResetTime)}
		switch {
		case strings.Contains(id, "flash"):
			if flash == nil || p.ver > flash.ver {
				flash = p
			}
		case strings.Contains(id, "pro"):
			if pro == nil || p.ver > pro.ver {
				pro = p
			}
		}
	}

	res := Result{Status: StatusOK, Plan: "Gemini " + tier, Source: credPath}
	res.Groups = append(res.Groups, Group{Text("Tier", tier)})
	var pcts []float64
	for _, p := range []*pick{pro, flash} {
		if p == nil {
			continue
		}
		pcts = append(pcts, p.pct)
		res.Groups = append(res.Groups, Group{Bar(p.id, p.pct), Text("Resets In", p.resz)})
	}
	if len(pcts) == 0 {
		return failed("No quota buckets returned for this account.")
	}
	res.Remaining = headline(pcts...)
	return res
}
