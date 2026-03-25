package reprise

import (
	"fmt"
	"iter"
	"os"
	"sync"
)

// defaultInstance is the package-level Reprise instance, lazily initialized
var (
	defaultInstance *Reprise
	defaultInitErr  error
	defaultOnce     sync.Once
	defaultMu       sync.RWMutex
	configured      bool // true if Configure() has been called
)

// getDefault returns the default instance, initializing it if necessary.
// This lazy initialization avoids panics during package init if the
// checkpoint file is corrupted.
// If initialization fails, getDefault will panic with the original error.
func getDefault() *Reprise {
	// sync.Once guarantees initialization happens at most once.
	defaultOnce.Do(func() {
		// Capture panics during initialization so we can re-panic on subsequent calls
		func() {
			defer func() {
				if r := recover(); r != nil {
					if err, ok := r.(error); ok {
						defaultInitErr = err
					} else {
						defaultInitErr = fmt.Errorf("initialization panic: %v", r)
					}
				}
			}()
			// Initialize under lock in case Configure() is called concurrently
			defaultMu.Lock()
			defer defaultMu.Unlock()
			// If Configure() was already called, don't overwrite
			if defaultInstance != nil {
				return
			}
			defaultInstance = Default()
		}()
	})

	// Read under lock to synchronize with Configure()
	defaultMu.RLock()
	err := defaultInitErr
	r := defaultInstance
	defaultMu.RUnlock()

	if err != nil {
		panic(fmt.Sprintf("reprise: default instance initialization failed: %v", err))
	}
	if r == nil {
		panic("reprise: default instance has been closed")
	}
	return r
}

// Configure changes the default instance's storage.
// Panics if storage is nil or if called after the default instance has been used.
// This must be called during initialization before any tasks are executed.
func Configure(storage Storage) {
	if storage == nil {
		panic("reprise: Configure called with nil storage")
	}

	defaultMu.Lock()
	// Panic if getDefault() was already called - the sync.Once has already run
	// and operations may have started using the old instance
	if defaultInstance != nil && !configured {
		defaultMu.Unlock()
		panic("reprise: Configure called after default instance was already initialized via getDefault()")
	}

	var oldStorage Storage
	if defaultInstance != nil {
		oldStorage = defaultInstance.storage
	}
	defaultInstance = New(storage)
	configured = true
	defaultMu.Unlock()

	// Close old storage outside lock to avoid blocking
	if oldStorage != nil {
		if err := oldStorage.Close(); err != nil {
			_, _ = os.Stderr.WriteString("reprise: warning: failed to close old storage: " + err.Error() + "\n")
		}
	}
}

// GetDefault returns the default Reprise instance.
// Thread-safe: uses sync.Once for initialization.
func GetDefault() *Reprise {
	return getDefault()
}

// Close releases resources held by the default instance.
// This should be called during application shutdown.
func Close() error {
	defaultMu.Lock()
	instance := defaultInstance
	defaultInstance = nil // Prevent double-close
	defaultMu.Unlock()

	// Perform I/O outside the lock
	if instance != nil {
		return instance.Close()
	}
	return nil
}

// Task registers a task on the default instance
func Task(name, description string, fn func() error) *TaskDef {
	return getDefault().Task(name, description, fn)
}

// Run executes fn with checkpointing on the default instance
func Run(fn func() error) error {
	return getDefault().Run(fn)
}

// Do executes fn and caches the result on the default instance
func Do[T any](fn func() (T, error)) (T, error) {
	return DoWith(getDefault(), fn)
}

// Reset clears all checkpoints on the default instance
func Reset() error {
	return getDefault().Reset()
}

// V creates a scoped iterator for inline string values on the default instance
func V(vals ...string) iter.Seq[string] {
	return getDefault().V(vals...)
}

// SetVerbose enables or disables verbose output on the default instance
func SetVerbose(v bool) {
	getDefault().SetVerbose(v)
}
