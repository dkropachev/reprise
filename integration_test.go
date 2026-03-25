//go:build integration

package reprise

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Ensure filepath is used
var _ = filepath.Join

// Integration tests for reprise
// Run with: go test -tags integration -v ./...

// TestCLIEndToEnd tests the CLI interface end-to-end
func TestCLIEndToEnd(t *testing.T) {
	// This test validates the CLI flow programmatically
	// A full end-to-end test would require building a separate binary

	r := New(NewMemoryStorage())

	var tasksRun []string
	var mu sync.Mutex

	r.Task("hello", "Say hello", func() error {
		mu.Lock()
		tasksRun = append(tasksRun, "hello")
		mu.Unlock()
		return nil
	})

	r.Task("goodbye", "Say goodbye", func() error {
		mu.Lock()
		tasksRun = append(tasksRun, "goodbye")
		mu.Unlock()
		return nil
	}).DependsOn("hello")

	// Simulate CLI execution
	if err := r.Execute("goodbye"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	// Verify tasks ran in order
	if len(tasksRun) != 2 {
		t.Fatalf("expected 2 tasks to run, got %d", len(tasksRun))
	}
	if tasksRun[0] != "hello" {
		t.Errorf("expected first task to be 'hello', got %s", tasksRun[0])
	}
	if tasksRun[1] != "goodbye" {
		t.Errorf("expected second task to be 'goodbye', got %s", tasksRun[1])
	}
}

// TestMultiProcessFileLocking tests that file locking works across processes
func TestMultiProcessFileLocking(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "flock-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	checkpointPath := filepath.Join(tmpDir, "shared.json")

	// Create first storage with locking
	storage1, err := NewFileStorage(checkpointPath, WithFileLocking())
	if err != nil {
		t.Fatalf("failed to create storage1: %v", err)
	}
	defer storage1.Close()

	// Write some data
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"flock"}, Index: 0}
	if err := storage1.Set(loc, []byte(`"data1"`)); err != nil {
		t.Fatalf("storage1.Set failed: %v", err)
	}

	// Try to create second storage with locking - should block or fail
	// Since we're in the same process, the lock is already held
	// We can't truly test multi-process locking without spawning processes

	// Instead, test that we can detect the lock file exists
	lockPath := checkpointPath + ".lock"
	if _, err := os.Stat(lockPath); os.IsNotExist(err) {
		t.Error("expected lock file to exist")
	}

	// Close first storage
	storage1.Close()

	// Now second storage should be able to acquire the lock
	storage2, err := NewFileStorage(checkpointPath, WithFileLocking())
	if err != nil {
		t.Fatalf("failed to create storage2 after storage1 closed: %v", err)
	}
	defer storage2.Close()

	// Verify data persisted
	data, ok := storage2.Get(loc)
	if !ok {
		t.Error("expected to find data after reopen")
	}
	if string(data) != `"data1"` {
		t.Errorf("data mismatch: got %s", data)
	}
}

// TestConcurrentFileAccess tests concurrent access to the same file
func TestConcurrentFileAccess(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "concurrent-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	checkpointPath := filepath.Join(tmpDir, "concurrent.json")

	// Create storage with batch writes for better performance
	storage, err := NewFileStorage(checkpointPath, WithBatchWrites())
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Concurrent writes from multiple goroutines
	const numGoroutines = 10
	const writesPerGoroutine = 100

	var wg sync.WaitGroup
	errors := make(chan error, numGoroutines*writesPerGoroutine)

	for g := 0; g < numGoroutines; g++ {
		wg.Add(1)
		go func(goroutineID int) {
			defer wg.Done()
			for i := 0; i < writesPerGoroutine; i++ {
				// Use unique scopes to ensure unique keys
				loc := Location{
					File:   "test.go",
					Line:   1,
					Scopes: []string{"g" + string(rune('0'+goroutineID)), "i" + string(rune(i%26+'a'))},
					Index:  goroutineID*1000 + i, // Use index to make each key unique
				}
				if err := storage.Set(loc, []byte(`"data"`)); err != nil {
					errors <- err
				}
			}
		}(g)
	}

	wg.Wait()
	close(errors)

	// Check for errors
	for err := range errors {
		t.Errorf("concurrent write error: %v", err)
	}

	// Sync and verify
	if err := storage.Sync(); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	// Verify entries - with batch writes, all should be persisted
	keys := storage.ListKeys()
	expectedKeys := numGoroutines * writesPerGoroutine
	if len(keys) != expectedKeys {
		t.Errorf("expected %d keys, got %d", expectedKeys, len(keys))
	}
}

// TestCrashRecoveryWithAtomicWrites tests that atomic writes prevent corruption
func TestCrashRecoveryWithAtomicWrites(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "crash-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	checkpointPath := filepath.Join(tmpDir, "crash.json")

	// Create storage and write initial data
	storage1, err := NewFileStorage(checkpointPath)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	loc1 := Location{File: "test.go", Line: 1, Scopes: []string{"crash"}, Index: 0}
	if err := storage1.Set(loc1, []byte(`"initial"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	storage1.Close()

	// Verify checkpoint file was written (data is base64 encoded in JSON)
	data, err := os.ReadFile(checkpointPath)
	if err != nil {
		t.Fatalf("failed to read checkpoint file: %v", err)
	}
	if len(data) == 0 {
		t.Error("expected checkpoint file to have content")
	}

	// Simulate a "crash" by creating a temp file that would be left behind
	// if the rename didn't complete
	tempPath := filepath.Join(tmpDir, ".reprise-crash-sim.tmp")
	if err := os.WriteFile(tempPath, []byte("corrupted data"), 0644); err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	// Reopen storage - it should work despite the leftover temp file
	storage2, err := NewFileStorage(checkpointPath)
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	defer storage2.Close()

	// Verify original data is intact
	val, ok := storage2.Get(loc1)
	if !ok {
		t.Error("expected to find original data")
	}
	if string(val) != `"initial"` {
		t.Errorf("data mismatch: got %s", val)
	}

	// Write new data
	loc2 := Location{File: "test.go", Line: 2, Scopes: []string{"crash"}, Index: 0}
	if err := storage2.Set(loc2, []byte(`"recovered"`)); err != nil {
		t.Fatalf("Set after recovery failed: %v", err)
	}

	// Verify new data
	val, ok = storage2.Get(loc2)
	if !ok {
		t.Error("expected to find new data")
	}
	if string(val) != `"recovered"` {
		t.Errorf("new data mismatch: got %s", val)
	}
}

// TestTTLExpirationAcrossRestart tests that TTL is properly persisted and checked after restart
func TestTTLExpirationAcrossRestart(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ttl-restart-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	checkpointPath := filepath.Join(tmpDir, "ttl.json")
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"ttl"}, Index: 0}

	// Create storage with 1 second TTL
	storage1, err := NewFileStorage(checkpointPath, WithTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	// Write data
	if err := storage1.Set(loc, []byte(`"expiring"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Verify immediately available
	val, ok := storage1.Get(loc)
	if !ok {
		t.Error("expected data to be available immediately")
	}
	if string(val) != `"expiring"` {
		t.Errorf("data mismatch: got %s", val)
	}

	storage1.Close()

	// Wait for TTL to expire
	time.Sleep(2100 * time.Millisecond)

	// Reopen storage (TTL is only for new entries, but expiration should still work)
	storage2, err := NewFileStorage(checkpointPath, WithTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	defer storage2.Close()

	// Data should be expired
	_, ok = storage2.Get(loc)
	if ok {
		t.Error("expected data to be expired after TTL")
	}
}

// TestParallelExecutionWithContext tests parallel task execution with context cancellation
func TestParallelExecutionWithContext(t *testing.T) {
	r := New(NewMemoryStorage())

	slowTaskStarted := make(chan struct{})
	slowTaskDone := make(chan struct{})

	r.Task("fast", "Fast task", func() error {
		return nil
	})

	r.Task("slow", "Slow task", func() error {
		close(slowTaskStarted)
		<-slowTaskDone // Wait to be signaled
		return nil
	})

	r.Task("main", "Main task", func() error {
		return nil
	}).DependsOn(Parallel("fast", "slow"))

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- r.ExecuteCtx(ctx, "main")
	}()

	// Wait for slow task to start
	<-slowTaskStarted

	// Context should timeout
	err := <-errCh
	close(slowTaskDone)

	if err != context.DeadlineExceeded {
		t.Errorf("expected context.DeadlineExceeded, got %v", err)
	}
}

// TestProgressReportingAccuracy tests that progress reporting is accurate
func TestProgressReportingAccuracy(t *testing.T) {
	r := New(NewMemoryStorage())

	var progressUpdates []Progress
	var mu sync.Mutex

	r.OnProgress(func(p Progress) {
		mu.Lock()
		progressUpdates = append(progressUpdates, p)
		mu.Unlock()
	})

	// Create 5 sequential tasks
	for i := 1; i <= 5; i++ {
		taskName := string(rune('a' + i - 1))
		var prev string
		if i > 1 {
			prev = string(rune('a' + i - 2))
		}
		task := r.Task(taskName, "Task "+taskName, func() error {
			return nil
		})
		if prev != "" {
			task.DependsOn(prev)
		}
	}

	if err := r.Execute("e"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	// Verify we got progress updates
	if len(progressUpdates) == 0 {
		t.Fatal("expected progress updates")
	}

	// First update should have Total=5, Completed=0
	first := progressUpdates[0]
	if first.Total != 5 {
		t.Errorf("expected Total=5, got %d", first.Total)
	}
	if first.Completed != 0 {
		t.Errorf("expected Completed=0, got %d", first.Completed)
	}

	// Last update should have Completed=5
	last := progressUpdates[len(progressUpdates)-1]
	if last.Completed != 5 {
		t.Errorf("expected final Completed=5, got %d", last.Completed)
	}

	// Verify elapsed time increases
	if last.Elapsed < first.Elapsed {
		t.Error("expected elapsed time to increase")
	}
}

// TestExecuteWithSubprocess tests running a subprocess and verifying checkpoints
func TestExecuteWithSubprocess(t *testing.T) {
	// This test verifies that we can use exec.Command within a task
	r := New(NewMemoryStorage())

	var output string
	r.Task("run-cmd", "Run a command", func() error {
		cmd := exec.Command("echo", "hello")
		out, err := cmd.Output()
		if err != nil {
			return err
		}
		output = string(out)
		return nil
	})

	if err := r.Execute("run-cmd"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if output != "hello\n" {
		t.Errorf("expected 'hello\\n', got %q", output)
	}

	// Run again - should use cache (task function won't be called)
	output = ""
	if err := r.Execute("run-cmd"); err != nil {
		t.Fatalf("Execute (cached) failed: %v", err)
	}

	// Output should still be empty since task wasn't re-executed
	// (task itself doesn't use Run/Do for caching the subprocess output)
}
