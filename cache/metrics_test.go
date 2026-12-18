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
