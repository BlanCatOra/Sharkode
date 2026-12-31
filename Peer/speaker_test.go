package peer

import (
	"bytes"
	"testing"
	"time"
)

func TestOutputLeaseAndPackets(t *testing.T) {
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
	offer, e := v.Offer()
	if e != nil {
		t.Fatal(e)
	}
	answer, e := h.Answer(offer)
	if e != nil {
		t.Fatal(e)
	}
	if e = v.Accept(answer); e != nil || !v.Ready(5000) {
		t.Fatal("not connected", e)
	}
	if e = v.OpenSpeaker(); e != nil {
		t.Fatal(e)
	}
	wait := func(check func() bool) {
		t.Helper()
		for i := 0; i < 150; i++ {
			if check() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out")
	}
	wait(func() bool { return v.RequestSpeaker(1, true) })
	time.Sleep(60 * time.Millisecond)
	if h.SpeakerRequest() != 0 || h.SendSpeaker(1, []byte{1}) {
		t.Fatal("output before media grant")
	}
	h.SetSpeakerAllowed(true)
	wait(func() bool { v.RequestSpeaker(1, true); return h.SpeakerRequest() == 1 })
	pcm := bytes.Repeat([]byte{0x77, 0xa9}, 480)
	if h.SendSpeaker(1, append(pcm, 0, 0)) || h.SendSpeaker(1, []byte{1, 2, 3}) || h.SendSpeaker(4, pcm) {
		t.Fatal("invalid packet")
	}
	if !h.SendSpeaker(1, pcm) {
		t.Fatal("send")
	}
	b, e := v.ReadSpeaker(1, 600)
	if e != nil || !bytes.Equal(b, pcm) {
		t.Fatal("PCM mismatch", e)
	}
	h.SendSpeaker(1, pcm)
	wait(func() bool { v.RequestSpeaker(1, false); return h.SpeakerRequest() == 0 })
	wait(func() bool { v.RequestSpeaker(2, true); return h.SpeakerRequest() == 2 })
	v.RequestSpeaker(1, false)
	h.SendSpeaker(2, []byte{1})
	b, e = v.ReadSpeaker(2, 500)
	if e != nil || !bytes.Equal(b, []byte{1}) {
		t.Fatal("stale output", e)
	}
	h.SetSpeakerAllowed(false)
	if h.SpeakerRequest() != 0 || h.SendSpeaker(2, pcm) {
		t.Fatal("unparked audio")
	}
	h.SetSpeakerAllowed(true)
	h.speaker.command(3, 1, time.Now().Add(-speakerTTL))
	if h.SpeakerRequest() != 0 || h.SendSpeaker(3, pcm) {
		t.Fatal("expired")
	}
}
