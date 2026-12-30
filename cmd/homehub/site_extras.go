package main

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Wallpaper bytes stay in site snapshots, never in /api/config or HTML.
type siteLook struct {
	MinimalNav bool `json:"minimalNav"`
	MinimalHub bool `json:"minimalHub"`
	Blur       int  `json:"blur"`
	Opacity    int  `json:"opacity"`
}

func (v siteLook) valid() bool {
	return v.Blur >= 0 && v.Blur <= 32 && v.Opacity >= 0 && v.Opacity <= 100
}

func validBackground(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	if len(b) > 384<<10 {
		return false
	}
	size, e := jpeg.DecodeConfig(bytes.NewReader(b))
	return e == nil && size.Width <= 2560 && size.Height <= 2560 && size.Width*size.Height <= 4096000
}

func photoKey(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return logoVersion(b)
}

func (s siteSettings) DayKey() string   { return photoKey(s.Day) }
func (s siteSettings) NightKey() string { return photoKey(s.Night) }

func (a *App) wallpaper(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	s := a.site()
	image := s.Day
	if r.URL.Query().Get("slot") == "night" {
		image = s.Night
	}
	if len(image) == 0 || r.URL.Query().Get("v") != photoKey(image) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(image)))
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Write(image)
}

// Amounts are integer minor units. Never infer an exchange rate.
type subscription struct {
	Name     string `json:"name"`
	Cents    int64  `json:"cents"`
	Currency string `json:"currency"`
	Months   int    `json:"months"`
	Due      string `json:"due"`
}

func validSubscriptions(items []subscription) bool {
	if len(items) > 128 {
		return false
	}
	for _, v := range items {
		if v.Cents < 1 || v.Cents > 10000000000 || strings.TrimSpace(v.Name) == "" ||
			strings.IndexFunc(v.Name, unicode.IsControl) >= 0 || utf8.RuneCountInString(v.Name) > 60 {
			return false
		}
		switch v.Months {
		case 1, 3, 6, 12:
		default:
			return false
		}
		switch v.Currency {
		case "CNY", "USD", "HKD", "EUR", "GBP", "MYR", "SGD":
		default:
			return false
		}
		if v.Due != "" {
			date, e := time.Parse("2006-01-02", v.Due)
			if e != nil || date.Year() < 2000 || date.Year() > 9999 {
				return false
			}
		}
	}
	return true
}

func costRevision(rows []subscription) string {
	if len(rows) == 0 {
		return "empty"
	}
	raw, _ := json.Marshal(rows)
	return logoVersion(raw)
}

// The ledger is only requested when opened. Site form saves cannot replace it.
func (a *App) subscriptions(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string         `json:"revision"`
		Items    []subscription `json:"items"`
	}
	switch r.Method {
	case "GET":
	case "POST":
		if !a.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
			!decodeSettings(http.MaxBytesReader(w, r.Body, 64<<10), &in) || in.Items == nil || !validSubscriptions(in.Items) {
			http.Error(w, "订阅数据无效", 400)
			return
		}
	default:
		w.WriteHeader(405)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	site := a.site()
	if !site.Widgets.Costs {
		http.NotFound(w, r)
		return
	}
	if r.Method == "POST" {
		if in.Revision != costRevision(site.Costs) {
			w.WriteHeader(409)
			return
		}
		site.Costs = in.Items
		data, err := json.Marshal(site)
		if err != nil || a.saveSection("site", data) != nil {
			w.WriteHeader(500)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"revision": costRevision(site.Costs), "items": site.Costs})
}
