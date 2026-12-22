package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Protected by diagMu. Cursors are specific to this process and log generation.
// Keep only the most recent window, even if a client never polls again.
type diagnosticFeed struct {
	generation        string
	total             int
	events            []Event
	expires           time.Time
	days              int
	previous, current os.FileInfo
}

func sameLog(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func validEvent(line []byte, cutoff time.Time) (Event, time.Time, bool) {
	var e Event
	if len(line) == 0 || json.Unmarshal(line, &e) != nil || e.Kind == "" {
		return Event{}, time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, e.Time)
	return e, ts, err == nil && ts.After(cutoff)
}

func (d *diagnosticFeed) read(path string, offset int64, now time.Time) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.NewSectionReader(f, offset, diagLimit-offset))
	if err != nil {
		return err
	}
	ttl := time.Duration(d.days) * 24 * time.Hour
	cutoff := now.Add(-ttl)
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		e, ts, ok := validEvent(line, cutoff)
		if !ok {
			continue
		}
		if expiry := ts.Add(ttl); d.expires.IsZero() || expiry.Before(d.expires) {
			d.expires = expiry
		}
		d.events = append(d.events, e)
		d.total++
	}
	if len(d.events) > diagnosticEventLimit {
		d.events = slices.Clone(d.events[len(d.events)-diagnosticEventLimit:])
	}
	return nil
}

func (d *diagnosticFeed) refresh(path string, days int, now time.Time) error {
	prev, err := os.Stat(path + ".1")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	cur, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if d.generation != "" && days == d.days && (d.expires.IsZero() || now.Before(d.expires)) && sameLog(prev, d.previous) {
		if sameLog(cur, d.current) {
			return nil
		}
		if cur != nil && cur.Size() <= diagLimit && (d.current == nil || os.SameFile(cur, d.current) && cur.Size() > d.current.Size()) {
			var offset int64
			if d.current != nil {
				offset = d.current.Size()
			}
			d.current = cur
			return d.read(path, offset, now)
		}
	}
	*d = diagnosticFeed{generation: rand.Text(), days: days, previous: prev, current: cur}
	if prev != nil {
		if err := d.read(path+".1", 0, now); err != nil {
			return err
		}
	}
	if cur != nil {
		return d.read(path, 0, now)
	}
	return nil
}

// keep is the suffix of the client's old window that precedes the new events.
// Missing, stale or invalid cursors get a complete snapshot, including on clear.
func (a *App) logPage(cursor string) (events []Event, next string, keep int) {
	if a.file == "" {
		return []Event{}, "", 0
	}
	days := a.getRuntimeConfig().LogDays
	diagMu.Lock()
	defer diagMu.Unlock()
	d := &a.logFeed
	if err := d.refresh(a.dataPath("diagnostics.jsonl"), days, time.Now()); err != nil {
		*d = diagnosticFeed{}
		return []Event{}, "", 0
	}
	generation, seq, ok := strings.Cut(cursor, ".")
	start := d.total - len(d.events)
	if n, err := strconv.Atoi(seq); ok && err == nil && generation == d.generation && n >= start && n <= d.total {
		keep = n - start
	}
	return append([]Event{}, d.events[keep:]...), d.generation + "." + strconv.Itoa(d.total), keep
}

func (a *App) recentEvents() []Event {
	events, _, _ := a.logPage("")
	return events
}
