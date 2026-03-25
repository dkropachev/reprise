# Makefile Interop & Task Comparison

This example shows how reprise integrates with Makefiles and compares to Task (taskfile.dev).

## Makefile Integration

Reprise can wrap existing Makefile targets, adding checkpointing without modifying your build:

```go
func Build(r *reprise.Reprise) error {
    return r.Run(func() error {
        // Checkpoint this operation - only re-runs if checkpoints cleared
        return exec.Command("make", "build").Run()
    })
}
```

### Benefits of Wrapping Make

1. **Checkpointing**: Expensive operations are cached across runs
2. **File tracking**: Auto-invalidate when source files change
3. **Resumability**: Failed builds resume from last checkpoint
4. **Gradual adoption**: Keep existing Makefile, add reprise incrementally

### Running the Example

```bash
# First run - executes all stages
go run . all

# Second run - skips completed stages (cached)
go run . all

# Force fresh build
go run . --reset all

# See the example Makefile
cat Makefile.example
```

---

## Comparison: reprise vs Task (taskfile.dev)

| Feature | reprise | Task |
|---------|---------|------|
| **Language** | Go (code) | YAML (config) |
| **Checkpointing** | ✅ Built-in | ❌ None |
| **Resume on failure** | ✅ Yes | ❌ No |
| **File change detection** | ✅ Built-in | ✅ sources/generates |
| **Parallel tasks** | ✅ Yes | ✅ Yes |
| **Dependencies** | ✅ Yes | ✅ Yes |
| **Cross-platform** | ✅ Yes | ✅ Yes |
| **Variable interpolation** | ✅ Go code | ✅ Template syntax |
| **Loops** | ✅ Native Go | ⚠️ Limited |
| **Conditionals** | ✅ Native Go | ⚠️ status/preconditions |

### When to use reprise

- Complex build logic that's hard to express in YAML
- Need checkpointing/resumability for long-running pipelines
- Want to leverage Go's type system and tooling
- Iterating over dynamic data (maps, slices) with stable keys
- Build system is already in Go

### When to use Task

- Simple task automation
- Team prefers YAML configuration
- Don't need checkpointing
- Want a standalone tool (no Go required to run)

### Equivalent Examples

**Task (Taskfile.yml):**
```yaml
version: '3'

tasks:
  build:
    deps: [generate]
    cmds:
      - go build -o bin/server ./cmd/server
      - go build -o bin/client ./cmd/client
    sources:
      - '**/*.go'
    generates:
      - bin/server
      - bin/client

  generate:
    cmds:
      - go generate ./...
    sources:
      - '**/*.go'
    generates:
      - '**/*_gen.go'

  test:
    deps: [build]
    cmds:
      - go test ./...
```

**reprise (main.go):**
```go
func main() {
    storage, _ := reprise.NewFileStorage(".reprise.json",
        reprise.WithFileTracking())
    r := reprise.New(storage)

    r.Main(
        r.Task("generate", "Run code generation", Generate),
        r.Task("build", "Build binaries", Build).DependsOn("generate"),
        r.Task("test", "Run tests", Test).DependsOn("build"),
    )
}

func Build(r *reprise.Reprise) error {
    for target := range reprise.V(r, "server", "client") {
        if err := r.Run(func() error {
            return exec.Command("go", "build", "-o", "bin/"+target, "./cmd/"+target).Run()
        }); err != nil {
            return err
        }
    }
    return nil
}
```

### Key Differences

1. **Checkpointing**: reprise tracks which operations completed; Task only tracks file timestamps
2. **Resumability**: reprise can resume from any checkpoint; Task re-runs entire task
3. **Loops**: reprise has native Go loops with stable checkpoint keys; Task requires workarounds
4. **Error handling**: reprise has full Go error handling; Task has limited error control

### Migration Path

1. Start with Task for simple automation
2. As complexity grows, convert to reprise
3. Or: keep both - use Task for simple tasks, reprise for complex pipelines
