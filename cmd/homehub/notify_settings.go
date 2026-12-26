package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type botSettings struct {
	Enabled    bool   `json:"enabled"`
	Endpoint   string `json:"endpoint"`
	Secret     string `json:"secret"`
	Threshold  int    `json:"threshold,omitempty"`
	Restricted bool   `json:"restricted"`
}

var feishuEndpoint = regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[a-zA-Z0-9_-]{12,128}$`)
var botBinding = []byte("homehub.feishu.v1")

func (a *App) readBot() (botSettings, error) {
	var cfg botSettings
	data, err := os.ReadFile(a.dataPath("feishu.bin"))
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	box, err := a.fillCipher(false)
	if err != nil {
		return cfg, err
	}
	raw, err := box.Open(nil, nil, data, botBinding)
	if err != nil {
		return cfg, err
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Threshold < 0 || cfg.Threshold > 3 || (cfg.Endpoint != "" && !feishuEndpoint.MatchString(cfg.Endpoint)) {
		return botSettings{}, errors.New("invalid bot configuration")
	}
	return cfg, nil
}
func (a *App) saveBot(cfg botSettings) error {
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	box, err := a.fillCipher(true)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return writePrivate(a.dataPath("feishu.bin"), box.Seal(nil, nil, raw, botBinding))
}
func (a *App) prepareBot(cfg botSettings) *Notifier {
	if !cfg.Enabled || !feishuEndpoint.MatchString(cfg.Endpoint) {
		return nil
	}
	n := &Notifier{a: a, endpoint: cfg.Endpoint, secret: cfg.Secret, format: "feishu", restricted: cfg.Restricted, threshold: cfg.Threshold, publicOnly: true}
	if !n.initSpool() {
		return nil
	}
	return n
}
func (a *App) notifySettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	managed := os.Getenv("HOMEHUB_WEBHOOK_URL") != ""
	if r.Method != "GET" && r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	var cfg botSettings
	if !managed {
		var err error
		cfg, err = a.readBot()
		if err != nil {
			http.Error(w, "无法读取通知配置", 500)
			return
		}
	}
	if r.Method == "POST" {
		if managed {
			w.WriteHeader(409)
			return
		}
		if !a.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			w.WriteHeader(403)
			return
		}
		var in struct {
			botSettings
			ClearSecret bool `json:"clearSecret"`
			Remove      bool `json:"remove"`
		}
		if !decodeSettings(http.MaxBytesReader(w, r.Body, 4096), &in) {
			w.WriteHeader(400)
			return
		}
		in.Endpoint = strings.TrimSpace(in.Endpoint)
		in.Secret = strings.TrimSpace(in.Secret)
		if in.Endpoint != "" && in.Endpoint != cfg.Endpoint {
			cfg.Endpoint = in.Endpoint
			cfg.Secret = ""
		}
		if in.Secret != "" {
			cfg.Secret = in.Secret
		}
		if in.ClearSecret {
			cfg.Secret = ""
		}
		cfg.Enabled = in.Enabled
		cfg.Restricted = in.Restricted
		if in.Threshold < 0 || in.Threshold > 3 {
			w.WriteHeader(400)
			return
		}
		if in.Threshold != 0 {
			cfg.Threshold = in.Threshold
		}
		if in.Remove {
			cfg = botSettings{}
		}
		if (cfg.Enabled || cfg.Endpoint != "") && !feishuEndpoint.MatchString(cfg.Endpoint) || len(cfg.Secret) > 256 || strings.ContainsAny(cfg.Secret, "\r\n") {
			w.WriteHeader(400)
			return
		}
		next := a.prepareBot(cfg)
		if cfg.Enabled && next == nil {
			w.WriteHeader(500)
			return
		}
		if a.saveBot(cfg) != nil {
			w.WriteHeader(500)
			return
		}
		if old := a.notifier; old != nil && old.stop != nil {
			close(old.stop)
			<-old.done
		}
		a.notifier = next
		if next != nil {
			next.start()
		}
	}
	out := a.notificationSummaryLocked()
	out["managed"] = managed
	out["configured"] = cfg.Endpoint != "" || managed
	out["signed"] = cfg.Secret != ""
	out["restricted"] = cfg.Restricted
	out["threshold"] = max(1, cfg.Threshold)
	if cfg.Endpoint == "" && !managed {
		out["threshold"] = 2
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (n *Notifier) start() {
	n.stop = make(chan struct{})
	n.done = make(chan struct{})
	go func() { defer close(n.done); n.durableLoop(n.client()) }()
}
func (n *Notifier) client() *http.Client {
	c := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if n.publicOnly {
		c.Transport = &http.Transport{DialContext: titleDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}
	}
	return c
}
