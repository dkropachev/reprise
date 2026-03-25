// Package reprise provides resumable task execution for Go with automatic
// checkpointing. It is a lightweight, Mage-like build/task automation library
// that can resume from failures by picking up where it left off.
//
// The name "reprise" means to repeat the theme, to pick up where you left off.
//
// # Features
//
//   - Automatic Checkpointing: Uses runtime.Caller() to identify code locations
//   - Resume from Failure: Re-running picks up where it left off
//   - Loop Support: Iterator-based scoping for loops with stable keys
//   - Zero Configuration: Just wrap your functions with Run()
//   - Type-Safe Results: Generic Do[T]() preserves return types across restarts
//   - Nested Scopes: Loop variables stack automatically for nested iterations
//   - Pluggable Storage: Swap storage backends without changing execution code
//   - CLI Built-in: Define tasks and call Main()
//
// # Quick Start
//
// Define tasks with dependencies and run them via the CLI:
//
//	func main() {
//	    reprise.Main(
//	        reprise.Task("build", "Build services", Build),
//	        reprise.Task("test", "Run tests", Test).DependsOn("build"),
//	        reprise.Task("deploy", "Deploy", Deploy).DependsOn("test"),
//	    )
//	}
//
//	func Build() error {
//	    for svc := range reprise.V("api", "worker", "gateway") {
//	        if err := reprise.Run(func() error {
//	            return exec.Command("go", "build", "-o", "bin/"+svc, "./cmd/"+svc).Run()
//	        }); err != nil {
//	            return err
//	        }
//	    }
//	    return nil
//	}
//
// # Core Functions
//
// Use [Run] to checkpoint a function call:
//
//	err := reprise.Run(func() error {
//	    return someExpensiveOperation()
//	})
//
// Use [Do] or [DoWith] to checkpoint functions with return values:
//
//	result, err := reprise.Do(func() (string, error) {
//	    return fetchData()
//	})
//
// # Iterators
//
// Use scoped iterators to create stable checkpoint keys for loops:
//
//	// Inline values
//	for v := range reprise.V("a", "b", "c") { ... }
//
//	// Slice iteration
//	for v := range reprise.Items(r, slice) { ... }
//
//	// Map iteration (deterministic order)
//	for k, v := range reprise.All(r, m) { ... }
//
// # Storage Backends
//
// The package provides two storage implementations:
//
//   - [FileStorage]: JSON file storage with atomic writes, optional file locking,
//     and batch write mode for performance.
//   - [MemoryStorage]: In-memory storage for testing.
//
// Create a custom storage by implementing the [Storage] interface:
//
//	type Storage interface {
//	    MakeKey(loc Location) string
//	    Get(loc Location) ([]byte, bool)
//	    Set(loc Location, data []byte) error
//	    Reset() error
//	    Close() error
//	}
//
// Optionally implement [InspectableStorage] for debugging tools:
//
//	type InspectableStorage interface {
//	    Storage
//	    ListKeys() []string
//	    GetByKey(key string) ([]byte, bool)
//	    DeleteKey(key string) (bool, error)
//	}
//
// # Thread Safety
//
// The Reprise instance uses internal locking to coordinate concurrent operations.
// Here's what's safe and what isn't:
//
// Thread-safe operations (can be called from multiple goroutines):
//   - [Run], [Do], [DoWith]: Checkpointed execution
//   - [RunCtx], [DoWithCtx]: Context-aware variants
//   - [RunWithRetry], [DoWithRetry]: Retry variants
//   - [Reset]: Clears all checkpoints (waits for in-progress operations)
//   - [Close]: Releases resources (waits for in-progress operations)
//   - [SetVerbose], [SetLogger]: Configuration methods
//   - OnCacheHit, OnCacheMiss, OnProgress: Hook registration
//
// NOT thread-safe (require exclusive access):
//   - Scoped iterators: [V], [Items], [Indexed], [Keys], [Values], [All]
//   - The scope stack is per-instance and not synchronized
//   - Concurrent iteration will corrupt each other's checkpoint keys
//
// For concurrent workloads, use separate Reprise instances per goroutine:
//
//	// Create a new instance per goroutine
//	r := reprise.New(reprise.NewMemoryStorage())
//
// Storage implementations ([FileStorage], [MemoryStorage], [SQLiteStorage]) are
// internally thread-safe for all operations.
//
// # CLI Usage
//
// Built executables support standard task runner commands:
//
//	./build              # List available tasks
//	./build deploy       # Run a task (with dependencies)
//	./build --reset task # Fresh run (clear checkpoints)
//	./build --from test  # Skip earlier tasks
//	./build --dry-run    # See what would run
//	./build -v task      # Verbose output
//
// # Hooks and Logging
//
// Register hooks to observe cache hits, misses, and execution:
//
//	r.OnCacheHit(func(key string) {
//	    log.Printf("cache hit: %s", key)
//	})
//
// Or use structured logging with slog:
//
//	r.SetLogger(slog.Default())
//
// # Retry Policies
//
// Configure automatic retries for transient failures:
//
//	r.SetRetryPolicy(reprise.ExponentialBackoff(3, time.Second, 2.0))
//
// # Context Support
//
// Use context-aware variants for cancellation and deadlines:
//
//	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
//	defer cancel()
//	err := r.RunCtx(ctx, func(ctx context.Context) error {
//	    return longRunningOperation(ctx)
//	})
//
// # Architecture
//
// The checkpoint system works by combining code location with scope context:
//
//	┌─────────────────────────────────────────────────────────────┐
//	│                      User Code                               │
//	│   for svc := range r.V("api", "worker") {                   │
//	│       r.Run(func() error { build(svc) })  ← checkpoint      │
//	│   }                                                          │
//	└──────────────────────────┬──────────────────────────────────┘
//	                           │
//	                           ▼
//	┌─────────────────────────────────────────────────────────────┐
//	│                   Checkpoint Engine                          │
//	│  ┌─────────────┐    ┌─────────────┐    ┌─────────────────┐  │
//	│  │ Scope Stack │ +  │ Call Counter│ =  │  Checkpoint Key │  │
//	│  │   ["api"]   │    │     #0      │    │   [api]#0       │  │
//	│  └─────────────┘    └─────────────┘    └─────────────────┘  │
//	└──────────────────────────┬──────────────────────────────────┘
//	                           │
//	                           ▼
//	┌─────────────────────────────────────────────────────────────┐
//	│                      Storage Layer                           │
//	│  ┌──────────────┐  ┌──────────────┐  ┌──────────────────┐   │
//	│  │ FileStorage  │  │MemoryStorage │  │  SQLiteStorage   │   │
//	│  │ (.json file) │  │  (testing)   │  │  (optional)      │   │
//	│  └──────────────┘  └──────────────┘  └──────────────────┘   │
//	└─────────────────────────────────────────────────────────────┘
//
// # Scope Stack Lifecycle
//
// The scope stack tracks nested iteration context for stable checkpoint keys:
//
//	Initial state: scopes = []
//
//	for env := range r.V("dev", "prod") {     // Push "dev"
//	    // scopes = ["dev"]
//	    for svc := range r.V("api", "web") {  // Push "api"
//	        // scopes = ["dev", "api"]
//	        r.Run(...)  // Key: [dev][api]#0
//	    }                                      // Pop "api", "web"
//	}                                          // Pop "dev", "prod"
//
//	Final state: scopes = []
//
// Each scoped iterator (V, Items, Keys, etc.) pushes the current value onto
// the scope stack before yielding and pops it after the loop body completes.
// This ensures checkpoint keys remain stable across restarts even if loop
// variables change order or new items are added.
//
// # Checkpoint Flow
//
// When Run() or Do() is called:
//
//	1. Generate key from (file:line + scopes + call_counter)
//	2. Check storage for existing result
//	   ├─ HIT: Unmarshal and return cached value
//	   └─ MISS: Continue to step 3
//	3. Execute the user function
//	4. Marshal result and store in checkpoint
//	5. Return result to caller
//
// On subsequent runs, step 2 returns cached values for completed operations,
// allowing execution to resume from the first uncached checkpoint.
//
// # Best Practices
//
// Run vs Do:
//
//	// Use Run() when you don't need the return value
//	r.Run(func() error {
//	    return deployService(svc)
//	})
//
//	// Use Do()/DoWith() when you need the result across restarts
//	config, err := DoWith(r, func() (Config, error) {
//	    return loadConfig()
//	})
//
// Scope Key Stability:
//
//	// GOOD: Use scoped iterators for stable keys
//	for svc := range r.V("api", "worker", "gateway") {
//	    r.Run(func() error { return build(svc) })
//	}
//
//	// BAD: Raw loops create unstable keys based on line numbers
//	for _, svc := range services {
//	    r.Run(func() error { return build(svc) })  // Key changes if code moves
//	}
//
//	// GOOD: Use SliceBy for dynamic slices with stable identifiers
//	for svc := range SliceBy(r, services, func(s Service) string { return s.Name }) {
//	    r.Run(func() error { return build(svc) })
//	}
//
// Storage Selection:
//
//	// Development/Testing: MemoryStorage (fast, no persistence)
//	r := New(NewMemoryStorage())
//
//	// Single-process production: FileStorage with batching
//	storage, _ := NewFileStorage(".reprise.json", WithBatchWrites())
//
//	// Multi-process safety: FileStorage with locking
//	storage, _ := NewFileStorage(".reprise.json", WithFileLocking())
//
//	// Large checkpoints: Enable compression
//	storage, _ := NewFileStorage(".reprise.json", WithCompression(1024))
//
//	// High-volume: SQLiteStorage (requires build tag)
//	storage, _ := NewSQLiteStorage("reprise.db")
//
// Production Checklist:
//
//   - Use file locking if multiple processes may run concurrently
//   - Enable compression for checkpoints > 1KB
//   - Set appropriate TTL if checkpoints should expire
//   - Use verbose mode during development, disable in production
//   - Call Close() to ensure pending writes are flushed
//   - Handle ErrClosed when operations may race with shutdown
//
// # Migrating from Mage
//
// Reprise provides similar task automation to Mage with added checkpointing.
// Key differences and migration patterns:
//
// Task Definition:
//
//	// Mage: Function naming convention
//	func Build() error { ... }
//	func Deploy() error { ... }
//
//	// Reprise: Explicit task registration
//	reprise.Task("build", "Build the project", Build)
//	reprise.Task("deploy", "Deploy services", Deploy)
//
// Dependencies:
//
//	// Mage: mg.Deps()
//	func Deploy() error {
//	    mg.Deps(Build, Test)
//	    return deploy()
//	}
//
//	// Reprise: DependsOn()
//	reprise.Task("deploy", "Deploy", Deploy).DependsOn("build", "test")
//
// Parallel Execution:
//
//	// Mage: mg.Deps runs in parallel by default
//	mg.Deps(Lint, Test)
//
//	// Reprise: Explicit Parallel()
//	task.DependsOn(reprise.Parallel("lint", "test"))
//
// Main Entry Point:
//
//	// Mage: Requires magefile.go + mage binary
//	//go:build mage
//	package main
//
//	// Reprise: Standard Go main + Main()
//	func main() {
//	    reprise.Main(
//	        reprise.Task("build", "Build", Build),
//	        reprise.Task("test", "Test", Test),
//	    )
//	}
//
// Common Gotchas:
//
//   - Mage functions must be exported; Reprise tasks can use any function
//   - Mage auto-discovers tasks; Reprise requires explicit registration
//   - Mage uses //go:build mage; Reprise is a regular Go program
//   - Reprise adds checkpointing - wrap expensive ops in Run()/Do()
//   - Reprise loops need scoped iterators for stable checkpoint keys
package reprise
