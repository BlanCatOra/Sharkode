package main

import (
	"encoding/json"
	bolt "go.etcd.io/bbolt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRelayPolicy(t *testing.T) {
	f := mailSetup(t)
	g := f.g
	user := "fixture"
	c := credential{Salt: random(16), Hash: random(32)}
	if err := publishCredential(g.dir, user, c, false); err != nil {
		t.Fatal(err)
	}
	token := g.issue(user, c, "mobile", time.Hour)
	id := "00000000-0000-4000-8000-000000000001"
	call := func(path, tag string, want int) {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"id":"`+id+`","data":"test"}`))
		if tag == "ws" {
			r.Method = "GET"
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Sharkode-Video", tag)
		w := httptest.NewRecorder()
		f.public.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(tag, w.Code, w.Body.String())
		}
	}
	g.requests = make(chan struct{}, 2)
	g.lanes = map[string]*lane{}
	var cfg struct {
		Policy policy `json:"policy"`
	}
	if err := json.Unmarshal([]byte(mailRequest(t, f.admin, "GET", "/api/configuration", nil, 200)), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Policy.RelayMode != "" {
		t.Fatal("default closed")
	}
	change := func(mode string, status int) {
		next := cfg.Policy
		next.RelayMode = mode
		mailRequest(t, f.admin, "POST", "/api/policy", struct {
			policy
			Previous policy
		}{next, cfg.Policy}, status)
		if status == 204 {
			cfg.Policy = next
		}
	}
	change("bad", 400)
	change("pro", 204)
	call("/v1/preview/"+id+"/"+id+"/viewer", "ws", 402)
	call("/v1/devices/"+id+"/call", "relay", 402)
	var live struct{ Errors []relayRow }
	w := httptest.NewRecorder()
	g.adminHandler().ServeHTTP(w, withOperator(httptest.NewRequest("GET", "/api/overview/live?details=1", nil), operator{Role: "owner"}))
	if err := json.Unmarshal(w.Body.Bytes(), &live); err != nil || len(live.Errors) != 1 || live.Errors[0].Account != user || live.Errors[0].Stage != "relay_pro_required" {
		t.Fatalf("missing blocked user: %+v %v", live, err)
	}
	if _, ok := g.checkRelay(httptest.NewRecorder(), user, false); !ok {
		t.Fatal("blocked signalling")
	}
	check := func(customerState customer, want string, tier string) {
		if e := g.biz.db.Update(func(tx *bolt.Tx) error { return save(tx, "accounts", user, customerState) }); e != nil {
			t.Fatal(e)
		}
		a, e := g.relayAccess(user)
		if e != nil || a.denied != want || a.tier != tier {
			t.Fatal(a, e)
		}
		w := httptest.NewRecorder()
		g.forward(w, envelope{id, "secret"}, a, true)
		if strings.Contains(w.Body.String(), "relayDenied") != (want != "") {
			t.Fatal(w.Body.String())
		}
		g.flushRoute()
	}
	check(customer{}, "relay_pro_required", "free")
	check(customer{SubscriptionUntil: time.Now().Unix() + 60}, "", "pro")
	check(customer{Lifetime: true}, "", "pro")
	check(customer{GrantUntil: time.Now().Unix() + 60, BenefitsPaused: true}, "relay_pro_required", "free")
	change("off", 204)
	check(customer{Lifetime: true}, "relay_disabled", "pro")
	change("", 204)
	check(customer{}, "", "free")
	var result struct {
		Today struct{ FreeBytes, ProBytes, RPC int }
	}
	if e := json.Unmarshal([]byte(mailRequest(t, f.admin, "GET", "/api/overview/live", nil, 200)), &result); e != nil {
		t.Fatal(e)
	}
	d := result.Today
	if d.FreeBytes == 0 || d.ProBytes == 0 || d.FreeBytes+d.ProBytes != d.RPC {
		t.Fatal(d)
	}
}
