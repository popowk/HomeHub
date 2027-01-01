package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Positions refer to the If-Match snapshot, even when several rows are removed.
type catalogEdit struct {
	Index  *int            `json:"index"`
	Set    json.RawMessage `json:"set"`
	Remove bool            `json:"remove"`
}

func editRows[T any](rows []T, edits []catalogEdit, limit int) ([]T, bool) {
	if len(edits) == 0 {
		return rows, true
	}
	if len(edits) > limit {
		return nil, false
	}
	out := make([]T, 0, len(rows))
	pos := 0
	for _, e := range edits {
		if e.Index == nil || *e.Index < pos || *e.Index >= limit {
			return nil, false
		}
		i := *e.Index
		if i > pos {
			if i > len(rows) {
				return nil, false
			}
			out = append(out, rows[pos:i]...)
		}
		pos = i + 1
		if e.Remove {
			if i >= len(rows) || e.Set != nil {
				return nil, false
			}
			continue
		}
		var row T
		if i < len(rows) {
			row = rows[i]
		}
		if len(e.Set) == 0 || e.Set[0] != '{' || !decodeSettings(bytes.NewReader(e.Set), &row) {
			return nil, false
		}
		out = append(out, row)
	}
	if pos < len(rows) {
		out = append(out, rows[pos:]...)
	}
	return out, true
}

func readCatalogChanges(r io.Reader, c bookmarkCatalog) (bookmarkCatalog, bool, error) {
	var change struct {
		Items  []catalogEdit `json:"items"`
		Groups []catalogEdit `json:"groups"`
		Links  bool          `json:"links"`
	}
	bad := errors.New("invalid bookmark changes")
	if !decodeSettings(r, &change) || (change.Items == nil && change.Groups == nil) {
		return c, false, bad
	}
	var ok bool
	if c.Items, ok = editRows(c.Items, change.Items, 1500); !ok {
		return c, false, bad
	}
	if c.Groups, ok = editRows(c.Groups, change.Groups, 256); !ok {
		return c, false, bad
	}
	updated, err := validateCatalog(c)
	return updated, change.Links, err
}
