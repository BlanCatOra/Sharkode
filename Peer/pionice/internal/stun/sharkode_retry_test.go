package stun

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSharkodeLoss(t *testing.T) {
	for _, tc := range []struct {
		fast        bool
		ms, success int
	}{{true, 1200, 4}, {true, 2100, 5}, {false, 1200, 0}} {
		t.Run(time.Duration(tc.ms*int(time.Millisecond)).String(), func(t *testing.T) {
			t.Parallel()
			tx, err := NewXORMappedAddrTransaction()
			if err != nil {
				t.Fatal(err)
			}
			tx.ShortRetry = tc.fast
			calls := 0
			success := errors.New("test response")
			_, err = tx.Get(context.Background(), time.Duration(tc.ms)*time.Millisecond, func(context.Context, []byte) error {
				calls++
				if calls == tc.success {
					tx.complete(nil, success)
				}
				return nil
			})
			if tc.success > 0 && (calls != tc.success || !errors.Is(err, success)) || tc.success == 0 && calls != 2 {
				t.Fatal(calls, err)
			}
		})
	}
}
