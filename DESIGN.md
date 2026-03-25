# Reprise: Resumable Task Execution for Go

A lightweight, Mage-like build/task automation library with automatic checkpointing and resume-from-failure capability.

*Reprise* - repeat the theme, pick up where you left off.

## Overview

Reprise provides a clean API for defining multi-step tasks that can automatically resume from the last failed step. It uses runtime stack traces to identify execution points, eliminating the need for manual step naming.

## Key Features

- **Automatic Checkpointing**: Uses `runtime.Caller()` to identify code locations
- **Resume from Failure**: Re-running picks up where it left off
- **Loop Support**: Iterator-based scoping for loops with stable keys
- **Zero Configuration**: Just wrap your functions with `Do()` or `Run()`
- **Type-Safe Results**: Generic `Do[T]()` preserves return types across restarts
- **Nested Scopes**: Loop variables stack automatically for nested iterations
- **Pluggable Storage**: Swap storage backends without changing execution code

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                        User Code                            │
│    reprise.Run(fn)    reprise.Do(fn)    reprise.V(...)     │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                        Reprise                              │
│  - Tracks active loop scopes                                │
│  - Manages call counters                                    │
│  - Coordinates execution flow                               │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                    Storage Interface                        │
│  - Key generation (format owned by storage)                 │
│  - Result persistence                                       │
│  - Cache lookup                                             │
└─────────────────────────────────────────────────────────────┘
                              │
              ┌───────────────┼───────────────┐
              ▼               ▼               ▼
        ┌──────────┐   ┌──────────┐   ┌──────────┐
        │  File    │   │  Memory  │   │  SQLite  │
        │ Storage  │   │ Storage  │   │ Storage  │
        └──────────┘   └──────────┘   └──────────┘
```

## Storage Layer

### Interface

```go
// Location represents a point in code execution
type Location struct {
    File   string   // Source file path
    Line   int      // Line number
    Scopes []string // Active loop scopes (e.g., ["dev", "api"])
    Index  int      // Call counter for this location+scopes
}

// Storage handles checkpoint persistence and key generation
type Storage interface {
    // MakeKey generates a storage key from execution location
    // Key format is owned by the storage implementation
    MakeKey(loc Location) string

    // Get retrieves cached result, returns nil if not found
    // Use the second return value to check existence (replaces Has())
    Get(loc Location) ([]byte, bool)

    // Set stores a result for this location
    Set(loc Location, data []byte) error

    // Reset clears all checkpoints
    Reset() error

    // Close releases any resources
    Close() error
}

// InspectableStorage extends Storage with inspection capabilities
// for debugging and tooling. Use DeleteKey for selective deletion.
type InspectableStorage interface {
    Storage
    ListKeys() []string
    GetByKey(key string) ([]byte, bool)
    DeleteKey(key string) (bool, error)
}
```

### File Storage (Default) ✅ MVP

Stores checkpoints in a JSON file with human-readable keys.

```go
type FileStorage struct {
    path string
    data map[string][]byte
    mu   sync.RWMutex
}

func NewFileStorage(path string) *FileStorage
```

**Key Format**: `{file}:{line}[{scope1}][{scope2}]#{index}`

Example: `/home/user/build.go:42[prod][api]#0`

**File Format** (`.reprise.json`):
```json
{
  "/home/user/build.go:12#0": "bnVsbA==",
  "/home/user/build.go:18[api]#0": "bnVsbA==",
  "/home/user/build.go:25[api]#0": "InYxLjIuMyI="
}
```

Values are base64-encoded JSON.

### Memory Storage (Testing) ✅ MVP

In-memory storage for unit tests.

```go
type MemoryStorage struct {
    data map[string][]byte
    mu   sync.RWMutex
}

func NewMemoryStorage() *MemoryStorage
```

**Key Format**: Same as FileStorage.

### SQLite Storage (Persistent) 📋 Future

For larger projects or when atomic writes matter.

```go
type SQLiteStorage struct {
    db *sql.DB
}

func NewSQLiteStorage(path string) (*SQLiteStorage, error)
```

**Key Format**: Composite key stored as separate columns.

**Schema**:
```sql
CREATE TABLE checkpoints (
    file   TEXT NOT NULL,
    line   INTEGER NOT NULL,
    scopes TEXT NOT NULL,  -- JSON array
    idx    INTEGER NOT NULL,
    data   BLOB,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (file, line, scopes, idx)
);
```

### Custom Storage 📋 Future

Implement the interface for custom backends:

```go
// Redis example
type RedisStorage struct {
    client *redis.Client
    prefix string
}

func (r *RedisStorage) MakeKey(loc Location) string {
    // Custom key format for Redis
    return fmt.Sprintf("%s:%s:%d:%s:#%d",
        r.prefix,
        filepath.Base(loc.File),
        loc.Line,
        strings.Join(loc.Scopes, ":"),
        loc.Index,
    )
}
```

## Reprise Core

### The Unified Model

Tasks and steps are the same thing - checkpointed operations. A Task is just a named step with CLI exposure and dependency support.

```
┌─────────────────────────────────────────────────────────────┐
│                          CLI                                │
│  ./build deploy  →  parse args  →  resolve deps            │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                     Task Graph                              │
│  generate → build → test → deploy                          │
│  (each task is a named scope)                              │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                   Checkpoint Engine                         │
│  Tasks = scopes     Steps = checkpoints                    │
│  [generate]#0       [build][api]#0                         │
│  [test]#0           [deploy][staging]#0                    │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                       Storage                               │
└─────────────────────────────────────────────────────────────┘
```

### Reprise Struct

```go
type Reprise struct {
    storage    Storage
    tasks      map[string]*Task
    scopes     []string          // active scopes (task names + loop vars)
    callCount  map[string]int
    mu         sync.Mutex
}

// New creates a reprise instance with the given storage
func New(storage Storage) *Reprise

// Default creates a reprise instance with file storage in current directory
func Default() *Reprise
```

### Task Definition

Tasks are named scopes that integrate with CLI and dependencies:

```go
type Task struct {
    Name        string
    Description string
    Fn          func() error
    Deps        []string
    r           *Reprise  // back-reference to parent
}

// Task creates a new task (named scope with CLI exposure)
func (r *Reprise) Task(name, description string, fn func() error) *Task

// DependsOn specifies tasks that must complete before this one
func (t *Task) DependsOn(names ...string) *Task
```

When a task runs, it:
1. Pushes its name onto the scope stack
2. Executes the function (which may call `Run()`, `Do()`, loops, etc.)
3. All checkpoints inside are scoped: `[taskname][loopvar]#n`
4. Pops the scope when done

### Execution Functions

```go
// Run executes fn with checkpointing (uses current scope)
func (r *Reprise) Run(fn func() error) error

// Do executes fn and caches the result
func (r *Reprise) Do[T any](fn func() (T, error)) (T, error)

// Reset clears all checkpoints
func (r *Reprise) Reset() error
```

### Package-Level API

```go
var defaultInstance = Default()

// Task registers a task on the default instance
func Task(name, description string, fn func() error) *Task {
    return defaultInstance.Task(name, description, fn)
}

// Run checkpoints on the default instance
func Run(fn func() error) error {
    return defaultInstance.Run(fn)
}

// Do checkpoints with result on the default instance
func Do[T any](fn func() (T, error)) (T, error) {
    return defaultInstance.Do(fn)
}

// V creates a scoped iterator on the default instance
func V(vals ...string) iter.Seq[string] {
    return defaultInstance.V(vals...)
}

// Main runs the CLI with registered tasks
func Main(tasks ...*Task)

// Configure changes the default instance's storage
func Configure(storage Storage)
```

### CLI Integration

```go
// Main parses CLI args and runs the requested task
func Main(tasks ...*Task)
```

**CLI Flags:**

| Flag | Description |
|------|-------------|
| `<task>` | Run the specified task |
| (none) | List all tasks |
| `-h`, `--help` | Show help |
| `--reset` | Clear checkpoints before running |
| `--from <task>` | Skip tasks before this one |
| `--dry-run` | Show what would run without executing |
| `-v`, `--verbose` | Verbose output |

### Complete Example

```go
// build.go
package main

import (
    "os"
    "os/exec"
    "github.com/user/reprise"
)

func main() {
    reprise.Main(
        reprise.Task("generate", "Run code generation", Generate),
        reprise.Task("build", "Build all services", Build).DependsOn("generate"),
        reprise.Task("test", "Run tests", Test).DependsOn("build"),
        reprise.Task("deploy", "Deploy to production", Deploy).DependsOn("test"),
        reprise.Task("clean", "Remove artifacts and reset", Clean),
    )
}

func Generate() error {
    // Checkpoint: [generate]#0
    return reprise.Run(func() error {
        return sh("go", "generate", "./...")
    })
}

func Build() error {
    for svc := range reprise.V("api", "worker", "gateway") {
        // Checkpoints: [build][api]#0, [build][worker]#0, [build][gateway]#0
        if err := reprise.Run(func() error {
            return sh("go", "build", "-o", "bin/"+svc, "./cmd/"+svc)
        }); err != nil {
            return err
        }
    }
    return nil
}

func Test() error {
    // Checkpoint: [test]#0
    return reprise.Run(func() error {
        return sh("go", "test", "./...")
    })
}

func Deploy() error {
    for env := range reprise.V("staging", "production") {
        // Checkpoints: [deploy][staging]#0, [deploy][production]#0
        if err := reprise.Run(func() error {
            return sh("kubectl", "apply", "-f", "k8s/"+env+"/")
        }); err != nil {
            return err
        }
    }
    return nil
}

func Clean() error {
    reprise.Reset()
    return sh("rm", "-rf", "bin/")
}

func sh(cmd string, args ...string) error {
    c := exec.Command(cmd, args...)
    c.Stdout = os.Stdout
    c.Stderr = os.Stderr
    return c.Run()
}
```

### CLI Output

```bash
$ go build -o build .

$ ./build
Tasks:
  generate  Run code generation
  build     Build all services
  test      Run tests
  deploy    Deploy to production
  clean     Remove artifacts and reset

$ ./build deploy
→ [generate]
  → [generate]#0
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
→ [generate]
  ✓ [generate]#0 (cached)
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

$ ./build --reset deploy  # fresh run, no cache
$ ./build --from test     # skip generate and build
$ ./build --dry-run deploy  # show execution plan
```

### Dependency Resolution

Dependencies are resolved via topological sort:

```go
reprise.Task("deploy", "...", Deploy).DependsOn("build", "test")
reprise.Task("build", "...", Build).DependsOn("generate")
reprise.Task("test", "...", Test).DependsOn("build")

// Running "deploy" executes: generate → build → test → deploy
```

Circular dependencies are detected and reported as errors.

### Parallel Dependencies 📋 Future

```go
// Future: run build and lint in parallel, then test
reprise.Task("ci", "Run CI pipeline", CI).
    DependsOn(reprise.Parallel("build", "lint")).
    DependsOn("test")
```

### Instance API (Custom Storage)

```go
r := reprise.New(reprise.NewSQLiteStorage("build.db"))

r.Task("build", "Build", func() error {
    for svc := range r.V("api", "worker") {
        if err := r.Run(func() error {
            return sh("go", "build", "-o", "bin/"+svc, "./cmd/"+svc)
        }); err != nil {
            return err
        }
    }
    return nil
})

r.Main()
```

## Iterators

Iterators push scopes onto the stack. All `Run()`/`Do()` calls inside inherit the scope.

### Slice Iteration

```go
// Inline string values
for svc := range reprise.V("api", "worker", "gateway") {
    // Scopes: [api], [worker], [gateway]
    reprise.Run(func() error {
        return sh("go", "build", "-o", "bin/"+svc, "./cmd/"+svc)
    })
}

// From existing slice
services := []string{"api", "worker", "gateway"}
for svc := range reprise.Items(services) {
    reprise.Run(func() error { return build(svc) })
}

// With index
for i, svc := range reprise.Indexed(services) {
    reprise.Run(func() error { return build(i, svc) })
}
```

### Map Iteration

```go
versions := map[string]string{"go": "1.23", "node": "20"}

for name := range reprise.Keys(versions) { ... }
for ver := range reprise.Values(versions) { ... }
for name, ver := range reprise.All(versions) { ... }
```

### Nested Scopes

Scopes stack automatically - tasks, loops, everything:

```go
// Inside task "deploy":
for env := range reprise.V("dev", "prod") {
    for svc := range reprise.V("api", "worker") {
        // Full scope: [deploy][dev][api], [deploy][dev][worker], etc.
        reprise.Run(func() error {
            return deploy(env, svc)
        })
    }
}
```

### Wrapping Custom Iterators

```go
import ("maps"; "slices")

for v := range reprise.Wrap(slices.Values(mySlice)) { ... }
for k, v := range reprise.Wrap2(maps.All(myMap)) { ... }
```

### Custom Scope Keys

When `fmt.Sprint()` isn't suitable:

```go
type BuildTarget struct { Name, OS, Arch string }

targets := []BuildTarget{{"linux-amd64", "linux", "amd64"}, ...}

for t := range reprise.SliceBy(targets, func(t BuildTarget) string { return t.Name }) {
    // Scope: [linux-amd64] instead of [{linux-amd64 linux amd64}]
    reprise.Run(func() error { return build(t) })
}
```

## API Reference

### Storage Functions

| Function | Description | Status |
|----------|-------------|--------|
| `NewFileStorage(path string) *FileStorage` | Create file-based storage | ✅ MVP |
| `NewMemoryStorage() *MemoryStorage` | Create in-memory storage (testing) | ✅ MVP |
| `NewSQLiteStorage(path string) (*SQLiteStorage, error)` | Create SQLite storage | 📋 Future |

### Reprise Functions

| Function | Description | Status |
|----------|-------------|--------|
| `New(storage Storage) *Reprise` | Create instance with custom storage | ✅ MVP |
| `Default() *Reprise` | Create instance with default file storage | ✅ MVP |
| `Configure(storage Storage)` | Change default instance's storage | ✅ MVP |
| `Task(name, desc, fn) *Task` | Define a named task (scope) | ✅ MVP |
| `(*Task) DependsOn(...string) *Task` | Declare task dependencies | ✅ MVP |
| `Main(tasks ...*Task)` | CLI entry point | ✅ MVP |
| `Run(fn func() error) error` | Execute with checkpointing | ✅ MVP |
| `Do[T](fn func() (T, error)) (T, error)` | Execute and cache result | ✅ MVP |
| `Reset() error` | Clear all checkpoints | ✅ MVP |

### Slice Iterators

| Function | Description |
|----------|-------------|
| `V(vals ...string) iter.Seq[string]` | Inline string values |
| `Items[T](s []T) iter.Seq[T]` | Slice values |
| `Indexed[T](s []T) iter.Seq2[int, T]` | Slice with index |
| `Slice[T](s []T) iter.Seq[T]` | Alias for Items |
| `SliceBy[T](s []T, keyFn func(T) string) iter.Seq[T]` | Custom scope key |

### Map Iterators

| Function | Description |
|----------|-------------|
| `Keys[K, V](m map[K]V) iter.Seq[K]` | Map keys |
| `Values[K, V](m map[K]V) iter.Seq[V]` | Map values |
| `All[K, V](m map[K]V) iter.Seq2[K, V]` | Map key-value pairs |

### Generic Wrappers

| Function | Description |
|----------|-------------|
| `Wrap[T](it iter.Seq[T]) iter.Seq[T]` | Wrap any single-value iterator |
| `Wrap2[K, V](it iter.Seq2[K, V]) iter.Seq2[K, V]` | Wrap any key-value iterator |

## Thread Safety

All operations are mutex-protected. The library is safe for concurrent use, though typical build scripts run sequentially.

## Limitations

1. **Serializable Results**: Return values must be JSON-serializable
2. **Stable Code Layout**: Moving code to different lines invalidates checkpoints
3. **Single Process**: Default file storage is not designed for concurrent processes (use SQLite for that)
4. **Loop Order Sensitivity**: For `V()` and `Items()`, changing iteration order may cause cache misses (use `SliceBy()` with stable keys for order-independent caching)

## Testing

Use MemoryStorage for unit tests:

```go
func TestBuildPipeline(t *testing.T) {
    r := reprise.New(reprise.NewMemoryStorage())

    callCount := 0
    err := r.Run(func() error {
        callCount++
        return nil
    })

    require.NoError(t, err)
    require.Equal(t, 1, callCount)

    // Second run should be cached
    err = r.Run(func() error {
        callCount++
        return nil
    })

    require.NoError(t, err)
    require.Equal(t, 1, callCount) // Still 1, was cached
}
```

## Implementation Plan

### MVP (Phase 1) ✅

1. **Storage Interface** (`storage.go`)
   - `Location` struct
   - `Storage` interface

2. **Memory Storage** (`storage_memory.go`)
   - In-memory map implementation
   - For testing

3. **File Storage** (`storage_file.go`)
   - JSON file persistence
   - Human-readable key format

4. **Reprise Core** (`reprise.go`)
   - `Reprise` struct (unified scope + checkpoint tracking)
   - `Task()` registration (named scopes)
   - `DependsOn()` chaining
   - `Do[T]()` and `Run()` checkpointing
   - Dependency resolution (topological sort)
   - Circular dependency detection

5. **Iterator Support** (`iterators.go`)
   - `V()`, `Items()`, `Indexed()`
   - `Keys()`, `Values()`, `All()`
   - `Wrap()`, `Wrap2()`
   - `SliceBy()`

6. **CLI** (`cli.go`)
   - `Main()` entry point
   - `--reset`, `--from`, `--dry-run`, `-v` flags
   - Task listing and help

7. **Package-Level API** (`default.go`)
   - Default instance
   - `Configure()` function
   - Package-level `Task()`, `Run()`, `Do()`, `V()`, etc.

### Future (Phase 2) 📋

- SQLite Storage
- Redis Storage
- TTL/Expiration
- File change tracking (invalidate on source change)
- Parallel dependencies (`Parallel("build", "lint")`)
- Metrics/Tracing

## Future Considerations

- **TTL/Expiration**: Storage-level option to auto-invalidate old checkpoints
- **Dependency Tracking**: Invalidate when source files change (hash-based)
- **Parallel Execution**: Support for concurrent step execution with proper locking
- **Remote Storage**: Redis, S3, or other distributed storage backends
- **Verbose/Quiet Modes**: Configurable output levels via reprise options
- **Metrics/Tracing**: Hook into observability systems
