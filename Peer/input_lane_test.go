package peer

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

type fakeInput struct {
	sent int
	acks []string
	at   time.Time
}

func (p *fakeInput) InputReady() bool       { return true }
func (p *fakeInput) SendInput([]byte) error { p.sent++; return nil }
func (p *fakeInput) readTimedInput(int) (inputPacket, error) {
	if len(p.acks) == 0 {
		return inputPacket{}, errors.New("premature wait")
	}
	a := p.acks[0]
	p.acks = p.acks[1:]
	return inputPacket{[]byte(a), p.at}, nil
}
func TestBoundedGestures(t *testing.T) {
	p := &fakeInput{at: time.Now()}
	lane := inputLane{link: p}
	send := func(i int, gesture string) any {
		v, e := lane.send([]byte(fmt.Sprintf(`{"id":"%d","frame":"f","gesture":{%s}}`, i, gesture)))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	send(1, `"scrollPixels":{}`)
	send(2, `"padRelative":{"_0":"wheel"}`)
	send(3, `"padRelative":{"_0":"dragMove"}`)
	if p.sent != 3 || len(lane.pending) != 3 {
		t.Fatal(lane)
	}
	p.acks = []string{`{"id":"1"}`, `{"id":"2"}`, `{"id":"3"}`, `{"id":"4"}`, `{"id":"6","reason":"blocked"}`}
	send(4, `"scrollPixels":{}`)
	send(5, `"padRelative":{"_0":"move"}`)
	if len(lane.pending) != 3 || len(p.acks) != 4 {
		t.Fatal(lane)
	}
	if send(6, `"click":{}`).(map[string]string)["reason"] != "blocked" || len(lane.pending) != 0 {
		t.Fatal(lane)
	}
	p.acks = []string{`{"id":"99"}`}
	if _, err := lane.send([]byte(`{"id":"7","gesture":{"manualKey":{}}}`)); err == nil {
		t.Fatal("wrong ack accepted")
	}
}

func TestContinuousWindow(t *testing.T) {
	p := &fakeInput{at: time.Now()}
	l := inputLane{link: p}
	for i, ms := range []int{250, 250, 250, 30, 155, 155, 155, 500} {
		id := fmt.Sprint(i)
		l.pending = append(l.pending, receipt{id, "f", p.at.Add(-time.Duration(ms) * time.Millisecond), true})
		p.acks = append(p.acks, fmt.Sprintf(`{"id":"%s"}`, id))
		if _, _, err := l.confirm(); err != nil {
			t.Fatal(err)
		}
		if l.limit() != []int{3, 3, 8, 3, 3, 3, 5, 3}[i] {
			t.Fatal(ms, l.limit())
		}
	}
}

// Receipts arrive in order after a fixed synthetic propagation delay.
// A click must drain every prior delta, then await its own receipt.
type delayedInput struct {
	packets    []inputPacket
	sent, peak int
}

func (*delayedInput) InputReady() bool { return true }
func (d *delayedInput) SendInput(_ []byte) error {
	d.sent++
	d.packets = append(d.packets, inputPacket{[]byte(fmt.Sprintf(`{"id":"%d"}`, d.sent)), time.Now().Add(250 * time.Millisecond)})
	d.peak = max(d.peak, len(d.packets))
	return nil
}
func (d *delayedInput) readTimedInput(int) (inputPacket, error) {
	if len(d.packets) == 0 {
		return inputPacket{}, errors.New("read without pending ack")
	}
	p := d.packets[0]
	d.packets = d.packets[1:]
	time.Sleep(time.Until(p.at))
	return p, nil
}
func TestDelayedScrollThenClick(t *testing.T) {
	p := new(delayedInput)
	l := inputLane{link: p}
	start := time.Now()
	for i := 1; i <= 32; i++ {
		if _, err := l.send([]byte(fmt.Sprintf(`{"id":"%d","frame":"f","gesture":{"scrollPixels":{}}}`, i))); err != nil {
			t.Fatal(err)
		}
		if len(l.pending) > 8 {
			t.Fatal("unbounded pending deltas")
		}
	}
	if p.peak != 8 {
		t.Fatal(p.peak)
	}
	if _, err := l.send([]byte(`{"id":"33","frame":"f","gesture":{"click":{}}}`)); err != nil {
		t.Fatal(err)
	}
	if p.sent != 33 || len(l.pending) != 0 || len(p.packets) != 0 {
		t.Fatal("missing, repeated or unconfirmed input")
	}
	t.Log("32 deltas and click including last receipt", time.Since(start))
}
