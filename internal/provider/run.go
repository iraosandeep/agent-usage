package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Run fetches with a timeout and keeps the last good result on disk. When a
// fetch fails (rate limit, network blip) and a cached result exists, the
// cached one is returned with a Note so the dashboard doesn't go blank.
func (p Provider) Run(ctx context.Context) Result {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	r := p.Fetch(ctx)
	r.Took = time.Since(start)

	path := cachePath(p.ID)
	switch r.Status {
	case StatusOK:
		if data, err := json.Marshal(cached{At: time.Now(), Result: r}); err == nil {
			_ = os.MkdirAll(filepath.Dir(path), 0o700)
			_ = os.WriteFile(path, data, 0o600)
		}
	case StatusError:
		var c cached
		if readJSONFile(path, &c) == nil && c.Result.Status == StatusOK && time.Since(c.At) < 24*time.Hour {
			c.Result.Took = r.Took
			c.Result.Note = fmt.Sprintf("cached from %s ago · %s", FmtDur(time.Since(c.At)), r.Err)
			return c.Result
		}
	}
	return r
}

type cached struct {
	At     time.Time `json:"at"`
	Result Result    `json:"result"`
}

func cachePath(id string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "au", id+".json")
}
