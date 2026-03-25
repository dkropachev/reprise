//go:build sqlite

package reprise

import (
	"database/sql"
	"fmt"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// SQLiteStorage stores checkpoints in a SQLite database.
// It provides atomic writes, concurrent access from multiple processes,
// and efficient querying for large checkpoint sets.
type SQLiteStorage struct {
	db     *sql.DB
	mu     sync.RWMutex
	closed bool
	ttl    time.Duration // default TTL for new entries (0 = no expiration)
}

// SQLiteOption configures SQLiteStorage behavior.
type SQLiteOption func(*sqliteConfig)

type sqliteConfig struct {
	walMode        bool
	maxOpenConns   int
	maxIdleConns   int
	connMaxLife    time.Duration
	ttl            time.Duration
	busyTimeout    time.Duration
	pragmas        map[string]string
}

func defaultSQLiteConfig() *sqliteConfig {
	return &sqliteConfig{
		walMode:      true,  // WAL mode is faster for most workloads
		maxOpenConns: 1,     // SQLite performs best with limited connections
		maxIdleConns: 1,
		connMaxLife:  0,     // No expiration
		busyTimeout:  5000,  // 5 second busy timeout
		pragmas:      make(map[string]string),
	}
}

// WithWALMode enables or disables Write-Ahead Logging mode.
// WAL mode is enabled by default and provides better concurrency.
func WithWALMode(enabled bool) SQLiteOption {
	return func(c *sqliteConfig) {
		c.walMode = enabled
	}
}

// WithMaxOpenConns sets the maximum number of open connections to the database.
// Default is 1 (SQLite performs best with limited connections).
func WithMaxOpenConns(n int) SQLiteOption {
	return func(c *sqliteConfig) {
		c.maxOpenConns = n
	}
}

// WithMaxIdleConns sets the maximum number of idle connections in the pool.
// Default is 1.
func WithMaxIdleConns(n int) SQLiteOption {
	return func(c *sqliteConfig) {
		c.maxIdleConns = n
	}
}

// WithConnMaxLifetime sets the maximum amount of time a connection may be reused.
// Default is 0 (connections are not closed due to age).
func WithConnMaxLifetime(d time.Duration) SQLiteOption {
	return func(c *sqliteConfig) {
		c.connMaxLife = d
	}
}

// WithSQLiteTTL sets the default time-to-live for new checkpoint entries.
// When a checkpoint expires, Get() will return a cache miss.
// Use 0 to disable TTL (checkpoints persist indefinitely).
func WithSQLiteTTL(ttl time.Duration) SQLiteOption {
	return func(c *sqliteConfig) {
		c.ttl = ttl
	}
}

// WithBusyTimeout sets the busy timeout in milliseconds.
// This is how long SQLite will wait when the database is locked.
// Default is 5000 (5 seconds).
func WithBusyTimeout(ms int) SQLiteOption {
	return func(c *sqliteConfig) {
		c.busyTimeout = time.Duration(ms) * time.Millisecond
	}
}

// WithPragma sets a custom SQLite PRAGMA.
// This is for advanced users who need fine-grained control.
func WithPragma(name, value string) SQLiteOption {
	return func(c *sqliteConfig) {
		c.pragmas[name] = value
	}
}

// NewSQLiteStorage creates a new SQLite-based storage.
// The database file is created if it doesn't exist.
func NewSQLiteStorage(path string, opts ...SQLiteOption) (*SQLiteStorage, error) {
	cfg := defaultSQLiteConfig()
	for _, opt := range opts {
		opt(cfg)
	}

	// Build connection string with pragmas
	dsn := path
	if cfg.busyTimeout > 0 {
		dsn = fmt.Sprintf("%s?_busy_timeout=%d", path, int(cfg.busyTimeout.Milliseconds()))
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Configure connection pool
	db.SetMaxOpenConns(cfg.maxOpenConns)
	db.SetMaxIdleConns(cfg.maxIdleConns)
	if cfg.connMaxLife > 0 {
		db.SetConnMaxLifetime(cfg.connMaxLife)
	}

	// Set WAL mode if enabled
	if cfg.walMode {
		if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
			db.Close()
			return nil, fmt.Errorf("failed to enable WAL mode: %w", err)
		}
	}

	// Apply custom pragmas
	for name, value := range cfg.pragmas {
		if _, err := db.Exec(fmt.Sprintf("PRAGMA %s=%s", name, value)); err != nil {
			db.Close()
			return nil, fmt.Errorf("failed to set pragma %s: %w", name, err)
		}
	}

	// Create table if it doesn't exist
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS checkpoints (
			key TEXT PRIMARY KEY,
			data BLOB NOT NULL,
			expires_at INTEGER DEFAULT 0,
			created_at INTEGER NOT NULL
		)
	`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to create table: %w", err)
	}

	// Create index on expires_at for efficient cleanup queries
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_expires_at ON checkpoints(expires_at) WHERE expires_at > 0`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to create index: %w", err)
	}

	return &SQLiteStorage{
		db:  db,
		ttl: cfg.ttl,
	}, nil
}

// MakeKey generates a storage key from execution location
func (s *SQLiteStorage) MakeKey(loc Location) string {
	return defaultMakeKey(loc)
}

// Get retrieves cached result, returns nil if not found.
// Returns (nil, false) if the checkpoint has expired or the storage has been closed.
func (s *SQLiteStorage) Get(loc Location) ([]byte, bool) {
	key := s.MakeKey(loc)
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.closed {
		return nil, false
	}

	var data []byte
	var expiresAt int64

	err := s.db.QueryRow(
		"SELECT data, expires_at FROM checkpoints WHERE key = ?",
		key,
	).Scan(&data, &expiresAt)

	if err == sql.ErrNoRows {
		return nil, false
	}
	if err != nil {
		return nil, false
	}

	// Check if entry has expired
	if expiresAt > 0 && time.Now().Unix() > expiresAt {
		return nil, false
	}

	return data, true
}

// Set stores a result for this location.
// If TTL is configured, the entry will expire after the TTL duration.
// Returns ErrStorageClosed if the storage has been closed.
func (s *SQLiteStorage) Set(loc Location, data []byte) error {
	key := s.MakeKey(loc)
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return ErrStorageClosed
	}

	var expiresAt int64
	if s.ttl > 0 {
		expiresAt = time.Now().Add(s.ttl).Unix()
	}

	_, err := s.db.Exec(`
		INSERT INTO checkpoints (key, data, expires_at, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET data = excluded.data, expires_at = excluded.expires_at
	`, key, data, expiresAt, time.Now().Unix())

	if err != nil {
		return fmt.Errorf("failed to set checkpoint: %w", err)
	}

	return nil
}

// Reset clears all checkpoints.
// Returns ErrStorageClosed if the storage has been closed.
func (s *SQLiteStorage) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return ErrStorageClosed
	}

	_, err := s.db.Exec("DELETE FROM checkpoints")
	if err != nil {
		return fmt.Errorf("failed to reset checkpoints: %w", err)
	}

	return nil
}

// Close releases database resources and marks the storage as closed.
// After Close is called, all operations will fail.
func (s *SQLiteStorage) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil
	}

	s.closed = true
	return s.db.Close()
}

// ListKeys returns all stored checkpoint keys (including expired ones).
// Returns nil if the storage has been closed.
func (s *SQLiteStorage) ListKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.closed {
		return nil
	}

	rows, err := s.db.Query("SELECT key FROM checkpoints")
	if err != nil {
		return nil
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			continue
		}
		keys = append(keys, key)
	}

	return keys
}

// GetByKey retrieves cached result by key, returns nil if not found.
// Returns (nil, false) if the checkpoint has expired or the storage has been closed.
func (s *SQLiteStorage) GetByKey(key string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.closed {
		return nil, false
	}

	var data []byte
	var expiresAt int64

	err := s.db.QueryRow(
		"SELECT data, expires_at FROM checkpoints WHERE key = ?",
		key,
	).Scan(&data, &expiresAt)

	if err == sql.ErrNoRows {
		return nil, false
	}
	if err != nil {
		return nil, false
	}

	// Check if entry has expired
	if expiresAt > 0 && time.Now().Unix() > expiresAt {
		return nil, false
	}

	return data, true
}

// DeleteKey deletes a checkpoint by key. Returns true if the key existed.
// Returns ErrStorageClosed if the storage has been closed.
func (s *SQLiteStorage) DeleteKey(key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return false, ErrStorageClosed
	}

	result, err := s.db.Exec("DELETE FROM checkpoints WHERE key = ?", key)
	if err != nil {
		return false, fmt.Errorf("failed to delete checkpoint: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}

	return affected > 0, nil
}

// CleanupExpired removes all expired entries from storage.
// Returns the number of entries removed.
func (s *SQLiteStorage) CleanupExpired() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return 0, ErrStorageClosed
	}

	result, err := s.db.Exec(
		"DELETE FROM checkpoints WHERE expires_at > 0 AND expires_at < ?",
		time.Now().Unix(),
	)
	if err != nil {
		return 0, fmt.Errorf("failed to cleanup expired entries: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}

	return int(affected), nil
}

// Vacuum runs SQLite VACUUM to reclaim unused space.
// This can be slow for large databases.
func (s *SQLiteStorage) Vacuum() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return ErrStorageClosed
	}

	_, err := s.db.Exec("VACUUM")
	if err != nil {
		return fmt.Errorf("failed to vacuum database: %w", err)
	}

	return nil
}

// Stats returns database statistics.
func (s *SQLiteStorage) Stats() (SQLiteStats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.closed {
		return SQLiteStats{}, ErrStorageClosed
	}

	var stats SQLiteStats

	// Get total count
	err := s.db.QueryRow("SELECT COUNT(*) FROM checkpoints").Scan(&stats.TotalEntries)
	if err != nil {
		return stats, fmt.Errorf("failed to count entries: %w", err)
	}

	// Get expired count
	err = s.db.QueryRow(
		"SELECT COUNT(*) FROM checkpoints WHERE expires_at > 0 AND expires_at < ?",
		time.Now().Unix(),
	).Scan(&stats.ExpiredEntries)
	if err != nil {
		return stats, fmt.Errorf("failed to count expired entries: %w", err)
	}

	// Get total data size
	err = s.db.QueryRow("SELECT COALESCE(SUM(LENGTH(data)), 0) FROM checkpoints").Scan(&stats.TotalDataBytes)
	if err != nil {
		return stats, fmt.Errorf("failed to calculate data size: %w", err)
	}

	return stats, nil
}

// SQLiteStats contains database statistics.
type SQLiteStats struct {
	TotalEntries   int64 // Total number of checkpoint entries
	ExpiredEntries int64 // Number of expired entries not yet cleaned up
	TotalDataBytes int64 // Total size of checkpoint data in bytes
}
