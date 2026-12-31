package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestLidDuration(t *testing.T) {
	for n := -1; n <= 481; n++ {
		want := n == 30 || n == 60 || n == 120 || n == 240 || n == 480
		if lidDuration(n) != want {
			t.Fatal(n)
		}
	}
}

func TestLidRecord(t *testing.T) {
	d := t.TempDir()
	for _, key := range []string{"HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(key, d)
	}
	if _, err := currentLease(); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, old := range []int{0, 1, 2, 3, 4} {
		l := lidLease{"test-plan", old, time.Now().Add(time.Hour)}
		b, _ := json.Marshal(l)
		if err := writeLocalSetting(lidFile(), string(b)); err != nil {
			t.Fatal(err)
		}
		got, err := currentLease()
		if old == 0 || old == 4 {
			if err == nil {
				t.Fatal("invalid restore value")
			}
			continue
		}
		if err != nil || got.Original != old || got.Scheme != l.Scheme || !got.Until.Equal(l.Until) {
			t.Fatal(got, err)
		}
	}
}
