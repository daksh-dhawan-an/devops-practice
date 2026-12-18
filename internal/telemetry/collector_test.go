package telemetry

import (
	"strings"
	"testing"
	"time"
)

func TestParseProcStat(t *testing.T) {
	sample := "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 50 0 25 400 25 0 0 0 0 0\n"
	parsed := parseProcStat(sample)
	if !parsed.valid {
		t.Fatal("expected valid cpuSample")
	}
	if parsed.idle != 850 {
		t.Fatalf("expected idle 850, got %d", parsed.idle)
	}
	if parsed.total != 1000 {
		t.Fatalf("expected total 1000, got %d", parsed.total)
	}
}

func TestRecordRequestAndSnapshot(t *testing.T) {
	c := NewCollector("1.2.3", "abc1234")
	c.RecordRequest("GET", "/", 200, 12*time.Millisecond)
	c.RecordRequest("GET", "/missing", 404, 4*time.Millisecond)
	c.RecordRequest("POST", "/fail", 500, 40*time.Millisecond)

	snap := c.Snapshot()
	if snap.TotalRequests != 3 {
		t.Fatalf("expected 3 total requests, got %d", snap.TotalRequests)
	}
	if snap.ErrorsTotal != 1 {
		t.Fatalf("expected 1 5xx error, got %d", snap.ErrorsTotal)
	}
	if len(snap.RecentLogs) != 3 {
		t.Fatalf("expected 3 recent logs, got %d", len(snap.RecentLogs))
	}
	if snap.RecentLogs[0].Path != "/fail" {
		t.Fatalf("expected newest log first (/fail), got %q", snap.RecentLogs[0].Path)
	}
	if snap.P95LatencyMs < 12 {
		t.Fatalf("expected P95 >= 12ms, got %.2f", snap.P95LatencyMs)
	}
}

func TestPrometheusOutput(t *testing.T) {
	c := NewCollector("1.0.0", "deadbeef")
	c.RecordRequest("GET", "/healthz", 200, 2*time.Millisecond)

	out := c.PrometheusText()
	for _, want := range []string{
		"app_info{",
		"go_goroutines ",
		"http_requests_total{code=\"2xx\"} 1",
		"sse_active_clients ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected Prometheus output to contain %q", want)
		}
	}
}

func TestHubSubscribeReceivesInitialAndUnsubscribes(t *testing.T) {
	c := NewCollector("1.0.0", "dev")
	hub := NewHub(c)

	ch, cleanup := hub.Subscribe()
	select {
	case msg := <-ch:
		if !strings.Contains(string(msg), "\"appVersion\":\"1.0.0\"") {
			t.Fatalf("unexpected initial SSE payload: %s", string(msg))
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for initial SSE payload")
	}

	if got := c.Snapshot().ActiveSSE; got != 1 {
		t.Fatalf("expected 1 active SSE client, got %d", got)
	}
	cleanup()
	if got := c.Snapshot().ActiveSSE; got != 0 {
		t.Fatalf("expected 0 active SSE clients after cleanup, got %d", got)
	}
}

func TestHubMaxClientsAndCloseAll(t *testing.T) {
	c := NewCollector("1.0.0", "dev")
	hub := NewHubWithLimit(c, 1)

	ch1, cleanup1, ok := hub.TrySubscribe()
	if !ok {
		t.Fatal("expected first subscriber to succeed")
	}
	defer cleanup1()

	if _, _, ok2 := hub.TrySubscribe(); ok2 {
		t.Fatal("expected second subscriber to be rejected when maxClients=1")
	}

	hub.CloseAll()
	if got := c.Snapshot().ActiveSSE; got != 0 {
		t.Fatalf("expected 0 active SSE clients after CloseAll, got %d", got)
	}
	// Drain initial payload then verify channel is closed.
	<-ch1
	if _, open := <-ch1; open {
		t.Fatal("expected subscriber channel to be closed after CloseAll")
	}
}
