package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type lidLease struct {
	Scheme   string
	Original int
	Until    time.Time
}

var lidMu sync.Mutex

func lidFile() string {
	f, e := languageFile()
	if e != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(f), "lid-timer.json")
}
func currentLease() (lidLease, error) {
	var l lidLease
	data, e := os.ReadFile(lidFile())
	if e != nil {
		return l, e
	}
	e = json.Unmarshal(data, &l)
	if e != nil || l.Scheme == "" || l.Original < 1 || l.Original > 3 {
		return lidLease{}, os.ErrInvalid
	}
	return l, nil
}
func lidDuration(n int) bool { return n == 30 || n == 60 || n == 120 || n == 240 || n == 480 }
func beginLid(n int) bool {
	lidMu.Lock()
	defer lidMu.Unlock()
	if !lidDuration(n) || !lidAC() {
		return false
	}
	if _, e := currentLease(); !os.IsNotExist(e) {
		return false
	}
	original, id := lidPlan("", -1, -1)
	if original < 1 || original > 3 || id == "" {
		return false
	}
	b, _ := json.Marshal(lidLease{id, original, time.Now().Add(time.Duration(n) * time.Minute)})
	if writeLocalSetting(lidFile(), string(b)) != nil {
		return false
	}
	v, _ := lidPlan(id, original, 0)
	if v != 0 {
		restoreLidLocked(true)
		return false
	}
	return true
}
func restoreLidLocked(force bool) bool {
	l, e := currentLease()
	if e != nil {
		return os.IsNotExist(e)
	}
	if !force && time.Now().Before(l.Until) && lidAC() {
		v, id := lidPlan("", -1, -1)
		if id == l.Scheme && v == 0 {
			return true
		}
	}
	// Compare before writing. Never reactivate a plan the user switched away from.
	v, _ := lidPlan(l.Scheme, 0, l.Original)
	if v <= 0 {
		return false
	}
	return os.Remove(lidFile()) == nil
}
func restoreLid(force bool) bool { lidMu.Lock(); defer lidMu.Unlock(); return restoreLidLocked(force) }
func monitorLid(changed func()) {
	restoreLid(true)
	go func() {
		for {
			time.Sleep(5 * time.Second)
			lidMu.Lock()
			_, e := currentLease()
			ok := e == nil && restoreLidLocked(false)
			_, after := currentLease()
			lidMu.Unlock()
			if ok && os.IsNotExist(after) {
				changed()
			}
		}
	}()
}
