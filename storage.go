package reprise

import (
	"fmt"
	"strings"
)

// Location represents a point in code execution
type Location struct {
	File   string   // Source file path
	Line   int      // Line number
	Scopes []string // Active scopes (task names + loop vars)
	Index  int      // Call counter for this location+scopes
}

// Storage handles checkpoint persistence and key generation
type Storage interface {
	// MakeKey generates a storage key from execution location
	// Key format is owned by the storage implementation
	MakeKey(loc Location) string

	// Get retrieves cached result, returns nil if not found
	Get(loc Location) ([]byte, bool)

	// Set stores a result for this location
	Set(loc Location, data []byte) error

	// Reset clears all checkpoints
	Reset() error

	// Close releases any resources
	Close() error
}

// InspectableStorage is an optional interface for storage implementations
// that support checkpoint inspection for debugging and tooling.
type InspectableStorage interface {
	Storage

	// ListKeys returns all stored checkpoint keys.
	ListKeys() []string

	// GetByKey retrieves cached result by key, returns nil if not found.
	GetByKey(key string) ([]byte, bool)

	// DeleteKey deletes a checkpoint by key. Returns true if the key existed.
	// Returns an error if the deletion could not be persisted to storage.
	DeleteKey(key string) (bool, error)
}

// defaultMakeKey generates a human-readable key from location
// Format: [scope1][scope2]#index or file:line[scope1][scope2]#index
func defaultMakeKey(loc Location) string {
	var b strings.Builder

	// If we have scopes, use them as the primary identifier
	if len(loc.Scopes) > 0 {
		for _, scope := range loc.Scopes {
			b.WriteString("[")
			b.WriteString(escapeScope(scope))
			b.WriteString("]")
		}
	} else {
		// Fall back to file:line if no scopes
		b.WriteString(fmt.Sprintf("%s:%d", loc.File, loc.Line))
	}

	b.WriteString(fmt.Sprintf("#%d", loc.Index))
	return b.String()
}

// escapeScope escapes special characters in scope names to prevent key collisions.
// Characters [ ] # and \ are escaped with backslash.
func escapeScope(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '[', ']', '#', '\\':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
