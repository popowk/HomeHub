package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const ddnsUser = "homehub"

func managedDDNS() bool { return os.Getenv("HOMEHUB_DDNS_GO") == "managed" }

// ddns-go v6 has one active token for the entire process. Only the
// authenticated LAN handler can use it. Do not copy it to any browser.
type ddnsSession struct {
	mu         sync.Mutex
	token      string
	retryAfter time.Time
}

var errDDNSLogin = errors.New("ddns-go login unavailable")

// Provision only an explicitly managed, uninitialized local installation.
// Persist before posting so an interrupted initialization is recoverable.
func (a *App) ddnsPassword(ctx context.Context, tr http.RoundTripper) (string, error) {
	path := a.dataPath("ddns-account.bin")
	sealed, err := os.ReadFile(path)
	create := os.IsNotExist(err)
	if create {
		req, _ := http.NewRequestWithContext(ctx, "GET", ddnsOrigin+"/login", nil)
		resp, e := tr.RoundTrip(req)
		if e != nil {
			return "", e
		}
		defer resp.Body.Close()
		html, e := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
		if e != nil || resp.StatusCode != 200 || !bytes.Contains(html, []byte(`data-i18n="LoginInit"`)) {
			return "", errDDNSLogin
		}
	} else if err != nil {
		return "", err
	}
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	box, err := a.fillCipher(create)
	if err != nil {
		return "", err
	}
	binding := []byte("homehub.ddns.v1:" + ddnsOrigin)
	if create {
		secret := rand.Text() + rand.Text()
		return secret, writePrivate(path, box.Seal(nil, nil, []byte(secret), binding))
	}
	raw, err := box.Open(nil, nil, sealed, binding)
	return string(raw), err
}

func (a *App) ddnsToken(ctx context.Context, tr http.RoundTripper, stale string) (string, error) {
	d := &a.ddns
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token != "" && d.token != stale {
		return d.token, nil
	}
	d.token = ""
	if time.Now().Before(d.retryAfter) {
		return "", errDDNSLogin
	}
	secret, err := a.ddnsPassword(ctx, tr)
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(map[string]string{"Username": ddnsUser, "Password": secret})
	req, _ := http.NewRequestWithContext(ctx, "POST", ddnsOrigin+"/loginFunc", bytes.NewReader(body))
	req.Header.Set("Referer", ddnsOrigin+"/login")
	req.Header.Set("Content-Type", "application/json")
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		for _, c := range resp.Cookies() {
			if c.Name == "token" && c.Value != "" && c.MaxAge >= 0 {
				d.token = c.Value
				return d.token, nil
			}
		}
	}
	d.retryAfter = time.Now().Add(10 * time.Minute)
	return "", errDDNSLogin
}

// Keep the upstream service account and LAN restriction out of provider edits.
func managedSave(data []byte) ([]byte, error) {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(data, &settings); err != nil || settings == nil {
		return nil, errors.New("invalid settings")
	}
	for key := range settings {
		if strings.EqualFold(key, "Username") || strings.EqualFold(key, "Password") || strings.EqualFold(key, "NotAllowWanAccess") {
			delete(settings, key)
		}
	}
	settings["Username"], _ = json.Marshal(ddnsUser)
	settings["NotAllowWanAccess"] = json.RawMessage("true")
	return json.Marshal(settings)
}

func (a *App) managedRequest(out *http.Request, tr http.RoundTripper) (*http.Response, error) {
	var stale string
	for attempt := 0; attempt < 2; attempt++ {
		token, err := a.ddnsToken(out.Context(), tr, stale)
		if err != nil {
			return nil, errDDNSLogin
		}
		req := out.Clone(out.Context())
		if out.GetBody != nil {
			req.Body, err = out.GetBody()
			if err != nil {
				return nil, err
			}
		}
		req.AddCookie(&http.Cookie{Name: "token", Value: token})
		resp, err := tr.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		// Only this specific redirect is emitted by the upstream auth guard
		// before dispatch. Never replay a timeout, network error or failed save.
		loc := resp.Header.Get("Location")
		if resp.StatusCode != 307 || (loc != "./login" && loc != "/login") {
			return resp, nil
		}
		resp.Body.Close()
		stale = token
	}
	return nil, errDDNSLogin
}
