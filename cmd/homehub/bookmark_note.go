package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Public navigation URLs can contain characters normalized by html/template.
// Private bookmarks always use their existing session-bound opaque key instead.
func (b bookmark) NavRef() string {
	d := sha256.Sum256([]byte(b.URL))
	return "n:" + hex.EncodeToString(d[:16])
}

func validBookmarkNote(s string) bool {
	return utf8.RuneCountInString(s) <= 2000 && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) < 0
}

// Only the requested note crosses the wire. Compare the previous value inside
// the catalog lock so an edit in another tab can never silently overwrite it.
func (a *App) bookmarkNote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	var in struct {
		Ref            string
		Note, Previous *string
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !decodeSettings(http.MaxBytesReader(w, r.Body, 48<<10), &in) || len(in.Ref) != 34 || in.Note != nil && (in.Previous == nil || !validBookmarkNote(*in.Note)) {
		w.WriteHeader(400)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	index, err := a.privateLinks(r)
	if err != nil {
		w.WriteHeader(500)
		return
	}
	i, ok := index.byRef[in.Ref]
	if !ok {
		w.WriteHeader(404)
		return
	}
	c := index.catalog
	note := c.Items[i].Note
	if in.Note != nil {
		if note != *in.Previous {
			w.WriteHeader(409)
			return
		}
		if next := strings.TrimSpace(*in.Note); next != note {
			c.Items = slices.Clone(c.Items)
			c.Items[i].Note = next
			data, e := json.Marshal(c)
			if e != nil || len(data) > 2<<20 {
				w.WriteHeader(413)
				return
			}
			if a.saveSection("bookmarks", data) != nil {
				w.WriteHeader(500)
				return
			}
			note = next
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"note": note})
}
