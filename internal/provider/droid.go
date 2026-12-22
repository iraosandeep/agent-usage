package provider

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// Factory's droid CLI stores tokens AES-256-GCM encrypted in
// ~/.factory/auth.v2.file ("iv:tag:ciphertext", base64) with the key in
// ~/.factory/auth.v2.key. Older installs use plain ~/.factory/auth.json.

func droidToken() (string, string) {
	keyB64, err1 := os.ReadFile(home(".factory", "auth.v2.key"))
	content, err2 := os.ReadFile(home(".factory", "auth.v2.file"))
	if err1 == nil && err2 == nil {
		parts := strings.Split(strings.TrimSpace(string(content)), ":")
		if len(parts) == 3 {
			key, e1 := base64.StdEncoding.DecodeString(strings.TrimSpace(string(keyB64)))
			iv, e2 := base64.StdEncoding.DecodeString(parts[0])
			tag, e3 := base64.StdEncoding.DecodeString(parts[1])
			ct, e4 := base64.StdEncoding.DecodeString(parts[2])
			if e1 == nil && e2 == nil && e3 == nil && e4 == nil {
				if block, err := aes.NewCipher(key); err == nil {
					if gcm, err := cipher.NewGCMWithNonceSize(block, len(iv)); err == nil {
						if plain, err := gcm.Open(nil, iv, append(ct, tag...), nil); err == nil {
							if t := accessTokenFrom(plain); t != "" {
								return t, "~/.factory/auth.v2.file"
							}
						}
					}
				}
			}
		}
	}
	for _, p := range []string{"auth.json", "auth.encrypted"} {
		if data, err := os.ReadFile(home(".factory", p)); err == nil {
			if t := accessTokenFrom(data); t != "" {
				return t, "~/.factory/" + p
			}
		}
	}
	return "", ""
}

func accessTokenFrom(data []byte) string {
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	for _, k := range []string{"access_token", "accessToken"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

type droidTier struct {
	UserTokens         float64 `json:"userTokens"`
	OrgTotalTokensUsed float64 `json:"orgTotalTokensUsed"`
	BasicAllowance     float64 `json:"basicAllowance"`
	TotalAllowance     float64 `json:"totalAllowance"`
	UsedRatio          float64 `json:"usedRatio"`
}

func fetchDroid(ctx context.Context) Result {
	token, source := droidToken()
	if token == "" {
		return notConfigured("Run `droid` and log in to Factory.")
	}
	if exp := jwtExpiry(token); !exp.IsZero() && exp.Before(time.Now()) {
		r := failed("Session expired. Run `droid` once to refresh it.")
		r.Source = source
		return r
	}

	var resp struct {
		Usage *struct {
			StartDate float64   `json:"startDate"`
			EndDate   float64   `json:"endDate"`
			Standard  droidTier `json:"standard"`
			Premium   droidTier `json:"premium"`
		} `json:"usage"`
	}
	err := doJSON(ctx, "GET", "https://api.factory.ai/api/organization/subscription/schedule",
		map[string]string{"Authorization": "Bearer " + token, "User-Agent": browserUA}, nil, &resp)
	if err != nil {
		if s := httpStatus(err); s == 401 || s == 403 {
			return failed("Session rejected. Run `droid` to log in again.")
		}
		return failed("%v", err)
	}
	if resp.Usage == nil {
		return failed("Missing usage data in Factory response.")
	}
	u := resp.Usage
	date := func(ms float64) string { return time.UnixMilli(int64(ms)).Format("Jan 2, 2006") }

	res := Result{Status: StatusOK, Plan: "Factory", Source: source}
	res.Groups = append(res.Groups, Group{Text("Billing Period", date(u.StartDate)+" - "+date(u.EndDate))})
	tier := func(name string, t droidTier) Group {
		return Group{
			Bar(name, (1-t.UsedRatio)*100),
			Text("Tokens Used", commas(int64(t.OrgTotalTokensUsed))+" / "+commas(int64(t.TotalAllowance))),
			Text("User Tokens", commas(int64(t.UserTokens))),
			Text("Basic Allowance", commas(int64(t.BasicAllowance))),
		}
	}
	res.Groups = append(res.Groups, tier("Standard Plan", u.Standard))
	pcts := []float64{(1 - u.Standard.UsedRatio) * 100}
	if u.Premium.TotalAllowance > 0 {
		res.Groups = append(res.Groups, tier("Premium Plan", u.Premium))
		pcts = append(pcts, (1-u.Premium.UsedRatio)*100)
	}
	res.Remaining = clamp(pcts[0])
	return res
}
