package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSignedSkyFirstPaint(t *testing.T) {
	a, c := navFixture(t)
	save := func(lat string) {
		t.Helper()
		raw := `{"title":"Nav","hubTitle":"Hub","widgets":{"weather":true,"weatherScene":true,"city":"PrivateTown","lat":` + lat + `,"lon":117}}`
		if w := navRequest(a, c, "/api/site-settings", raw, ""); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	save("36")
	pages := func(want bool) {
		t.Helper()
		for _, path := range []string{"/", "/hub"} {
			w := navRequest(a, c, path, "", "")
			html := w.Body.String()
			if w.Code != 200 || !strings.Contains(html, "@keyframes sky-drift") || strings.Contains(html, `data-sky-hint="61,1"`) != want || strings.Contains(html, "PrivateTown") {
				t.Fatal("wrong first paint", path, w.Code, want)
			}
			early, _, head := strings.Cut(html, "<style>")
			if !head || !strings.Contains(early, "hint.rel='preload'") || strings.Contains(early, "data-wallpaper-settings") {
				t.Fatal("late or unconfigured wallpaper", path)
			}
		}
		guest := navRequest(a, nil, "/", "", "").Body.String()
		if strings.Contains(guest, "data-sky-hint") || strings.Contains(guest, "PrivateTown") || strings.Contains(guest, "weather-sky") {
			t.Fatal("guest weather leak")
		}
	}
	pages(false)
	now := time.Now().Add(-time.Second)
	s := a.site().Widgets
	a.forecast.read(s, now, func(context.Context, float64, float64) (*forecast, error) {
		code := 61
		return &forecast{Code: &code, Day: 1}, nil
	})
	pages(true)
	if a.forecast.hint(s, now.Add(time.Hour)) != "" {
		t.Fatal("expired sky was reused")
	}
	save("37")
	pages(false)
}
