// Mission Control browser core: one global `MC`, a view registry, a tiny DOM
// helper and the live connection. Views and chrome are added in views/*.js.
//
// A view is registered once and re-rendered from the whole snapshot on every
// update:
//
//   MC.registerView({
//     id: "board",                 // also the URL hash: #board
//     title: "Board",              // tab label
//     order: 20,                   // tab position, low first
//     render(root, state) { ... }  // fill `root` (already emptied) from the Snapshot
//   });
//
// Chrome that is always visible (the needs-attention strip, the sources bar)
// registers with MC.registerChrome({ id, render(root, state) }) and is given
// the element <div id="chrome-ID"> from index.html.
(function () {
  "use strict";

  const views = [];
  const chrome = [];
  let state = null;
  let connected = false;
  let themeOverride = "";

  function activeTheme() {
    if (themeOverride) return themeOverride;
    return (state && state.project && state.project.theme) || "unreal-game";
  }

  // h("div", {class: "card", onclick: fn}, "text", childNode, [more, children])
  function h(tag, attrs, ...children) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === null || v === undefined || v === false) continue;
      if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v);
      else if (k === "class") el.className = v;
      else if (k === "text") el.textContent = v;
      else el.setAttribute(k, v === true ? "" : v);
    }
    for (const c of children.flat(Infinity)) {
      if (c === null || c === undefined || c === false) continue;
      el.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return el;
  }

  // "3s", "4m", "2h 5m", "3d" since an ISO timestamp; "never" for a zero time.
  function age(iso) {
    const t = Date.parse(iso);
    // The zero time is before 1970, so it parses as a negative number.
    if (!iso || isNaN(t) || t <= 0) return "never";
    let s = Math.max(0, Math.floor((Date.now() - t) / 1000));
    if (s < 60) return s + "s";
    if (s < 3600) return Math.floor(s / 60) + "m";
    if (s < 86400) return Math.floor(s / 3600) + "h " + Math.floor((s % 3600) / 60) + "m";
    return Math.floor(s / 86400) + "d";
  }

  function percent(done, total) {
    return total > 0 ? Math.floor((done * 100) / total) : 0;
  }

  // CSS class for a tracker status or an agent state: "s-building", "s-done" ...
  function statusClass(s) {
    return "s-" + String(s || "none").replace(/[^a-z]/g, "");
  }

  // Cloud providers shown alongside the local compute rack.
  const cloudProviders = [
    { id: "minimax",      label: "MiniMax",      short: "MMX", color: "#fb923c" },
    { id: "ollama-cloud", label: "Ollama Cloud", short: "OLC", color: "#38bdf8" },
    { id: "antigravity",  label: "Antigravity",  short: "AGY", color: "#c084fc" },
    { id: "claude",       label: "Claude",       short: "CLD", color: "#fbbf24" },
  ];

  // Whether a (lower-case) model identifier runs on the project's own compute
  // rack: the same rule as isLocalComputeModel in store.go.
  function isLocalModel(m) {
    const own = (state && state.project && state.project.computeModelPrefixes) || [];
    const prefixes = own.length ? own : ["local/", "ollama/", "vllm/"];
    return prefixes.some((p) => p && m.startsWith(String(p).toLowerCase()));
  }

  // Slots in use on the compute rack, with the total when the project sets one:
  // "3/4" or "3".
  function computeSlots(rack) {
    const used = Number((rack && rack.slotsUsed) || 0);
    const total = Number((rack && rack.slotsTotal) || 0);
    return total > 0 ? used + "/" + total : String(used);
  }

  // Why the compute rack has no mode and no model to show, or "" when a status
  // command is there to give them.
  function computeStatusNote(state) {
    const status = state && state.project && state.project.computeStatus;
    if (status === "none") return "No status command is configured";
    if (status === "off") return "The status command is switched off";
    return "";
  }

  // Classify a model identifier into one of the cloud providers, or null for
  // local and unknown models. Ollama Cloud is checked before MiniMax so that
  // ollama-cloud/minimax-* counts under the provider that runs it. A provider's
  // name counts only as a whole part between slashes (a tag may follow): "my-ollama-cloud-proxy/x"
  // runs somewhere else.
  function classifyCloudProvider(model) {
    const raw = String(model || "").trim().toLowerCase();
    const m = raw.startsWith("opencode/") ? raw.slice("opencode/".length) : raw;
    if (!m || isLocalModel(m)) return null;
    if (/(^|\/)ollama[-_]cloud([/:]|$)/.test(m)) return "ollama-cloud";
    if (m.startsWith("minimax/") || m.startsWith("minimax-") || m === "minimax") return "minimax";
    if (/^(gemini[-/]|google\/)/.test(m) || /(^|\/)antigravity([/:]|$)/.test(m)) return "antigravity";
    if (/^(claude[-/]|anthropic\/)/.test(m) || m === "claude") return "claude";
    return null;
  }

  function currentViewId() {
    const id = location.hash.replace(/^#/, "");
    return views.some((v) => v.id === id) ? id : views.length ? views[0].id : "";
  }

  function render() {
    const tabs = document.getElementById("tabs");
    const main = document.getElementById("view");
    const conn = document.getElementById("connection");
    const titleEl = document.getElementById("project-title");
    if (typeof document !== "undefined" && document.documentElement && document.documentElement.setAttribute) {
      document.documentElement.setAttribute("data-theme", activeTheme());
    }
    if (state && state.project && state.project.name) {
      const fullTitle = state.project.name + " — Mission Control";
      if (titleEl) titleEl.textContent = fullTitle;
      if (typeof document !== "undefined" && "title" in document) document.title = fullTitle;
    }
    if (conn) {
      conn.textContent = connected ? "live" : "reconnecting…";
      conn.className = connected ? "conn-ok" : "conn-bad";
    }
    if (!tabs || !main) return;
    const active = currentViewId();
    tabs.replaceChildren(
      ...views.map((v) => h("a", { href: "#" + v.id, class: v.id === active ? "tab active" : "tab" }, v.title))
    );
    if (!state) {
      main.replaceChildren(h("p", { class: "empty" }, "Waiting for data…"));
      return;
    }
    for (const c of chrome) {
      const root = document.getElementById("chrome-" + c.id);
      if (!root) continue;
      root.replaceChildren();
      try { c.render(root, state); } catch (e) { root.append(h("p", { class: "error" }, c.id + ": " + e.message)); }
    }
    const view = views.find((v) => v.id === active);
    main.replaceChildren();
    if (!view) return;
    try { view.render(main, state); } catch (e) { main.append(h("p", { class: "error" }, view.id + ": " + e.message)); }
  }

  function connect() {
    const es = new EventSource("/api/stream");
    es.addEventListener("state", (ev) => {
      state = JSON.parse(ev.data);
      connected = true;
      render();
    });
    es.onopen = () => { connected = true; render(); };
    es.onerror = () => { connected = false; render(); }; // EventSource retries by itself
  }

  window.MC = {
    h, age, percent, statusClass,
    cloudProviders, classifyCloudProvider, computeSlots, computeStatusNote,
    activeTheme,
    setThemeOverride(id) { themeOverride = String(id || ""); render(); },
    themeOverride: () => themeOverride,
    registerView(v) { views.push(v); views.sort((a, b) => (a.order || 0) - (b.order || 0)); },
    registerChrome(c) { chrome.push(c); },
    state: () => state,
    // Lookups used by several views. The lists may be empty — a server with
    // no roles.json sends an empty roster — so they are never iterated blind.
    agent: (id) => (state ? (state.agents || []).find((a) => a.id === id) : undefined),
    role: (id) => {
      if (!state) return undefined;
      for (const d of state.departments || [])
        for (const r of d.roles || []) if (r.id === id) return r;
      return undefined;
    },
    render,
  };

  window.addEventListener("hashchange", render);
  window.addEventListener("DOMContentLoaded", () => {
    render();
    connect();
    setInterval(render, 5000); // keep "3m ago" ages moving between updates
  });
})();
