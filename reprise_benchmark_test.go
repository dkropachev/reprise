package reprise

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkRunCacheHit(b *testing.B) {
	r := New(NewMemoryStorage())

	// Pre-populate cache
	for range r.V("benchmark") {
		_ = r.Run(func() error { return nil })
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for range r.V("benchmark") {
			_ = r.Run(func() error { return nil })
		}
	}
}

func BenchmarkRunCacheMiss(b *testing.B) {
	storage := NewMemoryStorage()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := New(storage)
		// Use unique scope each iteration to force cache miss
		for range r.V("benchmark-" + string(rune(i%1000))) {
			_ = r.Run(func() error { return nil })
		}
		storage.Reset()
	}
}

func BenchmarkDoWithCacheHit(b *testing.B) {
	r := New(NewMemoryStorage())

	// Pre-populate cache
	for range r.V("benchmark") {
		_, _ = DoWith(r, func() (int, error) { return 42, nil })
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for range r.V("benchmark") {
			_, _ = DoWith(r, func() (int, error) { return 42, nil })
		}
	}
}

func BenchmarkDoWithCacheMiss(b *testing.B) {
	storage := NewMemoryStorage()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := New(storage)
		for range r.V("benchmark-" + string(rune(i%1000))) {
			_, _ = DoWith(r, func() (int, error) { return 42, nil })
		}
		storage.Reset()
	}
}

func BenchmarkIteratorV(b *testing.B) {
	r := New(NewMemoryStorage())
	values := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		for range r.V(values...) {
			count++
		}
		if count != len(values) {
			b.Fatalf("expected %d iterations, got %d", len(values), count)
		}
	}
}

func BenchmarkIteratorItems(b *testing.B) {
	r := New(NewMemoryStorage())
	items := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		for range Items(r, items) {
			count++
		}
		if count != len(items) {
			b.Fatalf("expected %d iterations, got %d", len(items), count)
		}
	}
}

func BenchmarkIteratorKeys(b *testing.B) {
	r := New(NewMemoryStorage())
	m := map[string]int{"a": 1, "b": 2, "c": 3, "d": 4, "e": 5}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		for range Keys(r, m) {
			count++
		}
		if count != len(m) {
			b.Fatalf("expected %d iterations, got %d", len(m), count)
		}
	}
}

func BenchmarkSortedMapKeys(b *testing.B) {
	r := New(NewMemoryStorage())
	m := map[string]int{"a": 1, "b": 2, "c": 3, "d": 4, "e": 5}
	sm := NewSortedMap(m)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		for range sm.Keys(r) {
			count++
		}
		if count != len(m) {
			b.Fatalf("expected %d iterations, got %d", len(m), count)
		}
	}
}

func BenchmarkMemoryStorageGet(b *testing.B) {
	storage := NewMemoryStorage()
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"benchmark"}, Index: 0}
	_ = storage.Set(loc, []byte(`"test data"`))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = storage.Get(loc)
	}
}

func BenchmarkMemoryStorageSet(b *testing.B) {
	storage := NewMemoryStorage()
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"benchmark"}, Index: 0}
	data := []byte(`"test data"`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = storage.Set(loc, data)
	}
}

func BenchmarkMakeKey(b *testing.B) {
	loc := Location{
		File:   "/path/to/test.go",
		Line:   100,
		Scopes: []string{"task1", "item-a", "nested"},
		Index:  5,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = defaultMakeKey(loc)
	}
}

func BenchmarkEscapeScope(b *testing.B) {
	scope := "test[scope]#with\\special"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = escapeScope(scope)
	}
}

func BenchmarkTaskExecution(b *testing.B) {
	r := New(NewMemoryStorage())

	r.Task("task1", "test task 1", func() error {
		return r.Run(func() error { return nil })
	})
	r.Task("task2", "test task 2", func() error {
		return r.Run(func() error { return nil })
	}).DependsOn("task1")
	r.Task("task3", "test task 3", func() error {
		return r.Run(func() error { return nil })
	}).DependsOn("task2")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Execute("task3")
	}
}

func BenchmarkDependencyResolution(b *testing.B) {
	r := New(NewMemoryStorage())

	// Create a chain of 10 tasks
	for i := 0; i < 10; i++ {
		taskName := "task" + string(rune('a'+i))
		task := r.Task(taskName, "test task", func() error { return nil })
		if i > 0 {
			prevName := "task" + string(rune('a'+i-1))
			task.DependsOn(prevName)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.resolveDeps("taskj")
	}
}

// Benchmark for retry scenarios
func BenchmarkRetryConstantBackoff(b *testing.B) {
	r := New(NewMemoryStorage())
	policy := ConstantRetryPolicy(3, time.Microsecond) // Fast retries for benchmark

	attemptCount := 0
	fn := func() error {
		attemptCount++
		if attemptCount < 3 {
			return &retryableError{msg: "retry me"}
		}
		return nil
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		attemptCount = 0
		_ = r.RunWithRetry(policy, fn)
	}
}

func BenchmarkRetryExponentialBackoff(b *testing.B) {
	r := New(NewMemoryStorage())
	policy := ExponentialRetryPolicy(3, time.Microsecond, time.Millisecond) // Fast retries for benchmark

	attemptCount := 0
	fn := func() error {
		attemptCount++
		if attemptCount < 3 {
			return &retryableError{msg: "retry me"}
		}
		return nil
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		attemptCount = 0
		_ = r.RunWithRetry(policy, fn)
	}
}

// Benchmark for large checkpoint files
func BenchmarkLargeCheckpointWrite(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "bench-large")
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "large.json")
	storage, _ := NewFileStorage(path)
	defer storage.Close()

	// Create large data (1MB)
	largeData := make([]byte, 1024*1024)
	for i := range largeData {
		largeData[i] = byte(i % 256)
	}

	b.ResetTimer()
	b.SetBytes(int64(len(largeData)))
	for i := 0; i < b.N; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"large"}, Index: 0}
		_ = storage.Set(loc, largeData)
	}
}

func BenchmarkLargeCheckpointRead(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "bench-large")
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "large.json")
	storage, _ := NewFileStorage(path)
	defer storage.Close()

	// Create large data (1MB)
	largeData := make([]byte, 1024*1024)
	for i := range largeData {
		largeData[i] = byte(i % 256)
	}

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"large"}, Index: 0}
	_ = storage.Set(loc, largeData)

	b.ResetTimer()
	b.SetBytes(int64(len(largeData)))
	for i := 0; i < b.N; i++ {
		_, _ = storage.Get(loc)
	}
}

// Benchmark for nested scopes
func BenchmarkNestedScopes(b *testing.B) {
	r := New(NewMemoryStorage())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for range r.V("level1") {
			for range r.V("level2") {
				for range r.V("level3") {
					for range r.V("level4") {
						_ = r.Run(func() error { return nil })
					}
				}
			}
		}
	}
}

func BenchmarkDeeplyNestedScopes(b *testing.B) {
	r := New(NewMemoryStorage())
	depth := 10

	var nested func(level int) error
	nested = func(level int) error {
		if level >= depth {
			return r.Run(func() error { return nil })
		}
		for range r.V("level" + string(rune('0'+level))) {
			return nested(level + 1)
		}
		return nil
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = nested(0)
	}
}

// Benchmark comparing storage backends
func BenchmarkStorageBackends_MemoryGet(b *testing.B) {
	storage := NewMemoryStorage()
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"bench"}, Index: 0}
	_ = storage.Set(loc, []byte(`"test"`))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = storage.Get(loc)
	}
}

func BenchmarkStorageBackends_MemorySet(b *testing.B) {
	storage := NewMemoryStorage()
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"bench"}, Index: 0}
	data := []byte(`"test"`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = storage.Set(loc, data)
	}
}

func BenchmarkStorageBackends_FileGet(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "bench-file")
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "bench.json")
	storage, _ := NewFileStorage(path)
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"bench"}, Index: 0}
	_ = storage.Set(loc, []byte(`"test"`))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = storage.Get(loc)
	}
}

func BenchmarkStorageBackends_FileSet(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "bench-file")
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "bench.json")
	storage, _ := NewFileStorage(path)
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"bench"}, Index: 0}
	data := []byte(`"test"`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = storage.Set(loc, data)
	}
}

func BenchmarkStorageBackends_FileSetBatched(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "bench-file")
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "bench.json")
	storage, _ := NewFileStorage(path, WithBatchWrites())
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"bench"}, Index: 0}
	data := []byte(`"test"`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = storage.Set(loc, data)
	}
}

// Memory allocation benchmarks
func BenchmarkMemoryAlloc_Run(b *testing.B) {
	r := New(NewMemoryStorage())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for range r.V("alloc-test") {
			_ = r.Run(func() error { return nil })
		}
	}
}

func BenchmarkMemoryAlloc_DoWith(b *testing.B) {
	r := New(NewMemoryStorage())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for range r.V("alloc-test") {
			_, _ = DoWith(r, func() (int, error) { return 42, nil })
		}
	}
}

func BenchmarkMemoryAlloc_MakeKey(b *testing.B) {
	loc := Location{
		File:   "/path/to/test.go",
		Line:   100,
		Scopes: []string{"task1", "item-a", "nested"},
		Index:  5,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = defaultMakeKey(loc)
	}
}

func BenchmarkMemoryAlloc_MemoryStorageSet(b *testing.B) {
	storage := NewMemoryStorage()
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"bench"}, Index: 0}
	data := []byte(`"test data"`)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = storage.Set(loc, data)
	}
}

// Parallel task execution benchmark
func BenchmarkParallelTaskExecution(b *testing.B) {
	r := New(NewMemoryStorage())

	r.Task("build", "build", func() error { return nil })
	r.Task("lint", "lint", func() error { return nil })
	r.Task("test", "test", func() error { return nil }).
		DependsOn(Parallel("build", "lint"))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Execute("test")
	}
}

// retryableError for benchmark tests
type retryableError struct {
	msg string
}

func (e *retryableError) Error() string   { return e.msg }
func (e *retryableError) Retryable() bool { return true }

// BenchmarkIteratorKeysLargeMap benchmarks map key iteration with a larger map
// where the optimization (pre-computing string keys) shows more benefit.
func BenchmarkIteratorKeysLargeMap(b *testing.B) {
	r := New(NewMemoryStorage())
	m := make(map[int]string, 100)
	for i := 0; i < 100; i++ {
		m[i] = fmt.Sprintf("value%d", i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		for range Keys(r, m) {
			count++
		}
		if count != len(m) {
			b.Fatalf("expected %d iterations, got %d", len(m), count)
		}
	}
}

// BenchmarkIteratorAllLargeMap benchmarks map key-value iteration with a larger map.
func BenchmarkIteratorAllLargeMap(b *testing.B) {
	r := New(NewMemoryStorage())
	m := make(map[int]string, 100)
	for i := 0; i < 100; i++ {
		m[i] = fmt.Sprintf("value%d", i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		for range All(r, m) {
			count++
		}
		if count != len(m) {
			b.Fatalf("expected %d iterations, got %d", len(m), count)
		}
	}
}
