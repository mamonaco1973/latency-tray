// latency-tray graph page. Talks only to its own origin (api/data).
"use strict";

(function () {
  const root = document.querySelector(".viz-root");
  let range = ["1h", "24h", "7d"].includes(location.hash.slice(1)) ? location.hash.slice(1) : "1h";
  let data = null;
  let charts = [];

  const $ = (id) => document.getElementById(id);
  const css = (name) => getComputedStyle(root).getPropertyValue(name).trim();
  const fmtMs = (v) => (v == null ? "–" : v < 10 ? v.toFixed(1) + " ms" : Math.round(v) + " ms");

  // ---- data ---------------------------------------------------------------
  async function load() {
    const res = await fetch("api/data?range=" + encodeURIComponent(range), { cache: "no-store" });
    if (!res.ok) throw new Error("HTTP " + res.status);
    data = await res.json();
    render();
  }

  // ---- rendering ----------------------------------------------------------
  function render() {
    let host = data.url;
    try { host = new URL(data.url).host; } catch (e) { /* keep url */ }
    document.title = host + " – latency-tray";
    $("host").textContent = host;
    $("url").textContent = data.url;

    const s = data.summary;
    $("uptime").textContent = s.count ? s.uptime_pct.toFixed(2) + "%" : "–";
    $("probes").textContent = s.count + " probes, " + s.up_count + " up";
    $("p50").textContent = s.up_count ? fmtMs(s.p50_ms) : "–";
    $("p95").textContent = s.up_count ? fmtMs(s.p95_ms) : "–";
    $("max").textContent = s.up_count ? fmtMs(s.max_ms) : "–";
    const nfail = s.count - s.up_count;
    $("nfail").textContent = s.count ? String(nfail) : "–";
    $("classes").textContent = Object.entries(s.by_class || {})
      .sort((a, b) => b[1] - a[1]).map(([c, n]) => c + " " + n).join(", ");
    $("warnlabel").textContent = "slow threshold (" + data.warn_ms + " ms)";
    $("summarytext").value = data.text;

    renderFailures();
    renderCharts();
  }

  function renderFailures() {
    const body = $("failrows");
    body.replaceChildren();
    const rows = data.failures;
    $("failnote").textContent = rows.length ? "newest first, up to 50" : "";
    if (!rows.length) {
      const tr = document.createElement("tr");
      const td = document.createElement("td");
      td.colSpan = 4; td.className = "muted"; td.textContent = "No failures in this range.";
      tr.append(td); body.append(tr);
      return;
    }
    for (const f of rows) {
      const tr = document.createElement("tr");
      const t = document.createElement("td"); t.className = "num";
      t.textContent = new Date(f.t * 1000).toLocaleString();
      const c = document.createElement("td");
      const chip = document.createElement("span"); chip.className = "cls"; chip.textContent = f.class;
      c.append(chip);
      const st = document.createElement("td"); st.className = "num"; st.textContent = f.status || "";
      const m = document.createElement("td"); m.className = "msg"; m.textContent = f.msg;
      tr.append(t, c, st, m);
      body.append(tr);
    }
  }

  // Draws a thin red line at each failed probe, and the slow threshold.
  function markersPlugin(opts) {
    return {
      hooks: {
        draw: [(u) => {
          const ctx = u.ctx;
          const { left, top, width, height } = u.bbox;
          ctx.save();
          ctx.beginPath(); ctx.rect(left, top, width, height); ctx.clip();
          if (opts.warn != null) {
            const y = Math.round(u.valToPos(opts.warn, "y", true)) + 0.5;
            if (y >= top && y <= top + height) {
              ctx.strokeStyle = css("--text-secondary");
              ctx.lineWidth = 1.5 * devicePixelRatio;
              ctx.setLineDash([5 * devicePixelRatio, 4 * devicePixelRatio]);
              ctx.beginPath(); ctx.moveTo(left, y); ctx.lineTo(left + width, y); ctx.stroke();
              ctx.setLineDash([]);
            }
          }
          ctx.strokeStyle = css("--critical");
          ctx.globalAlpha = 0.75;
          ctx.lineWidth = Math.max(1, devicePixelRatio);
          for (const t of data.failure_times) {
            const x = Math.round(u.valToPos(t, "x", true)) + 0.5;
            ctx.beginPath(); ctx.moveTo(x, top); ctx.lineTo(x, top + height); ctx.stroke();
          }
          ctx.restore();
        }],
      },
    };
  }

  function axes() {
    const stroke = css("--text-secondary");
    const grid = { stroke: css("--grid"), width: 1 };
    const ticks = { stroke: css("--border"), width: 1 };
    return [
      { stroke, grid, ticks },
      { stroke, grid, ticks, size: 72, values: (u, vals) => vals.map((v) => v + " ms") },
    ];
  }

  function size(el) {
    return { width: Math.max(320, el.clientWidth), height: 280 };
  }

  function renderCharts() {
    for (const c of charts) c.destroy();
    charts = [];
    const sr = data.series;
    const xScale = { time: true, range: () => [data.from, data.to] };
    const cursor = { sync: { key: "lt" }, points: { size: 8 } };

    // Chart 1: total time.
    const elT = $("chart-total");
    const total = new uPlot({
      ...size(elT),
      scales: { x: xScale, y: { range: (u, min, max) => [0, Math.max(max || 0, data.warn_ms) * 1.1] } },
      axes: axes(),
      cursor,
      legend: { live: true },
      series: [
        {},
        { label: "Total", stroke: css("--series-1"), width: 2, spanGaps: false, points: { show: false },
          value: (u, v) => fmtMs(v) },
      ],
      plugins: [markersPlugin({ warn: data.warn_ms })],
    }, [sr.t, sr.total], elT);
    charts.push(total);

    // Chart 2: phases, stacked. Cumulative sums are drawn back to front so the
    // opaque fills stack; the legend shows each phase's own value.
    const phases = [
      { key: "dns", label: "DNS", color: "--series-1" },
      { key: "tcp", label: "TCP connect", color: "--series-2" },
      { key: "tls", label: "TLS handshake", color: "--series-3" },
      { key: "ttfb", label: "TTFB", color: "--series-4" },
    ];
    const n = sr.t.length;
    const cum = phases.map(() => new Array(n));
    for (let i = 0; i < n; i++) {
      let acc = 0;
      phases.forEach((p, k) => {
        const v = sr[p.key][i];
        if (v == null) { cum[k][i] = null; return; }
        acc += v; cum[k][i] = acc;
      });
    }
    const order = [3, 2, 1, 0]; // TTFB (top of stack) first
    const elP = $("chart-phase");
    const phase = new uPlot({
      ...size(elP),
      scales: { x: xScale, y: { range: (u, min, max) => [0, (max || 1) * 1.1] } },
      axes: axes(),
      cursor,
      legend: { live: true },
      series: [{}].concat(order.map((k) => ({
        label: phases[k].label,
        stroke: css(phases[k].color), width: 1,
        fill: css(phases[k].color),
        spanGaps: false,
        points: { show: false },
        value: (u, v, si, idx) => (idx == null ? "–" : fmtMs(sr[phases[k].key][idx])),
      }))),
      plugins: [markersPlugin({ warn: null })],
    }, [sr.t].concat(order.map((k) => cum[k])), elP);
    charts.push(phase);
  }

  // ---- controls -----------------------------------------------------------
  document.querySelectorAll(".seg button").forEach((b) => {
    b.addEventListener("click", () => {
      range = b.dataset.range;
      history.replaceState(null, "", "#" + range);
      markRange();
      load().catch(showError);
    });
  });
  function markRange() {
    document.querySelectorAll(".seg button").forEach((x) =>
      x.setAttribute("aria-pressed", String(x.dataset.range === range)));
  }
  markRange();

  $("copy").addEventListener("click", async () => {
    const text = $("summarytext").value;
    try {
      await navigator.clipboard.writeText(text);
    } catch (e) {
      const ta = $("summarytext");
      ta.select();
      document.execCommand("copy");
    }
    toast("Summary copied");
  });

  let toastTimer;
  function toast(msg) {
    const t = $("toast");
    t.textContent = msg; t.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.remove("show"), 1600);
  }
  function showError(e) { toast("Could not load data: " + e.message); }

  let resizeTimer;
  window.addEventListener("resize", () => {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => {
      for (const c of charts) c.setSize(size(c.root.parentElement));
    }, 100);
  });
  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => data && renderCharts());

  load().catch(showError);
  setInterval(() => { if (!document.hidden) load().catch(showError); }, 30000);
})();
