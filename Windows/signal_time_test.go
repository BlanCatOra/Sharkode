package main

import "testing"

func TestSignalWindow(t *testing.T) {
	h := new(host)
	if h.acceptSignal("a", 1063, 1000) || h.acceptSignal("a", 995, 1000) || !h.acceptSignal("a", 1015, 1000) || h.acceptSignal("A", 1015, 1000) {
		t.Fatal("signal expiry or replay")
	}
}
