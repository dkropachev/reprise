package reprise

import (
	"slices"
	"testing"
)

func TestSortedMapNewSortedMap(t *testing.T) {
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	sm := NewSortedMap(m)

	// Verify keys are sorted
	expectedKeys := []string{"alpha", "bravo", "charlie"}
	if !slices.Equal(sm.keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, sm.keys)
	}
}

func TestSortedMapNewSortedMapInts(t *testing.T) {
	m := map[int]string{
		30: "thirty",
		10: "ten",
		20: "twenty",
	}

	sm := NewSortedMap(m)

	// Verify keys are sorted (by string representation: "10", "20", "30")
	expectedKeys := []int{10, 20, 30}
	if !slices.Equal(sm.keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, sm.keys)
	}
}

func TestSortedMapKeys(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	sm := NewSortedMap(m)

	var keys []string
	for k := range sm.Keys(r) {
		keys = append(keys, k)
	}

	expectedKeys := []string{"alpha", "bravo", "charlie"}
	if !slices.Equal(keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, keys)
	}
}

func TestSortedMapValues(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	sm := NewSortedMap(m)

	var values []int
	for v := range sm.Values(r) {
		values = append(values, v)
	}

	// Values should be in sorted key order: alpha=1, bravo=2, charlie=3
	expectedValues := []int{1, 2, 3}
	if !slices.Equal(values, expectedValues) {
		t.Errorf("expected values %v, got %v", expectedValues, values)
	}
}

func TestSortedMapAll(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	sm := NewSortedMap(m)

	var keys []string
	var values []int
	for k, v := range sm.All(r) {
		keys = append(keys, k)
		values = append(values, v)
	}

	expectedKeys := []string{"alpha", "bravo", "charlie"}
	expectedValues := []int{1, 2, 3}
	if !slices.Equal(keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, keys)
	}
	if !slices.Equal(values, expectedValues) {
		t.Errorf("expected values %v, got %v", expectedValues, values)
	}
}

func TestSortedMapRefresh(t *testing.T) {
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
	}

	sm := NewSortedMap(m)

	// Add a new key
	m["bravo"] = 2

	// Keys should still be stale (without Refresh)
	expectedStale := []string{"alpha", "charlie"}
	if !slices.Equal(sm.keys, expectedStale) {
		t.Errorf("expected stale keys %v, got %v", expectedStale, sm.keys)
	}

	// Refresh the sorted map
	sm.Refresh()

	// Now keys should include the new key in sorted order
	expectedFresh := []string{"alpha", "bravo", "charlie"}
	if !slices.Equal(sm.keys, expectedFresh) {
		t.Errorf("expected refreshed keys %v, got %v", expectedFresh, sm.keys)
	}
}

func TestSortedMapRefreshAfterDelete(t *testing.T) {
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	sm := NewSortedMap(m)

	// Delete a key
	delete(m, "bravo")

	// Refresh the sorted map
	sm.Refresh()

	// Keys should reflect the deletion
	expectedKeys := []string{"alpha", "charlie"}
	if !slices.Equal(sm.keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, sm.keys)
	}
}

func TestSortedMapEmptyMap(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{}

	sm := NewSortedMap(m)

	// Verify empty map works
	if len(sm.keys) != 0 {
		t.Errorf("expected empty keys, got %v", sm.keys)
	}

	// Iterate over empty map
	count := 0
	for range sm.Keys(r) {
		count++
	}
	if count != 0 {
		t.Errorf("expected 0 iterations, got %d", count)
	}
}

func TestSortedMapEarlyBreak(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	sm := NewSortedMap(m)

	// Break early from Keys iterator
	var keys []string
	for k := range sm.Keys(r) {
		keys = append(keys, k)
		if len(keys) == 2 {
			break
		}
	}

	expectedKeys := []string{"alpha", "bravo"}
	if !slices.Equal(keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, keys)
	}
}

func TestSortedMapWithScopes(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"b": 2,
		"a": 1,
	}

	sm := NewSortedMap(m)

	// Track execution with caching
	callCount := 0
	var results []int

	for k, v := range sm.All(r) {
		result, err := DoWith(r, func() (int, error) {
			callCount++
			return v * 10, nil
		})
		if err != nil {
			t.Fatalf("unexpected error for key %s: %v", k, err)
		}
		results = append(results, result)
	}

	expectedResults := []int{10, 20}
	if !slices.Equal(results, expectedResults) {
		t.Errorf("expected results %v, got %v", expectedResults, results)
	}
	if callCount != 2 {
		t.Errorf("expected callCount=2, got %d", callCount)
	}

	// Second iteration should use cache
	results = nil
	for k, v := range sm.All(r) {
		result, err := DoWith(r, func() (int, error) {
			callCount++
			return v * 10, nil
		})
		if err != nil {
			t.Fatalf("unexpected error for key %s: %v", k, err)
		}
		results = append(results, result)
	}

	if !slices.Equal(results, expectedResults) {
		t.Errorf("expected cached results %v, got %v", expectedResults, results)
	}
	if callCount != 2 {
		t.Errorf("expected callCount=2 (cached), got %d", callCount)
	}
}

func TestWrapSlice(t *testing.T) {
	r := New(NewMemoryStorage())
	s := []string{"alpha", "bravo", "charlie"}

	var values []string
	for v := range WrapSlice(r, s) {
		values = append(values, v)
	}

	if !slices.Equal(values, s) {
		t.Errorf("expected %v, got %v", s, values)
	}
}

func TestWrapSliceWithCaching(t *testing.T) {
	r := New(NewMemoryStorage())
	s := []string{"a", "b"}

	callCount := 0
	var results []string

	for v := range WrapSlice(r, s) {
		result, err := DoWith(r, func() (string, error) {
			callCount++
			return v + "_processed", nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		results = append(results, result)
	}

	expectedResults := []string{"a_processed", "b_processed"}
	if !slices.Equal(results, expectedResults) {
		t.Errorf("expected %v, got %v", expectedResults, results)
	}
	if callCount != 2 {
		t.Errorf("expected callCount=2, got %d", callCount)
	}

	// Second iteration should use cache
	results = nil
	for v := range WrapSlice(r, s) {
		result, err := DoWith(r, func() (string, error) {
			callCount++
			return v + "_processed", nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		results = append(results, result)
	}

	if !slices.Equal(results, expectedResults) {
		t.Errorf("expected cached %v, got %v", expectedResults, results)
	}
	if callCount != 2 {
		t.Errorf("expected callCount=2 (cached), got %d", callCount)
	}
}

func TestWrapMap(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"charlie": 3,
		"alpha":   1,
		"bravo":   2,
	}

	var keys []string
	var values []int
	for k, v := range WrapMap(r, m) {
		keys = append(keys, k)
		values = append(values, v)
	}

	// Should be in sorted order
	expectedKeys := []string{"alpha", "bravo", "charlie"}
	expectedValues := []int{1, 2, 3}
	if !slices.Equal(keys, expectedKeys) {
		t.Errorf("expected keys %v, got %v", expectedKeys, keys)
	}
	if !slices.Equal(values, expectedValues) {
		t.Errorf("expected values %v, got %v", expectedValues, values)
	}
}

func TestWrapMapWithCaching(t *testing.T) {
	r := New(NewMemoryStorage())
	m := map[string]int{
		"b": 2,
		"a": 1,
	}

	callCount := 0
	var results []int

	for k, v := range WrapMap(r, m) {
		result, err := DoWith(r, func() (int, error) {
			callCount++
			return v * 10, nil
		})
		if err != nil {
			t.Fatalf("unexpected error for key %s: %v", k, err)
		}
		results = append(results, result)
	}

	expectedResults := []int{10, 20}
	if !slices.Equal(results, expectedResults) {
		t.Errorf("expected %v, got %v", expectedResults, results)
	}
	if callCount != 2 {
		t.Errorf("expected callCount=2, got %d", callCount)
	}

	// Second iteration should use cache
	results = nil
	for k, v := range WrapMap(r, m) {
		result, err := DoWith(r, func() (int, error) {
			callCount++
			return v * 10, nil
		})
		if err != nil {
			t.Fatalf("unexpected error for key %s: %v", k, err)
		}
		results = append(results, result)
	}

	if !slices.Equal(results, expectedResults) {
		t.Errorf("expected cached %v, got %v", expectedResults, results)
	}
	if callCount != 2 {
		t.Errorf("expected callCount=2 (cached), got %d", callCount)
	}
}
