// Mission Control — Animated Pixel-Art Office view.
//
// A single-screen cozy pixel-art studio showing the entire Orca agent team
// working together in real time across selectable domain themes (Unreal Game,
// Reverse Engineering, App Dev, DevOps/Infra): Command Suite (with the
// exclusive workstation and wall progress board), Core Wing (with the live
// compute rack), Verification/QA Lab (with the live CI/PR monitor), Specialty
// Studio, and a Break Lounge + Hot-Desks strip.
//
// All art is procedurally rendered on an HTML5 canvas (zero external images or
// fonts, CSP default-src 'self' compliant). All DOM uses MC.h (never innerHTML).
// The canvas and animation state persist across MC.render() ticks so walking,
// typing, particles, and camera highlights never reset or flicker.
(function () {
  "use strict";

  const { h, age, percent, statusClass } = MC;

  // Virtual pixel canvas size (16:9.73 cozy studio floorplan).
  const VW = 480;
  const VH = 292;

  // State colours used on both the pixel floor and task pills.
  const STATE_COLOR = {
    working: "#34d399",
    reviewing: "#e879f9",
    waiting: "#fbbf24",
    blocked: "#f87171",
    failed: "#ef4444",
    done: "#4ade80",
    idle: "#64748b",
  };

  // Department outfit palettes so each wing is recognizable at a glance.
  const DEPT_STYLE = {
    executive:      { shirt: "#d99b26", trim: "#fde68a", pants: "#1e293b", accent: "#fbbf24", label: "Command" },
    command:        { shirt: "#d99b26", trim: "#fde68a", pants: "#1e293b", accent: "#fbbf24", label: "Command" },
    product:        { shirt: "#2563eb", trim: "#93c5fd", pants: "#1e293b", accent: "#38bdf8", label: "Product" },
    engineering:    { shirt: "#0ea5e9", trim: "#5eead4", pants: "#1e293b", accent: "#22d3ee", label: "Engineering" },
    static:         { shirt: "#059669", trim: "#6ee7b7", pants: "#111827", accent: "#34d399", label: "Static" },
    backend:        { shirt: "#0284c7", trim: "#7dd3fc", pants: "#1e293b", accent: "#38bdf8", label: "Platform" },
    infrastructure: { shirt: "#d97706", trim: "#fde68a", pants: "#1c1917", accent: "#fbbf24", label: "Infra" },
    qa:             { shirt: "#8b5cf6", trim: "#f0abfc", pants: "#1e293b", accent: "#a78bfa", label: "QA Lab" },
    dynamic:        { shirt: "#e11d48", trim: "#fda4af", pants: "#18181b", accent: "#fb7185", label: "Runtime" },
    sre:            { shirt: "#0891b2", trim: "#67e8f9", pants: "#1e293b", accent: "#22d3ee", label: "SRE" },
    graphics:       { shirt: "#ec4899", trim: "#fbcfe8", pants: "#27272a", accent: "#f472b6", label: "Graphics" },
    reconstruction: { shirt: "#0d9488", trim: "#99f6e4", pants: "#18181b", accent: "#2dd4bf", label: "Reconstruct" },
    frontend:       { shirt: "#7c3aed", trim: "#ddd6fe", pants: "#1e293b", accent: "#a78bfa", label: "Design/UX" },
    security:       { shirt: "#dc2626", trim: "#fca5a5", pants: "#18181b", accent: "#f87171", label: "Security" },
    visitor:        { shirt: "#475569", trim: "#94a3b8", pants: "#1e293b", accent: "#94a3b8", label: "Hot-Desk" },
  };

  // Visual studio themes: floorplan signage, room floor tones, workstation
  // monitor visuals, and theme-specific busy preview casts.
  const STUDIO_THEMES = {
    "unreal-game": {
      id: "unreal-game",
      label: "Unreal Game",
      rooms: {
        tl: { label: "EXECUTIVE SUITE",  color: "#fbbf24aa", floor: "#221d1a", line: "#1c1815", rug: "#1f2b3a", rugA: "#3b82f644", rugB: "#5eead433" },
        tr: { label: "GRAPHICS STUDIO",  color: "#f472b6aa", floor: "#1b1d28", tile: "#1f2230" },
        bl: { label: "ENGINEERING WING", color: "#22d3eeaa", floor: "#141b26", tile: "#17202e" },
        br: { label: "QA & CI LAB",      color: "#a78bfaaa", floor: "#171726", tile: "#1c1b2e" },
        lounge: "BREAK LOUNGE",
        hot: "HOT-DESKS",
      },
      swatches: ["#f472b6", "#fb923c", "#facc15", "#4ade80", "#38bdf8", "#a78bfa"],
      workstation: { tag: "UE5", screen: "ue5", defaultLabel: "Unreal Editor" },
    },
    "reverse-engineering": {
      id: "reverse-engineering",
      label: "Reverse Eng",
      rooms: {
        tl: { label: "OPS COMMAND",        color: "#34d399bb", floor: "#111a17", line: "#0d1411", rug: "#122620", rugA: "#34d39944", rugB: "#10b98133" },
        tr: { label: "RECONSTRUCTION LAB", color: "#2dd4bfbb", floor: "#101b1b", tile: "#142222" },
        bl: { label: "STATIC ANALYSIS",    color: "#4ade80bb", floor: "#0e1914", tile: "#12211a" },
        br: { label: "DYNAMIC & RUNTIME",  color: "#fb7185bb", floor: "#1b1218", tile: "#22161e" },
        lounge: "DEBRIEF LOUNGE",
        hot: "SANDBOX DESKS",
      },
      swatches: ["#34d399", "#2dd4bf", "#4ade80", "#fbbf24", "#fb7185", "#94a3b8"],
      workstation: { tag: "RIG", screen: "hex", defaultLabel: "Disassembly Rig" },
    },
    "app-dev": {
      id: "app-dev",
      label: "App Dev",
      rooms: {
        tl: { label: "PRODUCT HQ",        color: "#38bdf8bb", floor: "#141b29", line: "#101622", rug: "#1a263b", rugA: "#38bdf844", rugB: "#818cf833" },
        tr: { label: "DESIGN & UX",       color: "#a78bfabb", floor: "#191729", tile: "#1f1c33" },
        bl: { label: "PLATFORM & API",    color: "#38bdf8bb", floor: "#111a26", tile: "#152130" },
        br: { label: "QA & RELEASE",      color: "#4ade80bb", floor: "#121f1c", tile: "#162622" },
        lounge: "CAFE LOUNGE",
        hot: "FLEX DESKS",
      },
      swatches: ["#38bdf8", "#818cf8", "#a78bfa", "#34d399", "#fbbf24", "#f472b6"],
      workstation: { tag: "STG", screen: "web", defaultLabel: "Staging Preview" },
    },
    "devops-infra": {
      id: "devops-infra",
      label: "DevOps / Infra",
      rooms: {
        tl: { label: "INCIDENT COMMAND",  color: "#fbbf24bb", floor: "#1f1a14", line: "#181410", rug: "#292116", rugA: "#fbbf2444", rugB: "#f9731633" },
        tr: { label: "SECURITY & AUDIT",  color: "#f87171bb", floor: "#1f1517", tile: "#26191c" },
        bl: { label: "INFRASTRUCTURE",    color: "#fb923cbb", floor: "#1c1814", tile: "#221d18" },
        br: { label: "SRE & RELIABILITY", color: "#22d3eebb", floor: "#121d24", tile: "#16232c" },
        lounge: "ON-CALL LOUNGE",
        hot: "JUMP DESKS",
      },
      swatches: ["#fbbf24", "#fb923c", "#f87171", "#22d3ee", "#4ade80", "#94a3b8"],
      workstation: { tag: "OPS", screen: "ops", defaultLabel: "Cluster Console" },
    },
  };

  function currentThemeId(state) {
    const id = (MC.activeTheme && MC.activeTheme()) || (state && state.project && state.project.theme) || "unreal-game";
    return STUDIO_THEMES[id] ? id : "unreal-game";
  }

  function currentThemeSpec(state) {
    return STUDIO_THEMES[currentThemeId(state)] || STUDIO_THEMES["unreal-game"];
  }

  // Desk banks per studio room slot so ANY theme's 4 departments seat naturally
  // inside the 4 floorplan wings (slot 0: top-left, 1: bottom-left, 2: bottom-right, 3: top-right).
  const ROOM_DESK_SLOTS = [
    [
      { x: 48, y: 66, doorX: 106, hallY: 135 },
      { x: 100, y: 66, doorX: 106, hallY: 135 },
    ],
    [
      { x: 68, y: 168, doorX: 136, hallY: 135 },
      { x: 120, y: 168, doorX: 136, hallY: 135 },
      { x: 172, y: 168, doorX: 136, hallY: 135 },
      { x: 224, y: 168, doorX: 136, hallY: 135 },
      { x: 84, y: 210, doorX: 136, hallY: 135 },
      { x: 148, y: 210, doorX: 136, hallY: 135 },
      { x: 212, y: 210, doorX: 136, hallY: 135 },
    ],
    [
      { x: 286, y: 168, doorX: 356, hallY: 135 },
      { x: 338, y: 168, doorX: 356, hallY: 135 },
      { x: 390, y: 168, doorX: 356, hallY: 135 },
      { x: 282, y: 210, doorX: 356, hallY: 135 },
      { x: 336, y: 210, doorX: 356, hallY: 135 },
      { x: 390, y: 210, doorX: 356, hallY: 135 },
      { x: 444, y: 210, doorX: 356, hallY: 135 },
    ],
    [
      { x: 234, y: 48, doorX: 328, hallY: 135 },
      { x: 296, y: 48, doorX: 328, hallY: 135 },
      { x: 358, y: 48, doorX: 328, hallY: 135 },
      { x: 420, y: 48, doorX: 328, hallY: 135 },
      { x: 262, y: 92, doorX: 328, hallY: 135 },
      { x: 334, y: 92, doorX: 328, hallY: 135 },
      { x: 406, y: 92, doorX: 328, hallY: 135 },
    ],
  ];

  // Fixed desk coordinates for every role in roles.json.
  // (x, y) is the center of the desk surface; seat is directly below it.
  const ROLE_DESKS = {
    // Executive Suite (x: 6..196, y: 26..124)
    executive: { x: 48, y: 66, dept: "executive", doorX: 106, hallY: 135, short: "Exec" },
    pm:        { x: 100, y: 66, dept: "executive", doorX: 106, hallY: 135, short: "PM" },

    // Graphics Design Studio (x: 200..474, y: 26..124)
    "gfx-lead":   { x: 234, y: 48, dept: "graphics", doorX: 328, hallY: 135, short: "Gfx Lead" },
    "gfx-scout":  { x: 296, y: 48, dept: "graphics", doorX: 328, hallY: 135, short: "Scout" },
    "gfx-env":    { x: 358, y: 48, dept: "graphics", doorX: 328, hallY: 135, short: "Env Art" },
    "gfx-level":  { x: 420, y: 48, dept: "graphics", doorX: 328, hallY: 135, short: "Level" },
    "gfx-ui":     { x: 262, y: 92, dept: "graphics", doorX: 328, hallY: 135, short: "UI/UX" },
    "gfx-anim":   { x: 334, y: 92, dept: "graphics", doorX: 328, hallY: 135, short: "Anim" },
    "gfx-review": { x: 406, y: 92, dept: "graphics", doorX: 328, hallY: 135, short: "Vis Rev" },

    // Engineering Wing (x: 6..254, y: 146..244)
    "eng-lead":     { x: 68, y: 168, dept: "engineering", doorX: 136, hallY: 135, short: "Eng Lead" },
    "eng-gameplay": { x: 120, y: 168, dept: "engineering", doorX: 136, hallY: 135, short: "Gameplay" },
    "eng-world":    { x: 172, y: 168, dept: "engineering", doorX: 136, hallY: 135, short: "World/PCG" },
    "eng-ui":       { x: 224, y: 168, dept: "engineering", doorX: 136, hallY: 135, short: "Eng UI" },
    "eng-data":     { x: 84, y: 210, dept: "engineering", doorX: 136, hallY: 135, short: "Data/Econ" },
    "eng-net":      { x: 148, y: 210, dept: "engineering", doorX: 136, hallY: 135, short: "Net/Save" },
    "eng-tools":    { x: 212, y: 210, dept: "engineering", doorX: 136, hallY: 135, short: "Tools" },

    // Quality Assurance Lab (x: 258..474, y: 146..244)
    "qa-lead":    { x: 286, y: 168, dept: "qa", doorX: 356, hallY: 135, short: "QA Lead" },
    "qa-build":   { x: 338, y: 168, dept: "qa", doorX: 356, hallY: 135, short: "Build/CI" },
    "qa-second":  { x: 390, y: 168, dept: "qa", doorX: 356, hallY: 135, short: "2nd Rev" },
    "qa-pr":      { x: 282, y: 210, dept: "qa", doorX: 356, hallY: 135, short: "PR Rev" },
    "qa-play":    { x: 336, y: 210, dept: "qa", doorX: 356, hallY: 135, short: "Playtest" },
    "qa-balance": { x: 390, y: 210, dept: "qa", doorX: 356, hallY: 135, short: "Balance" },
    "qa-perf":    { x: 444, y: 210, dept: "qa", doorX: 356, hallY: 135, short: "Perf" },
  };

  // Hot-desks for unassigned workers or overflow roles.
  const HOT_DESKS = [
    { x: 274, y: 258, dept: "visitor", doorX: 356, hallY: 244 },
    { x: 326, y: 258, dept: "visitor", doorX: 356, hallY: 244 },
    { x: 378, y: 258, dept: "visitor", doorX: 356, hallY: 244 },
    { x: 430, y: 258, dept: "visitor", doorX: 356, hallY: 244 },
  ];

  // Cozy lounge hangout spots for idle staff.
  const LOUNGE_SPOTS = [
    { x: 42, y: 274, activity: "coffee" },
    { x: 74, y: 274, activity: "water" },
    { x: 108, y: 266, activity: "couch" },
    { x: 134, y: 266, activity: "couch" },
    { x: 198, y: 274, activity: "arcade" },
    { x: 224, y: 270, activity: "chat" },
  ];

  // Special interactive stations in the studio.
  const STATIONS = {
    workstation: { x: 136, y: 36, w: 50, h: 30, seatX: 161, seatY: 70, label: "Exclusive Workstation" },
    compute:   { x: 12, y: 150, w: 26, h: 45, label: "Local Compute Rack" },
    cloud:     { x: 12, y: 198, w: 40, h: 42, label: "Cloud Agents Tracker" },
    ciWall:    { x: 418, y: 150, w: 52, h: 28, label: "CI & Pipeline Monitor" },
    progress:  { x: 14, y: 3, w: 66, h: 20, label: "Studio Progress Board" },
  };

  // The cloud providers and the rule that sorts a model into one of them are in
  // app.js: the compute page shows the same panel.
  const { cloudProviders: CLOUD_PROVIDERS, classifyCloudProvider } = MC;

  function effectiveModel(a) {
    return String((a && (a.actualModel || a.model)) || "").trim();
  }

  // Reports whether Orca's running model differs from the dispatched model.
  // A bare dispatched model ("claude-opus-5-6") matches a provider-prefixed
  // actual model ("claude/claude-opus-5-6") when the model part is identical.
  function modelsDiffer(dispatched, actual) {
    const d = String(dispatched || "").trim().toLowerCase();
    const a = String(actual || "").trim().toLowerCase();
    if (!d || !a || d === a) return false;
    if (d.indexOf("/") === -1 && a.indexOf("/") !== -1) {
      return d !== a.slice(a.indexOf("/") + 1);
    }
    return true;
  }

  function formatAgentModel(a, fallback) {
    const dispatched = String((a && a.model) || "").trim();
    const actual = String((a && a.actualModel) || "").trim();
    if (actual && dispatched && modelsDiffer(dispatched, actual)) {
      return "asked for " + dispatched + ", running " + actual;
    }
    return actual || dispatched || String(fallback || "").trim();
  }

  function shortModelName(m) {
    const s = String(m || "").trim();
    const idx = s.indexOf("/");
    return idx >= 0 && idx < s.length - 1 ? s.slice(idx + 1) : s;
  }

  function activityInfo(a) {
    if (!a) return { text: "", known: false, show: false };
    // Orca calls a worker that has not begun its first turn "done", so its
    // times say nothing about it being at work.
    if (a.starting) return { text: "starting", known: false, show: true };
    const la = age(a.lastActivity);
    if (la !== "never") {
      const old = a.activityOld ? " (last known)" : "";
      return { text: "active " + la + " ago" + old, known: !old, show: true };
    }
    const st = a.state || effectiveState(a);
    if (!a.stuck && (st === "done" || st === "failed" || st === "idle")) {
      return { text: "", known: false, show: false };
    }
    return { text: "activity unknown", known: false, show: true };
  }

  function summarizeCloud(state) {
    const providers = CLOUD_PROVIDERS.map((p) => Object.assign({}, p, {
      active: 0,
      waiting: 0,
      sessions: 0,
      tokens: 0,
      agents: [],
    }));
    const byId = {};
    for (const p of providers) byId[p.id] = p;

    for (const a of (state && state.agents) || []) {
      const pid = classifyCloudProvider(effectiveModel(a));
      if (!pid) continue;
      const st = floorState(a);
      const entry = byId[pid];
      if (isWorkingState(st)) {
        entry.active++;
        entry.agents.push({ agent: a, state: st });
      } else if (st === "waiting" || st === "blocked") {
        entry.waiting++;
        entry.agents.push({ agent: a, state: st });
      }
    }
    for (const row of (state && state.spend) || []) {
      const pid = classifyCloudProvider(row.model);
      if (!pid) continue;
      const entry = byId[pid];
      entry.sessions += Number(row.sessions || 0);
      entry.tokens += Number(row.tokens || 0);
    }

    let totalActive = 0;
    let totalWaiting = 0;
    let totalSessions = 0;
    let totalTokens = 0;
    for (const p of providers) {
      totalActive += p.active;
      totalWaiting += p.waiting;
      totalSessions += p.sessions;
      totalTokens += p.tokens;
    }
    return { providers, byId, totalActive, totalWaiting, totalSessions, totalTokens };
  }

  function cloudSummaryLine(cloud) {
    const parts = [];
    for (const p of cloud.providers) {
      if (p.active > 0) parts.push(p.label + ": " + p.active);
    }
    if (parts.length) return parts.join(" · ");
    const waitParts = [];
    for (const p of cloud.providers) {
      if (p.waiting > 0) waitParts.push(p.label + ": " + p.waiting + " waiting");
    }
    return waitParts.length ? waitParts.join(" · ") : "No active cloud agents";
  }

  // Skin and hair palettes for diverse charming pixel characters.
  const SKINS = ["#f6d0b1", "#ecc09b", "#d9a074", "#b87a52", "#8c5638", "#f3c7b4"];
  const HAIRS = ["#1f1b24", "#4a2c1d", "#8a4b24", "#d4a14c", "#c95d3e", "#3b4259", "#6b2d5c", "#e2e8f0"];

  // Persistent module state (survives MC.render() ticks every 5 s).
  let showIdleCrew = true;
  let showTaskTags = true;
  let demoMode = false;
  let fullScreen = false;
  let showTopBar = true;
  let showSidebar = true;
  let preFsTopBar = true;
  let preFsSidebar = true;
  let selectedId = null; // actor key or station key
  let hoveredId = null;
  let hoverPos = { x: 0, y: 0 };

  let latestLiveState = null;
  let actors = new Map(); // key -> animated actor object
  let particles = [];
  let collabPulses = [];
  let animTime = 0;
  let lastFrameTs = 0;
  let rafId = 0;
  let canvasEl = null;
  let stageEl = null;
  let legendEl = null;
  let fsHotzoneEl = null;
  let fsHudEl = null;
  let fsStuckEl = null;
  let fsStuckShown = ""; // what the stuck callout says now
  let tooltipEl = null;
  let railScroll = 0; // where the side rail was scrolled to, kept across renders
  let hitTargets = []; // rebuilt each frame in virtual coordinates for crisp mouse picking

  // ---- Keyboard focus across renders ----------------------------------------
  //
  // Every snapshot and every five seconds the page is built anew, which drops
  // the keyboard focus to the top of the document. Controls carry a
  // "data-focus" name; the one that had the focus gets it back after a render.
  let focusName = null;

  function trackFocus(rootEl) {
    if (!rootEl || !rootEl.addEventListener) return;
    rootEl.addEventListener("focusin", (ev) => {
      const t = ev.target;
      focusName = (t && t.getAttribute && t.getAttribute("data-focus")) || null;
    });
    rootEl.addEventListener("focusout", (ev) => {
      const t = ev.target;
      // A render takes the control out of the page, which is not leaving it.
      const check = () => {
        const name = t && t.getAttribute && t.getAttribute("data-focus");
        if (name === focusName && document.contains(t) && document.activeElement !== t) focusName = null;
      };
      if (typeof queueMicrotask === "function") queueMicrotask(check);
      else check();
    });
  }

  function restoreFocus(rootEl) {
    if (!focusName) return;
    const now = document.activeElement;
    if (now && now !== document.body && document.contains(now)) return;
    const find = (node) => {
      if (node.getAttribute && node.getAttribute("data-focus") === focusName) return node;
      for (const child of node.childNodes || []) {
        const hit = find(child);
        if (hit) return hit;
      }
      return null;
    };
    const el = find(rootEl);
    if (el) el.focus({ preventScroll: true });
    else focusName = null;
  }

  // ---- Full-screen / focus mode helpers -------------------------------------

  function isOfficeActive() {
    if (typeof location === "undefined") return true;
    const id = String(location.hash || "").replace(/^#/, "");
    return id === "" || id === "office";
  }

  function canBrowserFullScreen() {
    return (
      typeof document !== "undefined" &&
      !!document.documentElement &&
      typeof document.documentElement.requestFullscreen === "function"
    );
  }

  function isBrowserFullScreen() {
    return typeof document !== "undefined" && !!document.fullscreenElement;
  }

  function syncBodyFullScreen() {
    if (typeof document === "undefined" || !document.body) return;
    const on = fullScreen && isOfficeActive();
    if (document.body.classList) {
      document.body.classList.toggle("office-fs", on);
    } else {
      const cls = String(document.body.className || "").split(/\s+/).filter((c) => c && c !== "office-fs");
      if (on) cls.push("office-fs");
      document.body.className = cls.join(" ");
    }
  }

  function enterFullScreen() {
    if (fullScreen) return;
    preFsTopBar = showTopBar;
    preFsSidebar = showSidebar;
    fullScreen = true;
    showTopBar = false;
    showSidebar = false;
    syncBodyFullScreen();
    MC.render();
  }

  function exitFullScreen(skipRender) {
    if (!fullScreen) return;
    fullScreen = false;
    showTopBar = preFsTopBar;
    showSidebar = preFsSidebar;
    syncBodyFullScreen();
    if (isBrowserFullScreen() && typeof document.exitFullscreen === "function") {
      try {
        const p = document.exitFullscreen();
        if (p && typeof p.catch === "function") p.catch(() => {});
      } catch (_) {}
    }
    if (!skipRender) MC.render();
  }

  function toggleBrowserFullScreen() {
    if (!canBrowserFullScreen()) return;
    if (isBrowserFullScreen()) {
      if (typeof document.exitFullscreen === "function") {
        try {
          const p = document.exitFullscreen();
          if (p && typeof p.catch === "function") p.catch(() => {});
        } catch (_) {}
      }
    } else {
      try {
        const p = document.documentElement.requestFullscreen();
        if (p && typeof p.catch === "function") p.catch(() => {});
      } catch (_) {}
    }
  }

  if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
    window.addEventListener("hashchange", () => {
      focusName = null;
      if (fullScreen && !isOfficeActive()) {
        exitFullScreen(true);
      } else {
        syncBodyFullScreen();
      }
    });
    window.addEventListener("keydown", (ev) => {
      if (!isOfficeActive()) return;
      if (ev.ctrlKey || ev.metaKey || ev.altKey || ev.repeat) return;
      const t = ev.target;
      const tag = t && t.tagName ? String(t.tagName).toUpperCase() : "";
      // Keys typed into a text field are text. A checkbox takes none of ours.
      const type = String((t && t.type) || (t && t.getAttribute && t.getAttribute("type")) || "").toLowerCase();
      const box = tag === "INPUT" && (type === "checkbox" || type === "radio");
      if ((tag === "INPUT" && !box) || tag === "TEXTAREA" || tag === "SELECT" || (t && t.isContentEditable)) return;
      if (ev.key === "Escape" && fullScreen) {
        if (ev.preventDefault) ev.preventDefault();
        exitFullScreen();
      } else if (ev.key === "f" || ev.key === "F") {
        if (ev.preventDefault) ev.preventDefault();
        if (fullScreen) exitFullScreen();
        else enterFullScreen();
      }
    });
  }

  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    document.addEventListener("fullscreenchange", () => {
      if (isOfficeActive()) MC.render();
    });
  }

  // Deterministic tiny hash for stable character appearance and animations.
  function hashStr(s) {
    let hval = 2166136261;
    s = String(s || "");
    for (let i = 0; i < s.length; i++) {
      hval ^= s.charCodeAt(i);
      hval = Math.imul(hval, 16777619);
    }
    return hval >>> 0;
  }

  function editorHostLabel(state) {
    const spec = currentThemeSpec(state);
    const raw = String((state && state.project && state.project.editorHost) || "").trim();
    if (!raw) return spec.workstation.defaultLabel;
    if (spec.id === "unreal-game") {
      return /unreal/i.test(raw) ? raw : raw + " Unreal Editor";
    }
    return raw;
  }

  function computeLabel(state) {
    const raw = String((state && state.project && state.project.computeName) || "").trim();
    return raw || "Compute";
  }

  function trunc(s, n) {
    s = String(s || "");
    return s.length > n ? s.slice(0, n - 1) + "…" : s;
  }

  function effectiveState(a) {
    if (!a) return "idle";
    if (a.state) return a.state;
    // The same rule as the Org chart: Orca's verdict counts only once the
    // worker has exited.
    if (a.liveness === "exited") {
      return a.orcaState === "succeeded" || a.orcaState === "completed" ? "done" : "failed";
    }
    if (a.orcaState === "working") return "working";
    return "idle";
  }

  // How long a finished agent (done or failed) stays visible on the floor and
  // in the side rail before clearing. Matches finishedWindow in store.go.
  const FINISHED_WINDOW_MS = 30 * 1000;

  // The times in a snapshot are the server's. This is what its clock shows now,
  // so that a browser whose clock is wrong clears finished agents on time.
  let clockOffset = 0;
  let clockState = null;
  function setClock(state) {
    if (state === clockState) return;
    clockState = state;
    const at = Date.parse((state && state.generatedAt) || "");
    clockOffset = isFinite(at) && at > 0 ? at - Date.now() : 0;
  }
  function serverNow() {
    return Date.now() + clockOffset;
  }

  // On the floor: somebody the owner should see at a desk with a task tag.
  function isActiveState(s) {
    return s === "working" || s === "reviewing" || s === "waiting" || s === "blocked" || s === "failed" || s === "done";
  }

  // Really at work right now, which is what the headline count means.
  function isWorkingState(s) {
    return s === "working" || s === "reviewing";
  }

  // Whether an agent is stuck (derived by the store; falls back to blocked for
  // minimal hand-built fixtures).
  function isStuckAgent(a) {
    if (!a) return false;
    const st = effectiveState(a);
    if (st === "done" || st === "failed") return false;
    return Boolean(a.stuck || st === "blocked");
  }

  function stuckReasonOf(a) {
    if (!a) return "";
    if (a.stuckReason) return a.stuckReason;
    if (effectiveState(a) === "blocked") return "blocked";
    return "";
  }

  // floorState is the state an agent is drawn in: a finished agent (done or
  // failed) stays visible for FINISHED_WINDOW_MS (30 s) and then clears so
  // completed and failed jobs never pile up on the floor.
  function floorState(a) {
    const st = effectiveState(a);
    if (st !== "done" && st !== "failed") return st;
    const at = Date.parse(a.updated || "");
    if (isFinite(at) && at > 0 && serverNow() - at <= FINISHED_WINDOW_MS) return st;
    return "idle";
  }

  // Remaining fraction (1 -> 0) of a finished agent's 30 s visible window.
  function finishedRemainingRatio(act) {
    if (!act || (act.state !== "done" && act.state !== "failed")) return 1;
    const at = Date.parse(act.updated || "");
    if (!isFinite(at) || at <= 0) return 1;
    const elapsed = Math.max(0, serverNow() - at);
    return Math.max(0, 1 - elapsed / FINISHED_WINDOW_MS);
  }

  // The jobs that ended within the last hour, as the server counted them: the
  // feed in the snapshot holds only its newest lines.
  function recentFinished(state) {
    const n = (state && state.finishedLastHour) || {};
    return { done: Number(n.done || 0), failed: Number(n.failed || 0) };
  }

  // Client-side preview snapshot so the owner can test-drive a full bustling
  // studio anytime without touching the live server or event log. Shows one
  // finished agent leaving (within its 30s window) and one stuck agent.
  function buildDemoSnapshot(base) {
    const now = Date.now();
    const ago = (mins) => new Date(now - mins * 60000).toISOString();
    const themeId = currentThemeId(base);
    const themeSpec = currentThemeSpec(base);
    const projectName = (base && base.project && base.project.name) || themeSpec.label;
    const editorHost = (base && base.project && base.project.editorHost) || themeSpec.workstation.defaultLabel;

    // The rack as this project has it set up: with a status command it has a
    // made-up mode and model, without one (or with it switched off) neither. The
    // capacity is the project's own; without a live project it is made up too.
    const liveProject = (base && base.project) || {};
    const computeStatus = liveProject.computeStatus || "on";
    const demoSlots = liveProject.computeStatus ? Number(liveProject.computeSlots || 0) : 4;

    let demoDepts = null;
    let demoAgents = null;
    let demoFeed = null;
    let demoLockText = "";
    let demoAttention = null;

    if (themeId === "reverse-engineering") {
      demoDepts = [
        { id: "command", name: "Ops Command", roles: [
          { id: "re-lead", name: "Lead Analyst", lead: true, runsOn: "Lead Agent", duty: "Scope & sign-off", agentIds: [] },
          { id: "re-pm", name: "Coordinator", runsOn: "Worker Agent", duty: "Unknowns & evidence ledger", agentIds: [] },
        ]},
        { id: "static", name: "Static Analysis", roles: [
          { id: "re-static-lead", name: "Static Lead", lead: true, runsOn: "Lead Agent", duty: "Binary architecture", agentIds: [] },
          { id: "re-binary", name: "Binary & Disasm", runsOn: "Worker Agent", duty: "ELF/Mach-O xrefs", agentIds: [] },
          { id: "re-decomp", name: "Decomp & Types", runsOn: "Worker Agent", duty: "Struct recovery", agentIds: [] },
          { id: "re-protocol", name: "Protocol & IPC", runsOn: "Worker Agent", duty: "Packet & wire formats", agentIds: [] },
        ]},
        { id: "dynamic", name: "Dynamic & Runtime", roles: [
          { id: "re-dyn-lead", name: "Runtime Lead", lead: true, runsOn: "QA Agent", duty: "Live trace checks", agentIds: [] },
          { id: "re-frida", name: "Instrumentation", runsOn: "Worker Agent", duty: "Frida hooks", agentIds: [] },
          { id: "re-verify", name: "Diff Verifier", runsOn: "Second Reviewer", duty: "Parity diff checks", agentIds: [] },
        ]},
        { id: "reconstruction", name: "Reconstruction Lab", roles: [
          { id: "re-rec-lead", name: "Recon Lead", lead: true, runsOn: "Lead Agent", duty: "Clean-room spec", agentIds: [] },
          { id: "re-reimpl", name: "Clean-Room Build", runsOn: "Worker Agent", duty: "Parser reimpl", agentIds: [] },
        ]},
      ];
      demoAgents = [
        { id: "demo-lead", role: "re-lead", model: "lead/architect", item: "RE-101", title: "Dispatch table & CFG triage", state: "working", started: ago(38), updated: ago(1), lastOutput: "Verifying vtable offsets on Disassembly Rig" },
        { id: "demo-pm", role: "re-pm", model: "local/coder-32b", item: "RE-101", title: "Obligation ledger & evidence bundle", state: "working", started: ago(34), updated: ago(2), lastOutput: "14/18 unknowns resolved with runtime traces" },
        { id: "demo-s1", role: "re-binary", model: "local/coder-32b", item: "RE-104", title: "Mach-O load commands & import graph", state: "working", started: ago(24), updated: ago(0.5), lastOutput: "Mapped 42 exported symbols & init routines" },
        { id: "demo-s2", role: "re-decomp", model: "local/coder-32b", item: "RE-105", title: "Recover session frame struct layout", state: "done", started: ago(42), updated: ago(1), lastOutput: "All 12 fields verified against live heap dump" },
        { id: "demo-s3", role: "re-protocol", model: "local/coder-32b", item: "RE-108", title: "Framing header checksum analysis", state: "blocked", started: ago(19), updated: ago(5), lastOutput: "Blocked on owner: capture fresh handshake PCAP?" },
        { id: "demo-d1", role: "re-frida", model: "minimax/MiniMax-M3.1-Flash", item: "RE-104", title: "Tracing IPC send/recv hooks", state: "reviewing", started: ago(14), updated: ago(0.5), lastOutput: "Hook telemetry matches static call graph" },
        { id: "demo-d2", role: "re-verify", model: "ollama-cloud/mistral-large-4", item: "RE-105", title: "Differential parity check vs reference", state: "working", started: ago(11), updated: ago(1), lastOutput: "100/100 packet fixtures byte-identical" },
        { id: "demo-r1", role: "re-reimpl", model: "local/coder-32b", item: "RE-105", title: "Clean-room codec implementation", state: "waiting", started: ago(22), updated: ago(6), lastOutput: "Waiting on owner: Go or Rust reference library?" },
      ];
      demoLockText = "Exclusive GDB/Frida trace session on " + editorHost;
      demoFeed = [
        { id: "df1", time: ago(0.5), type: "review", level: "pass", agent: { id: "demo-d1", role: "re-frida" }, text: "RE-104: runtime trace matches static call targets" },
        { id: "df2", time: ago(2), type: "build", level: "pass", agent: { id: "demo-d2", role: "re-verify" }, text: "Differential fixture suite: 100/100 passing" },
        { id: "df3", time: ago(5), type: "question", level: "warn", agent: { id: "demo-s3", role: "re-protocol" }, text: "Need fresh handshake capture for v2 framing" },
      ];
      demoAttention = [
        { level: "warn", kind: "question", text: "Need fresh handshake capture for v2 framing?", since: ago(5) },
      ];
    } else if (themeId === "app-dev") {
      demoDepts = [
        { id: "product", name: "Product HQ", roles: [
          { id: "prod-lead", name: "Product Lead", lead: true, runsOn: "Lead Agent", duty: "Architecture & PR sign-off", agentIds: [] },
          { id: "pm", name: "Delivery PM", runsOn: "Worker Agent", duty: "Sprint & release sequencing", agentIds: [] },
        ]},
        { id: "backend", name: "Platform & API", roles: [
          { id: "be-lead", name: "Backend Lead", lead: true, runsOn: "Lead Agent", duty: "API contracts & schema", agentIds: [] },
          { id: "be-api", name: "API Services", runsOn: "Worker Agent", duty: "Endpoints & workers", agentIds: [] },
          { id: "be-data", name: "Data & SQL", runsOn: "Worker Agent", duty: "Migrations & indexes", agentIds: [] },
          { id: "be-auth", name: "Auth & Billing", runsOn: "Worker Agent", duty: "OAuth & webhooks", agentIds: [] },
        ]},
        { id: "qa", name: "QA & Release", roles: [
          { id: "qa-lead", name: "QA Lead", lead: true, runsOn: "QA Agent", duty: "Reviews & fixes", agentIds: [] },
          { id: "qa-build", name: "Build & CI", runsOn: "QA Agent", duty: "Unit & typechecks", agentIds: [] },
          { id: "qa-e2e", name: "E2E Browser", runsOn: "QA Agent", duty: "Playwright flows", agentIds: [] },
        ]},
        { id: "frontend", name: "Design & UX Studio", roles: [
          { id: "fe-lead", name: "Frontend Lead", lead: true, runsOn: "Lead Agent", duty: "UI architecture", agentIds: [] },
          { id: "fe-ui", name: "UI Engineer", runsOn: "Worker Agent", duty: "Views & responsive layout", agentIds: [] },
          { id: "fe-review", name: "Visual Reviewer", runsOn: "Visual Reviewer", duty: "Desktop & mobile screenshots", agentIds: [] },
        ]},
      ];
      demoAgents = [
        { id: "demo-lead", role: "prod-lead", model: "lead/architect", item: "APP-42", title: "Staging checkout preview & sign-off", state: "working", started: ago(35), updated: ago(1), lastOutput: "Verifying responsive checkout flow on Staging Preview" },
        { id: "demo-be1", role: "be-api", model: "local/coder-32b", item: "APP-44", title: "Streaming webhook processor", state: "working", started: ago(21), updated: ago(0.5), lastOutput: "Idempotency keys & retry backoff passing tests" },
        { id: "demo-be2", role: "be-data", model: "local/coder-32b", item: "APP-45", title: "Composite index migration", state: "done", started: ago(40), updated: ago(1), lastOutput: "Query latency dropped from 180ms to 6ms" },
        { id: "demo-fe1", role: "fe-ui", model: "local/coder-32b", item: "APP-42", title: "Dashboard keyboard shortcuts & dark mode", state: "working", started: ago(18), updated: ago(1), lastOutput: "Focus rings and narrow viewport drawer verified" },
        { id: "demo-qa1", role: "qa-e2e", model: "minimax/MiniMax-M3.1-Flash", item: "APP-42", title: "Playwright checkout E2E suite", state: "reviewing", started: ago(12), updated: ago(0.5), lastOutput: "28/28 browser flows passing" },
        { id: "demo-fe2", role: "fe-review", model: "ollama-cloud/mistral-large-4", item: "APP-42", title: "Visual diff across 1280px & mobile", state: "waiting", started: ago(16), updated: ago(4), lastOutput: "Waiting on owner: compact or spacious table density?" },
      ];
      demoLockText = "Exclusive Playwright preview pass on " + editorHost;
      demoFeed = [
        { id: "df1", time: ago(0.5), type: "review", level: "pass", agent: { id: "demo-qa1", role: "qa-e2e" }, text: "APP-42: 28/28 Playwright E2E flows green" },
        { id: "df2", time: ago(2), type: "build", level: "pass", agent: { id: "demo-be2", role: "be-data" }, text: "Migration dry-run & unit suite green" },
        { id: "df3", time: ago(4), type: "question", level: "warn", agent: { id: "demo-fe2", role: "fe-review" }, text: "Table density: compact or spacious default?" },
      ];
      demoAttention = [
        { level: "warn", kind: "question", text: "Table density: compact or spacious default?", since: ago(4) },
      ];
    } else if (themeId === "devops-infra") {
      demoDepts = [
        { id: "command", name: "Incident Command", roles: [
          { id: "ops-lead", name: "Ops Commander", lead: true, runsOn: "Lead Agent", duty: "Change windows & rollback", agentIds: [] },
          { id: "ops-pm", name: "Change Coord", runsOn: "Worker Agent", duty: "Runbooks & batches", agentIds: [] },
        ]},
        { id: "infrastructure", name: "Infrastructure Bay", roles: [
          { id: "infra-lead", name: "Infra Lead", lead: true, runsOn: "Lead Agent", duty: "Topology & state safety", agentIds: [] },
          { id: "infra-iac", name: "Terraform IaC", runsOn: "Worker Agent", duty: "Plans & drift checks", agentIds: [] },
          { id: "infra-net", name: "Networking", runsOn: "Worker Agent", duty: "TLS, DNS & ingress", agentIds: [] },
          { id: "infra-k8s", name: "Clusters", runsOn: "Lead, cluster lock", duty: "Rollouts & node pools", agentIds: [] },
        ]},
        { id: "sre", name: "SRE & Reliability", roles: [
          { id: "sre-lead", name: "SRE Lead", lead: true, runsOn: "QA Agent", duty: "SLOs & canary checks", agentIds: [] },
          { id: "sre-obs", name: "Observability", runsOn: "Worker Agent", duty: "Metrics & alert rules", agentIds: [] },
          { id: "sre-chaos", name: "Failover Drills", runsOn: "QA Agent", duty: "Restore & load checks", agentIds: [] },
        ]},
        { id: "security", name: "Security & Audit", roles: [
          { id: "sec-lead", name: "Security Lead", lead: true, runsOn: "Lead Agent", duty: "Least-privilege review", agentIds: [] },
          { id: "sec-iam", name: "IAM & Secrets", runsOn: "Worker Agent", duty: "Key rotation & scan", agentIds: [] },
          { id: "sec-audit", name: "Hardening Audit", runsOn: "Second Reviewer", duty: "Exposure & CIS checks", agentIds: [] },
        ]},
      ];
      demoAgents = [
        { id: "demo-lead", role: "ops-lead", model: "lead/architect", item: "OPS-19", title: "Canary rollout & rollback verification", state: "working", started: ago(29), updated: ago(1), lastOutput: "Monitoring p99 latency on Cluster Console" },
        { id: "demo-i1", role: "infra-iac", model: "local/coder-32b", item: "OPS-21", title: "Terraform zero-downtime ingress plan", state: "working", started: ago(20), updated: ago(0.5), lastOutput: "terraform plan: 2 add, 1 change, 0 destroy" },
        { id: "demo-i2", role: "infra-net", model: "local/coder-32b", item: "OPS-22", title: "TLS certificate auto-renewal check", state: "done", started: ago(38), updated: ago(1), lastOutput: "All edge endpoints serving TLS 1.3 cleanly" },
        { id: "demo-s1", role: "sre-obs", model: "minimax/MiniMax-M3.1-Flash", item: "OPS-19", title: "SLO burn-rate alert rules", state: "reviewing", started: ago(14), updated: ago(0.5), lastOutput: "Alert thresholds validated against 30d baseline" },
        { id: "demo-sec1", role: "sec-audit", model: "ollama-cloud/mistral-large-4", item: "OPS-21", title: "Least-privilege IAM policy audit", state: "waiting", started: ago(18), updated: ago(5), lastOutput: "Waiting on owner: approve production change window?" },
      ];
      demoLockText = "Production canary change window on " + editorHost;
      demoFeed = [
        { id: "df1", time: ago(0.5), type: "review", level: "pass", agent: { id: "demo-s1", role: "sre-obs" }, text: "OPS-19: SLO error budget healthy (99.98%)" },
        { id: "df2", time: ago(2), type: "build", level: "pass", agent: { id: "demo-i1", role: "infra-iac" }, text: "terraform validate & policy checks green" },
        { id: "df3", time: ago(5), type: "question", level: "warn", agent: { id: "demo-sec1", role: "sec-audit" }, text: "Approve production change window for OPS-21?" },
      ];
      demoAttention = [
        { level: "warn", kind: "question", text: "Approve production change window for OPS-21?", since: ago(5) },
      ];
    } else {
      demoDepts = (base && base.departments && base.departments.length)
        ? base.departments.map((d) => ({
            id: d.id,
            name: d.name,
            roles: (d.roles || []).map((r) => Object.assign({}, r, { agentIds: [] })),
          }))
        : [
            { id: "executive", name: "Executive", roles: [
              { id: "executive", name: "Executive", lead: true, runsOn: "Lead Agent", duty: "Plan, specs & final review", agentIds: [] },
              { id: "pm", name: "Project Manager", runsOn: "Worker Agent", duty: "Tracker & sequencing", agentIds: [] },
            ]},
            { id: "engineering", name: "Engineering", roles: [
              { id: "eng-lead", name: "Engineering Lead", lead: true, runsOn: "Lead Agent", duty: "Architecture & PRs", agentIds: [] },
              { id: "eng-gameplay", name: "Gameplay Systems", runsOn: "Worker Agent", duty: "Gameplay systems", agentIds: [] },
              { id: "eng-world", name: "World and PCG", runsOn: "Worker Agent", duty: "World & PCG", agentIds: [] },
              { id: "eng-ui", name: "UI and Menus", runsOn: "Worker Agent", duty: "UI & HUD", agentIds: [] },
              { id: "eng-data", name: "Data and Economy", runsOn: "Worker Agent", duty: "Schemas & tables", agentIds: [] },
              { id: "eng-tools", name: "Tools", runsOn: "Worker Agent", duty: "Build & Mission Control", agentIds: [] },
            ]},
            { id: "qa", name: "Quality Assurance", roles: [
              { id: "qa-lead", name: "QA Lead", lead: true, runsOn: "QA Agent", duty: "Reviews & fixes", agentIds: [] },
              { id: "qa-build", name: "Build and Test Runner", runsOn: "QA Agent", duty: "Compiles & tests", agentIds: [] },
              { id: "qa-second", name: "Second Reviewer", runsOn: "Second Reviewer", duty: "Independent review", agentIds: [] },
            ]},
            { id: "graphics", name: "Graphics Design", roles: [
              { id: "gfx-lead", name: "Graphics Lead", lead: true, runsOn: "Lead Agent", duty: "Art bible & look", agentIds: [] },
              { id: "gfx-scout", name: "Asset Scout", runsOn: "Worker + Lead", duty: "Finds & vets assets", agentIds: [] },
              { id: "gfx-env", name: "Environment Artist", runsOn: "Lead, editor lock", duty: "Set dressing", agentIds: [] },
            ]},
          ];
      demoAgents = [
        { id: "demo-lead", role: "executive", model: "lead/architect", item: "GAME-11", title: "Level lighting & editor review", state: "working", started: ago(38), updated: ago(1), lastOutput: "Checking Unreal viewport lighting & collision" },
        { id: "demo-pm", role: "pm", model: "local/coder-32b", item: "GAME-11", title: "Batch sequencing & tracker updates", state: "working", started: ago(36), updated: ago(2), lastOutput: "6 workers live; 1 waiting on an answer" },
        { id: "demo-eng1", role: "eng-tools", model: "local/coder-32b", item: "GAME-12", title: "Automated build script", state: "working", started: ago(24), updated: ago(0.5), lastOutput: "Clean build in 4m 10s" },
        { id: "demo-eng2", role: "eng-gameplay", model: "local/coder-32b", item: "GAME-14", title: "Double jump & landing", state: "working", started: ago(22), updated: ago(1), lastOutput: "Tuning air control & coyote time" },
        { id: "demo-eng3", role: "eng-world", model: "local/coder-32b", item: "GAME-15", title: "Moving platforms", state: "done", started: ago(45), updated: ago(1), lastOutput: "All 12 platform paths loop without a gap" },
        { id: "demo-eng4", role: "eng-ui", model: "local/coder-32b", item: "GAME-16", title: "Score display", state: "blocked", started: ago(19), updated: ago(5), lastOutput: "Blocked on owner: a timer next to the score?" },
        { id: "demo-qa1", role: "qa-lead", model: "minimax/MiniMax-M3.1-Flash", item: "GAME-12", title: "Reviewing the build script", state: "reviewing", started: ago(14), updated: ago(0.5), lastOutput: "Checking a clean checkout builds" },
        { id: "demo-qa2", role: "qa-build", model: "minimax/MiniMax-M3.1-Flash", item: "GAME-14", title: "Running movement tests", state: "working", started: ago(12), updated: ago(1), lastOutput: "Build clean; 42/42 tests green" },
        { id: "demo-qa3", role: "qa-second", model: "ollama-cloud/mistral-large-4", item: "GAME-16", title: "Score display review", state: "reviewing", started: ago(9), updated: ago(1), lastOutput: "Checking the display at 1280 px" },
        { id: "demo-gfx1", role: "gfx-scout", model: "local/coder-32b", item: "GAME-18", title: "Sky & cloud packs", state: "waiting", started: ago(28), updated: ago(7), lastOutput: "Waiting on owner: which of two sky packs?" },
      ];
      demoLockText = "Level lighting pass on " + editorHost;
      demoFeed = [
        { id: "df1", time: ago(0.5), type: "review", level: "pass", agent: { id: "demo-qa1", role: "qa-lead" }, text: "GAME-12: build script review clean" },
        { id: "df2", time: ago(2), type: "build", level: "pass", agent: { id: "demo-qa2", role: "qa-build" }, text: "Movement tests: 0 failures" },
        { id: "df3", time: ago(5), type: "question", level: "warn", agent: { id: "demo-eng4", role: "eng-ui" }, text: "Score display: with a timer?" },
        { id: "df4", time: ago(6), type: "agent.done", state: "failed", level: "fail", agent: { id: "demo-eng5", role: "eng-data" }, text: "import failed: duplicate row name in the level table" },
      ];
      demoAttention = [
        { level: "warn", kind: "question", text: "Score display: with a timer?", since: ago(5) },
      ];
    }

    showEveryMark(demoAgents, demoFeed, demoAttention, now);

    const roleMap = {};
    for (const d of demoDepts) {
      for (const r of d.roles || []) roleMap[r.id] = r;
    }
    for (const a of demoAgents) {
      if (roleMap[a.role]) roleMap[a.role].agentIds.push(a.id);
    }

    return {
      generatedAt: new Date(now).toISOString(),
      project: Object.assign({}, (base && base.project) || {}, { name: projectName, theme: themeId, editorHost, computeStatus }),
      sources: (base && base.sources) || [],
      departments: demoDepts,
      agents: demoAgents,
      tracker: (base && base.tracker && base.tracker.total > 0)
        ? base.tracker
        : { done: 42, total: 188, cancelled: 0, phases: [], stages: { building: 4, qa: 2, review: 1, done: 42 }, ledger: [] },
      feed: demoFeed,
      finishedLastHour: {
        done: demoAgents.filter((a) => a.state === "done").length,
        failed: demoFeed.filter((ev) => ev.type === "agent.done" && ev.state === "failed").length,
      },
      pipeline: {
        branch: "demo/" + themeId,
        head: "a1b2c3d",
        subject: "Preview of active " + projectName + " sprint",
        dirty: 0,
        checks: "pass",
        buildLevel: "pass",
        lastBuild: "All 42 unit & race tests green",
      },
      compute: {
        mode: computeStatus === "on" ? "day" : "",
        model: computeStatus === "on" ? "coder-32b" : "",
        slotsUsed: demoAgents.filter((a) => a.state === "working" && a.model.startsWith("local/")).length,
        slotsTotal: demoSlots,
      },
      editorLock: { agentId: "demo-lead", since: ago(16), text: demoLockText },
      attention: demoAttention,
      spend: [
        { model: "local/coder-32b", sessions: 12, tokens: 1420000 },
        { model: "minimax/MiniMax-M3.1-Flash", sessions: 4, tokens: 320000 },
        { model: "ollama-cloud/mistral-large-4", sessions: 2, tokens: 185000 },
        { model: "claude/claude-opus-5-6", sessions: 1, tokens: 95000 },
      ],
    };
  }

  // showEveryMark gives a theme's preview cast the marks a live studio has, so
  // each theme shows all of them: a finished agent on its way out, a stuck one
  // that stays, how long ago each last produced output (one is unknown), and
  // one that runs on another model than the one asked for.
  function showEveryMark(agents, feed, attention, now) {
    const agoSec = (secs) => new Date(now - secs * 1000).toISOString();
    let unknown = false;
    agents.forEach((a, i) => {
      if (a.state === "done") {
        a.updated = a.lastActivity = agoSec(10);
        feed.unshift({
          id: "df0-" + a.id, time: a.updated, type: "agent.done", state: "done", level: "pass",
          agent: { id: a.id, role: a.role, title: a.title }, text: a.item + " complete — leaving the floor shortly",
        });
        return;
      }
      if (a.state === "blocked" || a.state === "waiting") {
        a.stuck = true;
        a.stuckReason = a.state === "blocked" ? "blocked" : "waiting for an answer";
        a.lastActivity = a.updated;
        attention.push({ level: "warn", kind: "agent", ref: a.id, text: "agent " + a.id + " " + a.stuckReason + ": " + a.title, since: a.updated });
        return;
      }
      if (!unknown && a.state === "working" && i > 0) {
        unknown = true; // Orca has no activity time for this one
        return;
      }
      a.lastActivity = agoSec(8 + (i * 13) % 45);
    });
    const lead = agents[0];
    lead.actualModel = "claude/claude-opus-5-6";
  }

  function effectiveSnapshot() {
    if (demoMode) return buildDemoSnapshot(latestLiveState);
    return latestLiveState;
  }

  // ---- Actor reconciliation & smooth walking --------------------------------

  function buildRoleLookup(state) {
    const byId = {};
    const list = [];
    for (const d of (state && state.departments) || []) {
      for (const r of d.roles || []) {
        const entry = { role: r, deptId: d.id, deptName: d.name };
        byId[r.id] = entry;
        list.push(entry);
      }
    }
    return { byId, list };
  }

  // ---- Walking routes ---------------------------------------------------------
  //
  // People walk through doorways, never through walls. Every room opens on
  // the central hallway (y = 135) through one door; the Break Lounge and the
  // Hot-Desks open upward into Engineering and QA, in line with those rooms'
  // own hallway doors, so one straight walk up the door column reaches the
  // hallway.
  const HALL_Y = 135;
  const ROOM_DOOR_X = { exec: 106, gfx: 328, eng: 137, qa: 357, lounge: 137, hot: 357 };

  function roomOf(x, y) {
    if (y >= 245) return x < 240 ? "lounge" : "hot";
    if (y >= 145) return x < 256 ? "eng" : "qa";
    if (y >= 124) return "hall";
    return x < 198 ? "exec" : "gfx";
  }

  // routeBetween lists the points to walk from one place to another.
  function routeBetween(fromX, fromY, toX, toY) {
    const a = roomOf(fromX, fromY);
    const b = roomOf(toX, toY);
    const end = { x: toX, y: toY };
    if (a === b) return [end];
    const doorA = ROOM_DOOR_X[a];
    const doorB = ROOM_DOOR_X[b];
    // Rooms stacked on one door column (Lounge under Engineering, Hot-Desks
    // under QA): walk the column, no hallway needed.
    if (doorA !== undefined && doorA === doorB) {
      return [{ x: doorA, y: fromY }, { x: doorA, y: toY }, end];
    }
    const pts = [];
    if (a !== "hall") {
      pts.push({ x: doorA, y: fromY });
      pts.push({ x: doorA, y: HALL_Y });
    }
    if (b !== "hall") {
      pts.push({ x: doorB, y: HALL_Y });
      pts.push({ x: doorB, y: toY });
    }
    pts.push(end);
    return pts;
  }

  // Compute target seat/hangout coordinates for every visible person in the office.
  function syncActors(state) {
    if (!state) return;
    const { byId: roleById, list: roleList } = buildRoleLookup(state);
    const agents = state.agents || [];
    const editorLock = state.editorLock || null;

    const desired = new Map();
    const deskUsage = {};
    let hotIdx = 0;

    const deptRoomSlot = {};
    const deptsArr = (state && state.departments) || [];
    for (let i = 0; i < deptsArr.length; i++) {
      deptRoomSlot[deptsArr[i].id] = i % 4;
    }
    const slotNext = [0, 0, 0, 0];
    const roleAssignedDesk = {};

    function allocDesk(roleId, deptId) {
      let base = ROLE_DESKS[roleId] || roleAssignedDesk[roleId];
      // Support any theme or custom project roles by seating them cleanly in
      // their department's room wing (slots 0..3) before hot-desks.
      if (!base && deptId && deptRoomSlot[deptId] !== undefined) {
        const slotIdx = deptRoomSlot[deptId];
        const bank = ROOM_DESK_SLOTS[slotIdx] || [];
        if (slotNext[slotIdx] < bank.length) {
          const spot = bank[slotNext[slotIdx]++];
          const rInfo = roleById[roleId];
          const short = (rInfo && rInfo.role && rInfo.role.name) ? trunc(rInfo.role.name, 10) : (roleId || "Worker");
          base = { x: spot.x, y: spot.y, dept: deptId, doorX: spot.doorX, hallY: spot.hallY, short };
          roleAssignedDesk[roleId] = base;
        }
      }
      if (!base) {
        const hot = HOT_DESKS[hotIdx % HOT_DESKS.length];
        hotIdx++;
        base = { x: hot.x, y: hot.y, dept: deptId || "visitor", doorX: hot.doorX, hallY: hot.hallY, short: roleId || "Worker" };
      }
      const key = base.x + "," + base.y;
      const count = deskUsage[key] || 0;
      deskUsage[key] = count + 1;
      // If two agents share a role, offset the second one neatly beside the desk.
      const offsetX = count === 0 ? 0 : (count % 2 === 1 ? 14 : -14);
      const offsetY = count === 0 ? 0 : 4;
      return {
        x: base.x + offsetX,
        y: base.y + 13 + offsetY,
        deskX: base.x,
        deskY: base.y,
        dept: base.dept || deptId || "visitor",
        doorX: base.doorX,
        hallY: base.hallY,
        short: base.short || roleId || "Agent",
        slot: count,
      };
    }

    const occupiedRoles = new Set();
    const stuckSinceById = {};
    for (const att of (state && state.attention) || []) {
      if (att.kind === "agent" && att.ref && att.since) {
        stuckSinceById[att.ref] = att.since;
      }
    }

    // 1. Every live/recent agent (finished agents stay for 30 s then clear;
    //    stuck agents always stay on the floor regardless of state).
    for (const a of agents) {
      const stuck = isStuckAgent(a);
      const stuckReason = stuck ? stuckReasonOf(a) : "";
      const st = stuck ? effectiveState(a) : floorState(a);
      const roleEntry = a.role ? roleById[a.role] : null;
      const isAssigned = !!roleEntry;
      // Only somebody with something going on (or stuck) takes a seat as an
      // agent. Finished agents drop out after FINISHED_WINDOW_MS (30 s).
      if (!isActiveState(st) && !stuck) continue;

      if (isAssigned) occupiedRoles.add(a.role);
      const deptId = roleEntry ? roleEntry.deptId : "visitor";
      const desk = allocDesk(isAssigned ? a.role : "", deptId);

      // If this agent currently holds the exclusive workstation lock, place
      // them at the glowing workstation in the Command Suite!
      const holdsEditor = !!(editorLock && editorLock.agentId && editorLock.agentId === a.id);
      const targetX = holdsEditor ? STATIONS.workstation.seatX : desk.x;
      const targetY = holdsEditor ? STATIONS.workstation.seatY : desk.y;

      const actorKey = "agent:" + a.id;
      desired.set(actorKey, {
        key: actorKey,
        kind: "agent",
        id: a.id,
        roleId: a.role || "",
        roleName: roleEntry ? (roleEntry.role.name || roleEntry.role.id) : (a.id || "Worker"),
        shortName: desk.short,
        lead: !!(roleEntry && roleEntry.role.lead),
        dept: deptId,
        deptName: roleEntry ? roleEntry.deptName : "Unassigned",
        dispatchedModel: a.model || "",
        actualModel: a.actualModel || "",
        model: formatAgentModel(a, roleEntry ? roleEntry.role.runsOn : ""),
        modelMismatch: modelsDiffer(a.model, a.actualModel),
        item: a.item || "",
        title: a.title || "",
        state: st,
        stuck,
        stuckReason,
        stuckSince: stuck ? (stuckSinceById[a.id] || a.updated || a.started || "") : "",
        active: isActiveState(st) || stuck,
        started: a.started || "",
        updated: a.updated || "",
        lastActivity: a.lastActivity || "",
        activityOld: !!a.activityOld,
        starting: !!a.starting,
        lastOutput: a.lastOutput || "",
        duty: roleEntry ? (roleEntry.role.duty || "") : "",
        holdsEditor,
        deskSlot: desk.slot,
        targetX,
        targetY,
        deskX: holdsEditor ? STATIONS.workstation.x + 25 : desk.deskX,
        deskY: holdsEditor ? STATIONS.workstation.y + 18 : desk.deskY,
        doorX: holdsEditor ? 106 : desk.doorX,
        hallY: holdsEditor ? 135 : desk.hallY,
        facing: "up",
      });
    }

    // 2. Idle staff for unoccupied roles (when showIdleCrew is enabled).
    if (showIdleCrew) {
      const usedLounge = new Set();
      for (const entry of roleList) {
        const r = entry.role;
        if (occupiedRoles.has(r.id)) continue;
        const desk = ROLE_DESKS[r.id];
        if (!desk) continue;

        const hval = hashStr(r.id);
        // Deterministically place a few idle folks in the cozy Break Lounge so
        // nobody plays musical chairs when another role wakes up.
        const wantLounge = (hval % 4 === 0);
        const spotIdx = (hval >>> 3) % LOUNGE_SPOTS.length;
        const inLounge = wantLounge && !usedLounge.has(spotIdx);
        let tx = desk.x;
        let ty = desk.y + 13;
        let activity = "standby";
        let facing = "up";

        if (inLounge) {
          usedLounge.add(spotIdx);
          const spot = LOUNGE_SPOTS[spotIdx];
          tx = spot.x;
          ty = spot.y;
          activity = spot.activity;
          facing = spot.activity === "couch" ? "down" : "up";
        }

        const actorKey = "role:" + r.id;
        desired.set(actorKey, {
          key: actorKey,
          kind: "idle-role",
          id: r.id,
          roleId: r.id,
          roleName: r.name || r.id,
          shortName: desk.short,
          lead: !!r.lead,
          dept: entry.deptId,
          deptName: entry.deptName,
          model: r.runsOn || "",
          item: "",
          title: "",
          state: "idle",
          active: false,
          started: "",
          updated: "",
          lastOutput: "",
          duty: r.duty || "",
          holdsEditor: false,
          targetX: tx,
          targetY: ty,
          deskX: desk.x,
          deskY: desk.y,
          doorX: desk.doorX,
          hallY: desk.hallY,
          activity,
          facing,
        });
      }
    }

    // Reconcile into persistent actors map so existing folks smoothly walk to new destinations.
    for (const k of Array.from(actors.keys())) {
      if (!desired.has(k)) {
        actors.delete(k);
        // Somebody who left must not stay selected: the inspector would
        // silently show another person.
        if (selectedId === k) selectedId = null;
        if (hoveredId === k) {
          hoveredId = null;
          updateTooltip(null);
        }
      }
    }

    for (const [k, info] of desired.entries()) {
      const prev = actors.get(k);
      const hv = hashStr(info.roleId || info.id);
      if (!prev) {
        actors.set(k, Object.assign({}, info, {
          x: info.targetX,
          y: info.targetY,
          homeX: info.targetX,
          homeY: info.targetY,
          waypoints: [],
          bobPhase: (hv % 100) / 100 * Math.PI * 2,
          skin: SKINS[hv % SKINS.length],
          hair: HAIRS[(hv >>> 4) % HAIRS.length],
          hairStyle: (hv >>> 8) % 5,
          hasGlasses: ((hv >>> 12) % 4) === 0,
          hasHeadphones: info.dept === "engineering" && ((hv >>> 14) % 3) === 0,
          hasBeret: info.dept === "graphics" && ((hv >>> 14) % 3) === 0,
          wanderTimer: 3 + (hv % 7),
        }));
      } else {
        // The place this render assigns is the person's home. Somebody idle
        // in the lounge strolls away from it between renders; that stroll is
        // theirs to keep, so only a home that really changed sends them
        // walking. (Comparing against the strolled-to spot sent people back
        // "home" through the walls every five seconds.)
        const homeMoved = Math.hypot(prev.homeX - info.targetX, prev.homeY - info.targetY) > 6;
        const strolling = !homeMoved && info.kind === "idle-role" && info.activity && info.activity !== "standby"
          ? { targetX: prev.targetX, targetY: prev.targetY, activity: prev.activity, facing: prev.facing }
          : null;
        Object.assign(prev, info, strolling || {});
        prev.homeX = info.targetX;
        prev.homeY = info.targetY;
        if (homeMoved) {
          prev.waypoints = routeBetween(prev.x, prev.y, info.targetX, info.targetY);
        }
      }
    }

    // Build collaboration links between active agents sharing a tracker item,
    // or between Executive/PM and active leads/workers.
    const byItem = {};
    for (const act of actors.values()) {
      if (!act.active || !act.item) continue;
      (byItem[act.item] || (byItem[act.item] = [])).push(act);
    }
    const links = [];
    for (const [itemId, group] of Object.entries(byItem)) {
      if (group.length < 2) continue;
      for (let i = 0; i < group.length - 1; i++) {
        links.push({ from: group[i].key, to: group[i + 1].key, item: itemId });
      }
    }
    collabPulses = links;
  }

  // ---- Simulation step (walking, particles, idle lounge wandering) ----------

  function stepSim(dt) {
    animTime += dt;

    for (const act of actors.values()) {
      // Follow waypoints if walking.
      if (act.waypoints && act.waypoints.length) {
        const wp = act.waypoints[0];
        const dx = wp.x - act.x;
        const dy = wp.y - act.y;
        const dist = Math.hypot(dx, dy);
        const speed = act.active ? 54 : 26;
        if (dist <= speed * dt + 0.5) {
          act.x = wp.x;
          act.y = wp.y;
          act.waypoints.shift();
        } else {
          act.x += (dx / dist) * speed * dt;
          act.y += (dy / dist) * speed * dt;
        }
        act.walking = true;
      } else {
        act.walking = false;
        // Idle folks in the lounge occasionally stroll between lounge spots!
        if (!act.active && act.activity && act.activity !== "standby") {
          act.wanderTimer -= dt;
          if (act.wanderTimer <= 0) {
            act.wanderTimer = 7 + (Math.random() * 8);
            const nextSpot = LOUNGE_SPOTS[Math.floor(Math.random() * LOUNGE_SPOTS.length)];
            // Avoid crowding the exact same pixel.
            const ox = (Math.random() - 0.5) * 8;
            act.targetX = nextSpot.x + ox;
            act.targetY = nextSpot.y;
            act.activity = nextSpot.activity;
            act.facing = nextSpot.activity === "couch" ? "down" : "up";
            act.waypoints = [{ x: act.targetX, y: act.targetY }];
          }
        }
      }

      // Spawn subtle expressive pixel particles for active states.
      if (!act.walking && act.active && Math.random() < dt * 1.4) {
        if (act.state === "working") {
          particles.push({ x: act.deskX + (Math.random() - 0.5) * 14, y: act.deskY - 5, vx: (Math.random() - 0.5) * 5, vy: -9 - Math.random() * 6, life: 1.1, maxLife: 1.1, color: "#5eead4", kind: "code" });
        } else if (act.state === "reviewing") {
          particles.push({ x: act.x + (Math.random() - 0.5) * 8, y: act.y - 16, vx: (Math.random() - 0.5) * 4, vy: -8, life: 1.0, maxLife: 1.0, color: "#e879f9", kind: "spark" });
        } else if (act.state === "done") {
          particles.push({ x: act.x + (Math.random() - 0.5) * 14, y: act.y - 14, vx: (Math.random() - 0.5) * 14, vy: -14 - Math.random() * 8, life: 1.2, maxLife: 1.2, color: Math.random() > 0.5 ? "#4ade80" : "#fde047", kind: "confetti" });
        } else if (act.state === "failed") {
          particles.push({ x: act.deskX + (Math.random() - 0.5) * 6, y: act.deskY - 4, vx: (Math.random() - 0.5) * 4, vy: -10, life: 1.3, maxLife: 1.3, color: "#94a3b8", kind: "smoke" });
        }
      }
    }

    // Coffee bar rising steam particles!
    if (Math.random() < dt * 2.5) {
      particles.push({ x: 31 + (Math.random() - 0.5) * 5, y: 251, vx: (Math.random() - 0.5) * 2, vy: -7 - Math.random() * 4, life: 1.4, maxLife: 1.4, color: "#cbd5e1", kind: "steam" });
    }

    // Update particles.
    for (let i = particles.length - 1; i >= 0; i--) {
      const p = particles[i];
      p.x += p.vx * dt;
      p.y += p.vy * dt;
      p.life -= dt;
      if (p.life <= 0) particles.splice(i, 1);
    }
    if (particles.length > 80) particles.splice(0, particles.length - 80);
  }

  // ---- Pixel-Art Rendering Primitives ---------------------------------------

  // Helper to draw crisp pixel rectangles mapped from virtual (VW x VH) coords.
  function makePainter(ctx, sx, sy) {
    function rect(x, y, w, h, color) {
      ctx.fillStyle = color;
      ctx.fillRect(Math.round(x * sx), Math.round(y * sy), Math.max(1, Math.round(w * sx)), Math.max(1, Math.round(h * sy)));
    }
    function outline(x, y, w, h, color) {
      rect(x, y, w, 1, color);
      rect(x, y + h - 1, w, 1, color);
      rect(x, y, 1, h, color);
      rect(x + w - 1, y, 1, h, color);
    }
    function text(str, x, y, color, sizePx, align, bold) {
      ctx.fillStyle = color;
      ctx.font = (bold ? "700 " : "600 ") + Math.round(sizePx) + "px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      ctx.textAlign = align || "left";
      ctx.textBaseline = "middle";
      ctx.fillText(str, x * sx, y * sy);
    }
    function sans(str, x, y, color, sizePx, align, bold) {
      ctx.fillStyle = color;
      ctx.font = (bold ? "700 " : "500 ") + Math.round(sizePx) + "px -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif";
      ctx.textAlign = align || "left";
      ctx.textBaseline = "middle";
      ctx.fillText(str, x * sx, y * sy);
    }
    return { rect, outline, text, sans, sx, sy, ctx };
  }

  // Draw the studio floorplan, walls, windows, furniture, and live stations.
  function drawStudio(p, state) {
    const { rect, outline, text } = p;
    const t = animTime;

    // 1. Outer background
    rect(0, 0, VW, VH, "#0d1117");

    // 2. Top back wall with cozy panoramic windows
    rect(4, 2, VW - 8, 24, "#1b2230");
    rect(4, 24, VW - 8, 2, "#2d3748");

    // 3 panoramic windows along the top wall with animated stars & drifting cloud
    const windows = [
      { x: 92, w: 46 },
      { x: 266, w: 58 },
      { x: 386, w: 62 },
    ];
    for (let wi = 0; wi < windows.length; wi++) {
      const win = windows[wi];
      rect(win.x - 1, 5, win.w + 2, 16, "#334155");
      rect(win.x, 6, win.w, 14, "#0f1c33");
      rect(win.x, 14, win.w, 6, "#162a4a");
      // Twinkling pixel stars
      for (let s = 0; s < 4; s++) {
        const sx = win.x + 5 + ((s * 13 + wi * 7) % (win.w - 8));
        const sy = 8 + ((s * 5 + wi * 3) % 6);
        const blink = Math.sin(t * 2.2 + s * 1.7 + wi) > 0.2;
        rect(sx, sy, 1, 1, blink ? "#fef08a" : "#64748b");
      }
      // Gentle drifting cloud
      const cx = win.x + ((Math.floor(t * 2.5 + wi * 19)) % (win.w - 10));
      rect(cx, 13, 8, 2, "#243b61");
      rect(cx + 2, 12, 4, 1, "#2c4875");
      // Window pane divider
      rect(win.x + Math.floor(win.w / 2), 6, 1, 14, "#334155");
    }

    const theme = currentThemeSpec(state);
    const rm = theme.rooms;

    // 3. Room floors with subtle pixel tile patterns (theme-driven)
    // Top-left Command / Executive Suite
    rect(6, 26, 190, 98, rm.tl.floor);
    for (let y = 26; y < 124; y += 6) {
      rect(6, y, 190, 1, rm.tl.line);
      for (let x = 14 + (y % 12); x < 192; x += 26) rect(x, y, 1, 6, rm.tl.line);
    }
    rect(22, 54, 102, 52, rm.tl.rug);
    outline(22, 54, 102, 52, rm.tl.rugA);
    outline(24, 56, 98, 48, rm.tl.rugB);

    // Top-right Specialty Studio
    rect(200, 26, 274, 98, rm.tr.floor);
    for (let y = 26; y < 124; y += 12) {
      for (let x = 200; x < 474; x += 12) {
        if (((x + y) / 12) % 2 === 0) rect(x, y, 12, 12, rm.tr.tile);
      }
    }

    // Central Hallway (crisp corridor tiles)
    rect(6, 124, 468, 22, "#1a212e");
    for (let x = 6; x < 474; x += 14) {
      rect(x, 124, 1, 22, "#151b26");
    }
    rect(6, 134, 468, 2, "#232d3f");

    // Bottom-left Core Wing
    rect(6, 146, 248, 98, rm.bl.floor);
    for (let y = 146; y < 244; y += 12) {
      for (let x = 6; x < 254; x += 12) {
        if (((x + y) / 12) % 2 === 0) rect(x, y, 12, 12, rm.bl.tile);
      }
    }

    // Bottom-right Verification / QA / Runtime Lab
    rect(258, 146, 216, 98, rm.br.floor);
    for (let y = 146; y < 244; y += 12) {
      for (let x = 258; x < 474; x += 12) {
        if (((x + y) / 12) % 2 === 0) rect(x, y, 12, 12, rm.br.tile);
      }
    }

    // Bottom Strip: Break Lounge (left) + Hot-Desks (right)
    rect(6, 246, 232, 42, "#221d18");
    for (let y = 246; y < 288; y += 6) rect(6, y, 232, 1, "#1c1713");
    rect(242, 246, 232, 42, "#161d28");
    for (let x = 242; x < 474; x += 12) rect(x, 246, 1, 42, "#1b2432");

    // 4. Interior Partition Walls (with open doorways)
    outline(4, 2, VW - 8, VH - 4, "#334155");
    rect(196, 26, 4, 98, "#2d3748");
    rect(197, 26, 2, 98, "#1e293b");
    rect(6, 122, 84, 4, "#2d3748");
    rect(122, 122, 188, 4, "#2d3748");
    rect(346, 122, 128, 4, "#2d3748");
    rect(6, 144, 114, 4, "#2d3748");
    rect(154, 144, 186, 4, "#2d3748");
    rect(374, 144, 100, 4, "#2d3748");
    rect(254, 146, 4, 98, "#2d3748");
    rect(255, 146, 2, 98, "#1e293b");
    rect(6, 242, 114, 4, "#2d3748");
    rect(154, 242, 186, 4, "#2d3748");
    rect(374, 242, 100, 4, "#2d3748");
    rect(238, 246, 4, 42, "#2d3748");

    // 5. Room Labels (theme-driven studio signage)
    text(rm.tl.label, 12, 32, rm.tl.color, 7.2 * p.sy, "left", true);
    text(rm.tr.label, 206, 32, rm.tr.color, 7.2 * p.sy, "left", true);
    text(rm.bl.label, 44, 152, rm.bl.color, 7.2 * p.sy, "left", true);
    text(rm.br.label, 264, 152, rm.br.color, 7.2 * p.sy, "left", true);
    text(rm.lounge, 10, 283, "#cbd5e188", 6.2 * p.sy, "left", true);
    text(rm.hot, 246, 283, "#94a3b888", 6.2 * p.sy, "left", true);

    // 6. Live Wall Progress Whiteboard (Executive back wall)
    const tr = (state && state.tracker) || {};
    const done = tr.done || 0;
    const total = tr.total || 0;
    const pct = percent(done, total);
    const pb = STATIONS.progress;
    rect(pb.x, pb.y, pb.w, pb.h, "#0f172a");
    outline(pb.x, pb.y, pb.w, pb.h, selectedId === "station:progress" ? "#5eead4" : "#475569");
    text("PLAN " + done + "/" + total, pb.x + 4, pb.y + 7, "#e2e8f0", 6.5 * p.sy, "left", true);
    rect(pb.x + 4, pb.y + 12, pb.w - 8, 4, "#1e293b");
    if (pct > 0) rect(pb.x + 4, pb.y + 12, Math.max(2, Math.round((pb.w - 8) * (pct / 100))), 4, "#4ade80");
    hitTargets.push({ id: "station:progress", x: pb.x, y: pb.y, w: pb.w, h: pb.h, label: "Plan Progress: " + done + "/" + total + " (" + pct + "%)" });

    // 7. Specialty Wall Board (swatches / signal / palette)
    rect(206, 5, 44, 16, "#1e293b");
    outline(206, 5, 44, 16, "#475569");
    const swatches = theme.swatches;
    for (let i = 0; i < swatches.length; i++) {
      rect(209 + i * 6.5, 8, 5, 5, swatches[i]);
    }
    rect(209, 15, 38, 3, "#334155");
    rect(209, 15, 18, 3, swatches[0]);

    // 8. Exclusive Workstation (Unreal Editor / Disassembly Rig / Staging / Cluster)
    const sc = STATIONS.workstation;
    const ws = theme.workstation;
    const lock = state && state.editorLock;
    const lockPulse = lock ? (0.55 + 0.45 * Math.sin(t * 4)) : 0;
    if (lock) {
      rect(sc.x - 2, sc.y - 2, sc.w + 4, sc.h + 4, "rgba(251,191,36," + (0.14 + 0.1 * lockPulse).toFixed(2) + ")");
    }
    rect(sc.x, sc.y + 12, sc.w, 14, "#3b2f26");
    rect(sc.x + 1, sc.y + 13, sc.w - 2, 11, "#4c3d32");
    rect(sc.x + 7, sc.y + 2, 36, 14, "#0f172a");
    outline(sc.x + 7, sc.y + 2, 36, 14, selectedId === "station:workstation" ? "#5eead4" : lock ? "#fbbf24" : "#475569");
    if (lock) {
      if (ws.screen === "hex") {
        // Reverse Engineering: phosphor green disassembly / hex scroll
        rect(sc.x + 9, sc.y + 4, 32, 10, "#051912");
        const off = Math.floor(t * 3) % 3;
        for (let row = 0; row < 3; row++) {
          rect(sc.x + 11, sc.y + 5 + row * 3, 10 + ((row + off) % 3) * 6, 1, row === off ? "#34d399" : "#10b98188");
        }
      } else if (ws.screen === "web") {
        // App Dev: browser preview header + UI cards
        rect(sc.x + 9, sc.y + 4, 32, 10, "#0f1e36");
        rect(sc.x + 9, sc.y + 4, 32, 2, "#38bdf8");
        rect(sc.x + 11, sc.y + 8, 12, 4, "#1e3a5f");
        rect(sc.x + 25, sc.y + 8, 14, 4, "#312e81");
      } else if (ws.screen === "ops") {
        // DevOps / Infra: telemetry bars & live pulse
        rect(sc.x + 9, sc.y + 4, 32, 10, "#17120c");
        for (let b = 0; b < 6; b++) {
          const bh = 2 + Math.round((Math.sin(t * 3 + b * 1.1) * 0.5 + 0.5) * 6);
          rect(sc.x + 11 + b * 5, sc.y + 13 - bh, 3, bh, b === 4 ? "#fbbf24" : "#38bdf8");
        }
      } else {
        // Unreal Game: animated mini 3D UE5 viewport
        rect(sc.x + 9, sc.y + 4, 32, 10, "#172554");
        rect(sc.x + 9, sc.y + 10, 32, 4, "#1e3a5f");
        const cx = sc.x + 22 + Math.round(Math.sin(t * 2.5) * 4);
        rect(cx, sc.y + 6, 6, 5, "#fbbf24");
        rect(cx + 1, sc.y + 7, 4, 3, "#fde68a");
      }
      text(ws.tag + " LOCK", sc.x + 25, sc.y + 21, "#fbbf24", 6 * p.sy, "center", true);
    } else {
      rect(sc.x + 9, sc.y + 4, 32, 10, "#111827");
      const bx = sc.x + 12 + Math.round((Math.sin(t * 0.9) * 0.5 + 0.5) * 18);
      rect(bx, sc.y + 7, 6, 3, "#334155");
      text(ws.tag + " FREE", sc.x + 25, sc.y + 21, "#94a3b8", 5.8 * p.sy, "center", false);
    }
    // Chair in front of the exclusive workstation
    rect(sc.seatX - 4, sc.seatY - 1, 8, 6, "#273449");
    const editorName = editorHostLabel(state);
    hitTargets.push({
      id: "station:workstation",
      x: sc.x, y: sc.y, w: sc.w, h: sc.h + 10,
      label: lock ? (editorName + " locked by " + (lock.agentId || "?") + (lock.text ? " — " + lock.text : "")) : (editorName + ": free"),
    });

    // 9. Local Compute Server Rack (Engineering Wing left wall, upper)
    const rack = (state && state.compute) || {};
    const compName = computeLabel(state);
    const slotsUsed = rack.slotsUsed || 0;
    const sr = STATIONS.compute;
    rect(sr.x, sr.y, sr.w, sr.h, "#0f172a");
    outline(sr.x, sr.y, sr.w, sr.h, selectedId === "station:compute" ? "#5eead4" : "#334155");
    text(trunc(compName, 6), sr.x + sr.w / 2, sr.y + 5, "#5eead4", 5.8 * p.sy, "center", true);
    // Eight blades with blinking LEDs, however many slots the rack has
    for (let i = 0; i < 8; i++) {
      const sy = sr.y + 9 + i * 4;
      rect(sr.x + 3, sy, sr.w - 6, 3, "#1e293b");
      const lit = i < slotsUsed;
      const blink = lit && (Math.sin(t * 7 + i * 1.9) > -0.35);
      rect(sr.x + 4, sy + 1, 3, 1, lit ? (blink ? "#34d399" : "#059669") : "#334155");
      if (lit) rect(sr.x + 9, sy + 1, 10, 1, "#22d3ee66");
    }
    text(MC.computeSlots(rack), sr.x + sr.w / 2, sr.y + sr.h - 3, "#94a3b8", 5.5 * p.sy, "center", false);
    hitTargets.push({
      id: "station:compute",
      x: sr.x, y: sr.y, w: sr.w, h: sr.h,
      label: compName + " (" + (MC.computeStatusNote(state) || rack.model || "unknown") + "): slots in use " + MC.computeSlots(rack),
    });

    // 9b. Cloud Agents Tracker Console (Engineering Wing left wall, below the compute rack)
    const cloud = summarizeCloud(state);
    const cl = STATIONS.cloud;
    const cloudBorder = selectedId === "station:cloud" ? "#5eead4" : cloud.totalActive > 0 ? "#38bdf8" : "#334155";
    rect(cl.x, cl.y, cl.w, cl.h, "#0f172a");
    outline(cl.x, cl.y, cl.w, cl.h, cloudBorder);
    // Tiny pixel cloud icon + header
    const iconCol = cloud.totalActive > 0 ? "#38bdf8" : "#64748b";
    rect(cl.x + 4, cl.y + 3, 4, 2, iconCol);
    rect(cl.x + 3, cl.y + 4, 6, 2, iconCol);
    text("CLOUD", cl.x + 11, cl.y + 5, "#38bdf8", 5.2 * p.sy, "left", true);
    if (cloud.totalActive > 0) {
      const pulse = Math.sin(t * 5) > -0.2;
      rect(cl.x + cl.w - 5, cl.y + 4, 2, 2, pulse ? "#34d399" : "#059669");
    }
    // 4 cloud provider rows: MiniMax, Ollama Cloud, Antigravity, Claude
    for (let i = 0; i < cloud.providers.length; i++) {
      const cp = cloud.providers[i];
      const ry = cl.y + 10 + i * 6;
      rect(cl.x + 2, ry, cl.w - 4, 5, cp.active > 0 ? "#162235" : "#131c2b");
      text(cp.short, cl.x + 3.2, ry + 2.7, cp.active > 0 ? cp.color : "#64748b", 4.5 * p.sy, "left", cp.active > 0);
      // Up to 5 live LED pips showing concurrent agents on this provider
      const maxPips = 5;
      for (let b = 0; b < maxPips; b++) {
        const px = cl.x + 15 + b * 3;
        const isLit = b < cp.active;
        const isWaitPip = !isLit && cp.active === 0 && b === 0 && cp.waiting > 0;
        const blink = isLit && (Math.sin(t * 6.5 + i * 1.7 + b * 1.3) > -0.45);
        const pipCol = isLit
          ? (blink ? cp.color : cp.color + "88")
          : isWaitPip
            ? "#fbbf2477"
            : "#243044";
        rect(px, ry + 1.5, 2, 2, pipCol);
      }
      text(String(cp.active), cl.x + cl.w - 3, ry + 2.7, cp.active > 0 ? "#f8fafc" : "#475569", 4.7 * p.sy, "right", cp.active > 0);
    }
    const footerTxt = cloud.totalActive > 0
      ? cloud.totalActive + " ACTIVE"
      : cloud.totalWaiting > 0
        ? cloud.totalWaiting + " STANDBY"
        : "0 ACTIVE";
    text(
      footerTxt,
      cl.x + cl.w / 2,
      cl.y + cl.h - 4,
      cloud.totalActive > 0 ? "#e2e8f0" : "#64748b",
      4.8 * p.sy,
      "center",
      cloud.totalActive > 0
    );
    hitTargets.push({
      id: "station:cloud",
      x: cl.x, y: cl.y, w: cl.w, h: cl.h,
      cloud,
      label: "Cloud Agents (" + cloud.totalActive + " active): " + cloudSummaryLine(cloud),
    });

    // 10. CI & Pipeline Wall Monitor (QA Lab top-right)
    const pipe = (state && state.pipeline) || {};
    const ci = STATIONS.ciWall;
    const bLvl = pipe.buildLevel || (pipe.checks === "pass" ? "pass" : pipe.checks === "fail" ? "fail" : "");
    const ciColor = bLvl === "pass" ? "#4ade80" : bLvl === "fail" ? "#f87171" : "#fbbf24";
    rect(ci.x, ci.y, ci.w, ci.h, "#0f172a");
    outline(ci.x, ci.y, ci.w, ci.h, selectedId === "station:ciWall" ? "#5eead4" : ciColor);
    text("CI/PR", ci.x + 4, ci.y + 6, "#94a3b8", 5.5 * p.sy, "left", true);
    // Status dot
    rect(ci.x + ci.w - 8, ci.y + 4, 4, 4, ciColor);
    text(trunc(pipe.branch || "no branch", 14), ci.x + 4, ci.y + 14, "#e2e8f0", 5.0 * p.sy, "left", false);
    text(bLvl ? bLvl.toUpperCase() : "IDLE", ci.x + 4, ci.y + 22, ciColor, 5.5 * p.sy, "left", true);
    hitTargets.push({
      id: "station:ciWall",
      x: ci.x, y: ci.y, w: ci.w, h: ci.h,
      label: "Pipeline: " + (pipe.branch || "?") + (pipe.lastBuild ? " — " + pipe.lastBuild : ""),
    });

    // 11. Potted pixel plants for warm studio charm
    drawPlant(p, 14, 112);
    drawPlant(p, 184, 112);
    drawPlant(p, 206, 112);
    drawPlant(p, 460, 112);
    drawPlant(p, 244, 230);
    drawPlant(p, 460, 228);
    drawPlant(p, 12, 132);
    drawPlant(p, 462, 132);

    // 12. Break Lounge Props (Coffee bar, water cooler, couch, sleeping studio cat, arcade!)
    // Espresso counter & coffee machine
    rect(16, 255, 34, 12, "#4a3728");
    rect(17, 256, 32, 4, "#634b38");
    rect(24, 250, 14, 9, "#334155"); // coffee maker body
    rect(26, 252, 10, 4, "#1e293b");
    rect(29, 255, 4, 3, "#e2e8f0"); // mug under spout
    rect(36, 251, 2, 2, "#ef4444"); // power LED

    // Water cooler
    rect(64, 254, 10, 14, "#cbd5e1");
    rect(65, 250, 8, 6, "#38bdf8aa");
    rect(66, 251, 3, 2, "#bae6fd");
    rect(66, 260, 2, 2, "#3b82f6");
    rect(70, 260, 2, 2, "#ef4444");

    // Cozy teal couch
    rect(94, 254, 54, 16, "#1e3a4c");
    rect(96, 256, 50, 11, "#255066");
    rect(94, 254, 5, 16, "#162d3b");
    rect(143, 254, 5, 16, "#162d3b");
    rect(112, 274, 20, 8, "#523d2d"); // coffee table
    rect(116, 276, 4, 3, "#f8fafc"); // tiny mug on table

    // Sleeping Studio Cat on a cozy round rug!
    rect(160, 264, 18, 12, "#3b2339");
    rect(162, 265, 14, 10, "#4c2c4a");
    rect(165, 268, 8, 5, "#fb923c"); // orange tabby curled up
    rect(164, 267, 2, 2, "#fb923c"); // ears
    rect(167, 267, 2, 2, "#fb923c");
    rect(166, 269, 4, 1, "#ea580c"); // stripes
    // Twitching pixel tail
    const tailWag = Math.sin(t * 2.4) > 0.4 ? 1 : 0;
    rect(173, 270 - tailWag, 3, 2, "#fb923c");
    if (Math.sin(t * 1.3) > 0.2) {
      text("z", 174, 262 - (t * 3 % 4), "#cbd5e1aa", 6 * p.sy, "center", false);
    }

    // Retro Pixel Arcade Cabinet
    rect(192, 250, 16, 18, "#312e81");
    outline(192, 250, 16, 18, "#6366f1");
    rect(194, 253, 12, 8, "#0f172a");
    // Animated arcade screen dots
    const ax = 196 + Math.floor((Math.sin(t * 4) * 0.5 + 0.5) * 6);
    rect(ax, 258, 3, 2, "#4ade80");
    rect(196 + (Math.floor(t * 3) % 7), 255, 2, 2, "#f43f5e");
    rect(194, 263, 12, 2, "#fbbf24");

    // 13. Draw all role desks + hot desks
    const activeDeskMap = new Map();
    for (const act of actors.values()) {
      if (act.active && !act.holdsEditor) {
        activeDeskMap.set(act.deskX + "," + act.deskY, act);
      }
    }

    for (const [roleId, d] of Object.entries(ROLE_DESKS)) {
      const occ = activeDeskMap.get(d.x + "," + d.y);
      drawDesk(p, d.x, d.y, d.dept, occ);
    }
    for (const hd of HOT_DESKS) {
      const occ = activeDeskMap.get(hd.x + "," + hd.y);
      drawDesk(p, hd.x, hd.y, "visitor", occ);
    }
  }

  function drawPlant(p, x, y) {
    const { rect } = p;
    const sway = Math.sin(animTime * 1.6 + x) > 0.5 ? 1 : 0;
    rect(x - 3, y + 2, 6, 5, "#92400e");
    rect(x - 4, y + 1, 8, 2, "#b45309");
    rect(x - 4 + sway, y - 4, 8, 5, "#15803d");
    rect(x - 2 + sway, y - 6, 5, 4, "#22c55e");
    rect(x - 1, y - 3, 2, 2, "#4ade80");
  }

  function drawDesk(p, cx, cy, dept, occupant) {
    const { rect, outline } = p;
    const t = animTime;
    const isStuck = occupant && occupant.stuck;
    const isWorking = occupant && !isStuck && (occupant.state === "working" || occupant.state === "reviewing");
    const isAlert = occupant && (isStuck || occupant.state === "blocked" || occupant.state === "failed");
    const isWait = occupant && occupant.state === "waiting";
    const isDone = occupant && occupant.state === "done";

    // High-contrast pulsing beacon around a stuck agent's desk so it is the
    // first thing the eye lands on (amber + white outline, readable without
    // relying on red-green colour distinction).
    if (isStuck) {
      const pulse = 0.5 + 0.5 * Math.sin(t * 5);
      rect(cx - 17, cy - 10, 34, 29, "rgba(251, 191, 36, " + (0.14 + 0.14 * pulse).toFixed(2) + ")");
      outline(cx - 17, cy - 10, 34, 29, pulse > 0.4 ? "#fbbf24" : "#ffffff");
    }

    // Desk shadow
    rect(cx - 15, cy + 7, 30, 3, "rgba(0,0,0,0.35)");
    // Desk surface
    const wood = dept === "executive" ? "#574131" : dept === "graphics" ? "#3b354a" : "#2b3547";
    const woodTop = dept === "executive" ? "#6e5440" : dept === "graphics" ? "#4c445e" : "#374359";
    rect(cx - 14, cy - 3, 28, 11, wood);
    rect(cx - 13, cy - 2, 26, 8, woodTop);

    // Dual monitors (Engineering/QA/Graphics) or wide executive monitor
    const screenColor = isStuck ? "#451a03" : isAlert ? "#7f1d1d" : isWait ? "#451a03" : isDone ? "#14532d" : isWorking ? "#0c2d48" : "#111827";
    const glowColor = isStuck ? "#fbbf24" : occupant ? (STATE_COLOR[occupant.state] || "#5eead4") : "#334155";

    if (dept === "engineering" || dept === "qa" || dept === "graphics") {
      // Dual monitors
      rect(cx - 11, cy - 8, 10, 7, "#0f172a");
      rect(cx + 1, cy - 8, 10, 7, "#0f172a");
      rect(cx - 10, cy - 7, 8, 5, screenColor);
      rect(cx + 2, cy - 7, 8, 5, screenColor);
      if (occupant) {
        // Animated scrolling code/art lines on monitor!
        const shift = Math.floor(t * 5 + cx) % 3;
        rect(cx - 9, cy - 6 + shift, 5, 1, glowColor);
        rect(cx - 9, cy - 4, 4, 1, "#94a3b8");
        rect(cx + 3, cy - 6, 6, 1, glowColor);
        rect(cx + 3, cy - 4 - (shift % 2), 4, 1, glowColor);
      }
    } else {
      // Single wide monitor or laptop
      rect(cx - 8, cy - 8, 16, 7, "#0f172a");
      rect(cx - 7, cy - 7, 14, 5, screenColor);
      if (occupant) {
        const w1 = 4 + (Math.floor(t * 4 + cx) % 7);
        rect(cx - 6, cy - 6, w1, 1, glowColor);
        rect(cx - 6, cy - 4, 9, 1, "#94a3b8");
      }
    }

    // Keyboard & tiny coffee mug on desk
    rect(cx - 5, cy + 2, 10, 2, "#1e293b");
    rect(cx + 9, cy + 1, 3, 3, dept === "graphics" ? "#f472b6" : "#e2e8f0");

    // Subtle glowing desk accent strip when active
    if (occupant) {
      rect(cx - 13, cy + 6, 26, 1, glowColor);
    }

    // Office chair behind/below desk
    rect(cx - 4, cy + 11, 8, 6, "#1f2937");
    outline(cx - 4, cy + 11, 8, 6, occupant ? "#475569" : "#273244");
  }

  // Draw a high-contrast pixel warning triangle (▲ with !) for stuck agents,
  // unmistakable even without red/green colour vision.
  function drawWarningTriangle(p, cx, topY) {
    const { rect, text } = p;
    // White outer halo rows (7px tall triangle)
    rect(cx - 1, topY - 1, 2, 1, "#ffffff");
    rect(cx - 2, topY, 4, 1, "#ffffff");
    rect(cx - 3, topY + 1, 6, 1, "#ffffff");
    rect(cx - 4, topY + 2, 8, 1, "#ffffff");
    rect(cx - 5, topY + 3, 10, 2, "#ffffff");
    rect(cx - 6, topY + 5, 12, 3, "#ffffff");
    // Bright amber fill inside
    rect(cx - 1, topY, 2, 1, "#fbbf24");
    rect(cx - 2, topY + 1, 4, 1, "#fbbf24");
    rect(cx - 3, topY + 2, 6, 1, "#fbbf24");
    rect(cx - 4, topY + 3, 8, 2, "#fbbf24");
    rect(cx - 5, topY + 5, 10, 2, "#fbbf24");
    // Dark crisp exclamation mark
    text("!", cx, topY + 4.4, "#0f172a", 6.2 * p.sy, "center", true);
  }

  // Draw one charming 12x18 pixel office person with full animation!
  function drawPerson(p, act, isSelected, isHovered, isCollabHighlight) {
    const { rect, text } = p;
    const t = animTime;
    const style = DEPT_STYLE[act.dept] || DEPT_STYLE.visitor;
    const stateCol = act.stuck ? "#fbbf24" : (STATE_COLOR[act.state] || "#94a3b8");

    const walkCycle = act.walking ? Math.sin(t * 14 + act.bobPhase) : 0;
    const typingCycle = (act.active && !act.stuck && !act.walking && (act.state === "working" || act.state === "reviewing"))
      ? Math.sin(t * 11 + act.bobPhase) : 0;
    const celebrateBounce = (act.state === "done" && !act.walking)
      ? Math.abs(Math.sin(t * 5 + act.bobPhase)) * 2.5 : 0;
    const idleBreath = (!act.active && !act.walking) ? (Math.sin(t * 2 + act.bobPhase) > 0.6 ? 0.5 : 0) : 0;

    // Finished agents (done/failed) gently fade out during the final third of
    // their 30-second window so leaving feels smooth and clear.
    const isLeaving = act.state === "done" || act.state === "failed";
    const remain = isLeaving ? finishedRemainingRatio(act) : 1;
    const leaveLift = isLeaving && remain < 0.35 ? (0.35 - remain) * 6 : 0;

    const x = Math.round(act.x);
    const y = Math.round(act.y - celebrateBounce + idleBreath - leaveLift);

    // Subtle dimness for idle standby folks and fading finished folks so active
    // and stuck workers unmistakably POP!
    p.ctx.save();
    if (!act.active && !isSelected && !isHovered) {
      p.ctx.globalAlpha = 0.72;
    } else if (isLeaving && remain < 0.35) {
      p.ctx.globalAlpha = Math.max(0.28, remain / 0.35);
    }

    // High-contrast pulsing spotlight under stuck agents' feet
    if (act.stuck) {
      const pulse = 1 + Math.sin(t * 6) * 0.8;
      rect(x - 10 - pulse, y + 2, 20 + pulse * 2, 7, "rgba(251, 191, 36, 0.32)");
      p.outline(x - 10, y + 2, 20, 7, "#fbbf24");
      p.outline(x - 9, y + 3, 18, 5, "#ffffff");
    } else if (isSelected || isHovered || isCollabHighlight) {
      const ringCol = isSelected ? "#5eead4" : isCollabHighlight ? "#e879f9" : "#fde047";
      const pulse = 1 + Math.sin(t * 6) * 0.5;
      rect(x - 8 - pulse, y + 3, 16 + pulse * 2, 5, ringCol + "33");
      p.outline(x - 8, y + 3, 16, 5, ringCol);
    }

    // Ground shadow
    rect(x - 5, y + 5, 10, 2, "rgba(0,0,0,0.45)");

    // Legs / feet (animated stride if walking)
    const legL = Math.round(walkCycle * 1.6);
    const legR = Math.round(-walkCycle * 1.6);
    rect(x - 3, y + 1 + legL, 2, 4, style.pants);
    rect(x + 1, y + 1 + legR, 2, 4, style.pants);

    // Torso / shirt
    rect(x - 4, y - 5, 8, 7, style.shirt);
    rect(x - 2, y - 5, 4, 2, style.trim); // collar / lanyard

    // Arms (typing fast, celebrating arms up, waving for help when stuck, coffee mug, or walking)
    if (act.state === "done" && !act.walking) {
      // Arms raised in celebration!
      rect(x - 6, y - 8, 2, 4, act.skin);
      rect(x + 4, y - 8, 2, 4, act.skin);
    } else if (act.stuck && !act.walking) {
      // Waving one arm for help!
      const wave = Math.sin(t * 9) > 0 ? -8 : -6;
      rect(x - 6, y - 4, 2, 4, style.shirt);
      rect(x + 4, y + wave, 2, 4, act.skin);
    } else if (typingCycle !== 0) {
      // Rapid alternating typing arms reaching forward
      const aL = typingCycle > 0 ? -5 : -4;
      const aR = typingCycle > 0 ? -4 : -5;
      rect(x - 6, y + aL, 2, 4, act.skin);
      rect(x + 4, y + aR, 2, 4, act.skin);
    } else {
      rect(x - 6, y - 4 + (act.walking ? legR : 0), 2, 4, style.shirt);
      rect(x + 4, y - 4 + (act.walking ? legL : 0), 2, 4, style.shirt);
      // Coffee mug when chilling in the lounge!
      if (!act.active && act.activity === "coffee") {
        rect(x + 5, y - 2, 3, 3, "#f8fafc");
      }
    }

    // Head
    rect(x - 4, y - 12, 8, 7, act.skin);

    // Eyes (blink occasionally!)
    const blinking = ((Math.floor(t * 2 + act.bobPhase * 3)) % 13) === 0;
    if (!blinking) {
      if (act.state === "failed") {
        // Startled X eyes
        rect(x - 3, y - 9, 2, 1, "#0f172a");
        rect(x + 1, y - 9, 2, 1, "#0f172a");
      } else {
        rect(x - 2, y - 9, 1, 2, "#0f172a");
        rect(x + 2, y - 9, 1, 2, "#0f172a");
      }
    }

    // Glasses accessory
    if (act.hasGlasses) {
      rect(x - 3, y - 9, 2, 2, "#38bdf866");
      rect(x + 1, y - 9, 2, 2, "#38bdf866");
      rect(x - 1, y - 9, 2, 1, "#94a3b8");
    }

    // Hair styles (5 distinct charming silhouettes)
    const hair = act.hair;
    rect(x - 4, y - 14, 8, 3, hair);
    if (act.hairStyle === 0) {
      // Spiky
      rect(x - 3, y - 15, 2, 1, hair);
      rect(x + 1, y - 15, 2, 1, hair);
    } else if (act.hairStyle === 1) {
      // Bob cut
      rect(x - 5, y - 13, 1, 5, hair);
      rect(x + 4, y - 13, 1, 5, hair);
    } else if (act.hairStyle === 2) {
      // Ponytail / bun
      rect(x - 2, y - 16, 4, 2, hair);
    } else if (act.hairStyle === 3) {
      // Side sweep
      rect(x - 5, y - 13, 2, 3, hair);
      rect(x + 3, y - 14, 2, 2, hair);
    } else {
      // Fluffy curly top
      rect(x - 5, y - 14, 10, 2, hair);
      rect(x - 3, y - 15, 6, 1, hair);
    }

    // Role / dept signature accessories
    if (act.hasHeadphones) {
      rect(x - 5, y - 11, 1, 3, "#22d3ee");
      rect(x + 4, y - 11, 1, 3, "#22d3ee");
      rect(x - 4, y - 15, 8, 1, "#22d3ee");
    }
    if (act.hasBeret) {
      rect(x - 5, y - 15, 9, 2, "#f472b6");
    }
    if (act.lead) {
      // Tiny golden lead star/crown above hair!
      rect(x - 2, y - 16, 4, 1, "#fbbf24");
      rect(x - 1, y - 17, 2, 1, "#fde047");
    }

    // Distinct shape + icon status badges (colorblind-safe):
    //   stuck  -> pulsing amber/white warning triangle ▲!
    //   done   -> green rounded badge with ✓
    //   failed -> crimson double-bordered square with ✕
    //   waiting -> amber badge with ?
    //   reviewing -> violet badge with Q
    if (act.active) {
      const iconY = y - 22 - Math.round(Math.sin(t * 4 + act.bobPhase) * 1);
      if (act.stuck) {
        drawWarningTriangle(p, x + 7, iconY - 1);
      } else if (act.state === "waiting") {
        rect(x + 5, iconY, 7, 7, "#f59e0b");
        text("?", x + 8.5, iconY + 3.8, "#0f172a", 6.5 * p.sy, "center", true);
      } else if (act.state === "failed") {
        rect(x + 4, iconY - 1, 9, 9, "#ffffff");
        rect(x + 5, iconY, 7, 7, "#dc2626");
        text("✕", x + 8.5, iconY + 3.8, "#ffffff", 6.2 * p.sy, "center", true);
      } else if (act.state === "done") {
        rect(x + 5, iconY, 7, 7, "#22c55e");
        text("✓", x + 8.5, iconY + 3.8, "#052e16", 6.5 * p.sy, "center", true);
      } else if (act.state === "reviewing") {
        rect(x + 5, iconY, 7, 7, "#c026d3");
        text("Q", x + 8.5, iconY + 3.8, "#ffffff", 5.8 * p.sy, "center", true);
      }
      // Subtle glowing status pip next to feet
      rect(x - 6, y + 3, 2, 2, stateCol);
    }

    p.ctx.restore();

    // Register clickable/hoverable hit box
    hitTargets.push({
      id: act.key,
      x: x - 11,
      y: y - 17,
      w: 22,
      h: 25,
      actor: act,
    });
  }

  // Draw animated collaboration links between teammates working on the SAME task!
  function drawCollaborationLinks(p) {
    const { ctx, sx, sy } = p;
    const t = animTime;
    for (const link of collabPulses) {
      const a = actors.get(link.from);
      const b = actors.get(link.to);
      if (!a || !b) continue;
      const x1 = a.x * sx;
      const y1 = (a.y - 6) * sy;
      const x2 = b.x * sx;
      const y2 = (b.y - 6) * sy;

      ctx.save();
      ctx.strokeStyle = "rgba(94, 234, 212, 0.35)";
      ctx.lineWidth = Math.max(1.5, 0.9 * sx);
      ctx.setLineDash([4 * sx, 4 * sx]);
      ctx.lineDashOffset = -t * 16 * sx;
      ctx.beginPath();
      ctx.moveTo(x1, y1);
      ctx.lineTo(x2, y2);
      ctx.stroke();
      ctx.setLineDash([]);

      // Tiny glowing pixel packet flying back and forth between collaborators!
      const prog = (Math.sin(t * 2.1 + hashStr(link.item)) * 0.5 + 0.5);
      const px = x1 + (x2 - x1) * prog;
      const py = y1 + (y2 - y1) * prog;
      ctx.fillStyle = "#5eead4";
      ctx.fillRect(px - 2 * sx, py - 2 * sy, 4 * sx, 4 * sy);
      ctx.fillStyle = "#ffffff";
      ctx.fillRect(px - 1 * sx, py - 1 * sy, 2 * sx, 2 * sy);
      ctx.restore();
    }
  }

  // Draw crisp, non-overlapping floating task tags directly above active workers
  // so you immediately know WHO is working on WHAT task at a glance!
  function drawTaskTags(p) {
    if (!showTaskTags) return;
    const { ctx, sx, sy } = p;

    const activeList = [];
    for (const act of actors.values()) {
      if (act.active) activeList.push(act);
    }
    if (!activeList.length) return;

    // Build compact measured tag rectangles in virtual coords and de-overlap cleanly.
    const headFontPx = Math.max(9, Math.round(5.0 * sy));
    const subFontPx = Math.max(8, Math.round(4.6 * sy));
    const headFont = "700 " + headFontPx + "px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
    const subFont = "500 " + subFontPx + "px -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif";

    // Each desk tag shows the worker's task/role on line 1, plus the running
    // model and last-activity age ("active 20s ago" or "activity unknown") on
    // line 2 so a glance separates busy workers from quiet ones. Stuck agents
    // keep "STUCK: <reason>" prominently on line 2 and show model/activity on
    // line 3.
    const boxes = activeList.map((act) => {
      const focus = selectedId === act.key || hoveredId === act.key;
      const prefix = act.stuck ? "▲ " : act.state === "done" ? "✓ " : act.state === "failed" ? "✕ " : "";
      const rawHead = act.item
        ? act.item + " · " + act.shortName
        : act.title
          ? act.shortName + ": " + act.title
          : act.shortName + " · " + act.state;
      const head = trunc(prefix + rawHead, act.item ? 22 : 24);
      // The second person at a shared desk, and whoever sits at the Unreal
      // editor station, get the tag under their feet: above them it would
      // cover the first person's tag or the editor screen.
      const below = act.deskSlot > 0 || act.holdsEditor;
      const deskModel = act.modelMismatch
        ? "asked for " + shortModelName(act.dispatchedModel) + ", running " + shortModelName(act.actualModel)
        : shortModelName(act.actualModel || act.dispatchedModel);
      const actInfo = activityInfo(act);
      const metaLine = [deskModel, actInfo.show ? actInfo.text : ""].filter(Boolean).join(" · ");

      let sub = "";
      let sub2 = "";
      if (act.stuck && act.stuckReason) {
        sub = trunc("STUCK: " + act.stuckReason, 30);
        if (!below && metaLine) sub2 = trunc(metaLine, 34);
      } else if (!below) {
        if (focus && act.title) {
          sub = trunc(act.title, 30);
          if (metaLine) sub2 = trunc(metaLine, 34);
        } else if (metaLine) {
          sub = trunc(metaLine, 34);
        }
      } else if (metaLine) {
        sub = trunc(metaLine, 30);
      }

      ctx.font = headFont;
      const hw = ctx.measureText ? ctx.measureText(head).width / sx : head.length * 3.1;
      ctx.font = subFont;
      const sw = sub ? (ctx.measureText ? ctx.measureText(sub).width / sx : sub.length * 2.7) : 0;
      const sw2 = sub2 ? (ctx.measureText ? ctx.measureText(sub2).width / sx : sub2.length * 2.7) : 0;
      const bw = Math.min(126, Math.max(24, Math.max(hw, sw, sw2) + 9));
      const bh = sub2 ? 22.5 : sub ? 16.5 : 9.5;
      let bx = Math.max(8, Math.min(VW - bw - 8, act.x - bw / 2));
      let by = below ? Math.min(VH - bh - 4, act.y + 7) : Math.max(4, act.y - 22 - bh);
      // Keep clear of the CI/PR monitor on the right wall.
      if (bx + bw > STATIONS.ciWall.x - 4 && by + bh > STATIONS.ciWall.y - 4 && by < STATIONS.ciWall.y + STATIONS.ciWall.h + 4) {
        bx = STATIONS.ciWall.x - bw - 5;
      }
      return { act, head, sub, sub2, actKnown: actInfo.known, bx, by, bw, bh, below };
    });

    // Sort top-to-bottom and run 14 gentle relaxation passes so zero tags ever overlap!
    boxes.sort((a, b) => a.by - b.by || a.bx - b.bx);
    for (let pass = 0; pass < 14; pass++) {
      for (let i = 0; i < boxes.length; i++) {
        for (let j = i + 1; j < boxes.length; j++) {
          const A = boxes[i];
          const B = boxes[j];
          const ox = Math.min(A.bx + A.bw, B.bx + B.bw) - Math.max(A.bx, B.bx);
          const oy = Math.min(A.by + A.bh, B.by + B.bh) - Math.max(A.by, B.by);
          if (ox > -2.5 && oy > -2.5) {
            if (oy <= ox * 0.55) {
              // Tags part upward only (downward for a tag that hangs under
              // its person): a tag pushed the other way lands on somebody.
              const push = oy + 3;
              if (B.below) B.by = Math.min(VH - B.bh - 4, B.by + push);
              else A.by = Math.max(4, A.by - push);
            } else {
              const push = (ox + 3.5) / 2;
              if (A.bx <= B.bx) {
                A.bx = Math.max(6, A.bx - push);
                B.bx = Math.min(VW - B.bw - 6, B.bx + push);
              } else {
                B.bx = Math.max(6, B.bx - push);
                A.bx = Math.min(VW - A.bw - 6, A.bx + push);
              }
            }
          }
        }
      }
      // Keep tags clear of the compute rack (left), Cloud console (lower-left) and CI/PR wall (right).
      for (const box of boxes) {
        if (box.bx < STATIONS.compute.x + STATIONS.compute.w + 3 && box.by + box.bh > STATIONS.compute.y && box.by < STATIONS.compute.y + STATIONS.compute.h) {
          box.bx = STATIONS.compute.x + STATIONS.compute.w + 4;
        }
        if (box.bx < STATIONS.cloud.x + STATIONS.cloud.w + 3 && box.by + box.bh > STATIONS.cloud.y && box.by < STATIONS.cloud.y + STATIONS.cloud.h) {
          box.bx = STATIONS.cloud.x + STATIONS.cloud.w + 4;
        }
        if (box.bx + box.bw > STATIONS.ciWall.x - 3 && box.by + box.bh > STATIONS.ciWall.y - 2 && box.by < STATIONS.ciWall.y + STATIONS.ciWall.h + 2) {
          box.bx = STATIONS.ciWall.x - box.bw - 4;
        }
      }
    }

    for (const box of boxes) {
      const { act, head, sub, sub2, actKnown, bx, by, bw, bh, below } = box;
      const col = act.stuck ? "#fbbf24" : (STATE_COLOR[act.state] || "#5eead4");
      const isSel = selectedId === act.key || hoveredId === act.key;
      const isLeaving = act.state === "done" || act.state === "failed";
      const remain = isLeaving ? finishedRemainingRatio(act) : 1;

      // Thin leader line connecting the tag to the character's head
      ctx.save();
      if (isLeaving && remain < 0.35) {
        ctx.globalAlpha = Math.max(0.35, remain / 0.35);
      }
      ctx.strokeStyle = isSel ? "#5eead4" : act.stuck ? "#fbbf24" : col + "99";
      ctx.lineWidth = Math.max(1, (act.stuck ? 1.1 : 0.7) * sx);
      ctx.beginPath();
      if (below) {
        ctx.moveTo((bx + bw / 2) * sx, by * sy);
        ctx.lineTo(act.x * sx, (act.y + 6) * sy);
      } else {
        ctx.moveTo((bx + bw / 2) * sx, (by + bh) * sy);
        ctx.lineTo(act.x * sx, (act.y - 16) * sy);
      }
      ctx.stroke();

      // Tag pill background
      const rx = bx * sx;
      const ry = by * sy;
      const rw = bw * sx;
      const rh = bh * sy;
      ctx.fillStyle = act.stuck
        ? "rgba(38, 22, 10, 0.96)"
        : isSel
          ? "rgba(18, 28, 40, 0.97)"
          : "rgba(13, 18, 26, 0.92)";
      ctx.fillRect(rx, ry, rw, rh);

      // Left state color bar + crisp border
      ctx.fillStyle = col;
      ctx.fillRect(rx, ry, Math.max(2, (act.stuck ? 3.0 : 2.2) * sx), rh);
      ctx.strokeStyle = isSel ? "#5eead4" : act.stuck ? "#fbbf24" : col + "88";
      ctx.lineWidth = Math.max(1, (isSel || act.stuck ? 1.3 : 0.7) * sx);
      ctx.strokeRect(rx + 0.5, ry + 0.5, rw - 1, rh - 1);

      // Top line: Task ID · Role (bold crisp mono)
      ctx.fillStyle = act.stuck ? "#fef3c7" : "#f1f5f9";
      ctx.font = headFont;
      ctx.textAlign = "left";
      ctx.textBaseline = "middle";
      ctx.fillText(head, (bx + 4.2) * sx, (by + (sub ? 5.3 : bh / 2 + 0.3)) * sy);

      // Second line (stuck reason, focused title, or model + activity)
      if (sub) {
        ctx.fillStyle = act.stuck ? "#fbbf24" : act.modelMismatch && !sub2 ? "#fde68a" : (actKnown || sub2 ? col : "#94a3b8");
        ctx.font = subFont;
        ctx.fillText(sub, (bx + 4.2) * sx, (by + 11.8) * sy);
      }
      // Optional third line (model + activity under stuck reason or focused title)
      if (sub2) {
        ctx.fillStyle = act.modelMismatch ? "#fde68a" : "#94a3b8";
        ctx.font = subFont;
        ctx.fillText(sub2, (bx + 4.2) * sx, (by + 17.8) * sy);
      }
      ctx.restore();

      // Clicking the floating task tag also selects the person!
      hitTargets.push({ id: act.key, x: bx, y: by, w: bw, h: bh, actor: act });
    }
  }

  function drawParticles(p) {
    const { ctx, sx, sy } = p;
    for (const pt of particles) {
      const alpha = Math.max(0, Math.min(1, pt.life / pt.maxLife));
      ctx.save();
      ctx.globalAlpha = pt.kind === "steam" || pt.kind === "smoke" ? alpha * 0.55 : alpha * 0.9;
      ctx.fillStyle = pt.color;
      const sz = pt.kind === "smoke" ? 2.5 : 1.6;
      ctx.fillRect(pt.x * sx, pt.y * sy, Math.max(1.5, sz * sx), Math.max(1.5, sz * sy));
      ctx.restore();
    }
  }

  function drawFrame() {
    if (!canvasEl || !canvasEl.getContext) return;
    const ctx = canvasEl.getContext("2d");
    if (!ctx) return;

    // Fit backing store to CSS size * devicePixelRatio for razor-sharp visuals.
    const rect = canvasEl.getBoundingClientRect ? canvasEl.getBoundingClientRect() : { width: 960, height: 584 };
    const cssW = Math.max(320, Math.round(rect.width || 960));
    const cssH = Math.max(200, Math.round(rect.height || 584));
    const dpr = (typeof window !== "undefined" && window.devicePixelRatio) ? Math.min(2, window.devicePixelRatio) : 1;
    const wantW = Math.round(cssW * dpr);
    const wantH = Math.round(cssH * dpr);
    if (canvasEl.width !== wantW || canvasEl.height !== wantH) {
      canvasEl.width = wantW;
      canvasEl.height = wantH;
    }

    ctx.imageSmoothingEnabled = false;
    const sx = canvasEl.width / VW;
    const sy = canvasEl.height / VH;
    const p = makePainter(ctx, sx, sy);

    hitTargets = [];
    const state = effectiveSnapshot() || {};

    drawStudio(p, state);
    drawCollaborationLinks(p);

    // Determine if hovering/selecting highlights teammates sharing the same item.
    const focusActor = actors.get(hoveredId) || actors.get(selectedId);
    const focusItem = focusActor && focusActor.item ? focusActor.item : "";

    // Depth-sort people by y coordinate so foreground characters cleanly overlap background ones.
    const sorted = Array.from(actors.values()).sort((a, b) => a.y - b.y);
    for (const act of sorted) {
      const isSel = selectedId === act.key;
      const isHov = hoveredId === act.key;
      const isCollab = !!(focusItem && act.active && act.item === focusItem && act.key !== (focusActor && focusActor.key));
      drawPerson(p, act, isSel, isHov, isCollab);
    }

    drawParticles(p);
    drawTaskTags(p);

    // Small demo banner watermark inside canvas when previewing busy office
    // (skipped when the floating full-screen HUD already carries the DEMO badge).
    if (demoMode && !(fullScreen && !showTopBar)) {
      ctx.save();
      ctx.fillStyle = "rgba(251, 191, 36, 0.92)";
      ctx.fillRect(VW * sx - 118 * sx, 5 * sy, 110 * sx, 13 * sy);
      ctx.fillStyle = "#0f172a";
      ctx.font = "700 " + Math.max(9, Math.round(5.8 * sy)) + "px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("BUSY STUDIO PREVIEW", VW * sx - 63 * sx, 11.5 * sy);
      ctx.restore();
    }
  }

  // ---- Animation loop lifecycle ---------------------------------------------

  function ensureLoop() {
    if (typeof requestAnimationFrame !== "function") return;
    if (rafId) return;
    lastFrameTs = 0;
    function tick(ts) {
      if (!canvasEl || (typeof document !== "undefined" && document.contains && !document.contains(canvasEl))) {
        rafId = 0;
        syncBodyFullScreen();
        return;
      }
      const dt = lastFrameTs ? Math.min(0.08, Math.max(0.001, (ts - lastFrameTs) / 1000)) : 0.016;
      lastFrameTs = ts;
      try {
        stepSim(dt);
        drawFrame();
      } catch (err) {
        // A frame that throws must not freeze the office for good: the loop
        // is marked stopped, and the next render (at most 5 s away) starts it
        // again.
        rafId = 0;
        if (typeof console !== "undefined" && console.error) console.error("office: frame failed", err);
        return;
      }
      rafId = requestAnimationFrame(tick);
    }
    rafId = requestAnimationFrame(tick);
  }

  // ---- Mouse picking & hover tooltip ----------------------------------------

  function hitTest(ev) {
    if (!canvasEl || !canvasEl.getBoundingClientRect) return null;
    const r = canvasEl.getBoundingClientRect();
    if (!r.width || !r.height) return null;
    const vx = ((ev.clientX - r.left) / r.width) * VW;
    const vy = ((ev.clientY - r.top) / r.height) * VH;
    hoverPos = { x: ev.clientX - r.left, y: ev.clientY - r.top };
    // Check in reverse draw order so floating tags and foreground folks win.
    for (let i = hitTargets.length - 1; i >= 0; i--) {
      const t = hitTargets[i];
      if (vx >= t.x && vx <= t.x + t.w && vy >= t.y && vy <= t.y + t.h) {
        return t;
      }
    }
    return null;
  }

  function updateTooltip(target) {
    if (!tooltipEl) return;
    if (!target) {
      tooltipEl.className = "office-tooltip hidden";
      tooltipEl.replaceChildren();
      return;
    }
    const kids = [];
    if (target.actor) {
      const a = target.actor;
      const actInfo = activityInfo(a);
      kids.push(
        h("div", { class: "office-tt-head" },
          h("span", { class: "badge " + statusClass(a.state) }, a.state),
          a.stuck ? h("span", { class: "badge office-stuck-badge" }, "▲ STUCK") : null,
          h("strong", {}, a.roleName),
          a.item ? h("span", { class: "mono office-tt-item" }, a.item) : null
        )
      );
      if (a.stuck && a.stuckReason) {
        kids.push(h("div", { class: "office-tt-stuck" }, "▲ " + a.stuckReason));
      }
      if (a.model || actInfo.show) {
        kids.push(
          h("div", { class: "office-tt-meta" },
            a.model ? h("span", { class: a.modelMismatch ? "mono office-model-mismatch" : "mono dim" }, a.model) : null,
            actInfo.show ? h("span", { class: actInfo.known ? "mono office-activity" : "office-activity-unknown" }, actInfo.text) : null
          )
        );
      }
      if (a.title) kids.push(h("div", { class: "office-tt-body" }, a.title));
      else if (a.duty) kids.push(h("div", { class: "office-tt-body dim" }, a.duty));
      if (a.lastOutput) kids.push(h("div", { class: "mono office-tt-out dim" }, trunc(a.lastOutput, 80)));
    } else if (target.cloud) {
      const c = target.cloud;
      kids.push(
        h("div", { class: "office-tt-head" },
          h("span", { class: "badge " + (c.totalActive > 0 ? "s-working" : "s-idle") }, c.totalActive + " active"),
          h("strong", {}, "Cloud Agents")
        )
      );
      for (const p of c.providers) {
        kids.push(
          h("div", { class: "office-tt-body mono" },
            p.label + ": " + p.active + " active" + (p.waiting > 0 ? " (" + p.waiting + " waiting)" : "")
          )
        );
      }
      kids.push(h("div", { class: "office-tt-out dim" }, "Click to inspect providers and running agents"));
    } else {
      kids.push(h("div", { class: "office-tt-body" }, target.label || ""));
    }
    tooltipEl.replaceChildren(...kids);
    tooltipEl.className = "office-tooltip";
    // Keep tooltip nicely inside the stage bounds.
    const stageRect = stageEl && stageEl.getBoundingClientRect ? stageEl.getBoundingClientRect() : { width: 900, height: 550 };
    const maxW = Math.max(200, (stageRect.width || 900) - 275);
    const maxH = Math.max(120, (stageRect.height || 550) - 110);
    // hoverPos is measured from the canvas, but the tooltip is placed in the
    // wrapper, which centres the canvas: add the gap between the two.
    let offX = 0;
    let offY = 0;
    const wrapEl = tooltipEl.parentNode;
    if (canvasEl && canvasEl.getBoundingClientRect && wrapEl && wrapEl.getBoundingClientRect) {
      const cr = canvasEl.getBoundingClientRect();
      const wr = wrapEl.getBoundingClientRect();
      offX = (cr.left - wr.left) || 0;
      offY = (cr.top - wr.top) || 0;
    }
    const hx = hoverPos.x + offX;
    const hy = hoverPos.y + offY;
    const left = hx + 14 > maxW ? Math.max(8, hx - 255) : Math.max(8, hx + 14);
    const top = hy - 12 > maxH ? Math.max(8, hy - 88) : Math.max(8, hy - 12);
    tooltipEl.setAttribute("style", "left:" + Math.round(left) + "px;top:" + Math.round(top) + "px");
  }

  function ensureCanvasStage() {
    if (stageEl) return stageEl;

    canvasEl = h("canvas", {
      class: "office-canvas",
      width: VW * 2,
      height: VH * 2,
      "aria-label": "Animated pixel-art studio floorplan showing agents and their current tasks",
    });

    tooltipEl = h("div", { class: "office-tooltip hidden" });
    fsStuckEl = h("div", { class: "office-fs-stuck hidden", "aria-live": "polite" });
    fsHudEl = h("div", { class: "office-fs-hud" });
    fsHotzoneEl = h("div", { class: "office-fs-hotzone hidden", role: "toolbar", "aria-label": "Full screen controls" }, fsHudEl);

    canvasEl.addEventListener("mousemove", (ev) => {
      const hit = hitTest(ev);
      hoveredId = hit ? hit.id : null;
      canvasEl.style && (canvasEl.style.cursor = hit ? "pointer" : "default");
      updateTooltip(hit);
    });

    canvasEl.addEventListener("mouseleave", () => {
      hoveredId = null;
      updateTooltip(null);
    });

    canvasEl.addEventListener("click", (ev) => {
      const hit = hitTest(ev);
      if (hit) {
        selectedId = hit.id;
        MC.render();
      }
    });

    legendEl = h(
      "div",
      { class: "office-legend" },
      h("span", { class: "office-leg-item" }, h("span", { class: "office-dot s-working" }), "working"),
      h("span", { class: "office-leg-item" }, h("span", { class: "office-dot s-reviewing" }), "reviewing"),
      h("span", { class: "office-leg-item" }, h("span", { class: "office-dot s-waiting" }), "waiting"),
      h("span", { class: "office-leg-item office-leg-stuck" }, "▲ stuck or blocked (stays)"),
      h("span", { class: "office-leg-item" }, h("span", { class: "office-dot s-done" }), "✓ done (30s)"),
      h("span", { class: "office-leg-item" }, h("span", { class: "office-dot s-failed" }), "✕ failed (30s)"),
      h("span", { class: "dim office-leg-hint" }, "Click any person or station to inspect · Dashed beams link teammates on the same task")
    );

    stageEl = h("div", { class: "office-stage card" },
      h("div", { class: "office-canvas-wrap" }, canvasEl, tooltipEl, fsStuckEl, fsHotzoneEl),
      legendEl
    );

    return stageEl;
  }

  function updateStageChrome(workingCount, waitingCount, stuckActors) {
    const stuckCount = stuckActors.length;
    if (legendEl) {
      legendEl.className = fullScreen && !showTopBar ? "office-legend hidden" : "office-legend";
    }
    if (fsStuckEl) {
      const first = fullScreen && !showSidebar ? stuckActors[0] : null; // the longest stuck
      // Without the minutes, which would make it new every minute.
      const reason = first ? String(first.stuckReason || "").replace(/^silent for .*/, "silent") : "";
      const line = first
        ? stuckCount + " stuck: " + first.roleName + (reason ? " (" + reason + ")" : "") +
          (stuckCount > 1 ? " +" + (stuckCount - 1) + " more" : "")
        : "";
      // Rebuilt only when it says something new: a screen reader reads out
      // every change of this region.
      const shown = first ? first.key + "|" + line : "";
      if (shown === fsStuckShown) {
        // nothing new
      } else if (first) {
        fsStuckEl.className = "office-fs-stuck";
        fsStuckEl.replaceChildren(
          h("span", { class: "office-fs-stuck-icon", "aria-hidden": "true" }, "▲"),
          h("span", { class: "office-fs-stuck-text" }, line),
          h(
            "button",
            {
              type: "button",
              class: "btn-quiet office-fs-btn",
              "data-focus": "fs-inspect",
              onclick: () => {
                selectedId = first.key;
                showSidebar = true;
                MC.render();
              },
            },
            "Inspect"
          )
        );
      } else {
        fsStuckEl.className = "office-fs-stuck hidden";
        fsStuckEl.replaceChildren();
      }
      fsStuckShown = shown;
    }
    if (!fsHudEl || !fsHotzoneEl) return;
    if (!fullScreen || showTopBar) {
      fsHotzoneEl.className = "office-fs-hotzone hidden";
      fsHudEl.replaceChildren();
      return;
    }
    const dotClass =
      stuckCount > 0 ? "s-blocked" :
      waitingCount > 0 ? "s-waiting" :
      workingCount > 0 ? "s-working" : "s-idle";
    const statusLabel = workingCount > 0 ? (workingCount + " working") : "quiet";

    fsHotzoneEl.className = "office-fs-hotzone";
    fsHudEl.className = "office-fs-hud";
    const hudItems = [
      demoMode ? h("span", { class: "badge s-waiting" }, "DEMO") : null,
      h(
        "span",
        { class: "office-fs-stat" },
        h("span", { class: "office-dot " + dotClass }),
        statusLabel
      ),
      waitingCount > 0
        ? h("span", { class: "office-fs-stat lvl-warn" }, waitingCount + " wait")
        : null,
      stuckCount > 0
        ? h("span", { class: "office-fs-stat lvl-warn" }, "▲ " + stuckCount + " help")
        : null,
      h(
        "button",
        {
          type: "button",
          class: "btn-quiet office-fs-btn",
          title: "Show detailed top bar & controls",
          "data-focus": "topbar",
          onclick: () => {
            showTopBar = true;
            MC.render();
          },
        },
        "Top bar"
      ),
      h(
        "button",
        {
          type: "button",
          class: showSidebar ? "btn-quiet office-fs-btn office-btn-on" : "btn-quiet office-fs-btn",
          "data-focus": "sidebar",
          title: showSidebar ? "Hide sidebar" : "Show sidebar",
          onclick: () => {
            showSidebar = !showSidebar;
            MC.render();
          },
        },
        "Sidebar"
      ),
      canBrowserFullScreen()
        ? h(
            "button",
            {
              type: "button",
              class: isBrowserFullScreen() ? "btn-quiet office-fs-btn office-btn-on" : "btn-quiet office-fs-btn",
              "data-focus": "browser-fs",
              title: isBrowserFullScreen() ? "Exit browser full screen" : "Expand to browser full screen",
              onclick: toggleBrowserFullScreen,
            },
            isBrowserFullScreen() ? "Exit OS" : "OS full"
          )
        : null,
      h(
        "button",
        {
          type: "button",
          class: "btn-quiet office-fs-btn office-btn-exit",
          "data-focus": "fullscreen",
          title: "Exit full screen (Esc)",
          onclick: () => exitFullScreen(),
        },
        "Exit"
      ),
    ].filter(Boolean);
    fsHudEl.replaceChildren(...hudItems);
  }

  // ---- Side Rail: Needs Help, Active Tasks, Inspector, Recent Chat ----------

  function renderNeedsHelp(stuckActors) {
    const count = stuckActors.length;
    const head = h(
      "div",
      { class: "office-panel-head-row" },
      h("span", { class: "office-panel-head" }, "Needs help"),
      h(
        "span",
        { class: count > 0 ? "badge office-stuck-badge" : "badge s-idle" },
        count > 0 ? "▲ " + count : "0"
      )
    );
    if (!count) {
      return h(
        "div",
        { class: "card office-needs-help" },
        head,
        h("p", { class: "office-help-quiet dim" }, "Nobody is stuck.")
      );
    }

    return h(
      "div",
      { class: "card office-needs-help has-stuck" },
      head,
      h(
        "div",
        { class: "office-task-list" },
        ...stuckActors.map((a) => {
          const isSel = selectedId === a.key;
          const durStr = age(a.stuckSince || a.updated || a.started);
          const taskText = [a.item, a.title].filter(Boolean).join(" — ") || a.duty || "No task title";
          const actInfo = activityInfo(a);
          return h(
            "button",
            {
              type: "button",
              class: isSel ? "office-task-row office-stuck-row selected" : "office-task-row office-stuck-row",
              "data-focus": "help:" + a.key,
              onclick: () => {
                selectedId = a.key;
                MC.render();
              },
            },
            h(
              "div",
              { class: "office-task-top" },
              h("span", { class: "badge office-stuck-badge" }, "▲ " + (a.stuckReason || "stuck")),
              durStr !== "never" ? h("span", { class: "mono dim office-stuck-dur" }, durStr) : null
            ),
            h(
              "div",
              { class: "office-stuck-who" },
              h("strong", {}, a.roleName),
              a.id && a.id !== a.roleName ? h("span", { class: "mono dim" }, " · " + a.id) : null
            ),
            h("div", { class: "office-task-title" }, taskText),
            a.model || actInfo.show
              ? h(
                  "div",
                  { class: "office-task-meta" },
                  a.model
                    ? h("span", { class: a.modelMismatch ? "mono office-task-model office-model-mismatch" : "mono office-task-model dim" }, a.model)
                    : null,
                  actInfo.show
                    ? h("span", { class: actInfo.known ? "mono office-activity" : "office-activity-unknown" }, actInfo.text)
                    : null
                )
              : null
          );
        })
      )
    );
  }

  function renderActiveList(activeActors) {
    if (!activeActors.length) {
      return h(
        "div",
        { class: "office-empty-box" },
        h("p", { class: "empty" }, "The studio is quiet — no active agents right now."),
        h("p", { class: "dim office-empty-tip" }, "When workers start, they will walk to their desks with live task tags. Try “Preview busy office” above to see the full studio in action!")
      );
    }

    // Sort: stuck first, then failed, waiting, working, reviewing, done.
    const order = { failed: 1, blocked: 2, waiting: 3, working: 4, reviewing: 5, done: 6 };
    const sorted = activeActors.slice().sort((a, b) => {
      const oa = a.stuck ? 0 : (order[a.state] !== undefined ? order[a.state] : 9);
      const ob = b.stuck ? 0 : (order[b.state] !== undefined ? order[b.state] : 9);
      if (oa !== ob) return oa - ob;
      return String(a.item || a.roleName).localeCompare(String(b.item || b.roleName));
    });

    return h(
      "div",
      { class: "office-task-list" },
      ...sorted.map((a) => {
        const isSel = selectedId === a.key;
        const isDone = a.state === "done";
        const isFailed = a.state === "failed";
        const badgeLabel = isDone ? "✓ done" : isFailed ? "✕ failed" : a.state;
        const rowClass = [
          "office-task-row",
          isSel ? "selected" : "",
          a.stuck ? "office-stuck-row" : "",
          isDone || isFailed ? "office-leaving-row" : "",
        ].filter(Boolean).join(" ");
        const actInfo = activityInfo(a);
        return h(
          "button",
          {
            type: "button",
            class: rowClass,
            "data-focus": "floor:" + a.key,
            onclick: () => {
              selectedId = a.key;
              MC.render();
            },
          },
          h(
            "div",
            { class: "office-task-top" },
            h("span", { class: "badge " + statusClass(a.state) }, badgeLabel),
            a.stuck ? h("span", { class: "badge office-stuck-badge" }, "▲ " + (a.stuckReason || "stuck")) : null,
            a.item ? h("span", { class: "mono office-task-id" }, a.item) : null,
            h("span", { class: "office-task-role" }, a.shortName),
            a.holdsEditor ? h("span", { class: "badge s-waiting", title: "Holds the " + currentThemeSpec(MC.state()).workstation.defaultLabel + " lock" }, currentThemeSpec(MC.state()).workstation.tag) : null
          ),
          h("div", { class: "office-task-title" }, a.title || a.duty || a.id || "Working"),
          a.model || actInfo.show
            ? h(
                "div",
                { class: "office-task-meta" },
                a.model
                  ? h("span", { class: a.modelMismatch ? "mono office-task-model office-model-mismatch" : "mono office-task-model dim" }, a.model)
                  : null,
                actInfo.show
                  ? h("span", { class: actInfo.known ? "mono office-activity" : "office-activity-unknown" }, actInfo.text)
                  : null
              )
            : null
        );
      })
    );
  }

  // teammateNames lists the roles of the teammates, each once: two agents in
  // one role read "PR Reviewers ×2".
  function teammateNames(list) {
    const counts = new Map();
    for (const t of list) counts.set(t.roleName, (counts.get(t.roleName) || 0) + 1);
    return Array.from(counts.entries()).map(([name, n]) => (n > 1 ? name + " ×" + n : name)).join(", ");
  }

  // tickerText is the line the ticker shows for an event. An agent's state
  // change carries no text of its own, so one is made from who and what.
  function tickerText(ev) {
    if (ev.text) return ev.text;
    const ag = ev.agent || {};
    const who = ag.role || ag.id || "";
    if (who && ev.state) return who + " is " + ev.state + (ag.title ? ": " + ag.title : "");
    if (who) return who + (ag.title ? ": " + ag.title : " — " + (ev.type || "event"));
    return ev.type || "";
  }

  function renderInspector(state, activeActors) {
    // Handle special station selections first.
    if (selectedId === "station:workstation") {
      const lock = state.editorLock;
      const edLabel = editorHostLabel(state);
      return h(
        "div",
        { class: "card office-inspector" },
        h("div", { class: "office-panel-head" }, edLabel),
        lock
          ? [
              h("div", { class: "office-insp-row" }, h("span", { class: "badge s-waiting" }, "LOCKED"), h("span", { class: "mono" }, lock.agentId || "?"), h("span", { class: "dim" }, "for " + age(lock.since))),
              lock.text ? h("div", { class: "card-note" }, lock.text) : null,
            ]
          : h("p", { class: "dim card-meta" }, "The " + edLabel + " is currently free."),
        h("div", { class: "office-jump-links" }, h("a", { href: "#org", class: "btn-quiet" }, "Open Org chart"))
      );
    }
    if (selectedId === "station:compute") {
      const rack = state.compute || {};
      const comp = computeLabel(state);
      return h(
        "div",
        { class: "card office-inspector" },
        h("div", { class: "office-panel-head" }, comp + " Worker Rack"),
        h("div", { class: "card-meta" }, MC.computeStatusNote(state) || "Mode " + (rack.mode || "unknown") + " · " + (rack.model || "no model")),
        h("div", { class: "card-note mono" }, "Slots in use: " + MC.computeSlots(rack)),
        h("div", { class: "office-jump-links" }, h("a", { href: "#compute", class: "btn-quiet" }, "Open " + comp + " tab"))
      );
    }
    if (selectedId === "station:cloud") {
      const cloud = summarizeCloud(state);
      const liveCloudAgents = [];
      for (const p of cloud.providers) {
        for (const item of p.agents) {
          liveCloudAgents.push({ provider: p, agent: item.agent, state: item.state });
        }
      }
      return h(
        "div",
        { class: "card office-inspector" },
        h(
          "div",
          { class: "office-insp-head" },
          h("span", { class: "office-panel-head" }, "Cloud Agents"),
          h("span", { class: "badge " + (cloud.totalActive > 0 ? "s-working" : "s-idle") }, cloud.totalActive + " active")
        ),
        h(
          "div",
          { class: "office-cloud-list" },
          ...cloud.providers.map((p) =>
            h(
              "div",
              { class: "office-cloud-row" },
              h("span", { class: "office-cloud-dot", style: "background:" + p.color }),
              h("span", { class: "office-cloud-name" }, p.label),
              h(
                "span",
                { class: "mono office-cloud-count" },
                p.active + " active" + (p.waiting > 0 ? " · " + p.waiting + " wait" : "")
              ),
              p.sessions > 0
                ? h("span", { class: "dim office-cloud-sess" }, p.sessions + " sess")
                : null
            )
          )
        ),
        liveCloudAgents.length
          ? h(
              "div",
              { class: "office-cloud-agents" },
              ...liveCloudAgents.map(({ provider, agent, state: st }) =>
                h(
                  "button",
                  {
                    type: "button",
                    class: "office-task-row",
                    "data-focus": "cloud:" + agent.id,
                    onclick: () => {
                      selectedId = "agent:" + agent.id;
                      MC.render();
                    },
                  },
                  h(
                    "div",
                    { class: "office-task-top" },
                    h("span", { class: "badge " + statusClass(st) }, st),
                    h("span", { class: "office-task-role" }, provider.label),
                    agent.item ? h("span", { class: "mono office-task-id" }, agent.item) : null
                  ),
                  h("div", { class: "office-task-title mono" }, formatAgentModel(agent, agent.id))
                )
              )
            )
          : h("p", { class: "dim card-meta" }, "No cloud agents active right now."),
        h("div", { class: "office-jump-links" }, h("a", { href: "#compute", class: "btn-quiet" }, "Open " + computeLabel(MC.state()) + " & Cloud tab"))
      );
    }
    if (selectedId === "station:ciWall") {
      const pipe = state.pipeline || {};
      return h(
        "div",
        { class: "card office-inspector" },
        h("div", { class: "office-panel-head" }, "CI & Pipeline Monitor"),
        h("div", { class: "card-meta mono" }, (pipe.branch || "no branch") + (pipe.head ? " @ " + pipe.head : "")),
        pipe.lastBuild ? h("div", { class: "card-note" }, pipe.lastBuild) : h("p", { class: "empty" }, "No build recorded yet."),
        h("div", { class: "office-jump-links" }, h("a", { href: "#pipeline", class: "btn-quiet" }, "Open Pipeline tab"))
      );
    }
    if (selectedId === "station:progress") {
      const tr = state.tracker || {};
      const pct = percent(tr.done || 0, tr.total || 0);
      return h(
        "div",
        { class: "card office-inspector" },
        h("div", { class: "office-panel-head" }, "Studio Progress Board"),
        h("div", { class: "card-note" }, (tr.done || 0) + " of " + (tr.total || 0) + " tracker items complete (" + pct + "%)"),
        h("div", { class: "bar" }, h("div", { class: "bar-fill", style: "width:" + pct + "%" })),
        h("div", { class: "office-jump-links" },
          h("a", { href: "#plan", class: "btn-quiet" }, "Open Plan progress"),
          h("a", { href: "#board", class: "btn-quiet" }, "Open Board")
        )
      );
    }

    // Default to the selected person, or first active agent, or studio overview.
    const act = (selectedId && actors.get(selectedId)) || activeActors[0] || null;
    if (!act) {
      return h(
        "div",
        { class: "card office-inspector" },
        h("div", { class: "office-panel-head" }, "Studio Inspector"),
        h("p", { class: "dim card-meta" }, "Click any pixel team member, desk, or studio monitor to inspect their task and status."),
        h("div", { class: "office-jump-links" },
          h("a", { href: "#org", class: "btn-quiet" }, "Org chart"),
          h("a", { href: "#board", class: "btn-quiet" }, "Board"),
          h("a", { href: "#plan", class: "btn-quiet" }, "Plan")
        )
      );
    }

    const teammates = act.item
      ? Array.from(actors.values()).filter((o) => o.active && o.item === act.item && o.key !== act.key)
      : [];

    const timeParts = [];
    const actInfo = activityInfo(act);
    if (actInfo.show) timeParts.push(actInfo.text);
    if (act.started && age(act.started) !== "never") timeParts.push("started " + age(act.started));
    if (act.updated && age(act.updated) !== "never") timeParts.push("updated " + age(act.updated) + " ago");

    return h(
      "div",
      { class: "card office-inspector" },
      h(
        "div",
        { class: "office-insp-head" },
        h("span", { class: "card-title" }, act.roleName),
        h("span", { class: "badge " + statusClass(act.state) }, act.state)
      ),
      h("div", { class: "card-meta" },
        act.deptName,
        act.model ? " · " : null,
        act.model ? h("span", { class: act.modelMismatch ? "mono office-model-mismatch" : "mono" }, act.model) : null
      ),
      act.stuck
        ? h(
            "div",
            { class: "office-insp-stuck" },
            "▲ Stuck: " + (act.stuckReason || "needs help") +
              (age(act.stuckSince || act.updated) !== "never" ? " (" + age(act.stuckSince || act.updated) + ")" : "")
          )
        : act.state === "done"
          ? h("div", { class: "card-meta lvl-pass" }, "✓ Finished — clears from floor after 30s")
          : act.state === "failed"
            ? h("div", { class: "card-meta lvl-fail" }, "✕ Failed — clears from floor after 30s (kept in feed)")
            : null,
      act.item || act.title
        ? h(
            "div",
            { class: "office-insp-task" },
            act.item ? h("span", { class: "mono board-card-id" }, act.item) : null,
            act.title ? h("span", {}, (act.item ? " — " : "") + act.title) : null
          )
        : (act.duty ? h("div", { class: "card-note dim" }, act.duty) : null),
      teammates.length
        ? h("div", { class: "office-insp-collab" }, "Working with: " + teammateNames(teammates))
        : null,
      timeParts.length ? h("div", { class: "card-meta" }, timeParts.join(" · ")) : null,
      act.lastOutput
        ? h("div", { class: "mono agent-output", title: act.lastOutput }, trunc(act.lastOutput, 160))
        : null,
      h(
        "div",
        { class: "office-jump-links" },
        h("a", { href: "#org", class: "btn-quiet" }, "Org chart"),
        h("a", { href: "#board", class: "btn-quiet" }, "Board"),
        h("a", { href: "#feed", class: "btn-quiet" }, "Live feed")
      )
    );
  }

  function tickerLevel(ev) {
    if (ev.level) return "lvl-" + String(ev.level).replace(/[^a-z]/g, "");
    if (ev.state === "failed") return "lvl-fail";
    if (ev.state === "blocked") return "lvl-warn";
    if (ev.state === "done") return "lvl-pass";
    return "";
  }

  function renderMiniFeed(state) {
    const feed = (state.feed || []).slice(0, 3);
    return h(
      "div",
      { class: "card office-minifeed" },
      h(
        "div",
        { class: "office-panel-head-row" },
        h("span", { class: "office-panel-head" }, "Studio Ticker"),
        h("a", { href: "#feed", class: "dim office-small-link" }, "Full feed →")
      ),
      feed.length
        ? h(
            "div",
            { class: "office-ticker-list" },
            ...feed.map((ev) => {
              const lvl = tickerLevel(ev);
              return h(
                "div",
                { class: "office-ticker-row " + lvl },
                h("span", { class: "mono dim office-ticker-age" }, age(ev.time)),
                h("span", { class: "office-ticker-text" }, trunc(tickerText(ev), 72))
              );
            })
          )
        : h("p", { class: "empty" }, "No recent studio events.")
    );
  }

  // ---- Register View --------------------------------------------------------

  MC.registerView({
    id: "office",
    title: "Office",
    order: 5,
    render(root, rawState) {
      latestLiveState = rawState || {};
      const state = effectiveSnapshot() || {};
      setClock(state);

      syncBodyFullScreen();
      syncActors(state);

      const activeActors = Array.from(actors.values()).filter((a) => a.active);
      // Longest stuck first, for the panel and the full-screen callout alike.
      const stuckTime = (a) => Date.parse(a.stuckSince || a.updated || "") || 0;
      const stuckActors = activeActors.filter((a) => a.stuck).sort((a, b) => stuckTime(a) - stuckTime(b));
      const workingCount = activeActors.filter((a) => isWorkingState(a.state) && !a.stuck).length;
      const waitingCount = activeActors.filter((a) => a.state === "waiting" && !a.stuck).length;
      const recent = recentFinished(state);
      const tr = state.tracker || {};
      const pct = percent(tr.done || 0, tr.total || 0);
      const rack = state.compute || {};
      const cloud = summarizeCloud(state);
      const lock = state.editorLock;

      // Top compact studio status + controls strip (hidden by default in full-screen mode).
      const bar = (!fullScreen || showTopBar)
        ? h(
            "div",
            { class: "office-bar" },
            h(
              "div",
              { class: "office-stats" },
              demoMode ? h("span", { class: "badge s-waiting" }, "DEMO PREVIEW") : null,
              h("span", { class: "office-stat" }, h("strong", {}, String(workingCount)), " working"),
              waitingCount > 0
                ? h("span", { class: "office-stat lvl-warn" }, h("strong", {}, String(waitingCount)), " waiting")
                : null,
              stuckActors.length > 0
                ? h("span", { class: "office-stat office-stat-stuck" }, "▲ ", h("strong", {}, String(stuckActors.length)), " need help")
                : null,
              h(
                "a",
                {
                  href: "#feed",
                  class: recent.failed > 0 ? "office-stat office-finished-counter has-failures" : "office-stat office-finished-counter",
                  title: "Open Live feed to inspect completed and failed jobs",
                  "data-focus": "finished",
                },
                "finished in the last hour: ",
                h("strong", { class: "mono" }, String(recent.done)),
                " done, ",
                h("strong", { class: recent.failed > 0 ? "mono lvl-fail" : "mono" }, String(recent.failed)),
                " failed"
              ),
              h(
                "span",
                { class: "office-stat" },
                "Plan ",
                h("strong", { class: "mono" }, (tr.done || 0) + "/" + (tr.total || 0)),
                " (" + pct + "%)"
              ),
              h(
                "span",
                { class: "office-stat" },
                computeLabel(state) + " ",
                h("strong", { class: "mono" }, MC.computeSlots(rack))
              ),
              h(
                "button",
                {
                  type: "button",
                  class: selectedId === "station:cloud" ? "office-stat office-stat-btn office-btn-on" : "office-stat office-stat-btn",
                  title: "Cloud agents — " + cloudSummaryLine(cloud),
                  "data-focus": "cloud",
                  onclick: () => {
                    selectedId = "station:cloud";
                    if (!showSidebar) showSidebar = true;
                    MC.render();
                  },
                },
                "Cloud ",
                h("strong", { class: "mono" }, String(cloud.totalActive))
              ),
              h(
                "span",
                { class: "office-stat" },
                currentThemeSpec(state).workstation.tag + ": ",
                lock
                  ? h("strong", { class: "lvl-warn" }, lock.agentId || "locked")
                  : h("span", { class: "dim" }, "free")
              )
            ),
            h(
              "div",
              { class: "office-controls" },
              h(
                "select",
                {
                  class: "office-theme-select",
                  "data-focus": "theme",
                  "aria-label": "Studio theme",
                  title: "Switch studio theme",
                  onchange: (ev) => {
                    if (MC.setThemeOverride) MC.setThemeOverride(ev.target.value);
                  },
                },
                ...Object.values(STUDIO_THEMES).map((t) =>
                  h("option", { value: t.id, selected: currentThemeId(state) === t.id }, t.label)
                )
              ),
              h(
                "label",
                { class: "office-toggle" },
                h("input", {
                  type: "checkbox",
                  checked: showIdleCrew,
                  "data-focus": "idle-crew",
                  onchange: (ev) => {
                    showIdleCrew = !!ev.target.checked;
                    MC.render();
                  },
                }),
                "Idle crew"
              ),
              h(
                "label",
                { class: "office-toggle" },
                h("input", {
                  type: "checkbox",
                  checked: showTaskTags,
                  "data-focus": "task-tags",
                  onchange: (ev) => {
                    showTaskTags = !!ev.target.checked;
                    MC.render();
                  },
                }),
                "Task tags"
              ),
              h(
                "button",
                {
                  type: "button",
                  class: demoMode ? "btn-quiet office-demo-on" : "btn-quiet",
                  "data-focus": "demo",
                  onclick: () => {
                    demoMode = !demoMode;
                    selectedId = null;
                    MC.render();
                  },
                },
                demoMode ? "Back to live" : "Preview busy office"
              ),
              fullScreen
                ? h(
                    "button",
                    {
                      type: "button",
                      class: "btn-quiet",
                      title: "Hide detailed top bar",
                      "data-focus": "topbar",
                      onclick: () => {
                        showTopBar = false;
                        MC.render();
                      },
                    },
                    "Hide bar"
                  )
                : null,
              h(
                "button",
                {
                  type: "button",
                  class: showSidebar ? "btn-quiet" : "btn-quiet office-btn-on",
                  "data-focus": "sidebar",
                  title: showSidebar ? "Hide sidebar" : "Show sidebar",
                  onclick: () => {
                    showSidebar = !showSidebar;
                    MC.render();
                  },
                },
                showSidebar ? "Hide sidebar" : "Show sidebar"
              ),
              fullScreen && canBrowserFullScreen()
                ? h(
                    "button",
                    {
                      type: "button",
                      class: isBrowserFullScreen() ? "btn-quiet office-btn-on" : "btn-quiet",
                      "data-focus": "browser-fs",
                      title: isBrowserFullScreen() ? "Exit browser full screen" : "Expand to browser full screen",
                      onclick: toggleBrowserFullScreen,
                    },
                    isBrowserFullScreen() ? "Exit OS" : "OS full"
                  )
                : null,
              h(
                "button",
                {
                  type: "button",
                  class: fullScreen ? "btn-quiet office-btn-exit" : "btn-quiet",
                  "data-focus": "fullscreen",
                  title: fullScreen ? "Exit full screen (Esc)" : "Full screen focus mode (F)",
                  onclick: () => {
                    if (fullScreen) exitFullScreen();
                    else enterFullScreen();
                  },
                },
                fullScreen ? "Exit full screen" : "Full screen"
              )
            )
          )
        : null;

      // Persistent canvas stage + optional live side rail.
      const stage = ensureCanvasStage();
      updateStageChrome(workingCount, waitingCount, stuckActors);

      const rail = showSidebar
        ? h(
            "aside",
            { class: "office-rail" },
            renderNeedsHelp(stuckActors),
            h(
              "div",
              { class: "card office-onfloor" },
              h(
                "div",
                { class: "office-panel-head-row" },
                h("span", { class: "office-panel-head" }, "On the Floor"),
                h("span", { class: "badge " + (workingCount ? "s-working" : "s-idle"), title: "People on the floor" }, String(activeActors.length))
              ),
              renderActiveList(activeActors)
            ),
            renderInspector(state, activeActors),
            renderMiniFeed(state)
          )
        : null;

      const shellClass = fullScreen
        ? (!showTopBar && !showSidebar ? "office-shell office-fs office-fs-clean" : "office-shell office-fs")
        : "office-shell";
      const shell = h(
        "div",
        { class: shellClass },
        bar,
        h("div", { class: showSidebar ? "office-main" : "office-main office-no-rail" }, stage, rail)
      );
      trackFocus(shell);
      root.append(shell);

      // The rail is built anew on every render (every snapshot and every five
      // seconds), which would throw a scrolled list back to the top each time.
      // Put it back where the owner left it, and keep following it.
      if (rail && rail.addEventListener) {
        if (railScroll > 0) rail.scrollTop = railScroll;
        rail.addEventListener("scroll", () => {
          railScroll = rail.scrollTop || 0;
        });
      }
      restoreFocus(shell);

      // Draw right away and ensure smooth 60fps animation loop is running.
      drawFrame();
      ensureLoop();
    },
  });
})();
