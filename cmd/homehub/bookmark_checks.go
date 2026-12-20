package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type checkResult struct {
	State string `json:"state"`
	Code  int    `json:"code,omitempty"`
}
type checkReport struct {
	Daily   bool                   `json:"daily"`
	Checked int64                  `json:"checked"`
	Results map[string]checkResult `json:"results"`
}
type bookmarkChecks struct {
	sync.Mutex
	loaded      bool
	report      checkReport
	cancel      context.CancelFunc
	done, total int
	lastStart   time.Time
	failed      bool
}

func (a *App) initChecksLocked() {
	c := &a.checks
	if c.loaded {
		return
	}
	c.loaded = true
	raw, err := os.ReadFile(a.dataPath("link-checks.json"))
	if err != nil && !os.IsNotExist(err) || err == nil && json.Unmarshal(raw, &c.report) != nil {
		c.report = checkReport{}
		c.failed = true
	}
}
func checkKey(raw string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) }
func checkEligible(cat bookmarkCatalog) map[int]string {
	allowed := map[string]bool{}
	for _, g := range cat.Groups {
		allowed[g.Name] = !g.Hub && visibleTo(g.Visibility, false)
	}
	out := map[int]string{}
	for i, b := range cat.Items {
		if !allowed[b.Group] || !visibleTo(b.Visibility, false) {
			continue
		}
		u, err := url.Parse(b.URL)
		if err == nil && titleTarget(u) {
			out[i] = b.URL
		}
	}
	return out
}
func checkLink(ctx context.Context, client *http.Client, raw string) checkResult {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	for _, method := range []string{"HEAD", "GET"} {
		req, e := http.NewRequestWithContext(ctx, method, raw, nil)
		if e != nil || !titleTarget(req.URL) {
			break
		}
		if method == "GET" {
			req.Header.Set("Range", "bytes=0-0")
		}
		resp, e := client.Do(req)
		if e != nil {
			break
		}
		resp.Body.Close()
		n := resp.StatusCode
		if method == "HEAD" && (n == 405 || n == 501 || n == 404) {
			continue
		}
		state := "uncertain"
		switch {
		case n >= 200 && n < 300:
			state = "ok"
		case n == 404 || n == 410:
			state = "missing"
		case n == 401 || n == 403 || n == 429 || n == 451:
			state = "restricted"
		}
		return checkResult{state, n}
	}
	return checkResult{State: "uncertain"}
}
func (a *App) saveChecksLocked(report checkReport) error {
	raw, e := json.Marshal(report)
	if e != nil {
		return e
	}
	if e = writePrivate(a.dataPath("link-checks.json"), raw); e == nil {
		a.checks.report = report
	}
	return e
}
func (a *App) startChecksLocked(targets map[int]string) {
	c := &a.checks
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = 0
	c.total = len(targets)
	c.lastStart = time.Now()
	c.failed = false
	go func() {
		defer cancel()
		client := &http.Client{Transport: &http.Transport{DialContext: titleDial, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32768}, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 4 || !titleTarget(r.URL) || via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
				return errTitle
			}
			r.Header.Del("Referer")
			return nil
		}}
		results := make(map[string]checkResult, len(targets))
		jobs := make(chan string)
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for raw := range jobs {
					if ctx.Err() != nil {
						return
					}
					result := checkLink(ctx, client, raw)
					c.Lock()
					results[checkKey(raw)] = result
					c.done++
					c.Unlock()
				}
			}()
		}
		for _, raw := range targets {
			select {
			case jobs <- raw:
			case <-ctx.Done():
			}
		}
		close(jobs)
		wg.Wait()
		c.Lock()
		defer c.Unlock()
		c.cancel = nil
		if ctx.Err() == nil {
			c.failed = a.saveChecksLocked(checkReport{Daily: c.report.Daily, Checked: time.Now().Unix(), Results: results}) != nil
		}
	}()
}
func (a *App) checksLoop() {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		c := &a.checks
		c.Lock()
		a.initChecksLocked()
		if c.report.Daily && c.cancel == nil && time.Since(time.Unix(c.report.Checked, 0)) >= 24*time.Hour {
			if cat, _, err := a.bookmarks(); err == nil {
				a.startChecksLocked(checkEligible(cat))
			}
		}
		c.Unlock()
		<-ticker.C
	}
}
func (a *App) checksAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	var in struct{ Action string }
	if r.Method != "GET" {
		if r.Method != "POST" || !a.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			w.WriteHeader(403)
			return
		}
		if !decodeSettings(http.MaxBytesReader(w, r.Body, 256), &in) || in.Action == "" {
			w.WriteHeader(400)
			return
		}
	}
	c := &a.checks
	c.Lock()
	defer c.Unlock()
	a.initChecksLocked()
	cat, rev, e := a.bookmarks()
	if e != nil {
		w.WriteHeader(500)
		return
	}
	if r.Method == "POST" && r.Header.Get("If-Match") != rev {
		w.WriteHeader(409)
		return
	}
	targets := checkEligible(cat)
	switch in.Action {
	case "":
	case "run":
		if c.cancel == nil {
			if time.Since(c.lastStart) < 30*time.Second {
				w.WriteHeader(429)
				return
			}
			a.startChecksLocked(targets)
		}
	case "stop":
		if c.cancel != nil {
			c.cancel()
		}
	case "enable", "disable":
		report := c.report
		report.Daily = in.Action == "enable"
		if a.saveChecksLocked(report) != nil {
			w.WriteHeader(500)
			return
		}
		if !report.Daily && c.cancel != nil {
			c.cancel()
		}
	default:
		w.WriteHeader(400)
		return
	}
	out := map[int]checkResult{}
	for i, raw := range targets {
		if v, ok := c.report.Results[checkKey(raw)]; ok {
			out[i] = v
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"revision": rev, "daily": c.report.Daily, "checked": c.report.Checked, "results": out, "running": c.cancel != nil, "done": c.done, "total": c.total, "eligible": len(targets), "failed": c.failed})
}
