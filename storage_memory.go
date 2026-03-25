package reprise

import (
	"sync"
	"time"
)

// memoryEntry stores checkpoint data with optional expiration.
type memoryEntry struct {
	data      []byte
	expiresAt int64 // unix timestamp, 0 means no expiration
}

// MemoryStorage is an in-memory storage implementation for testing
type MemoryStorage struct {
	data   map[string]memoryEntry
	mu     sync.RWMutex
	closed bool
	ttl    time.Duration // default TTL for new entries (0 = no expiration)
}

// MemoryStorageOption configures MemoryStorage behavior.
type MemoryStorageOption func(*MemoryStorage)

// WithMemoryTTL sets the default time-to-live for new checkpoint entries.
// When a checkpoint expires, Get() will return a cache miss.
// Use 0 to disable TTL (checkpoints persist until Reset or Close).
func WithMemoryTTL(ttl time.Duration) MemoryStorageOption {
	return func(ms *MemoryStorage) {
		ms.ttl = ttl
	}
}

// NewMemoryStorage creates a new in-memory storage
func NewMemoryStorage(opts ...MemoryStorageOption) *MemoryStorage {
	ms := &MemoryStorage{
		data: make(map[string]memoryEntry),
	}
	for _, opt := range opts {
		opt(ms)
	}
	return ms
}

// MakeKey generates a storage key from execution location
func (m *MemoryStorage) MakeKey(loc Location) string {
	return defaultMakeKey(loc)
}

// Get retrieves cached result, returns nil if not found.
// Returns (nil, false) if the checkpoint has expired or the storage has been closed.
func (m *MemoryStorage) Get(loc Location) ([]byte, bool) {
	key := m.MakeKey(loc)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil, false
	}
	entry, ok := m.data[key]
	if !ok {
		return nil, false
	}
	// Check if entry has expired (entry expires AFTER the expiresAt timestamp)
	if entry.expiresAt > 0 && time.Now().Unix() > entry.expiresAt {
		return nil, false // Expired, treat as cache miss
	}
	// Return a copy to prevent caller from modifying cached data
	result := make([]byte, len(entry.data))
	copy(result, entry.data)
	return result, true
}

// Set stores a result for this location.
// If TTL is configured, the entry will expire after the TTL duration.
// Returns ErrStorageClosed if the storage has been closed.
func (m *MemoryStorage) Set(loc Location, data []byte) error {
	key := m.MakeKey(loc)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrStorageClosed
	}
	// Store a copy to prevent caller from modifying cached data
	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)
	entry := memoryEntry{data: dataCopy}
	if m.ttl > 0 {
		entry.expiresAt = time.Now().Add(m.ttl).Unix()
	}
	m.data[key] = entry
	return nil
}

// Reset clears all checkpoints.
// Returns ErrStorageClosed if the storage has been closed.
func (m *MemoryStorage) Reset() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrStorageClosed
	}
	m.data = make(map[string]memoryEntry)
	return nil
}

// Close releases any resources and marks the storage as closed.
// After Close is called, all operations will fail.
func (m *MemoryStorage) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

// ListKeys returns all stored checkpoint keys (including expired ones).
// Returns nil if the storage has been closed.
func (m *MemoryStorage) ListKeys() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil
	}
	keys := make([]string, 0, len(m.data))
	for k := range m.data {
		keys = append(keys, k)
	}
	return keys
}

// GetByKey retrieves cached result by key, returns nil if not found.
// Returns (nil, false) if the checkpoint has expired or the storage has been closed.
func (m *MemoryStorage) GetByKey(key string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil, false
	}
	entry, ok := m.data[key]
	if !ok {
		return nil, false
	}
	// Check if entry has expired (entry expires AFTER the expiresAt timestamp)
	if entry.expiresAt > 0 && time.Now().Unix() > entry.expiresAt {
		return nil, false // Expired, treat as cache miss
	}
	// Return a copy to prevent caller from modifying cached data
	result := make([]byte, len(entry.data))
	copy(result, entry.data)
	return result, true
}

// DeleteKey deletes a checkpoint by key. Returns true if the key existed.
// Returns ErrStorageClosed if the storage has been closed.
func (m *MemoryStorage) DeleteKey(key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, ErrStorageClosed
	}
	_, ok := m.data[key]
	if ok {
		delete(m.data, key)
	}
	return ok, nil
}

// CleanupExpired removes all expired entries from storage.
// Returns the number of entries removed.
func (m *MemoryStorage) CleanupExpired() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0
	}
	now := time.Now().Unix()
	removed := 0
	for key, entry := range m.data {
		if entry.expiresAt > 0 && now > entry.expiresAt {
			delete(m.data, key)
			removed++
		}
	}
	return removed
}
