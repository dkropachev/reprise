package reprise_test

import (
	"context"
	"fmt"
	"time"

	"github.com/dkropachev/ai-planner/reprise"
)

// Example demonstrates basic usage of the reprise package.
func Example() {
	r := reprise.New(reprise.NewMemoryStorage())

	// Define tasks
	r.Task("hello", "Say hello", func() error {
		fmt.Println("Hello!")
		return nil
	})

	r.Task("world", "Say world", func() error {
		fmt.Println("World!")
		return nil
	}).DependsOn("hello")

	// Execute the task chain
	if err := r.Execute("world"); err != nil {
		fmt.Printf("Error: %v\n", err)
	}

	// Output:
	// Hello!
	// World!
}

// ExampleV demonstrates using the V iterator for inline values.
func ExampleV() {
	r := reprise.New(reprise.NewMemoryStorage())

	// V creates a scoped iterator over inline string values
	for v := range r.V("apple", "banana", "cherry") {
		fmt.Println(v)
	}

	// Output:
	// apple
	// banana
	// cherry
}

// ExampleItems demonstrates using the Items iterator for slices.
func ExampleItems() {
	r := reprise.New(reprise.NewMemoryStorage())

	numbers := []int{1, 2, 3}

	// Items iterates over any slice with stable checkpoint keys
	for n := range reprise.Items(r, numbers) {
		fmt.Println(n)
	}

	// Output:
	// 1
	// 2
	// 3
}

// ExampleKeys demonstrates using the Keys iterator for map keys.
func ExampleKeys() {
	r := reprise.New(reprise.NewMemoryStorage())

	// Note: map iteration order is not deterministic
	// Use SortedMap for deterministic order
	config := map[string]int{"a": 1}

	for k := range reprise.Keys(r, config) {
		fmt.Println(k)
	}

	// Output:
	// a
}

// ExampleAll demonstrates using the All iterator for map key-value pairs.
func ExampleAll() {
	r := reprise.New(reprise.NewMemoryStorage())

	// Note: map iteration order is not deterministic
	// Use SortedMap for deterministic order
	config := map[string]int{"x": 10}

	for k, v := range reprise.All(r, config) {
		fmt.Printf("%s=%d\n", k, v)
	}

	// Output:
	// x=10
}

// ExampleNewSortedMap demonstrates using SortedMap for deterministic map iteration.
func ExampleNewSortedMap() {
	r := reprise.New(reprise.NewMemoryStorage())

	// SortedMap provides deterministic iteration order
	sm := reprise.NewSortedMap(map[string]int{
		"charlie": 3,
		"alice":   1,
		"bob":     2,
	})

	// Keys are iterated in sorted order
	for k := range sm.Keys(r) {
		fmt.Println(k)
	}

	// Output:
	// alice
	// bob
	// charlie
}

// ExampleSortedMap_All demonstrates iterating over sorted map key-value pairs.
func ExampleSortedMap_All() {
	r := reprise.New(reprise.NewMemoryStorage())

	sm := reprise.NewSortedMap(map[string]int{
		"z": 26,
		"a": 1,
		"m": 13,
	})

	// All returns key-value pairs in sorted key order
	for k, v := range sm.All(r) {
		fmt.Printf("%s=%d\n", k, v)
	}

	// Output:
	// a=1
	// m=13
	// z=26
}

// ExampleWrapSlice demonstrates using WrapSlice for custom iteration.
func ExampleWrapSlice() {
	r := reprise.New(reprise.NewMemoryStorage())

	services := []string{"api", "worker", "gateway"}

	// WrapSlice wraps a slice with scope tracking
	for svc := range reprise.WrapSlice(r, services) {
		fmt.Println(svc)
	}

	// Output:
	// api
	// worker
	// gateway
}

// ExampleNewFileStorage demonstrates creating a file-based storage.
func ExampleNewFileStorage() {
	// Create file storage with default options
	storage, err := reprise.NewFileStorage(".reprise.json")
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	defer storage.Close()

	r := reprise.New(storage)
	_ = r // Use r for tasks...

	fmt.Println("Storage created")
	// Output:
	// Storage created
}

// ExampleNewFileStorage_withOptions demonstrates file storage options.
func ExampleNewFileStorage_withOptions() {
	// Create file storage with options
	storage, err := reprise.NewFileStorage(".reprise.json",
		reprise.WithBatchWrites(),   // Batch writes for performance
		reprise.WithFileLocking(),   // Enable file locking for multi-process safety
		reprise.WithTTL(time.Hour),  // Checkpoints expire after 1 hour
	)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	defer storage.Close()

	fmt.Println("Storage with options created")
	// Output:
	// Storage with options created
}

// ExampleConstantRetryPolicy demonstrates constant backoff retry.
func ExampleConstantRetryPolicy() {
	r := reprise.New(reprise.NewMemoryStorage())

	// Retry up to 3 times with 100ms delay between attempts
	policy := reprise.ConstantRetryPolicy(3, 100*time.Millisecond)

	attempts := 0
	err := r.RunWithRetry(policy, func() error {
		attempts++
		if attempts < 3 {
			return fmt.Errorf("transient error")
		}
		fmt.Println("Success on attempt", attempts)
		return nil
	})

	if err != nil {
		fmt.Println("Failed:", err)
	}

	// Output:
	// Success on attempt 3
}

// ExampleExponentialRetryPolicy demonstrates exponential backoff retry.
func ExampleExponentialRetryPolicy() {
	r := reprise.New(reprise.NewMemoryStorage())

	// Retry up to 5 times with exponential backoff
	// Initial delay: 10ms, max delay: 1s
	policy := reprise.ExponentialRetryPolicy(5, 10*time.Millisecond, time.Second)

	attempts := 0
	err := r.RunWithRetry(policy, func() error {
		attempts++
		if attempts < 3 {
			return fmt.Errorf("transient error")
		}
		fmt.Println("Success on attempt", attempts)
		return nil
	})

	if err != nil {
		fmt.Println("Failed:", err)
	}

	// Output:
	// Success on attempt 3
}

// ExampleDoWithRetry demonstrates retrying a function that returns a value.
func ExampleDoWithRetry() {
	r := reprise.New(reprise.NewMemoryStorage())

	policy := reprise.ConstantRetryPolicy(3, 10*time.Millisecond)

	attempts := 0
	result, err := reprise.DoWithRetry(r, policy, func() (string, error) {
		attempts++
		if attempts < 2 {
			return "", fmt.Errorf("transient error")
		}
		return "data", nil
	})

	if err != nil {
		fmt.Println("Failed:", err)
	} else {
		fmt.Println("Result:", result)
	}

	// Output:
	// Result: data
}

// ExampleReprise_OnProgress demonstrates progress reporting.
func ExampleReprise_OnProgress() {
	r := reprise.New(reprise.NewMemoryStorage())

	r.OnProgress(func(p reprise.Progress) {
		if p.Current != "" {
			fmt.Printf("Running: %s (%d/%d)\n", p.Current, p.Completed, p.Total)
		}
	})

	r.Task("step1", "First step", func() error { return nil })
	r.Task("step2", "Second step", func() error { return nil }).DependsOn("step1")

	_ = r.Execute("step2")

	// Output:
	// Running: step1 (0/2)
	// Running: step2 (1/2)
}

// ExampleParallel demonstrates parallel task dependencies.
func ExampleParallel() {
	r := reprise.New(reprise.NewMemoryStorage())

	r.Task("build", "Build code", func() error {
		fmt.Println("Building...")
		return nil
	})

	r.Task("lint", "Run linter", func() error {
		fmt.Println("Linting...")
		return nil
	})

	r.Task("test", "Run tests", func() error {
		fmt.Println("Testing...")
		return nil
	}).DependsOn(reprise.Parallel("build", "lint")) // build and lint run concurrently

	_ = r.Execute("test")

	// Note: Output order of "Building..." and "Linting..." may vary
	// since they run in parallel
}

// ExampleReprise_ExecuteCtx demonstrates context-aware execution.
func ExampleReprise_ExecuteCtx() {
	r := reprise.New(reprise.NewMemoryStorage())

	r.Task("quick", "Quick task", func() error {
		fmt.Println("Quick task done")
		return nil
	})

	// Execute with a timeout context
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := r.ExecuteCtx(ctx, "quick"); err != nil {
		fmt.Println("Error:", err)
	}

	// Output:
	// Quick task done
}

// ExampleReprise_OnHook demonstrates registering hooks for events.
func ExampleReprise_OnHook() {
	r := reprise.New(reprise.NewMemoryStorage())

	r.OnCacheHit(func(key string) {
		fmt.Println("Cache hit:", key)
	})

	r.OnCacheMiss(func(key string) {
		fmt.Println("Cache miss:", key)
	})

	// First execution - cache miss
	for range r.V("example") {
		_ = r.Run(func() error {
			fmt.Println("Executing...")
			return nil
		})
	}

	// Second execution - cache hit
	for range r.V("example") {
		_ = r.Run(func() error {
			fmt.Println("This won't run")
			return nil
		})
	}

	// Output:
	// Cache miss: [example]#0
	// Executing...
	// Cache hit: [example]#0
}
