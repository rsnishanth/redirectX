package cache

import "testing"

func TestStatsZeroRequests(t *testing.T) {
	var m Metrics
	h, mi, rate := m.Stats()
	if h != 0 || mi != 0 || rate != 0 {
		t.Errorf("Stats = %d, %d, %v; want zeros", h, mi, rate)
	}
}

func TestStatsHitRate(t *testing.T) {
	var m Metrics
	m.hits.Add(9)
	m.misses.Add(1)
	h, mi, rate := m.Stats()
	if h != 9 || mi != 1 || rate != 0.9 {
		t.Errorf("Stats = %d, %d, %v; want 9, 1, 0.9", h, mi, rate)
	}
}

func TestSnapshotZeroRequests(t *testing.T) {
	var m Metrics
	got := m.Snapshot()
	want := MetricsSnapshot{}
	if got != want {
		t.Errorf("Snapshot = %+v, want %+v", got, want)
	}

	var nilMetrics *Metrics
	if got := nilMetrics.Snapshot(); got != want {
		t.Errorf("nil Snapshot = %+v, want %+v", got, want)
	}
	if h, mi, rate := nilMetrics.Stats(); h != 0 || mi != 0 || rate != 0 {
		t.Errorf("nil Stats = %d, %d, %v; want zeros", h, mi, rate)
	}
}

func TestSnapshotCountersAndHitRate(t *testing.T) {
	var m Metrics
	m.hits.Add(7)
	m.negativeHits.Add(2)
	m.misses.Add(1)
	m.errors.Add(3)
	m.coalesced.Add(4)

	got := m.Snapshot()
	want := MetricsSnapshot{
		Hits:         7,
		Misses:       1,
		NegativeHits: 2,
		Errors:       3,
		Coalesced:    4,
		HitRate:      0.9,
	}
	if got != want {
		t.Errorf("Snapshot = %+v, want %+v", got, want)
	}

	// Stats remains backward-compatible with positive hits and misses.
	h, mi, rate := m.Stats()
	if h != 7 || mi != 1 || rate != 0.875 {
		t.Errorf("Stats = %d, %d, %v; want 7, 1, 0.875", h, mi, rate)
	}
}
