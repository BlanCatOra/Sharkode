package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPMeter(t *testing.T) {
	b, err := openBusiness(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	g := gateway{biz: b}
	defer g.flushRoute()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/devices/{device}/{op}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("op") == "pull" {
			w.WriteHeader(204)
			return
		}
		w.Write([]byte("test"))
	})
	for _, tc := range []struct{ op, kind string }{{"call", "still"}, {"call", "open"}, {"pull", ""}, {"unexpected", ""}} {
		req := httptest.NewRequest("POST", "/v1/devices/anonymous/"+tc.op, nil)
		req.Header.Set("X-Sharkode-Video", "relay")
		req.Header.Set("X-Sharkode-Picture", tc.kind)
		g.serveMetered(mux, httptest.NewRecorder(), req)
	}
	g.routes.Lock()
	defer g.routes.Unlock()
	for _, k := range []string{"httpPicture", "httpCall", "httpOther", "httpPoll"} {
		prefix := routeDay() + "/" + k
		want := 4
		if k == "httpPoll" {
			want = 0
		}
		if g.routes.pending[prefix+"Count"] != 1 || g.routes.pending[prefix+"Bytes"] != want {
			t.Fatal(g.routes.pending)
		}
	}
}
