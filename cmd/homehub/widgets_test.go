package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBookmarkWidgets(t *testing.T) {
	a, c := navFixture(t)
	for _, path := range []string{"/api/weather", "/api/weather/cities"} {
		if w := navRequest(a, nil, path, "", ""); w.Code != 401 {
			t.Fatalf("public %s: %d", path, w.Code)
		}
	}
	for path := range hubAssets {
		if w := navRequest(a, nil, path, "", ""); w.Code != 401 {
			t.Fatalf("public asset %s: %d", path, w.Code)
		}
	}
	if w := navRequest(a, c, "/api/weather", "", ""); w.Code != 404 {
		t.Fatal("weather must be opt-in")
	}
	save := func(settings string) int {
		return navRequest(a, c, "/api/site-settings", `{"title":"Navigation","hubTitle":"Devices"`+settings+`}`, "").Code
	}
	if save(`,"widgets":{"weather":true}`) != 400 || save(`,"widgets":{"weather":true,"city":"x","lat":190}`) != 400 {
		t.Fatal("bad settings accepted")
	}
	if save(`,"widgets":{"calendar":true,"hideAddress":true,"weather":true,"city":"PrivateFixtureTown","lat":36.67,"lon":117}`) != 200 {
		t.Fatal("save failed")
	}
	s := a.site().Widgets
	if !s.Calendar || !s.HideAddress || !s.Weather || s.City != "PrivateFixtureTown" || save("") != 200 || a.site().Widgets != s {
		t.Fatal("widget persistence")
	}
	if strings.Contains(navRequest(a, nil, "/", "", "").Body.String(), s.City) {
		t.Fatal("public city leak")
	}
	if page := navRequest(a, c, "/hub", "", "").Body.String(); !strings.Contains(page, `rel="preload" as="script" href="`+hubModules["widget"].path+`"`) {
		t.Fatal("enabled widgets should load alongside the hub")
	}
	if save(`,"widgets":{}`) != 200 || a.site().Widgets.Weather {
		t.Fatal("disable failed")
	}
	if strings.Contains(string(hubScript.source), "function editBook(") || !strings.Contains(string(hubModules["admin"].source), "function editBook(") {
		t.Fatal("admin bundle")
	}
	req := httptest.NewRequest("GET", a.origin+"/api/status", nil)
	req.AddCookie(c)
	req.Header.Set("X-HomeHub-View", "hub")
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	var data map[string]json.RawMessage
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &data) != nil || data["device_status"] == nil || data["device_metrics"] == nil {
		t.Fatal("snapshot")
	}
}

func TestWeatherCache(t *testing.T) {
	var c forecastCache
	s := widgetSettings{Lat: 36, Lon: 117}
	now := time.Now()
	n := 0
	get := func(context.Context, float64, float64) (*forecast, error) {
		n++
		if n == 1 {
			return &forecast{}, nil
		}
		return nil, errors.New("offline")
	}
	for _, dt := range []int{0, 1, 14, 15, 16, 61} {
		v, _, stale := c.read(s, now.Add(time.Duration(dt)*time.Minute), get)
		if (v == nil) != (dt >= 60) || stale != (dt >= 15 && dt < 60) {
			t.Fatalf("weather age %d", dt)
		}
	}
	if n != 3 {
		t.Fatal(n)
	}
	s.Lat = 40
	if v, _, _ := c.read(s, now.Add(61*time.Minute), get); v != nil || n != 4 {
		t.Fatal("location isolation")
	}
}
