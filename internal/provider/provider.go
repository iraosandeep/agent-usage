// Package provider fetches usage/quota data for AI coding agents from the
// credentials their CLIs already store locally.
package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

type Status int

const (
	StatusOK Status = iota
	StatusError
	StatusNotConfigured
)

// Row is one line in the detail pane: a label and either a text value or a
// "percent remaining" bar.
type Row struct {
	Label string
	Value string
	Pct   float64 // percent remaining, used when IsBar
	IsBar bool
}

func Text(label, value string) Row      { return Row{Label: label, Value: value} }
func Bar(label string, pct float64) Row { return Row{Label: label, Pct: clamp(pct), IsBar: true} }

// Group is a block of rows separated from the next by a divider.
type Group []Row

type Result struct {
	Status    Status
	Err       string
	Plan      string
	Account   string
	Source    string  // where credentials came from
	Remaining float64 // headline percent remaining; -1 when unknown
	Groups    []Group
	Took      time.Duration
	Note      string // e.g. "showing cached data from 3m ago"
}

type Provider struct {
	ID    string
	Name  string
	Glyph string
	Color string // hex brand color
	URL   string // dashboard to open with "o"
	Fetch func(ctx context.Context) Result
}

func All() []Provider {
	return []Provider{
		{ID: "claude", Name: "Claude", Glyph: "✻", Color: "#D97757", URL: "https://claude.ai/settings/usage", Fetch: fetchClaude},
		{ID: "codex", Name: "Codex", Glyph: "◎", Color: "#E8E8E8", URL: "https://chatgpt.com/codex/settings/usage", Fetch: fetchCodex},
		{ID: "amp", Name: "Amp", Glyph: "»", Color: "#F25C2B", URL: "https://ampcode.com/settings", Fetch: fetchAmp},
		{ID: "gemini", Name: "Gemini", Glyph: "✦", Color: "#4E8CF7", URL: "https://aistudio.google.com/usage", Fetch: fetchGemini},
		{ID: "droid", Name: "Droid", Glyph: "✱", Color: "#C9C9C9", URL: "https://app.factory.ai/settings/billing", Fetch: fetchDroid},
		{ID: "cursor", Name: "Cursor", Glyph: "◆", Color: "#BFBFBF", URL: "https://cursor.com/dashboard?tab=usage", Fetch: fetchCursor},
	}
}

// ---- result helpers ----

func notConfigured(msg string) Result {
	return Result{Status: StatusNotConfigured, Err: msg, Remaining: -1}
}

func failed(format string, a ...any) Result {
	return Result{Status: StatusError, Err: fmt.Sprintf(format, a...), Remaining: -1}
}

// headline returns the lowest of the given percentages (ignoring negatives).
func headline(pcts ...float64) float64 {
	best := -1.0
	for _, p := range pcts {
		if p < 0 {
			continue
		}
		if best < 0 || p < best {
			best = p
		}
	}
	return best
}

// ---- HTTP ----

type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	if e.Status == 429 {
		return "Rate limited by the provider (HTTP 429). Try again in a minute."
	}
	b := strings.Join(strings.Fields(e.Body), " ")
	if len(b) > 160 {
		b = b[:160] + "…"
	}
	if b == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, b)
}

func httpStatus(err error) int {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

var client = &http.Client{Timeout: 15 * time.Second}

func doJSON(ctx context.Context, method, url string, headers map[string]string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rdr = strings.NewReader(b)
		default:
			buf, err := json.Marshal(b)
			if err != nil {
				return err
			}
			rdr = bytes.NewReader(buf)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Status: resp.StatusCode, Body: string(data)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

const browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// ---- misc ----

func readJSONFile(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func home(parts ...string) string {
	h, _ := os.UserHomeDir()
	return strings.Join(append([]string{h}, parts...), string(os.PathSeparator))
}

// jwtClaims decodes the payload of a JWT without verifying it.
func jwtClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func jwtExpiry(token string) time.Time {
	if c := jwtClaims(token); c != nil {
		if exp, ok := c["exp"].(float64); ok {
			return time.Unix(int64(exp), 0)
		}
	}
	return time.Time{}
}

func clamp(p float64) float64 {
	if math.IsNaN(p) {
		return 0
	}
	return math.Max(0, math.Min(100, p))
}

// FmtPct renders 44.3%, 100%, 93%.
func FmtPct(p float64) string {
	if math.Abs(p-math.Round(p)) < 0.05 {
		return fmt.Sprintf("%.0f%%", p)
	}
	return fmt.Sprintf("%.1f%%", p)
}

// FmtDur renders a countdown like "6d 18h", "3h 12m", "12m".
func FmtDur(d time.Duration) string {
	if d <= 0 {
		return "now"
	}
	mins := int(d.Round(time.Minute).Minutes())
	days, hours, m := mins/(60*24), (mins/60)%24, mins%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, m)
	default:
		return fmt.Sprintf("%dm", max(m, 1))
	}
}

func untilRFC3339(s string) string {
	if s == "" {
		return "—"
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "—"
	}
	return FmtDur(time.Until(t))
}

func commas(n int64) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func titleCase(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}
