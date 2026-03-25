package reprise

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

// ErrClosed is returned when an operation is attempted on a closed Reprise instance.
// This is the base error for all "closed" errors. Use errors.Is() to check for it.
var ErrClosed = errors.New("reprise: instance has been closed")

// HookEvent represents the type of event for callbacks
type HookEvent int

const (
	// EventCacheHit is triggered when a cached result is found
	EventCacheHit HookEvent = iota
	// EventCacheMiss is triggered when no cached result is found
	EventCacheMiss
	// EventExecuteStart is triggered before executing a function
	EventExecuteStart
	// EventExecuteEnd is triggered after executing a function
	EventExecuteEnd
)

// HookInfo contains information about a hook event
type HookInfo struct {
	Event    HookEvent
	Key      string        // checkpoint key
	Duration time.Duration // execution duration (only for EventExecuteEnd)
	Error    error         // error if any (only for EventExecuteEnd)
}

// Hook is a callback function that receives hook information
type Hook func(HookInfo)

// Progress represents the current execution progress.
// It is passed to progress callbacks registered with OnProgress.
type Progress struct {
	Total       int           // Total number of tasks to execute
	Completed   int           // Number of tasks completed so far
	Current     string        // Name of the currently executing task (empty if none)
	CurrentStep int           // Current step in the execution plan (0-indexed)
	TotalSteps  int           // Total number of steps in the plan
	StartTime   time.Time     // When execution started
	Elapsed     time.Duration // Time elapsed since start
}

// ProgressHook is a callback function for progress updates
type ProgressHook func(Progress)

// Reprise is the core checkpoint and task execution engine.
//
// Thread Safety: While individual operations (Run, Do, Reset, etc.) are thread-safe,
// scoped operations (V, Items, Keys, etc.) are NOT safe for concurrent use from
// multiple goroutines on the same Reprise instance. The scope stack is shared across
// all goroutines, so concurrent scope operations will corrupt each other's state.
// For concurrent workloads, use separate Reprise instances per goroutine.
type Reprise struct {
	storage       Storage
	tasks         map[string]*TaskDef
	scopes        []string                 // active scopes (task names + loop vars)
	callCount     map[string]int           // call counter per scope+file:line
	inProgress    map[string]chan struct{} // locations currently being executed
	mu            sync.RWMutex
	verbose       bool
	closed        bool                     // true after Close() has been closed
	output        io.Writer                // output for DryRun and verbose messages (default: os.Stdout)
	hooks         []Hook                   // registered hooks for cache hit/miss/execute events
	progressHooks []ProgressHook           // registered progress hooks
	logger        *slog.Logger             // structured logger (nil = no logging, use SetLogger to enable)
}

// ParallelGroup represents a group of tasks that can run concurrently.
// Use Parallel() to create a ParallelGroup.
type ParallelGroup struct {
	Tasks []string
}

// Parallel creates a group of tasks that can run concurrently.
// Use with DependsOn to specify that the listed tasks can run in parallel:
//
//	reprise.Task("ci", "Run CI", CI).
//		DependsOn(reprise.Parallel("build", "lint")).
//		DependsOn("test")
func Parallel(names ...string) ParallelGroup {
	return ParallelGroup{Tasks: names}
}

// DepSpec represents a dependency specification which can be either
// a single sequential task or a group of parallel tasks.
type DepSpec struct {
	Tasks    []string // task names (if len > 1 and Parallel is true, they run concurrently)
	Parallel bool     // if true, tasks can run in parallel
}

// TaskDef represents a named, CLI-exposed task with dependencies
type TaskDef struct {
	Name        string
	Description string
	Fn          func() error
	Deps        []string   // legacy: sequential dependencies (for backwards compatibility)
	DepSpecs    []DepSpec  // structured dependencies (takes precedence over Deps if non-empty)
	r           *Reprise
}

// New creates a new Reprise instance with the given storage.
// Panics if storage is nil.
func New(storage Storage) *Reprise {
	if storage == nil {
		panic("reprise: New called with nil storage")
	}
	return &Reprise{
		storage:    storage,
		tasks:      make(map[string]*TaskDef),
		scopes:     nil,
		callCount:  make(map[string]int),
		inProgress: make(map[string]chan struct{}),
	}
}

// Default creates a Reprise instance with file storage in current directory.
// Panics if the checkpoint file exists but is corrupted.
func Default() *Reprise {
	storage, err := NewFileStorage(".reprise.json")
	if err != nil {
		panic(fmt.Sprintf("failed to initialize file storage: %v", err))
	}
	return New(storage)
}

// SetVerbose enables or disables verbose output
func (r *Reprise) SetVerbose(v bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.verbose = v
}

// isVerbose returns the current verbose setting (thread-safe)
func (r *Reprise) isVerbose() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.verbose
}

// SetOutput sets the writer for DryRun and verbose output.
// If w is nil, os.Stdout is used.
func (r *Reprise) SetOutput(w io.Writer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.output = w
}

// getOutput returns the configured output writer (thread-safe)
func (r *Reprise) getOutput() io.Writer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.output == nil {
		return os.Stdout
	}
	return r.output
}

// OnHook registers a callback that is called on cache and execution events.
// Multiple hooks can be registered and will be called in order.
// Hooks are called synchronously, so they should be fast.
func (r *Reprise) OnHook(hook Hook) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks = append(r.hooks, hook)
}

// OnCacheHit registers a callback for cache hit events.
// This is a convenience wrapper around OnHook.
func (r *Reprise) OnCacheHit(fn func(key string)) {
	r.OnHook(func(info HookInfo) {
		if info.Event == EventCacheHit {
			fn(info.Key)
		}
	})
}

// OnCacheMiss registers a callback for cache miss events.
// This is a convenience wrapper around OnHook.
func (r *Reprise) OnCacheMiss(fn func(key string)) {
	r.OnHook(func(info HookInfo) {
		if info.Event == EventCacheMiss {
			fn(info.Key)
		}
	})
}

// OnExecute registers a callback for function execution events.
// Called after execution with duration and any error.
// This is a convenience wrapper around OnHook.
func (r *Reprise) OnExecute(fn func(key string, duration time.Duration, err error)) {
	r.OnHook(func(info HookInfo) {
		if info.Event == EventExecuteEnd {
			fn(info.Key, info.Duration, info.Error)
		}
	})
}

// OnProgress registers a callback for progress updates during task execution.
// The callback is called:
// - Before each task starts (Current is set to the task name)
// - After each task completes (Completed is incremented)
// Multiple callbacks can be registered and will be called in order.
func (r *Reprise) OnProgress(fn ProgressHook) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progressHooks = append(r.progressHooks, fn)
}

// callHooks calls all registered hooks with the given info
func (r *Reprise) callHooks(info HookInfo) {
	r.mu.RLock()
	hooks := r.hooks
	r.mu.RUnlock()
	for _, hook := range hooks {
		hook(info)
	}
}

// callProgressHooks calls all registered progress hooks with the given progress
func (r *Reprise) callProgressHooks(p Progress) {
	r.mu.RLock()
	hooks := r.progressHooks
	r.mu.RUnlock()
	for _, hook := range hooks {
		hook(p)
	}
}

// SetLogger sets the structured logger for this instance.
// Pass nil to disable structured logging.
// When a logger is set, it replaces verbose output for checkpoint operations.
func (r *Reprise) SetLogger(logger *slog.Logger) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logger = logger
}

// getLogger returns the configured logger (thread-safe)
func (r *Reprise) getLogger() *slog.Logger {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.logger
}

// logDebug logs at debug level if logger is configured
func (r *Reprise) logDebug(msg string, args ...any) {
	if logger := r.getLogger(); logger != nil {
		logger.Debug(msg, args...)
	}
}

// logInfo logs at info level if logger is configured
func (r *Reprise) logInfo(msg string, args ...any) {
	if logger := r.getLogger(); logger != nil {
		logger.Info(msg, args...)
	}
}

// logWarn logs at warn level if logger is configured
func (r *Reprise) logWarn(msg string, args ...any) {
	if logger := r.getLogger(); logger != nil {
		logger.Warn(msg, args...)
	}
}

// logError logs at error level if logger is configured
func (r *Reprise) logError(msg string, args ...any) {
	if logger := r.getLogger(); logger != nil {
		logger.Error(msg, args...)
	}
}

// Task creates a new task (named scope with CLI exposure).
// Panics if name is empty, fn is nil, or the instance is closed.
func (r *Reprise) Task(name, description string, fn func() error) *TaskDef {
	if name == "" {
		panic("reprise: Task name cannot be empty")
	}
	if fn == nil {
		panic("reprise: Task function cannot be nil")
	}
	t := &TaskDef{
		Name:        name,
		Description: description,
		Fn:          fn,
		r:           r,
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		panic("reprise: Task called on closed instance")
	}
	r.tasks[name] = t
	r.mu.Unlock()
	return t
}

// DependsOn specifies tasks that must complete before this one.
// Accepts either task names (strings) or a ParallelGroup for concurrent execution.
// Thread-safe: can be called concurrently with other operations.
//
// Usage:
//
//	// Sequential dependencies (each task runs after the previous completes):
//	task.DependsOn("build", "test")
//
//	// Parallel dependencies (tasks run concurrently):
//	task.DependsOn(reprise.Parallel("build", "lint"))
//
//	// Mixed (build and lint run in parallel, then test runs):
//	task.DependsOn(reprise.Parallel("build", "lint")).DependsOn("test")
func (t *TaskDef) DependsOn(deps ...any) *TaskDef {
	t.r.mu.Lock()
	defer t.r.mu.Unlock()

	for _, dep := range deps {
		switch d := dep.(type) {
		case string:
			// Single sequential dependency
			t.DepSpecs = append(t.DepSpecs, DepSpec{Tasks: []string{d}, Parallel: false})
		case ParallelGroup:
			// Parallel group of dependencies
			if len(d.Tasks) > 0 {
				t.DepSpecs = append(t.DepSpecs, DepSpec{Tasks: d.Tasks, Parallel: true})
			}
		default:
			panic(fmt.Sprintf("reprise: DependsOn accepts only string or ParallelGroup, got %T", dep))
		}
	}

	return t
}

// Run executes fn with checkpointing
func (r *Reprise) Run(fn func() error) error {
	_, err := doWithSkip(r, 2, func() (struct{}, error) {
		return struct{}{}, fn()
	})
	return err
}

// DoWith executes fn and caches the result using the given Reprise instance.
// For the default instance, use the package-level Do() function instead.
func DoWith[T any](r *Reprise, fn func() (T, error)) (T, error) {
	return doWithSkip(r, 2, fn)
}

// RunCtx executes fn with checkpointing and context support.
// Returns ctx.Err() if the context is cancelled before or during execution.
func (r *Reprise) RunCtx(ctx context.Context, fn func(context.Context) error) error {
	_, err := doWithSkipCtx(r, ctx, 2, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, fn(ctx)
	})
	return err
}

// DoWithCtx executes fn and caches the result with context support.
// Returns ctx.Err() if the context is cancelled before or during execution.
func DoWithCtx[T any](r *Reprise, ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	return doWithSkipCtx(r, ctx, 2, fn)
}

// doWithSkipCtx is the context-aware implementation of Do with configurable stack skip
func doWithSkipCtx[T any](r *Reprise, ctx context.Context, skip int, fn func(context.Context) (T, error)) (T, error) {
	// Check context before doing any work
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}

	// Lock must be held while reading counter and checking cache to prevent
	// race conditions where two goroutines read the same counter value
	r.mu.Lock()

	// Check if instance has been closed
	if r.closed {
		r.mu.Unlock()
		var zero T
		return zero, ErrClosed
	}

	// Capture storage reference to use outside lock
	storage := r.storage

	loc, scopeKey := r.makeLocationLocked(skip)
	key := storage.MakeKey(loc)

	// Check cache first, before advancing counter
	if data, ok := storage.Get(loc); ok {
		var result T
		if err := json.Unmarshal(data, &result); err == nil {
			verbose := r.verbose
			r.mu.Unlock()
			if verbose {
				fmt.Printf("  ✓ %s (cached)\n", key)
			}
			return result, nil
		}
		fmt.Fprintf(os.Stderr, "reprise: warning: cache corrupted for %s, re-executing\n", key)
	}

	// Loop to handle concurrent execution
	for {
		// Check context while waiting
		if err := ctx.Err(); err != nil {
			r.mu.Unlock()
			var zero T
			return zero, err
		}

		if waitCh, ok := r.inProgress[key]; ok {
			r.mu.Unlock()
			// Wait for the other goroutine to finish or context cancellation
			select {
			case <-waitCh:
			case <-ctx.Done():
				var zero T
				return zero, ctx.Err()
			}
			// Re-acquire lock and check cache
			r.mu.Lock()
			if r.closed {
				r.mu.Unlock()
				var zero T
				return zero, ErrClosed
			}
			if data, ok := storage.Get(loc); ok {
				var result T
				if err := json.Unmarshal(data, &result); err == nil {
					verbose := r.verbose
					r.mu.Unlock()
					if verbose {
						fmt.Printf("  ✓ %s (cached after wait)\n", key)
					}
					return result, nil
				}
				fmt.Fprintf(os.Stderr, "reprise: warning: cache corrupted for %s after wait, re-executing\n", key)
			}
			continue
		}
		break
	}

	// Reserve this location to prevent concurrent execution
	doneCh := make(chan struct{})
	r.inProgress[key] = doneCh

	// Cache miss - advance counter
	r.callCount[scopeKey]++
	verbose := r.verbose
	r.mu.Unlock()

	// Ensure we release the reservation when done
	defer func() {
		r.mu.Lock()
		delete(r.inProgress, key)
		close(doneCh)
		r.mu.Unlock()
	}()

	if verbose {
		fmt.Printf("  → %s\n", key)
	}

	result, err := fn(ctx)
	if err != nil {
		if verbose {
			fmt.Printf("  ✗ %s\n", key)
		}
		var zero T
		return zero, err
	}

	// Cache result
	data, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		if verbose {
			fmt.Printf("  ⚠ Cannot cache result for %s: %v\n", key, marshalErr)
		}
	} else if setErr := storage.Set(loc, data); setErr != nil {
		if verbose {
			fmt.Printf("  ⚠ Failed to save checkpoint %s: %v\n", key, setErr)
		}
	}

	return result, nil
}

// RetryPolicy defines how retries are handled
type RetryPolicy struct {
	// MaxAttempts is the maximum number of attempts (including the first one).
	// Must be at least 1.
	MaxAttempts int

	// InitialDelay is the delay before the first retry.
	InitialDelay time.Duration

	// MaxDelay is the maximum delay between retries (for exponential backoff).
	MaxDelay time.Duration

	// Multiplier is the factor by which delay increases each retry.
	// Use 1.0 for constant delay, 2.0 for exponential backoff.
	Multiplier float64

	// ShouldRetry is an optional function to determine if an error should be retried.
	// If nil, all errors are retried.
	ShouldRetry func(error) bool
}

// DefaultRetryPolicy returns a retry policy with sensible defaults:
// 3 attempts, 100ms initial delay, 10s max delay, exponential backoff.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts:  3,
		InitialDelay: 100 * time.Millisecond,
		MaxDelay:     10 * time.Second,
		Multiplier:   2.0,
	}
}

// ConstantRetryPolicy returns a retry policy with constant delay between attempts.
func ConstantRetryPolicy(attempts int, delay time.Duration) RetryPolicy {
	return RetryPolicy{
		MaxAttempts:  attempts,
		InitialDelay: delay,
		MaxDelay:     delay,
		Multiplier:   1.0,
	}
}

// ExponentialRetryPolicy returns a retry policy with exponential backoff.
func ExponentialRetryPolicy(attempts int, initialDelay, maxDelay time.Duration) RetryPolicy {
	return RetryPolicy{
		MaxAttempts:  attempts,
		InitialDelay: initialDelay,
		MaxDelay:     maxDelay,
		Multiplier:   2.0,
	}
}

// RunWithRetry executes fn with the given retry policy.
// The result is cached after a successful execution.
// Returns the last error if all attempts fail.
func (r *Reprise) RunWithRetry(policy RetryPolicy, fn func() error) error {
	_, err := doWithRetrySkip(r, policy, 2, func() (struct{}, error) {
		return struct{}{}, fn()
	})
	return err
}

// DoWithRetry executes fn with the given retry policy and returns the result.
// The result is cached after a successful execution.
// Returns the last error if all attempts fail.
func DoWithRetry[T any](r *Reprise, policy RetryPolicy, fn func() (T, error)) (T, error) {
	return doWithRetrySkip(r, policy, 2, fn)
}

// doWithRetrySkip implements retry logic with configurable stack skip
func doWithRetrySkip[T any](r *Reprise, policy RetryPolicy, skip int, fn func() (T, error)) (T, error) {
	if policy.MaxAttempts < 1 {
		policy.MaxAttempts = 1
	}

	delay := policy.InitialDelay
	var lastErr error

	for attempt := 0; attempt < policy.MaxAttempts; attempt++ {
		// Wait before retry (not on first attempt)
		if attempt > 0 && delay > 0 {
			time.Sleep(delay)
			// Update delay for next iteration
			if policy.Multiplier > 1.0 {
				delay = time.Duration(float64(delay) * policy.Multiplier)
				if delay > policy.MaxDelay {
					delay = policy.MaxDelay
				}
			}
		}

		result, err := doWithSkip(r, skip+1, fn)
		if err == nil {
			return result, nil
		}

		lastErr = err

		// Check if we should retry this error
		if policy.ShouldRetry != nil && !policy.ShouldRetry(err) {
			var zero T
			return zero, err
		}
	}

	var zero T
	return zero, lastErr
}

// RunWithRetryCtx executes fn with the given retry policy and context support.
// The result is cached after a successful execution.
// Returns ctx.Err() if the context is cancelled during retry delays.
func (r *Reprise) RunWithRetryCtx(ctx context.Context, policy RetryPolicy, fn func(context.Context) error) error {
	_, err := doWithRetrySkipCtx(r, ctx, policy, 2, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, fn(ctx)
	})
	return err
}

// DoWithRetryCtx executes fn with the given retry policy, context support, and returns the result.
// The result is cached after a successful execution.
// Returns ctx.Err() if the context is cancelled during retry delays.
func DoWithRetryCtx[T any](r *Reprise, ctx context.Context, policy RetryPolicy, fn func(context.Context) (T, error)) (T, error) {
	return doWithRetrySkipCtx(r, ctx, policy, 2, fn)
}

// doWithRetrySkipCtx implements context-aware retry logic with configurable stack skip.
// Uses select with time.After to respect context cancellation during retry delays.
func doWithRetrySkipCtx[T any](r *Reprise, ctx context.Context, policy RetryPolicy, skip int, fn func(context.Context) (T, error)) (T, error) {
	// Check context before doing any work
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}

	if policy.MaxAttempts < 1 {
		policy.MaxAttempts = 1
	}

	delay := policy.InitialDelay
	var lastErr error

	for attempt := 0; attempt < policy.MaxAttempts; attempt++ {
		// Wait before retry (not on first attempt), respecting context cancellation
		if attempt > 0 && delay > 0 {
			select {
			case <-ctx.Done():
				var zero T
				return zero, ctx.Err()
			case <-time.After(delay):
			}
			// Update delay for next iteration
			if policy.Multiplier > 1.0 {
				delay = time.Duration(float64(delay) * policy.Multiplier)
				if delay > policy.MaxDelay {
					delay = policy.MaxDelay
				}
			}
		}

		result, err := doWithSkipCtx(r, ctx, skip+1, fn)
		if err == nil {
			return result, nil
		}

		// Check if context was cancelled
		if ctx.Err() != nil {
			var zero T
			return zero, ctx.Err()
		}

		lastErr = err

		// Check if we should retry this error
		if policy.ShouldRetry != nil && !policy.ShouldRetry(err) {
			var zero T
			return zero, err
		}
	}

	var zero T
	return zero, lastErr
}

// doWithSkip is the internal implementation of Do with configurable stack skip
func doWithSkip[T any](r *Reprise, skip int, fn func() (T, error)) (T, error) {
	// Lock must be held while reading counter and checking cache to prevent
	// race conditions where two goroutines read the same counter value
	r.mu.Lock()

	// Check if instance has been closed
	if r.closed {
		r.mu.Unlock()
		var zero T
		return zero, ErrClosed
	}

	// Capture storage reference to use outside lock - this prevents nil pointer
	// panics if Close() is called while we're executing
	storage := r.storage

	loc, scopeKey := r.makeLocationLocked(skip)
	key := storage.MakeKey(loc)

	// Check cache first, before advancing counter
	if data, ok := storage.Get(loc); ok {
		var result T
		if err := json.Unmarshal(data, &result); err == nil {
			verbose := r.verbose
			r.mu.Unlock()
			if verbose {
				fmt.Printf("  ✓ %s (cached)\n", key)
			}
			r.logDebug("cache hit", "key", key)
			r.callHooks(HookInfo{Event: EventCacheHit, Key: key})
			return result, nil
		}
		// unmarshal failed - treat as cache miss and recompute
		r.logWarn("cache corrupted, re-executing", "key", key)
		fmt.Fprintf(os.Stderr, "reprise: warning: cache corrupted for %s, re-executing\n", key)
	}

	// Loop to handle concurrent execution - if another goroutine is executing,
	// we wait for it and then re-check both cache and inProgress state
	for {
		if waitCh, ok := r.inProgress[key]; ok {
			r.mu.Unlock()
			// Wait for the other goroutine to finish
			<-waitCh
			// Re-acquire lock and check cache
			r.mu.Lock()
			// Check if closed during the wait
			if r.closed {
				r.mu.Unlock()
				var zero T
				return zero, ErrClosed
			}
			if data, ok := storage.Get(loc); ok {
				var result T
				if err := json.Unmarshal(data, &result); err == nil {
					verbose := r.verbose
					r.mu.Unlock()
					if verbose {
						fmt.Printf("  ✓ %s (cached after wait)\n", key)
					}
					r.logDebug("cache hit after wait", "key", key)
					r.callHooks(HookInfo{Event: EventCacheHit, Key: key})
					return result, nil
				}
				// Log corruption - same as first cache check
				r.logWarn("cache corrupted after wait, re-executing", "key", key)
				fmt.Fprintf(os.Stderr, "reprise: warning: cache corrupted for %s after wait, re-executing\n", key)
			}
			// No cache result - loop back to check if another goroutine started
			continue
		}
		// No one else is executing this location - break out to execute ourselves
		break
	}

	// Reserve this location to prevent concurrent execution
	doneCh := make(chan struct{})
	r.inProgress[key] = doneCh

	// Cache miss - advance counter for next call at this location
	r.callCount[scopeKey]++
	verbose := r.verbose
	r.mu.Unlock()

	// Ensure we release the reservation when done, even on panic
	defer func() {
		r.mu.Lock()
		delete(r.inProgress, key)
		close(doneCh)
		r.mu.Unlock()
	}()

	// Notify hooks of cache miss and execution start
	r.logDebug("cache miss, executing", "key", key)
	r.callHooks(HookInfo{Event: EventCacheMiss, Key: key})
	r.callHooks(HookInfo{Event: EventExecuteStart, Key: key})

	// Execute
	if verbose {
		fmt.Printf("  → %s\n", key)
	}

	startTime := time.Now()
	result, err := fn()
	duration := time.Since(startTime)

	// Notify hooks of execution completion
	r.callHooks(HookInfo{Event: EventExecuteEnd, Key: key, Duration: duration, Error: err})

	if err != nil {
		if verbose {
			fmt.Printf("  ✗ %s\n", key)
		}
		r.logError("execution failed", "key", key, "duration", duration, "error", err)
		var zero T
		return zero, err
	}

	r.logDebug("execution completed", "key", key, "duration", duration)

	// Cache result - marshal and store outside the lock to avoid blocking
	// other goroutines during potentially slow I/O operations
	data, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		if verbose {
			fmt.Printf("  ⚠ Cannot cache result for %s: %v\n", key, marshalErr)
		}
		r.logWarn("cannot cache result", "key", key, "error", marshalErr)
	} else if setErr := storage.Set(loc, data); setErr != nil {
		if verbose {
			fmt.Printf("  ⚠ Failed to save checkpoint %s: %v\n", key, setErr)
		}
		r.logWarn("failed to save checkpoint", "key", key, "error", setErr)
	}

	return result, nil
}

// waitForInProgress waits for all in-progress operations to complete.
// Returns ErrClosed if the instance is closed, along with the captured storage.
// The caller must call r.mu.Lock() before this and will hold the lock after.
// This method releases and reacquires the lock while waiting.
func (r *Reprise) waitForInProgress() (Storage, error) {
	if r.closed {
		r.mu.Unlock()
		return nil, ErrClosed
	}
	storage := r.storage
	waitChans := make([]chan struct{}, 0, len(r.inProgress))
	for _, ch := range r.inProgress {
		waitChans = append(waitChans, ch)
	}
	r.mu.Unlock()

	// Wait for all in-progress operations to complete without holding the lock
	for _, ch := range waitChans {
		<-ch
	}

	// Re-acquire lock and check if closed during the wait
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, ErrClosed
	}
	return storage, nil
}

// Reset clears all checkpoints.
// This waits for any in-progress operations to complete before clearing.
func (r *Reprise) Reset() error {
	r.mu.Lock()
	storage, err := r.waitForInProgress()
	if err != nil {
		return err
	}
	r.mu.Unlock()

	// Reset storage first (before clearing memory state) so that if storage
	// reset fails, we don't lose in-memory state that might still be valid
	if err := storage.Reset(); err != nil {
		return err
	}

	// Now clear in-memory state under lock
	r.mu.Lock()
	// Check if closed during storage reset
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	r.callCount = make(map[string]int)
	r.inProgress = make(map[string]chan struct{})
	r.mu.Unlock()

	return nil
}

// makeLocationLocked creates a Location from the current execution point.
// Returns the Location and scopeKey for later use in advanceCounter.
// CALLER MUST HOLD r.mu
func (r *Reprise) makeLocationLocked(skip int) (Location, string) {
	_, file, line, ok := runtime.Caller(skip + 1)
	if !ok {
		// This should never happen in normal execution, but provide sensible defaults
		file = "unknown"
		line = 0
	}

	// Build scope key for call counting
	scopeKey := fmt.Sprintf("%s:%d", file, line)
	for _, s := range r.scopes {
		scopeKey += "[" + s + "]"
	}

	idx := r.callCount[scopeKey]

	return Location{
		File:   file,
		Line:   line,
		Scopes: append([]string(nil), r.scopes...),
		Index:  idx,
	}, scopeKey
}

// pushScope adds a scope to the stack
func (r *Reprise) pushScope(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scopes = append(r.scopes, name)
}

// popScope removes the top scope from the stack.
// Panics if the scope stack is empty, indicating a bug in scope management.
func (r *Reprise) popScope() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.scopes) == 0 {
		// Get caller info for debugging (skip=2 to skip through deferred/closure frames
		// to show the user code location that caused the imbalance)
		_, file, line, _ := runtime.Caller(2)
		panic(fmt.Sprintf("reprise: popScope called on empty scope stack at %s:%d - this indicates unbalanced push/pop calls (possible concurrent scope usage)", file, line))
	}
	r.scopes = r.scopes[:len(r.scopes)-1]
}

// Close releases any resources held by the Reprise instance.
// This should be called when the instance is no longer needed.
// Callers should ensure no other operations are in progress before closing.
// After Close is called, all operations will return ErrClosed.
func (r *Reprise) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil // Already closed
	}
	r.closed = true
	storage := r.storage
	r.storage = nil // Prevent double-close
	r.mu.Unlock()

	// Perform I/O outside the lock
	if storage != nil {
		return storage.Close()
	}
	return nil
}

// runTask executes a task with its scope
func (r *Reprise) runTask(t *TaskDef) error {
	r.pushScope(t.Name)
	defer r.popScope()

	if r.isVerbose() {
		fmt.Printf("→ [%s]\n", t.Name)
	}
	r.logInfo("starting task", "task", t.Name)

	startTime := time.Now()
	err := t.Fn()
	duration := time.Since(startTime)

	if err != nil {
		r.logError("task failed", "task", t.Name, "duration", duration, "error", err)
	} else {
		r.logInfo("task completed", "task", t.Name, "duration", duration)
	}

	return err
}

// ExecutionStep represents a step in the execution plan.
// A step contains one or more tasks that should be executed.
// If Parallel is true, the tasks can run concurrently.
type ExecutionStep struct {
	Tasks    []*TaskDef
	Parallel bool
}

// resolveDeps returns tasks in execution order using topological sort.
// For backwards compatibility, returns a flat list of tasks.
func (r *Reprise) resolveDeps(targetName string) ([]*TaskDef, error) {
	plan, err := r.resolveDepsPlan(targetName)
	if err != nil {
		return nil, err
	}

	// Flatten the plan for backwards compatibility
	var order []*TaskDef
	for _, step := range plan {
		order = append(order, step.Tasks...)
	}
	return order, nil
}

// resolveDepsPlan returns an execution plan that preserves parallel groups.
func (r *Reprise) resolveDepsPlan(targetName string) ([]ExecutionStep, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	target, ok := r.tasks[targetName]
	if !ok {
		return nil, fmt.Errorf("unknown task: %s", targetName)
	}

	// Track visited tasks to avoid duplicates
	visited := make(map[string]bool)
	visiting := make(map[string]bool)
	var path []string // track the current path for cycle reporting

	// Collect execution steps
	var steps []ExecutionStep

	// collectDeps collects dependencies for a task.
	// If addSelf is true, the task itself is added as a step after its dependencies.
	// If addSelf is false, only the task's dependencies are collected (used for parallel groups).
	var collectDeps func(task *TaskDef, addSelf bool) error
	collectDeps = func(task *TaskDef, addSelf bool) error {
		if visited[task.Name] {
			return nil
		}
		if visiting[task.Name] {
			// Build the cycle path
			cycleStart := -1
			for i, p := range path {
				if p == task.Name {
					cycleStart = i
					break
				}
			}
			if cycleStart >= 0 {
				cyclePath := append(path[cycleStart:], task.Name)
				return fmt.Errorf("circular dependency detected: %s", formatCyclePath(cyclePath))
			}
			return fmt.Errorf("circular dependency detected: %s", task.Name)
		}

		visiting[task.Name] = true
		path = append(path, task.Name)

		// Get dependencies - use DepSpecs if available, otherwise fall back to Deps
		depSpecs := task.DepSpecs
		if len(depSpecs) == 0 && len(task.Deps) > 0 {
			// Convert legacy Deps to DepSpecs (all sequential)
			for _, dep := range task.Deps {
				depSpecs = append(depSpecs, DepSpec{Tasks: []string{dep}, Parallel: false})
			}
		}

		// Process each dependency specification
		for _, spec := range depSpecs {
			if spec.Parallel && len(spec.Tasks) > 1 {
				// Parallel group: first collect all deps of the parallel tasks,
				// then add the parallel tasks as a single step
				var parallelTasks []*TaskDef
				for _, depName := range spec.Tasks {
					depTask, ok := r.tasks[depName]
					if !ok {
						return fmt.Errorf("unknown task: %s", depName)
					}
					// Recursively collect only dependencies of this parallel task (not the task itself)
					if err := collectDeps(depTask, false); err != nil {
						return err
					}
					if !visited[depName] {
						parallelTasks = append(parallelTasks, depTask)
					}
				}
				// Add parallel tasks as a single step if any are unvisited
				if len(parallelTasks) > 0 {
					steps = append(steps, ExecutionStep{Tasks: parallelTasks, Parallel: true})
					for _, pt := range parallelTasks {
						visited[pt.Name] = true
					}
				}
			} else {
				// Sequential: process each task individually
				for _, depName := range spec.Tasks {
					depTask, ok := r.tasks[depName]
					if !ok {
						return fmt.Errorf("unknown task: %s", depName)
					}
					if err := collectDeps(depTask, true); err != nil {
						return err
					}
				}
			}
		}

		path = path[:len(path)-1]
		visiting[task.Name] = false

		// Add this task as a sequential step if requested and not already visited
		if addSelf && !visited[task.Name] {
			steps = append(steps, ExecutionStep{Tasks: []*TaskDef{task}, Parallel: false})
			visited[task.Name] = true
		}

		return nil
	}

	if err := collectDeps(target, true); err != nil {
		return nil, err
	}

	return steps, nil
}

// formatCyclePath formats a cycle path as "a -> b -> c -> a"
func formatCyclePath(path []string) string {
	if len(path) == 0 {
		return ""
	}
	result := path[0]
	for i := 1; i < len(path); i++ {
		result += " -> " + path[i]
	}
	return result
}

// Execute runs a task and all its dependencies.
// Dependencies marked with Parallel() are executed concurrently.
func (r *Reprise) Execute(taskName string) error {
	return r.ExecuteCtx(context.Background(), taskName)
}

// ExecuteCtx runs a task and all its dependencies with context support.
// Dependencies marked with Parallel() are executed concurrently.
// Returns ctx.Err() if the context is cancelled.
func (r *Reprise) ExecuteCtx(ctx context.Context, taskName string) error {
	r.logInfo("executing task chain", "target", taskName)

	// Check context before starting
	if err := ctx.Err(); err != nil {
		return err
	}

	// Wait for any in-progress operations before resetting counters
	r.mu.Lock()
	if _, err := r.waitForInProgress(); err != nil {
		return err
	}
	// Reset call counters for fresh execution - this ensures consistent
	// indexing when re-executing the same task chain
	r.callCount = make(map[string]int)
	r.mu.Unlock()

	plan, err := r.resolveDepsPlan(taskName)
	if err != nil {
		r.logError("dependency resolution failed", "target", taskName, "error", err)
		return err
	}

	r.logDebug("resolved task order", "target", taskName, "steps", len(plan))

	// Calculate total number of tasks for progress reporting
	totalTasks := 0
	for _, step := range plan {
		totalTasks += len(step.Tasks)
	}

	startTime := time.Now()
	completedTasks := 0
	var completedMu sync.Mutex

	// Helper to report progress
	reportProgress := func(current string, stepIdx int) {
		r.callProgressHooks(Progress{
			Total:       totalTasks,
			Completed:   completedTasks,
			Current:     current,
			CurrentStep: stepIdx,
			TotalSteps:  len(plan),
			StartTime:   startTime,
			Elapsed:     time.Since(startTime),
		})
	}

	// Execute each step in the plan
	for stepIdx, step := range plan {
		// Check context before each step
		if err := ctx.Err(); err != nil {
			return err
		}

		if step.Parallel && len(step.Tasks) > 1 {
			// Report progress for parallel tasks (combined name)
			var taskNames []string
			for _, t := range step.Tasks {
				taskNames = append(taskNames, t.Name)
			}
			reportProgress(strings.Join(taskNames, ", "), stepIdx)

			// Run parallel tasks concurrently using errgroup
			g, gctx := errgroup.WithContext(ctx)
			for _, task := range step.Tasks {
				task := task // capture loop variable
				g.Go(func() error {
					// Check context before running
					if err := gctx.Err(); err != nil {
						return err
					}
					if err := r.runTask(task); err != nil {
						return fmt.Errorf("task %s failed: %w", task.Name, err)
					}
					// Update completed count
					completedMu.Lock()
					completedTasks++
					completedMu.Unlock()
					return nil
				})
			}
			if err := g.Wait(); err != nil {
				return err
			}
			// Report progress after parallel group completes
			reportProgress("", stepIdx)
		} else {
			// Run tasks sequentially
			for _, task := range step.Tasks {
				if err := ctx.Err(); err != nil {
					return err
				}
				// Report progress before task starts
				reportProgress(task.Name, stepIdx)

				if err := r.runTask(task); err != nil {
					return fmt.Errorf("task %s failed: %w", task.Name, err)
				}

				// Update and report progress after task completes
				completedTasks++
				reportProgress("", stepIdx)
			}
		}
	}

	// Final progress report
	reportProgress("", len(plan))

	if r.isVerbose() {
		fmt.Println("✓ done")
	}
	r.logInfo("task chain completed", "target", taskName)
	return nil
}

// ExecuteFrom runs tasks starting from a specific task (skipping earlier deps)
func (r *Reprise) ExecuteFrom(taskName, fromTask string) error {
	// Wait for any in-progress operations before resetting counters
	r.mu.Lock()
	if _, err := r.waitForInProgress(); err != nil {
		return err
	}
	// Reset call counters for fresh execution
	r.callCount = make(map[string]int)
	r.mu.Unlock()

	order, err := r.resolveDeps(taskName)
	if err != nil {
		return err
	}

	// Find the starting point
	startIdx := -1
	for i, task := range order {
		if task.Name == fromTask {
			startIdx = i
			break
		}
	}

	if startIdx == -1 {
		return fmt.Errorf("task %q is not in the dependency chain of %q (it may exist but is not a dependency)", fromTask, taskName)
	}

	for _, task := range order[startIdx:] {
		if err := r.runTask(task); err != nil {
			return fmt.Errorf("task %s failed: %w", task.Name, err)
		}
	}

	if r.isVerbose() {
		fmt.Println("✓ done")
	}
	return nil
}

// ListTasks returns all registered tasks
func (r *Reprise) ListTasks() []*TaskDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tasks := make([]*TaskDef, 0, len(r.tasks))
	for _, t := range r.tasks {
		tasks = append(tasks, t)
	}
	return tasks
}

// GetStorage returns the underlying storage implementation.
// This is useful for advanced use cases that need direct access to the storage.
// Returns nil if the instance has been closed.
func (r *Reprise) GetStorage() Storage {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.storage
}

// ListCheckpoints returns all checkpoint keys if the storage supports inspection.
// Returns nil if the storage doesn't implement InspectableStorage or is closed.
func (r *Reprise) ListCheckpoints() []string {
	r.mu.RLock()
	storage := r.storage
	r.mu.RUnlock()

	if is, ok := storage.(InspectableStorage); ok {
		return is.ListKeys()
	}
	return nil
}

// GetCheckpoint retrieves a checkpoint by key if the storage supports inspection.
// Returns (nil, false) if the storage doesn't implement InspectableStorage,
// if the key is not found, or if the storage is closed.
func (r *Reprise) GetCheckpoint(key string) ([]byte, bool) {
	r.mu.RLock()
	storage := r.storage
	r.mu.RUnlock()

	if is, ok := storage.(InspectableStorage); ok {
		return is.GetByKey(key)
	}
	return nil, false
}

// ResetScope clears checkpoints matching the given pattern.
// The pattern uses glob-style matching (* matches any characters).
// Returns the number of checkpoints deleted.
// Returns 0 if the storage doesn't implement InspectableStorage.
func (r *Reprise) ResetScope(pattern string) int {
	r.mu.RLock()
	storage := r.storage
	r.mu.RUnlock()

	is, ok := storage.(InspectableStorage)
	if !ok {
		return 0
	}

	// Convert glob pattern to regex
	regexPattern := globToRegex(pattern)
	re, err := regexp.Compile(regexPattern)
	if err != nil {
		return 0
	}

	keys := is.ListKeys()
	deleted := 0
	for _, key := range keys {
		if re.MatchString(key) {
			ok, err := is.DeleteKey(key)
			if err != nil {
				fmt.Fprintf(os.Stderr, "reprise: warning: failed to delete key %s: %v\n", key, err)
			}
			if ok {
				deleted++
			}
		}
	}
	return deleted
}

// ResetTask clears all checkpoints for the given task name.
// Returns the number of checkpoints deleted.
// Returns 0 if the storage doesn't implement InspectableStorage.
func (r *Reprise) ResetTask(taskName string) int {
	r.mu.RLock()
	storage := r.storage
	r.mu.RUnlock()

	is, ok := storage.(InspectableStorage)
	if !ok {
		return 0
	}

	// Task checkpoints start with [taskName]
	prefix := "[" + escapeScope(taskName) + "]"

	keys := is.ListKeys()
	deleted := 0
	for _, key := range keys {
		if strings.HasPrefix(key, prefix) {
			ok, err := is.DeleteKey(key)
			if err != nil {
				fmt.Fprintf(os.Stderr, "reprise: warning: failed to delete key %s: %v\n", key, err)
			}
			if ok {
				deleted++
			}
		}
	}
	return deleted
}

// globToRegex converts a glob pattern to a regex pattern
func globToRegex(pattern string) string {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '.', '+', '^', '$', '(', ')', '{', '}', '|', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString("$")
	return b.String()
}

// DryRun shows what would be executed without running.
// Output goes to the writer set by SetOutput (default: os.Stdout).
func (r *Reprise) DryRun(taskName string) error {
	return r.DryRunTo(r.getOutput(), taskName)
}

// DryRunTo shows what would be executed, writing to the specified writer.
func (r *Reprise) DryRunTo(w io.Writer, taskName string) error {
	order, err := r.resolveDeps(taskName)
	if err != nil {
		return err
	}

	fmt.Fprintln(w, "Would execute:")
	for i, task := range order {
		fmt.Fprintf(w, "  %d. [%s] - %s\n", i+1, task.Name, task.Description)
	}
	return nil
}
