package main

import (
	"net/http"
	"strings"
)

// Count non-upgraded HTTP bodies separately from WS. The existing rpc counter
// overlaps these totals and must NOT be added to them. Never retain raw URLs.
type bodyMeter struct {
	http.ResponseWriter
	bytes int
}

func (m *bodyMeter) Write(p []byte) (int, error) {
	n, err := m.ResponseWriter.Write(p)
	m.bytes += n
	return n, err
}
func (m *bodyMeter) Unwrap() http.ResponseWriter { return m.ResponseWriter }

func bodyClass(r *http.Request) string {
	switch r.Pattern {
	case "POST /v1/devices/{device}/{op}":
		switch r.PathValue("op") {
		case "pull":
			return "httpPoll"
		case "call":
			if r.Header.Get("X-Sharkode-Video") == "relay" && r.Header.Get("X-Sharkode-Picture") != "open" {
				return "httpPicture"
			}
			return "httpCall"
		}
	case "POST /v1/routes/{device}/{session}/{phase}":
		return "httpRoute"
	case "GET /v1/updates/{platform}", "GET /v1/announcements/ios":
		return "httpUpdates"
	}
	return "httpOther"
}

func (g *gateway) serveMetered(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	if g.biz == nil || strings.HasPrefix(r.URL.Path, "/v1/preview/") || r.URL.Path == "/v1/speech/live" || r.URL.Path == "/health" {
		mux.ServeHTTP(w, r)
		return
	}
	m := bodyMeter{ResponseWriter: w}
	mux.ServeHTTP(&m, r)
	key := routeDay() + "/" + bodyClass(r)
	g.addRoute(key+"Count", 1)
	g.addRoute(key+"Bytes", m.bytes)
}
