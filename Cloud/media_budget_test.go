package main

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestSharedMedia(t *testing.T) {
	for _, tier := range []string{"free", "pro"} {
		t.Run(tier, func(t *testing.T) {
			b, err := newMediaBudget("1600")
			if err != nil {
				t.Fatal(err)
			}
			g := gateway{media: b}
			payload := bytes.Repeat([]byte("opaque42"), 3072)
			var wg sync.WaitGroup
			start := time.Now()
			for i := 0; i < 7; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					rec := httptest.NewRecorder()
					var w io.Writer = mediaWriter{ctx: context.Background(), dst: rec, budget: b, tier: tier}
					if i%2 == 0 {
						req := httptest.NewRequest("POST", "/call", nil)
						req.Header.Set("X-Sharkode-Video", "relay")
						req.Header.Set("X-Sharkode-Picture", "still")
						w = g.replyWriter(rec, req, tier)
					}
					if n, e := w.Write(payload); e != nil || n != len(payload) || !bytes.Equal(rec.Body.Bytes(), payload) {
						t.Error("corrupt", n, e)
					}
				}()
			}
			wg.Wait()
			elapsed := time.Since(start)
			limiter := b.all
			if tier == "free" {
				limiter = b.free
			}
			floor := float64(len(payload)*7-limiter.Burst()) / float64(limiter.Limit())
			t.Logf("7 streams, %d bytes: elapsed %v, floor %.3fs", len(payload)*7, elapsed, floor)
			if elapsed.Seconds() < floor-0.002 || elapsed > 3*time.Second {
				t.Fatal(elapsed)
			}
		})
	}
}
func TestMediaCancellationAndControl(t *testing.T) {
	b, _ := newMediaBudget("128")
	g := gateway{media: b}
	b.free.AllowN(time.Now(), b.free.Burst())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := (mediaWriter{ctx: ctx, dst: io.Discard, budget: b, tier: "free"}).Write(make([]byte, 8192))
		done <- err
	}()
	for _, test := range [][2]string{{"", ""}, {"direct", "pull"}, {"relay", "open"}} {
		req := httptest.NewRequest("POST", "/call", nil)
		req.Header.Set("X-Sharkode-Video", test[0])
		req.Header.Set("X-Sharkode-Picture", test[1])
		rec := httptest.NewRecorder()
		if g.replyWriter(rec, req, "free") != rec {
			t.Fatal("paced control", test)
		}
	}
	if _, err := (mediaWriter{ctx: ctx, dst: io.Discard, budget: b, tier: "pro"}).Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("wrote cancelled frame")
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("stuck waiting")
	}
	for _, opt := range []string{"", "0"} {
		if v, e := newMediaBudget(opt); v != nil || e != nil {
			t.Fatal(opt)
		}
	}
	if _, e := newMediaBudget("-1"); e == nil {
		t.Fatal("invalid budget")
	}
}
