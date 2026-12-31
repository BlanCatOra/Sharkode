package main

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func runWakePolicy(ch <-chan string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	kernel := syscall.NewLazyDLL("kernel32.dll")
	set := kernel.NewProc("SetThreadExecutionState")
	const continuous = 0x80000000
	defer set.Call(continuous)
	mode := "system"
	timer := time.NewTicker(4 * time.Second)
	defer timer.Stop()
	for {
		select {
		case v, ok := <-ch:
			if !ok {
				return
			}
			mode = v
		case <-timer.C:
		}
		var power [12]byte
		ok, _, _ := kernel.NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&power[0])))
		flags := uintptr(continuous)
		_, leaseErr := currentLease()
		if (mode == "online" || leaseErr == nil && mode == "system") && ok != 0 && power[0] == 1 {
			flags |= 1
		} else if mode == "always" || (mode == "ac" && ok != 0 && power[0] == 1) {
			flags |= 3
		}
		set.Call(flags)
	}
}

var viewWake struct {
	sync.Mutex
	last time.Time
}

func wakeDisplayForView() {
	viewWake.Lock()
	defer viewWake.Unlock()
	now := time.Now()
	idle := now.Sub(viewWake.last)
	viewWake.last = now
	if idle > 3*time.Second {
		// A one-shot display request leaves the user's persistent power policy intact.
		syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState").Call(2)
	}
}

func lidAC() bool {
	var state [12]byte
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&state[0])))
	return ok != 0 && state[0] == 1
}
func lidPlan(id string, expected, next int) (int, string) {
	lib := windows.NewLazySystemDLL("powrprof.dll")
	var scheme *windows.GUID
	if rc, _, _ := lib.NewProc("PowerGetActiveScheme").Call(0, uintptr(unsafe.Pointer(&scheme))); rc != 0 || scheme == nil {
		return -1, ""
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(scheme)))
	active := scheme.String()
	if id == "" {
		id = active
	} else {
		target, e := windows.GUIDFromString(id)
		if e != nil || next == 0 && active != id {
			return -1, ""
		}
		scheme = &target
	}
	group, _ := windows.GUIDFromString("{4f971e89-eebd-4455-a8de-9e59040e7347}")
	lid, _ := windows.GUIDFromString("{5ca83367-6e45-459f-a27b-476b1d01c936}")
	read := func() int {
		var value uint32
		rc, _, _ := lib.NewProc("PowerReadACValueIndex").Call(0, uintptr(unsafe.Pointer(scheme)), uintptr(unsafe.Pointer(&group)), uintptr(unsafe.Pointer(&lid)), uintptr(unsafe.Pointer(&value)))
		if rc != 0 || value > 3 {
			return -1
		}
		return int(value)
	}
	old := read()
	if old < 0 || next < 0 || next == old || old != expected {
		return old, id
	}
	if next > 3 {
		return -1, id
	}
	set := func(value int) bool {
		rc, _, _ := lib.NewProc("PowerWriteACValueIndex").Call(0, uintptr(unsafe.Pointer(scheme)), uintptr(unsafe.Pointer(&group)), uintptr(unsafe.Pointer(&lid)), uintptr(value))
		if rc != 0 {
			return false
		}
		if active != id {
			return read() == value
		}
		rc, _, _ = lib.NewProc("PowerSetActiveScheme").Call(0, uintptr(unsafe.Pointer(scheme)))
		return rc == 0 && read() == value
	}
	if !set(next) {
		if read() == next {
			set(old)
		}
		return -1, id
	}
	return next, id
}
