package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

type widgetSettings struct {
	Trends       bool    `json:"trends,omitempty"`
	Costs        bool    `json:"costs,omitempty"`
	Network      bool    `json:"network,omitempty"`
	Calendar     bool    `json:"calendar"`
	Weather      bool    `json:"weather"`
	WeatherScene bool    `json:"weatherScene,omitempty"`
	HideAddress  bool    `json:"hideAddress"`
	City         string  `json:"city"`
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
}

func (s widgetSettings) valid() bool {
	return (!s.Weather || strings.TrimSpace(s.City) != "") && utf8.RuneCountInString(s.City) <= 100 &&
		strings.IndexFunc(s.City, unicode.IsControl) < 0 && math.Abs(s.Lat) <= 90 && math.Abs(s.Lon) <= 180
}

type forecast struct {
	Temp     *float64 `json:"temperature_2m"`
	Code     *int     `json:"weather_code"`
	Humidity *int     `json:"relative_humidity_2m"`
	Day      int      `json:"is_day"`
}

// A signed first paint needs only the effect, never the city or coordinates.
// Publishing a tiny immutable hint avoids waiting on a slow forecast refresh.
type skyHint struct {
	lat, lon float64
	updated  time.Time
	value    string
}

func (c *forecastCache) hint(s widgetSettings, now time.Time) string {
	h := c.sky.Load()
	if h == nil || h.lat != s.Lat || h.lon != s.Lon || now.Sub(h.updated) >= time.Hour || now.Before(h.updated) {
		return ""
	}
	return h.value
}

type forecastCache struct {
	sky           atomic.Pointer[skyHint]
	mu            sync.Mutex
	lat, lon      float64
	next, updated time.Time
	data          *forecast
}

var meteoClient = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func meteoJSON(ctx context.Context, endpoint string, params url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return err
	}
	res, err := meteoClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("weather service unavailable")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(out)
}

func (a *App) citySearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !decodeSettings(http.MaxBytesReader(w, r.Body, 512), &in) {
		w.WriteHeader(400)
		return
	}
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 60 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		w.WriteHeader(400)
		return
	}
	var data struct {
		Results []struct {
			Name    string  `json:"name"`
			Region  string  `json:"admin1"`
			Country string  `json:"country"`
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
		} `json:"results"`
	}
	err := meteoJSON(r.Context(), "https://geocoding-api.open-meteo.com/v1/search", url.Values{"name": {name}, "language": {"zh"}, "count": {"8"}}, &data)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data.Results)
}

func getForecast(ctx context.Context, lat, lon float64) (*forecast, error) {
	var reply struct {
		Current forecast `json:"current"`
	}
	err := meteoJSON(ctx, "https://api.open-meteo.com/v1/forecast", url.Values{
		"latitude": {strconv.FormatFloat(lat, 'f', 3, 64)}, "longitude": {strconv.FormatFloat(lon, 'f', 3, 64)},
		"current": {"temperature_2m,relative_humidity_2m,weather_code,is_day"},
	}, &reply)
	if err != nil {
		return nil, err
	}
	v := reply.Current
	if v.Temp == nil || v.Code == nil || v.Humidity == nil || *v.Humidity < 0 || *v.Humidity > 100 || math.Abs(*v.Temp) > 100 {
		return nil, errors.New("invalid weather data")
	}
	return &v, nil
}

// Serialise only forecast requests. A cold lookup never blocks the hub shell or config.
func (c *forecastCache) read(s widgetSettings, now time.Time, fetch func(context.Context, float64, float64) (*forecast, error)) (*forecast, time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.Lat != c.lat || s.Lon != c.lon {
		c.sky.Store(nil)
		c.lat, c.lon, c.data, c.next, c.updated = s.Lat, s.Lon, nil, time.Time{}, time.Time{}
	}
	if !now.Before(c.next) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if v, err := fetch(ctx, c.lat, c.lon); err == nil {
			c.data, c.updated, c.next = v, now, now.Add(15*time.Minute)
			if v != nil && v.Code != nil {
				c.sky.Store(&skyHint{c.lat, c.lon, now, strconv.Itoa(*v.Code) + "," + strconv.Itoa(v.Day)})
			} else {
				c.sky.Store(nil)
			}
		} else {
			c.next = now.Add(2 * time.Minute)
		}
	}
	age := now.Sub(c.updated)
	if age >= time.Hour {
		return nil, time.Time{}, false
	}
	return c.data, c.updated, age >= 15*time.Minute
}

func (a *App) weather(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	s := a.site().Widgets
	if !s.Weather || !s.valid() {
		w.WriteHeader(404)
		return
	}
	data, updated, stale := a.forecast.read(s, time.Now(), getForecast)
	if data == nil {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"city": s.City, "current": data, "updated": updated, "stale": stale})
}
