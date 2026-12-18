package telemetry

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	latencyWindowSize = 128
	accessLogSize     = 20
)

// AccessLogEntry represents one recorded HTTP request in the live log tail.
type AccessLogEntry struct {
	Timestamp  string  `json:"timestamp"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Status     int     `json:"status"`
	DurationMs float64 `json:"durationMs"`
}

// Snapshot represents a point-in-time telemetry payload sent over REST and SSE.
type Snapshot struct {
	Timestamp      string           `json:"timestamp"`
	Environment    string           `json:"environment"`
	Hostname       string           `json:"hostname"`
	AppVersion     string           `json:"appVersion"`
	GitCommit      string           `json:"gitCommit"`
	UptimeSeconds  int64            `json:"uptimeSeconds"`
	UptimeHuman    string           `json:"uptimeHuman"`
	CPUUsagePct    float64          `json:"cpuUsagePct"`
	CPUCores       int              `json:"cpuCores"`
	Load1          float64          `json:"load1"`
	Load5          float64          `json:"load5"`
	Load15         float64          `json:"load15"`
	MemTotalMB     float64          `json:"memTotalMb"`
	MemUsedMB      float64          `json:"memUsedMb"`
	MemUsagePct    float64          `json:"memUsagePct"`
	GoVersion      string           `json:"goVersion"`
	GoOSArch       string           `json:"goOsArch"`
	Goroutines     int              `json:"goroutines"`
	HeapAllocMB    float64          `json:"heapAllocMb"`
	HeapSysMB      float64          `json:"heapSysMb"`
	NumGC          uint32           `json:"numGc"`
	LastGCPauseMs  float64          `json:"lastGcPauseMs"`
	TotalRequests  uint64           `json:"totalRequests"`
	ErrorsTotal    uint64           `json:"errorsTotal"`
	RequestsPerSec float64          `json:"requestsPerSec"`
	AvgLatencyMs   float64          `json:"avgLatencyMs"`
	P95LatencyMs   float64          `json:"p95LatencyMs"`
	ActiveSSE      int64            `json:"activeSse"`
	Ready          bool             `json:"ready"`
	RecentLogs     []AccessLogEntry `json:"recentLogs"`
}

type cpuSample struct {
	idle  uint64
	total uint64
	valid bool
}

// Collector gathers host, Go runtime, and HTTP request telemetry safely across goroutines.
type Collector struct {
	startedAt  time.Time
	appVersion string
	gitCommit  string
	hostname   string
	runtimeEnv string

	ready         atomic.Bool
	activeSSE     atomic.Int64
	totalRequests atomic.Uint64
	errorsTotal   atomic.Uint64
	status2xx     atomic.Uint64
	status4xx     atomic.Uint64
	status5xx     atomic.Uint64

	mu             sync.Mutex
	prevCPU        cpuSample
	lastSampleTime time.Time
	lastReqCount   uint64
	lastRPS        float64
	latenciesMs    []float64
	latencyCursor  int
	latencyFull    bool
	accessLogs     []AccessLogEntry
	logCursor      int
	logFull        bool
}

// NewCollector initializes a Collector with build metadata and initial CPU baseline.
func NewCollector(appVersion, gitCommit string) *Collector {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "unknown-host"
	}

	c := &Collector{
		startedAt:      time.Now().UTC(),
		appVersion:     appVersion,
		gitCommit:      gitCommit,
		hostname:       hostname,
		runtimeEnv:     detectEnvironment(),
		lastSampleTime: time.Now().UTC(),
		latenciesMs:    make([]float64, latencyWindowSize),
		accessLogs:     make([]AccessLogEntry, accessLogSize),
	}
	c.ready.Store(true)

	if statRaw, err := os.ReadFile("/proc/stat"); err == nil {
		c.prevCPU = parseProcStat(string(statRaw))
	}

	return c
}

// SetReady updates readiness status (e.g., false during graceful shutdown).
func (c *Collector) SetReady(ready bool) {
	c.ready.Store(ready)
}

// IsReady returns current readiness state.
func (c *Collector) IsReady() bool {
	return c.ready.Load()
}

// IncSSE increments active SSE connection count.
func (c *Collector) IncSSE() {
	c.activeSSE.Add(1)
}

// DecSSE decrements active SSE connection count.
func (c *Collector) DecSSE() {
	c.activeSSE.Add(-1)
}

// RecordRequest records an HTTP request outcome, duration, and log entry.
func (c *Collector) RecordRequest(method, path string, status int, duration time.Duration) {
	c.totalRequests.Add(1)

	switch {
	case status >= 500:
		c.errorsTotal.Add(1)
		c.status5xx.Add(1)
	case status >= 400:
		c.status4xx.Add(1)
	default:
		c.status2xx.Add(1)
	}

	durMs := float64(duration.Microseconds()) / 1000.0

	c.mu.Lock()
	defer c.mu.Unlock()

	if path != "/api/v1/stream" {
		c.latenciesMs[c.latencyCursor] = durMs
		c.latencyCursor = (c.latencyCursor + 1) % latencyWindowSize
		if c.latencyCursor == 0 {
			c.latencyFull = true
		}
	}

	c.accessLogs[c.logCursor] = AccessLogEntry{
		Timestamp:  time.Now().UTC().Format("15:04:05"),
		Method:     method,
		Path:       path,
		Status:     status,
		DurationMs: round2(durMs),
	}
	c.logCursor = (c.logCursor + 1) % accessLogSize
	if c.logCursor == 0 {
		c.logFull = true
	}
}

// Snapshot computes and returns current system, Go runtime, and HTTP telemetry.
func (c *Collector) Snapshot() Snapshot {
	now := time.Now().UTC()
	uptime := now.Sub(c.startedAt)

	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	cpuPct := c.sampleCPUPercent()
	load1, load5, load15 := readLoadAvg()
	memTotalMB, memUsedMB, memPct := readMemoryMB()

	totalReqs := c.totalRequests.Load()

	c.mu.Lock()
	elapsed := now.Sub(c.lastSampleTime).Seconds()
	if elapsed >= 0.4 {
		deltaReqs := totalReqs - c.lastReqCount
		c.lastRPS = round2(float64(deltaReqs) / elapsed)
		c.lastReqCount = totalReqs
		c.lastSampleTime = now
	}
	rps := c.lastRPS
	avgLat, p95Lat := c.computeLatencyStatsLocked()
	logs := c.copyAccessLogsLocked()
	c.mu.Unlock()

	var lastPauseMs float64
	if memStats.NumGC > 0 {
		idx := (memStats.NumGC + 255) % 256
		lastPauseMs = round2(float64(memStats.PauseNs[idx]) / 1e6)
	}

	if memTotalMB == 0 {
		memTotalMB = round2(float64(memStats.Sys) / (1024 * 1024))
		memUsedMB = round2(float64(memStats.Alloc) / (1024 * 1024))
		if memTotalMB > 0 {
			memPct = round2((memUsedMB / memTotalMB) * 100)
		}
	}

	return Snapshot{
		Timestamp:      now.Format(time.RFC3339),
		Environment:    c.runtimeEnv,
		Hostname:       c.hostname,
		AppVersion:     c.appVersion,
		GitCommit:      c.gitCommit,
		UptimeSeconds:  int64(uptime.Seconds()),
		UptimeHuman:    formatDuration(uptime),
		CPUUsagePct:    cpuPct,
		CPUCores:       runtime.NumCPU(),
		Load1:          load1,
		Load5:          load5,
		Load15:         load15,
		MemTotalMB:     memTotalMB,
		MemUsedMB:      memUsedMB,
		MemUsagePct:    memPct,
		GoVersion:      runtime.Version(),
		GoOSArch:       runtime.GOOS + "/" + runtime.GOARCH,
		Goroutines:     runtime.NumGoroutine(),
		HeapAllocMB:    round2(float64(memStats.HeapAlloc) / (1024 * 1024)),
		HeapSysMB:      round2(float64(memStats.HeapSys) / (1024 * 1024)),
		NumGC:          memStats.NumGC,
		LastGCPauseMs:  lastPauseMs,
		TotalRequests:  totalReqs,
		ErrorsTotal:    c.errorsTotal.Load(),
		RequestsPerSec: rps,
		AvgLatencyMs:   avgLat,
		P95LatencyMs:   p95Lat,
		ActiveSSE:      c.activeSSE.Load(),
		Ready:          c.ready.Load(),
		RecentLogs:     logs,
	}
}

// PrometheusText renders metrics in Prometheus text exposition format (0.0.4).
func (c *Collector) PrometheusText() string {
	snap := c.Snapshot()
	var b strings.Builder

	b.WriteString("# HELP app_info Application build and runtime metadata.\n")
	b.WriteString("# TYPE app_info gauge\n")
	fmt.Fprintf(&b, "app_info{version=%q,commit=%q,env=%q} 1\n", snap.AppVersion, snap.GitCommit, snap.Environment)

	b.WriteString("# HELP process_uptime_seconds Seconds since process startup.\n")
	b.WriteString("# TYPE process_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "process_uptime_seconds %d\n", snap.UptimeSeconds)

	b.WriteString("# HELP host_cpu_usage_percent Estimated host CPU utilization percent.\n")
	b.WriteString("# TYPE host_cpu_usage_percent gauge\n")
	fmt.Fprintf(&b, "host_cpu_usage_percent %.2f\n", snap.CPUUsagePct)

	b.WriteString("# HELP host_memory_usage_percent Host or runtime memory usage percent.\n")
	b.WriteString("# TYPE host_memory_usage_percent gauge\n")
	fmt.Fprintf(&b, "host_memory_usage_percent %.2f\n", snap.MemUsagePct)

	b.WriteString("# HELP go_goroutines Number of goroutines that currently exist.\n")
	b.WriteString("# TYPE go_goroutines gauge\n")
	fmt.Fprintf(&b, "go_goroutines %d\n", snap.Goroutines)

	b.WriteString("# HELP go_heap_alloc_megabytes Allocated Go heap objects in MiB.\n")
	b.WriteString("# TYPE go_heap_alloc_megabytes gauge\n")
	fmt.Fprintf(&b, "go_heap_alloc_megabytes %.2f\n", snap.HeapAllocMB)

	b.WriteString("# HELP http_requests_total Total HTTP requests processed by status class.\n")
	b.WriteString("# TYPE http_requests_total counter\n")
	fmt.Fprintf(&b, "http_requests_total{code=\"2xx\"} %d\n", c.status2xx.Load())
	fmt.Fprintf(&b, "http_requests_total{code=\"4xx\"} %d\n", c.status4xx.Load())
	fmt.Fprintf(&b, "http_requests_total{code=\"5xx\"} %d\n", c.status5xx.Load())

	b.WriteString("# HELP http_request_latency_p95_milliseconds Rolling P95 HTTP request latency in ms.\n")
	b.WriteString("# TYPE http_request_latency_p95_milliseconds gauge\n")
	fmt.Fprintf(&b, "http_request_latency_p95_milliseconds %.2f\n", snap.P95LatencyMs)

	b.WriteString("# HELP sse_active_clients Number of connected SSE dashboard subscribers.\n")
	b.WriteString("# TYPE sse_active_clients gauge\n")
	fmt.Fprintf(&b, "sse_active_clients %d\n", snap.ActiveSSE)

	return b.String()
}

func (c *Collector) sampleCPUPercent() float64 {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	curr := parseProcStat(string(raw))
	if !curr.valid {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.prevCPU.valid || curr.total <= c.prevCPU.total {
		c.prevCPU = curr
		return 0
	}

	totalDelta := curr.total - c.prevCPU.total
	idleDelta := curr.idle - c.prevCPU.idle
	c.prevCPU = curr

	if totalDelta == 0 {
		return 0
	}
	usage := (float64(totalDelta-idleDelta) / float64(totalDelta)) * 100.0
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	return round2(usage)
}

func (c *Collector) computeLatencyStatsLocked() (avg, p95 float64) {
	count := c.latencyCursor
	if c.latencyFull {
		count = latencyWindowSize
	}
	if count == 0 {
		return 0, 0
	}

	values := make([]float64, count)
	copy(values, c.latenciesMs[:count])

	var sum float64
	for _, v := range values {
		sum += v
	}
	avg = round2(sum / float64(count))

	sort.Float64s(values)
	idx := int(math.Ceil(0.95*float64(count))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= count {
		idx = count - 1
	}
	p95 = round2(values[idx])
	return avg, p95
}

func (c *Collector) copyAccessLogsLocked() []AccessLogEntry {
	count := c.logCursor
	if c.logFull {
		count = accessLogSize
	}
	if count == 0 {
		return []AccessLogEntry{}
	}

	out := make([]AccessLogEntry, 0, count)
	// Return newest first for dashboard log tail display.
	for i := 0; i < count; i++ {
		idx := (c.logCursor - 1 - i + accessLogSize) % accessLogSize
		out = append(out, c.accessLogs[idx])
	}
	return out
}

func parseProcStat(content string) cpuSample {
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return cpuSample{}
		}
		var total, idle uint64
		for i, field := range fields[1:] {
			val, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return cpuSample{}
			}
			total += val
			// idle (index 3) and iowait (index 4)
			if i == 3 || i == 4 {
				idle += val
			}
		}
		return cpuSample{idle: idle, total: total, valid: true}
	}
	return cpuSample{}
}

func readLoadAvg() (l1, l5, l15 float64) {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return round2(l1), round2(l5), round2(l15)
}

func readMemoryMB() (totalMB, usedMB, usagePct float64) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0
	}
	var totalKB, availKB, freeKB uint64
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB = val
		case "MemAvailable:":
			availKB = val
		case "MemFree:":
			freeKB = val
		}
	}
	if totalKB == 0 {
		return 0, 0, 0
	}
	if availKB == 0 {
		availKB = freeKB
	}
	usedKB := totalKB - availKB
	totalMB = round2(float64(totalKB) / 1024.0)
	usedMB = round2(float64(usedKB) / 1024.0)
	usagePct = round2((float64(usedKB) / float64(totalKB)) * 100.0)
	return totalMB, usedMB, usagePct
}

func detectEnvironment() string {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return "Kubernetes Pod"
	}
	if _, err := os.Stat("/var/run/secrets/kubernetes.io/serviceaccount/token"); err == nil {
		return "Kubernetes Pod"
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "Docker Container"
	}
	return "Local Host"
}

func formatDuration(d time.Duration) string {
	secs := int64(d.Seconds())
	days := secs / 86400
	hours := (secs % 86400) / 3600
	mins := (secs % 3600) / 60
	remSecs := secs % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm %ds", hours, mins, remSecs)
	}
	if mins > 0 {
		return fmt.Sprintf("%dm %ds", mins, remSecs)
	}
	return fmt.Sprintf("%ds", remSecs)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
