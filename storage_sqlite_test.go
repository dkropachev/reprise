//go:build sqlite

package reprise

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteStorage_BasicOperations(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"test"}, Index: 0}

	// Test Get on empty storage
	data, ok := storage.Get(loc)
	if ok {
		t.Error("expected cache miss on empty storage")
	}
	if data != nil {
		t.Error("expected nil data on cache miss")
	}

	// Test Set
	testData := []byte(`{"value": 42}`)
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Test Get after Set
	data, ok = storage.Get(loc)
	if !ok {
		t.Error("expected cache hit after Set")
	}
	if string(data) != string(testData) {
		t.Errorf("data mismatch: got %s, want %s", data, testData)
	}

	// Test overwrite
	newData := []byte(`{"value": 100}`)
	if err := storage.Set(loc, newData); err != nil {
		t.Fatalf("Set (overwrite) failed: %v", err)
	}

	data, ok = storage.Get(loc)
	if !ok {
		t.Error("expected cache hit after overwrite")
	}
	if string(data) != string(newData) {
		t.Errorf("data mismatch after overwrite: got %s, want %s", data, newData)
	}
}

func TestSQLiteStorage_Persistence(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"persist"}, Index: 0}
	testData := []byte(`"persisted"`)

	// Create storage and write data
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	storage.Close()

	// Reopen storage and verify data
	storage2, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	defer storage2.Close()

	data, ok := storage2.Get(loc)
	if !ok {
		t.Error("expected cache hit after reopen")
	}
	if string(data) != string(testData) {
		t.Errorf("data mismatch after reopen: got %s, want %s", data, testData)
	}
}

func TestSQLiteStorage_Reset(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Add multiple entries
	for i := 0; i < 5; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"reset"}, Index: i}
		if err := storage.Set(loc, []byte(`"data"`)); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
	}

	// Verify entries exist
	keys := storage.ListKeys()
	if len(keys) != 5 {
		t.Errorf("expected 5 keys, got %d", len(keys))
	}

	// Reset
	if err := storage.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}

	// Verify all entries are gone
	keys = storage.ListKeys()
	if len(keys) != 0 {
		t.Errorf("expected 0 keys after reset, got %d", len(keys))
	}
}

func TestSQLiteStorage_InspectableInterface(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Add entries
	loc1 := Location{File: "test.go", Line: 1, Scopes: []string{"scope1"}, Index: 0}
	loc2 := Location{File: "test.go", Line: 2, Scopes: []string{"scope2"}, Index: 0}

	storage.Set(loc1, []byte(`"value1"`))
	storage.Set(loc2, []byte(`"value2"`))

	// Test ListKeys
	keys := storage.ListKeys()
	if len(keys) != 2 {
		t.Errorf("expected 2 keys, got %d", len(keys))
	}

	// Test GetByKey
	key1 := storage.MakeKey(loc1)
	data, ok := storage.GetByKey(key1)
	if !ok {
		t.Error("expected GetByKey to find key1")
	}
	if string(data) != `"value1"` {
		t.Errorf("GetByKey data mismatch: got %s", data)
	}

	// Test DeleteKey
	deleted, err := storage.DeleteKey(key1)
	if err != nil {
		t.Fatalf("DeleteKey failed: %v", err)
	}
	if !deleted {
		t.Error("expected DeleteKey to return true for existing key")
	}

	// Verify deletion
	data, ok = storage.GetByKey(key1)
	if ok {
		t.Error("expected GetByKey to miss after deletion")
	}

	// Test DeleteKey on non-existent key
	deleted, err = storage.DeleteKey("nonexistent")
	if err != nil {
		t.Fatalf("DeleteKey failed on nonexistent: %v", err)
	}
	if deleted {
		t.Error("expected DeleteKey to return false for nonexistent key")
	}
}

func TestSQLiteStorage_TTL(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path, WithSQLiteTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"ttl"}, Index: 0}
	testData := []byte(`"ttl-data"`)

	// Set entry with TTL
	if err := storage.Set(loc, testData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Immediately should be available
	data, ok := storage.Get(loc)
	if !ok {
		t.Error("expected cache hit immediately after Set")
	}
	if string(data) != string(testData) {
		t.Errorf("data mismatch: got %s", data)
	}

	// Wait for TTL to expire (using 2.1 seconds since Unix timestamps have second resolution)
	time.Sleep(2100 * time.Millisecond)

	// Should now be expired
	data, ok = storage.Get(loc)
	if ok {
		t.Error("expected cache miss after TTL expiration")
	}
	if data != nil {
		t.Errorf("expected nil data after expiration, got %s", data)
	}
}

func TestSQLiteStorage_CleanupExpired(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path, WithSQLiteTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Add entries
	for i := 0; i < 5; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"cleanup"}, Index: i}
		if err := storage.Set(loc, []byte(`"data"`)); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
	}

	// Verify entries exist
	keys := storage.ListKeys()
	if len(keys) != 5 {
		t.Errorf("expected 5 keys, got %d", len(keys))
	}

	// Wait for TTL to expire
	time.Sleep(2100 * time.Millisecond)

	// Keys should still be listed (expired but not cleaned up)
	keys = storage.ListKeys()
	if len(keys) != 5 {
		t.Errorf("expected 5 keys before cleanup, got %d", len(keys))
	}

	// Cleanup expired
	removed, err := storage.CleanupExpired()
	if err != nil {
		t.Fatalf("CleanupExpired failed: %v", err)
	}
	if removed != 5 {
		t.Errorf("expected 5 entries removed, got %d", removed)
	}

	// Verify entries are gone
	keys = storage.ListKeys()
	if len(keys) != 0 {
		t.Errorf("expected 0 keys after cleanup, got %d", len(keys))
	}
}

func TestSQLiteStorage_Stats(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path, WithSQLiteTTL(1*time.Second))
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Add entries
	for i := 0; i < 3; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"stats"}, Index: i}
		if err := storage.Set(loc, []byte(`"data"`)); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
	}

	// Get stats before expiration
	stats, err := storage.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.TotalEntries != 3 {
		t.Errorf("expected 3 total entries, got %d", stats.TotalEntries)
	}
	if stats.ExpiredEntries != 0 {
		t.Errorf("expected 0 expired entries, got %d", stats.ExpiredEntries)
	}
	if stats.TotalDataBytes != 18 { // 3 * len(`"data"`) = 3 * 6 = 18
		t.Errorf("expected 18 bytes, got %d", stats.TotalDataBytes)
	}

	// Wait for TTL to expire
	time.Sleep(2100 * time.Millisecond)

	// Get stats after expiration
	stats, err = storage.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.ExpiredEntries != 3 {
		t.Errorf("expected 3 expired entries after TTL, got %d", stats.ExpiredEntries)
	}
}

func TestSQLiteStorage_ClosedOperations(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "test.db")
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	// Close the storage
	if err := storage.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"closed"}, Index: 0}

	// Test operations on closed storage
	if _, ok := storage.Get(loc); ok {
		t.Error("expected Get to fail on closed storage")
	}

	if err := storage.Set(loc, []byte(`"data"`)); err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}

	if err := storage.Reset(); err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}

	if keys := storage.ListKeys(); keys != nil {
		t.Error("expected nil keys on closed storage")
	}

	if _, ok := storage.GetByKey("key"); ok {
		t.Error("expected GetByKey to fail on closed storage")
	}

	if _, err := storage.DeleteKey("key"); err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}

	if _, err := storage.CleanupExpired(); err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}

	if _, err := storage.Stats(); err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}

	if err := storage.Vacuum(); err != ErrStorageClosed {
		t.Errorf("expected ErrStorageClosed, got %v", err)
	}
}

func TestSQLiteStorage_WALMode(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Test with WAL mode (default)
	path := filepath.Join(tmpDir, "wal.db")
	storage, err := NewSQLiteStorage(path, WithWALMode(true))
	if err != nil {
		t.Fatalf("failed to create storage with WAL: %v", err)
	}

	// Verify WAL files are created
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"wal"}, Index: 0}
	storage.Set(loc, []byte(`"data"`))
	storage.Close()

	// Test with WAL mode disabled
	path2 := filepath.Join(tmpDir, "nowal.db")
	storage2, err := NewSQLiteStorage(path2, WithWALMode(false))
	if err != nil {
		t.Fatalf("failed to create storage without WAL: %v", err)
	}
	defer storage2.Close()
}

func TestSQLiteStorage_ConnectionPool(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "pool.db")
	storage, err := NewSQLiteStorage(path,
		WithMaxOpenConns(5),
		WithMaxIdleConns(2),
		WithConnMaxLifetime(time.Minute),
	)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Basic operations should work
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"pool"}, Index: 0}
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if _, ok := storage.Get(loc); !ok {
		t.Error("expected cache hit")
	}
}

func TestSQLiteStorage_CustomPragma(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "pragma.db")
	storage, err := NewSQLiteStorage(path,
		WithPragma("synchronous", "NORMAL"),
		WithPragma("cache_size", "-2000"), // 2MB
	)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Basic operations should work
	loc := Location{File: "test.go", Line: 1, Scopes: []string{"pragma"}, Index: 0}
	if err := storage.Set(loc, []byte(`"data"`)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
}

func TestSQLiteStorage_BinaryData(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "binary.db")
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	loc := Location{File: "test.go", Line: 1, Scopes: []string{"binary"}, Index: 0}

	// Test with binary data including null bytes
	binaryData := []byte{0x00, 0x01, 0x02, 0xFF, 0xFE, 0x00, 0x42}
	if err := storage.Set(loc, binaryData); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	data, ok := storage.Get(loc)
	if !ok {
		t.Error("expected cache hit")
	}
	if len(data) != len(binaryData) {
		t.Errorf("data length mismatch: got %d, want %d", len(data), len(binaryData))
	}
	for i := range data {
		if data[i] != binaryData[i] {
			t.Errorf("data[%d] mismatch: got %02x, want %02x", i, data[i], binaryData[i])
		}
	}
}

func TestSQLiteStorage_Vacuum(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sqlite-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	path := filepath.Join(tmpDir, "vacuum.db")
	storage, err := NewSQLiteStorage(path)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}
	defer storage.Close()

	// Add and remove data to create fragmentation
	for i := 0; i < 100; i++ {
		loc := Location{File: "test.go", Line: i, Scopes: []string{"vacuum"}, Index: i}
		storage.Set(loc, make([]byte, 1000))
	}
	storage.Reset()

	// Vacuum should succeed
	if err := storage.Vacuum(); err != nil {
		t.Fatalf("Vacuum failed: %v", err)
	}
}

// Verify SQLiteStorage implements InspectableStorage
var _ InspectableStorage = (*SQLiteStorage)(nil)
