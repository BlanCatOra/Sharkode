package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestPreviewRoomAndRevocation(t *testing.T) {
	g := &gateway{dir: t.TempDir(), signing: random(32), requests: make(chan struct{}, 12)}
	g.media, _ = newMediaBudget("16000")
	account := credential{Salt: random(16), Hash: random(32)}
	encoded, _ := json.Marshal(account)
	path := filepath.Join(g.dir, "user-reader")
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(g.handler())
	defer server.Close()
	const id = "00000000-0000-4000-8000-000000000001"
	base := "ws" + strings.TrimPrefix(server.URL, "http") + "/v1/preview/" + id + "/" + id + "/"
	token := g.issue("reader", account, "mobile", time.Hour)
	hostToken := g.issue("reader", account, "dev."+id+".nonce", time.Hour)
	dial := func(role, token string) (*websocket.Conn, *http.Response, error) {
		return websocket.DefaultDialer.Dial(base+role, http.Header{"Authorization": []string{"Bearer " + token}})
	}
	for _, tc := range []struct {
		tok  string
		code int
	}{{"invalid", 401}, {hostToken, 403}} {
		_, resp, err := dial("viewer", tc.tok)
		if err == nil || resp.StatusCode != tc.code {
			t.Fatal("viewer authorization")
		}
	}
	host, handshake, e := dial("host", hostToken)
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	if handshake.Header.Get("X-Sharkode-Relay-Profile") != "economy" {
		t.Fatal("missing free profile")
	}
	viewer, _, e := dial("viewer", token)
	if e != nil {
		t.Fatal(e)
	}
	defer viewer.Close()
	for _, direction := range [][2]*websocket.Conn{{host, viewer}, {viewer, host}} {
		if err := direction[0].WriteMessage(websocket.BinaryMessage, []byte("encrypted fixture")); err != nil {
			t.Fatal(err)
		}
		direction[1].SetReadDeadline(time.Now().Add(time.Second))
		_, data, err := direction[1].ReadMessage()
		if err != nil || string(data) != "encrypted fixture" {
			t.Fatal("frame missing", err)
		}
	}
	// The viewer must receive the first fragment before the host finishes.
	payload := bytes.Repeat([]byte("opaque01"), 32768)
	writer, err := host.NextWriter(websocket.BinaryMessage)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write(payload[:65536]); err != nil {
		t.Fatal(err)
	}
	viewer.SetReadDeadline(time.Now().Add(2 * time.Second))
	kind, reader, err := viewer.NextReader()
	if err != nil || kind != websocket.BinaryMessage {
		t.Fatal("blocked on full frame", err)
	}
	prefix := make([]byte, 4096)
	if _, err = io.ReadFull(reader, prefix); err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write(payload[65536:]); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(append(prefix, rest...), payload) {
		t.Fatal("corrupt relay", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	host.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err = host.ReadMessage()
	if err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatal("revocation did not close active session", err)
	}
}
