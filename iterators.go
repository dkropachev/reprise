package reprise

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"sort"
)

// keyWithStr pairs a key with its precomputed string representation
// to avoid calling fmt.Sprint() multiple times during sorting.
type keyWithStr[K any] struct {
	key K
	str string
}

// sortMapKeys collects map keys and sorts them by string representation.
// Optimized to compute string representation only once per key.
func sortMapKeys[K comparable, V any](m map[K]V) []keyWithStr[K] {
	keys := make([]keyWithStr[K], 0, len(m))
	for k := range m {
		keys = append(keys, keyWithStr[K]{key: k, str: fmt.Sprint(k)})
	}
	slices.SortFunc(keys, func(a, b keyWithStr[K]) int {
		return cmp.Compare(a.str, b.str)
	})
	return keys
}

// V creates a scoped iterator for inline string values.
//
// WARNING: Not safe for concurrent use. The scope stack is shared across all
// goroutines using this Reprise instance. For concurrent workloads, use
// separate Reprise instances per goroutine.
func (r *Reprise) V(vals ...string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, v := range vals {
			r.pushScope(v)
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Items creates a scoped iterator for slice values
func Items[T any](r *Reprise, s []T) iter.Seq[T] {
	return func(yield func(T) bool) {
		for _, v := range s {
			r.pushScope(fmt.Sprint(v))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Indexed creates a scoped iterator for slice values with index
func Indexed[T any](r *Reprise, s []T) iter.Seq2[int, T] {
	return func(yield func(int, T) bool) {
		for i, v := range s {
			r.pushScope(fmt.Sprint(v))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(i, v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Slice is an alias for Items
func Slice[T any](r *Reprise, s []T) iter.Seq[T] {
	return Items(r, s)
}

// SliceBy creates a scoped iterator with custom key function
func SliceBy[T any](r *Reprise, s []T, keyFn func(T) string) iter.Seq[T] {
	return func(yield func(T) bool) {
		for _, v := range s {
			r.pushScope(keyFn(v))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Keys creates a scoped iterator for map keys in deterministic order
func Keys[K comparable, V any](r *Reprise, m map[K]V) iter.Seq[K] {
	return func(yield func(K) bool) {
		// Collect and sort keys (string representation computed once per key)
		sortedKeys := sortMapKeys(m)

		for _, kws := range sortedKeys {
			r.pushScope(kws.str)
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(kws.key)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Values creates a scoped iterator for map values in deterministic order (sorted by key)
func Values[K comparable, V any](r *Reprise, m map[K]V) iter.Seq[V] {
	return func(yield func(V) bool) {
		// Collect and sort keys (string representation computed once per key)
		sortedKeys := sortMapKeys(m)

		for _, kws := range sortedKeys {
			r.pushScope(kws.str)
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(m[kws.key])
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// All creates a scoped iterator for map key-value pairs in deterministic order
func All[K comparable, V any](r *Reprise, m map[K]V) iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		// Collect and sort keys (string representation computed once per key)
		sortedKeys := sortMapKeys(m)

		for _, kws := range sortedKeys {
			r.pushScope(kws.str)
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(kws.key, m[kws.key])
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Wrap wraps any iter.Seq with scope tracking
func Wrap[T any](r *Reprise, it iter.Seq[T]) iter.Seq[T] {
	return func(yield func(T) bool) {
		for v := range it {
			r.pushScope(fmt.Sprint(v))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Wrap2 wraps any iter.Seq2 with scope tracking
func Wrap2[K, V any](r *Reprise, it iter.Seq2[K, V]) iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for k, v := range it {
			r.pushScope(fmt.Sprint(k))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(k, v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// WrapBy wraps any iter.Seq with custom key function
func WrapBy[T any](r *Reprise, it iter.Seq[T], keyFn func(T) string) iter.Seq[T] {
	return func(yield func(T) bool) {
		for v := range it {
			r.pushScope(keyFn(v))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(v)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// WrapSlice wraps slices.Values with scope tracking
func WrapSlice[T any](r *Reprise, s []T) iter.Seq[T] {
	return Wrap(r, slices.Values(s))
}

// WrapMap wraps a map with scope tracking in deterministic order
func WrapMap[K comparable, V any](r *Reprise, m map[K]V) iter.Seq2[K, V] {
	return All(r, m)
}

// SortedMap wraps a map with cached sorted keys for efficient repeated iteration.
// Use this when iterating over the same map multiple times to avoid re-sorting.
// Note: The cached keys become stale if the underlying map is modified.
type SortedMap[K comparable, V any] struct {
	m    map[K]V
	keys []K
}

// NewSortedMap creates a SortedMap with pre-sorted keys.
// The keys are sorted once at creation time by their string representation.
func NewSortedMap[K comparable, V any](m map[K]V) *SortedMap[K, V] {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j])
	})
	return &SortedMap[K, V]{m: m, keys: keys}
}

// Keys creates a scoped iterator for map keys using cached sorted order.
func (sm *SortedMap[K, V]) Keys(r *Reprise) iter.Seq[K] {
	return func(yield func(K) bool) {
		for _, k := range sm.keys {
			r.pushScope(fmt.Sprint(k))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(k)
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Values creates a scoped iterator for map values using cached sorted order.
func (sm *SortedMap[K, V]) Values(r *Reprise) iter.Seq[V] {
	return func(yield func(V) bool) {
		for _, k := range sm.keys {
			r.pushScope(fmt.Sprint(k))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(sm.m[k])
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// All creates a scoped iterator for map key-value pairs using cached sorted order.
func (sm *SortedMap[K, V]) All(r *Reprise) iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for _, k := range sm.keys {
			r.pushScope(fmt.Sprint(k))
			shouldContinue := func() bool {
				defer r.popScope()
				return yield(k, sm.m[k])
			}()
			if !shouldContinue {
				return
			}
		}
	}
}

// Refresh re-sorts the keys from the underlying map.
// Call this after modifying the map to update the cached key order.
func (sm *SortedMap[K, V]) Refresh() {
	sm.keys = make([]K, 0, len(sm.m))
	for k := range sm.m {
		sm.keys = append(sm.keys, k)
	}
	sort.Slice(sm.keys, func(i, j int) bool {
		return fmt.Sprint(sm.keys[i]) < fmt.Sprint(sm.keys[j])
	})
}
