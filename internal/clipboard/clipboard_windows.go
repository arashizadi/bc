//go:build windows

package clipboard

import (
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procOpen         = user32.NewProc("OpenClipboard")
	procClose        = user32.NewProc("CloseClipboard")
	procEmpty        = user32.NewProc("EmptyClipboard")
	procSetData      = user32.NewProc("SetClipboardData")
	procGetData      = user32.NewProc("GetClipboardData")
	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	procGlobalFree   = kernel32.NewProc("GlobalFree")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

func open() error {
	// Another program may hold the clipboard for a moment; retry briefly.
	for i := 0; ; i++ {
		r, _, err := procOpen.Call(0)
		if r != 0 {
			return nil
		}
		if i == 25 {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pointerAt reinterprets an address returned by a Win32 call as a pointer.
func pointerAt(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func write(text string) error {
	runtime.LockOSThread() // the clipboard is opened for the calling thread
	defer runtime.UnlockOSThread()
	u16, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	if err := open(); err != nil {
		return err
	}
	defer procClose.Call()
	if r, _, err := procEmpty.Call(); r == 0 {
		return err
	}
	h, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(u16)*2))
	if h == 0 {
		return err
	}
	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return err
	}
	copy(unsafe.Slice((*uint16)(pointerAt(p)), len(u16)), u16)
	procGlobalUnlock.Call(h)
	if r, _, err := procSetData.Call(cfUnicodeText, h); r == 0 {
		procGlobalFree.Call(h)
		return err
	}
	return nil // the system owns the memory now
}

// read returns the clipboard's text (used by tests).
func read() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := open(); err != nil {
		return "", err
	}
	defer procClose.Call()
	h, _, err := procGetData.Call(cfUnicodeText)
	if h == 0 {
		return "", err
	}
	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		return "", err
	}
	defer procGlobalUnlock.Call(h)
	return windows.UTF16PtrToString((*uint16)(pointerAt(p))), nil
}
