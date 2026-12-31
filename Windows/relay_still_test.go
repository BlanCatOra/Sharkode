package main

import (
	"crypto/sha256"
	"testing"
)

func TestCompactRelayStill(t *testing.T) {
	b := []byte("a")
	frame := object{"id": "fresh", "jpeg": b}
	reply := object{"state": object{"_0": object{"frame": frame}}}
	compactRelayStill(reply, nil)
	compactRelayStill(reply, make([]byte, 32))
	if len(frame["jpeg"].([]byte)) == 0 {
		t.Fatal("different frame suppressed")
	}
	h := sha256.Sum256(b)
	compactRelayStill(reply, h[:])
	if len(frame["jpeg"].([]byte)) != 0 || frame["id"] != "fresh" {
		t.Fatal(frame)
	}
}
