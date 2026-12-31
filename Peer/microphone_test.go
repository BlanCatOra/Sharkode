package peer

import (
	"bytes"
	"testing"
	"time"
)

func TestMicDirect(t *testing.T) {
	v, e := NewLink("", "")
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	h, e := NewLink("", "")
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if e = v.EnableVideoReceiver(); e != nil {
		t.Fatal(e)
	}
	o, e := v.Offer()
	if e != nil {
		t.Fatal(e)
	}
	a, e := h.Answer(o)
	if e != nil {
		t.Fatal(e)
	}
	if e = v.Accept(a); e != nil || !v.Ready(5000) {
		t.Fatal("connect", e)
	}
	if v.OpenMic() != nil || v.OpenInput() != nil {
		t.Fatal("open")
	}
	for i := 0; i < 200 && !(v.MicReady() && h.MicReady() && v.InputReady() && h.InputReady()); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if v.SendMic(make([]byte, 701)) == nil {
		t.Fatal("accepted oversized")
	}
	for i := 0; i < 50; i++ {
		b := bytes.Repeat([]byte{byte(i)}, 657)
		if v.SendMic(b) != nil {
			t.Fatal("send")
		}
		if v.SendInput([]byte("click")) != nil {
			t.Fatal("control")
		}
		if d, e := h.ReadMic(500); e != nil || !bytes.Equal(d, b) {
			t.Fatal("mic", i)
		}
		if d, e := h.ReadInput(500); e != nil || string(d) != "click" {
			t.Fatal("input", i)
		}
		if h.SendMic(b[:17]) != nil {
			t.Fatal("ack")
		}
		if d, e := v.ReadMic(500); e != nil || !bytes.Equal(d, b[:17]) {
			t.Fatal("ack read")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Simulate the initial UI stall when a remote speech session opens.
func TestPilotMicInitialBurst(t *testing.T) {
	v, _ := NewLink("", "")
	h, _ := NewLink("", "")
	defer v.Close()
	defer h.Close()
	o, e := v.Offer()
	if e != nil {
		t.Fatal(e)
	}
	a, e := h.Answer(o)
	if e != nil {
		t.Fatal(e)
	}
	if v.Accept(a) != nil || !v.Ready(5000) {
		t.Fatal("no peer")
	}
	if e := v.OpenVoiceMic(); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 150 && (!v.MicReady() || !h.MicReady()); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	for i := 0; i < 18; i++ {
		b := make([]byte, 661)
		b[0] = 28
		b[20] = byte(i)
		if e := v.SendMic(b); e != nil {
			t.Fatal(e)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for i := 0; i < 18; i++ {
		b, e := h.ReadMic(500)
		if e != nil || len(b) != 661 {
			t.Fatalf("frame %d missing", i)
		}
		if b[20] != byte(i) {
			t.Fatalf("expected frame %d, received %d", i, b[20])
		}
	}
}
