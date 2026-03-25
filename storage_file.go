package reprise

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrStorageClosed is returned when operations are attempted on closed storage.
// It wraps ErrClosed, so errors.Is(ErrStorageClosed, ErrClosed) returns true.
var ErrStorageClosed = &closedError{msg: "reprise: storage has been closed", parent: ErrClosed}

// closedError is a custom error type that supports error wrapping
type closedError struct {
	msg    string
	parent error
}

func (e *closedError) Error() string { return e.msg }
func (e *closedError) Unwrap() error { return e.parent }

// checkpointEntry stores checkpoint data with optional expiration.
type checkpointEntry struct {
	Data       string `json:"data"`                  // base64 encoded checkpoint data
	ExpiresAt  int64  `json:"expires_at,omitempty"`  // unix timestamp, 0 means no expiration
	Compressed bool   `json:"compressed,omitempty"`  // true if data is gzip compressed
	SourceHash string `json:"source_hash,omitempty"` // hash of source file at checkpoint time (for file tracking)
}

// FileStorage stores checkpoints in a JSON file.
// Note: FileStorage is safe for concurrent use within a single process,
// but is NOT safe for concurrent access from multiple processes unless
// file locking is enabled with WithFileLocking().
type FileStorage struct {
	path                 string
	data                 map[string]checkpointEntry // key -> checkpoint entry with optional expiration
	mu                   sync.RWMutex
	closed               bool
	dirty                bool          // tracks whether data has been modified since last save
	batchWrites          bool          // when true, writes are batched until Sync() is called
	useFlock             bool          // when true, use advisory file locking
	lockFile             *os.File      // held while storage is open (if useFlock is true)
	ttl                  time.Duration // default TTL for new entries (0 = no expiration)
	cleanupInterval      time.Duration // interval for automatic cleanup (0 = disabled)
	cleanupStop          chan struct{} // signal to stop the cleanup goroutine
	cleanupDone          chan struct{} // signal that cleanup goroutine has stopped
	compressionThreshold int           // compress data larger than this (0 = disabled)
	trackFiles           bool          // when true, track source file hashes and invalidate on change
	fileHashes           map[string]string // cached file hashes (path -> hash)
}

// FileStorageOption configures FileStorage behavior.
type FileStorageOption func(*FileStorage)

// WithBatchWrites enables write-behind caching. When enabled, writes are
// batched in memory until Sync() is called explicitly or the storage is closed.
// This improves performance when making many writes, at the cost of durability
// (data may be lost if the process crashes before Sync/Close).
func WithBatchWrites() FileStorageOption {
	return func(fs *FileStorage) {
		fs.batchWrites = true
	}
}

// WithFileLocking enables advisory file locking (flock) for multi-process safety.
// When enabled, a lock file is created and held for the lifetime of the storage.
// This allows multiple processes to safely access the same checkpoint file.
// Note: This uses POSIX flock which is advisory - all processes must cooperate.
func WithFileLocking() FileStorageOption {
	return func(fs *FileStorage) {
		fs.useFlock = true
	}
}

// WithTTL sets the default time-to-live for new checkpoint entries.
// When a checkpoint expires, Get() will return a cache miss and the entry will
// be cleaned up on the next write operation.
// Use 0 to disable TTL (checkpoints persist indefinitely).
func WithTTL(ttl time.Duration) FileStorageOption {
	return func(fs *FileStorage) {
		fs.ttl = ttl
	}
}

// WithAutoCleanup enables automatic periodic cleanup of expired entries.
// A background goroutine will run CleanupExpired at the specified interval.
// The goroutine is stopped when Close() is called.
// Use in combination with WithTTL() to automatically remove expired entries.
func WithAutoCleanup(interval time.Duration) FileStorageOption {
	return func(fs *FileStorage) {
		fs.cleanupInterval = interval
	}
}

// WithCompression enables gzip compression for checkpoint data larger than
// the specified threshold (in bytes). Compressed data is automatically
// decompressed when retrieved. Use 0 to disable compression (default).
// A typical threshold might be 1024 (1KB) or 4096 (4KB).
// Compression is transparent and backward compatible - uncompressed data
// from older versions will still be read correctly.
func WithCompression(threshold int) FileStorageOption {
	return func(fs *FileStorage) {
		fs.compressionThreshold = threshold
	}
}

// WithFileTracking enables source file change detection. When enabled,
// checkpoints store a hash of the source file at checkpoint time.
// On retrieval, the current file hash is compared to the stored hash.
// If they differ (file was modified), the checkpoint is invalidated
// and treated as a cache miss, causing the operation to re-execute.
//
// This is useful for build systems where source code changes should
// trigger re-execution of dependent operations.
//
// Note: File hashing adds I/O overhead on each Get() and Set() call.
// The hash is computed using xxHash for speed.
func WithFileTracking() FileStorageOption {
	return func(fs *FileStorage) {
		fs.trackFiles = true
		fs.fileHashes = make(map[string]string)
	}
}

// NewFileStorage creates a new file-based storage.
// Returns an error if the checkpoint file exists but is corrupted.
func NewFileStorage(path string, opts ...FileStorageOption) (*FileStorage, error) {
	fs := &FileStorage{
		path: path,
		data: make(map[string]checkpointEntry),
	}
	for _, opt := range opts {
		opt(fs)
	}

	// Acquire file lock if enabled
	if fs.useFlock {
		if err := fs.acquireLock(); err != nil {
			return nil, err
		}
	}

	if err := fs.load(); err != nil {
		if fs.lockFile != nil {
			fs.releaseLock()
		}
		return nil, err
	}

	// Start auto cleanup goroutine if enabled
	if fs.cleanupInterval > 0 {
		fs.cleanupStop = make(chan struct{})
		fs.cleanupDone = make(chan struct{})
		go fs.cleanupLoop()
	}

	return fs, nil
}

// load reads the checkpoint file from disk
func (f *FileStorage) load() error {
	data, err := os.ReadFile(f.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // File doesn't exist yet, that's fine
		}
		return fmt.Errorf("failed to read checkpoint file: %w", err)
	}

	// Try to load as new format (map[string]checkpointEntry)
	if err := json.Unmarshal(data, &f.data); err == nil {
		return nil
	}

	// Fall back to legacy format (map[string]string) for backwards compatibility
	var legacyData map[string]string
	if err := json.Unmarshal(data, &legacyData); err != nil {
		return fmt.Errorf("corrupted checkpoint file %s: %w", f.path, err)
	}

	// Convert legacy format to new format
	for k, v := range legacyData {
		f.data[k] = checkpointEntry{Data: v, ExpiresAt: 0}
	}
	return nil
}

// save writes the checkpoint file to disk atomically.
// Uses write-to-temp-then-rename to prevent corruption if the process crashes mid-write.
func (f *FileStorage) save() error {
	data, err := json.MarshalIndent(f.data, "", "  ")
	if err != nil {
		return err
	}

	// Create temp file in the same directory as the target to ensure atomic rename works
	// (rename across filesystems is not atomic)
	dir := filepath.Dir(f.path)
	tmpFile, err := os.CreateTemp(dir, ".reprise-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()

	// Write data and close
	_, writeErr := tmpFile.Write(data)
	closeErr := tmpFile.Close()
	if writeErr != nil {
		os.Remove(tmpPath) // Best effort cleanup
		return fmt.Errorf("failed to write temp file: %w", writeErr)
	}
	if closeErr != nil {
		os.Remove(tmpPath) // Best effort cleanup
		return fmt.Errorf("failed to close temp file: %w", closeErr)
	}

	// Atomic rename - on POSIX systems this is atomic
	if err := os.Rename(tmpPath, f.path); err != nil {
		// Clean up temp file on rename failure
		os.Remove(tmpPath) // Best effort cleanup
		return err
	}
	return nil
}

// cleanupLoop runs periodic cleanup of expired entries.
// This runs in a separate goroutine and is stopped by Close().
func (f *FileStorage) cleanupLoop() {
	defer close(f.cleanupDone)

	ticker := time.NewTicker(f.cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-f.cleanupStop:
			return
		case <-ticker.C:
			// CleanupExpired handles its own locking
			_, _ = f.CleanupExpired()
		}
	}
}

// MakeKey generates a storage key from execution location
func (f *FileStorage) MakeKey(loc Location) string {
	return defaultMakeKey(loc)
}

// compressData compresses data using gzip.
func compressData(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// decompressData decompresses gzip data.
func decompressData(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// computeFileHash computes a SHA-256 hash of a file's contents.
// Returns empty string if the file cannot be read.
func computeFileHash(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// getFileHash returns the hash of a file, using cache if available.
// The cache is cleared on each Set() to ensure fresh hashes for changed files.
func (f *FileStorage) getFileHash(path string) string {
	if !f.trackFiles {
		return ""
	}
	// Check cache first
	if hash, ok := f.fileHashes[path]; ok {
		return hash
	}
	// Compute and cache
	hash := computeFileHash(path)
	if hash != "" {
		f.fileHashes[path] = hash
	}
	return hash
}

// Get retrieves cached result, returns nil if not found.
// If the stored data is corrupted (base64 decode fails), returns (nil, false)
// treating it as a cache miss. This allows recovery by re-executing the operation.
// Returns (nil, false) if the checkpoint has expired or the storage has been closed.
// If file tracking is enabled and the source file has changed, returns (nil, false).
func (f *FileStorage) Get(loc Location) ([]byte, bool) {
	key := f.MakeKey(loc)
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return nil, false
	}
	entry, ok := f.data[key]
	if !ok {
		return nil, false
	}
	// Check if entry has expired (entry expires AFTER the expiresAt timestamp)
	if entry.ExpiresAt > 0 && time.Now().Unix() > entry.ExpiresAt {
		return nil, false // Expired, treat as cache miss
	}
	// Check if source file has changed (if file tracking is enabled)
	if f.trackFiles && entry.SourceHash != "" {
		currentHash := computeFileHash(loc.File)
		if currentHash != "" && currentHash != entry.SourceHash {
			return nil, false // Source file changed, treat as cache miss
		}
	}
	data, err := base64.StdEncoding.DecodeString(entry.Data)
	if err != nil {
		// Log corruption to help with debugging, then treat as cache miss to allow recovery
		fmt.Fprintf(os.Stderr, "reprise: warning: base64 decode failed for key %s: %v\n", key, err)
		return nil, false
	}
	// Decompress if compressed
	if entry.Compressed {
		data, err = decompressData(data)
		if err != nil {
			fmt.Fprintf(os.Stderr, "reprise: warning: decompression failed for key %s: %v\n", key, err)
			return nil, false
		}
	}
	return data, true
}

// Set stores a result for this location.
// If batch writes are enabled, the data is held in memory until Sync() is called.
// If TTL is configured, the entry will expire after the TTL duration.
// If compression is enabled and data exceeds the threshold, it will be compressed.
// If file tracking is enabled, the source file hash is stored with the checkpoint.
// Returns ErrStorageClosed if the storage has been closed.
func (f *FileStorage) Set(loc Location, data []byte) error {
	key := f.MakeKey(loc)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return ErrStorageClosed
	}

	// Clear file hash cache on write to ensure fresh hashes
	if f.trackFiles {
		f.fileHashes = make(map[string]string)
	}

	// Compress if enabled and data exceeds threshold
	storeData := data
	compressed := false
	if f.compressionThreshold > 0 && len(data) > f.compressionThreshold {
		compressedData, err := compressData(data)
		if err == nil && len(compressedData) < len(data) {
			// Only use compressed data if it's actually smaller
			storeData = compressedData
			compressed = true
		}
	}

	entry := checkpointEntry{
		Data:       base64.StdEncoding.EncodeToString(storeData),
		Compressed: compressed,
	}
	if f.ttl > 0 {
		entry.ExpiresAt = time.Now().Add(f.ttl).Unix()
	}
	// Store source file hash if file tracking is enabled
	if f.trackFiles {
		entry.SourceHash = computeFileHash(loc.File)
	}
	f.data[key] = entry
	f.dirty = true
	if f.batchWrites {
		return nil // defer write until Sync() is called
	}
	err := f.save()
	if err == nil {
		f.dirty = false
	}
	return err
}

// Sync flushes any pending writes to disk.
// This is a no-op if there are no pending changes.
// Returns ErrStorageClosed if the storage has been closed.
func (f *FileStorage) Sync() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return ErrStorageClosed
	}
	if !f.dirty {
		return nil
	}
	err := f.save()
	if err == nil {
		f.dirty = false
	}
	return err
}

// IsDirty returns true if there are pending writes that haven't been synced to disk.
func (f *FileStorage) IsDirty() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.dirty
}

// Reset clears all checkpoints.
// Returns ErrStorageClosed if the storage has been closed.
func (f *FileStorage) Reset() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return ErrStorageClosed
	}
	f.data = make(map[string]checkpointEntry)
	err := os.Remove(f.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Close flushes any pending writes, releases any locks, and marks the storage as closed.
// After Close is called, all operations will fail.
// If auto cleanup is enabled, the cleanup goroutine is stopped.
func (f *FileStorage) Close() error {
	// Stop cleanup goroutine first (outside of lock to avoid deadlock)
	if f.cleanupStop != nil {
		close(f.cleanupStop)
		<-f.cleanupDone // Wait for cleanup goroutine to finish
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	// Flush any pending writes before closing
	var err error
	if f.dirty {
		err = f.save()
		f.dirty = false
	}
	// Release file lock if held
	f.releaseLock()
	f.closed = true
	return err
}

// ListKeys returns all stored checkpoint keys.
// Returns nil if the storage has been closed.
func (f *FileStorage) ListKeys() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return nil
	}
	keys := make([]string, 0, len(f.data))
	for k := range f.data {
		keys = append(keys, k)
	}
	return keys
}

// GetByKey retrieves cached result by key, returns nil if not found.
// Returns (nil, false) if the checkpoint has expired or the storage has been closed.
func (f *FileStorage) GetByKey(key string) ([]byte, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return nil, false
	}
	entry, ok := f.data[key]
	if !ok {
		return nil, false
	}
	// Check if entry has expired (entry expires AFTER the expiresAt timestamp)
	if entry.ExpiresAt > 0 && time.Now().Unix() > entry.ExpiresAt {
		return nil, false // Expired, treat as cache miss
	}
	data, err := base64.StdEncoding.DecodeString(entry.Data)
	if err != nil {
		return nil, false
	}
	// Decompress if compressed
	if entry.Compressed {
		data, err = decompressData(data)
		if err != nil {
			return nil, false
		}
	}
	return data, true
}

// DeleteKey deletes a checkpoint by key. Returns true if the key existed.
// Returns ErrStorageClosed if the storage has been closed, or an error if
// the deletion could not be persisted to disk.
func (f *FileStorage) DeleteKey(key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false, ErrStorageClosed
	}
	_, ok := f.data[key]
	if ok {
		delete(f.data, key)
		f.dirty = true
		if !f.batchWrites {
			if err := f.save(); err != nil {
				return true, err
			}
		}
	}
	return ok, nil
}

// CleanupExpired removes all expired entries from storage.
// Returns the number of entries removed.
// If batch writes are enabled, changes are held in memory until Sync() is called.
// Returns ErrStorageClosed if the storage has been closed.
func (f *FileStorage) CleanupExpired() (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed {
		return 0, ErrStorageClosed
	}

	now := time.Now().Unix()
	removed := 0

	for key, entry := range f.data {
		// Only remove entries with TTL that have expired
		if entry.ExpiresAt > 0 && now > entry.ExpiresAt {
			delete(f.data, key)
			removed++
		}
	}

	if removed > 0 {
		f.dirty = true
		if !f.batchWrites {
			if err := f.save(); err != nil {
				return removed, err
			}
			f.dirty = false
		}
	}

	return removed, nil
}
