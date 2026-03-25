//go:build windows

package reprise

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var (
	modkernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modkernel32.NewProc("LockFileEx")
	procUnlockFileEx = modkernel32.NewProc("UnlockFileEx")
)

const (
	// LOCKFILE_EXCLUSIVE_LOCK - request an exclusive lock
	lockfileExclusiveLock = 0x00000002
)

// acquireLock acquires an exclusive lock on a lock file (Windows implementation)
func (f *FileStorage) acquireLock() error {
	lockPath := f.path + ".lock"

	// Create or open the lock file
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return fmt.Errorf("failed to open lock file: %w", err)
	}

	// Try to acquire exclusive lock (blocking)
	handle := syscall.Handle(file.Fd())
	var overlapped syscall.Overlapped

	r1, _, err := procLockFileEx.Call(
		uintptr(handle),
		uintptr(lockfileExclusiveLock),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if r1 == 0 {
		file.Close()
		return fmt.Errorf("failed to acquire file lock: %w", err)
	}

	f.lockFile = file
	return nil
}

// releaseLock releases the lock and closes the lock file (Windows implementation)
func (f *FileStorage) releaseLock() {
	if f.lockFile != nil {
		handle := syscall.Handle(f.lockFile.Fd())
		var overlapped syscall.Overlapped

		procUnlockFileEx.Call(
			uintptr(handle),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&overlapped)),
		)
		f.lockFile.Close()
		f.lockFile = nil
	}
}
