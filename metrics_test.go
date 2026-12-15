package pgkitx

import (
	"sync"
	"testing"
	"time"
)

func TestEachCounterCountsItsOwnThing(t *testing.T) {
	m := NewMetrics()
	m.IncrementConnections()
	m.IncrementConnections()
	m.IncrementFailedConnections()
	m.SetActiveConnections(7)
	m.IncrementQueries()
	m.IncrementQueries()
	m.IncrementQueries()
	m.IncrementFailedQueries()
	m.AddQueryDuration(1500 * time.Microsecond)
	m.AddQueryDuration(500 * time.Microsecond)
	m.IncrementHealthChecks()
	m.IncrementFailedHealthChecks()

	got := m.GetMetrics()
	want := Metrics{
		TotalConnections: 2, FailedConnections: 1, ActiveConnections: 7,
		TotalQueries: 3, FailedQueries: 1, QueryDuration: int64(2 * time.Millisecond),
		HealthChecks: 1, FailedHealthChecks: 1,
	}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestSetActiveConnectionsReplacesTheValue(t *testing.T) {
	m := NewMetrics()
	m.SetActiveConnections(9)
	m.SetActiveConnections(2)
	if got := m.GetMetrics().ActiveConnections; got != 2 {
		t.Errorf("active connections %d, want 2", got)
	}
}

func TestUpdateLastHealthCheckRecordsTheTime(t *testing.T) {
	m := NewMetrics()
	if m.GetMetrics().LastHealthCheck != 0 {
		t.Error("a new Metrics claims a health check already ran")
	}
	before := time.Now().Unix()
	m.UpdateLastHealthCheck()
	if got := m.GetMetrics().LastHealthCheck; got < before || got > time.Now().Unix() {
		t.Errorf("last health check %d, want about now (%d)", got, before)
	}
}

func TestGetMetricsReturnsACopy(t *testing.T) {
	m := NewMetrics()
	m.IncrementQueries()
	snapshot := m.GetMetrics()
	snapshot.TotalQueries = 100
	m.IncrementQueries()
	if got := m.GetMetrics().TotalQueries; got != 2 {
		t.Errorf("total queries %d: changing a snapshot must not change the counters", got)
	}
}

// Run with -race: the counters are updated by many goroutines at once, which is what a pool does.
func TestCountersAreSafeToUseFromManyGoroutines(t *testing.T) {
	const workers, each = 50, 200
	m := NewMetrics()
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < each; j++ {
				m.IncrementQueries()
				m.AddQueryDuration(time.Microsecond)
				_ = m.GetMetrics()
			}
		}()
	}
	wg.Wait()
	got := m.GetMetrics()
	if got.TotalQueries != workers*each || got.QueryDuration != int64(workers*each*time.Microsecond) {
		t.Errorf("queries %d, duration %d: some updates were lost", got.TotalQueries, got.QueryDuration)
	}
}
