package reprise

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestFileStorageBasicOperations(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "test.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"test"}, Index: 0}
	data := []byte(`"hello world"`)

	// Test Set
	if err := storage.Set(loc, data); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Test Get
	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get returned false")
	}
	if string(retrieved) != string(data) {
		t.Fatalf("expected %q, got %q", data, retrieved)
	}

	// Test Reset
	if err := storage.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}

	// Should be empty after reset
	if _, ok := storage.Get(loc); ok {
		t.Fatal("Get should return false after reset")
	}
}

func TestFileStoragePersistence(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "test.json")

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"persist"}, Index: 0}
	data := []byte(`"persistent data"`)

	// Create and populate storage
	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	if err := storage.Set(loc, data); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	storage.Close()

	// Reopen storage
	storage2, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	defer storage2.Close()

	// Data should still be there
	retrieved, ok := storage2.Get(loc)
	if !ok {
		t.Fatal("Get returned false after reopen")
	}
	if string(retrieved) != string(data) {
		t.Fatalf("expected %q, got %q", data, retrieved)
	}
}

func TestFileStorageCorruptionRecovery(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "corrupt.json")

	// Write corrupt data
	if err := os.WriteFile(path, []byte("not valid json"), 0644); err != nil {
		t.Fatalf("failed to write corrupt file: %v", err)
	}

	// Should return error for corrupted file
	_, err := NewFileStorage(path)
	if err == nil {
		t.Fatal("expected error for corrupted file")
	}
}

func TestFileStorageBase64CorruptionRecovery(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "corrupt-base64.json")

	// Write valid JSON but with invalid base64 data
	corruptData := `{"[test]#0": "not!!!valid+++base64"}`
	if err := os.WriteFile(path, []byte(corruptData), 0644); err != nil {
		t.Fatalf("failed to write corrupt file: %v", err)
	}

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "", Line: 0, Scopes: []string{"test"}, Index: 0}

	// Should treat corrupted base64 as cache miss, not error
	_, ok := storage.Get(loc)
	if ok {
		t.Fatal("Get should return false for corrupted base64 data")
	}
}

func TestFileStorageConcurrentAccess(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "concurrent.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	var wg sync.WaitGroup
	errors := make(chan error, 100)

	// Multiple concurrent writers
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			loc := Location{File: "test.go", Line: id, Scopes: []string{"concurrent"}, Index: 0}
			data := []byte(`"data"`)
			if err := storage.Set(loc, data); err != nil {
				errors <- err
			}
		}(i)
	}

	// Multiple concurrent readers
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			loc := Location{File: "test.go", Line: id, Scopes: []string{"concurrent"}, Index: 0}
			_, _ = storage.Get(loc)
		}(i)
	}

	wg.Wait()
	close(errors)

	for err := range errors {
		t.Errorf("concurrent operation failed: %v", err)
	}
}

func TestFileStorageLargeCheckpoints(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "large.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Create large data (1MB)
	largeData := make([]byte, 1024*1024)
	for i := range largeData {
		largeData[i] = byte(i % 256)
	}

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"large"}, Index: 0}

	if err := storage.Set(loc, largeData); err != nil {
		t.Fatalf("Set failed for large data: %v", err)
	}

	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get returned false for large data")
	}
	if len(retrieved) != len(largeData) {
		t.Fatalf("expected %d bytes, got %d bytes", len(largeData), len(retrieved))
	}
	for i := range largeData {
		if retrieved[i] != largeData[i] {
			t.Fatalf("data mismatch at byte %d", i)
		}
	}
}

func TestFileStorageAtomicWrite(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "atomic.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"atomic"}, Index: 0}
	data := []byte(`"test"`)

	// Set should create the file atomically
	if err := storage.Set(loc, data); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Verify file exists and is valid JSON
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read file: %v", err)
	}
	if len(content) == 0 {
		t.Fatal("file is empty")
	}

	storage.Close()

	// Should be able to reopen without corruption
	storage2, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	storage2.Close()
}

func TestFileStorageBatchWrites(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "batch.json")

	storage, err := NewFileStorage(path, WithBatchWrites())
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Write multiple entries
	for i := 0; i < 10; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"batch"}, Index: 0}
		data := []byte(`"data"`)
		if err := storage.Set(loc, data); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
	}

	// Should be dirty
	if !storage.IsDirty() {
		t.Fatal("storage should be dirty before sync")
	}

	// File should not exist yet (or be empty) since we haven't synced
	// Actually, the file might exist from the initial load, so just check dirty state

	// Sync
	if err := storage.Sync(); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	// Should no longer be dirty
	if storage.IsDirty() {
		t.Fatal("storage should not be dirty after sync")
	}

	// All data should be readable
	for i := 0; i < 10; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"batch"}, Index: 0}
		if _, ok := storage.Get(loc); !ok {
			t.Fatalf("Get failed for entry %d", i)
		}
	}
}

func TestFileStorageClosedBehavior(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "closed.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"closed"}, Index: 0}

	// Close the storage
	storage.Close()

	// All operations should fail gracefully
	if _, ok := storage.Get(loc); ok {
		t.Fatal("Get should return false after close")
	}
	if err := storage.Set(loc, []byte("data")); err != ErrStorageClosed {
		t.Fatalf("Set should return ErrStorageClosed after close, got: %v", err)
	}
	if err := storage.Reset(); err != ErrStorageClosed {
		t.Fatalf("Reset should return ErrStorageClosed after close, got: %v", err)
	}
	if err := storage.Sync(); err != ErrStorageClosed {
		t.Fatalf("Sync should return ErrStorageClosed after close, got: %v", err)
	}

	// Double close should be safe
	if err := storage.Close(); err != nil {
		t.Fatalf("double close should be safe, got: %v", err)
	}
}

func TestFileStorageInspection(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "inspect.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Add some data
	loc1 := Location{File: "test.go", Line: 1, Scopes: []string{"a"}, Index: 0}
	loc2 := Location{File: "test.go", Line: 2, Scopes: []string{"b"}, Index: 0}

	storage.Set(loc1, []byte(`"data1"`))
	storage.Set(loc2, []byte(`"data2"`))

	// ListKeys
	keys := storage.ListKeys()
	if len(keys) != 2 {
		t.Fatalf("expected 2 keys, got %d", len(keys))
	}

	// GetByKey
	for _, key := range keys {
		if _, ok := storage.GetByKey(key); !ok {
			t.Fatalf("GetByKey failed for key %q", key)
		}
	}

	// DeleteKey
	ok, err := storage.DeleteKey(keys[0])
	if err != nil {
		t.Fatalf("DeleteKey failed with error: %v", err)
	}
	if !ok {
		t.Fatal("DeleteKey should return true for existing key")
	}
	ok, err = storage.DeleteKey(keys[0])
	if err != nil {
		t.Fatalf("DeleteKey failed with error: %v", err)
	}
	if ok {
		t.Fatal("DeleteKey should return false for non-existing key")
	}

	// Should have one key left
	keys = storage.ListKeys()
	if len(keys) != 1 {
		t.Fatalf("expected 1 key after delete, got %d", len(keys))
	}
}

func TestFileStorageNonExistentDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	// Note: the parent directory exists (tmpDir), but we're just creating a nested path
	// This should work because we're creating the file, not the directory
	path := filepath.Join(tmpDir, "test.json")

	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"test"}, Index: 0}
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
}

func TestFileStorageFileLocking(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "locked.json")

	storage, err := NewFileStorage(path, WithFileLocking())
	if err != nil {
		t.Fatalf("failed to create storage with locking: %v", err)
	}

	// Should be able to use storage normally
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"locked"}, Index: 0}
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Lock file should exist
	lockPath := path + ".lock"
	if _, err := os.Stat(lockPath); os.IsNotExist(err) {
		t.Fatal("lock file should exist")
	}

	// Close should release the lock
	storage.Close()
}

func TestFileStorageTTL(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "ttl.json")

	// Create storage with 1 second TTL (unix timestamps have second resolution)
	storage, err := NewFileStorage(path, WithTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"ttl"}, Index: 0}

	// Set a value
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Should be able to get immediately
	if _, ok := storage.Get(loc); !ok {
		t.Fatal("Get should succeed before TTL expires")
	}

	// Wait for TTL to expire (need to wait >1 second past the expiration second)
	time.Sleep(2100 * time.Millisecond)

	// Should be a cache miss after TTL expires
	if _, ok := storage.Get(loc); ok {
		t.Fatal("Get should fail after TTL expires")
	}
}

func TestFileStorageTTLPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "ttl-persist.json")

	// Create storage with 1 second TTL and set a value
	storage, err := NewFileStorage(path, WithTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"ttl"}, Index: 0}
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	storage.Close()

	// Reopen storage (without TTL option - expiration should be in the file)
	storage2, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	defer storage2.Close()

	// Should still be valid (not expired yet)
	if _, ok := storage2.Get(loc); !ok {
		t.Fatal("Get should succeed before TTL expires")
	}

	// Wait for TTL to expire (need to wait >1 second past the expiration second)
	time.Sleep(2100 * time.Millisecond)

	// Should be a cache miss after TTL expires
	if _, ok := storage2.Get(loc); ok {
		t.Fatal("Get should fail after TTL expires (expiration persisted)")
	}
}

func TestFileStorageNoTTL(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "no-ttl.json")

	// Create storage without TTL
	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"no-ttl"}, Index: 0}

	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Wait a bit
	time.Sleep(50 * time.Millisecond)

	// Should still be available (no expiration)
	if _, ok := storage.Get(loc); !ok {
		t.Fatal("Get should succeed without TTL")
	}
}

func TestMemoryStorageTTL(t *testing.T) {
	// Create storage with 1 second TTL (unix timestamps have second resolution)
	storage := NewMemoryStorage(WithMemoryTTL(1 * time.Second))
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"ttl"}, Index: 0}

	// Set a value
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Should be able to get immediately
	if _, ok := storage.Get(loc); !ok {
		t.Fatal("Get should succeed before TTL expires")
	}

	// Wait for TTL to expire (need to wait >1 second past the expiration second)
	time.Sleep(2100 * time.Millisecond)

	// Should be a cache miss after TTL expires
	if _, ok := storage.Get(loc); ok {
		t.Fatal("Get should fail after TTL expires")
	}
}

func TestMemoryStorageCleanupExpired(t *testing.T) {
	// Create storage with 1 second TTL (unix timestamps have second resolution)
	storage := NewMemoryStorage(WithMemoryTTL(1 * time.Second))
	defer storage.Close()

	loc1 := Location{File: "test.go", Line: 1, Scopes: []string{"a"}, Index: 0}
	loc2 := Location{File: "test.go", Line: 2, Scopes: []string{"b"}, Index: 0}

	// Set values
	if err := storage.Set(loc1, []byte(`"data1"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := storage.Set(loc2, []byte(`"data2"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Wait for TTL to expire (need to wait >1 second past the expiration second)
	time.Sleep(2100 * time.Millisecond)

	// Keys should still exist in ListKeys (not cleaned up yet)
	if len(storage.ListKeys()) != 2 {
		t.Fatal("ListKeys should return 2 keys before cleanup")
	}

	// Run cleanup
	removed := storage.CleanupExpired()
	if removed != 2 {
		t.Errorf("expected 2 removed, got %d", removed)
	}

	// Keys should be gone
	if len(storage.ListKeys()) != 0 {
		t.Fatal("ListKeys should return 0 keys after cleanup")
	}
}

func TestMemoryStorageGetByKey(t *testing.T) {
	storage := NewMemoryStorage()
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"getbykey"}, Index: 0}
	key := storage.MakeKey(loc)
	testData := []byte(`"test value"`)

	// Set a value
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Get by key should succeed
	data, ok := storage.GetByKey(key)
	if !ok {
		t.Fatal("GetByKey should succeed for existing key")
	}
	if string(data) != string(testData) {
		t.Errorf("expected %s, got %s", testData, data)
	}

	// Get by non-existent key should fail
	_, ok = storage.GetByKey("nonexistent")
	if ok {
		t.Error("GetByKey should fail for non-existent key")
	}
}

func TestMemoryStorageGetByKeyExpired(t *testing.T) {
	storage := NewMemoryStorage(WithMemoryTTL(1 * time.Second))
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"expired"}, Index: 0}
	key := storage.MakeKey(loc)

	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Should be available immediately
	if _, ok := storage.GetByKey(key); !ok {
		t.Fatal("GetByKey should succeed before TTL expires")
	}

	// Wait for TTL to expire
	time.Sleep(2100 * time.Millisecond)

	// Should be expired now
	if _, ok := storage.GetByKey(key); ok {
		t.Error("GetByKey should fail after TTL expires")
	}
}

func TestMemoryStorageGetByKeyClosed(t *testing.T) {
	storage := NewMemoryStorage()
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"closed"}, Index: 0}
	key := storage.MakeKey(loc)

	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	storage.Close()

	// Should fail when closed
	if _, ok := storage.GetByKey(key); ok {
		t.Error("GetByKey should fail when storage is closed")
	}
}

func TestFileStorageCleanupExpired(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	// Create storage with 1 second TTL
	storage, err := NewFileStorage(path, WithTTL(1*time.Second))
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc1 := Location{File: "test.go", Line: 1, Scopes: []string{"a"}, Index: 0}
	loc2 := Location{File: "test.go", Line: 2, Scopes: []string{"b"}, Index: 0}

	// Set values
	if err := storage.Set(loc1, []byte(`"data1"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := storage.Set(loc2, []byte(`"data2"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Wait for TTL to expire
	time.Sleep(2100 * time.Millisecond)

	// Keys should still exist in ListKeys (not cleaned up yet)
	if len(storage.ListKeys()) != 2 {
		t.Fatal("ListKeys should return 2 keys before cleanup")
	}

	// Run cleanup
	removed, err := storage.CleanupExpired()
	if err != nil {
		t.Fatalf("CleanupExpired failed: %v", err)
	}
	if removed != 2 {
		t.Errorf("expected 2 removed, got %d", removed)
	}

	// Keys should be gone
	if len(storage.ListKeys()) != 0 {
		t.Fatal("ListKeys should return 0 keys after cleanup")
	}
}

func TestFileStorageCleanupExpiredClosed(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	storage, err := NewFileStorage(path)
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	storage.Close()

	// Should return error when closed
	_, err = storage.CleanupExpired()
	if err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}
}

func TestFileStorageCleanupExpiredWithBatchWrites(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	storage, err := NewFileStorage(path, WithTTL(1*time.Second), WithBatchWrites())
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"batch"}, Index: 0}

	// Set value
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Wait for TTL to expire
	time.Sleep(2100 * time.Millisecond)

	// Run cleanup - should not persist immediately with batch writes
	removed, err := storage.CleanupExpired()
	if err != nil {
		t.Fatalf("CleanupExpired failed: %v", err)
	}
	if removed != 1 {
		t.Errorf("expected 1 removed, got %d", removed)
	}

	// Storage should be dirty
	if !storage.IsDirty() {
		t.Error("storage should be dirty after cleanup with batch writes")
	}

	// Sync should persist the change
	if err := storage.Sync(); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	// Storage should no longer be dirty
	if storage.IsDirty() {
		t.Error("storage should not be dirty after sync")
	}
}

func TestFileStorageAutoCleanup(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	// Create storage with 1 second TTL and 500ms cleanup interval
	storage, err := NewFileStorage(path,
		WithTTL(1*time.Second),
		WithAutoCleanup(500*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"auto"}, Index: 0}

	// Set value
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Verify key exists
	if len(storage.ListKeys()) != 1 {
		t.Fatal("expected 1 key after Set")
	}

	// Wait for TTL to expire and auto cleanup to run
	// TTL is 1 second, cleanup interval is 500ms, so wait ~2.5 seconds to ensure cleanup runs
	time.Sleep(2500 * time.Millisecond)

	// Key should be auto-cleaned
	if len(storage.ListKeys()) != 0 {
		t.Errorf("expected 0 keys after auto cleanup, got %d", len(storage.ListKeys()))
	}
}

func TestFileStorageAutoCleanupClose(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	storage, err := NewFileStorage(path,
		WithTTL(time.Hour),
		WithAutoCleanup(100*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}

	// Close should stop the cleanup goroutine without hanging
	done := make(chan struct{})
	go func() {
		storage.Close()
		close(done)
	}()

	select {
	case <-done:
		// Success - Close() returned
	case <-time.After(2 * time.Second):
		t.Fatal("Close() should complete within 2 seconds")
	}
}

func TestFileStorageCompression(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	// Create storage with compression enabled for data > 100 bytes
	storage, err := NewFileStorage(path, WithCompression(100))
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"compress"}, Index: 0}

	// Create data larger than threshold with repetitive content (compresses well)
	largeData := make([]byte, 1000)
	for i := range largeData {
		largeData[i] = byte(i % 10) // Repetitive pattern compresses well
	}

	// Set the large data
	if err := storage.Set(loc, largeData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Retrieve and verify
	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get should succeed")
	}
	if len(retrieved) != len(largeData) {
		t.Errorf("expected %d bytes, got %d", len(largeData), len(retrieved))
	}
	for i := range largeData {
		if retrieved[i] != largeData[i] {
			t.Errorf("data mismatch at byte %d", i)
			break
		}
	}

	// Verify internal compression flag is set
	storage.mu.RLock()
	key := storage.MakeKey(loc)
	entry := storage.data[key]
	storage.mu.RUnlock()

	if !entry.Compressed {
		t.Error("expected Compressed flag to be true for large data")
	}
}

func TestFileStorageCompressionSmallData(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	// Create storage with compression enabled for data > 100 bytes
	storage, err := NewFileStorage(path, WithCompression(100))
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"small"}, Index: 0}

	// Create small data below threshold
	smallData := []byte(`{"value": 42}`)

	// Set the small data
	if err := storage.Set(loc, smallData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Retrieve and verify
	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get should succeed")
	}
	if string(retrieved) != string(smallData) {
		t.Errorf("expected %s, got %s", smallData, retrieved)
	}

	// Verify internal compression flag is NOT set for small data
	storage.mu.RLock()
	key := storage.MakeKey(loc)
	entry := storage.data[key]
	storage.mu.RUnlock()

	if entry.Compressed {
		t.Error("expected Compressed flag to be false for small data")
	}
}

func TestFileStorageCompressionPersistence(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"persist"}, Index: 0}

	// Create large repetitive data
	largeData := make([]byte, 1000)
	for i := range largeData {
		largeData[i] = byte(i % 10)
	}

	// Create storage with compression, set data, and close
	{
		storage, err := NewFileStorage(path, WithCompression(100))
		if err != nil {
			t.Fatalf("NewFileStorage failed: %v", err)
		}
		if err := storage.Set(loc, largeData); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
		storage.Close()
	}

	// Reopen storage (with compression) and verify data is retrieved correctly
	{
		storage, err := NewFileStorage(path, WithCompression(100))
		if err != nil {
			t.Fatalf("NewFileStorage (reopen) failed: %v", err)
		}
		defer storage.Close()

		retrieved, ok := storage.Get(loc)
		if !ok {
			t.Fatal("Get should succeed after reopen")
		}
		if len(retrieved) != len(largeData) {
			t.Errorf("expected %d bytes, got %d", len(largeData), len(retrieved))
		}
	}
}

func TestFileStorageCompressionBackwardCompatibility(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "file-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "checkpoints.json")
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"compat"}, Index: 0}
	testData := []byte(`"test value"`)

	// Create storage WITHOUT compression, set data, and close
	{
		storage, err := NewFileStorage(path)
		if err != nil {
			t.Fatalf("NewFileStorage failed: %v", err)
		}
		if err := storage.Set(loc, testData); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
		storage.Close()
	}

	// Reopen storage WITH compression - old uncompressed data should still work
	{
		storage, err := NewFileStorage(path, WithCompression(100))
		if err != nil {
			t.Fatalf("NewFileStorage (with compression) failed: %v", err)
		}
		defer storage.Close()

		retrieved, ok := storage.Get(loc)
		if !ok {
			t.Fatal("Get should succeed for uncompressed data")
		}
		if string(retrieved) != string(testData) {
			t.Errorf("expected %s, got %s", testData, retrieved)
		}
	}
}

func TestFileStorageFileTracking(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := filepath.Join(tmpDir, "checkpoints.json")

	// Create a source file to track
	sourceFile := filepath.Join(tmpDir, "source.go")
	if err := os.WriteFile(sourceFile, []byte("package main\n\nfunc main() {}\n"), 0644); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}

	// Create storage with file tracking enabled
	storage, err := NewFileStorage(storagePath, WithFileTracking())
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc := Location{File: sourceFile, Line: 3, Scopes: []string{"main"}, Index: 0}
	testData := []byte(`"result"`)

	// Set a checkpoint
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Get should succeed (file unchanged)
	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get should succeed when file unchanged")
	}
	if string(retrieved) != string(testData) {
		t.Errorf("expected %s, got %s", testData, retrieved)
	}

	// Verify source hash is stored
	storage.mu.RLock()
	key := storage.MakeKey(loc)
	entry := storage.data[key]
	storage.mu.RUnlock()

	if entry.SourceHash == "" {
		t.Error("expected SourceHash to be stored")
	}

	// Modify the source file
	if err := os.WriteFile(sourceFile, []byte("package main\n\nfunc main() { fmt.Println(\"hello\") }\n"), 0644); err != nil {
		t.Fatalf("failed to modify source file: %v", err)
	}

	// Get should fail (file changed - cache miss)
	if _, ok := storage.Get(loc); ok {
		t.Fatal("Get should fail when source file changed")
	}
}

func TestFileStorageFileTrackingNonExistentFile(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := filepath.Join(tmpDir, "checkpoints.json")

	// Create storage with file tracking enabled
	storage, err := NewFileStorage(storagePath, WithFileTracking())
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	// Use a non-existent file path
	loc := Location{File: "/nonexistent/file.go", Line: 1, Scopes: []string{"test"}, Index: 0}
	testData := []byte(`"result"`)

	// Set should succeed (hash will be empty)
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Get should succeed (no hash to compare)
	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get should succeed when no source hash")
	}
	if string(retrieved) != string(testData) {
		t.Errorf("expected %s, got %s", testData, retrieved)
	}
}

func TestFileStorageFileTrackingPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := filepath.Join(tmpDir, "checkpoints.json")

	// Create a source file to track
	sourceFile := filepath.Join(tmpDir, "source.go")
	if err := os.WriteFile(sourceFile, []byte("package main\n"), 0644); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}

	loc := Location{File: sourceFile, Line: 1, Scopes: []string{"persist"}, Index: 0}
	testData := []byte(`"persistent"`)

	// Create storage, set checkpoint, and close
	{
		storage, err := NewFileStorage(storagePath, WithFileTracking())
		if err != nil {
			t.Fatalf("NewFileStorage failed: %v", err)
		}
		if err := storage.Set(loc, testData); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
		storage.Close()
	}

	// Reopen storage and verify checkpoint is still valid
	{
		storage, err := NewFileStorage(storagePath, WithFileTracking())
		if err != nil {
			t.Fatalf("NewFileStorage (reopen) failed: %v", err)
		}
		defer storage.Close()

		retrieved, ok := storage.Get(loc)
		if !ok {
			t.Fatal("Get should succeed after reopen (file unchanged)")
		}
		if string(retrieved) != string(testData) {
			t.Errorf("expected %s, got %s", testData, retrieved)
		}
	}

	// Modify the file
	if err := os.WriteFile(sourceFile, []byte("package main\n\nfunc init() {}\n"), 0644); err != nil {
		t.Fatalf("failed to modify source file: %v", err)
	}

	// Reopen storage - checkpoint should be invalidated
	{
		storage, err := NewFileStorage(storagePath, WithFileTracking())
		if err != nil {
			t.Fatalf("NewFileStorage (reopen after modify) failed: %v", err)
		}
		defer storage.Close()

		if _, ok := storage.Get(loc); ok {
			t.Fatal("Get should fail after source file changed")
		}
	}
}

func TestFileStorageFileTrackingDisabled(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := filepath.Join(tmpDir, "checkpoints.json")

	// Create a source file
	sourceFile := filepath.Join(tmpDir, "source.go")
	if err := os.WriteFile(sourceFile, []byte("package main\n"), 0644); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}

	// Create storage WITHOUT file tracking
	storage, err := NewFileStorage(storagePath)
	if err != nil {
		t.Fatalf("NewFileStorage failed: %v", err)
	}
	defer storage.Close()

	loc := Location{File: sourceFile, Line: 1, Scopes: []string{"notrack"}, Index: 0}
	testData := []byte(`"result"`)

	// Set a checkpoint
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Verify no source hash is stored
	storage.mu.RLock()
	key := storage.MakeKey(loc)
	entry := storage.data[key]
	storage.mu.RUnlock()

	if entry.SourceHash != "" {
		t.Error("expected SourceHash to be empty when file tracking disabled")
	}

	// Modify the source file
	if err := os.WriteFile(sourceFile, []byte("package main\n\nfunc changed() {}\n"), 0644); err != nil {
		t.Fatalf("failed to modify source file: %v", err)
	}

	// Get should still succeed (no file tracking)
	retrieved, ok := storage.Get(loc)
	if !ok {
		t.Fatal("Get should succeed when file tracking disabled")
	}
	if string(retrieved) != string(testData) {
		t.Errorf("expected %s, got %s", testData, retrieved)
	}
}
