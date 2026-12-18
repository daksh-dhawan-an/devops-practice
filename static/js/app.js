(() => {
  "use strict";

  const MAX_HISTORY = 40;
  const history = {
    cpu: [],
    mem: [],
    p95: [],
  };

  let eventSource = null;
  let streamPaused = false;
  let pollTimer = null;

  const el = (id) => document.getElementById(id);

  function initTheme() {
    const saved = localStorage.getItem("devops-theme");
    const root = document.documentElement;
    if (saved === "light" || saved === "dark") {
      root.setAttribute("data-theme", saved);
    }

    const btn = el("theme-toggle");
    if (!btn) return;
    btn.addEventListener("click", () => {
      const next = root.getAttribute("data-theme") === "light" ? "dark" : "light";
      root.setAttribute("data-theme", next);
      localStorage.setItem("devops-theme", next);
    });
  }

  function setStreamState(state, label) {
    const badge = el("stream-badge");
    const text = el("stream-status-text");
    if (!badge || !text) return;

    badge.classList.remove("status-ok", "status-connecting", "status-paused");
    if (state === "live") {
      badge.classList.add("status-ok");
    } else if (state === "paused") {
      badge.classList.add("status-paused");
    } else {
      badge.classList.add("status-connecting");
    }
    text.textContent = label;
  }

  function clampPct(value) {
    const num = Number(value) || 0;
    return Math.max(0, Math.min(100, num));
  }

  function pushSample(snap) {
    history.cpu.push(clampPct(snap.cpuUsagePct));
    history.mem.push(clampPct(snap.memUsagePct));
    history.p95.push(Math.max(0, Number(snap.p95LatencyMs) || 0));

    if (history.cpu.length > MAX_HISTORY) history.cpu.shift();
    if (history.mem.length > MAX_HISTORY) history.mem.shift();
    if (history.p95.length > MAX_HISTORY) history.p95.shift();
  }

  function renderChart() {
    const svg = el("telemetry-chart");
    if (!svg) return;

    const width = 800;
    const height = 200;
    const padX = 12;
    const padY = 14;
    const usableW = width - padX * 2;
    const usableH = height - padY * 2;

    const maxLatency = Math.max(10, ...history.p95);

    const buildPath = (series, maxVal) => {
      if (series.length === 0) return "";
      if (series.length === 1) {
        const y = padY + usableH - (series[0] / maxVal) * usableH;
        return `M ${padX} ${y.toFixed(1)} L ${(padX + usableW).toFixed(1)} ${y.toFixed(1)}`;
      }
      return series
        .map((val, idx) => {
          const x = padX + (idx / (MAX_HISTORY - 1)) * usableW;
          const y = padY + usableH - (Math.min(val, maxVal) / maxVal) * usableH;
          return `${idx === 0 ? "M" : "L"} ${x.toFixed(1)} ${y.toFixed(1)}`;
        })
        .join(" ");
    };

    const gridLines = [0.25, 0.5, 0.75]
      .map((ratio) => {
        const y = padY + usableH * ratio;
        return `<line x1="${padX}" y1="${y.toFixed(1)}" x2="${width - padX}" y2="${y.toFixed(1)}" stroke="rgba(148,163,184,0.16)" stroke-dasharray="4 4" />`;
      })
      .join("");

    const cpuPath = buildPath(history.cpu, 100);
    const memPath = buildPath(history.mem, 100);
    const latPath = buildPath(history.p95, maxLatency);

    svg.innerHTML = `
      ${gridLines}
      <path d="${memPath}" fill="none" stroke="var(--mem)" stroke-width="2.2" stroke-linecap="round" />
      <path d="${cpuPath}" fill="none" stroke="var(--accent)" stroke-width="2.5" stroke-linecap="round" />
      <path d="${latPath}" fill="none" stroke="var(--ok)" stroke-width="2.2" stroke-linecap="round" />
    `;
  }

  function escapeHTML(str) {
    return String(str)
      .replaceAll("&", "&amp;")
      .replaceAll("<", "&lt;")
      .replaceAll(">", "&gt;")
      .replaceAll('"', "&quot;")
      .replaceAll("'", "&#39;");
  }

  function renderAccessLogs(logs) {
    const tbody = el("access-log-body");
    if (!tbody) return;

    if (!Array.isArray(logs) || logs.length === 0) {
      tbody.innerHTML = `<tr><td colspan="5" class="muted">Waiting for HTTP traffic...</td></tr>`;
      return;
    }

    tbody.innerHTML = logs
      .map((entry) => {
        const cls = entry.status >= 500 ? "code-err" : entry.status >= 400 ? "code-warn" : "code-ok";
        return `
          <tr>
            <td class="mono">${escapeHTML(entry.timestamp)}</td>
            <td class="mono">${escapeHTML(entry.method)}</td>
            <td class="mono">${escapeHTML(entry.path)}</td>
            <td><span class="code-badge ${cls}">${Number(entry.status)}</span></td>
            <td class="mono">${Number(entry.durationMs).toFixed(2)} ms</td>
          </tr>
        `;
      })
      .join("");
  }

  function updateDashboard(snap) {
    if (!snap) return;

    const setText = (id, value) => {
      const node = el(id);
      if (node) node.textContent = value;
    };

    setText("runtime-env-pill", snap.environment || "Host");
    setText("hero-host-chip", `host: ${snap.hostname || "unknown"}`);
    setText("metric-cores", `${snap.cpuCores || 1} cores`);
    setText("metric-cpu", `${Number(snap.cpuUsagePct || 0).toFixed(1)}%`);
    setText("metric-load", `load ${Number(snap.load1 || 0).toFixed(2)} / ${Number(snap.load5 || 0).toFixed(2)}`);

    const barCpu = el("bar-cpu");
    if (barCpu) barCpu.style.width = `${clampPct(snap.cpuUsagePct)}%`;

    setText("metric-mem-pct", `${Number(snap.memUsagePct || 0).toFixed(1)}%`);
    setText("metric-mem-used", `${Number(snap.memUsedMb || 0).toFixed(0)} MB`);
    setText("metric-heap", `heap ${Number(snap.heapAllocMb || 0).toFixed(2)} MB · GC ${snap.numGc || 0}`);

    const barMem = el("bar-mem");
    if (barMem) barMem.style.width = `${clampPct(snap.memUsagePct)}%`;

    setText("metric-reqs-total", `${snap.totalRequests || 0} reqs`);
    setText("metric-rps", `${Number(snap.requestsPerSec || 0).toFixed(2)} req/s`);
    setText("metric-latency", `avg ${Number(snap.avgLatencyMs || 0).toFixed(2)}ms · p95 ${Number(snap.p95LatencyMs || 0).toFixed(2)}ms`);
    setText("metric-errors", String(snap.errorsTotal || 0));
    setText("metric-sse", String(snap.activeSse || 0));

    setText("metric-go-ver", snap.goVersion || "go");
    setText("metric-uptime", snap.uptimeHuman || "0s");
    setText("metric-goroutines", `${snap.goroutines || 0} goroutines · ${snap.goOsArch || ""}`);

    const updatedTime = snap.timestamp ? new Date(snap.timestamp).toLocaleTimeString() : new Date().toLocaleTimeString();
    setText("last-updated-chip", `updated ${updatedTime}`);

    renderAccessLogs(snap.recentLogs);
    pushSample(snap);
    renderChart();
  }

  function startSSE() {
    if (streamPaused) return;
    stopPolling();

    if (typeof EventSource === "undefined") {
      startPolling();
      return;
    }

    if (eventSource) {
      eventSource.close();
    }

    setStreamState("connecting", "Connecting");
    eventSource = new EventSource("/api/v1/stream");

    eventSource.addEventListener("telemetry", (event) => {
      try {
        const snap = JSON.parse(event.data);
        setStreamState("live", "Live SSE");
        updateDashboard(snap);
      } catch {
        // Ignore malformed frame
      }
    });

    eventSource.onerror = () => {
      setStreamState("connecting", "Reconnecting");
    };
  }

  function stopSSE() {
    if (eventSource) {
      eventSource.close();
      eventSource = null;
    }
  }

  async function fetchSnapshotOnce() {
    try {
      const res = await fetch("/api/v1/telemetry", { cache: "no-store" });
      if (!res.ok) return;
      const snap = await res.json();
      updateDashboard(snap);
    } catch {
      // Ignore transient network errors
    }
  }

  function startPolling() {
    stopPolling();
    setStreamState("live", "Polling");
    fetchSnapshotOnce();
    pollTimer = setInterval(fetchSnapshotOnce, 2000);
  }

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  function initStreamControls() {
    const toggleBtn = el("stream-toggle-btn");
    if (toggleBtn) {
      toggleBtn.addEventListener("click", () => {
        streamPaused = !streamPaused;
        if (streamPaused) {
          stopSSE();
          stopPolling();
          setStreamState("paused", "Paused");
          toggleBtn.textContent = "Resume Stream";
        } else {
          toggleBtn.textContent = "Pause Stream";
          startSSE();
        }
      });
    }

    const probeBtn = el("probe-test-btn");
    if (probeBtn) {
      probeBtn.addEventListener("click", async () => {
        if (probeBtn.disabled) return;
        probeBtn.disabled = true;
        const originalText = probeBtn.textContent;
        probeBtn.textContent = "Running Probes...";
        let statusLabel = "";
        try {
          const res = await fetch("/api/v1/probe-test", { method: "POST" });
          if (res.ok) {
            const data = await res.json();
            if (data.snapshot) updateDashboard(data.snapshot);
          } else if (res.status === 429) {
            statusLabel = "Rate Limited";
          } else if (res.status === 403) {
            statusLabel = "Disabled";
          }
        } finally {
          if (statusLabel) {
            probeBtn.textContent = statusLabel;
            setTimeout(() => {
              probeBtn.disabled = false;
              probeBtn.textContent = originalText;
            }, 2000);
          } else {
            probeBtn.disabled = false;
            probeBtn.textContent = originalText;
          }
        }
      });
    }
  }

  async function pingAllProbes() {
    const items = document.querySelectorAll(".probe-item");
    await Promise.all(
      Array.from(items).map(async (item) => {
        const endpoint = item.getAttribute("data-endpoint");
        const resultEl = item.querySelector(".probe-result");
        if (!endpoint || !resultEl) return;

        const start = performance.now();
        try {
          const res = await fetch(endpoint, { cache: "no-store" });
          const elapsed = (performance.now() - start).toFixed(1);
          resultEl.textContent = `${res.status} · ${elapsed}ms`;
          resultEl.className = `probe-result mono ${res.ok ? "code-badge code-ok" : "code-badge code-err"}`;
        } catch {
          resultEl.textContent = "unreachable";
          resultEl.className = "probe-result mono code-badge code-err";
        }
      })
    );
  }

  function initProbes() {
    const btn = el("check-probes-btn");
    if (btn) {
      btn.addEventListener("click", pingAllProbes);
    }
    pingAllProbes();
  }

  function initSkillFilters() {
    const bar = el("skill-filters");
    const grid = el("skills-grid");
    if (!bar || !grid) return;

    const cards = Array.from(grid.querySelectorAll(".skill-card"));
    const categories = Array.from(new Set(cards.map((c) => c.getAttribute("data-category")).filter(Boolean)));

    categories.forEach((cat) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "filter-btn";
      btn.setAttribute("data-category", cat);
      btn.textContent = cat;
      bar.appendChild(btn);
    });

    bar.addEventListener("click", (e) => {
      const target = e.target.closest(".filter-btn");
      if (!target) return;

      const selected = target.getAttribute("data-category");
      bar.querySelectorAll(".filter-btn").forEach((b) => b.classList.remove("active"));
      target.classList.add("active");

      cards.forEach((card) => {
        const match = selected === "all" || card.getAttribute("data-category") === selected;
        card.classList.toggle("hidden", !match);
      });
    });
  }

  function initProjectDialog() {
    const dialog = el("project-dialog");
    const closeBtn = el("dialog-close");
    if (!dialog || !closeBtn) return;

    document.querySelectorAll(".inspect-project-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        el("dialog-title").textContent = btn.getAttribute("data-title") || "";
        el("dialog-category").textContent = btn.getAttribute("data-category") || "";
        el("dialog-summary").textContent = btn.getAttribute("data-summary") || "";
        el("dialog-architecture").textContent = btn.getAttribute("data-architecture") || "";
        el("dialog-impact").textContent = btn.getAttribute("data-impact") || "";

        const repo = btn.getAttribute("data-repo");
        const repoLink = el("dialog-repo-link");
        if (repo) {
          repoLink.href = repo;
          repoLink.style.display = "inline-flex";
        } else {
          repoLink.style.display = "none";
        }

        if (typeof dialog.showModal === "function") {
          dialog.showModal();
        }
      });
    });

    closeBtn.addEventListener("click", () => dialog.close());
    dialog.addEventListener("click", (e) => {
      if (e.target === dialog) dialog.close();
    });
  }

  document.addEventListener("DOMContentLoaded", () => {
    initTheme();
    initStreamControls();
    initSkillFilters();
    initProjectDialog();
    initProbes();
    fetchSnapshotOnce().finally(startSSE);
  });
})();
