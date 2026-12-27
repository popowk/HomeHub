package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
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

func (a *App) visibleRefs(r *http.Request, c bookmarkCatalog) map[string]string {
	cookie, err := r.Cookie(requestSessionCookie(r))
	if err != nil {
		return nil
	}
	refs := make(map[string]string)
	for _, g := range c.Groups {
		if visibleTo(g.Visibility, true) {
			refs[g.Name] = "n:"
			if g.Hub {
				refs[g.Name] = "b:"
			}
		}
	}
	out := make(map[string]string)
	for _, b := range c.Items {
		if !visibleTo(b.Visibility, true) {
			continue
		}
		switch refs[b.Group] {
		case "b:":
			out[b.URL] = "b:" + a.privateLinkKey(cookie.Value, b.URL)
		case "n:":
			out[b.URL] = b.NavRef()
		}
	}
	return out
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
	a.bookMu.Lock()
	defer a.bookMu.Unlock()
	c, _, err := a.bookmarks()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	refs := a.visibleRefs(r, c)
	for i, b := range c.Items {
		if refs[b.URL] != in.Ref {
			continue
		}
		if in.Note != nil {
			if b.Note != *in.Previous {
				w.WriteHeader(409)
				return
			}
			next := strings.TrimSpace(*in.Note)
			if next != b.Note {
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
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"note": c.Items[i].Note})
		return
	}
	w.WriteHeader(404)
}
