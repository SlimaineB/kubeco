(function () {
  "use strict";

  const state = {
    window: "24h",
    groupBy: "namespace",
    cluster: "",
    view: "overview",
    overviewTab: "breakdown",
    efficiencyTab: "workload",
    wasteTab: "glance",
    pvWasteQuery: "",
    drillTrail: [],
    filters: [],
    labelKeys: [],
    live: true,
    loading: false,
    currency: "USD",
    timer: null,
    historyMetric: "spend",
    historyHidden: {},
    historyData: null,
    bubbles: {},
    bubbleModes: {},
    labelSettings: { hidden: [], aliases: [] },
    exclusionSettings: { rules: [] },
    savingsSettings: {
      targetHeadroomPercent: 20,
      deadbandPercent: 10,
      abandonedCpuThresholdCores: 0.01,
      abandonedRamThresholdBytes: 1000000,
      monthlyHours: 730,
      minMonthlySavings: 0.01,
      useOperatingHours: false,
      operatingDays: [1, 2, 3, 4, 5],
      operatingStart: "09:00",
      operatingEnd: "18:00",
      operatingTimezone: "UTC",
      commitments: []
    },
    schedules: [],
    argoSettings: null,
    adminOverview: null,
    auditItems: [],
    adminDirty: false,
    allLabelKeys: [],
    labelsDirty: false,
    configTab: "labels",
    assetTab: "nodes",
    savingsTab: "opportunities",
    clusters: []
  };

  let lastChartRows = [];
  let lastBreakdownRows = [];
  let lastEfficiencyRows = [];
  let lastSavingsRows = [];
  let krrData = null;
  let krrRequest = 0;
  let actionState = null;
  let actionPreviewData = null;
  let actionRequest = 0;
  let actionKRR = null;
  let actionKRRSeries = null;
  let actionKRRRequest = 0;
  let actionChartState = { metric: "cpu", view: { start: 0, end: 1 }, hoverT: null, drag: null, layout: null };
  let historyRequest = 0;
  let deliveryByScope = new Map();
  let lastEcoRows = [];
  let smartOpen = false;
  let smartQuery = "";
  let smartMatches = [];
  let smartActive = 0;

  const TABLES = {
    breakdown: { limit: 25, offset: 0, sort: "totalCost", order: "desc", total: 0 },
    efficiency: { limit: 25, offset: 0, sort: "wasteCost", order: "desc", total: 0 },
    effPvs: { limit: 25, offset: 0, sort: "monthlyCost", order: "desc", total: 0 },
    eco: { limit: 25, offset: 0, sort: "carbonKg", order: "desc", total: 0 },
    assets: { limit: 25, offset: 0, sort: "totalCost", order: "desc", total: 0 },
    pvs: { limit: 25, offset: 0, sort: "cost", order: "desc", total: 0 },
    savings: { limit: 25, offset: 0, sort: "monthlySavings", order: "desc", total: 0 }
  };

  let filterOpen = false;
  let filterStage = "field";
  let filterField = null;
  let filterFieldLabel = "";
  let filterQuery = "";
  let filterMatches = [];
  let filterActive = 0;
  let filterLoading = false;
  let filterOffset = 0;
  let filterHasMore = false;
  let filterRequest = 0;
  let filterTimer = null;

  const CORE_GROUPS = [
    { id: "namespace", title: "Namespace", sub: "Kubernetes namespace", icon: "ns", search: "namespace ns project" },
    { id: "workload", title: "Workload", sub: "Deployment, StatefulSet, DaemonSet or Job", icon: "wk", search: "workload controller deployment statefulset daemonset job" },
    { id: "cluster", title: "Cluster", sub: "Kubernetes cluster", icon: "cl", search: "cluster environment context" },
    { id: "node", title: "Node", sub: "Compute node", icon: "nd", search: "node host machine instance" },
    { id: "pod", title: "Pod", sub: "Individual pod", icon: "pd", search: "pod container replica" }
  ];

  const FILTER_FIELDS = [
    { id: "namespace", title: "Namespace", sub: "Filter by namespace", icon: "ns", search: "namespace ns project" },
    { id: "workload", title: "Workload", sub: "Filter by workload", icon: "wk", search: "workload controller deployment statefulset daemonset job" },
    { id: "node", title: "Node", sub: "Filter by node", icon: "nd", search: "node host machine instance" },
    { id: "pod", title: "Pod", sub: "Filter by pod", icon: "pd", search: "pod container replica" }
  ];

  const BUBBLE_PALETTES = {
    default: ["#0f9e86", "#14b8a6", "#2dd4bf", "#22c55e", "#84cc16", "#eab308", "#f59e0b", "#f97316", "#ef4444", "#ec4899", "#8b5cf6", "#3b82f6"],
    waste: ["#f97316", "#f59e0b", "#ef4444", "#fb923c", "#eab308", "#f43f5e", "#fbbf24", "#dc2626", "#f59e0b", "#ea580c", "#e11d48", "#d97706"],
    carbon: ["#16a34a", "#22c55e", "#84cc16", "#0f9e86", "#14b8a6", "#65a30d", "#059669", "#2dd4bf", "#4d7c0f", "#10b981", "#a3e635", "#0d9488"],
    assets: ["#3b82f6", "#0ea5e9", "#06b6d4", "#6366f1", "#2dd4bf", "#8b5cf6", "#0284c7", "#14b8a6", "#4f46e5", "#22d3ee", "#7c3aed", "#0f9e86"],
    savings: ["#14b8a6", "#22c55e", "#0f9e86", "#84cc16", "#2dd4bf", "#65a30d", "#10b981", "#a3e635", "#059669", "#4ade80", "#34d399", "#16a34a"]
  };

  const $ = function (id) { return document.getElementById(id); };

  const THEME_KEY = "kubeco-theme";
  const FILTERS_COLLAPSED_KEY = "kubeco-filters-collapsed";

  function currentTheme() {
    return document.documentElement.getAttribute("data-theme") === "light" ? "light" : "dark";
  }

  function applyTheme(theme) {
    document.documentElement.setAttribute("data-theme", theme);
    try { localStorage.setItem(THEME_KEY, theme); } catch (err) { /* ignore */ }
    drawChart(lastChartRows);
    if (krrData) drawKRRCharts(krrData.recommendations || []);
    if (actionKRRSeries) drawActionKRRSeries();
    if ($("action-chart-modal") && !$("action-chart-modal").hidden) drawActionChartModal();
    if ($("history-chart")) {
      drawHistoryChart();
      drawHistoryDonut();
    }
  }

  function esc(value) {
    return String(value == null ? "" : value).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  function money(value, compact, currency) {
    const code = currency || state.currency || "USD";
    const number = Number(value || 0);
    const opts = { style: "currency", currency: code };
    if (compact) {
      opts.notation = "compact";
      opts.maximumFractionDigits = 1;
    } else {
      opts.maximumFractionDigits = 2;
      opts.minimumFractionDigits = 2;
    }
    try {
      return new Intl.NumberFormat(undefined, opts).format(number);
    } catch (err) {
      return code + " " + number.toFixed(compact ? 1 : 2);
    }
  }

  function moneyFine(value, currency) {
    const code = currency || state.currency || "USD";
    const number = Number(value || 0);
    try {
      return new Intl.NumberFormat(undefined, {
        style: "currency",
        currency: code,
        minimumFractionDigits: 2,
        maximumFractionDigits: 4
      }).format(number);
    } catch (err) {
      return code + " " + number.toFixed(4);
    }
  }

    function pct(value) {
    const number = Math.max(0, Math.min(1, Number(value || 0)));
    return (number * 100).toFixed(0) + "%";
  }

  function formatBytes(value) {
    const n = Number(value || 0);
    if (n >= 1e12) return (n / 1e12).toFixed(1) + " TB";
    if (n >= 1e9) return (n / 1e9).toFixed(1) + " GB";
    if (n >= 1e6) return (n / 1e6).toFixed(1) + " MB";
    return Math.round(n) + " B";
  }

  function formatCores(value) {
    return Number(value || 0).toFixed(2);
  }

  function formatCoresFine(value) {
    const n = Number(value || 0);
    return n >= 0.1 ? n.toFixed(2) : n.toFixed(3);
  }

  function formatEnergy(value) {
    const n = Number(value || 0);
    if (n >= 1e6) return (n / 1e6).toFixed(1) + " GWh";
    if (n >= 1e3) return (n / 1e3).toFixed(1) + " MWh";
    return n.toFixed(1) + " kWh";
  }

  function formatMass(value) {
    const n = Number(value || 0);
    if (n >= 1e3) return (n / 1e3).toFixed(2) + " t";
    return n.toFixed(1) + " kg";
  }

  function formatWater(value) {
    const n = Number(value || 0);
    if (n >= 1e6) return (n / 1e6).toFixed(1) + " ML";
    if (n >= 1e3) return (n / 1e3).toFixed(1) + " m³";
    return n.toFixed(0) + " L";
  }

  function formatTrees(value) {
    const n = Number(value || 0);
    return n.toFixed(n >= 100 ? 0 : 1) + " tree-yr";
  }

  function effState(value) {
    const n = Number(value || 0);
    if (n >= 0.6) return "good";
    if (n >= 0.3) return "warn";
    return "bad";
  }

  function effBar(value) {
    const p = Math.max(0, Math.min(1, Number(value || 0))) * 100;
    const state = effState(value);
    return '<div class="eff eff-' + state + '" title="Green ≥ 60% · Amber ≥ 30% · Red < 30%"><div class="eff-track"><div class="eff-fill" style="width:' + p.toFixed(0) + '%"></div></div><span class="eff-val">' + p.toFixed(0) + '%</span></div>';
  }

  function usageBar(value) {
    const ratio = Math.max(0, Number(value || 0));
    const state = effState(ratio);
    return '<div class="eff eff-' + state + '" title="Volume usage: green ≥ 60% · amber ≥ 30% · red < 30%"><div class="eff-track"><div class="eff-fill" style="width:' + Math.min(100, ratio * 100).toFixed(0) + '%"></div></div><span class="eff-val">' + Math.round(ratio * 100) + '%</span></div>';
  }

  function setEffValue(id, value) {
    const el = $(id);
    if (!el) return;
    el.textContent = pct(value);
    el.classList.remove("eff-good", "eff-warn", "eff-bad");
    el.classList.add("eff-" + effState(value));
    el.title = "Green ≥ 60% · Amber ≥ 30% · Red < 30%";
  }

  function setText(id, value) {
    const el = $(id);
    if (el) el.textContent = value;
  }

  function groupDisplay(key) {
    if (key.indexOf("label:") === 0) return "Label · " + key.slice(6);
    for (let i = 0; i < CORE_GROUPS.length; i++) {
      if (CORE_GROUPS[i].id === key) return CORE_GROUPS[i].title;
    }
    return key;
  }

  function normalizeSearch(value) {
    return String(value == null ? "" : value)
      .toLowerCase()
      .normalize("NFKD")
      .replace(/[\u0300-\u036f]/g, "");
  }

  function fuzzyScore(query, text) {
    const q = normalizeSearch(query);
    const t = normalizeSearch(text);
    if (!q || !t) return 0;
    if (t === q) return 1000;
    if (t.indexOf(q) === 0) return 800 - Math.min(t.length, 80);
    const index = t.indexOf(q);
    if (index >= 0) return 600 - Math.min(index, 80);
    const words = t.split(/[^a-z0-9]+/);
    for (let i = 0; i < words.length; i++) {
      if (words[i].indexOf(q) === 0) return 520 - Math.min(words[i].length, 40);
    }
    let pos = 0;
    let gaps = 0;
    let streak = 0;
    for (let i = 0; i < q.length; i++) {
      const found = t.indexOf(q.charAt(i), pos);
      if (found < 0) return 0;
      if (found === pos) {
        streak++;
      } else {
        gaps += found - pos;
        streak = 0;
      }
      pos = found + 1;
    }
    return Math.max(1, 300 + streak * 4 - gaps);
  }

  function smartOptionList() {
    const options = CORE_GROUPS.map(function (group) {
      return {
        id: group.id,
        title: group.title,
        sub: group.sub,
        icon: group.icon,
        kind: "Dimension",
        search: group.search + " " + group.id
      };
    });
    state.labelKeys.forEach(function (info) {
      const cost = Number(info.cost || 0);
      const pods = Number(info.pods || 0);
      const bits = [];
      if (pods) bits.push(pods + (pods === 1 ? " pod" : " pods"));
      if (cost) bits.push(money(cost, true));
      options.push({
        id: "label:" + info.key,
        title: info.key,
        sub: bits.length ? bits.join(" · ") : "Pod label",
        icon: "lb",
        kind: "Pod label",
        search: info.key + " label pod labels"
      });
    });
    return options;
  }

  function filterSmartOptions(query) {
    const all = smartOptionList();
    const q = String(query || "").trim();
    if (!q) {
      return {
        dimensions: all.filter(function (option) { return option.kind === "Dimension"; }),
        labels: all.filter(function (option) { return option.kind === "Pod label"; })
      };
    }
    const scored = [];
    all.forEach(function (option) {
      const score = fuzzyScore(q, option.title + " " + option.search);
      if (score > 0) scored.push({ option: option, score: score });
    });
    scored.sort(function (a, b) {
      if (b.score !== a.score) return b.score - a.score;
      return a.option.title.localeCompare(b.option.title);
    });
    return { results: scored.map(function (entry) { return entry.option; }) };
  }

  function renderSmartResults() {
    const input = $("smart-input");
    const list = $("smart-results");
    if (!input || !list) return;
    if (!smartOpen) {
      list.hidden = true;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      return;
    }
    const groups = filterSmartOptions(smartQuery);
    let html = "";
    let index = 0;
    smartMatches = [];
    function addSection(title, items) {
      if (!items.length) return;
      html += '<div class="smart-section" role="presentation">' + esc(title) + '</div>';
      items.forEach(function (option) {
        const optionIndex = index++;
        smartMatches.push(option);
        const current = option.id === state.groupBy;
        html += '<button class="smart-option' + (current ? " current" : "") + '" type="button" role="option"' +
          ' id="smart-option-' + optionIndex + '" data-smart-index="' + optionIndex + '"' +
          ' aria-selected="' + (current ? "true" : "false") + '">' +
          '<span class="smart-icon">' + esc(option.icon) + '</span>' +
          '<span class="smart-copy"><span class="smart-title">' + esc(option.title) + '</span>' +
          '<span class="smart-sub">' + esc(option.sub) + '</span></span>' +
          '<span class="smart-tag">' + (current ? "current" : (option.kind === "Dimension" ? "group" : "label")) + '</span>' +
          '</button>';
      });
    }
    if (groups.results) {
      addSection("Matches", groups.results);
    } else {
      addSection("Dimensions", groups.dimensions);
      addSection("Pod labels", groups.labels);
    }
    if (!html) {
      const message = smartQuery
        ? "No dimension or label matches “" + smartQuery + "”."
        : "No pod labels discovered for this window yet.";
      html = '<div class="smart-empty">' + esc(message) + '</div>';
    }
    list.innerHTML = html;
    list.hidden = false;
    input.setAttribute("aria-expanded", "true");
    if (smartActive < 0) {
      smartActive = 0;
      for (let i = 0; i < smartMatches.length; i++) {
        if (smartMatches[i].id === state.groupBy) {
          smartActive = i;
          break;
        }
      }
    }
    if (smartActive >= smartMatches.length) smartActive = Math.max(0, smartMatches.length - 1);
    updateSmartActive();
  }

  function updateSmartActive() {
    const list = $("smart-results");
    const input = $("smart-input");
    if (!list || !input) return;
    const options = list.querySelectorAll(".smart-option");
    options.forEach(function (option, index) {
      option.classList.toggle("active", index === smartActive);
    });
    const active = options[smartActive];
    if (active) {
      input.setAttribute("aria-activedescendant", active.id);
      if (active.scrollIntoView) active.scrollIntoView({ block: "nearest" });
    } else {
      input.removeAttribute("aria-activedescendant");
    }
  }

  function syncSmartValue() {
    const input = $("smart-input");
    if (!input) return;
    if (document.activeElement !== input) input.value = groupDisplay(state.groupBy);
    input.title = "Group by " + groupDisplay(state.groupBy);
  }

  function openSmart() {
    smartOpen = true;
    smartQuery = "";
    smartActive = -1;
    renderSmartResults();
  }

  function closeSmart() {
    smartOpen = false;
    const list = $("smart-results");
    const input = $("smart-input");
    if (list) list.hidden = true;
    if (input) {
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
    }
    syncSmartValue();
  }

  function chooseSmart(index) {
    const option = smartMatches[index];
    if (!option) return;
    state.groupBy = option.id;
    const input = $("smart-input");
    if (input) {
      input.value = groupDisplay(state.groupBy);
      input.blur();
    }
    closeSmart();
    resetTableOffsets();
    refresh();
  }

  function moveSmart(delta) {
    if (!smartMatches.length) return;
    smartActive = (smartActive + delta + smartMatches.length) % smartMatches.length;
    updateSmartActive();
  }

  function filtersSummaryHTML() {
    const clusterSelect = $("cluster");
    const clusterText = clusterSelect && clusterSelect.value ? (clusterSelect.options[clusterSelect.selectedIndex]?.textContent || clusterSelect.value) : "All clusters";
    const filterCount = state.filters.length;
    return '<span class="filters-summary-item"><b>Group</b> ' + esc(groupDisplay(state.groupBy)) + '</span>' +
      '<span class="filters-summary-item"><b>Filters</b> ' + (filterCount ? filterCount + " active" : "none") + '</span>' +
      '<span class="filters-summary-item"><b>Cluster</b> ' + esc(clusterText) + '</span>';
  }

  function setFiltersCollapsed(collapsed) {
    const section = document.querySelector(".filters");
    const button = $("filters-toggle");
    const summary = $("filters-summary");
    if (!section || !button || !summary) return;
    section.classList.toggle("collapsed", collapsed);
    button.textContent = collapsed ? "Show filters" : "Hide filters";
    button.setAttribute("aria-expanded", collapsed ? "false" : "true");
    summary.hidden = !collapsed;
    if (collapsed) summary.innerHTML = filtersSummaryHTML();
    try { localStorage.setItem(FILTERS_COLLAPSED_KEY, collapsed ? "1" : "0"); } catch (err) { /* ignore */ }
  }

  function bindFiltersToggle() {
    const button = $("filters-toggle");
    if (!button) return;
    let collapsed = false;
    try { collapsed = localStorage.getItem(FILTERS_COLLAPSED_KEY) === "1"; } catch (err) { /* ignore */ }
    button.addEventListener("click", function () {
      setFiltersCollapsed(!document.querySelector(".filters").classList.contains("collapsed"));
    });
    setFiltersCollapsed(collapsed);
  }

  function bindSmartSearch() {
    const input = $("smart-input");
    const list = $("smart-results");
    const control = $("smart-control");
    if (!input || !list) return;
    if (control) {
      control.addEventListener("click", function (event) {
        if (event.target !== input) input.focus();
      });
    }
    input.addEventListener("focus", function () {
      input.select();
      openSmart();
    });
    input.addEventListener("click", function () {
      if (!smartOpen) openSmart();
    });
    input.addEventListener("input", function () {
      smartQuery = input.value;
      smartActive = 0;
      smartOpen = true;
      renderSmartResults();
    });
    input.addEventListener("keydown", function (event) {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        if (!smartOpen) openSmart();
        moveSmart(1);
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        if (!smartOpen) openSmart();
        moveSmart(-1);
        return;
      }
      if (event.key === "Enter") {
        if (smartOpen && smartMatches.length) {
          event.preventDefault();
          chooseSmart(smartActive);
        }
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        closeSmart();
        input.blur();
        return;
      }
      if (event.key === "Tab") closeSmart();
    });
    input.addEventListener("blur", function () {
      setTimeout(function () {
        if (document.activeElement !== input) {
          closeSmart();
          syncSmartValue();
        }
      }, 120);
    });
    list.addEventListener("mousedown", function (event) { event.preventDefault(); });
    list.addEventListener("click", function (event) {
      const option = event.target.closest("[data-smart-index]");
      if (!option) return;
      chooseSmart(Number(option.dataset.smartIndex));
    });
    const kbd = $("smart-kbd");
    if (kbd && !/Mac|iPhone|iPad/.test(navigator.platform || "")) kbd.textContent = "Ctrl K";
    document.addEventListener("keydown", function (event) {
      const target = event.target;
      const typing = target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable);
      if ((event.metaKey || event.ctrlKey) && String(event.key).toLowerCase() === "k") {
        event.preventDefault();
        setFiltersCollapsed(false);
        input.focus();
        input.select();
        openSmart();
        return;
      }
      if (!typing && event.key === "/") {
        event.preventDefault();
        setFiltersCollapsed(false);
        input.focus();
        openSmart();
      }
    });
  }

  function filterFieldOptions() {
    const options = FILTER_FIELDS.map(function (field) {
      return {
        id: field.id,
        title: field.title,
        sub: field.sub,
        icon: field.icon,
        kind: "Field",
        search: field.search + " " + field.id
      };
    });
    state.labelKeys.forEach(function (info) {
      const cost = Number(info.cost || 0);
      const pods = Number(info.pods || 0);
      const bits = [];
      if (pods) bits.push(pods + (pods === 1 ? " pod" : " pods"));
      if (cost) bits.push(money(cost, true));
      options.push({
        id: "label:" + info.key,
        title: info.key,
        sub: bits.length ? bits.join(" · ") : "Pod label",
        icon: "lb",
        kind: "Label key",
        search: info.key + " label pod labels"
      });
    });
    return options;
  }

  function filterFieldResults(query) {
    const all = filterFieldOptions();
    const q = String(query || "").trim();
    if (!q) {
      return {
        fields: all.filter(function (option) { return option.kind === "Field"; }),
        labels: all.filter(function (option) { return option.kind === "Label key"; })
      };
    }
    const scored = [];
    all.forEach(function (option) {
      const score = fuzzyScore(q, option.title + " " + option.search);
      if (score > 0) scored.push({ option: option, score: score });
    });
    scored.sort(function (a, b) {
      if (b.score !== a.score) return b.score - a.score;
      return a.option.title.localeCompare(b.option.title);
    });
    return { results: scored.map(function (entry) { return entry.option; }) };
  }

  function filterOptionHTML(option, index) {
    const current = filterStage === "field" && filterField && option.id === filterField;
    const tag = option.kind === "Field" ? "field" : (option.kind === "Label key" ? "label" : "value");
    return '<button class="smart-option' + (current ? " current" : "") + '" type="button" role="option"' +
      ' id="filter-option-' + index + '" data-filter-index="' + index + '"' +
      ' aria-selected="' + (current ? "true" : "false") + '">' +
      '<span class="smart-icon">' + esc(option.icon || "=") + '</span>' +
      '<span class="smart-copy"><span class="smart-title">' + esc(option.title) + '</span>' +
      '<span class="smart-sub">' + esc(option.sub) + '</span></span>' +
      '<span class="smart-tag">' + esc(tag) + '</span>' +
      '</button>';
  }

  function renderFilterPalette() {
    const panel = $("filter-palette");
    const input = $("filter-input");
    const list = $("filter-results");
    const hint = $("filter-hint");
    const back = $("filter-back");
    const more = $("filter-more");
    if (!panel || !input || !list || !hint) return;
    if (!filterOpen) {
      panel.hidden = true;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      return;
    }
    panel.hidden = false;
    back.hidden = filterStage !== "value";
    more.hidden = !(filterStage === "value" && filterHasMore);

    let items = [];
    let html = "";
    if (filterStage === "field") {
      hint.textContent = "Choose a field to filter";
      const groups = filterFieldResults(filterQuery);
      function addSection(title, options) {
        if (!options.length) return;
        html += '<div class="smart-section" role="presentation">' + esc(title) + '</div>';
        options.forEach(function (option) {
          items.push(option);
          html += filterOptionHTML(option, items.length - 1);
        });
      }
      if (groups.results) {
        addSection("Matches", groups.results);
      } else {
        addSection("Fields", groups.fields);
        addSection("Pod labels", groups.labels);
      }
      if (!html) {
        html = '<div class="smart-empty">No field or label matches “' + esc(filterQuery) + '”.</div>';
      }
    } else {
      hint.textContent = filterFieldLabel + (filterLoading ? " · searching…" : " · choose a value");
      items = filterMatches;
      if (filterLoading && !items.length) {
        html = '<div class="smart-empty">Searching…</div>';
      } else if (!items.length) {
        html = '<div class="smart-empty">No matching values for “' + esc(filterQuery) + '”.</div>';
      } else {
        items.forEach(function (option, index) {
          html += filterOptionHTML(option, index);
        });
      }
    }

    filterMatches = items;
    list.innerHTML = html;
    list.hidden = false;
    input.setAttribute("aria-expanded", "true");
    if (filterActive >= filterMatches.length) filterActive = Math.max(0, filterMatches.length - 1);
    updateFilterActive();
  }

  function updateFilterActive() {
    const list = $("filter-results");
    const input = $("filter-input");
    if (!list || !input) return;
    const options = list.querySelectorAll(".smart-option");
    options.forEach(function (option, index) {
      option.classList.toggle("active", index === filterActive);
    });
    const active = options[filterActive];
    if (active) {
      input.setAttribute("aria-activedescendant", active.id);
      if (active.scrollIntoView) active.scrollIntoView({ block: "nearest" });
    } else {
      input.removeAttribute("aria-activedescendant");
    }
  }

  function openFilter() {
    filterOpen = true;
    filterStage = "field";
    filterField = null;
    filterFieldLabel = "";
    filterQuery = "";
    filterMatches = [];
    filterActive = 0;
    filterLoading = false;
    filterOffset = 0;
    filterHasMore = false;
    filterRequest++;
    clearTimeout(filterTimer);
    const input = $("filter-input");
    if (input) {
      input.value = "";
      input.placeholder = "Filter by field or label…";
    }
    renderFilterPalette();
    if (input) setTimeout(function () { input.focus(); }, 0);
  }

  function closeFilter() {
    filterOpen = false;
    filterRequest++;
    clearTimeout(filterTimer);
    const panel = $("filter-palette");
    const input = $("filter-input");
    if (panel) panel.hidden = true;
    if (input) {
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      input.blur();
    }
  }

  function backFilter() {
    if (filterStage !== "value") {
      closeFilter();
      return;
    }
    filterStage = "field";
    filterField = null;
    filterFieldLabel = "";
    filterQuery = "";
    filterMatches = [];
    filterActive = 0;
    filterLoading = false;
    filterOffset = 0;
    filterHasMore = false;
    filterRequest++;
    clearTimeout(filterTimer);
    const input = $("filter-input");
    if (input) {
      input.value = "";
      input.placeholder = "Filter by field or label…";
      input.focus();
    }
    renderFilterPalette();
  }

  function moveFilter(delta) {
    if (!filterMatches.length) return;
    filterActive = (filterActive + delta + filterMatches.length) % filterMatches.length;
    updateFilterActive();
  }

  function chooseFilter(index) {
    const option = filterMatches[index];
    if (!option) return;
    if (filterStage === "field") {
      filterField = option.id;
      filterFieldLabel = option.title;
      filterStage = "value";
      filterQuery = "";
      filterMatches = [];
      filterActive = 0;
      filterOffset = 0;
      filterHasMore = false;
      const input = $("filter-input");
      if (input) {
        input.value = "";
        input.placeholder = "Search " + option.title + " values…";
        input.focus();
      }
      loadFilterValues(true);
      return;
    }
    applyFilter(option.value);
  }

  function applyFilter(value) {
    const labelKey = filterField.indexOf("label:") === 0 ? filterField.slice(6) : "";
    const entry = labelKey
      ? { kind: "label", key: labelKey, value: value, title: labelKey, label: labelKey + " = " + value }
      : { kind: filterField, value: value, title: filterFieldLabel, label: filterFieldLabel + " = " + value };
    const duplicate = state.filters.some(function (existing) {
      return existing.kind === entry.kind && (existing.key || "") === (entry.key || "") && existing.value === entry.value;
    });
    if (!duplicate) state.filters.push(entry);
    resetTableOffsets();
    renderFilterChips();
    closeFilter();
    refresh();
  }

  function renderFilterChips() {
    const box = $("filter-chips");
    if (!box) return;
    if (!state.filters.length) {
      box.innerHTML = '<span class="filter-empty">No filters</span>';
      return;
    }
    box.innerHTML = state.filters.map(function (entry, index) {
      const key = entry.kind === "label" ? entry.key : entry.title;
      return '<span class="filter-chip">' +
        '<span class="filter-chip-key">' + esc(key) + '</span>' +
        '<span>' + esc(entry.value) + '</span>' +
        '<button type="button" data-remove-filter="' + index + '" aria-label="Remove filter">×</button>' +
        '</span>';
    }).join("");
  }

  function removeFilter(index) {
    state.filters.splice(index, 1);
    resetTableOffsets();
    renderFilterChips();
    refresh();
  }

  async function loadFilterValues(reset) {
    if (!filterField) return;
    const request = ++filterRequest;
    if (reset) {
      filterOffset = 0;
      filterMatches = [];
      filterHasMore = false;
    }
    filterLoading = true;
    renderFilterPalette();

    const params = new URLSearchParams({
      window: state.window,
      limit: "20",
      offset: String(filterOffset),
      q: filterQuery
    });
    if (state.cluster) params.set("cluster", state.cluster);
    let url;
    if (filterField.indexOf("label:") === 0) {
      params.set("key", filterField.slice(6));
      url = "/api/v1/label-values?";
    } else {
      params.set("field", filterField);
      url = "/api/v1/filter-values?";
    }

    try {
      const data = await fetchJSON(url + params.toString());
      if (request !== filterRequest) return;
      const values = (data.values || []).map(function (info) {
        const bits = [];
        if (info.pods) bits.push(Number(info.pods) + (Number(info.pods) === 1 ? " pod" : " pods"));
        if (info.cost) bits.push(money(info.cost, true));
        return {
          id: "value:" + info.value,
          title: info.value,
          sub: bits.length ? bits.join(" · ") : "No cost in this window",
          icon: "=",
          kind: "Value",
          value: info.value
        };
      });
      filterMatches = reset ? values : filterMatches.concat(values);
      filterOffset += values.length;
      filterHasMore = values.length >= Number(data.limit || 20);
      filterActive = 0;
      filterLoading = false;
      renderFilterPalette();
    } catch (err) {
      if (request !== filterRequest) return;
      filterLoading = false;
      filterMatches = [];
      filterHasMore = false;
      renderFilterPalette();
      showError(err);
    }
  }

  function bindFilterPalette() {
    const add = $("filter-add");
    const input = $("filter-input");
    const list = $("filter-results");
    const back = $("filter-back");
    const more = $("filter-more");
    const panel = $("filter-palette");
    const chips = $("filter-chips");
    if (!add || !input || !list || !panel || !chips) return;

    add.addEventListener("click", openFilter);
    chips.addEventListener("click", function (event) {
      const button = event.target.closest("[data-remove-filter]");
      if (button) removeFilter(Number(button.dataset.removeFilter));
    });
    panel.addEventListener("click", function (event) {
      if (event.target.closest("[data-filter-close]")) closeFilter();
    });
    if (back) back.addEventListener("click", backFilter);
    if (more) more.addEventListener("click", function () { loadFilterValues(false); });

    input.addEventListener("input", function () {
      const value = input.value;
      if (filterStage === "field") {
        filterQuery = value;
        filterActive = 0;
        renderFilterPalette();
        return;
      }
      filterQuery = value;
      filterActive = 0;
      clearTimeout(filterTimer);
      filterTimer = setTimeout(function () { loadFilterValues(true); }, 180);
    });

    input.addEventListener("keydown", function (event) {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        moveFilter(1);
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        moveFilter(-1);
        return;
      }
      if (event.key === "Enter") {
        if (filterMatches.length) {
          event.preventDefault();
          chooseFilter(filterActive);
        }
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        closeFilter();
        return;
      }
      if (event.key === "Backspace" && filterStage === "value" && !input.value) {
        event.preventDefault();
        backFilter();
      }
    });

    list.addEventListener("mousedown", function (event) { event.preventDefault(); });
    list.addEventListener("click", function (event) {
      const option = event.target.closest("[data-filter-index]");
      if (option) chooseFilter(Number(option.dataset.filterIndex));
    });
  }

  function queryParams(extra) {
    const params = new URLSearchParams({ window: state.window });
    if (state.cluster) params.set("cluster", state.cluster);
    if (state.groupBy) params.set("groupBy", state.groupBy);
    const fields = {};
    const labels = new Set();
    function addEntry(entry) {
      if (!entry) return;
      if (entry.kind === "label") {
        labels.add(entry.key + "=" + entry.value);
      } else {
        if (!fields[entry.kind]) fields[entry.kind] = new Set();
        fields[entry.kind].add(entry.value);
      }
    }
    state.drillTrail.forEach(addEntry);
    state.filters.forEach(addEntry);
    Object.keys(fields).forEach(function (key) {
      params.set(key, Array.from(fields[key]).join(","));
    });
    labels.forEach(function (label) { params.append("label", label); });
    if (extra) {
      for (const key of Object.keys(extra)) {
        if (extra[key] != null && extra[key] !== "") params.set(key, extra[key]);
      }
    }
    return params;
  }

  function resetTableOffsets() {
    Object.keys(TABLES).forEach(function (name) { TABLES[name].offset = 0; });
  }

  function applyTableParams(params, name) {
    const table = TABLES[name];
    params.set("limit", String(table.limit));
    params.set("offset", String(table.offset));
    params.set("sort", table.sort);
    params.set("order", table.order);
  }

  function renderPager(name, totalRows) {
    const el = $(name + "-pager");
    if (!el) return;
    const table = TABLES[name];
    table.total = Math.max(0, Number(totalRows || 0));
    if (!table.total) {
      el.hidden = true;
      el.innerHTML = "";
      return;
    }
    el.hidden = false;
    const start = Math.min(table.offset + 1, table.total);
    const end = Math.min(table.offset + table.limit, table.total);
    const page = Math.floor(table.offset / table.limit) + 1;
    const pages = Math.max(1, Math.ceil(table.total / table.limit));
    el.innerHTML = '<span>' + start + '–' + end + ' of ' + table.total + ' · page ' + page + '/' + pages + '</span>' +
      '<span class="pager-buttons">' +
      '<button class="pager-btn" type="button" data-pager="' + name + '" data-dir="-1"' + (table.offset <= 0 ? " disabled" : "") + '>Prev</button>' +
      '<button class="pager-btn" type="button" data-pager="' + name + '" data-dir="1"' + (end >= table.total ? " disabled" : "") + '>Next</button>' +
      '</span>';
  }

  const CLIENT_PAGERS = {};

  function hideClientPager(name) {
    const el = $(name + "-pager");
    if (el) { el.hidden = true; el.innerHTML = ""; }
  }

  function ensureClientPager(name, anchor) {
    let el = $(name + "-pager");
    if (el) return el;
    if (!anchor || !anchor.parentNode) return null;
    el = document.createElement("div");
    el.className = "table-pager";
    el.id = name + "-pager";
    anchor.parentNode.insertBefore(el, anchor.nextSibling);
    return el;
  }

  function paginateClient(name, anchor, rows, render) {
    const limit = 10;
    const pager = ensureClientPager(name, anchor);
    const total = rows.length;
    if (!CLIENT_PAGERS[name]) CLIENT_PAGERS[name] = { offset: 0, limit: limit };
    const p = CLIENT_PAGERS[name];
    p.rows = rows;
    p.render = render;
    p.anchor = anchor;
    p.limit = limit;
    if (total <= limit) {
      p.offset = 0;
      if (pager) { pager.hidden = true; pager.innerHTML = ""; }
      render(rows);
      return;
    }
    if (p.offset >= total) p.offset = Math.max(0, Math.floor((total - 1) / limit) * limit);
    if (pager) {
      pager.hidden = false;
      const start = p.offset + 1;
      const end = Math.min(p.offset + limit, total);
      const page = Math.floor(p.offset / limit) + 1;
      const pages = Math.ceil(total / limit);
      pager.innerHTML = '<span>' + start + '–' + end + ' of ' + total + ' · page ' + page + '/' + pages + '</span>' +
        '<span class="pager-buttons">' +
        '<button class="pager-btn" type="button" data-client-pager="' + name + '" data-dir="-1"' + (p.offset <= 0 ? " disabled" : "") + '>Prev</button>' +
        '<button class="pager-btn" type="button" data-client-pager="' + name + '" data-dir="1"' + (end >= total ? " disabled" : "") + '>Next</button>' +
        '</span>';
    }
    render(rows.slice(p.offset, p.offset + limit));
  }

  function renderSortHeaders(name) {
    const table = TABLES[name];
    document.querySelectorAll('[data-sort-table="' + name + '"]').forEach(function (th) {
      const active = th.dataset.sort === table.sort;
      th.classList.toggle("sorted", active);
      th.classList.toggle("asc", active && table.order === "asc");
      th.classList.toggle("desc", active && table.order === "desc");
      th.setAttribute("aria-sort", active ? (table.order === "asc" ? "ascending" : "descending") : "none");
    });
  }

  function bindTableControls() {
    document.addEventListener("click", function (event) {
      const th = event.target.closest("[data-sort-table]");
      if (th) {
        const name = th.dataset.sortTable;
        const table = TABLES[name];
        if (!table) return;
        const sort = th.dataset.sort;
        if (table.sort === sort) {
          table.order = table.order === "asc" ? "desc" : "asc";
        } else {
          table.sort = sort;
          table.order = sort === "name" ? "asc" : "desc";
        }
        table.offset = 0;
        refresh();
        return;
      }
      const pager = event.target.closest("[data-pager]");
      if (pager) {
        const table = TABLES[pager.dataset.pager];
        if (!table) return;
        const direction = Number(pager.dataset.dir || 0);
        table.offset = Math.max(0, table.offset + direction * table.limit);
        refresh();
        return;
      }
      const clientPager = event.target.closest("[data-client-pager]");
      if (clientPager) {
        const name = clientPager.dataset.clientPager;
        const p = CLIENT_PAGERS[name];
        if (!p) return;
        p.offset = Math.max(0, p.offset + Number(clientPager.dataset.dir || 0) * p.limit);
        paginateClient(name, p.anchor, p.rows, p.render);
      }
    });
  }

  function findBubbleSpot(placed, radius, cx, cy, width, height) {
    const gap = 3;
    for (let ring = 0; ring < 90; ring++) {
      const distance = ring * Math.max(5, radius * 0.5);
      const steps = ring === 0 ? 1 : Math.min(48, 8 + ring * 3);
      for (let step = 0; step < steps; step++) {
        const angle = ring === 0 ? 0 : (step / steps) * Math.PI * 2 + ring * 0.37;
        const x = cx + Math.cos(angle) * distance;
        const y = cy + Math.sin(angle) * distance;
        if (x - radius < 2 || x + radius > width - 2 || y - radius < 2 || y + radius > height - 2) continue;
        let free = true;
        for (let p = 0; p < placed.length; p++) {
          const dx = placed[p].x - x;
          const dy = placed[p].y - y;
          if (Math.sqrt(dx * dx + dy * dy) < placed[p].radius + radius + gap) {
            free = false;
            break;
          }
        }
        if (free) return { x: x, y: y };
      }
    }
    return null;
  }

  function layoutBubbles(items, width, height) {
    if (!items.length) return [];
    let maxValue = 0.0001;
    items.forEach(function (item) { maxValue = Math.max(maxValue, Math.max(0, Number(item.value || 0))); });
    const maxRadius = Math.min(width, height) * (items.length > 8 ? 0.17 : 0.23);
    const minRadius = Math.max(12, Math.min(width, height) * 0.045);
    const base = items.map(function (item) {
      const ratio = Math.sqrt(Math.max(0, Number(item.value || 0)) / maxValue);
      return Object.assign({}, item, { baseRadius: minRadius + ratio * (maxRadius - minRadius) });
    }).sort(function (a, b) { return b.value - a.value; });

    let fallback = [];
    for (let scale = 1; scale >= 0.3; scale -= 0.05) {
      const placed = [];
      const cx = width / 2;
      const cy = height / 2;
      let complete = true;
      for (let i = 0; i < base.length; i++) {
        const item = base[i];
        const radius = Math.max(9, item.baseRadius * scale);
        const spot = findBubbleSpot(placed, radius, cx, cy, width, height);
        if (!spot) {
          complete = false;
          break;
        }
        placed.push(Object.assign({}, item, { radius: radius, x: spot.x, y: spot.y }));
      }
      fallback = placed;
      if (complete) return placed;
    }
    return fallback;
  }

  function renderBubbleMap(containerId, rows, config) {
    const container = $(containerId);
    if (!container) return;
    state.bubbles[containerId] = { rows: rows || [], config: config };
    const meta = config.metaId ? $(config.metaId) : null;
    const items = (rows || []).map(function (row) {
      return {
        row: row,
        label: config.label(row),
        value: Number(config.value(row) || 0),
        sub: config.sub ? config.sub(row) : ""
      };
    }).filter(function (item) { return Number.isFinite(item.value) && item.value > 0; });

    if (meta) meta.textContent = items.length ? items.length + " shown · " + config.metricLabel : "—";
    const mode = state.bubbleModes[containerId] || "bubbles";
    container.classList.toggle("list-mode", mode === "list");
    syncBubbleToggle(containerId, mode);
    if (!items.length) {
      container.innerHTML = '<div class="bubble-empty">No data for this window.</div>';
      container.onclick = null;
      return;
    }
    if (mode === "list") {
      container.innerHTML = '<div class="bubble-list">' + items.map(function (item, index) {
        const title = item.label + " · " + config.format(item.value) + (item.sub ? " · " + item.sub : "");
        return '<button class="bubble-list-item" type="button" data-bubble-index="' + index + '"' + (config.onClick ? "" : " disabled") + ' title="' + esc(title) + '">' +
          '<span class="bubble-list-main"><span class="bubble-list-name">' + esc(item.label) + '</span>' +
          (item.sub ? '<span class="bubble-list-sub">' + esc(item.sub) + '</span>' : '') + '</span>' +
          '<span class="bubble-list-value">' + esc(config.format(item.value)) + '</span></button>';
      }).join("") + '</div>';
      container.onclick = config.onClick ? function (event) {
        const button = event.target.closest("[data-bubble-index]");
        if (!button) return;
        const item = items[Number(button.dataset.bubbleIndex)];
        if (item) config.onClick(item.row);
      } : null;
      return;
    }

    container.classList.toggle("bubble-static", !config.onClick);
    const width = Math.max(240, container.clientWidth || 600);
    const height = Math.max(180, container.clientHeight || 320);
    const placed = layoutBubbles(items, width, height);
    if (!placed.length) {
      container.innerHTML = '<div class="bubble-empty">Not enough room to draw bubbles.</div>';
      container.onclick = null;
      return;
    }

    const palette = BUBBLE_PALETTES[config.palette] || BUBBLE_PALETTES.default;
    container.innerHTML = placed.map(function (item, index) {
      const color = palette[index % palette.length];
      const size = item.radius * 2;
      const compact = item.radius < 28;
      const title = item.label + " · " + config.format(item.value) + (item.sub ? " · " + item.sub : "");
      const nameSize = Math.max(9, Math.min(14, item.radius * 0.28));
      const valueSize = Math.max(8, Math.min(12, item.radius * 0.22));
      return '<button class="bubble' + (compact ? " compact" : "") + '" type="button"' +
        ' data-bubble-index="' + index + '" title="' + esc(title) + '" aria-label="' + esc(title) + '"' +
        ' style="left:' + (item.x - item.radius).toFixed(1) + 'px;top:' + (item.y - item.radius).toFixed(1) + 'px;' +
        'width:' + size.toFixed(1) + 'px;height:' + size.toFixed(1) + 'px;--bubble-color:' + color + ';' +
        '--bubble-name-size:' + nameSize.toFixed(1) + 'px;--bubble-value-size:' + valueSize.toFixed(1) + 'px">' +
        '<span class="bubble-name">' + esc(item.label) + '</span>' +
        '<span class="bubble-value">' + esc(config.format(item.value)) + '</span>' +
        '</button>';
    }).join("");

    container.onclick = config.onClick ? function (event) {
      const button = event.target.closest("[data-bubble-index]");
      if (!button) return;
      const item = placed[Number(button.dataset.bubbleIndex)];
      if (item) config.onClick(item.row);
    } : null;
  }

  function syncBubbleToggle(containerId, mode) {
    document.querySelectorAll("[data-bubble-target]").forEach(function (button) {
      if (button.dataset.bubbleTarget !== containerId) return;
      const on = button.dataset.bubbleMode === mode;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
  }

  function setBubbleMode(containerId, mode) {
    state.bubbleModes[containerId] = mode;
    syncBubbleToggle(containerId, mode);
    const cached = state.bubbles[containerId];
    if (cached) renderBubbleMap(containerId, cached.rows, cached.config);
  }

  function bindBubbleToggles() {
    document.querySelectorAll("[data-bubble-mode]").forEach(function (button) {
      button.addEventListener("click", function () {
        setBubbleMode(button.dataset.bubbleTarget, button.dataset.bubbleMode);
      });
    });
  }

  function redrawBubbles() {
    Object.keys(state.bubbles).forEach(function (id) {
      const el = $(id);
      if (!el) return;
      const view = el.closest(".view");
      if (view && view.hidden) return;
      const pane = el.closest("[data-overview-panel], [data-asset-panel], [data-config-panel]");
      if (pane && pane.hidden) return;
      const cached = state.bubbles[id];
      renderBubbleMap(id, cached.rows, cached.config);
    });
  }

  function renderOverviewBubbles(data) {
    renderBubbleMap("overview-bubbles", data.rows || [], {
      metaId: "overview-bubble-meta",
      metricLabel: "spend",
      palette: "default",
      value: function (row) { return row.totalCost; },
      label: function (row) { return rowLabel(row.groups); },
      sub: function (row) {
        return [groupDisplay(state.groupBy), podStatusTextFor(row.groups.cluster || state.cluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload)].filter(Boolean).join(" · ");
      },
      format: function (value) { return money(value, true); },
      onClick: function (row) {
        setOverviewTab("breakdown");
        drillInto(row);
      }
    });
  }

  function renderEfficiencyBubbles(data) {
    renderBubbleMap("efficiency-bubbles", data.rows || [], {
      metaId: "efficiency-bubble-meta",
      metricLabel: "waste",
      palette: "waste",
      value: function (row) { return row.wasteCost; },
      label: function (row) { return rowLabel(row.groups); },
      sub: function (row) {
        return [pct(row.totalEfficiency) + " efficiency", podStatusTextFor(row.groups.cluster || state.cluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload)].filter(Boolean).join(" · ");
      },
      format: function (value) { return money(value, true); },
      onClick: drillInto
    });
  }

  function renderEcoBubbles(data) {
    renderBubbleMap("eco-bubbles", data.rows || [], {
      metaId: "eco-bubble-meta",
      metricLabel: "CO₂e",
      palette: "carbon",
      value: function (row) { return row.carbonKg; },
      label: function (row) { return rowLabel(row.groups); },
      sub: function (row) {
        return [formatEnergy(row.energyKwh), podStatusTextFor(row.groups.cluster || state.cluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload)].filter(Boolean).join(" · ");
      },
      format: function (value) { return formatMass(value); },
      onClick: drillInto
    });
  }

  function renderAssetBubbles(data) {
    renderBubbleMap("assets-bubbles", data.nodes || [], {
      metaId: "assets-bubble-meta",
      metricLabel: "node spend",
      palette: "assets",
      value: function (node) { return node.totalCost; },
      label: function (node) { return node.node; },
      sub: function (node) { return node.cluster + " · " + Number(node.podCount || 0) + " pods"; },
      format: function (value) { return money(value, true); }
    });
  }

  function recommendationTypeLabel(type) {
    return type === "abandoned" ? "abandoned" : type;
  }

  function recommendationTypeTitle(type) {
    return type === "abandoned"
      ? "Abandoned workload: average CPU/RAM usage below the configured idle thresholds; its full cost is counted as savings."
      : "Requests exceed target usage after headroom and deadband.";
  }

  function renderSavingsBubbles(data) {
    renderBubbleMap("savings-bubbles", data.recommendations || [], {
      metaId: "savings-bubble-meta",
      metricLabel: "monthly savings",
      palette: "savings",
      value: function (rec) { return rec.monthlySavings; },
      label: function (rec) { return rec.workload || rec.namespace || "workload"; },
      sub: function (rec) { return [rec.namespace, recommendationTypeLabel(rec.type), money(rec.windowCost, true) + " window"].filter(Boolean).join(" · "); },
      format: function (value) { return money(value, true); },
      onClick: drillRecommendation
    });
  }

  function pushDrill(entry, nextGroup) {
    state.drillTrail.push(entry);
    if (nextGroup) state.groupBy = nextGroup;
    renderDrillbar();
    renderLabelOptions(state.labelKeys);
    resetTableOffsets();
  }

  function drillInto(row) {
    if (!row) return;
    const groups = row.groups || {};
    const group = state.groupBy;
    if (group === "namespace" && groups.namespace) {
      pushDrill({ kind: "namespace", value: groups.namespace, label: "namespace " + groups.namespace }, "workload");
    } else if (group === "workload" && groups.workload) {
      pushDrill({ kind: "workload", value: groups.workload, label: "workload " + groups.workload }, "pod");
    } else if (group === "pod" && groups.pod) {
      return;
    } else if (group === "node" && groups.node) {
      pushDrill({ kind: "node", value: groups.node, label: "node " + groups.node }, "workload");
    } else if (group === "cluster" && groups.cluster) {
      state.cluster = groups.cluster;
      $("cluster").value = groups.cluster;
      state.groupBy = "namespace";
      renderDrillbar();
      renderLabelOptions(state.labelKeys);
    } else if (group.indexOf("label:") === 0 && groups[group]) {
      const key = group.slice(6);
      pushDrill({ kind: "label", key: key, value: groups[group], label: key + " = " + groups[group] }, "workload");
    } else {
      return;
    }
    refresh();
  }

  function renderDrillbar() {
    const bar = $("drillbar");
    const crumbs = $("crumbs");
    if (!bar || !crumbs) return;
    if (!state.drillTrail.length) {
      bar.hidden = true;
      crumbs.innerHTML = "";
      return;
    }
    bar.hidden = false;
    const parts = ['<button class="crumb" data-crumb="reset">All data</button>'];
    state.drillTrail.forEach(function (entry, index) {
      parts.push('<span class="crumb-sep">/</span>');
      const current = index === state.drillTrail.length - 1 ? " current" : "";
      parts.push('<button class="crumb' + current + '" data-crumb="' + index + '">' + esc(entry.label) + '</button>');
    });
    crumbs.innerHTML = parts.join("");
  }

  function nextDrillGroup(kind) {
    if (kind === "namespace") return "workload";
    if (kind === "node" || kind === "label") return "workload";
    if (kind === "workload" || kind === "pod") return "pod";
    return state.groupBy;
  }

  function drillTo(index) {
    if (index === "reset") {
      state.drillTrail = [];
      state.groupBy = "namespace";
    } else {
      const position = Number(index);
      const entry = state.drillTrail[position];
      if (!entry) return;
      state.drillTrail = state.drillTrail.slice(0, position + 1);
      state.groupBy = nextDrillGroup(entry.kind);
    }
    renderDrillbar();
    renderLabelOptions(state.labelKeys);
    resetTableOffsets();
    refresh();
  }

  function renderLabelOptions(keys) {
    state.labelKeys = keys || [];
    syncSmartValue();
    if (smartOpen) renderSmartResults();
  }

  function splitValues(raw) {
    return String(raw || "").split(/[,\s]+/).map(function (value) {
      return value.trim();
    }).filter(Boolean);
  }

  function labelIsHidden(key) {
    return (state.labelSettings.hidden || []).indexOf(key) !== -1;
  }

  function aliasCanonicalFor(key) {
    const aliases = state.labelSettings.aliases || [];
    for (const alias of aliases) {
      if (alias.canonical !== key && (alias.sources || []).indexOf(key) !== -1) return alias.canonical;
    }
    return "";
  }

  function setLabelConfigStatus(text, dirty) {
    state.labelsDirty = !!dirty;
    const status = $("labels-status");
    const save = $("labels-save");
    if (status) {
      status.textContent = text;
      status.classList.toggle("dirty", !!dirty);
    }
    if (save) save.disabled = !dirty;
  }

  function markLabelConfigDirty() {
    setLabelConfigStatus("Unsaved changes", true);
    renderLabelConfig();
  }

  async function loadLabelConfig() {
    const params = new URLSearchParams({ window: state.window, limit: "500", includeHidden: "true" });
    if (state.cluster) params.set("cluster", state.cluster);
    const data = await Promise.all([
      fetchJSON("/api/v1/settings/labels"),
      fetchJSON("/api/v1/settings/exclusions"),
      fetchJSON("/api/v1/labels?" + params.toString()),
      fetchJSON("/api/v1/settings/savings"),
      fetchJSON("/api/v1/settings/schedules"),
      fetchJSON("/api/v1/admin/overview").catch(function () { return null; })
    ]);
    const labels = data[0].settings || {};
    const exclusions = data[1].settings || {};
    const savings = data[3].settings || {};
    state.labelSettings = {
      hidden: Array.isArray(labels.hidden) ? labels.hidden : [],
      aliases: Array.isArray(labels.aliases) ? labels.aliases : []
    };
    state.exclusionSettings = {
      rules: Array.isArray(exclusions.rules) ? exclusions.rules : []
    };
    state.savingsSettings = {
      targetHeadroomPercent: Number(savings.targetHeadroomPercent == null ? 20 : savings.targetHeadroomPercent),
      deadbandPercent: Number(savings.deadbandPercent == null ? 10 : savings.deadbandPercent),
      abandonedCpuThresholdCores: Number(savings.abandonedCpuThresholdCores == null ? 0.01 : savings.abandonedCpuThresholdCores),
      abandonedRamThresholdBytes: Number(savings.abandonedRamThresholdBytes == null ? 1000000 : savings.abandonedRamThresholdBytes),
      monthlyHours: Number(savings.monthlyHours || 730),
      minMonthlySavings: Number(savings.minMonthlySavings == null ? 0.01 : savings.minMonthlySavings),
      useOperatingHours: !!savings.useOperatingHours,
      operatingDays: Array.isArray(savings.operatingDays) && savings.operatingDays.length ? savings.operatingDays : [1, 2, 3, 4, 5],
      operatingStart: savings.operatingStart || "09:00",
      operatingEnd: savings.operatingEnd || "18:00",
      operatingTimezone: savings.operatingTimezone || "UTC",
      commitments: Array.isArray(savings.commitments) ? savings.commitments : []
    };
    state.schedules = Array.isArray(data[4].schedules) ? data[4].schedules : [];
    if (data[5]) state.adminOverview = data[5];
    state.allLabelKeys = data[2].keys || [];
    state.labelsDirty = false;
    renderLabelConfig();
    renderSavingsConfig();
    renderSchedules();
    setLabelConfigStatus("No unsaved changes", false);
  }

  function renderLabelConfig() {
    const keys = state.allLabelKeys || [];
    const datalist = $("label-key-list");
    if (datalist) {
      datalist.innerHTML = keys.map(function (key) {
        return '<option value="' + esc(key.key) + '"></option>';
      }).join("");
    }
    const body = $("labels-body");
    if (body) {
      if (!keys.length) {
        body.innerHTML = '<tr><td colspan="4" class="empty">No labels discovered for this window.</td></tr>';
        hideClientPager("labels");
      } else {
        paginateClient("labels", body.closest(".table-wrap"), keys, function (pageKeys) {
        body.innerHTML = pageKeys.map(function (key) {
          const canonical = aliasCanonicalFor(key.key);
          let stateCell = '<span class="state-badge visible">visible</span>';
          let action = '<button class="ghost mini" type="button" data-toggle-label="' + esc(key.key) + '">Hide</button>';
          if (canonical) {
            stateCell = '<span class="state-badge merged">→ ' + esc(canonical) + '</span>';
            action = "";
          } else if (labelIsHidden(key.key)) {
            stateCell = '<span class="state-badge hidden">hidden</span>';
            action = '<button class="ghost mini" type="button" data-toggle-label="' + esc(key.key) + '">Show</button>';
          }
          return '<tr>' +
            '<td class="label-key">' + esc(key.key) + '</td>' +
            '<td class="num dim">' + esc(String(key.pods || 0)) + '</td>' +
            '<td class="num">' + esc(money(key.cost || 0, true)) + '</td>' +
            '<td class="label-state">' + stateCell + action + '</td>' +
            '</tr>';
        }).join("");
        });
      }
    }
    setText("labels-count", keys.length + " keys");
    renderLabelAliases();
    renderLabelExclusions();
  }

  function renderLabelAliases() {
    const box = $("alias-list");
    if (!box) return;
    const aliases = state.labelSettings.aliases || [];
    if (!aliases.length) {
      box.innerHTML = '<div class="empty">No merged keys yet.</div>';
    } else {
      box.innerHTML = aliases.map(function (alias, index) {
        const sources = (alias.sources || []).map(function (source) {
          return '<span class="alias-source">' + esc(source) + '</span>';
        }).join("");
        return '<div class="alias-item">' +
          '<span class="alias-canonical">' + esc(alias.canonical) + '</span>' +
          '<span class="alias-arrow">←</span>' +
          '<span class="alias-sources">' + sources + '</span>' +
          '<button class="ghost mini danger" type="button" data-remove-alias="' + index + '">Remove</button>' +
          '</div>';
      }).join("");
    }
    setText("aliases-count", aliases.length + " merged");
  }

  function renderLabelExclusions() {
    const box = $("exclusion-list");
    if (!box) return;
    const rules = state.exclusionSettings.rules || [];
    if (!rules.length) {
      box.innerHTML = '<div class="empty">No exclusions configured.</div>';
    } else {
      box.innerHTML = rules.map(function (rule, ruleIndex) {
        const values = (rule.values || []).map(function (value, valueIndex) {
          return '<span class="exclusion-chip">' + esc(value) +
            '<button type="button" data-remove-exclusion="' + ruleIndex + '" data-exclusion-value="' + valueIndex + '" aria-label="Remove exclusion">×</button>' +
            '</span>';
        }).join("");
        return '<div class="exclusion-item">' +
          '<span class="exclusion-field">' + esc(rule.field) + '</span>' +
          '<span class="exclusion-values">' + values + '</span>' +
          '</div>';
      }).join("");
    }
    const count = rules.reduce(function (total, rule) { return total + (rule.values || []).length; }, 0);
    setText("exclusions-count", count + " excluded");
  }

  function setSavingsField(id, value) {
    const input = $(id);
    if (input != null && input) input.value = value;
  }

  function renderSavingsConfig() {
    const s = state.savingsSettings;
    setSavingsField("savings-headroom", s.targetHeadroomPercent);
    setSavingsField("savings-deadband", s.deadbandPercent);
    setSavingsField("savings-abandoned-cpu", s.abandonedCpuThresholdCores);
    setSavingsField("savings-abandoned-ram", (Number(s.abandonedRamThresholdBytes || 0) / 1000000).toFixed(2));
    setSavingsField("savings-monthly-hours", s.monthlyHours);
    setSavingsField("savings-min-monthly", s.minMonthlySavings);
    const use = $("savings-use-hours");
    if (use) use.checked = !!s.useOperatingHours;
    setSavingsField("savings-operating-start", s.operatingStart || "09:00");
    setSavingsField("savings-operating-end", s.operatingEnd || "18:00");
    setSavingsField("savings-operating-timezone", s.operatingTimezone || "UTC");
    setDayPicker("savings-days", s.operatingDays || [1, 2, 3, 4, 5]);
    updateSavingsHoursPreview();
    setText("savings-assumptions-meta", (s.commitments || []).filter(function (c) { return c.enabled; }).length + " active plans");
    renderCommitments();
  }

  function dayLabel(day) {
    return ["", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"][Number(day)] || String(day);
  }

  function setDayPicker(id, days) {
    const picker = $(id);
    if (!picker) return;
    const selected = (days || []).map(Number);
    picker.querySelectorAll("[data-day]").forEach(function (button) {
      button.classList.toggle("on", selected.indexOf(Number(button.dataset.day)) !== -1);
      button.setAttribute("aria-pressed", button.classList.contains("on") ? "true" : "false");
    });
  }

  function selectedDays(id) {
    const picker = $(id);
    if (!picker) return [];
    return Array.prototype.map.call(picker.querySelectorAll("[data-day].on"), function (button) {
      return Number(button.dataset.day);
    }).sort(function (a, b) { return a - b; });
  }

  function clockMinutes(value) {
    const parts = String(value || "").split(":");
    const hour = Number(parts[0]);
    const minute = Number(parts[1]);
    if (!isFinite(hour) || !isFinite(minute)) return 0;
    return hour * 60 + minute;
  }

  function weeklyScheduleHours(days, start, end) {
    if (!days || !days.length) return 0;
    let duration = clockMinutes(end) - clockMinutes(start);
    if (duration <= 0) duration += 24 * 60;
    return days.length * duration / 60;
  }

  function monthlyScheduleHours(days, start, end) {
    return weeklyScheduleHours(days, start, end) * 365 / 7 / 12;
  }

  function updateSavingsHoursPreview() {
    const use = $("savings-use-hours");
    const monthly = $("savings-monthly-hours");
    const editor = $("savings-schedule-editor");
    if (!use || !monthly) return;
    if (editor) editor.classList.toggle("disabled", !use.checked);
    monthly.disabled = use.checked;
    if (!use.checked) {
      setText("savings-hours-preview", "Manual monthly hours.");
      return;
    }
    const days = selectedDays("savings-days");
    const start = $("savings-operating-start").value;
    const end = $("savings-operating-end").value;
    const weekly = weeklyScheduleHours(days, start, end);
    const hours = monthlyScheduleHours(days, start, end);
    monthly.value = hours.toFixed(2);
    setText("savings-hours-preview", weekly.toFixed(1) + " h/week → " + hours.toFixed(1) + " h/month across " + days.length + " day(s).");
  }

  function commitmentIsActive(c) {
    if (!c.enabled) return false;
    const today = new Date().toISOString().slice(0, 10);
    if (c.startDate && c.startDate > today) return false;
    if (c.endDate && c.endDate < today) return false;
    return true;
  }

  function commitmentScopeLabel(c) {
    return c.scopeType === "global" ? "global" : c.scopeType + " · " + (c.scopeValue || "");
  }

  function renderCommitments() {
    const list = $("commitment-list");
    if (!list) return;
    const commitments = state.savingsSettings.commitments || [];
    if (!commitments.length) {
      list.innerHTML = '<div class="empty">No savings plans yet — add one above.</div>';
      const pager = $("commitments-pager");
      if (pager) { pager.hidden = true; pager.innerHTML = ""; }
    } else {
      const entries = commitments.map(function (c, index) { return { c: c, index: index }; });
      paginateClient("commitments", list, entries, function (pageEntries) {
      list.innerHTML = pageEntries.map(function (entry) {
        const c = entry.c;
        const index = entry.index;
        const active = commitmentIsActive(c);
        const status = active ? "active" : (c.enabled ? "scheduled" : "disabled");
        const dates = [c.startDate, c.endDate].filter(Boolean).join(" → ") || "no end date";
        return '<div class="commitment-item">' +
          '<span class="commitment-name">' + esc(c.name || "Savings plan") + '</span>' +
          '<span class="commitment-badge">' + esc(String(c.provider || "custom").toUpperCase()) + '</span>' +
          '<span class="commitment-scope">' + esc(commitmentScopeLabel(c)) + '</span>' +
          '<span class="commitment-dates">' + esc(dates) + '</span>' +
          '<span class="commitment-discount">' + esc(Number(c.discountPercent || 0).toFixed(2) + "%") + '</span>' +
          '<span class="commitment-status ' + (active ? "active" : "inactive") + '">' + esc(status) + '</span>' +
          '<button class="ghost mini" type="button" data-toggle-commitment="' + index + '">' + (c.enabled ? "Disable" : "Enable") + '</button>' +
          '<button class="ghost mini danger" type="button" data-remove-commitment="' + index + '">Remove</button>' +
          '</div>';
      }).join("");
      });
    }
    setText("commitments-count", commitments.length + " configured");
  }

  function readSavingsAssumptions() {
    const s = state.savingsSettings;
    s.targetHeadroomPercent = Number($("savings-headroom").value || 0);
    s.deadbandPercent = Number($("savings-deadband").value || 0);
    s.abandonedCpuThresholdCores = Number($("savings-abandoned-cpu").value || 0);
    s.abandonedRamThresholdBytes = Number($("savings-abandoned-ram").value || 0) * 1000000;
    s.minMonthlySavings = Number($("savings-min-monthly").value || 0);
    s.useOperatingHours = !!$("savings-use-hours").checked;
    s.operatingDays = selectedDays("savings-days");
    s.operatingStart = $("savings-operating-start").value || "09:00";
    s.operatingEnd = $("savings-operating-end").value || "18:00";
    s.operatingTimezone = String($("savings-operating-timezone").value || "UTC").trim() || "UTC";
    s.monthlyHours = s.useOperatingHours
      ? monthlyScheduleHours(s.operatingDays, s.operatingStart, s.operatingEnd)
      : Number($("savings-monthly-hours").value || 730);
    if (!(s.monthlyHours > 0)) s.monthlyHours = 730;
  }

  function markSavingsDirty() {
    updateSavingsHoursPreview();
    readSavingsAssumptions();
    setLabelConfigStatus("Unsaved changes", true);
  }

  function addCommitmentFromForm() {
    const name = String($("commitment-name").value || "").trim();
    const provider = $("commitment-provider").value;
    const scopeType = $("commitment-scope").value;
    const scopeValue = String($("commitment-scope-value").value || "").trim();
    const discount = Number($("commitment-discount").value || 0);
    const startDate = String($("commitment-start").value || "");
    const endDate = String($("commitment-end").value || "");
    if (!name) { setLabelConfigStatus("Plan name is required", true); return; }
    if (scopeType !== "global" && !scopeValue) { setLabelConfigStatus("Scope value is required", true); return; }
    if (!(discount > 0 && discount <= 100)) { setLabelConfigStatus("Discount must be between 0 and 100", true); return; }
    if (startDate && endDate && endDate < startDate) { setLabelConfigStatus("End date must be after start date", true); return; }
    state.savingsSettings.commitments.push({
      id: "",
      name: name,
      provider: provider,
      scopeType: scopeType,
      scopeValue: scopeType === "global" ? "" : scopeValue,
      discountPercent: discount,
      startDate: startDate,
      endDate: endDate,
      enabled: true
    });
    setLabelConfigStatus("Unsaved changes", true);
    renderCommitments();
    $("commitment-form").reset();
    syncCommitmentScope();
  }

  function removeCommitment(index) {
    const commitments = state.savingsSettings.commitments || [];
    if (index < 0 || index >= commitments.length) return;
    commitments.splice(index, 1);
    setLabelConfigStatus("Unsaved changes", true);
    renderCommitments();
  }

  function toggleCommitment(index) {
    const commitments = state.savingsSettings.commitments || [];
    const c = commitments[index];
    if (!c) return;
    c.enabled = !c.enabled;
    setLabelConfigStatus("Unsaved changes", true);
    renderCommitments();
  }

  function syncCommitmentScope() {
    const scope = $("commitment-scope");
    const value = $("commitment-scope-value");
    if (!scope || !value) return;
    const global = scope.value === "global";
    value.disabled = global;
    value.placeholder = global ? "global scope" : (scope.value === "label" ? "team=platform" : "prod");
    if (global) value.value = "";
  }

  function toggleLabelKey(key) {
    const hidden = state.labelSettings.hidden || [];
    const index = hidden.indexOf(key);
    if (index === -1) hidden.push(key); else hidden.splice(index, 1);
    state.labelSettings.hidden = hidden;
    markLabelConfigDirty();
  }

  function addLabelAlias(canonical, sources) {
    canonical = String(canonical || "").trim();
    sources = splitValues(sources).filter(function (source) { return source !== canonical; });
    if (!canonical || !sources.length) {
      setLabelConfigStatus("Canonical and at least one source key are required", true);
      return false;
    }
    const aliases = state.labelSettings.aliases || [];
    for (const alias of aliases) {
      if ((alias.sources || []).indexOf(canonical) !== -1) {
        setLabelConfigStatus(canonical + " is already a source of " + alias.canonical, true);
        return false;
      }
      if (alias.canonical !== canonical && sources.indexOf(alias.canonical) !== -1) {
        setLabelConfigStatus(alias.canonical + " is already a canonical key", true);
        return false;
      }
    }
    let target = aliases.find(function (alias) { return alias.canonical === canonical; });
    if (!target) {
      target = { canonical: canonical, sources: [] };
      aliases.push(target);
    }
    aliases.forEach(function (alias) {
      if (alias !== target) alias.sources = (alias.sources || []).filter(function (source) {
        return sources.indexOf(source) === -1;
      });
    });
    for (const source of sources) {
      if (target.sources.indexOf(source) === -1) target.sources.push(source);
    }
    state.labelSettings.aliases = aliases.filter(function (alias) {
      return (alias.sources || []).length > 0;
    });
    markLabelConfigDirty();
    return true;
  }

  function removeLabelAlias(index) {
    const aliases = state.labelSettings.aliases || [];
    if (index < 0 || index >= aliases.length) return;
    aliases.splice(index, 1);
    markLabelConfigDirty();
  }

  function addExclusion(field, values) {
    field = String(field || "").trim();
    values = splitValues(values);
    if (!field || !values.length) {
      setLabelConfigStatus("Dimension and at least one value are required", true);
      return false;
    }
    const rules = state.exclusionSettings.rules || [];
    let rule = rules.find(function (item) { return item.field === field; });
    if (!rule) {
      rule = { field: field, values: [] };
      rules.push(rule);
    }
    for (const value of values) {
      if (rule.values.indexOf(value) === -1) rule.values.push(value);
    }
    state.exclusionSettings.rules = rules;
    markLabelConfigDirty();
    return true;
  }

  function removeExclusionValue(ruleIndex, valueIndex) {
    const rules = state.exclusionSettings.rules || [];
    const rule = rules[ruleIndex];
    if (!rule || !rule.values || valueIndex < 0 || valueIndex >= rule.values.length) return;
    rule.values.splice(valueIndex, 1);
    if (!rule.values.length) rules.splice(ruleIndex, 1);
    markLabelConfigDirty();
  }

  async function saveLabelConfig() {
    readSavingsAssumptions();
    if (state.savingsSettings.useOperatingHours && !state.savingsSettings.operatingDays.length) {
      showError(new Error("Select at least one operating day for savings hours."));
      setLabelConfigStatus("Savings hours need at least one day", true);
      return;
    }
    const save = $("labels-save");
    if (save) save.disabled = true;
    setLabelConfigStatus("Saving…", true);
    try {
      const data = await Promise.all([
        fetchJSON("/api/v1/settings/labels", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(state.labelSettings)
        }),
        fetchJSON("/api/v1/settings/exclusions", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(state.exclusionSettings)
        }),
        fetchJSON("/api/v1/settings/savings", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(state.savingsSettings)
        })
      ]);
      state.labelSettings = data[0].settings || state.labelSettings;
      state.exclusionSettings = data[1].settings || state.exclusionSettings;
      state.savingsSettings = data[2].settings || state.savingsSettings;
      state.labelsDirty = false;
      renderLabelConfig();
      renderSavingsConfig();
      await refresh();
      setLabelConfigStatus("Saved just now", false);
      hideError();
    } catch (err) {
      showError(err);
      setLabelConfigStatus("Save failed", true);
    }
  }

  function syncExclusionField() {
    const field = $("exclusion-field");
    const wrap = $("exclusion-key-wrap");
    if (!field || !wrap) return;
    wrap.hidden = field.value !== "label";
  }

  function formatScheduleWhen(raw) {
    if (!raw) return "—";
    const date = new Date(raw);
    if (isNaN(date.getTime())) return raw;
    return date.toLocaleString();
  }

  function renderScheduleRuntime() {
    const badge = $("schedule-runtime-badge");
    const text = $("schedule-runtime-text");
    const button = $("schedule-provider-btn");
    if (!badge || !text) return;
    const overview = state.adminOverview || {};
    const argo = !!(overview.argoCD && overview.argoCD.runtimeEnabled);
    const direct = !!(overview.direct && overview.direct.runtimeEnabled);
    let label = "no provider";
    let message = "Provider status unavailable. Check Config → ArgoCD.";
    if (argo && direct) {
      label = "providers ready";
      message = "ArgoCD and direct in-cluster delivery are enabled. Schedules apply to matching workloads.";
    } else if (argo) {
      label = "argocd ready";
      message = "ArgoCD is enabled. Schedules apply to workloads mapped in ArgoCD.";
    } else if (direct) {
      label = "direct ready";
      message = "Direct in-cluster delivery is enabled. Schedules apply without ArgoCD.";
    } else if (state.adminOverview) {
      label = "no provider";
      message = "No delivery provider is enabled. Schedules are saved, but no replica change will be applied.";
    }
    badge.textContent = label;
    badge.className = "state-badge " + ((argo || direct) ? "visible" : "hidden");
    text.textContent = message;
    if (button) {
      button.textContent = (argo || direct) ? "ArgoCD settings" : "Enable a provider";
    }
  }

  function scheduleWindowText(start, end) {
    if (start === end) return "all day";
    return start + "–" + end + (clockMinutes(end) <= clockMinutes(start) ? " (overnight)" : "");
  }

  function updateSchedulePreview() {
    const target = $("schedule-preview");
    if (!target) return;
    const enabled = $("schedule-enabled").checked;
    const days = selectedDays("schedule-days").map(dayLabel);
    const replicas = Number($("schedule-replicas").value || 1);
    const scaleZero = $("schedule-scale-zero").checked;
    const start = $("schedule-start").value || "09:00";
    const end = $("schedule-end").value || "18:00";
    const timezone = String($("schedule-timezone").value || "UTC").trim() || "UTC";
    if (!enabled) {
      target.textContent = "Disabled: this schedule is saved but kubeco will not change the replica count.";
      updateScheduleGain();
      return;
    }
    if (!days.length) {
      target.textContent = "Select at least one active day to run this schedule.";
      updateScheduleGain();
      return;
    }
    const outside = scaleZero ? "scale to 0 replicas" : "keep " + replicas + " replica(s)";
    target.textContent = "Active " + days.join(", ") + " · " + scheduleWindowText(start, end) + " " + timezone + " → " + replicas + " replica(s). Outside: " + outside + ".";
    updateScheduleGain();
  }

  function renderSchedules() {
    renderScheduleRuntime();
    const list = $("schedule-list");
    const schedules = state.schedules || [];
    setText("schedules-count", schedules.length + " configured");
    if (!list) return;
    if (!schedules.length) {
      list.innerHTML = '<div class="empty">No workload schedules configured. Open a workload and use Act → Schedule to add one.</div>';
      hideClientPager("schedules");
      return;
    }
    paginateClient("schedules", list, schedules, function (pageSchedules) {
    list.innerHTML = pageSchedules.map(function (schedule) {
      const days = (schedule.operatingDays || []).map(dayLabel).join(", ") || "—";
      let status = "disabled · will not run";
      if (schedule.enabled) {
        if (schedule.active) status = "active now · keeping " + schedule.replicas;
        else if (schedule.scaleToZero) status = "outside hours · 0 replicas";
        else status = "outside hours · keeping " + schedule.replicas;
      }
      const tone = schedule.enabled && schedule.active ? "visible" : "hidden";
      const windowText = scheduleWindowText(schedule.operatingStart, schedule.operatingEnd);
      return '<div class="schedule-item">' +
        '<div class="schedule-main">' +
          '<span class="schedule-name">' + esc(schedule.name || schedule.workload) + '</span>' +
          '<span class="schedule-target mono">' + esc([schedule.cluster, schedule.namespace, schedule.workload, schedule.kind].filter(Boolean).join(" / ")) + '</span>' +
          '<span class="schedule-window mono">' + esc(days + " · " + windowText + " " + schedule.operatingTimezone + " · " + schedule.replicas + " during active hours") + '</span>' +
        '</div>' +
        '<div class="schedule-state">' +
          '<span class="state-badge ' + tone + '">' + esc(status) + '</span>' +
          '<span class="schedule-next mono">next change: ' + esc(formatScheduleWhen(schedule.nextChange)) + '</span>' +
        '</div>' +
        '<div class="schedule-buttons">' +
          '<button class="ghost mini" type="button" data-edit-schedule="' + esc(schedule.id) + '">Edit</button>' +
          '<button class="ghost mini danger" type="button" data-remove-schedule="' + esc(schedule.id) + '">Remove</button>' +
        '</div>' +
        '</div>';
    }).join("");
    });
  }

  function browserTimezone() {
    try {
      return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
    } catch (err) {
      return "UTC";
    }
  }

  function applySchedulePreset(name) {
    if (name === "always") {
      setDayPicker("schedule-days", [1, 2, 3, 4, 5, 6, 7]);
      $("schedule-start").value = "00:00";
      $("schedule-end").value = "00:00";
      $("schedule-scale-zero").checked = false;
      $("schedule-enabled").checked = true;
    } else {
      setDayPicker("schedule-days", [1, 2, 3, 4, 5]);
      $("schedule-start").value = "09:00";
      $("schedule-end").value = "18:00";
      $("schedule-scale-zero").checked = true;
      $("schedule-enabled").checked = true;
    }
    updateSchedulePreview();
  }

  function scheduleForTarget(target) {
    if (!target) return null;
    return (state.schedules || []).find(function (schedule) {
      if (schedule.cluster !== target.cluster) return false;
      if (schedule.namespace !== target.namespace) return false;
      if (schedule.workload !== target.workload) return false;
      return !schedule.kind || !target.kind || schedule.kind === target.kind;
    }) || null;
  }

  function defaultScheduleForTarget(target) {
    return {
      id: "",
      cluster: target.cluster || "",
      namespace: target.namespace || "",
      workload: target.workload || "",
      kind: target.kind || "Deployment",
      enabled: true,
      replicas: 1,
      scaleToZero: true,
      operatingDays: [1, 2, 3, 4, 5],
      operatingStart: "09:00",
      operatingEnd: "18:00",
      operatingTimezone: browserTimezone()
    };
  }

  function renderActionSchedule(schedule) {
    const box = $("action-schedule");
    if (!box) return;
    if (schedule) {
      const days = (schedule.operatingDays || []).map(dayLabel).join(", ") || "—";
      const outside = schedule.scaleToZero ? "0 replicas" : schedule.replicas + " replica(s)";
      let text = days + " · " + scheduleWindowText(schedule.operatingStart, schedule.operatingEnd) + " " + schedule.operatingTimezone + " → " + schedule.replicas + " replica(s). Outside: " + outside + ".";
      if (!schedule.enabled) text += " Currently disabled.";
      else if (schedule.active) text += " Active now.";
      else text += " Outside active hours now.";
      if (schedule.nextChange) text += " Next change " + formatScheduleWhen(schedule.nextChange) + ".";
      box.textContent = text;
    } else {
      box.textContent = "No schedule configured for this workload.";
    }
    box.hidden = false;
    const button = $("action-schedule-edit");
    if (button && $("schedule-form").hidden) button.textContent = schedule ? "Edit schedule" : "Add schedule";
  }

  function openScheduleEditor(schedule) {
    if (!actionState) return;
    const target = actionState;
    const value = schedule || defaultScheduleForTarget(target);
    $("schedule-id").value = value.id || "";
    $("schedule-cluster").value = target.cluster || value.cluster || "";
    $("schedule-namespace").value = target.namespace || value.namespace || "";
    $("schedule-workload").value = target.workload || value.workload || "";
    $("schedule-kind").value = target.kind || value.kind || "Deployment";
    $("schedule-replicas").value = String(value.replicas || 1);
    $("schedule-start").value = value.operatingStart || "09:00";
    $("schedule-end").value = value.operatingEnd || "18:00";
    $("schedule-timezone").value = value.operatingTimezone || browserTimezone();
    $("schedule-enabled").checked = value.id ? !!value.enabled : true;
    $("schedule-scale-zero").checked = value.id ? !!value.scaleToZero : true;
    setDayPicker("schedule-days", value.operatingDays || [1, 2, 3, 4, 5]);
    $("schedule-remove").hidden = !value.id;
    $("schedule-form").hidden = false;
    $("action-schedule-edit").textContent = "Close editor";
    updateSchedulePreview();
  }

  function closeScheduleEditor(silent) {
    const form = $("schedule-form");
    if (!form) return;
    form.hidden = true;
    $("schedule-remove").hidden = true;
    if (!silent) renderActionSchedule(scheduleForTarget(actionState));
  }

  function toggleScheduleEditor() {
    if (!actionState) return;
    if (!$("schedule-form").hidden) {
      closeScheduleEditor();
      return;
    }
    openScheduleEditor(scheduleForTarget(actionState));
  }

  function resetScheduleForm() {
    const form = $("schedule-form");
    if (form) form.reset();
    const target = actionState || {};
    $("schedule-id").value = "";
    $("schedule-cluster").value = target.cluster || "";
    $("schedule-namespace").value = target.namespace || "";
    $("schedule-workload").value = target.workload || "";
    $("schedule-kind").value = target.kind || "Deployment";
    $("schedule-replicas").value = "1";
    $("schedule-start").value = "09:00";
    $("schedule-end").value = "18:00";
    $("schedule-timezone").value = browserTimezone();
    $("schedule-enabled").checked = true;
    $("schedule-scale-zero").checked = true;
    $("schedule-remove").hidden = true;
    setDayPicker("schedule-days", [1, 2, 3, 4, 5]);
    updateSchedulePreview();
  }

  function editSchedule(id) {
    const schedule = (state.schedules || []).find(function (item) { return item.id === id; });
    if (!schedule) return;
    openActionForTarget({
      cluster: schedule.cluster,
      namespace: schedule.namespace,
      workload: schedule.workload,
      kind: schedule.kind || "Deployment",
      cpu: 0,
      ram: 0
    }, { editSchedule: true });
  }

  async function saveScheduleForm(event) {
    event.preventDefault();
    if (!actionState) {
      showError(new Error("Open a workload first."));
      return;
    }
    const schedule = {
      id: $("schedule-id").value,
      cluster: actionState.cluster || String($("schedule-cluster").value || "").trim(),
      namespace: actionState.namespace || String($("schedule-namespace").value || "").trim(),
      workload: actionState.workload || String($("schedule-workload").value || "").trim(),
      kind: actionState.kind || $("schedule-kind").value || "Deployment",
      replicas: Number($("schedule-replicas").value || 1),
      enabled: $("schedule-enabled").checked,
      scaleToZero: $("schedule-scale-zero").checked,
      operatingDays: selectedDays("schedule-days"),
      operatingStart: $("schedule-start").value || "09:00",
      operatingEnd: $("schedule-end").value || "18:00",
      operatingTimezone: String($("schedule-timezone").value || "UTC").trim() || "UTC"
    };
    if (!schedule.cluster || !schedule.namespace || !schedule.workload) {
      showError(new Error("Cluster, namespace and workload are required."));
      return;
    }
    if (!schedule.operatingDays.length) {
      showError(new Error("Select at least one operating day."));
      return;
    }
    try {
      await fetchJSON("/api/v1/settings/schedules", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(schedule)
      });
      await loadSchedules();
      closeScheduleEditor();
      hideError();
      setActionResult(true, "Schedule saved.");
    } catch (err) {
      showError(err);
    }
  }

  async function loadSchedules() {
    const data = await fetchJSON("/api/v1/settings/schedules");
    state.schedules = Array.isArray(data.schedules) ? data.schedules : [];
    renderSchedules();
    if (actionState) renderActionSchedule(scheduleForTarget(actionState));
  }

  async function deleteSchedule(id) {
    const schedule = (state.schedules || []).find(function (item) { return item.id === id; });
    if (!schedule) return;
    if (!window.confirm("Remove the schedule for " + schedule.namespace + "/" + schedule.workload + "?")) return;
    try {
      await fetchJSON("/api/v1/settings/schedules/" + encodeURIComponent(id), { method: "DELETE" });
      await loadSchedules();
      closeScheduleEditor();
      hideError();
    } catch (err) {
      showError(err);
    }
  }

  function bindLabelConfig() {
    const aliasForm = $("alias-form");
    if (aliasForm) {
      aliasForm.addEventListener("submit", function (event) {
        event.preventDefault();
        if (addLabelAlias($("alias-canonical").value, $("alias-sources").value)) {
          aliasForm.reset();
        }
      });
    }
    const exclusionForm = $("exclusion-form");
    if (exclusionForm) {
      exclusionForm.addEventListener("submit", function (event) {
        event.preventDefault();
        const dimension = $("exclusion-field").value;
        let field = dimension;
        if (dimension === "label") {
          const key = String($("exclusion-key").value || "").trim();
          if (!key) {
            setLabelConfigStatus("Label key is required", true);
            return;
          }
          field = "label:" + key;
        }
        if (addExclusion(field, $("exclusion-values").value)) {
          $("exclusion-values").value = "";
          if (dimension === "label") $("exclusion-key").value = "";
        }
      });
    }
    const field = $("exclusion-field");
    if (field) field.addEventListener("change", syncExclusionField);
    const save = $("labels-save");
    if (save) save.addEventListener("click", saveLabelConfig);
    const labelsBody = $("labels-body");
    if (labelsBody) {
      labelsBody.addEventListener("click", function (event) {
        const button = event.target.closest("[data-toggle-label]");
        if (button) toggleLabelKey(button.dataset.toggleLabel);
      });
    }
    const aliasList = $("alias-list");
    if (aliasList) {
      aliasList.addEventListener("click", function (event) {
        const button = event.target.closest("[data-remove-alias]");
        if (button) removeLabelAlias(Number(button.dataset.removeAlias));
      });
    }
    const exclusionList = $("exclusion-list");
    if (exclusionList) {
      exclusionList.addEventListener("click", function (event) {
        const button = event.target.closest("[data-remove-exclusion]");
        if (button) removeExclusionValue(Number(button.dataset.removeExclusion), Number(button.dataset.exclusionValue));
      });
    }
    const savingsForm = $("savings-assumptions-form");
    if (savingsForm) {
      savingsForm.addEventListener("input", markSavingsDirty);
      savingsForm.addEventListener("submit", function (event) { event.preventDefault(); });
    }
    const commitmentForm = $("commitment-form");
    if (commitmentForm) {
      commitmentForm.addEventListener("submit", function (event) {
        event.preventDefault();
        addCommitmentFromForm();
      });
    }
    const commitmentScope = $("commitment-scope");
    if (commitmentScope) commitmentScope.addEventListener("change", syncCommitmentScope);
    const commitmentList = $("commitment-list");
    if (commitmentList) {
      commitmentList.addEventListener("click", function (event) {
        const remove = event.target.closest("[data-remove-commitment]");
        if (remove) { removeCommitment(Number(remove.dataset.removeCommitment)); return; }
        const toggle = event.target.closest("[data-toggle-commitment]");
        if (toggle) toggleCommitment(Number(toggle.dataset.toggleCommitment));
      });
    }
    const savingsDays = $("savings-days");
    if (savingsDays) {
      savingsDays.addEventListener("click", function (event) {
        const button = event.target.closest("[data-day]");
        if (!button) return;
        button.classList.toggle("on");
        button.setAttribute("aria-pressed", button.classList.contains("on") ? "true" : "false");
        markSavingsDirty();
      });
    }
    const scheduleForm = $("schedule-form");
    if (scheduleForm) {
      scheduleForm.addEventListener("submit", saveScheduleForm);
      scheduleForm.addEventListener("input", updateSchedulePreview);
      scheduleForm.addEventListener("change", updateSchedulePreview);
    }
    const scheduleReset = $("schedule-reset");
    if (scheduleReset) scheduleReset.addEventListener("click", function () { resetScheduleForm(); hideError(); });
    const scheduleRemove = $("schedule-remove");
    if (scheduleRemove) scheduleRemove.addEventListener("click", function () { if ($("schedule-id").value) deleteSchedule($("schedule-id").value); });
    const scheduleToggle = $("action-schedule-edit");
    if (scheduleToggle) scheduleToggle.addEventListener("click", toggleScheduleEditor);
    const scheduleProvider = $("schedule-provider-btn");
    if (scheduleProvider) scheduleProvider.addEventListener("click", openArgoSettings);
    const scheduleList = $("schedule-list");
    if (scheduleList) {
      scheduleList.addEventListener("click", function (event) {
        const edit = event.target.closest("[data-edit-schedule]");
        if (edit) { editSchedule(edit.dataset.editSchedule); return; }
        const remove = event.target.closest("[data-remove-schedule]");
        if (remove) deleteSchedule(remove.dataset.removeSchedule);
      });
    }
    const scheduleDays = $("schedule-days");
    if (scheduleDays) {
      scheduleDays.addEventListener("click", function (event) {
        const button = event.target.closest("[data-day]");
        if (!button) return;
        button.classList.toggle("on");
        button.setAttribute("aria-pressed", button.classList.contains("on") ? "true" : "false");
        updateSchedulePreview();
      });
    }
    document.querySelectorAll("[data-schedule-preset]").forEach(function (button) {
      button.addEventListener("click", function () { applySchedulePreset(button.dataset.schedulePreset); });
    });
    resetScheduleForm();
    syncCommitmentScope();
    syncExclusionField();
  }

  function groupByLabel(key) {    const labels = {
      namespace: "namespaces",
      workload: "workloads",
      cluster: "clusters",
      node: "nodes",
      pod: "pods",
      "label:app": "apps"
    };
    return labels[key] || key;
  }

  function setKPI(name, value, sub) {
    const target = document.querySelector('[data-kpi="' + name + '"]');
    if (target) target.textContent = value;
    if (sub != null) {
      const subtitle = document.querySelector('[data-kpi="' + name + '_sub"]');
      if (subtitle) subtitle.textContent = sub;
    }
  }

  function showError(err) {
    const box = $("error");
    box.textContent = (err && err.message) ? err.message : String(err);
    box.hidden = false;
  }

  function hideError() {
    $("error").hidden = true;
  }

  async function fetchJSON(url, opts) {
    const options = Object.assign({ cache: "no-store" }, opts || {});
    const res = await fetch(url, options);
    if (!res.ok) {
      let detail = "";
      try {
        const body = await res.json();
        detail = body.error || body.detail || "";
      } catch (err) { /* ignore */ }
      throw new Error(res.status + " " + res.statusText + (detail ? " — " + detail : ""));
    }
    return res.json();
  }

  function markUpdated() {
    $("updated").textContent = "updated " + new Date().toLocaleTimeString();
  }

  function renderSummary(data) {
    state.currency = data.currency || state.currency;
    const rows = data.rows || [];
    let cpu = 0, ram = 0, pv = 0, network = 0;
    for (const row of rows) {
      cpu += Number(row.cpuCost || 0);
      ram += Number(row.ramCost || 0);
      pv += Number(row.pvCost || 0);
      network += Number(row.networkCost || 0) + Number(row.loadBalancerCost || 0);
    }
    if (data.totalCpu != null) cpu = Number(data.totalCpu || 0);
    if (data.totalRam != null) ram = Number(data.totalRam || 0);
    if (data.totalPv != null) pv = Number(data.totalPv || 0);
    if (data.totalNetwork != null) network = Number(data.totalNetwork || 0);
    const total = Number(data.totalCost || 0);
    const totalRows = Number(data.totalRows != null ? data.totalRows : rows.length);
    setKPI("total", money(total), totalRows + " " + groupByLabel(state.groupBy) + " · " + state.window);
    setKPI("cpu", money(cpu), "compute");
    setKPI("ram", money(ram), "working set");
    setKPI("pv", money(pv), "persistent volumes");
    setKPI("network", money(network), "egress + LB");
    renderTable(rows, total, totalRows);
  }

  function renderOverviewWaste(data) {
    if (!data) {
      setKPI("waste", "—", "waste data unavailable");
      return;
    }
    const waste = Number(data.totalWaste || 0);
    const spend = Number(data.totalSpend || 0);
    const share = spend > 0 ? waste / spend : 0;
    setKPI("waste", money(waste), pct(share) + " of spend · click for Waste");
  }

  function displayGroupValue(value) {
    if (value === "__idle__") return "Idle capacity";
    if (value === "__unallocated__") return "Unallocated";
    return value;
  }

  function rowLabel(groups) {
    const entries = Object.entries(groups || {});
    if (!entries.length) return "Total";
    return entries.map(function (entry) {
      return entry[1] === "" ? "(" + entry[0] + " empty)" : displayGroupValue(entry[1]);
    }).join(" / ");
  }

  function renderTable(rows, total, totalRows) {
    const body = $("breakdown-body");
    lastBreakdownRows = rows || [];
    const count = Number(totalRows != null ? totalRows : rows.length);
    $("breakdown-title").textContent = "By " + (state.groupBy.indexOf(":") >= 0 ? state.groupBy.replace("label:", "label ") : state.groupBy);
    $("breakdown-count").textContent = count + " rows · click to drill";
    renderPager("breakdown", count);
    renderSortHeaders("breakdown");
    if (!rows.length) {
      body.innerHTML = '<tr><td colspan="8" class="empty">No cost data for this window. Check the collector and OpenCost connectivity.</td></tr>';
      return;
    }
    const max = total > 0 ? total : rows.reduce(function (acc, r) { return acc + Number(r.totalCost || 0); }, 0);
    body.innerHTML = rows.map(function (row, index) {
      const share = max > 0 ? (Number(row.totalCost || 0) / max) * 100 : 0;
      const name = rowLabel(row.groups);
      const status = podStatusHTML(row.groups.cluster || state.cluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload);
      const canAct = !!actionTargetFromRow(row);
      const actionCell = canAct
        ? '<span class="row-actions"><button class="ghost mini history-btn" type="button" data-history-source="breakdown" data-history-idx="' + index + '">History</button><button class="ghost mini act-btn" type="button" data-act-source="breakdown" data-act-idx="' + index + '">Act</button></span>'
        : '<span class="dim" title="Group by cluster + workload to act">—</span>';
      return '<tr class="' + (state.groupBy === "pod" ? "" : "clickable") + '" data-idx="' + index + '">' +
        '<td><span class="cell-name"><span class="dot" style="opacity:' + (0.9 - Math.min(index, 8) * 0.07).toFixed(2) + '"></span>' + esc(name) + status + '</span></td>' +
        '<td class="num">' + esc(money(row.totalCost)) + '</td>' +
        '<td class="num dim">' + esc(money(row.cpuCost)) + '</td>' +
        '<td class="num dim">' + esc(money(row.ramCost)) + '</td>' +
        '<td class="num dim">' + esc(money(row.pvCost)) + '</td>' +
        '<td class="num dim">' + esc(money(Number(row.networkCost || 0) + Number(row.loadBalancerCost || 0))) + '</td>' +
        '<td><div class="share"><div class="share-track"><div class="share-fill" style="width:' + share.toFixed(1) + '%"></div></div><span class="share-val">' + share.toFixed(0) + '%</span></div></td>' +
        '<td class="action-cell col-actions-detail">' + actionCell + '</td>' +
        '</tr>';
    }).join("");
  }

  function renderClusters(clusters) {
    state.clusters = (clusters || []).map(function (c) { return c.cluster; }).filter(Boolean);
    setKPI("clusters", clusters.length, clusters.length === 1 ? "cluster reporting" : "clusters reporting");
    const select = $("cluster");
    const current = state.cluster;
    const options = ['<option value="">All clusters</option>'].concat(clusters.map(function (c) {
      return '<option value="' + esc(c.cluster) + '">' + esc(c.cluster) + '</option>';
    }));
    select.innerHTML = options.join("");
    if (current && clusters.some(function (c) { return c.cluster === current; })) {
      select.value = current;
    } else {
      select.value = "";
      state.cluster = "";
    }
  }

  function renderChart(rows) {
    lastChartRows = rows || [];
    drawChart(lastChartRows);
  }

  function formatBucket(ts) {
    const date = new Date(ts);
    if (state.window === "10m" || state.window === "1h" || state.window === "6h" || state.window === "24h") {
      return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    }
    return date.toLocaleDateString([], { month: "short", day: "numeric" });
  }

  function budgetDateLabel(ts) {
    if (!ts) return "period end";
    const date = new Date(ts);
    if (isNaN(date.getTime())) return "period end";
    return date.toLocaleDateString([], { month: "short", day: "numeric" });
  }

  function drawChart(rows) {
    const canvas = $("chart");
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    const rect = canvas.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.floor(rect.width * dpr));
    canvas.height = Math.max(1, Math.floor(rect.height * dpr));
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, rect.width, rect.height);
    const light = currentTheme() === "light";
    const palette = {
      text: light ? "#5a6b60" : "#5d7085",
      grid: light ? "rgba(23,62,46,0.10)" : "rgba(148,163,184,0.10)",
      line: light ? "#0f9e86" : "#2dd4bf",
      surface: light ? "#ffffff" : "#0a0f14",
      fillTop: light ? "rgba(15,158,134,0.22)" : "rgba(45,212,191,0.34)",
      fillBottom: light ? "rgba(15,158,134,0.02)" : "rgba(45,212,191,0.02)"
    };

    const buckets = new Map();
    for (const row of rows) {
      const t = new Date(row.bucket).getTime();
      if (!Number.isFinite(t)) continue;
      buckets.set(t, (buckets.get(t) || 0) + Number(row.totalCost || 0));
    }
    const points = Array.from(buckets.entries()).sort(function (a, b) { return a[0] - b[0]; });

    if (!points.length) {
      ctx.fillStyle = palette.text;
      ctx.font = "12px ui-monospace, monospace";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("No cost data for this window", rect.width / 2, rect.height / 2);
      $("chart-meta").textContent = "—";
      return;
    }

    const pad = { l: 60, r: 18, t: 18, b: 30 };
    const w = rect.width - pad.l - pad.r;
    const h = rect.height - pad.t - pad.b;
    const max = Math.max.apply(null, points.map(function (p) { return p[1]; }).concat([0.0001]));
    const x = function (i) { return points.length === 1 ? pad.l + w / 2 : pad.l + (i / (points.length - 1)) * w; };
    const y = function (v) { return pad.t + h - (v / max) * h; };

    ctx.strokeStyle = palette.grid;
    ctx.fillStyle = palette.text;
    ctx.font = "11px ui-monospace, monospace";
    ctx.textAlign = "right";
    ctx.textBaseline = "middle";
    for (let i = 0; i <= 4; i++) {
      const gv = max * (i / 4);
      const gy = y(gv);
      ctx.beginPath();
      ctx.moveTo(pad.l, gy);
      ctx.lineTo(pad.l + w, gy);
      ctx.stroke();
      ctx.fillText(money(gv, true), pad.l - 10, gy);
    }

    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    const step = Math.max(1, Math.ceil(points.length / 6));
    points.forEach(function (point, i) {
      if (i % step !== 0 && i !== points.length - 1) return;
      ctx.fillText(formatBucket(point[0]), x(i), pad.t + h + 9);
    });

    const gradient = ctx.createLinearGradient(0, pad.t, 0, pad.t + h);
    gradient.addColorStop(0, palette.fillTop);
    gradient.addColorStop(1, palette.fillBottom);
    ctx.beginPath();
    ctx.moveTo(x(0), y(points[0][1]));
    points.forEach(function (point, i) { if (i > 0) ctx.lineTo(x(i), y(point[1])); });
    ctx.lineTo(x(points.length - 1), pad.t + h);
    ctx.lineTo(x(0), pad.t + h);
    ctx.closePath();
    ctx.fillStyle = gradient;
    ctx.fill();

    ctx.beginPath();
    points.forEach(function (point, i) {
      const px = x(i), py = y(point[1]);
      if (i === 0) ctx.moveTo(px, py); else ctx.lineTo(px, py);
    });
    ctx.strokeStyle = palette.line;
    ctx.lineWidth = 2;
    ctx.lineJoin = "round";
    ctx.lineCap = "round";
    ctx.stroke();

    const radius = points.length > 60 ? 1.5 : 3;
    points.forEach(function (point, i) {
      ctx.beginPath();
      ctx.arc(x(i), y(point[1]), radius, 0, Math.PI * 2);
      ctx.fillStyle = palette.surface;
      ctx.fill();
      ctx.strokeStyle = palette.line;
      ctx.lineWidth = 2;
      ctx.stroke();
    });

    $("chart-meta").textContent = points.length + " buckets · peak " + money(max, true);
  }

  function formatTrees(value) {
    const n = Number(value || 0);
    return n.toFixed(n >= 100 ? 0 : 1) + " tree-yr";
  }

  const HISTORY_METRICS = {
    spend: {
      label: "Spend",
      title: "Spend over time",
      metric: function (row) { return Number(row.totalCost || 0); },
      format: function (value, compact) { return money(value, compact); },
      axis: function (value) { return money(value, true); }
    },
    carbon: {
      label: "Carbon",
      title: "Carbon over time",
      metric: function (row) {
        const kwh = Number(row.cpuUsageHours || 0) * 0.03 + (Number(row.ramUsageByteHours || 0) / 1e9) * 0.005;
        return kwh * 0.4;
      },
      format: function (value) { return formatMass(value); },
      axis: function (value) { return formatMass(value); }
    },
    cpu: {
      label: "CPU hours",
      title: "CPU usage over time",
      metric: function (row) { return Number(row.cpuUsageHours || 0); },
      format: function (value) { return Number(value || 0).toFixed(1) + " h"; },
      axis: function (value) { return Number(value || 0).toFixed(0) + "h"; }
    },
    ram: {
      label: "Memory",
      title: "Memory usage over time",
      metric: function (row) { return Number(row.ramUsageByteHours || 0) / 1e9; },
      format: function (value) { return Number(value || 0).toFixed(1) + " GB-h"; },
      axis: function (value) { return Number(value || 0).toFixed(0) + "GBh"; }
    }
  };

  const SERIES_COLORS_DARK = ["#2dd4bf", "#60a5fa", "#fbbf24", "#f472b6", "#a78bfa", "#34d399", "#fb7185", "#94a3b8"];
  const SERIES_COLORS_LIGHT = ["#0f9e86", "#2563eb", "#b7791f", "#db2777", "#7c3aed", "#059669", "#e11d48", "#64748b"];

  let historyGeom = null;
  let lastHistoryResponse = null;

  function seriesColor(index) {
    const palette = currentTheme() === "light" ? SERIES_COLORS_LIGHT : SERIES_COLORS_DARK;
    return palette[index % palette.length];
  }

  function hexToRgba(hex, alpha) {
    const value = hex.replace("#", "");
    const r = parseInt(value.slice(0, 2), 16);
    const g = parseInt(value.slice(2, 4), 16);
    const b = parseInt(value.slice(4, 6), 16);
    return "rgba(" + r + "," + g + "," + b + "," + alpha + ")";
  }

  function formatBucketFull(ts) {
    return new Date(ts).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  }

  function prepareHistory(rows) {
    const def = HISTORY_METRICS[state.historyMetric];
    const raw = new Map();
    const totals = new Map();
    for (const row of rows || []) {
      const t = new Date(row.bucket).getTime();
      if (!Number.isFinite(t)) continue;
      const name = rowLabel(row.groups) || "Total";
      const value = def.metric(row);
      if (!raw.has(t)) raw.set(t, new Map());
      const bucket = raw.get(t);
      bucket.set(name, (bucket.get(name) || 0) + value);
      totals.set(name, (totals.get(name) || 0) + value);
    }
    const ranked = Array.from(totals.entries()).sort(function (a, b) { return b[1] - a[1]; });
    const top = ranked.slice(0, 6).map(function (entry) { return entry[0]; });
    const topSet = new Set(top);
    const hasOther = ranked.length > top.length;
    const series = top.concat(hasOther ? ["Other"] : []);
    const points = Array.from(raw.entries()).sort(function (a, b) { return a[0] - b[0]; }).map(function (entry) {
      const values = {};
      for (const name of series) values[name] = 0;
      entry[1].forEach(function (value, name) {
        const target = topSet.has(name) ? name : "Other";
        values[target] = (values[target] || 0) + value;
      });
      const total = series.reduce(function (acc, name) { return acc + values[name]; }, 0);
      return { t: entry[0], values: values, total: total };
    });
    const seriesTotals = {};
    for (const name of series) {
      seriesTotals[name] = points.reduce(function (acc, point) { return acc + (point.values[name] || 0); }, 0);
    }
    return { def: def, series: series, points: points, seriesTotals: seriesTotals };
  }

  function visibleHistorySeries(data) {
    return data.series.filter(function (name) { return !state.historyHidden[name]; });
  }

  function renderHistory(data) {
    lastHistoryResponse = data;
    state.historyHover = null;
    $("history-tooltip").hidden = true;
    state.currency = data.currency || state.currency;
    const prepared = prepareHistory(data.rows || []);
    state.historyData = prepared;
    const def = prepared.def;
    const points = prepared.points;
    const total = points.reduce(function (acc, point) { return acc + point.total; }, 0);
    const from = new Date(data.from).getTime();
    const to = new Date(data.to).getTime();
    const hours = Number.isFinite(from) && Number.isFinite(to) ? Math.max(1, (to - from) / 36e5) : 24;
    const avgDay = total / (hours / 24);
    let peak = null;
    for (const point of points) {
      if (!peak || point.total > peak.total) peak = point;
    }
    const first = points.length ? points[0].total : 0;
    const last = points.length ? points[points.length - 1].total : 0;
    const change = points.length > 1 && first > 0 ? (last - first) / first : null;

    setText("history-total", def.format(total));
    setText("history-total-sub", def.label.toLowerCase() + " · " + state.window);
    setText("history-avg", def.format(avgDay));
    setText("history-peak", peak ? def.format(peak.total) : "—");
    setText("history-peak-sub", peak ? formatBucket(peak.t) : "no buckets yet");
    setText("history-change", change == null ? "—" : (change >= 0 ? "+" : "") + (change * 100).toFixed(0) + "%");
    setText("history-change-sub", points.length > 1 ? "first vs last bucket" : "needs two buckets");
    setText("history-forecast", def.format(avgDay * 30));
    setText("history-chart-title", def.title);
    setText("history-chart-meta", points.length + " buckets · " + prepared.series.length + " series");
    setText("history-donut-meta", def.label.toLowerCase() + " share");
    setText("history-donut-total", def.format(total));
    setText("history-donut-label", def.label.toLowerCase());

    const changeEl = $("history-change");
    if (changeEl) {
      changeEl.classList.toggle("mover-up", change != null && change > 0);
      changeEl.classList.toggle("mover-down", change != null && change < 0);
    }

    renderHistoryLegend(prepared);
    renderHistoryDonutLegend(prepared);
    renderHistoryMovers(prepared);
    drawHistoryChart();
    drawHistoryDonut();
  }

  function renderHistoryLegend(data) {
    const legend = $("history-legend");
    if (!legend) return;
    if (!data.series.length) {
      legend.innerHTML = "";
      return;
    }
    legend.innerHTML = data.series.map(function (name, index) {
      const off = state.historyHidden[name] ? " off" : "";
      return '<button type="button" class="legend-chip' + off + '" data-series="' + esc(name) + '" aria-pressed="' + (off ? "false" : "true") + '">' +
        '<i style="background:' + seriesColor(index) + '"></i>' +
        '<span>' + esc(name) + '</span>' +
        '<b>' + esc(data.def.format(data.seriesTotals[name], true)) + '</b>' +
        '</button>';
    }).join("");
  }

  function renderHistoryDonutLegend(data) {
    const legend = $("history-donut-legend");
    if (!legend) return;
    const total = data.series.reduce(function (acc, name) { return acc + (data.seriesTotals[name] || 0); }, 0);
    if (!data.series.length || total <= 0) {
      legend.innerHTML = '<div class="empty">No data for this range.</div>';
      return;
    }
    legend.innerHTML = data.series.map(function (name, index) {
      const value = data.seriesTotals[name] || 0;
      const share = (value / total) * 100;
      return '<div class="donut-row">' +
        '<i style="background:' + seriesColor(index) + '"></i>' +
        '<span class="dn" title="' + esc(name) + '">' + esc(name) + '</span>' +
        '<b>' + share.toFixed(0) + '%</b>' +
        '<span>' + esc(data.def.format(value, true)) + '</span>' +
        '</div>';
    }).join("");
  }

  function sparkline(values, color) {
    const width = 96, height = 24, pad = 2;
    const max = Math.max.apply(null, values.concat([0]));
    const min = Math.min.apply(null, values.concat([0]));
    const span = max - min || 1;
    const step = values.length > 1 ? (width - pad * 2) / (values.length - 1) : 0;
    const points = values.map(function (value, index) {
      const x = pad + step * index;
      const y = height - pad - ((value - min) / span) * (height - pad * 2);
      return x.toFixed(1) + "," + y.toFixed(1);
    }).join(" ");
    const last = values.length ? values[values.length - 1] : 0;
    const lastX = pad + step * (values.length - 1);
    const lastY = height - pad - ((last - min) / span) * (height - pad * 2);
    return '<svg class="spark" viewBox="0 0 ' + width + ' ' + height + '" aria-hidden="true">' +
      '<polyline points="' + points + '" fill="none" stroke="' + color + '" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>' +
      (values.length ? '<circle cx="' + lastX.toFixed(1) + '" cy="' + lastY.toFixed(1) + '" r="2.2" fill="' + color + '"/>' : "") +
      '</svg>';
  }

  function renderHistoryMovers(data) {
    const body = $("history-movers-body");
    if (!body) return;
    const points = data.points;
    if (points.length < 2) {
      setText("history-movers-meta", "needs at least two buckets");
      body.innerHTML = '<tr><td colspan="6" class="empty">Momentum appears once at least two time buckets are available.</td></tr>';
      return;
    }
    const split = Math.floor(points.length / 2);
    const secondCount = points.length - split;
    const total = points.reduce(function (acc, point) { return acc + point.total; }, 0);
    const movers = data.series.map(function (name, index) {
      let firstSum = 0, secondSum = 0;
      const values = points.map(function (point) {
        const value = point.values[name] || 0;
        return value;
      });
      values.forEach(function (value, i) { if (i < split) firstSum += value; else secondSum += value; });
      const first = split > 0 ? firstSum / split : 0;
      const second = secondCount > 0 ? secondSum / secondCount : 0;
      const delta = second - first;
      const pct = first > 0 ? delta / first : (second > 0 ? 1 : 0);
      return { name: name, index: index, first: first, second: second, delta: delta, pct: pct, values: values };
    }).filter(function (mover) {
      return Math.abs(mover.delta) > 1e-9 || mover.second > 0;
    }).sort(function (a, b) { return Math.abs(b.delta) - Math.abs(a.delta); });

    setText("history-movers-meta", movers.length + " series · " + split + "/" + secondCount + " buckets · avg per bucket");
    if (!movers.length) {
      body.innerHTML = '<tr><td colspan="6" class="empty">No movement detected in this range.</td></tr>';
      return;
    }
    body.innerHTML = movers.slice(0, 10).map(function (mover) {
      const share = total > 0 ? ((data.seriesTotals[mover.name] || 0) / total) * 100 : 0;
      const cls = mover.delta > 0 ? "mover-up" : (mover.delta < 0 ? "mover-down" : "");
      const sign = mover.delta > 0 ? "+" : "";
      const arrow = mover.delta > 0 ? "↑" : (mover.delta < 0 ? "↓" : "→");
      return '<tr>' +
        '<td><span class="cell-name"><span class="dot" style="background:' + seriesColor(mover.index) + '"></span>' + esc(mover.name) + '</span></td>' +
        '<td class="num dim">' + esc(data.def.format(mover.first)) + '</td>' +
        '<td class="num">' + esc(data.def.format(mover.second)) + '</td>' +
        '<td class="num ' + cls + '">' + arrow + " " + sign + esc(data.def.format(Math.abs(mover.delta))) + ' <small>' + (mover.pct * 100).toFixed(0) + '%</small></td>' +
        '<td>' + sparkline(mover.values, seriesColor(mover.index)) + '</td>' +
        '<td><div class="share"><div class="share-track"><div class="share-fill" style="width:' + share.toFixed(1) + '%"></div></div><span class="share-val">' + share.toFixed(0) + '%</span></div></td>' +
        '</tr>';
    }).join("");
  }

  function drawHistoryChart() {
    const canvas = $("history-chart");
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    const rect = canvas.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.floor(rect.width * dpr));
    canvas.height = Math.max(1, Math.floor(rect.height * dpr));
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, rect.width, rect.height);
    const light = currentTheme() === "light";
    const palette = {
      text: light ? "#5a6b60" : "#5d7085",
      grid: light ? "rgba(23,62,46,0.10)" : "rgba(148,163,184,0.10)",
      cursor: light ? "rgba(23,62,46,0.28)" : "rgba(226,232,240,0.30)",
      surface: light ? "#ffffff" : "#0a0f14"
    };
    const data = state.historyData;
    historyGeom = null;
    if (!data || !data.points.length) {
      ctx.fillStyle = palette.text;
      ctx.font = "12px ui-monospace, monospace";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("No history for this range", rect.width / 2, rect.height / 2);
      return;
    }
    const series = visibleHistorySeries(data);
    if (!series.length) {
      ctx.fillStyle = palette.text;
      ctx.font = "12px ui-monospace, monospace";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("All series hidden — toggle a legend chip", rect.width / 2, rect.height / 2);
      return;
    }
    const points = data.points;
    const pad = { l: 64, r: 16, t: 20, b: 30 };
    const w = Math.max(1, rect.width - pad.l - pad.r);
    const h = Math.max(1, rect.height - pad.t - pad.b);
    const totals = points.map(function (point) {
      return series.reduce(function (acc, name) { return acc + (point.values[name] || 0); }, 0);
    });
    const max = Math.max.apply(null, totals.concat([0.0001]));
    const x = function (index) {
      return points.length === 1 ? pad.l + w / 2 : pad.l + (index / (points.length - 1)) * w;
    };
    const y = function (value) { return pad.t + h - (value / max) * h; };

    ctx.strokeStyle = palette.grid;
    ctx.fillStyle = palette.text;
    ctx.font = "11px ui-monospace, monospace";
    ctx.textAlign = "right";
    ctx.textBaseline = "middle";
    for (let i = 0; i <= 4; i++) {
      const value = max * (i / 4);
      const gy = y(value);
      ctx.beginPath();
      ctx.moveTo(pad.l, gy);
      ctx.lineTo(pad.l + w, gy);
      ctx.stroke();
      ctx.fillText(data.def.axis(value), pad.l - 10, gy);
    }

    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    const step = Math.max(1, Math.ceil(points.length / 7));
    points.forEach(function (point, index) {
      if (index % step !== 0 && index !== points.length - 1) return;
      ctx.fillText(formatBucket(point.t), x(index), pad.t + h + 9);
    });

    if (points.length === 1) {
      const barWidth = Math.min(150, w * 0.42);
      let base = pad.t + h;
      series.forEach(function (name) {
        const colorIndex = data.series.indexOf(name);
        const value = points[0].values[name] || 0;
        const barHeight = (value / max) * h;
        ctx.fillStyle = hexToRgba(seriesColor(colorIndex), 0.82);
        ctx.fillRect(x(0) - barWidth / 2, base - barHeight, barWidth, Math.max(0, barHeight));
        base -= barHeight;
      });
      ctx.fillStyle = palette.text;
      ctx.font = "11px ui-monospace, monospace";
      ctx.textAlign = "right";
      ctx.fillText(data.def.format(totals[0]), x(0) - barWidth / 2 - 10, y(totals[0]));
    } else {
      let base = new Array(points.length).fill(pad.t + h);
      series.forEach(function (name) {
        const color = seriesColor(data.series.indexOf(name));
        const top = base.map(function (value, i) {
          return value - ((points[i].values[name] || 0) / max) * h;
        });
        ctx.beginPath();
        ctx.moveTo(x(0), base[0]);
        top.forEach(function (value, i) { ctx.lineTo(x(i), value); });
        for (let i = points.length - 1; i >= 0; i--) ctx.lineTo(x(i), base[i]);
        ctx.closePath();
        ctx.fillStyle = hexToRgba(color, 0.26);
        ctx.fill();
        ctx.beginPath();
        top.forEach(function (value, i) {
          if (i === 0) ctx.moveTo(x(i), value); else ctx.lineTo(x(i), value);
        });
        ctx.strokeStyle = color;
        ctx.lineWidth = 1.6;
        ctx.lineJoin = "round";
        ctx.lineCap = "round";
        ctx.stroke();
        base = top;
      });
    }

    if (state.historyHover != null && state.historyHover >= 0 && state.historyHover < points.length) {
      const hx = x(state.historyHover);
      ctx.strokeStyle = palette.cursor;
      ctx.lineWidth = 1;
      ctx.setLineDash([4, 4]);
      ctx.beginPath();
      ctx.moveTo(hx, pad.t);
      ctx.lineTo(hx, pad.t + h);
      ctx.stroke();
      ctx.setLineDash([]);
      let base = pad.t + h;
      series.forEach(function (name) {
        const value = points[state.historyHover].values[name] || 0;
        const top = base - (value / max) * h;
        ctx.beginPath();
        ctx.arc(hx, top, 3, 0, Math.PI * 2);
        ctx.fillStyle = seriesColor(data.series.indexOf(name));
        ctx.fill();
        ctx.strokeStyle = palette.surface;
        ctx.lineWidth = 2;
        ctx.stroke();
        base = top;
      });
    }

    historyGeom = { points: points, x: x, pad: pad, width: w };
  }

  function drawHistoryDonut() {
    const canvas = $("history-donut");
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    const rect = canvas.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.floor(rect.width * dpr));
    canvas.height = Math.max(1, Math.floor(rect.height * dpr));
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, rect.width, rect.height);
    const light = currentTheme() === "light";
    const data = state.historyData;
    if (!data || !data.series.length) return;
    const total = data.series.reduce(function (acc, name) { return acc + (data.seriesTotals[name] || 0); }, 0);
    if (total <= 0) return;
    const cx = rect.width / 2;
    const cy = rect.height / 2;
    const outer = Math.max(20, Math.min(rect.width, rect.height) / 2 - 6);
    const inner = outer * 0.63;
    let angle = -Math.PI / 2;
    data.series.forEach(function (name, index) {
      const value = data.seriesTotals[name] || 0;
      if (value <= 0) return;
      const span = (value / total) * Math.PI * 2;
      const gap = data.series.length > 1 ? Math.min(0.025, span / 6) : 0;
      ctx.beginPath();
      ctx.arc(cx, cy, outer, angle + gap, angle + span - gap);
      ctx.arc(cx, cy, inner, angle + span - gap, angle + gap, true);
      ctx.closePath();
      ctx.fillStyle = seriesColor(index);
      ctx.fill();
      angle += span;
    });
    ctx.beginPath();
    ctx.arc(cx, cy, inner - 1, 0, Math.PI * 2);
    ctx.fillStyle = light ? "#ffffff" : "#0a0f14";
    ctx.fill();
  }

  function showHistoryTooltip(event, index) {
    const tooltip = $("history-tooltip");
    const canvas = $("history-chart");
    if (!tooltip || !canvas || !state.historyData || !historyGeom) return;
    const point = state.historyData.points[index];
    if (!point) return;
    const series = visibleHistorySeries(state.historyData);
    const rows = series.map(function (name) {
      const colorIndex = state.historyData.series.indexOf(name);
      return '<div class="tt-row"><span><i style="background:' + seriesColor(colorIndex) + '"></i>' + esc(name) + '</span><b>' + esc(state.historyData.def.format(point.values[name] || 0)) + '</b></div>';
    }).join("");
    tooltip.innerHTML = '<div class="tt-time">' + esc(formatBucketFull(point.t)) + '</div>' + rows +
      '<div class="tt-row total"><span>Total</span><b>' + esc(state.historyData.def.format(point.total)) + '</b></div>';
    const wrap = canvas.parentElement.getBoundingClientRect();
    const left = Math.max(110, Math.min(wrap.width - 110, event.clientX - wrap.left));
    tooltip.hidden = false;
    const height = tooltip.offsetHeight || 140;
    let top = event.clientY - wrap.top + 12;
    if (top + height > wrap.height - 6) {
      top = event.clientY - wrap.top - height - 12;
    }
    top = Math.max(6, Math.min(top, wrap.height - height - 6));
    tooltip.style.left = left + "px";
    tooltip.style.top = top + "px";
  }

  function historyNearestIndex(event) {
    if (!historyGeom || !historyGeom.points.length) return null;
    const canvas = $("history-chart");
    if (!canvas) return null;
    const rect = canvas.getBoundingClientRect();
    const px = event.clientX - rect.left;
    const count = historyGeom.points.length;
    if (count === 1) return 0;
    const ratio = (px - historyGeom.pad.l) / historyGeom.width;
    const index = Math.round(ratio * (count - 1));
    return Math.max(0, Math.min(count - 1, index));
  }

  function renderBudgets(budgets) {
    $("budget-count").textContent = budgets.length + " defined";
    const list = $("budget-list");
    if (!budgets.length) {
      list.innerHTML = '<div class="empty">No budgets yet. Add one above to start tracking.</div>';
      hideClientPager("budgets");
      return;
    }
    paginateClient("budgets", list, budgets, function (pageBudgets) {
    list.innerHTML = pageBudgets.map(function (b) {
      const scope = b.scopeType === "global" ? "all clusters" : b.scopeType + " · " + b.scopeValue;
      const amount = Number(b.amount || 0);
      const spent = Number(b.spent || 0);
      const remaining = amount - spent;
      const ratio = Math.max(0, Number(b.ratio || 0));
      const projected = Number(b.projected == null ? spent : b.projected);
      const projectedRatio = Math.max(0, Number(b.projectedRatio || 0));
      const status = b.status || "ok";
      const statusLabel = status === "critical" ? "over" : (status === "warning" ? "watch" : "ok");
      const width = Math.min(100, ratio * 100);
      const projectedWidth = Math.min(100, projectedRatio * 100);
      const projectedOver = projectedRatio >= 1;
      const showProjection = b.period !== "rolling30d" && projected > 0;
      let warnRatio = Number(b.warnRatio || 0.8);
      if (warnRatio <= 0 || warnRatio > 1) warnRatio = 0.8;
      const warnPct = Math.round(warnRatio * 100);
      const end = budgetDateLabel(b.periodEnd);
      const elapsedPct = Math.round(Math.max(0, Math.min(1, Number(b.elapsedRatio || 0))) * 100);
      const periodNoun = b.period === "daily" ? "day" : (b.period === "monthly" ? "month" : "period");
      const side = remaining < 0
        ? '<span class="li-amount over">' + esc(money(-remaining, false, b.currency)) + ' over</span>'
        : '<span class="li-amount left">' + esc(money(remaining, false, b.currency)) + ' left</span>';
      let projection;
      if (b.period === "rolling30d") {
        projection = "Spent to date · rolling 30-day window · no forecast";
      } else {
        projection = "Forecast: " + money(projected, false, b.currency) + " by " + end + " (" + (projectedRatio * 100).toFixed(0) + "% of budget) · " + elapsedPct + "% of " + periodNoun + " elapsed";
      }
      return '<div class="list-item budget-item">' +
        '<div class="li-main">' +
        '<div class="li-title">' + esc(b.name) +
        ' <span class="badge ' + esc(status) + '">' + esc(statusLabel) + '</span>' +
        ' <span class="badge">' + esc(b.period) + '</span></div>' +
        '<div class="li-sub"><b>' + esc(money(spent, false, b.currency)) + '</b> of ' + esc(money(amount, false, b.currency)) + ' spent · ' + esc(scope) + ' · ' + (ratio * 100).toFixed(0) + '%</div>' +
        '<div class="budget-track" title="' + esc((ratio * 100).toFixed(1) + "% spent · warning at " + warnPct + '% (' + money(amount * warnRatio, false, b.currency) + ')') + '">' +
        '<div class="budget-fill ' + esc(status) + '" style="width:' + width.toFixed(1) + '%"></div>' +
        '<span class="budget-warn" style="left:' + (warnRatio * 100).toFixed(1) + '%" title="Warning at ' + warnPct + '% · ' + esc(money(amount * warnRatio, false, b.currency)) + '"></span>' +
        (showProjection ? '<span class="budget-proj' + (projectedOver ? ' over' : '') + '" style="left:' + projectedWidth.toFixed(1) + '%" title="Forecast: ' + esc((projectedRatio * 100).toFixed(0)) + '% of budget"></span>' : '') +
        '</div>' +
        '<div class="li-sub budget-projection' + (projectedOver ? ' over' : '') + '" title="Linear forecast from spend so far and elapsed time in the current period. Not an actual forecast model.">' + esc(projection) + '</div>' +
        '</div>' +
        '<div class="li-side">' +
        side +
        '<button class="icon-btn" data-del="' + esc(b.id) + '" title="Delete budget" aria-label="Delete budget">×</button>' +
        '</div></div>';
    }).join("");
    });
  }
  function renderAlerts(alerts) {
    $("alert-count").textContent = alerts.length + " recent";
    const list = $("alert-list");
    if (!alerts.length) {
      list.innerHTML = '<div class="empty">No alerts fired. All budgets within range.</div>';
      hideClientPager("alerts");
      return;
    }
    paginateClient("alerts", list, alerts, function (pageAlerts) {
    list.innerHTML = pageAlerts.map(function (a) {
      const fired = new Date(a.firedAt);
      const when = Number.isFinite(fired.getTime()) ? fired.toLocaleString() : "";
      return '<div class="list-item">' +
        '<div class="li-main">' +
        '<div class="li-title">' + esc(a.name) + ' <span class="badge ' + esc(a.severity) + '">' + esc(a.severity) + '</span></div>' +
        '<div class="li-sub">' + esc(a.scopeType + " · " + a.scopeValue) + ' · ' + esc(when) + '</div>' +
        '</div>' +
        '<div class="li-side"><span class="li-amount">' + esc(money(a.spent)) + ' / ' + esc(money(a.amount)) + '</span></div>' +
        '</div>';
    }).join("");
    });
  }

  function renderEfficiency(data) {
    state.currency = data.currency || state.currency;
    const rows = data.rows || [];
    lastEfficiencyRows = rows;
    const from = new Date(data.from).getTime();
    const to = new Date(data.to).getTime();
    const hours = Math.max(1, (to - from) / 36e5);
    const workloadWaste = data.nonStorageWaste != null
      ? Number(data.nonStorageWaste || 0)
      : Math.max(0, Number(data.totalWaste || 0) - Number(data.pvWasteCost || 0));
    setText("eff-waste", money(workloadWaste));
    const workloadEfficiency = data.workloadEfficiency != null ? data.workloadEfficiency : data.totalEfficiency;
    setEffValue("eff-total-eff", data.overallEfficiency != null ? data.overallEfficiency : data.totalEfficiency);
    const totalSpend = Number(data.totalSpend || 0);
    const idleShare = totalSpend > 0 ? Number(data.idleCost || 0) / totalSpend : 0;
    const unallocatedShare = totalSpend > 0 ? Number(data.unallocatedCost || 0) / totalSpend : 0;
    let overallSub = "workload " + pct(workloadEfficiency);
    if (idleShare > 0.005) overallSub += " · idle " + pct(idleShare) + " of spend";
    if (unallocatedShare > 0.005) overallSub += " · unallocated " + pct(unallocatedShare);
    if (idleShare <= 0.005 && unallocatedShare <= 0.005) overallSub += " · all spend allocated";
    setText("eff-overall-sub", overallSub);
    setEffValue("eff-cpu", data.cpuEfficiency);
    setEffValue("eff-ram", data.ramEfficiency);
    setText("eff-idle", money(data.idleCost));
    setText("eff-unalloc", money(data.unallocatedCost));
    const pvWaste = data.pvWaste || [];
    const pvTotalRows = Number(data.pvWasteCount != null ? data.pvWasteCount : pvWaste.length);
    let pvCapacity = Number(data.pvWasteCapacityBytes != null ? data.pvWasteCapacityBytes : 0);
    let pvMonthly = Number(data.pvWasteMonthlyCost != null ? data.pvWasteMonthlyCost : 0);
    if (data.pvWasteCapacityBytes == null || data.pvWasteMonthlyCost == null) {
      for (const volume of pvWaste) {
        if (data.pvWasteCapacityBytes == null) pvCapacity += Number(volume.capacityBytes || 0);
        if (data.pvWasteMonthlyCost == null) pvMonthly += Number(volume.monthlyCost || 0);
      }
    }
    setText("eff-pv-waste", money(pvMonthly));
    setText("eff-pv-count", pvTotalRows);
    setText("eff-pv-capacity", formatBytes(pvCapacity));
    setText("eff-pv-waste-meta", pvTotalRows + " claims · " + formatBytes(pvCapacity));
    renderPager("effPvs", pvTotalRows);
    renderSortHeaders("effPvs");
    const pvWasteBody = $("eff-pv-waste-body");
    if (pvWasteBody) {
      if (!pvWaste.length) {
        const message = state.pvWasteQuery
          ? 'No unmounted PVCs match “' + esc(state.pvWasteQuery) + '”.'
          : 'No unmounted PVCs in this window.';
        pvWasteBody.innerHTML = '<tr><td colspan="6" class="empty">' + message + '</td></tr>';
      } else {
        pvWasteBody.innerHTML = pvWaste.map(function (volume) {
          return '<tr>' +
            '<td><span class="cell-name">' + esc(volume.claimName) + '</span></td>' +
            '<td class="dim">' + esc(volume.namespace) + '</td>' +
            '<td class="dim mono">' + esc(volume.pv || "—") + '</td>' +
            '<td class="dim">' + esc(volume.storageClass || "—") + '</td>' +
            '<td class="num dim">' + esc(formatBytes(volume.capacityBytes || 0)) + '</td>' +
            '<td class="num waste-col">' + esc(money(volume.monthlyCost)) + '</td>' +
            '</tr>';
        }).join("");
      }
    }
    const totalRows = Number(data.totalRows != null ? data.totalRows : rows.length);
    const coverage = coverageText(data, hours);
    setText("eff-count", totalRows + " rows" + (coverage ? " · " + coverage : "") + " · click to drill");
    renderPager("efficiency", totalRows);
    renderSortHeaders("efficiency");
    const body = $("efficiency-body");
    if (!body) return;
    const foot = $("efficiency-foot");
    if (foot) foot.innerHTML = "";
    if (!rows.length) {
      body.innerHTML = '<tr><td colspan="11" class="empty">No allocation data for this window and filter.</td></tr>';
      return;
    }
    body.innerHTML = rows.map(function (row, index) {
      const rowHours = Number(row.coverageHours || hours) || hours;
      const rowCluster = row.groups.cluster || fallbackCluster();
      const managed = deliveryManagedFor(rowCluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload);
      const canAct = !!(row.groups && row.groups.workload && rowCluster);
      const badges = deliveryBadgesHTML("efficiency", index, managed);
      const status = podStatusHTML(rowCluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload);
      const actionCell = canAct
        ? '<span class="row-actions"><button class="ghost mini history-btn" type="button" data-history-source="efficiency" data-history-idx="' + index + '">History</button><button class="ghost mini act-btn" type="button" data-act-source="efficiency" data-act-idx="' + index + '">Act</button></span>'
        : '<span class="dim" title="Group by cluster + workload to act">—</span>';
      return '<tr class="' + (state.groupBy === "pod" ? "" : "clickable") + '" data-idx="' + index + '">' +
        '<td><span class="cell-name">' + esc(rowLabel(row.groups)) + badges + status + '</span></td>' +
        '<td class="num">' + esc(money(row.totalCost)) + '</td>' +
        '<td class="num waste-col">' + esc(money(row.wasteCost)) + '</td>' +
        '<td class="num dim col-detail">' + esc(formatCores(row.cpuRequestHours / rowHours)) + '</td>' +
        '<td class="num dim col-detail">' + esc(formatCores(row.cpuUsageHours / rowHours)) + '</td>' +
        '<td class="num dim col-detail">' + esc(formatBytes(row.ramRequestByteHours / rowHours)) + '</td>' +
        '<td class="num dim col-detail">' + esc(formatBytes(row.ramUsageByteHours / rowHours)) + '</td>' +
        '<td class="num">' + effBar(row.cpuEfficiency) + '</td>' +
        '<td class="num">' + effBar(row.ramEfficiency) + '</td>' +
        '<td>' + effBar(row.totalEfficiency) + '</td>' +
        '<td class="action-cell">' + actionCell + '</td>' +
        '</tr>';
    }).join("");
    if (foot) {
      const cents = function (value) { return Math.round(Number(value || 0) * 100) / 100; };
      const idleCost = cents(data.idleCost);
      const unallocatedCost = cents(data.unallocatedCost);
      const totalSpend = cents(data.totalSpend);
      const nonStorageWaste = cents(data.nonStorageWaste);
      const rowsSpend = rows.reduce(function (sum, row) { return sum + cents(row.totalCost); }, 0);
      const rowsWaste = rows.reduce(function (sum, row) { return sum + cents(row.wasteCost); }, 0);
      const allRowsVisible = rows.length >= totalRows;
      const spendDelta = allRowsVisible ? cents(totalSpend - (rowsSpend + idleCost + unallocatedCost)) : 0;
      const wasteDelta = allRowsVisible ? cents(nonStorageWaste - (rowsWaste + idleCost + unallocatedCost)) : 0;
      const dashCells = '<td class="num dim col-detail">—</td><td class="num dim col-detail">—</td><td class="num dim col-detail">—</td><td class="num dim col-detail">—</td><td class="num dim">—</td><td class="num dim">—</td><td class="num dim">—</td><td class="action-cell dim">—</td>';
      const extraRows = [];
      if (idleCost > 0) {
        extraRows.push('<tr class="waste-extra-row">' +
          '<td><span class="cell-name" title="Unused capacity, not attributable to a workload">Idle capacity</span></td>' +
          '<td class="num">' + esc(money(idleCost)) + '</td>' +
          '<td class="num waste-col">' + esc(money(idleCost)) + '</td>' +
          dashCells + '</tr>');
      }
      if (unallocatedCost > 0) {
        extraRows.push('<tr class="waste-extra-row">' +
          '<td><span class="cell-name" title="Spend outside workloads">Unallocated</span></td>' +
          '<td class="num">' + esc(money(unallocatedCost)) + '</td>' +
          '<td class="num waste-col">' + esc(money(unallocatedCost)) + '</td>' +
          dashCells + '</tr>');
      }
      if (spendDelta !== 0 || wasteDelta !== 0) {
        extraRows.push('<tr class="waste-extra-row">' +
          '<td><span class="cell-name" title="Adjustment so the displayed rows sum to the exact total">Rounding</span></td>' +
          '<td class="num">' + esc(money(spendDelta)) + '</td>' +
          '<td class="num waste-col">' + esc(money(wasteDelta)) + '</td>' +
          dashCells + '</tr>');
      }
      extraRows.push('<tr class="waste-total-row">' +
        '<td title="Totals cover every row in this query, not just the current page">' + (allRowsVisible ? 'Total' : 'Total (all ' + totalRows + ' rows)') + '</td>' +
        '<td class="num">' + esc(money(totalSpend)) + '</td>' +
        '<td class="num waste-col">' + esc(money(nonStorageWaste)) + '</td>' +
        dashCells + '</tr>');
      foot.innerHTML = extraRows.join("");
    }
  }

  function renderNodes(data) {
    state.currency = data.currency || state.currency;
    const nodes = data.nodes || [];
    let total = 0, pods = 0;
    for (const node of nodes) {
      total += Number(node.totalCost || 0);
      pods += Number(node.podCount || 0);
    }
    if (data.totalCost != null) total = Number(data.totalCost || 0);
    if (data.totalPods != null) pods = Number(data.totalPods || 0);
    const totalRows = Number(data.totalRows != null ? data.totalRows : nodes.length);
    setText("assets-count", totalRows);
    setText("assets-cost", money(total));
    setText("assets-pods", pods);
    setText("assets-meta", totalRows + " nodes · click to inspect");
    renderPager("assets", totalRows);
    renderSortHeaders("assets");
    const body = $("assets-body");
    if (!body) return;
    if (!nodes.length) {
      body.innerHTML = '<tr><td colspan="8" class="empty">No node assets for this window.</td></tr>';
      return;
    }
    body.innerHTML = nodes.map(function (node) {
      return '<tr>' +
        '<td><span class="cell-name">' + esc(node.node) + '</span></td>' +
        '<td class="dim">' + esc(node.cluster) + '</td>' +
        '<td class="num">' + esc(String(node.podCount || 0)) + '</td>' +
        '<td class="num">' + esc(money(node.totalCost)) + '</td>' +
        '<td class="num dim">' + esc(money(node.cpuCost)) + '</td>' +
        '<td class="num dim">' + esc(money(node.ramCost)) + '</td>' +
        '<td class="num">' + effBar(node.cpuEfficiency) + '</td>' +
        '<td>' + effBar(node.ramEfficiency) + '</td>' +
        '</tr>';
    }).join("");
  }

  function renderPVs(data) {
    state.currency = data.currency || state.currency;
    const volumes = data.pvs || [];
    let total = 0;
    for (const volume of volumes) total += Number(volume.cost || 0);
    if (data.totalCost != null) total = Number(data.totalCost || 0);
    const totalRows = Number(data.totalRows != null ? data.totalRows : volumes.length);
    const usageVolumes = Number(data.usageVolumes || 0);
    const usedBytes = Number(data.totalUsedBytes || 0);
    const usageCapacity = Number(data.totalUsageCapacityBytes || 0);
    const warnings = data.usageWarnings || [];
    setText("pvs-count", totalRows);
    setText("pvs-cost", moneyFine(total));
    setText("pvs-capacity", formatBytes(data.totalCapacityBytes || 0));
    setText("pvs-used", usageVolumes > 0 ? formatBytes(usedBytes) : "—");
    setText("pvs-used-sub", usageVolumes > 0 ? usageVolumes + " volumes with stats" : "kubelet volume stats unavailable");
    setText("pvs-usage", usageCapacity > 0 ? pct(usedBytes / usageCapacity) : "—");
    setText("pvs-usage-sub", usageCapacity > 0 ? formatBytes(usedBytes) + " / " + formatBytes(usageCapacity) : "used / capacity");
    const usedEl = $("pvs-used");
    if (usedEl) usedEl.title = warnings.length ? warnings.join(" · ") : "Actual usage reported by kubelet_volume_stats_*.";
    const usageEl = $("pvs-usage");
    if (usageEl) usageEl.title = warnings.length ? warnings.join(" · ") : "Actual usage reported by kubelet_volume_stats_*.";
    setText("pvs-meta", totalRows + " volumes · " + formatBytes(data.totalByteHours || 0) + " byte-hours");
    renderPager("pvs", totalRows);
    renderSortHeaders("pvs");
    const body = $("pvs-body");
    if (!body) return;
    if (!volumes.length) {
      body.innerHTML = '<tr><td colspan="10" class="empty">No persistent volumes for this window.</td></tr>';
      return;
    }
    body.innerHTML = volumes.map(function (volume) {
      const claim = volume.claimName || "—";
      const namespace = volume.claimNamespace || volume.namespace || "—";
      const capacity = Number(volume.capacityBytes || 0) > 0 ? formatBytes(volume.capacityBytes) : "—";
      const used = volume.usageAvailable ? formatBytes(volume.usedBytes) : "—";
      const usage = volume.usageAvailable ? usageBar(volume.usageRatio) : '<span class="dim">—</span>';
      return '<tr>' +
        '<td><span class="cell-name">' + esc(claim) + '</span></td>' +
        '<td class="dim">' + esc(namespace) + '</td>' +
        '<td class="dim mono">' + esc(volume.pv) + '</td>' +
        '<td class="dim">' + esc(volume.cluster) + '</td>' +
        '<td class="dim">' + esc(volume.storageClass || "—") + '</td>' +
        '<td class="num">' + esc(String(volume.podCount || 0)) + '</td>' +
        '<td class="num dim">' + esc(capacity) + '</td>' +
        '<td class="num dim">' + esc(used) + '</td>' +
        '<td>' + usage + '</td>' +
        '<td class="num">' + esc(moneyFine(volume.cost)) + '</td>' +
        '</tr>';
    }).join("");
  }

  function renderSavings(data) {
    state.currency = data.currency || state.currency;
    const rows = data.recommendations || [];
    lastSavingsRows = rows;
    setText("savings-total", money(data.totalMonthlySavings));
    setText("savings-idle", money(data.idleMonthlySavings));
    setText("savings-cost", money(data.totalCost));
    const savingsHours = Number(data.windowHours || 0);
    const savingsCoverage = coverageText(data, savingsHours);
    setText("savings-window", savingsHours > 0 ? formatHourSpan(savingsHours) + " window" + (savingsCoverage ? " · " + savingsCoverage : "") : "—");
    const pvWaste = data.pvWaste || [];
    let pvCapacity = 0;
    for (const volume of pvWaste) pvCapacity += Number(volume.capacityBytes || 0);
    setText("savings-pv", money(data.pvWasteMonthlySavings || 0));
    const idleCpu = Number(state.savingsSettings.abandonedCpuThresholdCores || 0);
    const idleRam = Number(state.savingsSettings.abandonedRamThresholdBytes || 0);
    setText("savings-note", "Monthly potential = rightsizing + abandoned workloads + unmounted PVCs. Abandoned = average CPU usage below " + idleCpu.toFixed(3) + " cores and RAM usage below " + formatBytes(idleRam) + " over the selected window; its full cost is counted as savings. Unused cluster capacity is shown separately because a workload resize cannot reclaim it.");
    setText("savings-pv-meta", pvWaste.length + " claims · " + formatBytes(pvCapacity));
    const pvBody = $("savings-pv-body");
    if (pvBody) {
      if (!pvWaste.length) {
        pvBody.innerHTML = '<tr><td colspan="5" class="empty">No unmounted PVCs in this window.</td></tr>';
        const pager = $("savingsPv-pager");
        if (pager) { pager.hidden = true; pager.innerHTML = ""; }
      } else {
        paginateClient("savingsPv", pvBody.closest(".table-wrap"), pvWaste, function (pageWaste) {
        pvBody.innerHTML = pageWaste.map(function (volume) {
          return '<tr>' +
            '<td><span class="cell-name">' + esc(volume.claimName) + '</span></td>' +
            '<td class="dim">' + esc(volume.namespace) + '</td>' +
            '<td class="dim">' + esc(volume.storageClass || "—") + '</td>' +
            '<td class="num dim">' + esc(formatBytes(volume.capacityBytes || 0)) + '</td>' +
            '<td class="num waste-col">' + esc(money(volume.monthlyCost)) + '</td>' +
            '</tr>';
        }).join("");
        });
      }
    }
    const commitments = data.commitments || [];
    setText("savings-commitments-meta", commitments.length + " configured");
    const commitmentsBody = $("savings-commitments-body");
    if (commitmentsBody) {
      if (!commitments.length) {
        commitmentsBody.innerHTML = '<tr><td colspan="6" class="empty">No savings plans configured. Add one in Config → Savings plans.</td></tr>';
        const pager = $("savingsCommitments-pager");
        if (pager) { pager.hidden = true; pager.innerHTML = ""; }
      } else {
        paginateClient("savingsCommitments", commitmentsBody.closest(".table-wrap"), commitments, function (pageCommitments) {
        commitmentsBody.innerHTML = pageCommitments.map(function (c) {
          const dates = [c.startDate, c.endDate].filter(Boolean).join(" → ") || "no end date";
          const scope = c.scopeType === "global" ? "global" : c.scopeType + " · " + (c.scopeValue || "");
          return '<tr>' +
            '<td><span class="cell-name">' + esc(c.name) + '</span></td>' +
            '<td><span class="tag">' + esc(String(c.provider || "custom").toUpperCase()) + '</span></td>' +
            '<td class="dim">' + esc(scope) + '</td>' +
            '<td class="num">' + esc(Number(c.discountPercent || 0).toFixed(2) + "%") + '</td>' +
            '<td class="dim">' + esc(dates) + '</td>' +
            '<td><span class="state-badge ' + (c.active ? "visible" : "hidden") + '">' + (c.active ? "active" : "inactive") + '</span></td>' +
            '</tr>';
        }).join("");
        });
      }
    }
    const totalRows = Number(data.totalRows != null ? data.totalRows : rows.length);
    setText("savings-count", totalRows + " actions · click to inspect");
    renderPager("savings", totalRows);
    renderSortHeaders("savings");
    const body = $("savings-body");
    if (!body) return;
    if (!rows.length) {
      body.innerHTML = '<tr><td colspan="9" class="empty">No oversized workloads detected in this window.</td></tr>';
      return;
    }
    body.innerHTML = rows.map(function (rec, index) {
      const name = [rec.cluster, rec.namespace, rec.workload].filter(Boolean).join(" / ");
      const managed = deliveryManagedFor(rec.cluster, rec.namespace, rec.workloadKind, rec.workload);
      const badges = deliveryBadgesHTML("savings", index, managed);
      const status = podStatusHTML(rec.cluster, rec.namespace, rec.workloadKind, rec.workload);
      const typeLabel = recommendationTypeLabel(rec.type);
      const typeTitle = recommendationTypeTitle(rec.type);
      return '<tr class="clickable" data-idx="' + index + '">' +
        '<td><span class="cell-name">' + esc(name) + badges + status + '</span></td>' +
        '<td><span class="tag ' + esc(rec.type) + '" title="' + esc(typeTitle) + '">' + esc(typeLabel) + '</span></td>' +
        '<td class="num dim">' + esc(formatCores(rec.currentCpuCores)) + '</td>' +
        '<td class="num dim col-detail">' + esc(formatCores(rec.usageCpuCores)) + '</td>' +
        '<td class="num dim">' + esc(formatBytes(rec.currentRamBytes)) + '</td>' +
        '<td class="num dim col-detail">' + esc(formatBytes(rec.usageRamBytes)) + '</td>' +
        '<td class="num dim">' + esc(money(rec.windowCost)) + '</td>' +
        '<td class="num waste-col">' + esc(money(rec.monthlySavings)) + '</td>' +
        '<td class="action-cell"><span class="row-actions"><button class="ghost mini history-btn" type="button" data-history-source="savings" data-history-idx="' + index + '">History</button><button class="ghost mini act-btn" type="button" data-act-source="savings" data-act-idx="' + index + '">Act</button></span></td>' +
        '</tr>';
    }).join("");
  }


  function signedCores(value) {
    const n = Number(value || 0);
    if (Math.abs(n) < 1e-9) return "—";
    return (n > 0 ? "" : "-") + formatCores(Math.abs(n));
  }

  function signedBytes(value) {
    const n = Number(value || 0);
    if (Math.abs(n) < 1) return "—";
    return (n > 0 ? "" : "-") + formatBytes(Math.abs(n));
  }

  function renderRealizedSavings(data) {
    state.currency = data.currency || state.currency;
    const items = data.items || [];
    setText("realized-total", money(data.totalRealizedSavings || 0));
    setText("realized-monthly", money(data.totalMonthlySavings || 0));
    setText("realized-estimated", Number(data.estimatedActions || 0));
    setText("realized-skipped", Number(data.unestimatedActions || 0));
    setText("realized-window", state.window);
    const cpuPrice = Number(data.cpuPricePerCoreHour || 0);
    const ramGiB = Number(data.ramPricePerByteHour || 0) * Math.pow(1024, 3);
    setText("realized-prices", "CPU " + moneyFine(cpuPrice) + "/core-h · RAM " + moneyFine(ramGiB) + "/GiB-h");
    setText("realized-meta", items.length + " action" + (items.length === 1 ? "" : "s") + " · " + Number(data.estimatedActions || 0) + " estimated · run-rate " + money(data.totalMonthlySavings || 0));

    const body = $("realized-body");
    if (body) {
      if (!items.length) {
        body.innerHTML = '<tr><td colspan="8" class="empty">No actions recorded in this window.</td></tr>';
        const pager = $("realized-pager");
        if (pager) { pager.hidden = true; pager.innerHTML = ""; }
      } else {
        paginateClient("realized", body.closest(".table-wrap"), items, function (pageItems) {
        body.innerHTML = pageItems.map(function (item) {
          const name = [item.namespace, item.workload].filter(Boolean).join(" / ") || item.workload || "—";
          const cls = item.realizedSavings > 0 ? "mover-down" : (item.realizedSavings < 0 ? "mover-up" : "");
          const monthly = item.estimated ? money(item.monthlySavings) : '<span class="dim">—</span>';
          const savings = item.estimated ? money(item.realizedSavings) : '<span class="dim">—</span>';
          const reason = item.reason ? ' <span class="dim">' + esc(item.reason) + '</span>' : "";
          const actionLabel = item.actor === "scheduler" && item.action === "scale" ? "schedule" : (item.action || "—");
          return '<tr>' +
            '<td class="dim">' + esc(auditWhen(item.timestamp)) + '</td>' +
            '<td><span class="cell-name">' + esc(name) + '</span><span class="dim">' + esc([item.cluster, item.kind, item.actor].filter(Boolean).join(" · ")) + '</span></td>' +
            '<td><span class="tag">' + esc(String(actionLabel).toUpperCase()) + '</span></td>' +
            '<td class="num dim">' + esc(signedCores(item.cpuSavedCores)) + '</td>' +
            '<td class="num dim">' + esc(signedBytes(item.ramSavedBytes)) + '</td>' +
            '<td class="num dim">' + monthly + '</td>' +
            '<td class="num ' + cls + '">' + savings + '</td>' +
            '<td><span class="tag">' + esc(String(item.status || "—").toUpperCase()) + '</span>' + reason + '</td>' +
            '</tr>';
        }).join("");
        });
      }
    }

    const byWorkload = new Map();
    items.forEach(function (item) {
      if (!item.estimated) return;
      const key = [item.cluster || "", item.namespace || "", item.workload || ""].join("|");
      if (!byWorkload.has(key)) {
        byWorkload.set(key, {
          cluster: item.cluster || "",
          namespace: item.namespace || "",
          workload: item.workload || "",
          actions: 0,
          savings: 0,
          last: item.timestamp
        });
      }
      const entry = byWorkload.get(key);
      entry.actions += 1;
      entry.savings += Number(item.realizedSavings || 0);
      if (new Date(item.timestamp).getTime() > new Date(entry.last).getTime()) entry.last = item.timestamp;
    });
    const grouped = Array.from(byWorkload.values()).sort(function (a, b) { return b.savings - a.savings; }).slice(0, 10);
    setText("realized-workload-meta", grouped.length + " workloads");
    const workloadBody = $("realized-workloads-body");
    if (workloadBody) {
      if (!grouped.length) {
        workloadBody.innerHTML = '<tr><td colspan="5" class="empty">No realized savings yet.</td></tr>';
      } else {
        workloadBody.innerHTML = grouped.map(function (entry) {
          const name = [entry.namespace, entry.workload].filter(Boolean).join(" / ") || entry.workload || "—";
          const cls = entry.savings > 0 ? "mover-down" : (entry.savings < 0 ? "mover-up" : "");
          return '<tr>' +
            '<td><span class="cell-name">' + esc(name) + '</span></td>' +
            '<td class="dim">' + esc(entry.cluster || "—") + '</td>' +
            '<td class="num dim">' + esc(entry.actions) + '</td>' +
            '<td class="num ' + cls + '">' + esc(money(entry.savings)) + '</td>' +
            '<td class="dim">' + esc(auditWhen(entry.last)) + '</td>' +
            '</tr>';
        }).join("");
      }
    }
  }

  function openKRR() {
    const modal = $("krr-modal");
    if (!modal) return;
    modal.hidden = false;
    document.body.classList.add("action-open");
    if (krrData) renderKRR(krrData);
  }

  function closeKRR() {
    const modal = $("krr-modal");
    if (!modal) return;
    modal.hidden = true;
    if ($("action-modal").hidden && $("delivery-modal").hidden && $("history-modal").hidden) {
      document.body.classList.remove("action-open");
    }
  }

  function resetKRR() {
    krrData = null;
    const modal = $("krr-modal");
    if (!modal || modal.hidden) return;
    const status = $("krr-status");
    if (status) {
      status.className = "action-status";
      status.textContent = "Cluster changed. Run the cross-check again.";
    }
    ["krr-summary", "krr-warnings", "krr-charts", "krr-table-wrap"].forEach(function (id) {
      const box = $(id);
      if (box) box.hidden = true;
    });
    const body = $("krr-body");
    if (body) body.innerHTML = '<tr><td colspan="10" class="empty">No cross-check yet.</td></tr>';
  }

  function setKRRRunning(running) {
    const button = $("krr-run");
    if (!button) return;
    button.disabled = running;
    button.textContent = running ? "Running…" : "Run cross-check";
  }

  async function runKRR() {
    const request = ++krrRequest;
    const status = $("krr-status");
    if (status) {
      status.className = "action-status";
      status.textContent = "Running KRR queries against Prometheus… this can take a few seconds.";
      status.hidden = false;
    }
    setKRRRunning(true);
    const params = new URLSearchParams({
      window: $("krr-window") ? $("krr-window").value : "7d",
      cpu_percentile: $("krr-percentile") ? $("krr-percentile").value : "95",
      memory_buffer: $("krr-memory") ? $("krr-memory").value : "15",
      points_required: $("krr-points") ? $("krr-points").value : "100"
    });
    if (state.cluster) params.set("cluster", state.cluster);
    try {
      const data = await fetchJSON("/api/v1/recommendations/krr?" + params.toString());
      if (request !== krrRequest) return;
      krrData = data;
      renderKRR(data);
      if (status) {
        const summary = data.summary || {};
        status.className = "action-status";
        const coverage = coverageText(data, 0);
        status.textContent = "Completed · " + Number(summary.krrCovered || 0) + " of " + Number(summary.workloads || 0) +
          " workloads matched · step " + (data.step || "—") + (coverage ? " · " + coverage : "") + " · CPU p" + Number(data.cpuPercentile || 0) +
          " · RAM +" + Number(data.memoryBufferPercent || 0) + "%" +
          (Number(summary.oomKilled || 0) ? " · " + Number(summary.oomKilled) + " OOM bump" + (Number(summary.oomKilled) === 1 ? "" : "s") : "");
      }
    } catch (err) {
      if (request !== krrRequest) return;
      if (status) {
        status.className = "action-status err";
        status.textContent = err.message || String(err);
      }
      showError(err);
    } finally {
      if (request === krrRequest) setKRRRunning(false);
    }
  }

  function krrMatchLabel(match) {
    switch (match) {
      case "agree": return "agree";
      case "krr-lower": return "KRR lower";
      case "opencost-lower": return "OpenCost lower";
      case "mixed": return "mixed";
      default: return "no KRR";
    }
  }

  function renderKRR(data) {
    state.currency = data.currency || state.currency;
    const rows = data.recommendations || [];
    const summary = data.summary || {};
    const summaryBox = $("krr-summary");
    if (summaryBox) {
      summaryBox.hidden = false;
      summaryBox.innerHTML =
        '<div class="krr-stat"><span>Potential / month</span><strong>' + esc(money(data.totalMonthlySavings)) + '</strong></div>' +
        '<div class="krr-stat"><span>KRR covered</span><strong>' + esc(Number(summary.krrCovered || 0) + " / " + Number(summary.workloads || 0)) + '</strong></div>' +
        '<div class="krr-stat"><span>Agreement</span><strong>' + esc(Number(summary.agree || 0)) + '</strong></div>' +
        '<div class="krr-stat"><span>KRR lower</span><strong>' + esc(Number(summary.krrLower || 0)) + '</strong></div>' +
        '<div class="krr-stat"><span>OpenCost lower</span><strong>' + esc(Number(summary.openCostLower || 0)) + '</strong></div>' +
        (Number(summary.oomKilled || 0) ? '<div class="krr-stat krr-stat-oom"><span>OOM bumped</span><strong>' + esc(Number(summary.oomKilled || 0)) + '</strong></div>' : '') +
        '<div class="krr-stat"><span>Missing data</span><strong>' + esc(Number(summary.missing || 0) + (Number(summary.krrUnmatched || 0) ? " +" + Number(summary.krrUnmatched) : "")) + '</strong></div>';
    }
    const warningBox = $("krr-warnings");
    const warnings = data.warnings || [];
    if (warningBox) {
      warningBox.hidden = !warnings.length;
      warningBox.innerHTML = warnings.map(function (warning) {
        return '<div>• ' + esc(warning) + '</div>';
      }).join("");
    }
    const body = $("krr-body");
    const tableWrap = $("krr-table-wrap");
    if (tableWrap) tableWrap.hidden = !rows.length;
    if (body) {
      if (!rows.length) {
        body.innerHTML = '<tr><td colspan="10" class="empty">No comparable KRR recommendations in this window.</td></tr>';
        const pager = $("krr-pager");
        if (pager) { pager.hidden = true; pager.innerHTML = ""; }
      } else {
        paginateClient("krr", tableWrap, rows, function (pageRows) {
        body.innerHTML = pageRows.map(function (row) {
          const name = [row.cluster, row.namespace, row.workload].filter(Boolean).join(" / ");
          const match = row.match || "missing";
          const cpuTarget = row.krrCpuAvailable ? formatCores(row.krrCpuCores) + (row.krrCpuIncrease ? " ↑" : "") : "—";
          let ramTarget = row.krrRamAvailable ? esc(formatBytes(row.krrRamBytes)) + (row.krrRamIncrease ? " ↑" : "") : "—";
          if (row.krrOomKilled) {
            ramTarget += ' <span class="krr-oom" title="OOMKilled detected; RAM target includes a VPA-style bump">OOM</span>';
          }
          const cpuClass = row.krrCpuIncrease ? "num krr-increase" : "num";
          const ramClass = row.krrRamIncrease ? "num krr-increase" : "num";
          return '<tr>' +
            '<td><span class="cell-name">' + esc(name) + '</span></td>' +
            '<td><span class="krr-match ' + esc(match) + '">' + esc(krrMatchLabel(match)) + '</span></td>' +
            '<td class="num dim">' + esc(formatCores(row.currentCpuCores)) + '</td>' +
            '<td class="num">' + esc(formatCores(row.openCostTargetCpuCores)) + '</td>' +
            '<td class="' + cpuClass + '">' + esc(cpuTarget) + '</td>' +
            '<td class="num dim">' + esc(formatBytes(row.currentRamBytes)) + '</td>' +
            '<td class="num">' + esc(formatBytes(row.openCostTargetRamBytes)) + '</td>' +
            '<td class="' + ramClass + '">' + ramTarget + '</td>' +
            '<td class="num">' + esc(money(row.openCostMonthlySavings)) + '</td>' +
            '<td class="num waste-col">' + esc(row.krrCpuAvailable || row.krrRamAvailable ? money(row.krrMonthlySavings) : "—") + '</td>' +
            '</tr>';
        }).join("");
        });
      }
    }
    const charts = $("krr-charts");
    if (charts) charts.hidden = !rows.some(function (row) { return row.krrCpuAvailable || row.krrRamAvailable; });
    drawKRRCharts(rows);
  }

  function drawKRRCharts(rows) {
    const cpu = (rows || []).filter(function (row) { return row.krrCpuAvailable; });
    const ram = (rows || []).filter(function (row) { return row.krrRamAvailable; });
    drawKRRChart("krr-cpu-chart", cpu, "cpu");
    drawKRRChart("krr-ram-chart", ram, "ram");
  }

  function drawKRRChart(canvasId, rows, metric) {
    const canvas = $(canvasId);
    if (!canvas) return;
    const rect = canvas.getBoundingClientRect();
    if (rect.width < 20 || rect.height < 20) return;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.floor(rect.width * dpr));
    canvas.height = Math.max(1, Math.floor(rect.height * dpr));
    const ctx = canvas.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, rect.width, rect.height);
    const light = currentTheme() === "light";
    const colors = {
      text: light ? "#5a6b60" : "#5d7085",
      grid: light ? "rgba(23,62,46,0.10)" : "rgba(148,163,184,0.10)",
      current: light ? "#cbd5e1" : "#334155",
      openCost: light ? "#0f9e86" : "#2dd4bf",
      krr: light ? "#d97706" : "#fbbf24"
    };
    const config = metric === "cpu"
      ? { current: function (r) { return Number(r.currentCpuCores || 0); }, openCost: function (r) { return Number(r.openCostTargetCpuCores || 0); }, krr: function (r) { return Number(r.krrCpuCores || 0); }, format: formatCores }
      : { current: function (r) { return Number(r.currentRamBytes || 0); }, openCost: function (r) { return Number(r.openCostTargetRamBytes || 0); }, krr: function (r) { return Number(r.krrRamBytes || 0); }, format: formatBytes };
    const top = rows.slice().sort(function (a, b) {
      return Number(b.potentialMonthlySavings || 0) - Number(a.potentialMonthlySavings || 0);
    }).slice(0, 8);

    if (!top.length) {
      ctx.fillStyle = colors.text;
      ctx.font = "11px ui-monospace, monospace";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("No KRR data for this metric", rect.width / 2, rect.height / 2);
      return;
    }

    const pad = { l: 142, r: 54, t: 30, b: 12 };
    const w = rect.width - pad.l - pad.r;
    const h = rect.height - pad.t - pad.b;
    let max = 0;
    for (const row of top) {
      max = Math.max(max, config.current(row), config.openCost(row), config.krr(row));
    }
    max = max || 1;
    ctx.font = "9px ui-monospace, monospace";
    ctx.textBaseline = "middle";
    ctx.textAlign = "left";
    const legend = [
      { label: "current", color: colors.current },
      { label: "OpenCost", color: colors.openCost },
      { label: "KRR", color: colors.krr }
    ];
    let legendX = pad.l;
    legend.forEach(function (item) {
      ctx.fillStyle = item.color;
      ctx.fillRect(legendX, 8, 8, 8);
      ctx.fillStyle = colors.text;
      ctx.fillText(item.label, legendX + 12, 12);
      legendX += 12 + ctx.measureText(item.label).width + 14;
    });

    ctx.strokeStyle = colors.grid;
    ctx.fillStyle = colors.text;
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    for (let i = 0; i <= 2; i++) {
      const gv = max * (i / 2);
      const gx = pad.l + (i / 2) * w;
      ctx.beginPath();
      ctx.moveTo(gx, pad.t);
      ctx.lineTo(gx, pad.t + h);
      ctx.stroke();
      ctx.fillText(config.format(gv), gx, pad.t + h + 2);
    }

    const group = h / top.length;
    const barH = Math.max(4, Math.min(8, group * 0.22));
    top.forEach(function (row, index) {
      const center = pad.t + group * index + group / 2;
      const label = [(row.namespace || ""), (row.workload || "")].filter(Boolean).join("/");
      ctx.fillStyle = colors.text;
      ctx.font = "9.5px ui-monospace, monospace";
      ctx.textAlign = "right";
      ctx.textBaseline = "middle";
      ctx.fillText(label.length > 22 ? label.slice(0, 21) + "…" : label, pad.l - 8, center);
      const values = [
        { value: config.current(row), color: colors.current },
        { value: config.openCost(row), color: colors.openCost },
        { value: config.krr(row), color: colors.krr }
      ];
      const start = center - (barH * 3 + 4) / 2;
      values.forEach(function (item, barIndex) {
        const y = start + barIndex * (barH + 2);
        const bw = Math.max(1, (item.value / max) * w);
        ctx.fillStyle = item.color;
        ctx.fillRect(pad.l, y, bw, barH);
        ctx.fillStyle = colors.text;
        ctx.font = "8.5px ui-monospace, monospace";
        ctx.textAlign = "left";
        ctx.fillText(config.format(item.value), Math.min(pad.l + bw + 4, rect.width - pad.r + 2), y + barH / 2);
      });
    });
  }

  function renderEco(data) {
    state.currency = data.currency || state.currency;
    const rows = data.rows || [];
    lastEcoRows = rows;
    setText("eco-carbon", formatMass(data.carbonKg));
    setText("eco-energy", formatEnergy(data.energyKwh));
    setText("eco-water", formatWater(data.waterLiters));
    setText("eco-trees", formatTrees(data.treeYears));
    const totalRows = Number(data.totalRows != null ? data.totalRows : rows.length);
    setText("eco-count", totalRows + " rows · click to drill");
    renderPager("eco", totalRows);
    renderSortHeaders("eco");
    const body = $("eco-body");
    if (!body) return;
    if (!rows.length) {
      body.innerHTML = '<tr><td colspan="8" class="empty">No usage data for this window and filter.</td></tr>';
      return;
    }
    body.innerHTML = rows.map(function (row, index) {
      const status = podStatusHTML(row.groups.cluster || state.cluster, row.groups.namespace, row.groups.workload_kind, row.groups.workload);
      const canAct = !!actionTargetFromRow(row);
      const actionCell = canAct
        ? '<span class="row-actions"><button class="ghost mini history-btn" type="button" data-history-source="eco" data-history-idx="' + index + '">History</button><button class="ghost mini act-btn" type="button" data-act-source="eco" data-act-idx="' + index + '">Act</button></span>'
        : '<span class="dim" title="Group by cluster + workload to act">—</span>';
      return '<tr class="' + (state.groupBy === "pod" ? "" : "clickable") + '" data-idx="' + index + '">' +
        '<td><span class="cell-name">' + esc(rowLabel(row.groups)) + status + '</span></td>' +
        '<td class="num dim">' + esc(money(row.totalCost)) + '</td>' +
        '<td class="num dim">' + esc(formatCores(row.cpuUsageHours)) + '</td>' +
        '<td class="num">' + esc(formatEnergy(row.energyKwh)) + '</td>' +
        '<td class="num eco-col">' + esc(formatMass(row.carbonKg)) + '</td>' +
        '<td class="num dim">' + esc(formatWater(row.waterLiters)) + '</td>' +
        '<td>' + esc(formatTrees(row.treeYears)) + '</td>' +
        '<td class="action-cell col-actions-detail">' + actionCell + '</td>' +
        '</tr>';
    }).join("");
  }

  function drillRecommendation(rec) {
    if (!rec) return;
    state.drillTrail = [];
    if (rec.namespace) state.drillTrail.push({ kind: "namespace", value: rec.namespace, label: "namespace " + rec.namespace });
    if (rec.workload) state.drillTrail.push({ kind: "workload", value: rec.workload, label: "workload " + rec.workload });
    state.groupBy = "pod";
    renderDrillbar();
    renderLabelOptions(state.labelKeys);
    switchView("efficiency");
  }

  async function loadBudgets() {
    const data = await fetchJSON("/api/v1/budgets");
    renderBudgets(data.budgets || []);
  }

  async function refresh() {
    if (state.loading) return;
    state.loading = true;
    const params = queryParams();
    const summaryParams = new URLSearchParams(params);
    applyTableParams(summaryParams, "breakdown");
    const costsParams = new URLSearchParams(params);
    costsParams.set("groupBy", "cluster");
    const labelsParams = new URLSearchParams({ window: state.window, limit: "200" });
    if (state.cluster) labelsParams.set("cluster", state.cluster);
    try {
      const results = await Promise.all([
        fetchJSON("/api/v1/summary?" + summaryParams.toString()),
        fetchJSON("/api/v1/costs?" + costsParams.toString()),
        fetchJSON("/api/v1/clusters"),
        fetchJSON("/api/v1/budgets"),
        fetchJSON("/api/v1/alerts?limit=500"),
        fetchJSON("/api/v1/labels?" + labelsParams.toString()),
        fetchJSON("/api/v1/delivery/workloads").catch(function () { return { enabled: false, workloads: [] }; })
      ]);
      renderSummary(results[0]);
      renderChart(results[1].rows || []);
      renderClusters(results[2].clusters || []);
      renderBudgets(results[3].budgets || []);
      renderAlerts(results[4].alerts || []);
      renderLabelOptions(results[5].keys || []);
      renderDeliveryWorkloads(results[6]);

      if (state.view === "overview") {
        const p = new URLSearchParams(params);
        p.set("groupBy", state.groupBy);
        p.set("limit", "12");
        p.set("offset", "0");
        p.set("sort", "totalCost");
        p.set("order", "desc");
        const ep = new URLSearchParams(params);
        ep.set("groupBy", state.groupBy);
        ep.set("limit", "1");
        ep.set("offset", "0");
        ep.set("pvLimit", "1");
        ep.set("pvOffset", "0");
        const data = await Promise.all([
          fetchJSON("/api/v1/summary?" + p.toString()),
          fetchJSON("/api/v1/efficiency?" + ep.toString()).catch(function () { return null; })
        ]);
        renderOverviewBubbles(data[0]);
        renderOverviewWaste(data[1]);
      } else if (state.view === "history") {
        const p = new URLSearchParams(params);
        p.set("groupBy", state.groupBy);
        renderHistory(await fetchJSON("/api/v1/costs?" + p.toString()));
      } else if (state.view === "efficiency") {
        const p = new URLSearchParams(params);
        p.set("groupBy", state.groupBy);
        applyTableParams(p, "efficiency");
        const pv = TABLES.effPvs;
        p.set("pvLimit", String(pv.limit));
        p.set("pvOffset", String(pv.offset));
        p.set("pvSort", pv.sort);
        p.set("pvOrder", pv.order);
        if (state.pvWasteQuery) p.set("pvQ", state.pvWasteQuery);
        const bp = new URLSearchParams(params);
        bp.set("groupBy", state.groupBy);
        bp.set("limit", "12");
        bp.set("offset", "0");
        bp.set("sort", "wasteCost");
        bp.set("order", "desc");
        bp.set("pvLimit", "1");
        const data = await Promise.all([
          fetchJSON("/api/v1/efficiency?" + p.toString()),
          fetchJSON("/api/v1/efficiency?" + bp.toString())
        ]);
        renderEfficiency(data[0]);
        renderEfficiencyBubbles(data[1]);
      } else if (state.view === "assets") {
        syncSubnav("asset");
        if (state.assetTab === "pvs") {
          const p = new URLSearchParams(params);
          applyTableParams(p, "pvs");
          renderPVs(await fetchJSON("/api/v1/assets/pvs?" + p.toString()));
        } else {
          const p = new URLSearchParams(params);
          applyTableParams(p, "assets");
          const bp = new URLSearchParams(params);
          bp.set("limit", "12");
          bp.set("offset", "0");
          bp.set("sort", "totalCost");
          bp.set("order", "desc");
          const data = await Promise.all([
            fetchJSON("/api/v1/assets/nodes?" + p.toString()),
            fetchJSON("/api/v1/assets/nodes?" + bp.toString())
          ]);
          renderNodes(data[0]);
          renderAssetBubbles(data[1]);
        }
      } else if (state.view === "savings") {
        const p = new URLSearchParams(params);
        applyTableParams(p, "savings");
        const bp = new URLSearchParams(params);
        bp.set("limit", "12");
        bp.set("offset", "0");
        bp.set("sort", "monthlySavings");
        bp.set("order", "desc");
        const data = await Promise.all([
          fetchJSON("/api/v1/savings?" + p.toString()),
          fetchJSON("/api/v1/savings?" + bp.toString())
        ]);
        renderSavings(data[0]);
        renderSavingsBubbles(data[1]);
        if (state.savingsTab === "realized") {
          const rp = new URLSearchParams(params);
          rp.set("limit", "1000");
          renderRealizedSavings(await fetchJSON("/api/v1/savings/realized?" + rp.toString()));
        }
      } else if (state.view === "eco") {
        const p = new URLSearchParams(params);
        applyTableParams(p, "eco");
        const bp = new URLSearchParams(params);
        bp.set("limit", "12");
        bp.set("offset", "0");
        bp.set("sort", "carbonKg");
        bp.set("order", "desc");
        const data = await Promise.all([
          fetchJSON("/api/v1/eco?" + p.toString()),
          fetchJSON("/api/v1/eco?" + bp.toString())
        ]);
        renderEco(data[0]);
        renderEcoBubbles(data[1]);
      } else if (state.view === "config") {
        if (!state.labelsDirty) await loadLabelConfig();
        if (state.configTab === "argocd" && !state.adminDirty) await loadAdmin();
      }
      markUpdated();
      hideError();
    } catch (err) {
      showError(err);
    } finally {
      state.loading = false;
    }
  }

  async function submitBudget(event) {
    event.preventDefault();
    const scopeType = $("b-scope").value;
    const payload = {
      name: $("b-name").value.trim(),
      scopeType: scopeType,
      scopeValue: scopeType === "global" ? "" : $("b-scope-value").value.trim(),
      amount: Number($("b-amount").value),
      currency: ($("b-currency").value || "USD").trim().toUpperCase(),
      period: $("b-period").value,
      warnRatio: Number($("b-warn").value) / 100
    };
    try {
      await fetchJSON("/api/v1/budgets", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload)
      });
      event.target.reset();
      $("b-currency").value = "USD";
      $("b-warn").value = "80";
      syncScopeField();
      await loadBudgets();
      hideError();
    } catch (err) {
      showError(err);
    }
  }

  function syncScopeField() {
    const disabled = $("b-scope").value === "global";
    $("b-scope-value").disabled = disabled;
    if (disabled) $("b-scope-value").value = "";
    $("b-scope-value").placeholder = disabled ? "not required" : "namespace / cluster / workload / key=value";
  }

  function setLive(enabled) {
    state.live = enabled;
    $("live").classList.toggle("on", enabled);
    $("live").setAttribute("aria-pressed", enabled ? "true" : "false");
    $("live-pill").classList.toggle("off", !enabled);
    $("live-label").textContent = enabled ? "live" : "paused";
    if (state.timer) {
      clearInterval(state.timer);
      state.timer = null;
    }
    if (enabled) {
      state.timer = setInterval(refresh, 30000);
    }
  }

  function syncSubnav(kind) {
    const asset = kind === "asset";
    const active = asset ? state.assetTab : state.configTab;
    document.querySelectorAll("[data-" + kind + "-tab]").forEach(function (button) {
      const value = asset ? button.dataset.assetTab : button.dataset.configTab;
      const on = value === active;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
    document.querySelectorAll("[data-" + kind + "-panel]").forEach(function (panel) {
      const value = asset ? panel.dataset.assetPanel : panel.dataset.configPanel;
      panel.hidden = value !== active;
    });
  }

  function syncOverviewTabs() {
    document.querySelectorAll("[data-overview-tab]").forEach(function (button) {
      const on = button.dataset.overviewTab === state.overviewTab;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
    document.querySelectorAll("[data-overview-panel]").forEach(function (panel) {
      panel.hidden = panel.dataset.overviewPanel !== state.overviewTab;
    });
    if (state.overviewTab === "chart") drawChart(lastChartRows);
    if (state.overviewTab === "bubbles") redrawBubbles();
  }

  function setOverviewTab(tab) {
    state.overviewTab = tab;
    syncOverviewTabs();
  }

  function bindOverviewTabs() {
    document.querySelectorAll("[data-overview-tab]").forEach(function (button) {
      button.addEventListener("click", function () {
        setOverviewTab(button.dataset.overviewTab);
      });
    });
    syncOverviewTabs();
  }

  function syncSavingsTabs() {
    document.querySelectorAll("[data-savings-tab]").forEach(function (button) {
      const on = button.dataset.savingsTab === state.savingsTab;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
    document.querySelectorAll("[data-savings-panel]").forEach(function (panel) {
      panel.hidden = panel.dataset.savingsPanel !== state.savingsTab;
    });
  }

  function setSavingsTab(tab) {
    state.savingsTab = tab;
    syncSavingsTabs();
    refresh();
  }

  function bindSavingsTabs() {
    document.querySelectorAll("[data-savings-tab]").forEach(function (button) {
      button.addEventListener("click", function () {
        setSavingsTab(button.dataset.savingsTab);
      });
    });
    syncSavingsTabs();
  }

  function syncWasteTabs() {
    document.querySelectorAll("[data-waste-tab]").forEach(function (button) {
      const on = button.dataset.wasteTab === state.wasteTab;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
    document.querySelectorAll("[data-waste-panel]").forEach(function (panel) {
      panel.hidden = panel.dataset.wastePanel !== state.wasteTab;
    });
    if (state.efficiencyTab === "workload" && state.wasteTab === "glance") redrawBubbles();
  }

  function setWasteTab(tab) {
    state.wasteTab = tab;
    syncWasteTabs();
  }

  function bindWasteTabs() {
    document.querySelectorAll("[data-waste-tab]").forEach(function (button) {
      button.addEventListener("click", function () {
        setWasteTab(button.dataset.wasteTab);
      });
    });
    syncWasteTabs();
  }

  function syncEfficiencyTabs() {
    document.querySelectorAll("[data-efficiency-tab]").forEach(function (button) {
      const on = button.dataset.efficiencyTab === state.efficiencyTab;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
    document.querySelectorAll("[data-efficiency-panel]").forEach(function (panel) {
      panel.hidden = panel.dataset.efficiencyPanel !== state.efficiencyTab;
    });
    syncWasteTabs();
  }

  function setEfficiencyTab(tab) {
    state.efficiencyTab = tab;
    syncEfficiencyTabs();
  }

  function bindEfficiencyTabs() {
    document.querySelectorAll("[data-efficiency-tab]").forEach(function (button) {
      button.addEventListener("click", function () {
        setEfficiencyTab(button.dataset.efficiencyTab);
      });
    });
    syncEfficiencyTabs();
  }

  let pvWasteSearchTimer = null;

  function bindPvWasteSearch() {
    const input = $("eff-pv-waste-search");
    if (!input) return;
    input.value = state.pvWasteQuery;
    function apply() {
      const next = input.value.trim();
      if (next === state.pvWasteQuery) return;
      state.pvWasteQuery = next;
      TABLES.effPvs.offset = 0;
      refresh();
    }
    input.addEventListener("input", function () {
      clearTimeout(pvWasteSearchTimer);
      pvWasteSearchTimer = setTimeout(apply, 250);
    });
    input.addEventListener("keydown", function (event) {
      if (event.key === "Enter") {
        event.preventDefault();
        clearTimeout(pvWasteSearchTimer);
        apply();
      } else if (event.key === "Escape") {
        input.value = "";
        state.pvWasteQuery = "";
        TABLES.effPvs.offset = 0;
        clearTimeout(pvWasteSearchTimer);
        refresh();
      }
    });
  }

  function bindSubnav() {
    document.querySelectorAll("[data-asset-tab]").forEach(function (button) {
      button.addEventListener("click", function () {
        state.assetTab = button.dataset.assetTab;
        syncSubnav("asset");
        refresh();
      });
    });
    document.querySelectorAll("[data-config-tab]").forEach(function (button) {
      button.addEventListener("click", function () {
        state.configTab = button.dataset.configTab;
        syncSubnav("config");
        if (state.configTab === "argocd" && !state.adminDirty) {
          loadAdmin().catch(showError);
        }
        if (state.configTab === "audit") {
          loadAudit().catch(showError);
        }
      });
    });
    syncSubnav("asset");
    syncSubnav("config");
  }

  async function loadAudit() {
    const data = await fetchJSON("/api/v1/history/actions?limit=1000");
    state.auditItems = data.items || [];
    renderAudit();
  }

  function auditWhen(raw) {
    const date = new Date(raw);
    if (Number.isNaN(date.getTime())) return raw || "—";
    return date.toLocaleString();
  }

  function renderAudit() {
    const body = $("audit-body");
    if (!body) return;
    const items = state.auditItems || [];
    $("audit-count").textContent = items.length + " change" + (items.length === 1 ? "" : "s");
    if (!items.length) {
      body.innerHTML = '<tr><td colspan="7" class="empty">No changes recorded yet.</td></tr>';
      const pager = $("audit-pager");
      if (pager) { pager.hidden = true; pager.innerHTML = ""; }
      return;
    }
    paginateClient("audit", body.closest(".table-wrap"), items, function (pageItems) {
    body.innerHTML = pageItems.map(function (item) {
      const target = [item.cluster, item.namespace, item.kind ? item.kind + "/" + item.workload : item.workload].filter(Boolean).join(" · ");
      const title = [item.before ? "before " + item.before : "", item.after ? "after " + item.after : ""].filter(Boolean).join("\n");
      return '<tr title="' + esc(title) + '">' +
        '<td class="dim">' + esc(auditWhen(item.timestamp)) + '</td>' +
        '<td>' + esc(item.actor || "—") + '</td>' +
        '<td><span class="tag">' + esc(String(item.provider || "—").toUpperCase()) + '</span></td>' +
        '<td>' + esc(item.action || "—") + '</td>' +
        '<td class="mono">' + esc(target || "—") + '</td>' +
        '<td><span class="tag">' + esc(String(item.status || "—").toUpperCase()) + '</span></td>' +
        '<td class="dim">' + esc(item.message || "—") + '</td>' +
        '</tr>';
    }).join("");
    });
  }

  function clusterMapText(map) {
    const entries = Object.keys(map || {}).sort().map(function (key) {
      return key + "=" + map[key];
    });
    return entries.join("\n");
  }

  function parseClusterMapText(raw) {
    const out = {};
    String(raw || "").split(/[\n,]+/).forEach(function (line) {
      const pair = line.trim();
      if (!pair) return;
      const index = pair.indexOf("=");
      if (index <= 0) return;
      const key = pair.slice(0, index).trim();
      const value = pair.slice(index + 1).trim();
      if (key && value) out[key] = value;
    });
    return out;
  }

  function setAdminStatus(text, dirty) {
    state.adminDirty = !!dirty;
    const status = $("admin-status");
    if (status) {
      status.textContent = text;
      status.classList.toggle("dirty", !!dirty);
    }
  }

  function adminResult(text, kind) {
    const box = $("argo-result");
    if (!box) return;
    box.hidden = !text;
    box.textContent = text || "";
    box.classList.remove("ok", "error");
    if (kind) box.classList.add(kind);
  }

  async function loadAdmin() {
    const data = await Promise.all([
      fetchJSON("/api/v1/admin/argocd"),
      fetchJSON("/api/v1/admin/overview")
    ]);
    state.argoSettings = data[0].settings || null;
    state.adminOverview = data[1] || null;
    renderAdmin();
  }

  function renderAdmin() {
    const settings = state.argoSettings || {};
    const form = $("argo-form");
    if (form && !state.adminDirty) {
      $("argo-enabled").checked = !!settings.enabled;
      $("argo-url").value = settings.url || "";
      $("argo-token").value = "";
      $("argo-insecure").checked = !!settings.insecure;
      $("argo-timeout").value = settings.timeoutSeconds || 10;
      $("argo-refresh").value = settings.refreshIntervalSeconds || 30;
      $("argo-cluster-map").value = clusterMapText(settings.clusterMap || {});
      const status = $("argo-status");
      if (status) {
        status.textContent = settings.runtimeEnabled ? "enabled · " + (settings.source || "environment") : "disabled";
      }
      const note = $("argo-source-note");
      if (note) {
        const source = settings.source === "database" ? "database settings" : "environment/config";
        const token = settings.hasToken || settings.tokenFile ? "token configured" : "no token configured";
        note.textContent = "Using " + source + " · " + token + ". Token values are stored in ClickHouse when entered and are never returned by the API. Saving reloads the ArgoCD resolver live.";
      }
      setAdminStatus("No unsaved changes", false);
    }
    renderAdminOverview();
    renderScheduleRuntime();
  }

  function renderAdminOverview() {
    const box = $("admin-overview");
    if (!box) return;
    const data = state.adminOverview;
    if (!data) {
      box.innerHTML = '<div class="empty">Runtime status unavailable.</div>';
      return;
    }
    const argocd = data.argoCD || {};
    const rows = [
      ["Version", data.version || "dev"],
      ["Listen address", data.addr || "—"],
      ["Currency", data.currency || "USD"],
      ["ArgoCD", argocd.runtimeEnabled ? "enabled" : "disabled"],
      ["ArgoCD source", argocd.source || "environment"],
      ["Workload schedules", String(data.schedules || 0)],
      ["Commitments", String(data.commitments || 0)]
    ];
    box.innerHTML = rows.map(function (row) {
      return '<div class="admin-stat"><span>' + esc(row[0]) + '</span><strong>' + esc(row[1]) + '</strong></div>';
    }).join("");
    const generated = $("admin-generated");
    if (generated) {
      const when = data.generatedAt ? new Date(data.generatedAt) : new Date();
      generated.textContent = "checked " + when.toLocaleTimeString();
    }
  }

  function argoPayload() {
    return {
      enabled: $("argo-enabled").checked,
      url: $("argo-url").value.trim(),
      token: $("argo-token").value,
      insecure: $("argo-insecure").checked,
      timeoutSeconds: Number($("argo-timeout").value || 10),
      refreshIntervalSeconds: Number($("argo-refresh").value || 30),
      clusterMap: parseClusterMapText($("argo-cluster-map").value)
    };
  }

  async function testArgoSettings() {
    const button = $("argo-test");
    if (button) button.disabled = true;
    adminResult("Testing ArgoCD connection…", "");
    try {
      const data = await fetchJSON("/api/v1/admin/argocd/test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(argoPayload())
      });
      adminResult("Connected to " + (data.url || "ArgoCD") + " · " + (data.applications || 0) + " applications · " + (data.version || "version unknown"), "ok");
      hideError();
    } catch (err) {
      adminResult(err.message || "Connection failed", "error");
      showError(err);
    } finally {
      if (button) button.disabled = false;
    }
  }

  async function saveArgoSettings(event) {
    event.preventDefault();
    const button = event.target.querySelector('button[type="submit"]');
    if (button) button.disabled = true;
    try {
      const data = await fetchJSON("/api/v1/admin/argocd", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(argoPayload())
      });
      state.argoSettings = data.settings || null;
      state.adminDirty = false;
      renderAdmin();
      adminResult("Saved and applied live.", "ok");
      await loadAdmin();
      hideError();
    } catch (err) {
      adminResult(err.message || "Save failed", "error");
      showError(err);
    } finally {
      if (button) button.disabled = false;
    }
  }

  async function resetArgoSettings() {
    if (!window.confirm("Reset ArgoCD settings to environment/config values?")) return;
    const button = $("argo-reset");
    if (button) button.disabled = true;
    try {
      const data = await fetchJSON("/api/v1/admin/argocd", { method: "DELETE" });
      state.argoSettings = data.settings || null;
      state.adminDirty = false;
      renderAdmin();
      adminResult("Reset to environment settings.", "ok");
      await loadAdmin();
      hideError();
    } catch (err) {
      adminResult(err.message || "Reset failed", "error");
      showError(err);
    } finally {
      if (button) button.disabled = false;
    }
  }

  function bindAdmin() {
    const form = $("argo-form");
    if (!form) return;
    form.addEventListener("input", function () {
      setAdminStatus("Unsaved changes", true);
      adminResult("", "");
    });
    form.addEventListener("change", function () {
      setAdminStatus("Unsaved changes", true);
      adminResult("", "");
    });
    form.addEventListener("submit", saveArgoSettings);
    $("argo-test").addEventListener("click", testArgoSettings);
    $("argo-reset").addEventListener("click", resetArgoSettings);
  }

  function openArgoSettings() {
    closeAction();
    state.configTab = "argocd";
    switchView("config");
    if (!state.adminDirty) loadAdmin().catch(showError);
    const target = $("argo-url");
    if (target) {
      setTimeout(function () {
        target.focus();
        target.scrollIntoView({ block: "center" });
      }, 0);
    }
  }

  function switchView(view) {
    state.view = view;
    document.querySelectorAll(".rail-item[data-view]").forEach(function (button) {
      const on = button.dataset.view === view;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
    document.querySelectorAll(".view").forEach(function (section) {
      section.hidden = section.dataset.view !== view;
    });
    if (view === "assets") syncSubnav("asset");
    if (view === "config") syncSubnav("config");
    if (view === "overview") syncOverviewTabs();
    if (view === "efficiency") syncEfficiencyTabs();
    if (view === "savings") syncSavingsTabs();
    if (view === "history") {
      drawHistoryChart();
      drawHistoryDonut();
    }
    refresh();
  }

  function deliveryKey(cluster, namespace, kind, name) {
    return [cluster || "", namespace || "", kind || "", name || ""].join("|");
  }

  function addDeliveryManaged(map, key, item) {
    if (!map.has(key)) map.set(key, []);
    map.get(key).push(item);
  }

  function renderDeliveryWorkloads(data) {
    const scopes = new Map();
    const items = (data && data.workloads) || [];
    items.forEach(function (item) {
      if (!item || !item.name) return;
      addDeliveryManaged(scopes, deliveryKey(item.cluster, item.namespace, "", ""), item);
    });
    deliveryByScope = scopes;
  }

  function deliveryManagedFor(cluster, namespace, kind, name) {
    if (!name) return [];
    const scope = [];
    deliveryByScope.forEach(function (items) {
      items.forEach(function (item) {
        if (cluster && item.cluster !== cluster) return;
        if (namespace && item.namespace !== namespace) return;
        scope.push(item);
      });
    });
    const exact = scope.filter(function (item) {
      return item.name === name && (!kind || !item.kind || item.kind === kind);
    });
    if (exact.length) return exact;
    const matches = scope.filter(function (item) {
      return item.name && name.indexOf(item.name + "-") === 0;
    });
    if (!matches.length) return [];
    matches.sort(function (a, b) { return b.name.length - a.name.length; });
    const longest = matches[0].name;
    return matches.filter(function (item) { return item.name === longest; });
  }

  function deliveryBadgesHTML(source, index, items) {
    return (items || []).map(function (item) {
      const label = item.providerLabel || item.provider || "GitOps";
      const title = item.provider === "direct"
        ? "Direct Kubernetes workload (no GitOps controller)"
        : "Managed by " + label + (item.application ? " · " + item.application : "");
      return '<button class="delivery-badge" type="button" data-delivery-source="' + esc(source) + '" data-delivery-idx="' + index + '" data-delivery-provider="' + esc(item.provider || "") + '" title="' + esc(title) + '">' + esc(label) + '</button>';
    }).join("");
  }

  function deliveryItemsForSource(source, index) {
    if (source === "savings") {
      const rec = lastSavingsRows[index];
      if (!rec) return [];
      return deliveryManagedFor(rec.cluster, rec.namespace, rec.workloadKind, rec.workload);
    }
    let row;
    if (source === "breakdown") row = lastBreakdownRows[index];
    else if (source === "eco") row = lastEcoRows[index];
    else row = lastEfficiencyRows[index];
    if (!row || !row.groups) return [];
    return deliveryManagedFor(row.groups.cluster || fallbackCluster(), row.groups.namespace, row.groups.workload_kind, row.groups.workload);
  }

  function podStatusFor(cluster, namespace, kind, name) {
    if (!name) return null;
    const items = deliveryManagedFor(cluster, namespace, kind, name);
    for (let i = 0; i < items.length; i++) {
      if (items[i].pods) return items[i].pods;
    }
    return null;
  }

  function podStatusBadgeHTML(pods) {
    if (!pods) return "";
    const phase = String(pods.phase || "Unknown");
    const cls = phase.toLowerCase().replace(/[^a-z0-9]+/g, "-");
    const desired = Number(pods.desired || 0);
    const ready = Number(pods.ready || 0);
    let text = desired > 0 ? ready + "/" + desired + " " + phase : phase;
    const flags = [];
    if (Number(pods.resizing || 0) > 0) flags.push("resizing");
    if (Number(pods.deferred || 0) > 0) flags.push("deferred");
    if (Number(pods.infeasible || 0) > 0) flags.push("infeasible");
    if (flags.length) text += " · " + flags.join(" · ");
    const details = [
      ready + " ready",
      Number(pods.running || 0) + " running",
      Number(pods.pending || 0) + " pending",
      Number(pods.failed || 0) + " failed",
      Number(pods.restarts || 0) + " restarts"
    ];
    if (Number(pods.resizing || 0) > 0) details.push(Number(pods.resizing) + " resizing");
    if (Number(pods.deferred || 0) > 0) details.push(Number(pods.deferred) + " resize deferred");
    if (Number(pods.infeasible || 0) > 0) details.push(Number(pods.infeasible) + " resize infeasible");
    if (pods.message) details.push(pods.message);
    return '<span class="pod-status ' + esc(cls) + '" title="' + esc(details.join(" · ")) + '">' + esc(text) + '</span>';
  }

  function podStatusHTML(cluster, namespace, kind, name) {
    return podStatusBadgeHTML(podStatusFor(cluster, namespace, kind, name));
  }

  function podStatusTextFor(cluster, namespace, kind, name) {
    const pods = podStatusFor(cluster, namespace, kind, name);
    if (!pods) return "";
    const desired = Number(pods.desired || 0);
    const ready = Number(pods.ready || 0);
    let text = desired > 0 ? ready + "/" + desired + " " + (pods.phase || "Unknown") : (pods.phase || "");
    if (Number(pods.resizing || 0) > 0) text += " · resizing";
    if (Number(pods.deferred || 0) > 0) text += " · deferred";
    if (Number(pods.infeasible || 0) > 0) text += " · infeasible";
    return text;
  }

  function openDelivery(item) {
    if (!item) return;
    const label = item.providerLabel || item.provider || "GitOps";
    const current = item.current || {};
    const containers = current.containers || [];
    const replicaText = current.replicas == null ? "—" : String(current.replicas);
    $("delivery-modal").hidden = false;
    document.body.classList.add("action-open");
    $("delivery-provider").textContent = label;
    $("delivery-title").textContent = item.name || "—";
    $("delivery-sub").textContent = [item.cluster, item.namespace, item.kind].filter(Boolean).join(" · ");
    $("delivery-status").className = "action-status";
    $("delivery-status").textContent = item.provider === "direct"
      ? "Direct Kubernetes workload (no GitOps controller)."
      : "Managed by " + label + ".";
    const info = [];
    if (item.application) info.push('<span>Application <strong>' + esc(item.application) + '</strong></span>');
    if (item.repository) info.push('<span>Repository <a href="' + esc(item.repositoryLink || item.repository) + '" target="_blank" rel="noreferrer">' + esc(item.repository) + '</a></span>');
    if (item.revision) info.push('<span>Revision <strong>' + esc(item.revision) + '</strong></span>');
    if (item.path) info.push('<span>Path <strong>' + esc(item.path) + '</strong></span>');
    const status = [item.syncStatus, item.healthStatus].filter(Boolean).join(" · ");
    if (status) info.push('<span>Status <strong>' + esc(status) + '</strong></span>');
    if (item.pods) info.push('<span>Pods ' + podStatusBadgeHTML(item.pods) + '</span>');
    info.push('<span>Current scale <strong>' + esc(replicaText) + ' replica(s)</strong></span>');
    $("delivery-info").innerHTML = info.join("");
    $("delivery-info").hidden = false;
    const links = [];
    if (item.url) links.push('<a class="action-link" href="' + esc(item.url) + '" target="_blank" rel="noreferrer">Open in ' + esc(label) + ' ↗</a>');
    if (item.repositoryLink || item.repository) links.push('<a class="action-link" href="' + esc(item.repositoryLink || item.repository) + '" target="_blank" rel="noreferrer">Open repository ↗</a>');
    $("delivery-links").innerHTML = links.join("");
    $("delivery-links").hidden = !links.length;
    let html = '<div class="action-meta"><span>Resource <strong>' + esc(item.kind || "") + "/" + esc(item.name || "") + '</strong></span><span>Current scale <strong>' + esc(replicaText) + ' replica(s)</strong></span></div>';
    if (containers.length) {
      html += '<table class="action-table"><thead><tr><th>Container</th><th class="num">CPU req</th><th class="num">RAM req</th><th class="num">CPU limit</th><th class="num">RAM limit</th></tr></thead><tbody>';
      containers.forEach(function (container) {
        html += '<tr><td class="mono">' + esc(container.name) + '</td>' +
          '<td class="num">' + esc(formatCores(container.cpuRequest)) + '</td>' +
          '<td class="num">' + esc(formatBytes(container.ramRequestBytes)) + '</td>' +
          '<td class="num">' + esc(actionLimit(container.cpuLimit, formatCores)) + '</td>' +
          '<td class="num">' + esc(actionLimit(container.ramLimitBytes, formatBytes)) + '</td></tr>';
      });
      html += '</tbody></table>';
    } else {
      html += '<p class="settings-note">No container requests were found in the live manifest.</p>';
    }
    $("delivery-current").innerHTML = html;
    $("delivery-current").hidden = false;
  }

  function closeDelivery() {
    $("delivery-modal").hidden = true;
    if ($("action-modal").hidden && $("history-modal").hidden && $("krr-modal").hidden) document.body.classList.remove("action-open");
  }

  function windowHours() {
    const hours = { "10m": 1 / 6, "1h": 1, "6h": 6, "24h": 24, "7d": 168, "30d": 720 };
    return hours[state.window] || 0;
  }

  function formatHourSpan(hours) {
    const value = Number(hours || 0);
    if (value >= 48) return (value / 24).toFixed(value % 24 === 0 ? 0 : 1) + "d";
    if (value >= 1) return value.toFixed(value < 10 ? 1 : 0) + "h";
    return (value * 60).toFixed(0) + "m";
  }

  function coverageText(data, fallbackHours) {
    const windowHours = Number((data && data.windowHours) || fallbackHours || 0);
    const covered = Number((data && data.coverageHours) || windowHours || 0);
    if (windowHours <= 0 || covered >= windowHours * 0.98) return "";
    return formatHourSpan(covered) + " of " + formatHourSpan(windowHours) + " data";
  }

  function fallbackCluster() {
    if (state.cluster) return state.cluster;
    return state.clusters.length === 1 ? state.clusters[0] : "";
  }

  function actionTargetFromRow(row) {
    if (!row || !row.groups || !row.groups.workload) return null;
    const hours = Number(row.coverageHours || windowHours() || 0);
    let cpu = Number(row.targetCpuCores || 0);
    let ram = Number(row.targetRamBytes || 0);
    if (!cpu && hours > 0) cpu = Number(row.cpuUsageHours || 0) / hours * 1.2;
    if (!ram && hours > 0) ram = Number(row.ramUsageByteHours || 0) / hours * 1.2;
    return {
      cluster: row.groups.cluster || fallbackCluster(),
      namespace: row.groups.namespace || "",
      workload: row.groups.workload,
      kind: row.groups.workload_kind || "",
      cpu: cpu,
      ram: ram
    };
  }

  function actionTargetFromEfficiency(row) {
    return actionTargetFromRow(row);
  }

  function actionTargetFromSavings(rec) {
    if (!rec || !rec.workload || !rec.cluster) return null;
    return {
      cluster: rec.cluster,
      namespace: rec.namespace || "",
      workload: rec.workload,
      kind: rec.workloadKind || "",
      cpu: Number(rec.targetCpuCores || 0),
      ram: Number(rec.targetRamBytes || 0)
    };
  }

  function openHistoryFromSource(source, index) {
    let target;
    if (source === "savings") target = actionTargetFromSavings(lastSavingsRows[index]);
    else if (source === "breakdown") target = actionTargetFromRow(lastBreakdownRows[index]);
    else if (source === "eco") target = actionTargetFromRow(lastEcoRows[index]);
    else target = actionTargetFromEfficiency(lastEfficiencyRows[index]);
    if (!target) {
      showError(new Error("Group the table by cluster and workload to see its history."));
      return;
    }
    if (!target.cluster) target.cluster = fallbackCluster();
    const managed = deliveryItemsForSource(source, index);
    const item = managed.find(function (entry) { return entry.provider === "argocd"; }) || managed[0];
    if (item) {
      target.cluster = item.cluster || target.cluster;
      target.namespace = item.namespace || target.namespace;
      target.workload = item.name || target.workload;
      target.kind = item.kind || target.kind;
    }
    openHistory(target);
  }

  function openHistory(target) {
    historyRequest += 1;
    const request = historyRequest;
    $("history-modal").hidden = false;
    document.body.classList.add("action-open");
    $("history-title").textContent = target.workload;
    $("history-sub").textContent = [target.cluster, target.namespace, target.kind].filter(Boolean).join(" · ");
    $("history-status").hidden = false;
    $("history-status").className = "action-status";
    $("history-status").textContent = "Loading change history…";
    $("history-list").hidden = true;
    $("history-list").innerHTML = "";
    const params = new URLSearchParams({
      cluster: target.cluster,
      namespace: target.namespace,
      workload: target.workload,
      kind: target.kind || "",
      limit: "100"
    });
    fetchJSON("/api/v1/history/actions?" + params.toString())
      .then(function (data) {
        if (request !== historyRequest) return;
        renderHistoryItems(data.items || []);
      })
      .catch(function (err) {
        if (request !== historyRequest) return;
        $("history-status").hidden = false;
        $("history-status").className = "action-status err";
        $("history-status").textContent = err.message || String(err);
      });
  }

  function renderHistoryItems(items) {
    if (!items.length) {
      $("history-status").hidden = false;
      $("history-status").className = "action-status";
      $("history-status").textContent = "No changes recorded for this workload yet.";
      $("history-list").hidden = true;
      return;
    }
    $("history-status").hidden = true;
    let html = '<table class="action-table"><thead><tr><th>When</th><th>Actor</th><th>Action</th><th>Status</th><th>Details</th></tr></thead><tbody>';
    items.forEach(function (item) {
      const diff = [];
      if (item.before) diff.push('<div><span>Before</span><code>' + esc(item.before) + '</code></div>');
      if (item.after) diff.push('<div><span>After</span><code>' + esc(item.after) + '</code></div>');
      const details = '<div class="history-message">' + esc(item.message || "—") + '</div>' +
        (diff.length ? '<details class="history-diff"><summary>Before / after</summary>' + diff.join("") + '</details>' : '');
      html += '<tr>' +
        '<td class="dim">' + esc(auditWhen(item.timestamp)) + '</td>' +
        '<td>' + esc(item.actor || "—") + '</td>' +
        '<td>' + esc(item.action || "—") + '</td>' +
        '<td><span class="tag">' + esc(String(item.status || "—").toUpperCase()) + '</span></td>' +
        '<td class="history-details dim">' + details + '</td>' +
        '</tr>';
    });
    html += '</tbody></table>';
    $("history-list").innerHTML = html;
    $("history-list").hidden = false;
  }

  function closeHistory() {
    historyRequest += 1;
    $("history-modal").hidden = true;
    if ($("action-modal").hidden && $("delivery-modal").hidden && $("krr-modal").hidden) document.body.classList.remove("action-open");
  }

  function openAction(source, index) {
    let target;
    if (source === "savings") target = actionTargetFromSavings(lastSavingsRows[index]);
    else if (source === "breakdown") target = actionTargetFromRow(lastBreakdownRows[index]);
    else if (source === "eco") target = actionTargetFromRow(lastEcoRows[index]);
    else target = actionTargetFromEfficiency(lastEfficiencyRows[index]);
    if (!target) {
      showError(new Error("Group the table by cluster and workload to use actions."));
      return;
    }
    if (!target.cluster) target.cluster = fallbackCluster();
    const sourceTarget = {
      cluster: target.cluster,
      namespace: target.namespace,
      workload: target.workload,
      kind: target.kind
    };
    const managed = deliveryItemsForSource(source, index);
    const item = managed.find(function (entry) { return entry.provider === "argocd"; }) || managed[0];
    if (item) {
      target.cluster = item.cluster || target.cluster;
      target.namespace = item.namespace || target.namespace;
      target.workload = item.name || target.workload;
      target.kind = item.kind || target.kind;
    }
    if (!target.cluster) {
      showError(new Error("Select or group by a cluster to use actions."));
      return;
    }
    if (sourceTarget.namespace !== target.namespace || sourceTarget.workload !== target.workload ||
        String(sourceTarget.kind || "") !== String(target.kind || "")) {
      target.krrSource = sourceTarget;
    }
    openActionForTarget(target);
  }

  function openActionForTarget(target, options) {
    options = options || {};
    if (!target.cluster) target.cluster = fallbackCluster();
    if (!target.cluster) {
      showError(new Error("Select or group by a cluster to use actions."));
      return;
    }
    actionRequest += 1;
    actionState = target;
    actionPreviewData = null;
    prepareActionKRR();
    $("action-modal").hidden = false;
    document.body.classList.add("action-open");
    $("action-title").textContent = target.workload;
    $("action-sub").textContent = actionSubtitle(target);
    $("action-status").className = "action-status";
    $("action-status").textContent = "Resolving workload…";
    $("action-configure-row").hidden = true;
    $("action-links").hidden = true;
    $("action-links").innerHTML = "";
    $("action-warning").hidden = true;
    $("action-warning").textContent = "";
    closeScheduleEditor(true);
    renderActionSchedule(scheduleForTarget(target));
    if (options.editSchedule) openScheduleEditor(scheduleForTarget(target));
    loadSchedules().catch(function () {});
    $("action-current").hidden = true;
    $("action-current").innerHTML = "";
    $("action-scale-section").hidden = true;
    $("action-rightsize-section").hidden = true;
    $("action-result").hidden = true;
    $("action-result").textContent = "";
    $("action-cpu").value = target.cpu > 0 ? target.cpu.toFixed(3) : "";
    $("action-ram").value = target.ram > 0 ? Math.max(1, Math.round(target.ram / (1024 * 1024))) : "";
    updateActionGains();
    refreshActionPreview();
    if (!target.namespace) loadActionKRR();
  }

  function actionSubtitle(target) {
    return [target.cluster, target.namespace, target.kind].filter(Boolean).join(" · ");
  }

  function syncActionSubtitle() {
    if (!actionState) return;
    $("action-sub").textContent = actionSubtitle(actionState);
  }

  function refreshActionPreview() {
    if (!actionState) return;
    const target = actionState;
    const request = ++actionRequest;
    setActionStatus("Resolving workload…", false);
    setActionBusy(true);
    const params = new URLSearchParams({
      cluster: target.cluster,
      namespace: target.namespace,
      workload: target.workload,
      kind: target.kind || ""
    });
    fetchJSON("/api/v1/actions/preview?" + params.toString())
      .then(function (preview) {
        if (request !== actionRequest) return;
        renderActionPreview(preview);
      })
      .catch(function (err) {
        if (request !== actionRequest) return;
        setActionStatus("Could not resolve this workload.", true);
        let message = err.message || String(err);
        if (!target.namespace) {
          message += " Namespace is unknown for this grouped row; load the KRR target to identify it, or group the table by namespace and workload.";
        }
        setActionResult(false, message);
      })
      .then(function () {
        if (request === actionRequest) setActionBusy(false);
      });
  }

  function closeAction() {
    actionRequest += 1;
    actionKRRRequest += 1;
    closeActionChart();
    closeScheduleEditor(true);
    actionState = null;
    actionPreviewData = null;
    actionKRR = null;
    actionKRRSeries = null;
    $("action-modal").hidden = true;
    if ($("delivery-modal").hidden && $("history-modal").hidden && $("krr-modal").hidden) document.body.classList.remove("action-open");
  }

  function setActionBusy(busy) {
    ["action-scale", "action-rightsize"].forEach(function (id) {
      const button = $(id);
      if (button) button.disabled = !!busy;
    });
  }

  function setActionStatus(message, isError) {
    const box = $("action-status");
    box.className = "action-status" + (isError ? " err" : "");
    box.textContent = message;
  }

  function setActionResult(ok, message) {
    const box = $("action-result");
    box.hidden = false;
    box.className = "action-result " + (ok ? "ok" : "err");
    box.textContent = message;
  }

  function actionLimit(value, formatter) {
    return Number(value || 0) > 0 ? formatter(Number(value)) : "—";
  }

  function actionEconomicsInfo() {
    return actionPreviewData && actionPreviewData.economics ? actionPreviewData.economics : null;
  }

  function currentActionRequests() {
    const current = actionPreviewData && actionPreviewData.current;
    if (!current) return null;
    const containers = current.containers || [];
    let cpu = 0, ram = 0;
    containers.forEach(function (container) {
      cpu += Number(container.cpuRequest || 0);
      ram += Number(container.ramRequestBytes || 0);
    });
    return { cpu: cpu, ram: ram, replicas: Number(current.replicas || 0), containers: containers.length };
  }

  function actionMonthlyCost(cpu, ram, econ) {
    if (!econ) return 0;
    return (Number(cpu || 0) * Number(econ.cpuPricePerCoreHour || 0) + Number(ram || 0) * Number(econ.ramPricePerByteHour || 0)) * Number(econ.monthlyHours || 0);
  }

  function setGainAmount(id, amount, econ) {
    const box = $(id);
    if (!box) return;
    box.hidden = false;
    const value = Math.round(Number(amount || 0) * 100) / 100;
    if (Math.abs(value) < 0.01) {
      box.textContent = "No estimated monthly cost change.";
      box.className = "action-gain";
    } else if (value > 0) {
      box.textContent = "Potential gain " + money(value, false, econ.currency) + "/mo.";
      box.className = "action-gain";
    } else {
      box.textContent = "Potential extra cost " + money(-value, false, econ.currency) + "/mo.";
      box.className = "action-gain negative";
    }
    box.title = "Monthly estimate from last 30d prices: CPU " + moneyFine(econ.cpuPricePerCoreHour, econ.currency) + "/core-h · RAM " + moneyFine(Number(econ.ramPricePerByteHour || 0) * Math.pow(1024, 3), econ.currency) + "/GiB-h";
  }

  function setGainUnavailable(id, message) {
    const box = $(id);
    if (!box) return;
    box.hidden = false;
    box.textContent = message || "Potential gain unavailable (no current requests or pricing).";
    box.className = "action-gain dim";
    box.title = "";
  }

  function updateScheduleGain() {
    const econ = actionEconomicsInfo();
    const req = currentActionRequests();
    if (!econ || !req || !req.containers) {
      setGainUnavailable("schedule-gain");
      return;
    }
    if (!$("schedule-enabled").checked) {
      const box = $("schedule-gain");
      box.textContent = "Schedule disabled: no monthly cost change.";
      box.className = "action-gain";
      box.title = "";
      return;
    }
    const days = selectedDays("schedule-days");
    if (!days.length) {
      setGainUnavailable("schedule-gain", "Select at least one active day to estimate the gain.");
      return;
    }
    const activeReplicas = Number($("schedule-replicas").value || 1);
    const weeklyHours = weeklyScheduleHours(days, $("schedule-start").value || "09:00", $("schedule-end").value || "18:00");
    const monthlyHours = Number(econ.monthlyHours || 730);
    const activeMonthlyHours = weeklyHours * 52 / 12;
    const perReplicaMonthly = actionMonthlyCost(req.cpu, req.ram, econ);
    const baselineMonthly = perReplicaMonthly * activeReplicas;
    let scheduledMonthly = baselineMonthly;
    if ($("schedule-scale-zero").checked) {
      scheduledMonthly = perReplicaMonthly * activeReplicas * (monthlyHours > 0 ? activeMonthlyHours / monthlyHours : 0);
    }
    setGainAmount("schedule-gain", baselineMonthly - scheduledMonthly, econ);
    const box = $("schedule-gain");
    box.title = "Baseline: " + activeReplicas + " replica(s) always on. Scheduled: " + activeReplicas + " replica(s) for " + activeMonthlyHours.toFixed(1) + "h/month." + (box.title ? " " + box.title : "");
  }

  function updateActionGains() {
    const econ = actionEconomicsInfo();
    const req = currentActionRequests();
    if (!econ || !req || !req.containers) {
      setGainUnavailable("action-rightsize-gain");
      setGainUnavailable("action-scale-gain");
      updateScheduleGain();
      return;
    }
    const cpu = Number($("action-cpu").value || 0);
    const ramMiB = Number($("action-ram").value || 0);
    if (!(cpu > 0) || !(ramMiB > 0)) {
      setGainUnavailable("action-rightsize-gain", "Enter positive CPU and RAM targets to estimate the gain.");
    } else {
      const currentMonthly = actionMonthlyCost(req.cpu * req.replicas, req.ram * req.replicas, econ);
      const targetMonthly = actionMonthlyCost(cpu * req.replicas, ramMiB * 1024 * 1024 * req.replicas, econ);
      setGainAmount("action-rightsize-gain", currentMonthly - targetMonthly, econ);
    }
    if (req.replicas <= 0) {
      const box = $("action-scale-gain");
      box.textContent = "Workload is already at 0 replicas.";
      box.className = "action-gain";
      box.title = "";
    } else {
      setGainAmount("action-scale-gain", actionMonthlyCost(req.cpu * req.replicas, req.ram * req.replicas, econ), econ);
    }
    updateScheduleGain();
  }

  function renderActionPreview(preview) {
    actionPreviewData = preview || null;
    if (!preview || !preview.available) {
      const reason = (preview && preview.reason) || "No delivery provider is configured.";
      setActionStatus("This workload cannot be changed by a delivery provider.", true);
      setActionResult(false, reason + " Configure a provider to enable actions here.");
      $("action-configure-row").hidden = false;
      renderActionSchedule(scheduleForTarget(actionState));
      updateActionGains();
      return;
    }
    $("action-configure-row").hidden = true;
    const provider = preview.providerLabel || preview.provider || "delivery provider";
    const argo = preview.argo || {};
    const resource = preview.resource || {};
    const current = preview.current || {};
    const containers = current.containers || [];
    setActionStatus("Resolved through " + provider + ". Review the live workload before applying a change.", false);

    const links = [];
    if (argo.url) links.push('<a class="action-link" href="' + esc(argo.url) + '" target="_blank" rel="noreferrer">Open in ' + esc(provider) + ' ↗</a>');
    if (argo.repoLink || argo.repoUrl) links.push('<a class="action-link" href="' + esc(argo.repoLink || argo.repoUrl) + '" target="_blank" rel="noreferrer">Open repository ↗</a>');
    const meta = [argo.application, argo.path, argo.revision, argo.syncStatus, argo.healthStatus].filter(Boolean).join(" · ");
    if (meta) links.push('<span class="action-link-meta mono">' + esc(meta) + '</span>');
    $("action-links").innerHTML = links.join("");
    $("action-links").hidden = !links.length;

    if (preview.warning) {
      $("action-warning").hidden = false;
      $("action-warning").textContent = preview.warning;
    }

    renderActionSchedule(preview.schedule || scheduleForTarget(actionState));

    const replicaText = current.replicas == null ? "—" : String(current.replicas);
    let html = '<div class="action-meta"><span>Resource <strong>' + esc(resource.kind || "") + "/" + esc(resource.name || "") + '</strong></span><span>Replicas <strong>' + esc(replicaText) + '</strong></span>';
    if (preview.pods) html += '<span>Pods ' + podStatusBadgeHTML(preview.pods) + '</span>';
    html += '</div>';
    if (containers.length) {
      html += '<table class="action-table"><thead><tr><th>Container</th><th class="num">CPU req</th><th class="num">RAM req</th><th class="num">CPU limit</th><th class="num">RAM limit</th></tr></thead><tbody>';
      containers.forEach(function (container) {
        html += '<tr><td class="mono">' + esc(container.name) + '</td>' +
          '<td class="num">' + esc(formatCores(container.cpuRequest)) + '</td>' +
          '<td class="num">' + esc(formatBytes(container.ramRequestBytes)) + '</td>' +
          '<td class="num">' + esc(actionLimit(container.cpuLimit, formatCores)) + '</td>' +
          '<td class="num">' + esc(actionLimit(container.ramLimitBytes, formatBytes)) + '</td></tr>';
      });
      html += '</tbody></table>';
    } else {
      html += '<p class="settings-note">No container requests were found in the live manifest.</p>';
    }
    $("action-current").innerHTML = html;
    $("action-current").hidden = false;

    const replicas = Number(current.replicas || 0);
    if (resource.scalable) {
      $("action-scale-section").hidden = false;
      $("action-scale-note").textContent = replicas > 0
        ? "Current replicas: " + replicas + ". This patches the live resource through " + provider + "."
        : "This workload is already scaled to zero.";
      $("action-scale").disabled = replicas === 0;
    }

    if (containers.length) {
      $("action-rightsize-section").hidden = false;
      if (!$("action-cpu").value) {
        let cpu = 0, ram = 0;
        containers.forEach(function (container) {
          cpu += Number(container.cpuRequest || 0);
          ram += Number(container.ramRequestBytes || 0);
        });
        $("action-cpu").value = cpu > 0 ? cpu.toFixed(3) : "";
        $("action-ram").value = ram > 0 ? Math.max(1, Math.round(ram / (1024 * 1024))) : "";
      }
    }
    updateActionGains();
  }

  function applyScale() {
    if (!actionState) return;
    if (!window.confirm("Scale " + actionState.namespace + "/" + actionState.workload + " to zero?")) return;
    setActionBusy(true);
    setActionStatus("Submitting scale…", false);
    fetchJSON("/api/v1/actions/scale", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        cluster: actionState.cluster,
        namespace: actionState.namespace,
        workload: actionState.workload,
        kind: actionState.kind,
        replicas: 0
      })
    }).then(function (result) {
      setActionStatus("Change submitted.", false);
      setActionResult(true, result.message || "Scale request accepted.");
      setActionBusy(false);
      setTimeout(refresh, 2500);
    }).catch(function (err) {
      setActionStatus("Scale failed.", true);
      setActionResult(false, err.message || String(err));
      setActionBusy(false);
    });
  }

  function applyRightsize() {
    if (!actionState) return;
    const cpu = Number($("action-cpu").value);
    const ramMiB = Number($("action-ram").value);
    if (!(cpu > 0) || !(ramMiB > 0)) {
      setActionResult(false, "Enter positive CPU (cores) and RAM (MiB) targets.");
      return;
    }
    if (!window.confirm("Apply " + cpu.toFixed(3) + " CPU cores and " + ramMiB + " MiB RAM to " + actionState.namespace + "/" + actionState.workload + "?")) return;
    setActionBusy(true);
    setActionStatus("Submitting rightsize…", false);
    fetchJSON("/api/v1/actions/rightsize", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        cluster: actionState.cluster,
        namespace: actionState.namespace,
        workload: actionState.workload,
        kind: actionState.kind,
        cpuCores: cpu,
        ramBytes: Math.round(ramMiB * 1024 * 1024)
      })
    }).then(function (result) {
      setActionStatus("Change submitted.", false);
      setActionResult(true, result.message || "Resource requests updated.");
      setActionBusy(false);
      setTimeout(refresh, 2500);
    }).catch(function (err) {
      setActionStatus("Rightsize failed.", true);
      setActionResult(false, err.message || String(err));
      setActionBusy(false);
    });
  }

  function prepareActionKRR() {
    actionKRRRequest += 1;
    actionKRR = null;
    actionKRRSeries = null;
    const section = $("action-krr-section");
    if (section) section.hidden = false;
    const result = $("action-krr-result");
    if (result) {
      result.hidden = true;
      result.innerHTML = "";
    }
    const button = $("action-krr-load");
    if (button) {
      button.disabled = false;
      button.textContent = "Load KRR target";
    }
    [
      ["action-krr-window", "krr-window"],
      ["action-krr-percentile", "krr-percentile"],
      ["action-krr-memory", "krr-memory"],
      ["action-krr-points", "krr-points"]
    ].forEach(function (pair) {
      const from = $(pair[1]), to = $(pair[0]);
      if (from && to) to.value = from.value;
    });
  }

  function actionKRRParams(target) {
    return new URLSearchParams({
      window: $("action-krr-window") ? $("action-krr-window").value : "7d",
      cpu_percentile: $("action-krr-percentile") ? $("action-krr-percentile").value : "95",
      memory_buffer: $("action-krr-memory") ? $("action-krr-memory").value : "15",
      points_required: $("action-krr-points") ? $("action-krr-points").value : "100",
      cluster: target.cluster,
      namespace: target.namespace,
      workload: target.workload,
      kind: target.kind || ""
    });
  }

  async function loadActionKRR() {
    if (!actionState) return;
    const target = {
      cluster: actionState.cluster,
      namespace: actionState.namespace,
      workload: actionState.workload,
      kind: actionState.kind
    };
    const request = ++actionKRRRequest;
    const button = $("action-krr-load");
    const result = $("action-krr-result");
    if (button) {
      button.disabled = true;
      button.textContent = "Loading…";
    }
    if (result) {
      result.hidden = true;
      result.innerHTML = "";
    }
    try {
      let data = await fetchJSON("/api/v1/recommendations/krr?" + actionKRRParams(target).toString());
      if (request !== actionKRRRequest) return;
      let rows = data.recommendations || [];
      let row = rows.find(function (entry) {
        return entry.namespace === target.namespace && entry.workload === target.workload;
      }) || rows[0];
      let fallbackWorkload = "";
      if (!row && actionState.krrSource) {
        const source = actionState.krrSource;
        data = await fetchJSON("/api/v1/recommendations/krr?" + actionKRRParams(source).toString());
        if (request !== actionKRRRequest) return;
        rows = data.recommendations || [];
        row = rows.find(function (entry) {
          return entry.namespace === source.namespace && entry.workload === source.workload;
        }) || rows[0];
        if (row) fallbackWorkload = source.workload || row.workload || "";
      }
      if (!row) {
        if (result) {
          result.hidden = false;
          result.innerHTML = '<span class="action-krr-note">No KRR recommendation for this workload in the selected history.</span>';
        }
        return;
      }
      let inferred = false;
      if (!actionState.namespace && row.namespace) {
        actionState.namespace = row.namespace;
        inferred = true;
      }
      if (!actionState.kind && row.workloadKind) {
        actionState.kind = row.workloadKind;
        inferred = true;
      }
      if (!actionState.cluster && row.cluster) {
        actionState.cluster = row.cluster;
        inferred = true;
      }
      if (inferred) {
        syncActionSubtitle();
        refreshActionPreview();
      }
      actionKRR = row;
      actionKRRSeries = data.series && (!data.series.cluster || data.series.cluster === actionState.cluster) ? data.series : null;
      renderActionKRR(row, data, fallbackWorkload);
    } catch (err) {
      if (request !== actionKRRRequest) return;
      if (result) {
        result.hidden = false;
        result.innerHTML = '<span class="action-krr-note">' + esc(err.message || String(err)) + '</span>';
      }
    } finally {
      if (request === actionKRRRequest && button) {
        button.disabled = false;
        button.textContent = "Reload KRR target";
      }
    }
  }

  function formatActionRange(from, to) {
    if (!from || !to) return "";
    const format = function (value) {
      const date = new Date(value);
      if (Number.isNaN(date.getTime())) return "";
      return date.toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
    };
    return format(from) + " → " + format(to);
  }

  function seriesPeak(points) {
    let max = 0;
    (points || []).forEach(function (point) {
      const value = Number(point.v || 0);
      if (value > max) max = value;
    });
    return max;
  }

  function actionKRRStat(label, value) {
    return '<div class="action-krr-stat"><span>' + esc(label) + '</span><strong>' + value + '</strong></div>';
  }

  function renderActionKRR(row, data, fallbackWorkload) {
    const result = $("action-krr-result");
    if (!result) return;
    const cpu = row.krrCpuAvailable ? formatCoresFine(row.krrCpuCores) : "—";
    let ram = row.krrRamAvailable ? formatBytes(row.krrRamBytes) : "—";
    if (row.krrOomKilled) {
      ram += ' <span class="krr-oom" title="OOMKilled detected; RAM target includes a VPA-style bump">OOM</span>';
    }
    const canUse = row.krrCpuAvailable || row.krrRamAvailable;
    const series = actionKRRSeries;
    const hasSeries = !!(series && ((series.cpu || []).length || (series.ram || []).length));
    const range = [];
    if (data) {
      const span = formatActionRange(data.from, data.to);
      if (span) range.push("Range " + span);
      if (data.step) range.push("step " + data.step);
      if (data.cpuPercentile) range.push("CPU p" + Number(data.cpuPercentile).toFixed(0));
      if (data.memoryBufferPercent != null) range.push("RAM +" + Number(data.memoryBufferPercent).toFixed(0) + "%");
      if (data.pointsRequired) range.push("min " + Number(data.pointsRequired).toFixed(0) + " points");
      if (data.oomBumpUpRatio) range.push("OOM ×" + Number(data.oomBumpUpRatio).toFixed(2));
    }
    const peakCPU = hasSeries ? seriesPeak(series.cpu) : 0;
    const peakRAM = hasSeries ? seriesPeak(series.ram) : 0;
    const warnings = (data && data.warnings) || [];
    const seriesNote = !hasSeries && warnings.length
      ? '<span class="action-krr-note">Time series unavailable: ' + esc(warnings[warnings.length - 1]) + '</span>'
      : "";
    const oomNote = row.krrOomKilled
      ? '<span class="action-krr-note">OOMKilled detected: KRR RAM uses max(request or peak + 100Mi, usage × OOM ratio).</span>'
      : "";
    const fallbackNote = fallbackWorkload
      ? '<span class="action-krr-note">KRR matched the underlying pod ' + esc(fallbackWorkload) + '.</span>'
      : "";
    const charts = hasSeries
      ? '<div class="action-krr-charts">' +
          '<section class="krr-chart-card"><div class="krr-chart-head"><h3>CPU usage over time</h3><div class="krr-chart-tools"><span class="panel-meta">cores</span><button class="ghost mini" type="button" data-action-chart-open="cpu">Expand</button></div></div><div class="krr-chart-wrap" data-action-chart-open="cpu"><canvas id="action-krr-cpu-chart" aria-label="CPU usage, current request, KRR and OpenCost targets over time"></canvas></div></section>' +
          '<section class="krr-chart-card"><div class="krr-chart-head"><h3>RAM usage over time</h3><div class="krr-chart-tools"><span class="panel-meta">working set</span><button class="ghost mini" type="button" data-action-chart-open="ram">Expand</button></div></div><div class="krr-chart-wrap" data-action-chart-open="ram"><canvas id="action-krr-ram-chart" aria-label="RAM usage, current request, KRR and OpenCost targets over time"></canvas></div></section>' +
        '</div>'
      : "";
    result.hidden = false;
    result.innerHTML =
      '<div class="action-krr-range">' + range.map(function (item) { return '<span>' + esc(item) + '</span>'; }).join("") + '</div>' +
      '<div class="action-krr-summary">' +
        actionKRRStat("KRR target", "CPU " + esc(cpu) + " · RAM " + ram) +
        actionKRRStat("Current request", "CPU " + esc(formatCoresFine(row.currentCpuCores)) + " · RAM " + esc(formatBytes(row.currentRamBytes))) +
        actionKRRStat("OpenCost target", "CPU " + esc(formatCoresFine(row.openCostTargetCpuCores)) + " · RAM " + esc(formatBytes(row.openCostTargetRamBytes))) +
        (hasSeries ? actionKRRStat("Observed peak", "CPU " + esc(formatCoresFine(peakCPU)) + " · RAM " + esc(formatBytes(peakRAM))) : "") +
        actionKRRStat("Data", esc(String(Number(row.krrPods || 0))) + " pods · " + esc(String(Number(row.krrContainers || 0))) + " containers") +
        actionKRRStat("Match", esc(krrMatchLabel(row.match || "missing"))) +
      '</div>' +
      charts +
      (seriesNote || oomNote || fallbackNote ? '<div class="action-krr-note">' + [seriesNote, oomNote, fallbackNote].filter(Boolean).join(" ") + '</div>' : "") +
      '<div class="action-krr-actions"><button class="ghost mini" id="action-krr-use" type="button"' +
      (canUse ? "" : " disabled") + '>Use KRR targets</button>' +
      '<span class="action-krr-note">Only fills the fields; Apply requests is still required.</span></div>';
    const use = $("action-krr-use");
    if (use) use.addEventListener("click", useActionKRR);
    result.querySelectorAll("[data-action-chart-open]").forEach(function (target) {
      target.addEventListener("click", function () {
        openActionChart(target.dataset.actionChartOpen);
      });
    });
    if (hasSeries) requestAnimationFrame(drawActionKRRSeries);
  }

  function drawActionKRRSeries() {
    const series = actionKRRSeries;
    const row = actionKRR;
    if (!series || !row) return;
    drawActionKRRChart("action-krr-cpu-chart", series.cpu || [], {
      current: Number(row.currentCpuCores || 0),
      krr: row.krrCpuAvailable ? Number(row.krrCpuCores || 0) : 0,
      openCost: Number(row.openCostTargetCpuCores || 0),
      format: formatCoresFine
    });
    drawActionKRRChart("action-krr-ram-chart", series.ram || [], {
      current: Number(row.currentRamBytes || 0),
      krr: row.krrRamAvailable ? Number(row.krrRamBytes || 0) : 0,
      openCost: Number(row.openCostTargetRamBytes || 0),
      format: formatBytes
    });
  }

  function actionChartTime(ms) {
    return new Date(ms).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  }

  function actionChartConfig(metric) {
    if (!actionKRR) return null;
    const series = actionKRRSeries || {};
    const ram = metric === "ram";
    return {
      metric: metric,
      title: ram ? "RAM usage over time" : "CPU usage over time",
      unit: ram ? "working set" : "cores",
      points: (ram ? series.ram : series.cpu) || [],
      current: Number(ram ? actionKRR.currentRamBytes : actionKRR.currentCpuCores) || 0,
      krr: (ram ? actionKRR.krrRamAvailable : actionKRR.krrCpuAvailable)
        ? Number(ram ? actionKRR.krrRamBytes : actionKRR.krrCpuCores) || 0
        : 0,
      openCost: Number(ram ? actionKRR.openCostTargetRamBytes : actionKRR.openCostTargetCpuCores) || 0,
      format: ram ? formatBytes : formatCoresFine
    };
  }

  function actionChartPoints(rawPoints) {
    return (rawPoints || []).map(function (point) {
      return { t: Number(point.t || 0) * 1000, v: Number(point.v || 0) };
    }).filter(function (point) {
      return Number.isFinite(point.t) && Number.isFinite(point.v);
    });
  }

  function actionVisibleRangeText(config) {
    const points = actionChartPoints(config && config.points);
    if (!points.length) return "no samples";
    const first = points[0].t;
    const last = points[points.length - 1].t;
    const span = last - first || 1;
    const view = actionChartState.view;
    const lo = first + span * Math.min(view.start, view.end);
    const hi = first + span * Math.max(view.start, view.end);
    return actionChartTime(lo) + " → " + actionChartTime(hi);
  }

  function updateActionChartChrome() {
    const config = actionChartConfig(actionChartState.metric);
    if (!config) return;
    const title = $("action-chart-title");
    const sub = $("action-chart-sub");
    const range = $("action-chart-range");
    const windowLabel = $("action-chart-window");
    if (title) title.textContent = config.title;
    if (sub) sub.textContent = config.unit + " · " + actionVisibleRangeText(config);
    if (range) range.textContent = Math.round((actionChartState.view.end - actionChartState.view.start) * 100) + "%";
    if (windowLabel) windowLabel.textContent = actionVisibleRangeText(config);
    document.querySelectorAll("[data-action-chart-metric]").forEach(function (button) {
      const on = button.dataset.actionChartMetric === actionChartState.metric;
      button.classList.toggle("on", on);
      button.setAttribute("aria-selected", on ? "true" : "false");
    });
  }

  function openActionChart(metric) {
    const modal = $("action-chart-modal");
    if (!modal || !actionKRR || !actionKRRSeries) return;
    actionChartState.metric = metric === "ram" ? "ram" : "cpu";
    actionChartState.view = { start: 0, end: 1 };
    actionChartState.hoverT = null;
    actionChartState.drag = null;
    actionChartState.layout = null;
    modal.hidden = false;
    document.body.classList.add("action-open");
    updateActionChartChrome();
    requestAnimationFrame(drawActionChartModal);
  }

  function closeActionChart() {
    const modal = $("action-chart-modal");
    if (!modal || modal.hidden) return;
    modal.hidden = true;
    actionChartState.hoverT = null;
    actionChartState.drag = null;
    actionChartState.layout = null;
    const tip = $("action-chart-tooltip");
    if (tip) tip.hidden = true;
    if ($("action-modal").hidden && $("delivery-modal").hidden && $("history-modal").hidden && $("krr-modal").hidden) {
      document.body.classList.remove("action-open");
    }
  }

  function drawActionChartModal() {
    const modal = $("action-chart-modal");
    if (!modal || modal.hidden) return;
    const config = actionChartConfig(actionChartState.metric);
    if (!config) return;
    updateActionChartChrome();
    const layout = drawActionKRRChart("action-chart-canvas", config.points, config, {
      view: actionChartState.view,
      hoverT: actionChartState.hoverT
    });
    actionChartState.layout = layout;
    renderActionChartTooltip(layout, config);
  }

  function renderActionChartTooltip(layout, config) {
    const tip = $("action-chart-tooltip");
    const stage = $("action-chart-stage");
    const canvas = $("action-chart-canvas");
    if (!tip || !stage || !canvas) return;
    if (!layout || !layout.points.length || actionChartState.hoverT == null) {
      tip.hidden = true;
      return;
    }
    let nearest = layout.points[0];
    let distance = Infinity;
    layout.points.forEach(function (point) {
      const delta = Math.abs(point.t - actionChartState.hoverT);
      if (delta < distance) {
        distance = delta;
        nearest = point;
      }
    });
    tip.innerHTML = '<strong>' + esc(actionChartTime(nearest.t)) + '</strong>' + esc(config.format(nearest.v)) + ' usage';
    tip.hidden = false;
    const stageRect = stage.getBoundingClientRect();
    const canvasRect = canvas.getBoundingClientRect();
    const width = tip.offsetWidth || 160;
    const height = tip.offsetHeight || 42;
    let left = (canvasRect.left - stageRect.left) + layout.xAt(nearest.t) + 12;
    let top = (canvasRect.top - stageRect.top) + layout.yAt(nearest.v) - 10;
    if (left + width > stageRect.width - 6) left = (canvasRect.left - stageRect.left) + layout.xAt(nearest.t) - width - 12;
    if (left < 6) left = 6;
    if (top + height > stageRect.height - 6) top = stageRect.height - height - 6;
    if (top < 6) top = 6;
    tip.style.left = left + "px";
    tip.style.top = top + "px";
  }

  function zoomActionChart(factor, anchor) {
    const view = actionChartState.view;
    const span = Math.max(0.02, Math.min(1, (view.end - view.start) * factor));
    const focus = view.start + (view.end - view.start) * Math.max(0, Math.min(1, anchor));
    let start = focus - span * Math.max(0, Math.min(1, anchor));
    if (start < 0) start = 0;
    if (start + span > 1) start = 1 - span;
    actionChartState.view = { start: start, end: start + span };
    actionChartState.hoverT = null;
    drawActionChartModal();
  }

  function setActionChartMetric(metric) {
    actionChartState.metric = metric === "ram" ? "ram" : "cpu";
    actionChartState.view = { start: 0, end: 1 };
    actionChartState.hoverT = null;
    drawActionChartModal();
  }

  function drawActionKRRChart(canvasId, rawPoints, config, opts) {
    opts = opts || {};
    const canvas = $(canvasId);
    if (!canvas) return null;
    const rect = canvas.getBoundingClientRect();
    if (rect.width < 20 || rect.height < 20) return null;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.floor(rect.width * dpr));
    canvas.height = Math.max(1, Math.floor(rect.height * dpr));
    const ctx = canvas.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, rect.width, rect.height);
    const light = currentTheme() === "light";
    const colors = {
      text: light ? "#5a6b60" : "#5d7085",
      grid: light ? "rgba(23,62,46,0.10)" : "rgba(148,163,184,0.10)",
      crosshair: light ? "rgba(37,99,235,0.35)" : "rgba(96,165,250,0.45)",
      usage: light ? "#2563eb" : "#60a5fa",
      current: light ? "#94a3b8" : "#475569",
      krr: light ? "#d97706" : "#fbbf24",
      openCost: light ? "#0f9e86" : "#2dd4bf"
    };
    const allPoints = actionChartPoints(rawPoints);
    if (!allPoints.length) {
      ctx.fillStyle = colors.text;
      ctx.font = "11px ui-monospace, monospace";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("No samples for this metric", rect.width / 2, rect.height / 2);
      return null;
    }
    let points = allPoints;
    let timeMin = allPoints[0].t;
    let timeMax = allPoints[allPoints.length - 1].t;
    if (opts.view) {
      const first = allPoints[0].t;
      const last = allPoints[allPoints.length - 1].t;
      const span = last - first || 1;
      const startFraction = Math.max(0, Math.min(1, Number(opts.view.start) || 0));
      const endFraction = Math.max(0, Math.min(1, Number(opts.view.end) || 1));
      const lo = first + span * Math.min(startFraction, endFraction);
      const hi = first + span * Math.max(startFraction, endFraction);
      const subset = allPoints.filter(function (point) { return point.t >= lo && point.t <= hi; });
      if (subset.length >= 2) {
        points = subset;
        timeMin = lo;
        timeMax = hi;
      }
    }
    const targets = [
      { label: "req", value: Number(config.current || 0), color: colors.current, dash: [5, 4] },
      { label: "KRR", value: Number(config.krr || 0), color: colors.krr, dash: [7, 4] },
      { label: "OpenCost", value: Number(config.openCost || 0), color: colors.openCost, dash: [2, 4] }
    ].filter(function (target) { return target.value > 0; });
    let max = 0;
    points.forEach(function (point) { max = Math.max(max, point.v); });
    targets.forEach(function (target) { max = Math.max(max, target.value); });
    max = max || 1;
    max *= 1.12;
    const pad = { l: 58, r: 50, t: 28, b: 22 };
    const w = rect.width - pad.l - pad.r;
    const h = rect.height - pad.t - pad.b;
    const timeSpan = timeMax - timeMin || 1;
    const xAt = function (timestamp) {
      return pad.l + ((timestamp - timeMin) / timeSpan) * w;
    };
    const yAt = function (value) {
      return pad.t + h - (Math.max(0, Math.min(max, value)) / max) * h;
    };
    ctx.font = "9px ui-monospace, monospace";
    ctx.textBaseline = "middle";
    const ticks = 4;
    for (let i = 0; i <= ticks; i++) {
      const value = max * (1 - i / ticks);
      const y = pad.t + (h * i) / ticks;
      ctx.strokeStyle = colors.grid;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(pad.l, y);
      ctx.lineTo(pad.l + w, y);
      ctx.stroke();
      ctx.fillStyle = colors.text;
      ctx.textAlign = "right";
      ctx.textBaseline = "middle";
      ctx.fillText(config.format(value), pad.l - 6, y);
    }
    ctx.textBaseline = "top";
    const labelCount = rect.width >= 620 ? 5 : 3;
    for (let i = 0; i < labelCount; i++) {
      const x = pad.l + (w * i) / Math.max(1, labelCount - 1);
      const timestamp = timeMin + (timeSpan * i) / Math.max(1, labelCount - 1);
      ctx.textAlign = i === 0 ? "left" : (i === labelCount - 1 ? "right" : "center");
      ctx.fillStyle = colors.text;
      ctx.fillText(actionChartTime(timestamp), x, pad.t + h + 4);
    }
    const line = function () {
      ctx.beginPath();
      points.forEach(function (point, index) {
        const x = xAt(point.t), y = yAt(point.v);
        if (index === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
      });
    };
    ctx.save();
    ctx.beginPath();
    ctx.moveTo(xAt(points[0].t), pad.t + h);
    points.forEach(function (point) { ctx.lineTo(xAt(point.t), yAt(point.v)); });
    ctx.lineTo(xAt(points[points.length - 1].t), pad.t + h);
    ctx.closePath();
    ctx.globalAlpha = 0.12;
    ctx.fillStyle = colors.usage;
    ctx.fill();
    ctx.restore();
    ctx.strokeStyle = colors.usage;
    ctx.lineWidth = 1.8;
    ctx.lineJoin = "round";
    ctx.lineCap = "round";
    line();
    ctx.stroke();
    targets.forEach(function (target) {
      const y = yAt(target.value);
      ctx.save();
      ctx.strokeStyle = target.color;
      ctx.lineWidth = 1.3;
      ctx.setLineDash(target.dash);
      ctx.beginPath();
      ctx.moveTo(pad.l, y);
      ctx.lineTo(pad.l + w, y);
      ctx.stroke();
      ctx.restore();
      ctx.fillStyle = target.color;
      ctx.font = "8.5px ui-monospace, monospace";
      ctx.textAlign = "left";
      ctx.textBaseline = "middle";
      ctx.fillText(config.format(target.value), pad.l + w + 4, y);
    });
    if (opts.hoverT != null) {
      let nearest = points[0];
      let distance = Infinity;
      points.forEach(function (point) {
        const delta = Math.abs(point.t - opts.hoverT);
        if (delta < distance) {
          distance = delta;
          nearest = point;
        }
      });
      const hx = xAt(nearest.t);
      const hy = yAt(nearest.v);
      ctx.save();
      ctx.strokeStyle = colors.crosshair;
      ctx.lineWidth = 1;
      ctx.setLineDash([3, 3]);
      ctx.beginPath();
      ctx.moveTo(hx, pad.t);
      ctx.lineTo(hx, pad.t + h);
      ctx.stroke();
      ctx.restore();
      ctx.fillStyle = colors.usage;
      ctx.beginPath();
      ctx.arc(hx, hy, 3.5, 0, Math.PI * 2);
      ctx.fill();
    }
    const legend = [{ label: "usage", color: colors.usage }].concat(targets.map(function (target) {
      return { label: target.label, color: target.color };
    }));
    let legendX = pad.l;
    ctx.font = "9px ui-monospace, monospace";
    ctx.textBaseline = "middle";
    ctx.textAlign = "left";
    legend.forEach(function (item) {
      ctx.fillStyle = item.color;
      ctx.fillRect(legendX, 9, 8, 8);
      ctx.fillStyle = colors.text;
      ctx.fillText(item.label, legendX + 12, 13);
      legendX += 12 + ctx.measureText(item.label).width + 12;
    });
    return { points: points, timeMin: timeMin, timeMax: timeMax, xAt: xAt, yAt: yAt, pad: pad, w: w, h: h };
  }

  function useActionKRR() {
    if (!actionKRR) return;
    if (actionKRR.krrCpuAvailable) {
      $("action-cpu").value = Number(actionKRR.krrCpuCores || 0).toFixed(3);
    }
    if (actionKRR.krrRamAvailable) {
      $("action-ram").value = Math.max(1, Math.round(Number(actionKRR.krrRamBytes || 0) / (1024 * 1024)));
    }
    setActionStatus("KRR targets loaded. Review and click Apply requests to submit.", false);
  }

  function bindActionChart() {
    const modal = $("action-chart-modal");
    if (!modal) return;
    const closeButton = $("action-chart-close");
    if (closeButton) closeButton.addEventListener("click", closeActionChart);
    document.querySelectorAll("[data-action-chart-close]").forEach(function (element) {
      element.addEventListener("click", closeActionChart);
    });
    const zoomIn = $("action-chart-in");
    if (zoomIn) zoomIn.addEventListener("click", function () { zoomActionChart(0.6, 0.5); });
    const zoomOut = $("action-chart-out");
    if (zoomOut) zoomOut.addEventListener("click", function () { zoomActionChart(1 / 0.6, 0.5); });
    const reset = $("action-chart-reset");
    if (reset) reset.addEventListener("click", function () {
      actionChartState.view = { start: 0, end: 1 };
      actionChartState.hoverT = null;
      drawActionChartModal();
    });
    document.querySelectorAll("[data-action-chart-metric]").forEach(function (button) {
      button.addEventListener("click", function () { setActionChartMetric(button.dataset.actionChartMetric); });
    });
    const canvas = $("action-chart-canvas");
    if (!canvas) return;
    const chartCursor = function (event) {
      const layout = actionChartState.layout;
      if (!layout) return null;
      const rect = canvas.getBoundingClientRect();
      const x = event.clientX - rect.left;
      return { x: x, fraction: Math.max(0, Math.min(1, (x - layout.pad.l) / layout.w)), layout: layout, rect: rect };
    };
    canvas.addEventListener("mousemove", function (event) {
      if (actionChartState.drag) return;
      const cursor = chartCursor(event);
      if (!cursor) return;
      if (cursor.x < cursor.layout.pad.l || cursor.x > cursor.layout.pad.l + cursor.layout.w) {
        if (actionChartState.hoverT != null) {
          actionChartState.hoverT = null;
          drawActionChartModal();
        }
        return;
      }
      actionChartState.hoverT = cursor.layout.timeMin + cursor.fraction * (cursor.layout.timeMax - cursor.layout.timeMin);
      drawActionChartModal();
    });
    canvas.addEventListener("mouseleave", function () {
      if (actionChartState.drag || actionChartState.hoverT == null) return;
      actionChartState.hoverT = null;
      drawActionChartModal();
    });
    canvas.addEventListener("wheel", function (event) {
      if (modal.hidden) return;
      const cursor = chartCursor(event);
      if (!cursor) return;
      event.preventDefault();
      zoomActionChart(event.deltaY > 0 ? 1.25 : 0.8, cursor.fraction);
    }, { passive: false });
    canvas.addEventListener("mousedown", function (event) {
      if (event.button !== 0) return;
      const layout = actionChartState.layout;
      if (!layout) return;
      actionChartState.drag = { x: event.clientX, view: { start: actionChartState.view.start, end: actionChartState.view.end } };
      actionChartState.hoverT = null;
      canvas.classList.add("dragging");
      event.preventDefault();
    });
    window.addEventListener("mousemove", function (event) {
      const drag = actionChartState.drag;
      const layout = actionChartState.layout;
      if (!drag || !layout) return;
      const rect = canvas.getBoundingClientRect();
      const span = drag.view.end - drag.view.start;
      const moved = (event.clientX - drag.x) / Math.max(1, layout.w);
      let start = drag.view.start - moved * span;
      if (start < 0) start = 0;
      if (start + span > 1) start = 1 - span;
      actionChartState.view = { start: start, end: start + span };
      drawActionChartModal();
    });
    window.addEventListener("mouseup", function () {
      if (!actionChartState.drag) return;
      actionChartState.drag = null;
      canvas.classList.remove("dragging");
    });
  }

  function bindActions() {
    $("action-close").addEventListener("click", closeAction);
    document.querySelectorAll("[data-action-close]").forEach(function (element) {
      element.addEventListener("click", closeAction);
    });
    $("delivery-close").addEventListener("click", closeDelivery);
    document.querySelectorAll("[data-delivery-close]").forEach(function (element) {
      element.addEventListener("click", closeDelivery);
    });
    $("history-close").addEventListener("click", closeHistory);
    document.querySelectorAll("[data-history-close]").forEach(function (element) {
      element.addEventListener("click", closeHistory);
    });
    const krrOpen = $("savings-krr-open");
    if (krrOpen) krrOpen.addEventListener("click", openKRR);
    const krrClose = $("krr-close");
    if (krrClose) krrClose.addEventListener("click", closeKRR);
    document.querySelectorAll("[data-krr-close]").forEach(function (element) {
      element.addEventListener("click", closeKRR);
    });
    const krrRun = $("krr-run");
    if (krrRun) krrRun.addEventListener("click", runKRR);
    $("action-configure").addEventListener("click", openArgoSettings);
    $("action-scale").addEventListener("click", applyScale);
    $("action-rightsize").addEventListener("click", applyRightsize);
    const actionCPU = $("action-cpu");
    if (actionCPU) actionCPU.addEventListener("input", updateActionGains);
    const actionRAM = $("action-ram");
    if (actionRAM) actionRAM.addEventListener("input", updateActionGains);
    const actionKRRLoad = $("action-krr-load");
    if (actionKRRLoad) actionKRRLoad.addEventListener("click", loadActionKRR);
    const auditRefresh = $("audit-refresh");
    if (auditRefresh) auditRefresh.addEventListener("click", function () { loadAudit().catch(showError); });
    document.addEventListener("keydown", function (event) {
      if (event.key === "Escape" && !$("action-chart-modal").hidden) {
        closeActionChart();
        return;
      }
      if (event.key === "Escape" && actionState) closeAction();
      if (event.key === "Escape" && !$("delivery-modal").hidden) closeDelivery();
      if (event.key === "Escape" && !$("history-modal").hidden) closeHistory();
      if (event.key === "Escape" && !$("krr-modal").hidden) closeKRR();
    });
  }

  const COLUMN_TABLES = [
    { body: "breakdown-body", key: "breakdown" },
    { body: "history-movers-body", key: "history-movers" },
    { body: "efficiency-body", key: "efficiency" },
    { body: "eff-pv-waste-body", key: "eff-pv-waste" },
    { body: "eco-body", key: "eco" },
    { body: "assets-body", key: "assets-nodes" },
    { body: "pvs-body", key: "assets-pvs" },
    { body: "savings-body", key: "savings" },
    { body: "savings-pv-body", key: "savings-pv" },
    { body: "savings-commitments-body", key: "savings-commitments" }
  ];
  const COLUMN_STORAGE_PREFIX = "kubeco:columns:";

  function readHiddenColumns(key, count) {
    let raw = null;
    try { raw = window.localStorage.getItem(COLUMN_STORAGE_PREFIX + key); } catch (err) { /* ignore */ }
    if (!raw) return new Set();
    let values;
    try { values = JSON.parse(raw); } catch (err) { return new Set(); }
    if (!Array.isArray(values)) return new Set();
    const hidden = new Set();
    values.forEach(function (value) {
      const index = Number(value);
      if (Number.isInteger(index) && index >= 0 && index < count) hidden.add(index);
    });
    if (hidden.size >= count) hidden.delete(0);
    return hidden;
  }

  function saveHiddenColumns(key, hidden) {
    try {
      window.localStorage.setItem(COLUMN_STORAGE_PREFIX + key, JSON.stringify(Array.from(hidden).sort(function (a, b) { return a - b; })));
    } catch (err) { /* ignore */ }
  }

  function applyColumnVisibility() {
    let style = $("column-visibility-style");
    if (!style) {
      style = document.createElement("style");
      style.id = "column-visibility-style";
      document.head.appendChild(style);
    }
    const rules = [];
    document.querySelectorAll("table[data-columns]").forEach(function (table) {
      const key = table.dataset.columns;
      const headers = table.querySelectorAll("thead tr:first-child th");
      const hidden = readHiddenColumns(key, headers.length);
      hidden.forEach(function (index) {
        const nth = index + 1;
        rules.push('[data-columns="' + key + '"] thead th:nth-child(' + nth + '), [data-columns="' + key + '"] tbody td:nth-child(' + nth + '):not(.empty), [data-columns="' + key + '"] tfoot td:nth-child(' + nth + ') { display: none; }');
      });
    });
    style.textContent = rules.join("\n");
  }

  function closeColumnMenus(except) {
    document.querySelectorAll(".column-picker").forEach(function (picker) {
      if (picker === except) return;
      const menu = picker.querySelector(".column-menu");
      const button = picker.querySelector(".column-toggle");
      if (menu) menu.hidden = true;
      if (button) button.setAttribute("aria-expanded", "false");
    });
  }

  function initColumnPickers() {
    COLUMN_TABLES.forEach(function (item) {
      const body = $(item.body);
      const table = body ? body.closest("table") : null;
      if (!table || table.dataset.columns) return;
      const headers = Array.from(table.querySelectorAll("thead tr:first-child th"));
      if (headers.length < 2) return;
      table.dataset.columns = item.key;
      const panel = table.closest(".panel");
      const head = panel ? panel.querySelector(".panel-head") : null;
      if (!head) return;
      let tools = head.querySelector(":scope > .panel-tools");
      if (!tools) {
        tools = document.createElement("div");
        tools.className = "panel-tools";
        while (head.children.length > 1) tools.appendChild(head.children[1]);
        head.appendChild(tools);
      }
      const picker = document.createElement("div");
      picker.className = "column-picker";
      const button = document.createElement("button");
      button.type = "button";
      button.className = "ghost mini column-toggle";
      button.textContent = "Columns";
      button.setAttribute("aria-haspopup", "true");
      button.setAttribute("aria-expanded", "false");
      button.title = "Choose visible columns";
      const menu = document.createElement("div");
      menu.className = "column-menu";
      menu.hidden = true;
      const menuHead = document.createElement("div");
      menuHead.className = "column-menu-head";
      const title = document.createElement("span");
      title.textContent = "Visible columns";
      const reset = document.createElement("button");
      reset.type = "button";
      reset.className = "column-reset";
      reset.textContent = "Show all";
      menuHead.appendChild(title);
      menuHead.appendChild(reset);
      menu.appendChild(menuHead);
      const hidden = readHiddenColumns(item.key, headers.length);
      headers.forEach(function (header, index) {
        const label = document.createElement("label");
        label.className = "column-option";
        const checkbox = document.createElement("input");
        checkbox.type = "checkbox";
        checkbox.checked = !hidden.has(index);
        checkbox.dataset.columnIndex = String(index);
        const text = header.textContent.trim() || "Column " + (index + 1);
        const span = document.createElement("span");
        span.textContent = text;
        label.appendChild(checkbox);
        label.appendChild(span);
        menu.appendChild(label);
      });
      const options = Array.from(menu.querySelectorAll('input[type="checkbox"]'));
      function syncDisabled() {
        const visible = options.filter(function (input) { return input.checked; }).length;
        options.forEach(function (input) {
          input.disabled = input.checked && visible <= 1;
        });
      }
      function update() {
        const next = new Set();
        options.forEach(function (input) {
          if (!input.checked) next.add(Number(input.dataset.columnIndex));
        });
        saveHiddenColumns(item.key, next);
        syncDisabled();
        applyColumnVisibility();
      }
      options.forEach(function (input) {
        input.addEventListener("change", update);
      });
      reset.addEventListener("click", function () {
        options.forEach(function (input) { input.checked = true; });
        update();
      });
      button.addEventListener("click", function (event) {
        event.stopPropagation();
        const opening = menu.hidden;
        closeColumnMenus(picker);
        menu.hidden = !opening;
        button.setAttribute("aria-expanded", opening ? "true" : "false");
      });
      menu.addEventListener("click", function (event) { event.stopPropagation(); });
      syncDisabled();
      picker.appendChild(button);
      picker.appendChild(menu);
      tools.appendChild(picker);
    });
    applyColumnVisibility();
  }

  function bindColumnPickers() {
    document.addEventListener("click", function () { closeColumnMenus(); });
    document.addEventListener("keydown", function (event) {
      if (event.key === "Escape") closeColumnMenus();
    });
    window.addEventListener("storage", function (event) {
      if (event.key && event.key.indexOf(COLUMN_STORAGE_PREFIX) === 0) {
        document.querySelectorAll("table[data-columns]").forEach(function (table) {
          const key = table.dataset.columns;
          const menu = table.closest(".panel") && table.closest(".panel").querySelector(".column-menu");
          if (!menu) return;
          const headers = table.querySelectorAll("thead tr:first-child th");
          const hidden = readHiddenColumns(key, headers.length);
          menu.querySelectorAll('input[type="checkbox"]').forEach(function (input) {
            input.checked = !hidden.has(Number(input.dataset.columnIndex));
          });
        });
        applyColumnVisibility();
      }
    });
  }

  function bindRails() {
    document.querySelectorAll(".rail").forEach(function (rail) {
      const items = Array.prototype.slice.call(rail.querySelectorAll(".rail-item"));
      if (!items.length) return;
      const isLeft = rail.classList.contains("rail-left");
      rail.addEventListener("pointermove", function (event) {
        items.forEach(function (item) {
          const rect = item.getBoundingClientRect();
          const center = rect.top + rect.height / 2;
          const distance = Math.abs(event.clientY - center);
          const reach = Math.max(80, rect.height * 2.6);
          const influence = Math.max(0, 1 - distance / reach);
          const scale = 1 + influence * 0.16;
          const shift = influence * (isLeft ? 4 : -4);
          item.style.setProperty("--rail-scale", scale.toFixed(3));
          item.style.setProperty("--rail-shift", shift.toFixed(1) + "px");
        });
      });
      rail.addEventListener("pointerleave", function () {
        items.forEach(function (item) {
          item.style.removeProperty("--rail-scale");
          item.style.removeProperty("--rail-shift");
        });
      });
    });
  }

  function bind() {
    bindSmartSearch();
    bindFilterPalette();
    bindTableControls();
    bindBubbleToggles();
    bindLabelConfig();
    bindActions();
    bindActionChart();
    bindSubnav();
    bindOverviewTabs();
    bindEfficiencyTabs();
    bindWasteTabs();
    bindSavingsTabs();
    bindPvWasteSearch();
    bindAdmin();
    renderFilterChips();
    syncSmartValue();
    bindFiltersToggle();
    bindRails();

    document.querySelectorAll(".rail-item[data-view]").forEach(function (button) {
      button.addEventListener("click", function () {
        switchView(button.dataset.view);
      });
    });

    document.querySelectorAll("[data-view-link]").forEach(function (link) {
      link.addEventListener("click", function (event) {
        event.preventDefault();
        switchView(link.dataset.viewLink);
      });
    });

    $("drill-reset").addEventListener("click", function () {
      drillTo("reset");
    });

    $("crumbs").addEventListener("click", function (event) {
      const crumb = event.target.closest("[data-crumb]");
      if (crumb) drillTo(crumb.dataset.crumb);
    });

    $("breakdown-body").addEventListener("click", function (event) {
      const badge = event.target.closest("[data-delivery-source]");
      if (badge) {
        event.stopPropagation();
        const items = deliveryItemsForSource(badge.dataset.deliverySource, Number(badge.dataset.deliveryIdx));
        const provider = badge.dataset.deliveryProvider;
        openDelivery(items.find(function (item) { return item.provider === provider; }) || items[0]);
        return;
      }
      const history = event.target.closest("[data-history-source]");
      if (history) {
        event.stopPropagation();
        openHistoryFromSource(history.dataset.historySource, Number(history.dataset.historyIdx));
        return;
      }
      const action = event.target.closest("[data-act-source]");
      if (action) {
        event.stopPropagation();
        openAction(action.dataset.actSource, Number(action.dataset.actIdx));
        return;
      }
      const row = event.target.closest("tr[data-idx]");
      if (row) drillInto(lastBreakdownRows[Number(row.dataset.idx)]);
    });

    $("efficiency-body").addEventListener("click", function (event) {
      const badge = event.target.closest("[data-delivery-source]");
      if (badge) {
        event.stopPropagation();
        const items = deliveryItemsForSource(badge.dataset.deliverySource, Number(badge.dataset.deliveryIdx));
        const provider = badge.dataset.deliveryProvider;
        openDelivery(items.find(function (item) { return item.provider === provider; }) || items[0]);
        return;
      }
      const history = event.target.closest("[data-history-source]");
      if (history) {
        event.stopPropagation();
        openHistoryFromSource(history.dataset.historySource, Number(history.dataset.historyIdx));
        return;
      }
      const action = event.target.closest("[data-act-source]");
      if (action) {
        event.stopPropagation();
        openAction(action.dataset.actSource, Number(action.dataset.actIdx));
        return;
      }
      const row = event.target.closest("tr[data-idx]");
      if (row) drillInto(lastEfficiencyRows[Number(row.dataset.idx)]);
    });

    $("eco-body").addEventListener("click", function (event) {
      const badge = event.target.closest("[data-delivery-source]");
      if (badge) {
        event.stopPropagation();
        const items = deliveryItemsForSource(badge.dataset.deliverySource, Number(badge.dataset.deliveryIdx));
        const provider = badge.dataset.deliveryProvider;
        openDelivery(items.find(function (item) { return item.provider === provider; }) || items[0]);
        return;
      }
      const history = event.target.closest("[data-history-source]");
      if (history) {
        event.stopPropagation();
        openHistoryFromSource(history.dataset.historySource, Number(history.dataset.historyIdx));
        return;
      }
      const action = event.target.closest("[data-act-source]");
      if (action) {
        event.stopPropagation();
        openAction(action.dataset.actSource, Number(action.dataset.actIdx));
        return;
      }
      const row = event.target.closest("tr[data-idx]");
      if (row) drillInto(lastEcoRows[Number(row.dataset.idx)]);
    });

    $("theme-toggle").addEventListener("click", function () {
      applyTheme(currentTheme() === "light" ? "dark" : "light");
    });

    document.querySelectorAll("#history-metric button").forEach(function (button) {
      button.addEventListener("click", function () {
        document.querySelectorAll("#history-metric button").forEach(function (other) {
          other.classList.remove("on");
          other.setAttribute("aria-selected", "false");
        });
        button.classList.add("on");
        button.setAttribute("aria-selected", "true");
        state.historyMetric = button.dataset.metric;
        state.historyHidden = {};
        state.historyHover = null;
        if (lastHistoryResponse) {
          renderHistory(lastHistoryResponse);
        } else {
          refresh();
        }
      });
    });

    $("history-legend").addEventListener("click", function (event) {
      const chip = event.target.closest("[data-series]");
      if (!chip || !state.historyData) return;
      const name = chip.dataset.series;
      state.historyHidden[name] = !state.historyHidden[name];
      state.historyHover = null;
      $("history-tooltip").hidden = true;
      renderHistoryLegend(state.historyData);
      drawHistoryChart();
    });

    (function bindHistoryHover() {
      const canvas = $("history-chart");
      if (!canvas) return;
      canvas.addEventListener("mousemove", function (event) {
        const index = historyNearestIndex(event);
        if (index == null) return;
        if (state.historyHover !== index) {
          state.historyHover = index;
          drawHistoryChart();
        }
        showHistoryTooltip(event, index);
      });
      canvas.addEventListener("mouseleave", function () {
        state.historyHover = null;
        $("history-tooltip").hidden = true;
        drawHistoryChart();
      });
      canvas.addEventListener("keydown", function (event) {
        if (!state.historyData || !state.historyData.points.length) return;
        const count = state.historyData.points.length;
        const current = state.historyHover == null ? count - 1 : state.historyHover;
        let next = current;
        if (event.key === "ArrowRight") next = Math.min(count - 1, current + 1);
        else if (event.key === "ArrowLeft") next = Math.max(0, current - 1);
        else if (event.key === "Home") next = 0;
        else if (event.key === "End") next = count - 1;
        else if (event.key === "Escape") {
          state.historyHover = null;
          $("history-tooltip").hidden = true;
          drawHistoryChart();
          return;
        } else {
          return;
        }
        event.preventDefault();
        state.historyHover = next;
        drawHistoryChart();
      });
    })();

    $("savings-body").addEventListener("click", function (event) {
      const badge = event.target.closest("[data-delivery-source]");
      if (badge) {
        event.stopPropagation();
        const items = deliveryItemsForSource(badge.dataset.deliverySource, Number(badge.dataset.deliveryIdx));
        const provider = badge.dataset.deliveryProvider;
        openDelivery(items.find(function (item) { return item.provider === provider; }) || items[0]);
        return;
      }
      const history = event.target.closest("[data-history-source]");
      if (history) {
        event.stopPropagation();
        openHistoryFromSource(history.dataset.historySource, Number(history.dataset.historyIdx));
        return;
      }
      const action = event.target.closest("[data-act-source]");
      if (action) {
        event.stopPropagation();
        openAction(action.dataset.actSource, Number(action.dataset.actIdx));
        return;
      }
      const row = event.target.closest("tr[data-idx]");
      if (!row) return;
      drillRecommendation(lastSavingsRows[Number(row.dataset.idx)]);
    });

    document.querySelectorAll("#window-tabs button").forEach(function (button) {
      button.addEventListener("click", function () {
        document.querySelectorAll("#window-tabs button").forEach(function (other) {
          other.classList.remove("on");
          other.setAttribute("aria-selected", "false");
        });
        button.classList.add("on");
        button.setAttribute("aria-selected", "true");
        state.window = button.dataset.window;
        resetTableOffsets();
        refresh();
      });
    });

    $("cluster").addEventListener("change", function (event) {
      state.cluster = event.target.value;
      resetKRR();
      resetTableOffsets();
      refresh();
    });

    $("refresh").addEventListener("click", refresh);

    $("live").addEventListener("click", function () {
      setLive(!state.live);
    });

    $("b-scope").addEventListener("change", syncScopeField);
    $("budget-form").addEventListener("submit", submitBudget);

    $("budget-list").addEventListener("click", async function (event) {
      const button = event.target.closest("[data-del]");
      if (!button) return;
      if (!window.confirm("Delete this budget?")) return;
      try {
        const res = await fetch("/api/v1/budgets/" + encodeURIComponent(button.dataset.del), { method: "DELETE" });
        if (!res.ok) throw new Error("delete failed: " + res.status);
        await loadBudgets();
        hideError();
      } catch (err) {
        showError(err);
      }
    });

    window.addEventListener("resize", function () {
      drawChart(lastChartRows);
      redrawBubbles();
      if (krrData) drawKRRCharts(krrData.recommendations || []);
      if (actionKRRSeries) drawActionKRRSeries();
      if ($("action-chart-modal") && !$("action-chart-modal").hidden) drawActionChartModal();
      if (state.view === "history") {
        drawHistoryChart();
        drawHistoryDonut();
      }
    });
  }

  function loadVersion() {
    fetchJSON("/healthz").then(function (data) {
      if (data && data.version) $("version").textContent = "v" + data.version;
    }).catch(function () { /* ignore */ });
  }

  bind();
  bindColumnPickers();
  initColumnPickers();
  syncScopeField();
  loadVersion();
  setLive(true);
  refresh();
})();
