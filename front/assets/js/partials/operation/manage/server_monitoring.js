import Apexcharts from "apexcharts"

// Infra Workloads > Node 상세 > Monitoring 탭.
// mc-observability(0.7.5) 의 GetVM 으로 monitoring agent 상태를 보고,
// 설치된 node 면 GetMetricsByVMId 로 CPU·Memory·Disk·Network 시계열을 그린다.
//
// 같은 화면에 Default 탭(Node List)과 Group 탭(NodeGroup Node List) 두 곳의 Node 상세가 있어
// context 별로 요소 prefix 와 상태를 나눠 둔다.

const CONTEXTS = {
  server: { prefix: "server", tabHref: "#tabs-vm-monitoring", paneId: "tabs-vm-monitoring" },
  nodegroup: { prefix: "nodegroup_server", tabHref: "#tabs-nodegroupvm-monitoring", paneId: "tabs-nodegroupvm-monitoring" },
};

const state = {};

function ctxState(ctx) {
  if (!state[ctx]) {
    state[ctx] = { target: null, charts: {}, bound: false, seq: 0, loadedKey: "" };
  }
  return state[ctx];
}

function el(ctx, suffix) {
  return document.getElementById(CONTEXTS[ctx].prefix + "_" + suffix);
}

// 차트 정의. CPU 는 usage_idle 을 받아 사용률(100 - idle)로 바꾸므로 max/min 을 뒤집어 요청한다.
const CHARTS = [
  {
    key: "cpu",
    title: "CPU Usage (%)",
    measurement: "cpu",
    fields: ["usage_idle"],
    conditions: [{ key: "cpu", value: "cpu-total" }],
    invertFunction: true,
    unit: "percent",
    build: (series) => singleSeries(series, "usage_idle", "CPU", (v) => 100 - v),
  },
  {
    key: "memory",
    title: "Memory Usage (%)",
    measurement: "mem",
    fields: ["used_percent"],
    unit: "percent",
    build: (series) => singleSeries(series, "used_percent", "Memory"),
  },
  {
    key: "disk",
    title: "Disk Usage (%)",
    measurement: "disk",
    fields: ["used_percent"],
    groupBy: ["path"],
    unit: "percent",
    build: (series) => seriesPerTag(series, "used_percent", "path"),
  },
  {
    key: "network",
    title: "Network Traffic (bytes/s)",
    measurement: "net",
    fields: ["bytes_recv", "bytes_sent"],
    groupBy: ["interface"],
    unit: "bytesPerSec",
    build: (series) => networkRate(series),
  },
];

// infraworkloads.js vmDetailInfo / nodeGroup_vmDetailInfo 에서 Node 가 바뀔 때마다 호출한다.
// 탭이 보이는 중이면 바로 조회하고, 아니면 탭이 열릴 때(shown.bs.tab) 조회한다.
export function setNodeMonitoringTarget(ctx, nsId, infraId, nodeId) {
  if (!CONTEXTS[ctx]) return;
  const st = ctxState(ctx);
  bindOnce(ctx);
  st.target = { nsId: nsId, infraId: infraId, nodeId: nodeId };
  st.loadedKey = "";
  clearCharts(ctx);
  setStatus(ctx, "", "");
  setUpdated(ctx, "");
  if (isTabVisible(ctx)) {
    loadNodeMonitoring(ctx);
  }
}

function bindOnce(ctx) {
  const st = ctxState(ctx);
  if (st.bound) return;
  const tabLink = document.querySelector('a[data-bs-toggle="tab"][href="' + CONTEXTS[ctx].tabHref + '"]');
  if (tabLink) {
    tabLink.addEventListener("shown.bs.tab", function () {
      const key = targetKey(st.target);
      if (key && st.loadedKey !== key) {
        loadNodeMonitoring(ctx);
      }
    });
  }
  const refreshBtn = el(ctx, "monitoring_refresh");
  if (refreshBtn) {
    refreshBtn.addEventListener("click", function () {
      loadNodeMonitoring(ctx);
    });
  }
  st.bound = true;
}

function isTabVisible(ctx) {
  const pane = document.getElementById(CONTEXTS[ctx].paneId);
  return !!(pane && pane.classList.contains("active") && pane.offsetParent !== null);
}

function targetKey(t) {
  if (!t || !t.nsId || !t.infraId || !t.nodeId) return "";
  return t.nsId + "/" + t.infraId + "/" + t.nodeId;
}

function currentQuery(ctx) {
  return {
    range: el(ctx, "monitoring_range")?.value || "1h",
    groupTime: el(ctx, "monitoring_interval")?.value || "1m",
    func: el(ctx, "monitoring_function")?.value || "mean",
  };
}

const STATUS_MESSAGES = {
  NOT_INSTALLED: { level: "warning", text: "Monitoring agent not installed. Install the agent in Observability > Config to collect metrics for this node.", showCharts: false },
  INSTALLING: { level: "info", text: "Monitoring agent is being installed. Metrics will appear after the installation completes.", showCharts: false },
  FAILED: { level: "danger", text: "Monitoring agent installation failed.", showCharts: false },
  SERVICE_INACTIVE: { level: "warning", text: "Monitoring agent is installed but its service is not running. Showing the metrics collected so far.", showCharts: true },
  SUCCESS: { level: "", text: "", showCharts: true },
};

export async function loadNodeMonitoring(ctx) {
  const st = ctxState(ctx);
  const t = st.target;
  const key = targetKey(t);
  if (!key) {
    setStatus(ctx, "secondary", "Select a node to view its monitoring data.");
    return;
  }
  const seq = ++st.seq;
  st.loadedKey = key;
  const api = webconsolejs["common/api/services/monitoring_api"];
  setControlsDisabled(ctx, true);
  setStatus(ctx, "secondary", "Loading monitoring data...");

  let agent;
  try {
    agent = await api.getNodeMonitoringStatus(t.nsId, t.infraId, t.nodeId);
  } catch (error) {
    if (seq !== st.seq) return;
    clearCharts(ctx);
    setStatus(ctx, "danger", "Failed to get the monitoring agent status. " + errorText(error));
    setControlsDisabled(ctx, false);
    return;
  }
  if (seq !== st.seq) return;

  const agentStatus = agent?.monitoring_agent_status || "NOT_INSTALLED";
  const info = STATUS_MESSAGES[agentStatus] || { level: "warning", text: "Unknown monitoring agent status: " + agentStatus, showCharts: false };
  let message = info.text;
  if (agentStatus === "FAILED" && agent?.monitoring_agent_error) {
    message += " " + agent.monitoring_agent_error;
  }
  if (!info.showCharts) {
    clearCharts(ctx);
    setStatus(ctx, info.level, message);
    setControlsDisabled(ctx, false);
    return;
  }

  const q = currentQuery(ctx);
  const results = await Promise.allSettled(
    CHARTS.map((def) => api.getNodeMetrics(t.nsId, t.infraId, t.nodeId, buildRequest(def, q)))
  );
  if (seq !== st.seq) return;

  const failed = [];
  CHARTS.forEach((def, i) => {
    const r = results[i];
    let series = [];
    if (r.status === "fulfilled") {
      series = def.build(r.value || []);
    } else {
      failed.push(def.title.replace(/ \(.*\)$/, ""));
    }
    drawChart(ctx, def, series);
  });

  if (failed.length > 0) {
    setStatus(ctx, "danger", "Failed to load metrics: " + failed.join(", ") + ".");
  } else {
    setStatus(ctx, info.level, message);
  }
  setUpdated(ctx, "Last updated " + new Date().toLocaleString());
  setControlsDisabled(ctx, false);
}

function buildRequest(def, q) {
  let fn = q.func;
  if (def.invertFunction) {
    fn = fn === "max" ? "min" : fn === "min" ? "max" : fn;
  }
  const req = {
    measurement: def.measurement,
    range: q.range,
    group_time: q.groupTime,
    fields: def.fields.map((f) => ({ function: fn, field: f })),
    conditions: def.conditions || [],
  };
  if (def.groupBy) req.group_by = def.groupBy;
  return req;
}

// ─── 응답(MetricDTO[]: name, columns, tags, values) → Apexcharts series ───

function toPoints(metric, field, mapFn) {
  const cols = metric.columns || [];
  const ti = cols.indexOf("timestamp") >= 0 ? cols.indexOf("timestamp") : cols.indexOf("time");
  const vi = cols.indexOf(field);
  if (ti < 0 || vi < 0) return [];
  const pts = [];
  (metric.values || []).forEach((row) => {
    const ts = Date.parse(row[ti]);
    const v = row[vi];
    if (isNaN(ts) || v === null || v === undefined || v === "") return;
    let n = Number(v);
    if (isNaN(n)) return;
    if (mapFn) n = mapFn(n);
    pts.push([ts, Math.round(n * 100) / 100]);
  });
  pts.sort((a, b) => a[0] - b[0]);
  return pts;
}

function singleSeries(metrics, field, name, mapFn) {
  const m = metrics.find((x) => (x.columns || []).includes(field));
  if (!m) return [];
  return [{ name: name, data: toPoints(m, field, mapFn) }];
}

function seriesPerTag(metrics, field, tagKey) {
  return metrics
    .filter((m) => (m.columns || []).includes(field))
    .map((m) => ({ name: (m.tags && m.tags[tagKey]) || field, data: toPoints(m, field) }))
    .sort((a, b) => String(a.name).localeCompare(String(b.name)));
}

// net 의 bytes_recv/bytes_sent 는 누적 카운터라 구간별 차이를 시간으로 나눠 초당 값으로 바꾸고,
// interface 별 값을 시점마다 더한다. ("all" interface 가 있으면 그것만 쓴다)
function networkRate(metrics) {
  let list = metrics.filter((m) => (m.columns || []).includes("bytes_recv"));
  const all = list.filter((m) => m.tags && m.tags.interface === "all");
  if (all.length > 0) list = all;
  list = list.filter((m) => !(m.tags && m.tags.interface === "lo"));

  const sum = (field) => {
    const acc = new Map();
    list.forEach((m) => {
      const pts = toPoints(m, field);
      for (let i = 1; i < pts.length; i++) {
        const dt = (pts[i][0] - pts[i - 1][0]) / 1000;
        const dv = pts[i][1] - pts[i - 1][1];
        if (dt <= 0 || dv < 0) continue; // 카운터 리셋(재부팅 등) 구간은 건너뛴다
        acc.set(pts[i][0], (acc.get(pts[i][0]) || 0) + dv / dt);
      }
    });
    return Array.from(acc.entries())
      .sort((a, b) => a[0] - b[0])
      .map(([ts, v]) => [ts, Math.round(v * 100) / 100]);
  };
  if (list.length === 0) return [];
  return [
    { name: "Received", data: sum("bytes_recv") },
    { name: "Sent", data: sum("bytes_sent") },
  ];
}

// ─── 화면 갱신 ───

function formatBytesPerSec(v) {
  if (v === null || v === undefined || isNaN(v)) return "";
  const units = ["B/s", "KB/s", "MB/s", "GB/s"];
  let i = 0;
  let n = Number(v);
  while (Math.abs(n) >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return n.toFixed(n >= 100 || i === 0 ? 0 : 1) + " " + units[i];
}

function drawChart(ctx, def, series) {
  const st = ctxState(ctx);
  const target = el(ctx, def.key + "_chart");
  if (!target) return;
  if (st.charts[def.key]) {
    st.charts[def.key].destroy();
    delete st.charts[def.key];
  }
  const hasData = series.some((s) => s.data && s.data.length > 0);
  const yFormatter = def.unit === "percent" ? (v) => (v === null || v === undefined ? "" : Number(v).toFixed(1) + " %") : formatBytesPerSec;
  const yaxis = { labels: { padding: 4, formatter: yFormatter } };
  yaxis.min = 0;
  if (def.unit === "percent") {
    yaxis.max = 100;
  }
  const chart = new Apexcharts(target, {
    chart: {
      type: "area",
      fontFamily: "inherit",
      height: 240,
      parentHeightOffset: 0,
      toolbar: { show: true },
      animations: { enabled: false },
    },
    title: {
      text: def.title,
      align: "center",
      margin: 10,
      style: { fontSize: "14px", fontWeight: "bold", color: "#263238" },
    },
    noData: { text: "No data for the selected period" },
    dataLabels: { enabled: false },
    fill: { opacity: 0.16, type: "solid" },
    stroke: { width: 2, lineCap: "round", curve: "smooth" },
    series: hasData ? series : [],
    tooltip: { theme: "dark", x: { format: "yyyy-MM-dd HH:mm" } },
    grid: { padding: { top: -20, right: 0, left: -4, bottom: -4 }, strokeDashArray: 4 },
    xaxis: {
      type: "datetime",
      labels: { padding: 0, datetimeUTC: false },
      tooltip: { enabled: false },
      axisBorder: { show: false },
    },
    yaxis: yaxis,
    legend: {
      show: true,
      position: "bottom",
      offsetY: 12,
      markers: { width: 10, height: 10, radius: 100 },
      itemMargin: { horizontal: 8, vertical: 8 },
    },
  });
  chart.render();
  st.charts[def.key] = chart;
}

function clearCharts(ctx) {
  const st = ctxState(ctx);
  Object.keys(st.charts).forEach((k) => {
    try { st.charts[k].destroy(); } catch (e) { /* 이미 제거됨 */ }
  });
  st.charts = {};
  CHARTS.forEach((def) => {
    const t = el(ctx, def.key + "_chart");
    if (t) t.innerHTML = "";
  });
  const wrap = el(ctx, "monitoring_charts");
  if (wrap) wrap.classList.add("d-none");
}

function setStatus(ctx, level, text) {
  const box = el(ctx, "monitoring_status");
  if (box) {
    box.className = "alert" + (level ? " alert-" + level : "") + (text ? "" : " d-none");
    box.textContent = text || "";
  }
  // 차트 영역은 차트를 그린 뒤에만 보인다
  const wrap = el(ctx, "monitoring_charts");
  if (wrap && Object.keys(ctxState(ctx).charts).length > 0) wrap.classList.remove("d-none");
}

function setUpdated(ctx, text) {
  const u = el(ctx, "monitoring_updated");
  if (u) u.textContent = text || "";
}

function setControlsDisabled(ctx, disabled) {
  ["monitoring_range", "monitoring_interval", "monitoring_function", "monitoring_refresh"].forEach((s) => {
    const e = el(ctx, s);
    if (e) e.disabled = disabled;
  });
}

function errorText(error) {
  const d = error?.response?.data;
  const msg = d?.responseData?.error_message || d?.error_message || d?.message || d?.error || error?.message;
  return msg ? "(" + String(msg) + ")" : "";
}
