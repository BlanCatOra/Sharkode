package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"golang.org/x/time/rate"
)

// Process-wide ciphertext budget. One reservation per active writer per
// bucket, no queued frames. Free writers wait outside the common bucket first.
type mediaBudget struct {
	all, free *rate.Limiter
}

func newMediaBudget(setting string) (*mediaBudget, error) {
	if setting == "" || setting == "0" {
		return nil, nil
	}
	kbps, err := strconv.Atoi(setting)
	if err != nil || kbps < 128 || kbps > 10000000 {
		return nil, fmt.Errorf("invalid SHARKODE_RELAY_KBPS (0 or 128..10000000)")
	}
	bytes := rate.Limit(kbps) * 125
	return &mediaBudget{rate.NewLimiter(bytes, 48<<10), rate.NewLimiter(bytes*5/8, 32<<10)}, nil
}

type mediaWriter struct {
	ctx    context.Context
	dst    io.Writer
	budget *mediaBudget
	tier   string
	renew  func()
}

func (w mediaWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		size := min(len(p), 2048)
		if w.tier != "pro" {
			if err := w.budget.free.WaitN(w.ctx, size); err != nil {
				return total, err
			}
		}
		if err := w.budget.all.WaitN(w.ctx, size); err != nil {
			return total, err
		}
		if w.renew != nil {
			w.renew()
		}
		n, err := w.dst.Write(p[:size])
		total += n
		if err != nil {
			return total, err
		}
		if n != size {
			return total, io.ErrShortWrite
		}
		p = p[size:]
	}
	return total, nil
}

type mediaResponse struct {
	http.ResponseWriter
	paced mediaWriter
}

func (w mediaResponse) Write(p []byte) (int, error) {
	w.Header().Set("Content-Length", strconv.Itoa(len(p)))
	return w.paced.Write(p)
}

func (g *gateway) replyWriter(w http.ResponseWriter, r *http.Request, tier string) http.ResponseWriter {
	if g.media == nil || r.Header.Get("X-Sharkode-Video") != "relay" || r.Header.Get("X-Sharkode-Picture") == "open" {
		return w
	}
	return mediaResponse{w, mediaWriter{ctx: r.Context(), dst: w, budget: g.media, tier: tier}}
}
