# Reprise - Execution Plan

## Overview

Reprise is a well-structured, production-ready Go library for resumable task execution with automatic checkpointing (~7,500 LOC across 20 files). The codebase is largely complete with comprehensive test coverage (85+ tests) and good documentation.

This document outlines remaining work items organized by priority.

---

## Priority 1: Critical Issues

### 1.1 Module Path Configuration ✅
**File:** `go.mod`
**Status:** COMPLETED - Updated to `github.com/dkropachev/ai-planner/reprise`

**Tasks:**
- [x] Decide on final module path
- [x] Update all import references if path changes

### 1.2 Go Version Compatibility ✅
**File:** `go.mod`
**Status:** COMPLETED - Go 1.24.0 is available and tests pass

**Tasks:**
- [x] Verify Go 1.24 availability
- [ ] Test with Go 1.22/1.23 for broader compatibility (optional - iter.Seq requires Go 1.23+)

---

## Priority 2: Missing Features

### 2.1 File Change Detection ✅
**File:** `storage_file.go`
**Status:** COMPLETED
**Description:** Auto-invalidate checkpoints when source files change.

**Tasks:**
- [x] Design file hash tracking strategy (per-checkpoint or global) - Per-checkpoint SHA-256 hash stored with each entry
- [x] Implement `FileHashStorage` wrapper or extend existing storage - Extended FileStorage with SourceHash field
- [x] Add `WithFileTracking()` option
- [x] Update `Get()` to compare file hashes before returning cached values
- [x] Add tests for file change scenarios

### 2.2 CleanupExpired for FileStorage ✅
**Files:** `storage_file.go`, `storage_sqlite.go`
**Status:** COMPLETED

**Tasks:**
- [x] Add `CleanupExpired() (int, error)` method to FileStorage
- [x] Remove expired entries during cleanup
- [x] Add tests for FileStorage TTL cleanup

### 2.3 Scheduled Cleanup ✅
**Description:** Automatic background cleanup of expired entries.
**Status:** COMPLETED

**Tasks:**
- [x] Add `WithAutoCleanup(interval time.Duration)` option
- [x] Implement background goroutine for periodic cleanup
- [x] Ensure proper shutdown via `Close()`

---

## Priority 3: Enhancements

### 3.1 Checkpoint Compression ✅
**Description:** Compress large checkpoint data to reduce storage.
**Status:** COMPLETED

**Tasks:**
- [x] Add `WithCompression()` option
- [x] Implement gzip compression for data > threshold
- [x] Add compression metadata to entry format (Compressed field)
- [x] Maintain backward compatibility with uncompressed data

### 3.2 Improved Error Context ✅
**Files:** Various
**Status:** COMPLETED - Already well-implemented with fmt.Errorf and %w wrapping

**Tasks:**
- [x] Wrap storage errors with operation context
- [x] Add checkpoint key to all error messages
- [x] Consider using `errors.Join` for multi-error scenarios

---

## Priority 4: Code Quality

### 4.1 Thread-Safety Documentation ✅
**File:** `reprise.go`, `doc.go`
**Status:** COMPLETED

**Tasks:**
- [x] Add package-level thread-safety documentation
- [ ] Consider adding `-race` flag to CI tests (optional)
- [x] Document which operations require exclusive access

### 4.2 Iterator Performance ✅
**Files:** `iterators.go`
**Status:** COMPLETED

**Tasks:**
- [x] Optimize key sorting - pre-compute string representations once per key
- [x] Add benchmarks for map iterator performance (BenchmarkIteratorKeysLargeMap, etc.)
- [ ] Document performance characteristics in doc.go (optional)

### 4.3 Context Propagation ✅
**File:** `reprise.go`
**Status:** COMPLETED - Context is checked at all critical points

**Analysis:**
Context is already checked before work starts and while waiting for concurrent
operations. Storage operations are synchronous and fast (local file/memory), so
context propagation to storage would add complexity without significant benefit.
Adding context to Storage interface would be a breaking change (v2).

**Tasks:**
- [x] Audit all storage calls for context support (context checked before/after)
- [ ] Add context variants to storage interface (deferred to v2, breaking change)
- [x] Ensure cancellation is respected throughout call chain

### 4.4 Test Coverage Gaps ✅
**Description:** Identify and fill test coverage gaps.
**Status:** COMPLETED - Coverage at 64.1%

**Tasks:**
- [x] Run `go test -coverprofile` and analyze
- [x] Add tests for edge cases (GetByKey, TTL expiration, closed storage)
- [ ] Add fuzz tests for key generation (optional)
- [ ] Test behavior under memory pressure (optional)

---

## Priority 5: Documentation

### 5.1 Architecture Documentation ✅
**Status:** COMPLETED

**Tasks:**
- [x] Add ASCII diagrams explaining checkpoint flow
- [x] Document scope stack lifecycle
- [x] Add sequence diagrams for common operations (checkpoint flow)

### 5.2 Migration Guide ✅
**Status:** COMPLETED

**Tasks:**
- [x] Document migration from Mage
- [x] Provide side-by-side examples
- [x] List common gotchas

### 5.3 Best Practices Guide ✅
**Status:** COMPLETED

**Tasks:**
- [x] Document when to use `Run()` vs `Do()`
- [x] Explain scope key stability
- [x] Document storage selection criteria
- [x] Provide production deployment checklist

---

## Priority 6: Examples & Integrations

### 6.1 Additional Examples ✅
**Directory:** `example/`
**Status:** COMPLETED

**Tasks:**
- [x] Add database migration example
- [x] Add multi-stage Docker build example

### 6.2 Integration with Popular Tools ✅
**Status:** COMPLETED

**Tasks:**
- [x] Makefile interop example
- [x] Task (taskfile.dev) comparison

---

## Implementation Order

Recommended execution sequence:

1. **Week 1:** Priority 1 (Critical Issues)
   - Resolve module path
   - Verify Go version compatibility

2. **Week 2:** Priority 2.2-2.3 (Quick Wins)
   - Add CleanupExpired to FileStorage
   - Add scheduled cleanup option

3. **Week 3-4:** Priority 2.1 (File Change Detection)
   - Design and implement file tracking
   - This is a significant feature addition

4. **Ongoing:** Priority 3-6
   - Tackle based on user feedback and needs

---

## Code Locations Reference

| Component | File | Lines |
|-----------|------|-------|
| Core Engine | `reprise.go` | 1-1447 |
| CLI | `cli.go` | 1-217 |
| Storage Interface | `storage.go` | 1-86 |
| File Storage | `storage_file.go` | 1-357 |
| SQLite Storage | `storage_sqlite.go` | 1-445 |
| Memory Storage | `storage_memory.go` | 1-185 |
| Iterators | `iterators.go` | 1-296 |
| Default Instance | `default.go` | 1-145 |
| Package Docs | `doc.go` | 1-142 |

---

## Notes

- No existing TODO/FIXME comments in codebase
- All 85+ tests are passing (verify with `go test ./...`)
- Benchmarks available in `reprise_benchmark_test.go`
- SQLite support requires build tag: `go build -tags sqlite`
