# Reprise

Resumable task execution for Go. A lightweight, Mage-like build/task automation library with automatic checkpointing and resume-from-failure capability.

*Reprise* - repeat the theme, pick up where you left off.

## Features

- **Automatic Checkpointing**: Uses `runtime.Caller()` to identify code locations
- **Resume from Failure**: Re-running picks up where it left off
- **Loop Support**: Iterator-based scoping for loops with stable keys
- **Zero Configuration**: Just wrap your functions with `Run()`
- **Type-Safe Results**: Generic `Do[T]()` preserves return types across restarts
- **Nested Scopes**: Loop variables stack automatically for nested iterations
- **Pluggable Storage**: Swap storage backends without changing execution code
- **CLI Built-in**: No need for Mage - just define tasks and call `Main()`
- **Parallel Dependencies**: Run independent tasks concurrently with `Parallel()`
- **Progress Reporting**: Track execution progress with hooks
- **TTL Support**: Checkpoint expiration for cache invalidation
- **Context Support**: Cancellation and timeouts via context

## Installation

```bash
go get github.com/dkropachev/ai-planner/reprise
```

## Quick Start

```go
package main

import (
    "os/exec"
    "github.com/dkropachev/ai-planner/reprise"
)

func main() {
    reprise.Main(
        reprise.Task("build", "Build services", Build),
        reprise.Task("test", "Run tests", Test).DependsOn("build"),
        reprise.Task("deploy", "Deploy", Deploy).DependsOn("test"),
    )
}

func Build() error {
    for svc := range reprise.V("api", "worker", "gateway") {
        if err := reprise.Run(func() error {
            return exec.Command("go", "build", "-o", "bin/"+svc, "./cmd/"+svc).Run()
        }); err != nil {
            return err
        }
    }
    return nil
}

func Test() error {
    return reprise.Run(func() error {
        return exec.Command("go", "test", "./...").Run()
    })
}

func Deploy() error {
    for env := range reprise.V("staging", "production") {
        if err := reprise.Run(func() error {
            return exec.Command("kubectl", "apply", "-f", "k8s/"+env+"/").Run()
        }); err != nil {
            return err
        }
    }
    return nil
}
```

## Usage

```bash
# Build your script
go build -o build .

# List available tasks
./build

# Run a task (executes dependencies automatically)
./build deploy

# Retry after failure (resumes from last checkpoint)
./build deploy

# Fresh run (clear checkpoints)
./build --reset deploy

# Skip earlier tasks
./build --from test deploy

# See what would run
./build --dry-run deploy

# Verbose output
./build -v deploy
```

## Output Example

```
$ ./build deploy
→ [build]
  → [build][api]#0
  → [build][worker]#0
  → [build][gateway]#0
→ [test]
  → [test]#0
→ [deploy]
  → [deploy][staging]#0
  ✗ [deploy][production]#0  <- fails here

$ ./build deploy  # retry
→ [build]
  ✓ [build][api]#0 (cached)
  ✓ [build][worker]#0 (cached)
  ✓ [build][gateway]#0 (cached)
→ [test]
  ✓ [test]#0 (cached)
→ [deploy]
  ✓ [deploy][staging]#0 (cached)
  → [deploy][production]#0  <- resumes here
✓ done
```

## API

### Core Functions

```go
// Define a task
reprise.Task(name, description string, fn func() error) *Task

// Add dependencies
task.DependsOn(taskNames ...string) *Task

// Run the CLI
reprise.Main(tasks ...*Task)

// Checkpoint a function call
reprise.Run(fn func() error) error

// Checkpoint with return value (uses default instance)
reprise.Do[T](fn func() (T, error)) (T, error)

// Checkpoint with return value (explicit instance)
reprise.DoWith[T](r *Reprise, fn func() (T, error)) (T, error)

// Reset all checkpoints
reprise.Reset() error
```

### Iterators (Scoped)

```go
// Inline string values
for v := range reprise.V("a", "b", "c") { ... }

// Slice iteration
for v := range reprise.Items(r, slice) { ... }
for i, v := range reprise.Indexed(r, slice) { ... }

// Map iteration
for k := range reprise.Keys(r, m) { ... }
for v := range reprise.Values(r, m) { ... }
for k, v := range reprise.All(r, m) { ... }

// Custom key function
for v := range reprise.SliceBy(r, slice, func(v T) string { return v.ID }) { ... }

// Wrap any iterator
for v := range reprise.Wrap(r, iter) { ... }
```

### Custom Storage

```go
// Use custom storage
r := reprise.New(reprise.NewMemoryStorage())  // for testing
r := reprise.New(reprise.NewFileStorage("custom.json"))

// Instance methods
r.Task(...)
r.Run(...)
r.Main(...)
```

## Storage

Checkpoints are stored in `.reprise.json` by default:

```json
{
  "[build][api]#0": {"data": "bnVsbA==", "expires_at": 0},
  "[build][worker]#0": {"data": "bnVsbA==", "expires_at": 0},
  "[test]#0": {"data": "bnVsbA==", "expires_at": 0}
}
```

### Storage Options

```go
// File storage with options
storage, _ := reprise.NewFileStorage("checkpoints.json",
    reprise.WithBatchWrites(),      // Buffer writes for performance
    reprise.WithFileLocking(),      // Multi-process safety
    reprise.WithTTL(time.Hour),     // Checkpoints expire after 1 hour
)

// SQLite storage (build with -tags sqlite)
storage, _ := reprise.NewSQLiteStorage("checkpoints.db",
    reprise.WithWALMode(true),          // Write-ahead logging
    reprise.WithSQLiteTTL(time.Hour),   // TTL support
)

// Memory storage (for testing)
storage := reprise.NewMemoryStorage()
```

## Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                         User Code                                │
│  ┌──────────────────────────────────────────────────────────┐   │
│  │  Task("build", Build).DependsOn("deps")                  │   │
│  │  Task("test", Test).DependsOn(Parallel("build", "lint")) │   │
│  └──────────────────────────────────────────────────────────┘   │
└───────────────────────────────┬─────────────────────────────────┘
                                │
                                ▼
┌─────────────────────────────────────────────────────────────────┐
│                        Reprise Core                              │
│  ┌─────────────┐  ┌──────────────┐  ┌────────────────────────┐  │
│  │ Task Graph  │  │  Dependency  │  │   Checkpoint Engine    │  │
│  │  Registry   │──│   Resolver   │──│  (runtime.Caller())    │  │
│  └─────────────┘  └──────────────┘  └────────────────────────┘  │
│         │                │                      │                │
│         ▼                ▼                      ▼                │
│  ┌─────────────────────────────────────────────────────────┐    │
│  │                   Execution Engine                       │    │
│  │   Sequential │ Parallel (errgroup) │ Context-aware       │    │
│  └─────────────────────────────────────────────────────────┘    │
└───────────────────────────────┬─────────────────────────────────┘
                                │
                                ▼
┌─────────────────────────────────────────────────────────────────┐
│                      Storage Interface                           │
│  ┌──────────────┐  ┌──────────────┐  ┌──────────────────────┐   │
│  │ MemoryStorage│  │ FileStorage  │  │   SQLiteStorage      │   │
│  │  (testing)   │  │  (default)   │  │  (optional, -tags)   │   │
│  └──────────────┘  └──────────────┘  └──────────────────────┘   │
└─────────────────────────────────────────────────────────────────┘
```

## Comparison with Mage

| Feature | Reprise | Mage |
|---------|---------|------|
| Checkpointing | ✅ Automatic | ❌ None |
| Resume from failure | ✅ Built-in | ❌ Manual |
| Dependencies | ✅ Task + Parallel | ✅ Task only |
| Loop iteration | ✅ Scoped iterators | ❌ Manual |
| Type-safe results | ✅ Generics | ❌ N/A |
| CLI generation | ✅ Built-in | ✅ Built-in |
| Magefile required | ❌ No | ✅ Yes |
| External binary | ❌ No | ✅ Yes (mage) |
| Go generate | ❌ Not needed | ✅ Required |
| Context support | ✅ Full | ✅ Full |
| Progress hooks | ✅ Built-in | ❌ None |

**When to use Reprise:**
- Long-running tasks that may fail mid-execution
- Expensive operations you don't want to repeat
- Data pipelines with multiple stages
- Build processes with many independent steps

**When to use Mage:**
- Simple build tasks without checkpointing needs
- Projects already using Mage
- When you prefer the Magefile pattern

## Troubleshooting

### Checkpoints not working

**Symptom**: Functions re-execute even when they should be cached.

**Causes and solutions**:

1. **Not using scoped iterators**: Loops without scoping create unstable keys.
   ```go
   // Wrong: unstable keys
   for _, v := range items {
       reprise.Run(func() error { ... })
   }

   // Right: scoped iteration
   for v := range reprise.Items(r, items) {
       reprise.Run(func() error { ... })
   }
   ```

2. **Code changes**: `runtime.Caller()` uses line numbers, so code changes shift keys.
   - Use `--reset` after significant refactoring
   - Or use explicit scopes: `for range r.V("step1", "step2")`

3. **Wrong storage**: Default package functions use a shared instance.
   ```go
   // Create explicit instance for isolation
   r := reprise.New(reprise.NewMemoryStorage())
   ```

### File locking issues

**Symptom**: `failed to acquire file lock` error.

**Solutions**:
- Ensure only one process uses the checkpoint file
- Use `WithFileLocking()` for multi-process safety
- Check for stale `.lock` files and remove if process crashed

### Memory usage

**Symptom**: High memory usage with large result values.

**Solutions**:
- Use `Run()` instead of `Do()` when you don't need the result
- Enable batch writes: `WithBatchWrites()` + call `Sync()` periodically
- Use SQLite storage for large checkpoint sets

## FAQ

### Can I use reprise for production workloads?

Yes, reprise is designed for production use. Use file locking for multi-process safety and consider SQLite storage for larger workloads.

### How do I invalidate checkpoints when source files change?

Currently, reprise doesn't track file changes. Use `--reset` to clear checkpoints when needed. File tracking is on the roadmap.

### Can I run tasks in parallel?

Yes, use `Parallel()` with `DependsOn()`:
```go
task.DependsOn(reprise.Parallel("build", "lint")).DependsOn("test")
```
Build and lint run concurrently, then test runs after both complete.

### How do I handle transient failures?

Use retry policies:
```go
policy := reprise.ExponentialRetryPolicy(5, time.Second, time.Minute)
err := r.RunWithRetry(policy, func() error {
    return callExternalService()
})
```

### Can I use reprise with context for cancellation?

Yes, use context-aware variants:
```go
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
defer cancel()
err := r.ExecuteCtx(ctx, "long-task")
```

### How do I debug checkpoint issues?

Enable verbose output and use hooks:
```go
r.SetVerbose(true)
r.OnCacheHit(func(key string) { log.Printf("hit: %s", key) })
r.OnCacheMiss(func(key string) { log.Printf("miss: %s", key) })
```

For inspectable storage, use `ListKeys()` to see all stored checkpoints.

### Is reprise thread-safe?

Individual operations (Run, Do, Reset) are thread-safe. However, scoped iterators (V, Items, Keys) are NOT safe for concurrent use from multiple goroutines on the same Reprise instance. For concurrent workloads, use separate instances per goroutine.

## Examples

See the [example](./example) directory for complete examples:
- `ci-pipeline/` - CI/CD pipeline with build, test, deploy
- `data-pipeline/` - Data processing with validation and aggregation
- `custom-storage/` - Implementing a custom storage backend

## License

MIT
