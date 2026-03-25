//go:build !windows

package reprise

import (
	"fmt"
	"os"
	"syscall"
)

// acquireLock acquires an exclusive flock on a lock file (Unix implementation)
func (f *FileStorage) acquireLock() error {
	lockPath := f.path + ".lock"

	// Create or open the lock file
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return fmt.Errorf("failed to open lock file: %w", err)
	}

	// Try to acquire exclusive lock (blocking)
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return fmt.Errorf("failed to acquire file lock: %w", err)
	}

	f.lockFile = file
	return nil
}

// releaseLock releases the flock and closes the lock file (Unix implementation)
func (f *FileStorage) releaseLock() {
	if f.lockFile != nil {
		syscall.Flock(int(f.lockFile.Fd()), syscall.LOCK_UN)
		f.lockFile.Close()
		f.lockFile = nil
	}
}
