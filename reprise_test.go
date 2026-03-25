package reprise

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"
)

func TestRunCachesResult(t *testing.T) {
	r := New(NewMemoryStorage())
	r.SetVerbose(false)

	callCount := 0
	run := func() error {
		callCount++
		return nil
	}

	// Use scopes to enable caching - this is the proper usage pattern
	// First iteration executes, second uses cache
	for range r.V("test") {
		if err := r.Run(run); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}

	// Second iteration with same scope should be cached
	for range r.V("test") {
		if err := r.Run(run); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1 (cached), got %d", callCount)
	}
}

func TestDoCachesResult(t *testing.T) {
	r := New(NewMemoryStorage())

	callCount := 0
	compute := func() (string, error) {
		callCount++
		return "hello", nil
	}

	// Use scopes to enable caching - this is the proper usage pattern
	var result string
	var err error
	for range r.V("compute") {
		result, err = DoWith(r, compute)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if result != "hello" {
		t.Fatalf("expected 'hello', got %q", result)
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}

	// Second call with same scope should return cached result
	for range r.V("compute") {
		result, err = DoWith(r, compute)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if result != "hello" {
		t.Fatalf("expected 'hello', got %q", result)
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1 (cached), got %d", callCount)
	}
}

func TestRunErrorNotCached(t *testing.T) {
	r := New(NewMemoryStorage())

	callCount := 0
	fail := func() error {
		callCount++
		return errors.New("failed")
	}

	// First call should fail
	if err := r.Run(fail); err == nil {
		t.Fatal("expected error")
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}

	// Second call should execute again (not cached on error)
	if err := r.Run(fail); err == nil {
		t.Fatal("expected error")
	}
	if callCount != 2 {
		t.Fatalf("expected callCount=2, got %d", callCount)
	}
}

func TestLoopScoping(t *testing.T) {
	r := New(NewMemoryStorage())

	results := make(map[string]int)
	for v := range r.V("a", "b", "c") {
		results[v] = 0
		err := r.Run(func() error {
			results[v]++
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// Each should have been called once
	for k, v := range results {
		if v != 1 {
			t.Fatalf("expected results[%q]=1, got %d", k, v)
		}
	}

	// Run again - should all be cached
	for v := range r.V("a", "b", "c") {
		err := r.Run(func() error {
			results[v]++
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// Should still be 1 (cached)
	for k, v := range results {
		if v != 1 {
			t.Fatalf("expected results[%q]=1 (cached), got %d", k, v)
		}
	}
}

func TestNestedScoping(t *testing.T) {
	r := New(NewMemoryStorage())

	callCount := 0
	for env := range r.V("dev", "prod") {
		for svc := range r.V("api", "worker") {
			_ = env
			_ = svc
			err := r.Run(func() error {
				callCount++
				return nil
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
	}

	// 2 envs * 2 services = 4 calls
	if callCount != 4 {
		t.Fatalf("expected callCount=4, got %d", callCount)
	}

	// Run again - should all be cached
	for env := range r.V("dev", "prod") {
		for svc := range r.V("api", "worker") {
			_ = env
			_ = svc
			err := r.Run(func() error {
				callCount++
				return nil
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
	}

	// Should still be 4 (cached)
	if callCount != 4 {
		t.Fatalf("expected callCount=4 (cached), got %d", callCount)
	}
}

func TestTaskDependencies(t *testing.T) {
	r := New(NewMemoryStorage())

	order := []string{}

	r.Task("a", "task a", func() error {
		order = append(order, "a")
		return nil
	})

	r.Task("b", "task b", func() error {
		order = append(order, "b")
		return nil
	}).DependsOn("a")

	r.Task("c", "task c", func() error {
		order = append(order, "c")
		return nil
	}).DependsOn("b")

	if err := r.Execute("c"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"a", "b", "c"}
	if len(order) != len(expected) {
		t.Fatalf("expected order %v, got %v", expected, order)
	}
	for i, v := range expected {
		if order[i] != v {
			t.Fatalf("expected order[%d]=%q, got %q", i, v, order[i])
		}
	}
}

func TestCircularDependency(t *testing.T) {
	r := New(NewMemoryStorage())

	r.Task("a", "task a", func() error { return nil }).DependsOn("b")
	r.Task("b", "task b", func() error { return nil }).DependsOn("a")

	err := r.Execute("a")
	if err == nil {
		t.Fatal("expected circular dependency error")
	}
}

func TestReset(t *testing.T) {
	r := New(NewMemoryStorage())

	callCount := 0
	run := func() error {
		callCount++
		return nil
	}

	// Use scopes to enable caching
	for range r.V("test") {
		r.Run(run)
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}

	// Should be cached
	for range r.V("test") {
		r.Run(run)
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}

	// Reset clears the cache
	r.Reset()

	// Should execute again after reset
	for range r.V("test") {
		r.Run(run)
	}
	if callCount != 2 {
		t.Fatalf("expected callCount=2, got %d", callCount)
	}
}

func TestTaskScoping(t *testing.T) {
	r := New(NewMemoryStorage())

	buildCalls := 0
	testCalls := 0

	r.Task("build", "build task", func() error {
		return r.Run(func() error {
			buildCalls++
			return nil
		})
	})

	r.Task("test", "test task", func() error {
		return r.Run(func() error {
			testCalls++
			return nil
		})
	}).DependsOn("build")

	// Execute test (runs build first)
	if err := r.Execute("test"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if buildCalls != 1 {
		t.Fatalf("expected buildCalls=1, got %d", buildCalls)
	}
	if testCalls != 1 {
		t.Fatalf("expected testCalls=1, got %d", testCalls)
	}

	// Execute again - should be cached
	if err := r.Execute("test"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if buildCalls != 1 {
		t.Fatalf("expected buildCalls=1 (cached), got %d", buildCalls)
	}
	if testCalls != 1 {
		t.Fatalf("expected testCalls=1 (cached), got %d", testCalls)
	}
}

func TestIteratorEarlyBreakCleansUpScope(t *testing.T) {
	r := New(NewMemoryStorage())

	// Break early from iterator
	for v := range r.V("a", "b", "c") {
		_ = v
		break
	}

	// Subsequent operations should work correctly - scope stack should be empty
	// If scope cleanup failed, this would produce wrong cache keys
	callCount := 0
	for range r.V("test") {
		err := r.Run(func() error {
			callCount++
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}

	// Running again with same scope should be cached
	for range r.V("test") {
		err := r.Run(func() error {
			callCount++
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1 (cached), got %d", callCount)
	}
}

func TestNestedIteratorEarlyBreak(t *testing.T) {
	r := New(NewMemoryStorage())

	// Break from nested iterator
	for env := range r.V("dev", "prod") {
		for svc := range r.V("api", "worker") {
			_ = env
			_ = svc
			break // Break inner loop
		}
		break // Break outer loop
	}

	// Subsequent operations should work correctly
	callCount := 0
	for range r.V("after-break") {
		err := r.Run(func() error {
			callCount++
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if callCount != 1 {
		t.Fatalf("expected callCount=1, got %d", callCount)
	}
}

func TestResetWaitsForInProgress(t *testing.T) {
	r := New(NewMemoryStorage())

	started := make(chan struct{})
	canFinish := make(chan struct{})

	// Start a goroutine that will be in-progress during Reset
	go func() {
		for range r.V("blocking") {
			_ = r.Run(func() error {
				close(started)
				<-canFinish // Wait until told to finish
				return nil
			})
		}
	}()

	// Wait for the operation to start
	<-started

	// Reset should block until the operation completes
	done := make(chan struct{})
	go func() {
		r.Reset()
		close(done)
	}()

	// Give Reset a moment to start waiting
	select {
	case <-done:
		t.Fatal("Reset returned before in-progress operation completed")
	default:
		// Good - Reset is waiting
	}

	// Allow the operation to complete
	close(canFinish)

	// Now Reset should complete
	<-done
}

func TestConcurrentAccessSafety(t *testing.T) {
	// This test verifies that concurrent Do/Run operations are safe when NOT using
	// scoped iterators concurrently. Each goroutine uses its own Reprise instance
	// to avoid the documented limitation of shared scope stacks.
	//
	// Note: Scoped operations (V, Items, Keys, etc.) are NOT safe for concurrent use
	// from multiple goroutines on the same Reprise instance.

	storage := NewMemoryStorage()

	var wg sync.WaitGroup
	errors := make(chan error, 100)

	// Run multiple goroutines, each with its own Reprise instance sharing storage
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// Each goroutine gets its own instance to avoid scope stack conflicts
			r := New(storage)
			for v := range r.V("item-" + string(rune('a'+id))) {
				_ = v
				if err := r.Run(func() error { return nil }); err != nil {
					errors <- err
				}
			}
		}(i)
	}

	wg.Wait()
	close(errors)

	for err := range errors {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestEscapeScopePreservesUniqueness(t *testing.T) {
	// Test that different scope names produce different keys
	testCases := []struct {
		scope1, scope2 string
		shouldDiffer   bool
	}{
		{"a", "b", true},
		{"a[b]", "a\\[b", true},    // Brackets vs escaped brackets
		{"a#1", "a\\#1", true},     // Hash vs escaped hash
		{"item]", "item\\]", true}, // Bracket vs escaped bracket
		{"a\\b", "a\\\\b", true},   // Backslash escaping
	}

	for _, tc := range testCases {
		loc1 := Location{File: "test.go", Line: 1, Scopes: []string{tc.scope1}, Index: 0}
		loc2 := Location{File: "test.go", Line: 1, Scopes: []string{tc.scope2}, Index: 0}

		key1 := defaultMakeKey(loc1)
		key2 := defaultMakeKey(loc2)

		if tc.shouldDiffer && key1 == key2 {
			t.Errorf("scopes %q and %q produced same key %q", tc.scope1, tc.scope2, key1)
		}
		if !tc.shouldDiffer && key1 != key2 {
			t.Errorf("scopes %q and %q produced different keys %q vs %q", tc.scope1, tc.scope2, key1, key2)
		}
	}
}

func TestMemoryStorageClosedBehavior(t *testing.T) {
	storage := NewMemoryStorage()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"test"}, Index: 0}

	// Operations should work before close
	if err := storage.Set(loc, []byte("data")); err != nil {
		t.Fatalf("Set failed before close: %v", err)
	}
	if _, ok := storage.Get(loc); !ok {
		t.Fatal("Get failed before close")
	}

	// Close the storage
	if err := storage.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Operations should fail after close
	if _, ok := storage.Get(loc); ok {
		t.Fatal("Get should return false after close")
	}
	if err := storage.Set(loc, []byte("data")); err != ErrStorageClosed {
		t.Fatalf("Set should return ErrStorageClosed after close, got: %v", err)
	}
	if err := storage.Reset(); err != ErrStorageClosed {
		t.Fatalf("Reset should return ErrStorageClosed after close, got: %v", err)
	}
}

func TestCloseReturnsError(t *testing.T) {
	r := New(NewMemoryStorage())

	// Operations should work before close
	for range r.V("test") {
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error before close: %v", err)
		}
	}

	// Close the instance
	if err := r.Close(); err != nil {
		t.Fatalf("unexpected error on close: %v", err)
	}

	// Double close should be safe
	if err := r.Close(); err != nil {
		t.Fatalf("unexpected error on double close: %v", err)
	}

	// Operations after close should return ErrClosed
	err := r.Run(func() error { return nil })
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed after close, got: %v", err)
	}

	// Reset should also return ErrClosed
	if err := r.Reset(); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed on Reset after close, got: %v", err)
	}

	// Execute should also return ErrClosed (use task registered before close)
	r2 := New(NewMemoryStorage())
	r2.Task("dummy", "dummy task", func() error { return nil })
	r2.Close()
	if err := r2.Execute("dummy"); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed on Execute after close, got: %v", err)
	}
}

func TestTaskEmptyNamePanics(t *testing.T) {
	r := New(NewMemoryStorage())

	defer func() {
		if rec := recover(); rec == nil {
			t.Fatal("expected panic for empty task name")
		}
	}()

	r.Task("", "empty name task", func() error { return nil })
}

func TestTaskNilFunctionPanics(t *testing.T) {
	r := New(NewMemoryStorage())

	defer func() {
		if rec := recover(); rec == nil {
			t.Fatal("expected panic for nil function")
		}
	}()

	r.Task("test", "nil function task", nil)
}

func TestTaskOnClosedInstancePanics(t *testing.T) {
	r := New(NewMemoryStorage())
	r.Close()

	defer func() {
		if rec := recover(); rec == nil {
			t.Fatal("expected panic for Task on closed instance")
		}
	}()

	r.Task("test", "test task", func() error { return nil })
}

func TestNewWithNilStoragePanics(t *testing.T) {
	defer func() {
		if rec := recover(); rec == nil {
			t.Fatal("expected panic for nil storage")
		}
	}()

	New(nil)
}

func TestDependsOnThreadSafety(t *testing.T) {
	r := New(NewMemoryStorage())

	task := r.Task("test", "test task", func() error { return nil })

	// Concurrent DependsOn calls should not race
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			task.DependsOn("dep-" + string(rune('a'+id)))
		}(i)
	}
	wg.Wait()

	// Should have all dependencies in DepSpecs
	if len(task.DepSpecs) != 10 {
		t.Fatalf("expected 10 deps, got %d", len(task.DepSpecs))
	}
}

func TestExecuteFromReturnsErrClosedAfterClose(t *testing.T) {
	r := New(NewMemoryStorage())
	r.Task("a", "task a", func() error { return nil })
	r.Task("b", "task b", func() error { return nil }).DependsOn("a")
	r.Close()

	if err := r.ExecuteFrom("b", "a"); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed on ExecuteFrom after close, got: %v", err)
	}
}

func TestStructuredLogging(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	r := New(NewMemoryStorage())
	r.SetLogger(logger)

	// Register and execute a task
	r.Task("test-task", "test task", func() error {
		return r.Run(func() error { return nil })
	})

	if err := r.Execute("test-task"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Check that logs were written
	output := buf.String()
	if output == "" {
		t.Fatal("expected log output, got empty string")
	}

	// Check for expected log messages
	expectedMessages := []string{
		"executing task chain",
		"starting task",
		"cache miss",
		"execution completed",
		"task completed",
		"task chain completed",
	}

	for _, msg := range expectedMessages {
		if !bytes.Contains(buf.Bytes(), []byte(msg)) {
			t.Errorf("expected log to contain %q, got: %s", msg, output)
		}
	}
}

func TestStructuredLoggingNilLogger(t *testing.T) {
	r := New(NewMemoryStorage())
	// Don't set a logger - should not panic

	// Register and execute a task
	r.Task("test-task", "test task", func() error {
		return r.Run(func() error { return nil })
	})

	// Should complete without panic
	if err := r.Execute("test-task"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResetScope(t *testing.T) {
	storage := NewMemoryStorage()
	r := New(storage)

	// Create some checkpoints
	for v := range r.V("build") {
		_ = v
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	for v := range r.V("test") {
		_ = v
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	for v := range r.V("deploy") {
		_ = v
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// Reset checkpoints matching pattern (brackets need escaping in glob)
	// Pattern matches all keys containing "build"
	deleted := r.ResetScope("*build*")
	if deleted != 1 {
		t.Errorf("expected 1 deleted, got %d", deleted)
	}

	// Verify build checkpoint is gone but test and deploy remain
	keys := storage.ListKeys()
	for _, key := range keys {
		if key == "[build]#0" {
			t.Error("build checkpoint should have been deleted")
		}
	}
	if len(keys) != 2 {
		t.Errorf("expected 2 remaining keys, got %d", len(keys))
	}
}

func TestResetScopeWithWildcard(t *testing.T) {
	r := New(NewMemoryStorage())

	// Create checkpoints with different scopes
	for v := range r.V("task1") {
		_ = v
		for inner := range r.V("step1", "step2") {
			_ = inner
			if err := r.Run(func() error { return nil }); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
	}

	// Reset all checkpoints matching pattern
	deleted := r.ResetScope("*")
	if deleted != 2 {
		t.Errorf("expected 2 deleted, got %d", deleted)
	}
}

func TestResetTask(t *testing.T) {
	storage := NewMemoryStorage()
	r := New(storage)

	// Create checkpoints under different tasks
	for v := range r.V("build") {
		_ = v
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	for v := range r.V("test") {
		_ = v
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// Reset build task checkpoints
	deleted := r.ResetTask("build")
	if deleted != 1 {
		t.Errorf("expected 1 deleted, got %d", deleted)
	}

	// Verify build is gone, test remains
	keys := storage.ListKeys()
	if len(keys) != 1 {
		t.Errorf("expected 1 remaining key, got %d", len(keys))
	}
}

func TestResetTaskNonInspectableStorage(t *testing.T) {
	// Create a minimal storage that doesn't implement InspectableStorage
	r := New(&minimalStorage{data: make(map[string][]byte)})

	// ResetTask should return 0 for non-inspectable storage
	deleted := r.ResetTask("anything")
	if deleted != 0 {
		t.Errorf("expected 0 deleted for non-inspectable storage, got %d", deleted)
	}
}

// minimalStorage implements only the basic Storage interface
type minimalStorage struct {
	data map[string][]byte
	mu   sync.RWMutex
}

func (m *minimalStorage) MakeKey(loc Location) string {
	return defaultMakeKey(loc)
}

func (m *minimalStorage) Get(loc Location) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, ok := m.data[m.MakeKey(loc)]
	return data, ok
}

func (m *minimalStorage) Set(loc Location, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[m.MakeKey(loc)] = data
	return nil
}

func (m *minimalStorage) Reset() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = make(map[string][]byte)
	return nil
}

func (m *minimalStorage) Close() error {
	return nil
}

func TestDryRunTo(t *testing.T) {
	r := New(NewMemoryStorage())

	// Register tasks with dependencies
	r.Task("generate", "Generate code", func() error { return nil })
	r.Task("build", "Build project", func() error { return nil }).DependsOn("generate")
	r.Task("test", "Run tests", func() error { return nil }).DependsOn("build")

	var buf bytes.Buffer
	if err := r.DryRunTo(&buf, "test"); err != nil {
		t.Fatalf("DryRunTo failed: %v", err)
	}

	output := buf.String()
	// Should list tasks in dependency order
	if !bytes.Contains(buf.Bytes(), []byte("generate")) {
		t.Errorf("expected output to contain 'generate', got: %s", output)
	}
	if !bytes.Contains(buf.Bytes(), []byte("build")) {
		t.Errorf("expected output to contain 'build', got: %s", output)
	}
	if !bytes.Contains(buf.Bytes(), []byte("test")) {
		t.Errorf("expected output to contain 'test', got: %s", output)
	}
}

func TestDryRunToNonExistentTask(t *testing.T) {
	r := New(NewMemoryStorage())

	var buf bytes.Buffer
	err := r.DryRunTo(&buf, "nonexistent")
	if err == nil {
		t.Fatal("expected error for non-existent task")
	}
}

func TestContextCancellationDuringRetry(t *testing.T) {
	r := New(NewMemoryStorage())

	ctx, cancel := context.WithCancel(context.Background())

	policy := RetryPolicy{
		MaxAttempts:  5,
		InitialDelay: 100 * time.Millisecond,
	}

	attemptCount := 0
	start := time.Now()

	// Cancel after a short delay
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	for v := range r.V("retry-test") {
		_ = v
		err := r.RunWithRetryCtx(ctx, policy, func(ctx context.Context) error {
			attemptCount++
			return errors.New("always fails")
		})

		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled, got: %v", err)
		}
	}

	elapsed := time.Since(start)

	// Should have been cancelled quickly, not waited for all retries
	if elapsed > 200*time.Millisecond {
		t.Errorf("cancellation took too long: %v", elapsed)
	}

	// Should have made at most 1-2 attempts before cancellation
	if attemptCount > 2 {
		t.Errorf("expected at most 2 attempts, got %d", attemptCount)
	}
}

func TestHookOrdering(t *testing.T) {
	r := New(NewMemoryStorage())

	var events []string

	// Register multiple hooks
	r.OnHook(func(info HookInfo) {
		events = append(events, "hook1-"+eventName(info.Event))
	})
	r.OnHook(func(info HookInfo) {
		events = append(events, "hook2-"+eventName(info.Event))
	})

	// Execute something
	for v := range r.V("test") {
		_ = v
		if err := r.Run(func() error { return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// Verify hooks were called in registration order
	// Should have: CacheMiss, ExecuteStart, ExecuteEnd
	expectedOrder := []string{
		"hook1-CacheMiss", "hook2-CacheMiss",
		"hook1-ExecuteStart", "hook2-ExecuteStart",
		"hook1-ExecuteEnd", "hook2-ExecuteEnd",
	}

	if len(events) != len(expectedOrder) {
		t.Errorf("expected %d events, got %d: %v", len(expectedOrder), len(events), events)
	}

	for i, expected := range expectedOrder {
		if i < len(events) && events[i] != expected {
			t.Errorf("event %d: expected %s, got %s", i, expected, events[i])
		}
	}
}

func eventName(e HookEvent) string {
	switch e {
	case EventCacheHit:
		return "CacheHit"
	case EventCacheMiss:
		return "CacheMiss"
	case EventExecuteStart:
		return "ExecuteStart"
	case EventExecuteEnd:
		return "ExecuteEnd"
	default:
		return "Unknown"
	}
}

func TestParallelDependencies(t *testing.T) {
	r := New(NewMemoryStorage())

	// Track execution timing per task
	type taskTiming struct {
		start time.Time
		end   time.Time
	}
	var mu sync.Mutex
	timings := make(map[string]taskTiming)

	recordTask := func(name string) func() error {
		return func() error {
			mu.Lock()
			tt := timings[name]
			tt.start = time.Now()
			timings[name] = tt
			mu.Unlock()

			time.Sleep(50 * time.Millisecond) // Simulate work

			mu.Lock()
			tt = timings[name]
			tt.end = time.Now()
			timings[name] = tt
			mu.Unlock()
			return nil
		}
	}

	// Create parallel dependencies: build and lint can run in parallel
	r.Task("build", "Build project", recordTask("build"))
	r.Task("lint", "Run linter", recordTask("lint"))
	r.Task("test", "Run tests", recordTask("test")).
		DependsOn(Parallel("build", "lint"))

	// Execute the chain
	if err := r.Execute("test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(timings) != 3 {
		t.Fatalf("expected 3 tasks to run, got %d", len(timings))
	}

	build := timings["build"]
	lint := timings["lint"]
	test := timings["test"]

	// test should start after both build and lint end
	if !test.start.After(build.end) && !test.start.Equal(build.end) {
		t.Errorf("test should start after build ends (test.start=%v, build.end=%v)", test.start, build.end)
	}
	if !test.start.After(lint.end) && !test.start.Equal(lint.end) {
		t.Errorf("test should start after lint ends (test.start=%v, lint.end=%v)", test.start, lint.end)
	}

	// build and lint should overlap (started before the other ended)
	// This verifies they ran in parallel
	buildStartedBeforeLintEnded := build.start.Before(lint.end)
	lintStartedBeforeBuildEnded := lint.start.Before(build.end)
	if !buildStartedBeforeLintEnded || !lintStartedBeforeBuildEnded {
		t.Errorf("build and lint should run in parallel (overlap in time): build=%v-%v, lint=%v-%v",
			build.start, build.end, lint.start, lint.end)
	}
}

func TestParallelDependencyWithError(t *testing.T) {
	r := New(NewMemoryStorage())

	var buildStarted, lintStarted sync.WaitGroup
	buildStarted.Add(1)
	lintStarted.Add(1)

	r.Task("build", "Build project", func() error {
		buildStarted.Done()
		time.Sleep(100 * time.Millisecond)
		return errors.New("build failed")
	})
	r.Task("lint", "Run linter", func() error {
		lintStarted.Done()
		time.Sleep(200 * time.Millisecond)
		return nil
	})
	r.Task("test", "Run tests", func() error {
		return nil
	}).DependsOn(Parallel("build", "lint"))

	err := r.Execute("test")
	if err == nil {
		t.Fatal("expected error from failing parallel task")
	}
	if !errors.Is(err, errors.New("build failed")) && err.Error() != "task build failed: build failed" {
		// Just check that it contains the error message
		if !bytes.Contains([]byte(err.Error()), []byte("build failed")) {
			t.Errorf("unexpected error: %v", err)
		}
	}
}

func TestMixedDependencies(t *testing.T) {
	r := New(NewMemoryStorage())

	var mu sync.Mutex
	var order []string

	record := func(name string) func() error {
		return func() error {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil
		}
	}

	// Complex dependency graph:
	// ci depends on parallel(build, lint), then test (sequential)
	r.Task("build", "Build project", record("build"))
	r.Task("lint", "Run linter", record("lint"))
	r.Task("test", "Run tests", record("test")).DependsOn("build") // test depends on build
	r.Task("ci", "Run CI", record("ci")).
		DependsOn(Parallel("build", "lint")).
		DependsOn("test")

	if err := r.Execute("ci"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	// build and lint run first (in any order), then test, then ci
	if len(order) != 4 {
		t.Fatalf("expected 4 tasks, got %d: %v", len(order), order)
	}

	// test must come after build
	testIdx := -1
	buildIdx := -1
	ciIdx := -1
	for i, name := range order {
		switch name {
		case "test":
			testIdx = i
		case "build":
			buildIdx = i
		case "ci":
			ciIdx = i
		}
	}

	if testIdx < buildIdx {
		t.Error("test should run after build")
	}
	if ciIdx < testIdx {
		t.Error("ci should run after test")
	}
}

func TestExecuteCtxCancellation(t *testing.T) {
	r := New(NewMemoryStorage())

	started := make(chan struct{})
	r.Task("slow", "Slow task", func() error {
		close(started)
		time.Sleep(5 * time.Second)
		return nil
	})
	r.Task("main", "Main task", func() error {
		return nil
	}).DependsOn("slow")

	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- r.ExecuteCtx(ctx, "main")
	}()

	// Wait for the slow task to start, then cancel
	<-started
	cancel()

	err := <-errCh
	if err != context.Canceled {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}

func TestParallelGroupHelper(t *testing.T) {
	pg := Parallel("a", "b", "c")
	if len(pg.Tasks) != 3 {
		t.Errorf("expected 3 tasks, got %d", len(pg.Tasks))
	}
	if pg.Tasks[0] != "a" || pg.Tasks[1] != "b" || pg.Tasks[2] != "c" {
		t.Errorf("unexpected tasks: %v", pg.Tasks)
	}
}

func TestDependsOnWithInvalidType(t *testing.T) {
	r := New(NewMemoryStorage())
	task := r.Task("test", "test task", func() error { return nil })

	defer func() {
		if rec := recover(); rec == nil {
			t.Fatal("expected panic for invalid dependency type")
		}
	}()

	task.DependsOn(123) // Should panic
}

func TestProgressReporting(t *testing.T) {
	r := New(NewMemoryStorage())

	// Track progress updates
	var mu sync.Mutex
	var progressUpdates []Progress

	r.OnProgress(func(p Progress) {
		mu.Lock()
		progressUpdates = append(progressUpdates, p)
		mu.Unlock()
	})

	// Create task chain
	r.Task("task1", "First task", func() error {
		time.Sleep(10 * time.Millisecond)
		return nil
	})
	r.Task("task2", "Second task", func() error {
		time.Sleep(10 * time.Millisecond)
		return nil
	}).DependsOn("task1")
	r.Task("task3", "Third task", func() error {
		time.Sleep(10 * time.Millisecond)
		return nil
	}).DependsOn("task2")

	if err := r.Execute("task3"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	// Should have progress updates
	if len(progressUpdates) == 0 {
		t.Fatal("expected progress updates, got none")
	}

	// Check first progress update
	first := progressUpdates[0]
	if first.Total != 3 {
		t.Errorf("expected Total=3, got %d", first.Total)
	}
	if first.Completed != 0 {
		t.Errorf("expected Completed=0 at start, got %d", first.Completed)
	}
	if first.StartTime.IsZero() {
		t.Error("expected StartTime to be set")
	}

	// Check last progress update
	last := progressUpdates[len(progressUpdates)-1]
	if last.Completed != 3 {
		t.Errorf("expected Completed=3 at end, got %d", last.Completed)
	}
	if last.Elapsed <= 0 {
		t.Error("expected Elapsed > 0")
	}
}

func TestProgressWithParallelTasks(t *testing.T) {
	r := New(NewMemoryStorage())

	var mu sync.Mutex
	var progressUpdates []Progress

	r.OnProgress(func(p Progress) {
		mu.Lock()
		progressUpdates = append(progressUpdates, p)
		mu.Unlock()
	})

	// Create parallel dependencies
	r.Task("build", "Build", func() error {
		time.Sleep(20 * time.Millisecond)
		return nil
	})
	r.Task("lint", "Lint", func() error {
		time.Sleep(20 * time.Millisecond)
		return nil
	})
	r.Task("test", "Test", func() error { return nil }).
		DependsOn(Parallel("build", "lint"))

	if err := r.Execute("test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(progressUpdates) == 0 {
		t.Fatal("expected progress updates")
	}

	// Should have Total=3 (build, lint, test)
	if progressUpdates[0].Total != 3 {
		t.Errorf("expected Total=3, got %d", progressUpdates[0].Total)
	}

	// Find a progress update that shows parallel tasks running
	foundParallel := false
	for _, p := range progressUpdates {
		if p.Current != "" && (p.Current == "build, lint" || p.Current == "lint, build") {
			foundParallel = true
			break
		}
	}
	if !foundParallel {
		t.Error("expected to see parallel tasks in progress current field")
	}
}
