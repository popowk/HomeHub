package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cardValue struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
}
type cardResult struct {
	Values []cardValue `json:"values,omitempty"`
	Error  string      `json:"error,omitempty"`
}

var cardIndex = regexp.MustCompile("\\[([0-9]+)\\]")

func cardParts(path string) []string {
	path = cardIndex.ReplaceAllString(path, ".$1")
	path = strings.TrimPrefix(path, ".")
	if path == "" || strings.ContainsAny(path, "[]") || strings.Contains(path, "..") || strings.HasSuffix(path, ".") {
		return nil
	}
	return strings.Split(path, ".")
}
func cardScalar(raw any, path string) (string, bool) {
	parts := cardParts(path)
	if parts == nil {
		return "", false
	}
	for _, key := range parts {
		switch node := raw.(type) {
		case map[string]any:
			raw = node[key]
		case []any:
			index, err := strconv.Atoi(key)
			if err != nil || index < 0 || index >= len(node) {
				return "", false
			}
			raw = node[index]
		default:
			return "", false
		}
	}
	switch value := raw.(type) {
	case json.Number:
		return value.String(), true
	case bool:
		return strconv.FormatBool(value), true
	case string:
		return value, true
	}
	return "", false
}
func extractCard(body io.Reader, c apiCard) cardResult {
	const maxBody = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(body, maxBody+1))
	if err != nil {
		return cardResult{Error: "读取响应失败"}
	}
	if len(raw) > maxBody {
		return cardResult{Error: "响应超过 1 MB"}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var data any
	if decoder.Decode(&data) != nil || decoder.Decode(new(any)) != io.EOF {
		return cardResult{Error: "响应不是有效的 JSON"}
	}
	result := cardResult{}
	found := false
	for _, f := range c.Fields {
		value, ok := cardScalar(data, f.Path)
		field := cardValue{Label: f.Label, Value: "—"}
		if ok && strings.TrimSpace(value) != "" {
			if c.Token != "" {
				value = strings.ReplaceAll(value, c.Token, "•••")
			}
			if v := []rune(value); len(v) > 120 {
				value = string(v[:119]) + "…"
			}
			field.Value = value
			field.Unit = f.Unit
			found = true
		}
		result.Values = append(result.Values, field)
	}
	if !found {
		result.Error = "没有匹配的文本、数字或布尔值，请检查字段路径"
	}
	return result
}

var cardSlots = make(chan struct{}, 4)

func (s cardScope) fetch(ctx context.Context, c apiCard) cardResult {
	local, problem := s.endpoint(c.URL)
	if problem != "" {
		return cardResult{Error: problem}
	}
	select {
	case cardSlots <- struct{}{}:
		defer func() { <-cardSlots }()
	case <-ctx.Done():
		return cardResult{Error: "请求已取消"}
	}
	tr := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	if !local {
		tr.DialContext = titleDial
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 5 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return requestCard(ctx, client, c)
}
func requestCard(ctx context.Context, client *http.Client, c apiCard) cardResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return cardResult{Error: "接口地址无效"}
	}
	req.Header.Set("Accept", "application/json")
	switch c.Auth {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+c.Token)
	case "authorization":
		req.Header.Set("Authorization", c.Token)
	case "key":
		req.Header.Set("X-API-Key", c.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return cardResult{Error: "连接失败，请检查地址、网络和证书"}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return cardResult{Error: "接口返回 HTTP " + strconv.Itoa(resp.StatusCode)}
	}
	return extractCard(resp.Body, c)
}

type cardCache struct {
	mu      sync.Mutex
	entries map[string]*cachedCard
}
type cachedCard struct {
	revision string
	done     chan struct{}
	until    time.Time
	result   cardResult
}

func (cc *cardCache) get(ctx context.Context, items []apiCard, rev string, c apiCard, fetch func() cardResult) cardResult {
	cc.mu.Lock()
	if cc.entries == nil {
		cc.entries = make(map[string]*cachedCard)
	}
	if e := cc.entries[c.ID]; e != nil && e.revision == rev && (e.until.IsZero() || time.Now().Before(e.until)) {
		cc.mu.Unlock()
		select {
		case <-e.done:
			return e.result
		case <-ctx.Done():
			return cardResult{Error: "请求已取消"}
		}
	}
	for id := range cc.entries {
		if !slices.ContainsFunc(items, func(v apiCard) bool { return v.ID == id }) {
			delete(cc.entries, id)
		}
	}
	e := &cachedCard{revision: rev, done: make(chan struct{})}
	cc.entries[c.ID] = e
	cc.mu.Unlock()
	result := fetch()
	ttl := time.Duration(c.Interval) * time.Second
	if result.Error != "" {
		ttl = min(ttl, 30*time.Second)
	}
	cc.mu.Lock()
	e.result = result
	e.until = time.Now().Add(ttl)
	if ctx.Err() != nil {
		e.until = time.Now()
	}
	close(e.done)
	cc.mu.Unlock()
	return result
}
func (a *App) cardValues(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	var in struct{ ID string }
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !decodeSettings(http.MaxBytesReader(w, r.Body, 1024), &in) || in.ID == "" {
		w.WriteHeader(400)
		return
	}
	items, rev, err := a.readCards()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	scope := a.currentCardScope(r)
	for _, c := range items {
		if c.ID != in.ID || c.Target != "" && scope.refs[c.Target] == "" {
			continue
		}
		if _, problem := scope.endpoint(c.URL); problem != "" {
			json.NewEncoder(w).Encode(cardResult{Error: problem})
			return
		}
		result := a.cards.get(r.Context(), items, rev, c, func() cardResult { return scope.fetch(r.Context(), c) })
		json.NewEncoder(w).Encode(result)
		return
	}
	w.WriteHeader(404)
}
