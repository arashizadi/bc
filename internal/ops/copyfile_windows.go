//go:build windows

package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CopyFile2 (Windows 8+) copies a file the way Explorer does: alternate data streams
// (including Zone.Identifier, the Mark-of-the-Web that drives SmartScreen and Office
// Protected View), attributes (hidden, read-only, system) and timestamps are kept, and a
// copy within one SMB server is done by the server (no data crosses the network).

var (
	procCopyFile2 = windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFile2")
	// One callback serves every copy (Windows callbacks are a limited resource); the
	// context value selects the copy it belongs to.
	copyFile2Callback = windows.NewCallback(copyFile2Progress)
	copyStates        sync.Map // uintptr -> *copyState
	copySeq           atomic.Uintptr
)

// copyFile2ExtendedParameters mirrors COPYFILE2_EXTENDED_PARAMETERS.
type copyFile2ExtendedParameters struct {
	Size            uint32
	CopyFlags       uint32
	Cancel          *int32
	ProgressRoutine uintptr
	CallbackContext uintptr
}

// copyFile2ChunkFinished mirrors the COPYFILE2_MESSAGE header and its ChunkFinished member
// (64-bit layout).
type copyFile2ChunkFinished struct {
	Type                   uint32
	_                      uint32
	StreamNumber           uint32
	Flags                  uint32
	SourceFile             uintptr
	DestinationFile        uintptr
	ChunkNumber            uint64
	ChunkSize              uint64
	StreamSize             uint64
	StreamBytesTransferred uint64
	TotalFileSize          uint64
	TotalBytesTransferred  uint64
}

const (
	copyFile2MessageChunkFinished = 2
	copyFile2ProgressContinue     = 0
	copyFile2ProgressCancel       = 1
	copyFileFailIfExists          = 0x00000001
	errorRequestAborted           = 1235
)

type copyState struct {
	r      *runner
	done   int64 // bytes already reported for this file
	cancel error
}

func copyFile2Progress(msg *copyFile2ChunkFinished, ctx uintptr) uintptr {
	v, ok := copyStates.Load(ctx)
	if !ok {
		return copyFile2ProgressContinue
	}
	st := v.(*copyState)
	if msg.Type == copyFile2MessageChunkFinished && unsafe.Sizeof(uintptr(0)) == 8 {
		if total := int64(msg.TotalBytesTransferred); total > st.done {
			st.r.addBytes(total - st.done)
			st.done = total
		}
	}
	// Pausing blocks here, which pauses the copy; cancel aborts it.
	if err := st.r.checkpoint(); err != nil {
		st.cancel = err
		return copyFile2ProgressCancel
	}
	return copyFile2ProgressContinue
}

// platformCopy copies src to the new file dst with CopyFile2. handled is false when the
// API is unavailable or refuses the item, and the portable copy should run instead.
func (r *runner) platformCopy(src, dst string, info os.FileInfo) (handled bool, err error) {
	if unsafe.Sizeof(uintptr(0)) != 8 || procCopyFile2.Find() != nil {
		return false, nil
	}
	s16, err := windows.UTF16PtrFromString(longPath(src))
	if err != nil {
		return false, nil
	}
	d16, err := windows.UTF16PtrFromString(longPath(dst))
	if err != nil {
		return false, nil
	}
	id := copySeq.Add(1)
	st := &copyState{r: r}
	copyStates.Store(id, st)
	defer copyStates.Delete(id)
	params := copyFile2ExtendedParameters{
		CopyFlags:       copyFileFailIfExists,
		ProgressRoutine: copyFile2Callback,
		CallbackContext: id,
	}
	params.Size = uint32(unsafe.Sizeof(params))
	hr, _, _ := procCopyFile2.Call(uintptr(unsafe.Pointer(s16)), uintptr(unsafe.Pointer(d16)), uintptr(unsafe.Pointer(&params)))
	if hr != 0 {
		code := syscall.Errno(hr & 0xFFFF)
		if code == windows.ERROR_FILE_EXISTS || code == windows.ERROR_ALREADY_EXISTS {
			return true, fmt.Errorf("copy %s to %s: %w", src, dst, code) // not ours to remove
		}
		if st.cancel != nil || code == errorRequestAborted {
			_ = os.Remove(dst)
			return true, ErrCanceled
		}
		switch {
		case errors.Is(code, windows.ERROR_NOT_SUPPORTED), errors.Is(code, windows.ERROR_INVALID_PARAMETER),
			errors.Is(code, windows.ERROR_INVALID_FUNCTION), errors.Is(code, windows.ERROR_CALL_NOT_IMPLEMENTED):
			_ = os.Remove(dst)
			return false, nil // e.g. a virtual file system: use the portable copy
		}
		_ = os.Remove(dst)
		return true, fmt.Errorf("copy %s to %s: %w", src, dst, code)
	}
	if rest := info.Size() - st.done; rest > 0 {
		r.addBytes(rest) // files too small to report a chunk
	}
	if r.syncWrites {
		if err := syncFile(dst); err != nil {
			return true, fmt.Errorf("flush %s: %w", dst, err)
		}
	}
	return true, nil
}

// longPath adds the \\?\ prefix to long absolute paths so the API accepts them.
func longPath(p string) string {
	if len(p) < 248 || !filepath.IsAbs(p) || strings.HasPrefix(p, `\\?\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

// syncDir is a no-op on Windows: folders cannot be flushed, and NTFS journals their
// entries itself.
func syncDir(string) {}
