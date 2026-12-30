package main

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"sync"
)

// Compress only substantial read-only hub snapshots. A small installation
// should not need a compressor for the normal service list.
var configWriters = sync.Pool{New: func() any {
	z, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return z
}}

func writeConfigResponse(w http.ResponseWriter, r *http.Request, body []byte) {
	w.Header().Add("Vary", "Accept-Encoding, X-HomeHub-View")
	if len(body) >= 2048 && r.Header.Get("X-HomeHub-View") == "hub" && wantsGzip(r.Header) {
		var buf bytes.Buffer
		z := configWriters.Get().(*gzip.Writer)
		z.Reset(&buf)
		_, err := z.Write(body)
		if closeErr := z.Close(); err == nil && closeErr == nil && buf.Len() < len(body) {
			w.Header().Set("Content-Encoding", "gzip")
			body = buf.Bytes()
		}
		z.Reset(nil)
		configWriters.Put(z)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
}
