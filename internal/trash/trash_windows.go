//go:build windows

package trash

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// shFileOpStruct mirrors SHFILEOPSTRUCTW.
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete          = 0x0003
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
)

var procSHFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// moveToTrash sends abs to the Recycle Bin (FO_DELETE with FOF_ALLOWUNDO), silently.
func moveToTrash(abs string) error {
	if _, err := os.Lstat(abs); err != nil {
		return err
	}
	// pFrom is a list of paths terminated by an extra NUL.
	from, err := windows.UTF16FromString(abs)
	if err != nil {
		return err
	}
	from = append(from, 0)
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
	}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return fmt.Errorf("%w: SHFileOperation failed (0x%x)", ErrUnavailable, r)
	}
	if op.fAnyOperationsAborted != 0 {
		return fmt.Errorf("%w: operation aborted", ErrUnavailable)
	}
	if _, err := os.Lstat(abs); err == nil {
		return fmt.Errorf("%w: item still present", ErrUnavailable)
	}
	return nil
}
