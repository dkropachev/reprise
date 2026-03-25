// Example of implementing a custom storage backend for reprise
//
// This example demonstrates how to implement the Storage interface
// to create a custom checkpoint storage. Here we implement a simple
// in-memory storage with TTL (time-to-live) for entries.
//
// Run with:
//
//	go run . demo
package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/dkropachev/ai-planner/reprise"
)

// TTLStorage is a custom storage implementation with time-to-live for entries.
// This demonstrates how to implement the reprise.Storage interface.
type TTLStorage struct {
	entries map[string]ttlEntry
	ttl     time.Duration
	mu      sync.RWMutex
	closed  bool
}

type ttlEntry struct {
	data      []byte
	expiresAt time.Time
}

// NewTTLStorage creates a new TTL-based storage.
// Entries expire after the specified duration.
func NewTTLStorage(ttl time.Duration) *TTLStorage {
	return &TTLStorage{
		entries: make(map[string]ttlEntry),
		ttl:     ttl,
	}
}

// MakeKey generates a storage key from execution location.
// This implementation uses a simple format: scope1/scope2/...#index
func (s *TTLStorage) MakeKey(loc reprise.Location) string {
	key := ""
	for i, scope := range loc.Scopes {
		if i > 0 {
			key += "/"
		}
		key += scope
	}
	if key == "" {
		key = fmt.Sprintf("%s:%d", loc.File, loc.Line)
	}
	return fmt.Sprintf("%s#%d", key, loc.Index)
}

// Get retrieves cached result, returns nil if not found or expired.
func (s *TTLStorage) Get(loc reprise.Location) ([]byte, bool) {
	key := s.MakeKey(loc)

	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.closed {
		return nil, false
	}

	entry, ok := s.entries[key]
	if !ok {
		return nil, false
	}

	// Check if entry has expired
	if time.Now().After(entry.expiresAt) {
		return nil, false // Expired
	}

	// Return a copy to prevent modification
	result := make([]byte, len(entry.data))
	copy(result, entry.data)
	return result, true
}

// Set stores a result for this location.
func (s *TTLStorage) Set(loc reprise.Location, data []byte) error {
	key := s.MakeKey(loc)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return fmt.Errorf("storage is closed")
	}

	// Store a copy with expiration time
	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)

	s.entries[key] = ttlEntry{
		data:      dataCopy,
		expiresAt: time.Now().Add(s.ttl),
	}

	return nil
}

// Reset clears all checkpoints.
func (s *TTLStorage) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return fmt.Errorf("storage is closed")
	}

	s.entries = make(map[string]ttlEntry)
	return nil
}

// Close releases resources.
func (s *TTLStorage) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.closed = true
	s.entries = nil
	return nil
}

// CleanupExpired removes all expired entries.
// This is an optional method specific to this implementation.
func (s *TTLStorage) CleanupExpired() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	removed := 0

	for key, entry := range s.entries {
		if now.After(entry.expiresAt) {
			delete(s.entries, key)
			removed++
		}
	}

	return removed
}

// Stats returns storage statistics.
// This is an optional method for debugging.
func (s *TTLStorage) Stats() (total, expired int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	for _, entry := range s.entries {
		total++
		if now.After(entry.expiresAt) {
			expired++
		}
	}
	return
}

// Verify TTLStorage implements reprise.Storage
var _ reprise.Storage = (*TTLStorage)(nil)

func main() {
	// Create our custom TTL storage with 5-second TTL
	storage := NewTTLStorage(5 * time.Second)
	defer storage.Close()

	r := reprise.New(storage)
	r.SetVerbose(true)

	r.Main(
		r.Task("demo", "Demonstrate custom storage", func() error { return Demo(r, storage) }),
		r.Task("expire", "Show expiration behavior", func() error { return ShowExpiration(r, storage) }),
	)
}

// Demo shows basic usage of the custom storage
func Demo(r *reprise.Reprise, storage *TTLStorage) error {
	fmt.Println("=== Custom TTL Storage Demo ===")

	// First run: cache miss, function executes
	fmt.Println("First run (cache miss):")
	for v := range r.V("step1", "step2", "step3") {
		result, err := reprise.DoWith(r, func() (string, error) {
			fmt.Printf("  Executing %s...\n", v)
			return fmt.Sprintf("Result for %s", v), nil
		})
		if err != nil {
			return err
		}
		fmt.Printf("  Got: %s\n", result)
	}

	total, expired := storage.Stats()
	fmt.Printf("\nStorage stats: %d entries, %d expired\n", total, expired)

	// Second run: cache hit, function skipped
	fmt.Println("\nSecond run (cache hit):")
	for v := range r.V("step1", "step2", "step3") {
		result, err := reprise.DoWith(r, func() (string, error) {
			fmt.Printf("  Executing %s... (shouldn't see this)\n", v)
			return fmt.Sprintf("Result for %s", v), nil
		})
		if err != nil {
			return err
		}
		fmt.Printf("  Got (cached): %s\n", result)
	}

	return nil
}

// ShowExpiration demonstrates TTL expiration
func ShowExpiration(r *reprise.Reprise, storage *TTLStorage) error {
	fmt.Println("\n=== TTL Expiration Demo ===")

	// Create some entries
	fmt.Println("Creating entries with 5-second TTL...")
	for v := range r.V("a", "b", "c") {
		_, err := reprise.DoWith(r, func() (string, error) {
			return v, nil
		})
		if err != nil {
			return err
		}
	}

	total, expired := storage.Stats()
	fmt.Printf("After creation: %d entries, %d expired\n", total, expired)

	// Wait for expiration
	fmt.Println("\nWaiting 6 seconds for TTL expiration...")
	time.Sleep(6 * time.Second)

	total, expired = storage.Stats()
	fmt.Printf("After waiting: %d entries, %d expired\n", total, expired)

	// Cleanup expired entries
	removed := storage.CleanupExpired()
	fmt.Printf("Cleaned up %d expired entries\n", removed)

	total, expired = storage.Stats()
	fmt.Printf("After cleanup: %d entries, %d expired\n", total, expired)

	return nil
}

// Also demonstrate implementing InspectableStorage for debugging

// InspectableTTLStorage extends TTLStorage with inspection methods.
type InspectableTTLStorage struct {
	*TTLStorage
}

// NewInspectableTTLStorage creates an inspectable TTL storage.
func NewInspectableTTLStorage(ttl time.Duration) *InspectableTTLStorage {
	return &InspectableTTLStorage{
		TTLStorage: NewTTLStorage(ttl),
	}
}

// ListKeys returns all stored checkpoint keys.
func (s *InspectableTTLStorage) ListKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	keys := make([]string, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	return keys
}

// GetByKey retrieves cached result by key.
func (s *InspectableTTLStorage) GetByKey(key string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.entries[key]
	if !ok {
		return nil, false
	}

	if time.Now().After(entry.expiresAt) {
		return nil, false
	}

	result := make([]byte, len(entry.data))
	copy(result, entry.data)
	return result, true
}

// DeleteKey deletes a checkpoint by key.
func (s *InspectableTTLStorage) DeleteKey(key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return false, fmt.Errorf("storage is closed")
	}

	_, ok := s.entries[key]
	if ok {
		delete(s.entries, key)
	}
	return ok, nil
}

// Verify InspectableTTLStorage implements reprise.InspectableStorage
var _ reprise.InspectableStorage = (*InspectableTTLStorage)(nil)

// Helper to pretty-print JSON
func prettyJSON(v interface{}) string {
	data, _ := json.MarshalIndent(v, "", "  ")
	return string(data)
}
