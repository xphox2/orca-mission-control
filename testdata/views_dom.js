// Mission Control — browser view harness.
//
// It runs the real web/app.js and the real views/*.js against a very small
// DOM shim, so the views can be checked without a browser: every view must
// render, must say so in plain words when it has nothing to show, must never
// put data into innerHTML, and must not print "undefined" — which is what a
// view reading a field the model does not have looks like.
//
// Usage: node views_dom.js <web-dir> <snapshot.json>
//
// The snapshot file is the JSON of a real model.Snapshot, so the field names
// are the model's json tags. The empty state is built here.

"use strict";

const fs = require("fs");
const path = require("path");
const vm = require("vm");

const webDir = process.argv[2];
const snapshotPath = process.argv[3];
if (!webDir || !snapshotPath) {
  console.error("usage: views_dom.js <web-dir> <snapshot.json>");
  process.exit(2);
}

const failures = [];
let failContext = "";
function fail(msg) {
  msg = failContext + msg;
  failures.push(msg);
  console.error("FAIL: " + msg);
}

// ---- a very small DOM ------------------------------------------------------

class Node {}
class TextNode extends Node {
  constructor(text) {
    super();
    this.text = String(text);
  }
  get textContent() {
    return this.text;
  }
}
class Element extends Node {
  constructor(tag) {
    super();
    this.tagName = String(tag).toUpperCase();
    this.childNodes = [];
    this.attributes = {};
    this.listeners = {};
    this._text = "";
    this.parent = null;
    this.focused = false;
    this.selectionStart = null;
    this.selectionEnd = null;
  }
  get className() {
    return this.attributes["class"] || "";
  }
  set className(v) {
    this.attributes["class"] = String(v);
  }
  get textContent() {
    if (!this.childNodes.length) return this._text;
    return this.childNodes.map((c) => c.textContent).join("");
  }
  set textContent(v) {
    this._text = String(v);
    this.childNodes = [];
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n instanceof Node) n.parent = this;
      this.childNodes.push(n);
    }
  }
  replaceChildren(...nodes) {
    for (const n of this.childNodes) if (n.parent === this) n.parent = null;
    this.childNodes = [];
    this.append(...nodes);
    // What had the focus and is no longer in the page loses it.
    const active = documentShim.activeElement;
    if (active && active !== bodyEl && !documentShim.contains(active)) documentShim.activeElement = bodyEl;
  }
  setAttribute(k, v) {
    this.attributes[k] = String(v);
  }
  getAttribute(k) {
    return this.attributes[k];
  }
  addEventListener(name, fn) {
    (this.listeners[name] = this.listeners[name] || []).push(fn);
  }
  // dispatch calls the listeners of one event, the way the browser does.
  dispatch(name, props) {
    const event = Object.assign({ target: this, preventDefault() {}, stopPropagation() {} }, props || {});
    for (const fn of this.listeners[name] || []) fn(event);
    return event;
  }
  // click is a dispatched click, for the buttons and the clickable rows.
  click() {
    this.dispatch("click", {});
  }
  // focus and setSelectionRange are what the feed view uses to keep the
  // caret in the filter box across a re-render. The browser fires the focus
  // event, so the shim does too.
  focus() {
    this.focused = true;
    documentShim.activeElement = this;
    this.dispatch("focus", {});
    // focusin is the one that bubbles.
    for (let n = this; n; n = n.parent) n.dispatch("focusin", { target: this });
  }
  blur() {
    this.focused = false;
    this.dispatch("blur", {});
  }
  setSelectionRange(start, end) {
    this.selectionStart = start;
    this.selectionEnd = end;
  }
  // The views must never build markup from data.
  get innerHTML() {
    throw new Error("innerHTML must not be used");
  }
  set innerHTML(v) {
    throw new Error("innerHTML must not be used");
  }
}

const byId = {};
function elementById(id) {
  if (!byId[id]) byId[id] = new Element("div");
  return byId[id];
}

// findError returns the text of the first element with the class "error",
// which is where app.js puts an error a view threw.
function findError(node) {
  if (node.attributes && String(node.attributes["class"] || "").split(/\s+/).indexOf("error") !== -1) {
    return node.textContent;
  }
  for (const child of node.childNodes || []) {
    const found = findError(child);
    if (found) return found;
  }
  return "";
}

// findAll returns every element below node that has the given class.
function findAll(node, className, out) {
  out = out || [];
  const classes = String((node.attributes && node.attributes["class"]) || "").split(/\s+/);
  if (classes.indexOf(className) !== -1) out.push(node);
  for (const child of node.childNodes || []) findAll(child, className, out);
  return out;
}

// findByTag returns every element below node with the given tag name.
function findByTag(node, tag, out) {
  out = out || [];
  if (node.tagName === String(tag).toUpperCase()) out.push(node);
  for (const child of node.childNodes || []) findByTag(child, tag, out);
  return out;
}

const bodyEl = new Element("body");
const documentShim = {
  body: bodyEl,
  createElement: (tag) => new Element(tag),
  createTextNode: (t) => new TextNode(t),
  getElementById: elementById,
  addEventListener: () => {},
  activeElement: null,
  // contains tells whether a node is still in the document, which the feed
  // view uses to decide whether the filter box still has the focus.
  contains(node) {
    if (!node) return false;
    for (let n = node; n; n = n.parent) {
      if (n === elementById("view") || n === elementById("tabs")) return true;
    }
    return false;
  },
};

class EventSourceShim {
  constructor(url) {
    this.url = url;
    this.handlers = {};
    streams.push(this);
  }
  addEventListener(name, fn) {
    (this.handlers[name] = this.handlers[name] || []).push(fn);
  }
  dispatch(name, data) {
    for (const fn of this.handlers[name] || []) fn({ data: data });
  }
}
const streams = [];

const sandbox = {
  document: documentShim,
  location: { hash: "" },
  console,
  setInterval: () => 0,
  clearInterval: () => {},
  EventSource: EventSourceShim,
  Node,
  // The feed view defers its focus check with queueMicrotask when the
  // browser has it.
  queueMicrotask: (fn) => Promise.resolve().then(fn),
};
sandbox.window = sandbox;
sandbox.globalThis = sandbox;
const windowListeners = {};
sandbox.addEventListener = (name, fn) => {
  (windowListeners[name] = windowListeners[name] || []).push(fn);
};
vm.createContext(sandbox);

// ---- load the site ---------------------------------------------------------

function load(file) {
  const code = fs.readFileSync(path.join(webDir, file), "utf8");
  vm.runInContext(code, sandbox, { filename: file });
}

try {
  load("app.js");
  load("views/chrome.js");
  load("views/office.js");
  load("views/org.js");
  load("views/board.js");
  load("views/feed.js");
  load("views/pipeline.js");
  load("views/plan.js");
  load("views/compute.js");
} catch (e) {
  fail("loading the site threw: " + e.stack);
  process.exit(1);
}

const MC = sandbox.MC;
if (!MC) {
  fail("app.js did not define MC");
  process.exit(1);
}

// The page is ready: app.js connects to the stream when the document loads.
for (const fn of windowListeners["DOMContentLoaded"] || []) {
  fn();
}
if (!streams.length) {
  fail("app.js did not open the event stream");
  process.exit(1);
}

const VIEWS = ["office", "org", "board", "feed", "pipeline", "plan", "compute"];

// ---- render ----------------------------------------------------------------

function render(snapshot, label) {
  const json = JSON.stringify(snapshot);
  for (const stream of streams) {
    stream.dispatch("state", json);
  }
  for (const id of VIEWS) {
    sandbox.location.hash = "#" + id;
    let err = null;
    try {
      MC.render();
    } catch (e) {
      err = e;
    }
    if (err) {
      fail(label + ": view " + id + " threw: " + err.message);
      continue;
    }
    const root = elementById("view");
    const text = root.textContent;
    if (!text.trim()) {
      fail(label + ": view " + id + " rendered nothing");
      continue;
    }
    if (/undefined/.test(text)) {
      fail(label + ": view " + id + " printed undefined (a field name is wrong?)");
    }
    if (/\[object Object\]/.test(text)) {
      fail(label + ": view " + id + " printed [object Object]");
    }
    if (/NaN/.test(text)) {
      fail(label + ": view " + id + " printed NaN");
    }
    // app.js shows a caught error in an element with the class "error".
    const errText = findError(root);
    if (errText) {
      fail(label + ": view " + id + " showed an error: " + errText.slice(0, 120));
    }
  }
  // The chrome strips must render too.
  for (const id of ["chrome-attention", "chrome-sources"]) {
    const text = elementById(id).textContent;
    if (!text.trim()) {
      fail(label + ": " + id + " rendered nothing");
    }
    if (/undefined/.test(text)) {
      fail(label + ": " + id + " printed undefined");
    }
  }
}

// The empty state: no events, no agents, no pull request, compute rack unknown.
const empty = {
  generatedAt: new Date(0).toISOString(),
  sources: [],
  departments: [],
  agents: [],
  tracker: { done: 0, total: 0, cancelled: 0, phases: [], stages: {}, ledger: [] },
  feed: [],
  finishedLastHour: { done: 0, failed: 0 },
  pipeline: {},
  compute: {},
  editorLock: null,
  attention: [],
  spend: [],
};
render(empty, "empty");

// The demo state: the snapshot the server sends with the scripted events.
const demo = JSON.parse(fs.readFileSync(snapshotPath, "utf8"));
render(demo, "demo");

// ---- the views must really read the data -----------------------------------

// Every view is rendered on its own and its text is collected, so a value
// from the snapshot can be looked for in it.
function viewText(id) {
  sandbox.location.hash = "#" + id;
  MC.render();
  return elementById("view").textContent;
}

function mustShow(label, value, id) {
  if (!value) return;
  const text = viewText(id);
  if (text.indexOf(value) === -1) {
    fail(label + ": view " + id + " does not show " + JSON.stringify(value));
  }
}

const firstAgent = (demo.agents || []).find((a) => a.title);
if (firstAgent) {
  mustShow("demo", firstAgent.title, "office");
  mustShow("demo", firstAgent.title, "org");
}
const firstEvent = (demo.feed || [])[0];
if (firstEvent && firstEvent.text) {
  mustShow("demo", firstEvent.text, "feed");
}
if (demo.pipeline && demo.pipeline.branch) {
  mustShow("demo", demo.pipeline.branch, "pipeline");
}
if (!demo.compute || !demo.compute.mode || !demo.compute.model) {
  fail("demo: the snapshot has no mode and model of the compute rack");
} else {
  mustShow("demo", demo.compute.mode, "compute");
  mustShow("demo", demo.compute.model, "compute");
}
const firstSpend = (demo.spend || [])[0];
if (firstSpend && firstSpend.model) {
  mustShow("demo", firstSpend.model, "compute");
}

// ---- the behaviours of the pages -------------------------------------------

function show(snapshot) {
  const json = JSON.stringify(snapshot);
  for (const stream of streams) {
    stream.dispatch("state", json);
  }
}

function viewRoot(id) {
  sandbox.location.hash = "#" + id;
  MC.render();
  return elementById("view");
}

// 1. A server with no roles.json sends an empty roster, and the lists may
//    even be null. No view may fall over on that: the org chart looks a role
//    up for every agent, so the lookup has to survive a null roster.
const nullish = JSON.parse(JSON.stringify(empty));
nullish.tracker = { done: 0, total: 0, cancelled: 0, phases: null, stages: null, ledger: null };
nullish.departments = null;
nullish.agents = [{ id: "a1", role: "eng-tools", model: "", item: "", title: "", state: "working", started: "", updated: "", lastOutput: "" }];
nullish.sources = null;
nullish.attention = null;
nullish.spend = null;
nullish.feed = null;
render(nullish, "null lists");
nullish.departments = [{ id: "engineering", name: "Engineering", roles: null }];
render(nullish, "null roles");

// 2. The org chart collapses the finished unassigned workers behind a
//    toggle: they are not shown until the toggle is used.
const orgState = {
  generatedAt: new Date().toISOString(),
  sources: [],
  departments: [],
  agents: [
    { id: "live-worker", role: "", model: "", item: "", title: "live worker", state: "working", started: "", updated: "", lastOutput: "" },
    { id: "old-worker", role: "", model: "", item: "", title: "old finished worker", state: "failed", started: "", updated: "", lastOutput: "" },
  ],
  tracker: { done: 0, total: 0, cancelled: 0, phases: [], stages: {}, ledger: [] },
  feed: [],
  finishedLastHour: { done: 0, failed: 0 },
  pipeline: {},
  compute: {},
  editorLock: null,
  attention: [],
  spend: [],
};
show(orgState);
let orgRoot = viewRoot("org");
let orgText = orgRoot.textContent;
if (orgText.indexOf("old finished worker") !== -1) {
  fail("org: a finished unassigned worker is shown before the toggle is used");
}
if (orgText.indexOf("live worker") === -1) {
  fail("org: an active unassigned worker is not shown");
}
const toggle = findByTag(orgRoot, "button").find((b) => /finished unassigned worker/.test(b.textContent));
if (!toggle) {
  fail("org: there is no toggle for the finished unassigned workers");
} else {
  toggle.click();
  orgRoot = viewRoot("org");
  if (orgRoot.textContent.indexOf("old finished worker") === -1) {
    fail("org: the finished unassigned worker is still hidden after the toggle");
  }
  const hide = findByTag(orgRoot, "button").find((b) => /Hide .*finished unassigned worker/.test(b.textContent));
  if (!hide) {
    fail("org: the toggle does not offer to hide the finished workers again");
  }
}

// 3. The feed filter keeps its text across a re-render and the filter box
//    keeps the focus.
const feedState = {
  generatedAt: new Date().toISOString(),
  sources: [],
  departments: [],
  agents: [],
  tracker: { done: 0, total: 0, cancelled: 0, phases: [], stages: {}, ledger: [] },
  feed: [
    { id: "1", time: new Date().toISOString(), type: "note", text: "alpha one" },
    { id: "2", time: new Date().toISOString(), type: "note", text: "beta two" },
    { id: "3", time: new Date().toISOString(), type: "build", text: "alpha three" },
  ],
  pipeline: {},
  compute: {},
  editorLock: null,
  attention: [],
  spend: [],
};
show(feedState);
let feedRoot = viewRoot("feed");
const input = findByTag(feedRoot, "input").find((i) => i.getAttribute("type") === "text");
if (!input) {
  fail("feed: there is no filter box");
} else {
  input.focus();
  input.value = "beta";
  input.dispatch("input", { target: input });
  feedRoot = viewRoot("feed");
  let text = feedRoot.textContent;
  if (text.indexOf("beta two") === -1 || text.indexOf("alpha one") !== -1) {
    fail("feed: the filter does not narrow the list");
  }
  // A new snapshot arrives: the filter and the focus must survive it.
  show(feedState);
  feedRoot = viewRoot("feed");
  text = feedRoot.textContent;
  if (text.indexOf("beta two") === -1 || text.indexOf("alpha one") !== -1) {
    fail("feed: the filter is lost after a re-render");
  }
  const newInput = findByTag(feedRoot, "input").find((i) => i.getAttribute("type") === "text");
  if (!newInput || !newInput.focused) {
    fail("feed: the filter box does not get the focus back after a re-render");
  }
}

// 4. The plan rows are clickable: a click on a group row folds its children
//    away and a second click brings them back.
const planState = {
  generatedAt: new Date().toISOString(),
  sources: [],
  departments: [],
  agents: [],
  tracker: {
    done: 1,
    total: 2,
    cancelled: 0,
    stages: {},
    ledger: [],
    phases: [
      {
        id: "P0A",
        title: "Mission Control",
        done: 1,
        total: 2,
        children: [
          { id: "T", title: "Spec", done: 1, total: 2, children: [
            { id: "T-1", title: "The first item", status: "done", owner: "Lead", model: "", qaRound: 1 },
            { id: "T-2", title: "The second item", status: "building", owner: "Worker", model: "", qaRound: 0 },
          ] },
        ],
      },
    ],
  },
  feed: [],
  finishedLastHour: { done: 0, failed: 0 },
  pipeline: {},
  compute: {},
  editorLock: null,
  attention: [],
  spend: [],
};
show(planState);
let planRoot = viewRoot("plan");
if (planRoot.textContent.indexOf("The first item") === -1) {
  fail("plan: the items are not shown");
}
const group = findAll(planRoot, "tree-group")[0];
if (!group) {
  fail("plan: there is no clickable group row");
} else {
  group.click();
  planRoot = viewRoot("plan");
  if (planRoot.textContent.indexOf("The first item") !== -1) {
    fail("plan: clicking a group row does not fold its children away");
  }
  const again = findAll(planRoot, "tree-group")[0];
  if (!again) {
    fail("plan: the group row is gone after the click");
  } else {
    again.click();
    planRoot = viewRoot("plan");
    if (planRoot.textContent.indexOf("The first item") === -1) {
      fail("plan: clicking the group row again does not bring the children back");
    }
  }
}

// 5. The office view toggles its client-side busy studio preview cleanly and
//    returns to the live snapshot when toggled off.
show(empty);
let officeRoot = viewRoot("office");
if (officeRoot.textContent.indexOf("The studio is quiet") === -1) {
  fail("office: empty state does not report a quiet studio");
}
const previewBtn = findByTag(officeRoot, "button").find((b) => /Preview busy office/.test(b.textContent));
if (!previewBtn) {
  fail("office: there is no Preview busy office toggle button");
} else {
  previewBtn.click();
  officeRoot = viewRoot("office");
  if (officeRoot.textContent.indexOf("DEMO PREVIEW") === -1) {
    fail("office: clicking Preview busy office did not enable demo preview");
  }
  // The preview must really show the made-up studio, and only in the office:
  // no other tab may show a made-up agent as if it were live.
  const DEMO_TITLE = "Level lighting & editor review";
  if (officeRoot.textContent.indexOf(DEMO_TITLE) === -1) {
    fail("office: the demo preview does not show the demo agents");
  }
  for (const other of VIEWS) {
    if (other === "office") continue;
    const text = viewRoot(other).textContent;
    if (text.indexOf(DEMO_TITLE) !== -1 || text.indexOf("demo-lead") !== -1 || text.indexOf("DEMO PREVIEW") !== -1) {
      fail(other + ": demo preview data leaked out of the office view");
    }
  }
  officeRoot = viewRoot("office");
  const backBtn = findByTag(officeRoot, "button").find((b) => /Back to live/.test(b.textContent));
  if (!backBtn) {
    fail("office: no Back to live button shown in demo preview");
  } else {
    backBtn.click();
    officeRoot = viewRoot("office");
    if (officeRoot.textContent.indexOf("DEMO PREVIEW") !== -1) {
      fail("office: clicking Back to live did not return to live state");
    }
    if (officeRoot.textContent.indexOf(DEMO_TITLE) !== -1) {
      fail("office: demo agents are still shown after Back to live");
    }
    if (officeRoot.textContent.indexOf("The studio is quiet") === -1) {
      fail("office: Back to live did not bring the live (empty) studio back");
    }
  }
}

// 6. The office counts only people who are working or reviewing as working,
//    and somebody who finished long ago no longer counts as on the floor.
{
  const now = Date.now();
  const iso = (minsAgo) => new Date(now - minsAgo * 60000).toISOString();
  const mixed = JSON.parse(JSON.stringify(empty));
  mixed.departments = [
    { id: "qa", name: "Quality Assurance", roles: [
      { id: "qa-lead", name: "QA Lead", lead: true, runsOn: "", duty: "", agentIds: ["w1"] },
      { id: "qa-pr", name: "PR Reviewers", runsOn: "", duty: "", agentIds: ["r1", "r2"] },
      { id: "qa-build", name: "Build and Test Runner", runsOn: "", duty: "", agentIds: ["d1", "d2"] },
    ] },
  ];
  mixed.agents = [
    { id: "w1", role: "qa-lead", model: "", item: "X.1", title: "Working task", state: "working", started: iso(5), updated: iso(1), lastOutput: "" },
    { id: "r1", role: "qa-pr", model: "", item: "X.2", title: "First reviewer task", state: "reviewing", started: iso(5), updated: iso(1), lastOutput: "" },
    { id: "r2", role: "qa-pr", model: "", item: "X.2", title: "Second reviewer task", state: "blocked", started: iso(5), updated: iso(1), lastOutput: "" },
    { id: "d1", role: "qa-build", model: "", item: "X.3", title: "Finished long ago task", state: "done", started: iso(40), updated: iso(20), lastOutput: "" },
    { id: "d2", role: "qa-build", model: "", item: "X.4", title: "Just finished task", state: "done", started: iso(40), updated: iso(0.2), lastOutput: "" },
  ];
  show(mixed);
  const text = viewRoot("office").textContent;
  if (text.indexOf("2 working") === -1) {
    fail("office: the headline does not say 2 working for one working and one reviewing agent");
  }
  if (text.indexOf("1 need help") === -1) {
    fail("office: the headline does not say 1 need help for one blocked agent");
  }
  for (const want of ["Working task", "First reviewer task", "Second reviewer task", "Just finished task"]) {
    if (text.indexOf(want) === -1) fail("office: the floor list does not show \"" + want + "\"");
  }
  if (text.indexOf("Finished long ago task") !== -1) {
    fail("office: an agent that finished 20 minutes ago is still listed on the floor");
  }

  // An agent that is idle, or finished long ago, does not take a seat as an
  // agent: the person really working in that role must not be pushed aside.
  mixed.agents = [
    { id: "old1", role: "qa-pr", model: "", item: "X.2", title: "Stale idle reviewer", state: "idle", started: iso(60), updated: iso(30), lastOutput: "" },
    { id: "old2", role: "", model: "", item: "", title: "Unknown old worker", state: "", started: "", updated: "", lastOutput: "", orcaState: "succeeded", liveness: "unverifiable" },
    { id: "new1", role: "qa-pr", model: "", item: "X.2", title: "Live reviewer task", state: "working", started: iso(2), updated: iso(0.1), lastOutput: "" },
  ];
  show(mixed);
  const text2 = viewRoot("office").textContent;
  if (text2.indexOf("1 working") === -1 || text2.indexOf("Live reviewer task") === -1) {
    fail("office: the live reviewer is not the one person working");
  }
  if (text2.indexOf("Stale idle reviewer") !== -1 || text2.indexOf("Unknown old worker") !== -1) {
    fail("office: an idle or unknown old agent is listed on the floor");
  }
  show(empty);
}

// 7. The office full-screen mode hides the top bar and sidebar so the canvas
//    is the focus, lets either be toggled back on, and cleans up on exit or
//    navigation away from the office tab.
{
  show(empty);
  let root = viewRoot("office");
  const fsBtn = findByTag(root, "button").find((b) => b.textContent === "Full screen");
  if (!fsBtn) {
    fail("office: there is no Full screen button");
  } else {
    fsBtn.click();
    root = viewRoot("office");
    if (bodyEl.className.split(/\s+/).indexOf("office-fs") === -1) {
      fail("office: Full screen did not set office-fs on document.body");
    }
    if (findAll(root, "office-bar").length !== 0) {
      fail("office: Full screen did not hide the detailed top bar by default");
    }
    if (findAll(root, "office-rail").length !== 0) {
      fail("office: Full screen did not hide the sidebar by default");
    }
    // Toggle Sidebar back on while in full-screen mode.
    const sidebarBtn = findByTag(root, "button").find((b) => b.textContent === "Sidebar");
    if (!sidebarBtn) {
      fail("office: Full screen HUD has no Sidebar toggle");
    } else {
      sidebarBtn.click();
      root = viewRoot("office");
      if (findAll(root, "office-rail").length !== 1) {
        fail("office: clicking Sidebar in full-screen mode did not show the sidebar");
      }
    }
    // Toggle Top bar back on while in full-screen mode.
    const topBarBtn = findByTag(root, "button").find((b) => b.textContent === "Top bar");
    if (!topBarBtn) {
      fail("office: Full screen HUD has no Top bar toggle");
    } else {
      topBarBtn.click();
      root = viewRoot("office");
      if (findAll(root, "office-bar").length !== 1) {
        fail("office: clicking Top bar in full-screen mode did not show the top bar");
      }
    }
    // Exit full-screen mode and confirm chrome + sidebar + top bar return.
    const exitBtn = findByTag(root, "button").find((b) => /Exit full screen/.test(b.textContent));
    if (!exitBtn) {
      fail("office: no Exit full screen button shown in full-screen top bar");
    } else {
      exitBtn.click();
      root = viewRoot("office");
      if (bodyEl.className.split(/\s+/).indexOf("office-fs") !== -1) {
        fail("office: Exit full screen did not remove office-fs from document.body");
      }
      if (findAll(root, "office-bar").length !== 1 || findAll(root, "office-rail").length !== 1) {
        fail("office: Exit full screen did not restore the top bar and sidebar");
      }
    }
    // Re-enter full-screen mode and verify navigating to another tab cleans up.
    const fsBtn2 = findByTag(root, "button").find((b) => b.textContent === "Full screen");
    if (fsBtn2) {
      fsBtn2.click();
      sandbox.location.hash = "#board";
      for (const fn of windowListeners["hashchange"] || []) fn();
      if (bodyEl.className.split(/\s+/).indexOf("office-fs") !== -1) {
        fail("office: navigating away from #office did not clear office-fs from document.body");
      }
      sandbox.location.hash = "#office";
      for (const fn of windowListeners["hashchange"] || []) fn();
    }
  }
}

// 8. Project branding and studio themes adapt dynamically without hardcoded names.
{
  const branded = JSON.parse(JSON.stringify(empty));
  branded.project = { name: "Starforge", theme: "unreal-game", editorHost: "BuildRig", computeName: "Render Rack" };
  show(branded);
  const titleEl = elementById("project-title");
  if (titleEl.textContent !== "Starforge — Mission Control") {
    fail("branding: #project-title was " + JSON.stringify(titleEl.textContent) + ", want Starforge — Mission Control");
  }
  const orgText = viewRoot("org").textContent;
  if (orgText.indexOf("BuildRig Unreal editor") === -1) {
    fail("branding: org view did not use project.editorHost (got: " + orgText.slice(0, 120) + ")");
  }
  const computeText = viewRoot("compute").textContent;
  if (computeText.indexOf("Render Rack") === -1) {
    fail("branding: compute view did not use project.computeName");
  }
  // Switch to Reverse Engineering theme and verify preview renders cleanly.
  MC.setThemeOverride("reverse-engineering");
  const officeReRoot = viewRoot("office");
  if (officeReRoot.textContent.indexOf("RIG:") === -1) {
    fail("themes: reverse-engineering office view did not show RIG workstation tag");
  }
  MC.setThemeOverride("");
  show(empty);
}

// The checks below run once in every studio theme; a failure names the theme.
const THEMES = ["unreal-game", "reverse-engineering", "app-dev", "devops-infra"];
function inTheme(theme) {
  failContext = theme ? "theme " + theme + ": " : "";
  MC.setThemeOverride(theme);
}

// The compute rack: without a status command the page says so and still counts
// the workers; without a capacity no total is made up.
for (const theme of THEMES) {
  inTheme(theme);
  const snap = JSON.parse(JSON.stringify(empty));
  snap.compute = { mode: "", model: "", slotsUsed: 3, slotsTotal: 0, contextUsed: 1234, contextBudget: 0 };
  const expect = (what, id, wants, not) => {
    show(snap);
    const text = viewRoot(id).textContent;
    for (const want of wants) if (text.indexOf(want) === -1) fail("compute, " + what + ": " + id + " does not show " + JSON.stringify(want) + ": " + text);
    for (const no of not) if (text.indexOf(no) !== -1) fail("compute, " + what + ": " + id + " shows " + JSON.stringify(no));
  };
  snap.project = { name: "Racks", computeName: "Rack", computeStatus: "none" };
  expect("no command", "compute", ["No status command is configured"], ["unknown"]);
  // The two capacity cards hold a number and no total, in words or as a bar.
  const meters = () => findAll(viewRoot("compute"), "meter-card");
  const meterTexts = () => meters().map((c) => findAll(c, "card-meta").map((m) => m.textContent).join("|")).join("|");
  if (meterTexts() !== "3 in use|≈ 1,234 tokens (estimate)") fail("compute, no capacity: the meters say " + JSON.stringify(meterTexts()));
  if (meters().some((c) => findAll(c, "bar").length)) fail("compute, no capacity: a meter has a bar");
  expect("no command", "office", ["Rack 3"], ["3/"]);
  snap.project.computeStatus = "off";
  expect("command off", "compute", ["The status command is switched off", "3 in use"], ["No status command"]);
  snap.project.computeStatus = "on";
  expect("no answer yet", "compute", ["Rack state unknown"], ["status command"]);
  snap.compute = { mode: "day", model: "coder-32b", slotsUsed: 3, slotsTotal: 4, contextUsed: 500, contextBudget: 1000 };
  expect("answer", "compute", ["Mode: day", "Model: coder-32b", "3 of 4 slots (75%)", "500 of 1,000 tokens"], ["unknown", "status command"]);
  expect("answer", "office", ["Rack 3/4"], []);
  // More in use than the project says it has: a full bar and no odd percentage.
  snap.compute = { mode: "day", model: "coder-32b", slotsUsed: 7, slotsTotal: 4, contextUsed: 2000, contextBudget: 1000 };
  show(snap);
  if (meterTexts() !== "7 of 4 slots (over capacity)|≈ 2,000 of 1,000 tokens · over capacity (estimate)") fail("compute, over capacity: the meters say " + JSON.stringify(meterTexts()));
  const widths = meters().map((c) => findAll(c, "bar-fill").map((b) => b.getAttribute("style")).join()).join("|");
  if (widths !== "width:100%|width:100%") fail("compute, over capacity: the bars are " + widths);
  // What a status command prints is text, whatever it looks like.
  const markup = "<img src=x onerror=alert(1)>";
  snap.compute = { mode: markup, model: markup, slotsUsed: 0, slotsTotal: 0, contextUsed: 0, contextBudget: 0 };
  expect("markup", "compute", ["Mode: " + markup, "Model: " + markup], []);
  if (findByTag(viewRoot("compute"), "img").length) fail("compute: the output of the status command became markup");
  show(empty);
  inTheme("");
}

// The Office preview has the rack as the project has set it up: with a status
// command, without one, and with one that is switched off. The canvas is drawn
// into a recorder here, so the station can be pointed at and clicked.
for (const theme of THEMES) {
  inTheme(theme);
  const snap = JSON.parse(JSON.stringify(empty));
  for (const [status, slots, wantLine] of [
    ["on", 4, "Mode day · coder-32b"],
    ["on", 0, "Mode day · coder-32b"],
    ["none", 0, "No status command is configured"],
    ["off", 4, "The status command is switched off"],
  ]) {
    const bad = (msg) => fail("preview, status " + status + ", " + slots + " slots: " + msg);
    snap.project = { name: "Racks", computeName: "Rack", computeStatus: status, computeSlots: slots };
    show(snap);
    findByTag(viewRoot("office"), "button").find((b) => b.textContent === "Preview busy office").click();
    const canvas = findByTag(viewRoot("office"), "canvas")[0];
    const drawn = [];
    canvas.getContext = () => new Proxy({}, {
      get: (_, name) => name === "fillText" ? (s) => drawn.push(String(s))
        : name === "measureText" ? (s) => ({ width: String(s).length * 5 })
        : () => ({ addColorStop() {} }),
      set: () => true,
    });
    canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: 480, height: 292 });
    MC.render();
    const at = { clientX: 14, clientY: 193 }; // the lower left corner of the rack
    canvas.dispatch("mousemove", at);
    const tip = findAll(viewRoot("office"), "office-tooltip")[0].textContent;
    canvas.dispatch("click", at);
    const root = viewRoot("office");
    const insp = findAll(root, "office-inspector").map((n) => n.textContent).join();
    const used = (/Slots in use: (\d+)/.exec(insp) || [])[1];
    const count = used + (slots ? "/" + slots : "");
    if (!(used > 0) || insp.indexOf("Rack Worker Rack" + wantLine + "Slots in use: " + count + "Open") !== 0) bad("the inspector says " + JSON.stringify(insp));
    if (root.textContent.indexOf("Rack " + count + "Cloud") === -1) bad("the bar does not say " + JSON.stringify("Rack " + count));
    if (drawn.indexOf(count) === -1) bad("the rack is not drawn with " + JSON.stringify(count));
    const wantTip = "Rack (" + (status === "on" ? "coder-32b" : wantLine) + "): slots in use " + count;
    if (tip.indexOf(wantTip) === -1) bad("the tooltip says " + JSON.stringify(tip) + ", want " + JSON.stringify(wantTip));
    delete canvas.getContext;
    delete canvas.getBoundingClientRect;
    findByTag(viewRoot("office"), "button").find((b) => /^Back to live/.test(b.textContent)).click();
  }
  show(empty);
  inTheme("");
}

// 9. The Cloud Agents tracker in the Office Engineering Wing and the Compute tab
//    classifies MiniMax, Ollama Cloud, Antigravity, and Claude, excludes local
//    (local/*) and unknown models, separates active from waiting, and
//    opens its inspector cleanly.
for (const theme of THEMES) {
  inTheme(theme);
  const now = Date.now();
  const iso = (minsAgo) => new Date(now - minsAgo * 60000).toISOString();
  const cloudSnap = JSON.parse(JSON.stringify(empty));
  cloudSnap.agents = [
    { id: "g1", role: "eng-tools", model: "local/coder-32b", item: "C.1", title: "Local coder", state: "working", started: iso(5), updated: iso(1), lastOutput: "" },
    { id: "m1", role: "qa-lead", model: "minimax/MiniMax-M3.1-Flash", item: "C.2", title: "MiniMax QA", state: "reviewing", started: iso(5), updated: iso(1), lastOutput: "" },
    { id: "o1", role: "qa-pr", model: "ollama-cloud/minimax-m3.1-flash", item: "C.3", title: "Ollama Cloud MiniMax", state: "working", started: iso(4), updated: iso(1), lastOutput: "" },
    { id: "o2", role: "qa-pr", model: "ollama-cloud/mistral-large-4", item: "C.3", title: "Ollama Cloud Mistral", state: "reviewing", started: iso(4), updated: iso(1), lastOutput: "" },
    { id: "a1", role: "qa-second", model: "gemini-4-flash", item: "C.4", title: "Antigravity Flash", state: "reviewing", started: iso(3), updated: iso(1), lastOutput: "" },
    { id: "c1", role: "executive", model: "claude-opus-5-6", item: "C.5", title: "Lead waiting", state: "waiting", started: iso(10), updated: iso(1), lastOutput: "" },
  ];
  cloudSnap.spend = [
    { model: "minimax/MiniMax-M3.1-Flash", sessions: 4, tokens: 12000 },
    { model: "ollama-cloud/mistral-large-4", sessions: 3, tokens: 8000 },
    { model: "gemini-4-flash", sessions: 2, tokens: 5000 },
    { model: "claude-opus-5-6", sessions: 1, tokens: 2000 },
    { model: "local/coder-32b", sessions: 16, tokens: 99000 },
  ];
  show(cloudSnap);
  let root = viewRoot("office");
  const cloudBtn = findByTag(root, "button").find((b) => /^Cloud \d+/.test(b.textContent));
  if (!cloudBtn) {
    fail("office: there is no Cloud stat button in the top bar");
  } else {
    if (cloudBtn.textContent !== "Cloud 4") {
      fail("office: expected Cloud 4 active agents (excluding the local model and waiting Claude), got " + JSON.stringify(cloudBtn.textContent));
    }
    cloudBtn.click();
    root = viewRoot("office");
    const insp = findAll(root, "office-inspector")[0];
    if (!insp) {
      fail("office: clicking Cloud stat did not render the inspector");
    } else {
      const txt = insp.textContent;
      for (const want of ["Cloud Agents", "4 active", "MiniMax", "1 active", "Ollama Cloud", "2 active", "Antigravity", "Claude", "0 active · 1 wait"]) {
        if (txt.indexOf(want) === -1) {
          fail("office: Cloud inspector missing " + JSON.stringify(want) + " in: " + txt);
        }
      }
      if (txt.indexOf("Other Cloud") !== -1) {
        fail("office: Other Cloud should not appear in Cloud inspector");
      }
      if (txt.indexOf("local/coder-32b") !== -1) {
        fail("office: local model leaked into Cloud inspector");
      }
    }
  }
  const computeText = viewRoot("compute").textContent;
  for (const want of ["Cloud Agents", "4 active · 1 waiting", "MiniMax", "Ollama Cloud", "Antigravity", "Claude"]) {
    if (computeText.indexOf(want) === -1) {
      fail("compute: Cloud Agents card missing " + JSON.stringify(want));
    }
  }
  if (computeText.indexOf("Other Cloud") !== -1) {
    fail("compute: Other Cloud should not appear in Cloud Agents card");
  }
  show(empty);
  inTheme("");
}

// 10. Office finished-agent 30s clearing, stuck-agent visibility & "Needs help"
//    panel, and the "finished in the last hour" header counter.
for (const theme of THEMES) {
  inTheme(theme);
  const now = Date.now();
  const isoSec = (s) => new Date(now - s * 1000).toISOString();
  const isoMin = (m) => new Date(now - m * 60000).toISOString();

  // Empty state: Needs help says nobody is stuck in one quiet line.
  show(empty);
  let root = viewRoot("office");
  const quietHelp = findAll(root, "office-needs-help")[0];
  if (!quietHelp || quietHelp.textContent.indexOf("Nobody is stuck.") === -1) {
    fail("office: empty state Needs help panel does not quietly say nobody is stuck");
  }
  if (root.textContent.indexOf("finished in the last hour: 0 done, 0 failed") === -1) {
    fail("office: empty state header counter does not read 0 done, 0 failed");
  }

  // Mix of freshly finished (<30s), expired finished (>30s), and stuck agents.
  const snap = JSON.parse(JSON.stringify(empty));
  snap.departments = [
    {
      id: "engineering",
      name: "Engineering",
      roles: [
        { id: "eng-tools", name: "Tools", runsOn: "Worker Agent", duty: "", agentIds: ["done-fresh", "done-old"] },
        { id: "eng-data", name: "Data and Economy", runsOn: "Worker Agent", duty: "", agentIds: ["fail-fresh", "fail-old"] },
        { id: "eng-ui", name: "UI and Menus", runsOn: "Worker Agent", duty: "", agentIds: ["stuck-wait"] },
        { id: "eng-world", name: "World and PCG", runsOn: "Worker Agent", duty: "", agentIds: ["stuck-stopped"] },
      ],
    },
  ];
  snap.agents = [
    { id: "done-fresh", role: "eng-tools", model: "local/coder-32b", item: "F.1", title: "Freshly done task", state: "done", started: isoMin(5), updated: isoSec(10), lastOutput: "" },
    { id: "done-old", role: "eng-tools", model: "local/coder-32b", item: "F.2", title: "Expired done task", state: "done", started: isoMin(10), updated: isoSec(45), lastOutput: "" },
    { id: "fail-fresh", role: "eng-data", model: "local/coder-32b", item: "F.3", title: "Freshly failed task", state: "failed", started: isoMin(5), updated: isoSec(12), lastOutput: "" },
    { id: "fail-old", role: "eng-data", model: "local/coder-32b", item: "F.4", title: "Expired failed task", state: "failed", started: isoMin(10), updated: isoSec(50), lastOutput: "" },
    { id: "stuck-wait", role: "eng-ui", model: "local/coder-32b", item: "S.1", title: "Needs answer HUD", state: "waiting", stuck: true, stuckReason: "waiting for an answer", started: isoMin(25), updated: isoMin(15), lastOutput: "" },
    { id: "stuck-stopped", role: "eng-world", model: "local/coder-32b", item: "S.2", title: "Quiet idle worker", state: "idle", stuck: true, stuckReason: "stopped without reporting", started: isoMin(30), updated: isoMin(18), lastOutput: "" },
  ];
  snap.feed = [
    { id: "ev1", time: isoSec(10), type: "agent.done", state: "done", agent: { id: "done-fresh", role: "eng-tools" }, text: "ok" },
    { id: "ev2", time: isoSec(45), type: "agent.done", state: "done", agent: { id: "done-old", role: "eng-tools" }, text: "ok" },
    { id: "ev3", time: isoSec(12), type: "agent.done", state: "failed", agent: { id: "fail-fresh", role: "eng-data" }, text: "boom" },
    { id: "ev4", time: isoMin(75), type: "agent.done", state: "failed", agent: { id: "ancient", role: "eng-data" }, text: "old boom" },
  ];
  snap.attention = [
    { level: "warn", kind: "agent", ref: "stuck-wait", text: "agent stuck-wait waiting for an answer: Needs answer HUD", since: isoMin(15) },
    { level: "warn", kind: "agent", ref: "stuck-stopped", text: "agent stuck-stopped stopped without reporting: Quiet idle worker", since: isoMin(18) },
  ];
  snap.finishedLastHour = { done: 412, failed: 7 };

  show(snap);
  root = viewRoot("office");
  const allText = root.textContent;

  // Fresh finished agents are shown; expired finished agents (>30s) are gone.
  if (allText.indexOf("Freshly done task") === -1) {
    fail("office: freshly done agent (10s) is not shown on the floor");
  }
  if (allText.indexOf("Freshly failed task") === -1) {
    fail("office: freshly failed agent (12s) is not shown on the floor");
  }
  if (allText.indexOf("Expired done task") !== -1) {
    fail("office: done agent past 30s window is still drawn");
  }
  if (allText.indexOf("Expired failed task") !== -1) {
    fail("office: failed agent past 30s window is still drawn");
  }

  // Stuck agents appear in the "Needs help" panel with role, id, task and reason.
  const helpCard = findAll(root, "office-needs-help")[0];
  if (!helpCard) {
    fail("office: Needs help panel missing");
  } else {
    const ht = helpCard.textContent;
    for (const want of [
      "Needs help",
      "UI and Menus",
      "stuck-wait",
      "Needs answer HUD",
      "waiting for an answer",
      "World and PCG",
      "stuck-stopped",
      "Quiet idle worker",
      "stopped without reporting",
    ]) {
      if (ht.indexOf(want) === -1) {
        fail("office: Needs help panel missing " + JSON.stringify(want) + " in: " + ht);
      }
    }
    if (ht.indexOf("Freshly failed task") !== -1 || ht.indexOf("Freshly done task") !== -1) {
      fail("office: finished agent leaked into Needs help panel");
    }
  }

  // The header counter shows the server's count, whatever the feed holds.
  const counter = findAll(root, "office-finished-counter")[0];
  if (!counter) {
    fail("office: finished-in-last-hour counter missing from header");
  } else {
    const wantCounter = "finished in the last hour: 412 done, 7 failed";
    if (counter.textContent !== wantCounter) {
      fail("office: header counter = " + JSON.stringify(counter.textContent) + ", want " + JSON.stringify(wantCounter));
    }
    if (counter.getAttribute("href") !== "#feed") {
      fail("office: header counter does not link to #feed");
    }
  }

  // Full-screen mode keeps stuck agents visible via the compact stuck callout.
  const fsBtn = findByTag(root, "button").find((b) => b.textContent === "Full screen");
  if (fsBtn) {
    fsBtn.click();
    root = viewRoot("office");
    const fsStuck = findAll(root, "office-fs-stuck")[0];
    if (!fsStuck || fsStuck.className.indexOf("hidden") !== -1 || fsStuck.textContent.indexOf("2 stuck") === -1) {
      fail("office: full-screen mode did not show stuck callout");
    }
    // Exit full-screen cleanly for any following checks.
    const topBtn = findByTag(root, "button").find((b) => b.textContent === "Exit");
    if (topBtn) topBtn.click();
  }
  show(empty);
  inTheme("");
}

// 11. Real activity ("active … ago" / "activity unknown"), actual model &
//     two-model mismatch label ("asked for X, running Y"), and actual-model
//     cloud classification across the Office and the Compute tab.
for (const theme of THEMES) {
  inTheme(theme);
  const now = Date.now();
  const isoSec = (s) => new Date(now - s * 1000).toISOString();
  const isoMin = (m) => new Date(now - m * 60000).toISOString();

  const snap = JSON.parse(JSON.stringify(empty));
  snap.departments = [
    {
      id: "engineering",
      name: "Engineering",
      roles: [
        { id: "eng-lead", name: "Engineering Lead", lead: true, runsOn: "Claude Opus", duty: "", agentIds: ["a-busy"] },
        { id: "eng-tools", name: "Tools", runsOn: "Worker Agent", duty: "", agentIds: ["a-unknown"] },
        { id: "eng-ui", name: "UI and Menus", runsOn: "Worker Agent", duty: "", agentIds: ["a-mismatch"] },
      ],
    },
  ];
  snap.agents = [
    // Active 20s ago; bare dispatched model matches provider-prefixed actualModel (single label, no "asked for").
    {
      id: "a-busy",
      role: "eng-lead",
      model: "claude-opus-5-6",
      actualModel: "claude/claude-opus-5-6",
      item: "T-11",
      title: "Active Opus worker",
      state: "working",
      started: isoMin(45),
      updated: isoMin(45),
      lastActivity: isoSec(20),
      lastOutput: "",
    },
    // No lastActivity at all: shows "activity unknown", NOT in Needs help.
    {
      id: "a-unknown",
      role: "eng-tools",
      model: "local/coder-32b",
      item: "T-12",
      title: "Unknown activity worker",
      state: "working",
      started: isoMin(30),
      updated: isoMin(30),
      lastOutput: "",
    },
    // Dispatched as local, actually running Antigravity Flash: shows "asked for X, running Y"
    // and classifies as Antigravity in the Cloud panel and Compute tab.
    {
      id: "a-mismatch",
      role: "eng-ui",
      model: "local/coder-32b",
      actualModel: "antigravity/gemini-4-flash-high",
      item: "T-13",
      title: "Mismatched model worker",
      state: "working",
      started: isoMin(10),
      updated: isoMin(10),
      lastActivity: isoSec(5),
      lastOutput: "",
    },
  ];

  show(snap);
  let root = viewRoot("office");
  const officeTxt = root.textContent;

  // "active … ago" shown for workers with lastActivity.
  if (!/active \d+s ago/.test(officeTxt)) {
    fail("office: expected 'active ...s ago' for worker with lastActivity, got: " + officeTxt);
  }
  // "activity unknown" shown for live worker without lastActivity, and NOT in Needs help.
  if (officeTxt.indexOf("activity unknown") === -1) {
    fail("office: expected 'activity unknown' for live worker without lastActivity");
  }
  const helpCard = findAll(root, "office-needs-help")[0];
  if (!helpCard || helpCard.textContent.indexOf("Nobody is stuck.") === -1) {
    fail("office: worker with unknown activity leaked into Needs help: " + (helpCard && helpCard.textContent));
  }

  // Two-model label shown when dispatched differs from actual; NOT shown when bare name matches.
  const wantMismatch = "asked for local/coder-32b, running antigravity/gemini-4-flash-high";
  if (officeTxt.indexOf(wantMismatch) === -1) {
    fail("office: missing two-model label " + JSON.stringify(wantMismatch) + " in: " + officeTxt);
  }
  if (officeTxt.indexOf("claude/claude-opus-5-6") === -1) {
    fail("office: missing actual model claude/claude-opus-5-6 in: " + officeTxt);
  }
  if (officeTxt.indexOf("asked for claude-opus-5-6") !== -1) {
    fail("office: bare dispatched model matching provider-prefixed actualModel should not show 'asked for'");
  }

  // Cloud classification in Office uses actualModel: 1 Claude + 1 Antigravity = Cloud 2.
  const cloudBtn = findByTag(root, "button").find((b) => /^Cloud \d+/.test(b.textContent));
  if (!cloudBtn || cloudBtn.textContent !== "Cloud 2") {
    fail("office: expected Cloud 2 (Claude + Antigravity from actualModel), got " + (cloudBtn && cloudBtn.textContent));
  } else {
    cloudBtn.click();
    root = viewRoot("office");
    const insp = findAll(root, "office-inspector")[0];
    if (!insp || insp.textContent.indexOf(wantMismatch) === -1 || insp.textContent.indexOf("Antigravity1 active") === -1) {
      fail("office: Cloud inspector did not classify/display actualModel properly: " + (insp && insp.textContent));
    }
  }

  // The Cloud Agents card of the Compute tab also classifies by actualModel (2 active: 1 Claude, 1 Antigravity).
  const computeText = viewRoot("compute").textContent;
  if (computeText.indexOf("2 active") === -1) {
    fail("compute: Cloud Agents did not classify actualModel (expected 2 active): " + computeText);
  }

  // Org chart also shows two-model label, active age, and activity unknown.
  const orgTxt = viewRoot("org").textContent;
  if (orgTxt.indexOf(wantMismatch) === -1 || !/active \d+s ago/.test(orgTxt) || orgTxt.indexOf("activity unknown") === -1) {
    fail("org: missing two-model label or activity indicators: " + orgTxt);
  }

  show(empty);
  inTheme("");
}

// 12. Every studio theme shows the same marks with its own roster: a stuck
//     agent stays and is named under "Needs help", a finished or failed one is
//     shown for 30 seconds and then gone, both locks are in the org chart with
//     their expiry, and the busy preview has one of each.
{
  const themes = {
    "unreal-game": { file: "roles.unreal.json", commandlet: "Commandlets: held by" },
    "reverse-engineering": { file: "roles.reverse-engineering.json", commandlet: "Commandlet lock: held by" },
    "app-dev": { file: "roles.app-dev.json", commandlet: "Commandlet lock: held by" },
    "devops-infra": { file: "roles.devops-infra.json", commandlet: "Commandlet lock: held by" },
  };
  const ago = (s) => new Date(Date.now() - s * 1000).toISOString();
  for (const [theme, want] of Object.entries(themes)) {
    const bad = (msg) => fail("theme " + theme + ": " + msg);
    const roster = JSON.parse(fs.readFileSync(path.join(webDir, "..", "defaults", want.file), "utf8"));
    const roles = [];
    for (const d of roster.departments) for (const r of d.roles) roles.push(r);
    const agent = (id, role, state, updated, more) =>
      Object.assign({ id, role: role.id, model: "local/coder-32b", item: "T.1", title: "Task of " + id, state, started: ago(900), updated: ago(updated), lastOutput: "" }, more);
    const snap = JSON.parse(JSON.stringify(empty));
    snap.project = { name: "Themed", theme };
    snap.departments = roster.departments;
    snap.agents = [
      agent("t-stuck", roles[roles.length - 1], "working", 700, { stuck: true, stuckReason: "silent for 11m", lastActivity: ago(700) }),
      agent("t-done", roles[1], "done", 10),
      agent("t-failed", roles[2], "failed", 12),
      agent("t-old", roles[3], "failed", 45),
    ];
    for (const a of snap.agents) roles.find((x) => x.id === a.role).agentIds = [a.id];
    snap.editorLock = { name: "editor", agentId: "t-stuck", since: ago(700), heartbeat: ago(60), expires: ago(-570) };
    snap.commandletLock = { name: "commandlet", agentId: "t-done", since: ago(60), heartbeat: ago(60), expires: ago(-2640) };

    show(snap);
    let root = viewRoot("office");
    const help = findAll(root, "office-needs-help")[0];
    for (const text of ["silent for 11m", "t-stuck", roles[roles.length - 1].name]) {
      if (!help || help.textContent.indexOf(text) === -1) bad("Needs help lacks " + JSON.stringify(text));
    }
    if (theme !== "unreal-game" && findAll(root, "badge").some((b) => b.textContent === "UE5")) {
      bad("the holder of the workstation carries the badge of another theme");
    }
    const leaving = findAll(root, "office-leaving-row").map((n) => n.textContent).join(" | ");
    if (leaving.indexOf("✓ done") === -1 || leaving.indexOf("✕ failed") === -1) {
      bad("a finished and a failed agent do not look different while they leave: " + leaving);
    }
    if (root.textContent.indexOf("Task of t-old") !== -1) bad("an agent that failed 45 seconds ago is still shown");

    const org = viewRoot("org").textContent;
    if (org.indexOf("▲ silent for 11m") === -1) bad("the org chart does not mark the stuck agent");
    if (org.indexOf(want.commandlet) === -1 || !/expires in 4[34]m/.test(org)) bad("the org chart lacks the commandlet lock or its expiry: " + org.slice(0, 200));

    // Half a minute later the finished ones are gone and the stuck one is not.
    for (const a of snap.agents) if (a.id !== "t-stuck") a.updated = ago(31);
    show(snap);
    root = viewRoot("office");
    if (findAll(root, "office-leaving-row").length) bad("finished agents are still on the floor after 30 seconds");
    if (root.textContent.indexOf("Task of t-stuck") === -1) bad("the stuck agent cleared");

    findByTag(root, "button").find((b) => b.textContent === "Preview busy office").click();
    const preview = viewRoot("office");
    const previewText = preview.textContent;
    if (!findAll(preview, "office-stuck-row").length) bad("the preview has no stuck agent");
    if (!findAll(preview, "office-leaving-row").length) bad("the preview has no finished agent leaving");
    for (const text of ["asked for lead/architect, running claude/", "activity unknown"]) {
      if (previewText.indexOf(text) === -1) bad("the preview lacks " + JSON.stringify(text));
    }
    const wantPreview = "finished in the last hour: 1 done, " + (theme === "unreal-game" ? 1 : 0) + " failed";
    if (previewText.indexOf(wantPreview) === -1) bad("the preview does not say " + JSON.stringify(wantPreview));
    findByTag(preview, "button").find((b) => /^Back to live/.test(b.textContent)).click();
  }
  show(empty);
}

// 13. What the full-screen callout and "Needs help" do across renders: the
//     longest stuck agent comes first, the keyboard focus stays where it was,
//     the callout is rebuilt only when it says something new, and hostile text
//     stays text.
for (const theme of THEMES) {
  inTheme(theme);
  const isoMin = (m) => new Date(Date.now() - m * 60000).toISOString();
  const evil = '<img src=x onerror="alert(1)">';
  const snap = JSON.parse(JSON.stringify(empty));
  snap.departments = [{ id: "engineering", name: "Engineering", roles: [
    { id: "eng-ui", name: "UI and Menus", runsOn: "", duty: "", agentIds: ["new"] },
    { id: "eng-net", name: "Networking", runsOn: "", duty: "", agentIds: ["old"] },
  ] }];
  snap.agents = [
    { id: "new", role: "eng-ui", model: "m", actualModel: "claude/" + evil, item: "", title: evil, state: "working", stuck: true, stuckReason: evil, updated: isoMin(1), lastActivity: isoMin(1) },
    { id: "old", role: "eng-net", model: "m", item: "", title: "Older", state: "blocked", stuck: true, stuckReason: "blocked", updated: isoMin(1) },
  ];
  snap.attention = [
    { level: "warn", kind: "agent", ref: "new", text: evil, since: isoMin(5) },
    { level: "warn", kind: "agent", ref: "old", text: "old", since: isoMin(50) },
  ];
  show(snap);
  let root = viewRoot("office");

  const rows = findAll(findAll(root, "office-needs-help")[0], "office-stuck-row");
  if (rows.length !== 2 || rows[0].textContent.indexOf("Networking") === -1) {
    fail("office: Needs help must list each stuck agent once, the longest stuck first: " + rows.map((r) => r.textContent));
  }
  for (const id of ["office", "org", "compute"]) {
    const r = viewRoot(id);
    if (findByTag(r, "img").length || findByTag(elementById("chrome-attention"), "img").length) {
      fail(id + ": text from the snapshot became markup");
    }
    if (id !== "compute" && r.textContent.indexOf(evil) === -1) fail(id + ": the hostile text is not shown as text");
  }

  const refocused = (what, name) => {
    MC.render();
    const el = documentShim.activeElement;
    if (!el || !el.getAttribute || el.getAttribute("data-focus") !== name || !documentShim.contains(el)) {
      fail("office: " + what + " lost the keyboard focus at the next render");
    }
  };
  root = viewRoot("office");
  findAll(root, "office-stuck-row")[1].focus();
  refocused("a row in Needs help", "help:agent:new");
  refocused("a row in Needs help, twice,", "help:agent:new");
  findByTag(viewRoot("office"), "select")[0].focus();
  refocused("the theme selector", "theme");

  findByTag(root, "button").find((b) => b.textContent === "Full screen").click();
  root = viewRoot("office");
  const callout = findAll(root, "office-fs-stuck")[0];
  if (callout.textContent.indexOf("2 stuck: Networking (blocked) +1 more") === -1) {
    fail("office: the full-screen callout must name the longest stuck agent: " + callout.textContent);
  }
  const before = callout.childNodes[1];
  findByTag(callout, "button")[0].focus();
  refocused("the callout's Inspect button", "fs-inspect");
  if (callout.childNodes[1] !== before) fail("office: the callout was rebuilt although it says the same");
  findByTag(root, "button").find((b) => b.textContent === "Sidebar").focus();
  refocused("the full-screen controls", "sidebar");

  // Holding F must not flicker between the modes: only the first press counts.
  const press = (key, repeat) => {
    for (const fn of windowListeners["keydown"] || []) fn({ key, repeat, target: bodyEl, preventDefault() {} });
  };
  const hotzone = () => findAll(viewRoot("office"), "office-fs-hotzone")[0];
  if (hotzone().getAttribute("role") !== "toolbar") fail("office: the full-screen controls are not a toolbar");
  const isFull = () => hotzone().className.indexOf("hidden") === -1;
  press("f", true);
  if (!isFull()) fail("office: a repeated F left full-screen mode");
  press("f", false);
  if (isFull()) fail("office: F did not leave full-screen mode");
  press("f", true);
  if (isFull()) fail("office: a repeated F entered full-screen mode");
  press("f", false);
  if (!isFull()) fail("office: F did not enter full-screen mode");
  root = viewRoot("office");

  // The stuck agents go on: the callout goes away.
  snap.agents.forEach((a) => { a.stuck = false; a.state = "working"; });
  show(snap);
  root = viewRoot("office");
  if (findAll(root, "office-fs-stuck")[0].className.indexOf("hidden") === -1) fail("office: the callout stays after nobody is stuck");
  findByTag(root, "button").find((b) => b.textContent === "Exit").click();
  documentShim.activeElement = bodyEl;
  show(empty);
  inTheme("");
}

// 14. A worker that has not begun is "starting", data Orca could not renew says
//     so, a wrong browser clock clears nobody early, the callout does not
//     change every minute, and Escape works from a checkbox but not from a
//     text field.
for (const theme of THEMES) {
  inTheme(theme);
  const RealDate = Date;
  const at = (s) => new RealDate(RealDate.now() - s * 1000).toISOString();
  const snap = JSON.parse(JSON.stringify(empty));
  snap.generatedAt = at(0);
  snap.departments = [{ id: "engineering", name: "Engineering", roles: [
    { id: "eng-ui", name: "UI and Menus", runsOn: "", duty: "", agentIds: ["new", "old"] },
    { id: "eng-net", name: "Networking", runsOn: "", duty: "", agentIds: ["quiet", "over"] },
  ] }];
  snap.agents = [
    { id: "new", role: "eng-ui", title: "New one", state: "working", starting: true, updated: at(60), lastActivity: at(60) },
    { id: "old", role: "eng-ui", title: "Old data", state: "working", activityOld: true, updated: at(200), lastActivity: at(180) },
    { id: "quiet", role: "eng-net", title: "Quiet one", state: "working", stuck: true, stuckReason: "silent for 12m", updated: at(720), lastActivity: at(720) },
    { id: "over", role: "eng-net", title: "Just over", state: "failed", updated: at(10) },
  ];
  show(snap);
  for (const id of ["office", "org"]) {
    const text = viewRoot(id).textContent;
    if (text.indexOf("starting") === -1 || text.indexOf("active 1m ago") !== -1) fail(id + ": a worker that has not begun is not shown as starting");
    if (text.indexOf("active 3m ago (last known)") === -1) fail(id + ": old activity data is not marked");
  }

  // The browser's clock is two minutes ahead of the server's.
  vm.runInContext("(() => { const now = Date.now; Date.realNow = now; Date.now = () => now() + 120000; })()", sandbox);
  show(JSON.parse(JSON.stringify(snap)));
  if (viewRoot("office").textContent.indexOf("Just over") === -1) fail("office: a clock that is ahead hides a job that has just failed");
  vm.runInContext("Date.now = Date.realNow", sandbox);

  show(snap);
  let root = viewRoot("office");
  const key = (target, k) => {
    for (const fn of windowListeners["keydown"] || []) fn({ key: k, target, preventDefault() {} });
  };
  const isFull = () => bodyEl.className.split(/\s+/).indexOf("office-fs") !== -1;
  key(bodyEl, "f");
  root = viewRoot("office");
  const callout = findAll(root, "office-fs-stuck")[0];
  const before = callout.childNodes[1];
  const later = JSON.parse(JSON.stringify(snap));
  later.agents[2].stuckReason = "silent for 13m";
  show(later);
  viewRoot("office");
  if (callout.textContent.indexOf("Networking (silent)") === -1 || callout.childNodes[1] !== before) {
    fail("office: the callout is read out again every minute: " + callout.textContent);
  }

  findByTag(root, "button").find((b) => b.textContent === "Top bar").click();
  root = viewRoot("office");
  const names = [];
  (function walk(n) {
    const name = n.getAttribute && n.getAttribute("data-focus");
    if (name) names.push(name);
    (n.childNodes || []).forEach(walk);
  })(root);
  const twice = names.filter((n, i) => names.indexOf(n) !== i);
  if (twice.length) fail("office: two controls share the focus name " + twice);
  const box = findByTag(root, "input").find((i) => i.getAttribute("type") === "checkbox");
  const field = new Element("input");
  field.setAttribute("type", "text");
  key(field, "Escape");
  if (!isFull()) fail("office: Escape in a text field left the full-screen mode");
  key(box, "Escape");
  if (isFull()) fail("office: Escape does nothing while a checkbox has the focus");
  show(empty);
  inTheme("");
}

// 15. The full-screen mode hides the header but not a lost connection. The
//     stylesheet is read as text: this DOM applies no styles.
{
  const css = fs.readFileSync(path.join(webDir, "style.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const hidden = [];
  for (const [, selectors, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (/display:\s*none/.test(body)) hidden.push(...selectors.split(",").map((x) => x.trim()));
  }
  const inFull = hidden.filter((x) => x.startsWith("body.office-fs > header"));
  if (inFull.indexOf("body.office-fs > header") !== -1 || inFull.indexOf("body.office-fs > header > #connection:not(.conn-bad)") === -1) {
    fail("style.css: the full-screen mode must hide the header's parts, but not a lost connection: " + inFull);
  }
}

// 16. The marks of stuck workers take their colours from the theme: a fixed
//     brown does not fit four palettes.
{
  const css = fs.readFileSync(path.join(webDir, "style.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  let seen = 0;
  for (const [, selectors, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (!/has-stuck|office-stuck-row|office-insp-stuck|office-fs-stuck\b(?!-)|agent-stuck/.test(selectors)) continue;
    const bg = /background:\s*([^;]+);/.exec(body);
    if (!bg) continue;
    seen++;
    if (!/var\(--/.test(bg[1])) fail("style.css: " + selectors.trim() + " has a fixed background: " + bg[1]);
  }
  if (seen < 5) fail("style.css: only " + seen + " rules for stuck workers were checked");
}

// 17. The Office and the compute page sort models by one rule, the server's:
//     letter case and a harness name before the provider do not matter.
{
  const snap = JSON.parse(JSON.stringify(empty));
  snap.project = { name: "Racks", computeModelPrefixes: ["Rack/"] };
  show(snap);
  const want = {
    "RACK/coder": null, "opencode/rack/coder": null, "local/coder": null, "": null,
    "ollama-cloud/minimax-m3.1-flash": "ollama-cloud", "opencode/minimax/x": "minimax",
    "Gemini-4-Flash": "antigravity", "google/x": "antigravity", "Claude/opus": "claude", "anthropic/x": "claude",
    "ollama_cloud/x": "ollama-cloud", "router/ollama-cloud/x": "ollama-cloud", "my-ollama-cloud-proxy/x": null,
    "ollama-cloud:free": "ollama-cloud", "x/antigravity:latest": "antigravity", "antigravity": "antigravity", "antigravity/x": "antigravity", "not-antigravity/x": null,
  };
  for (const [model, id] of Object.entries(want)) {
    if (MC.classifyCloudProvider(model) !== id) fail("cloud: " + JSON.stringify(model) + " is " + MC.classifyCloudProvider(model) + ", want " + id);
  }
  show(empty);
}

// 18. A worker whose terminal is gone says so in both views, and a source that
//     leaves something out says what, in every theme.
for (const theme of THEMES) {
  inTheme(theme);
  const snap = JSON.parse(JSON.stringify(empty));
  const isoMin = (m) => new Date(Date.now() - m * 60000).toISOString();
  const reason = "terminal no longer listed";
  snap.departments = [{ id: "d", name: "Dept", roles: [{ id: "eng-net", name: "Net", runsOn: "Agent", duty: "", agentIds: ["w1"] }] }];
  snap.agents = [{ id: "w1", role: "eng-net", model: "local/coder", item: "T-1", title: "Lost one", state: "working", stuck: true, stuckReason: reason, started: isoMin(30), updated: isoMin(20), lastOutput: "" }];
  snap.attention = [{ level: "warn", kind: "agent", ref: "w1", text: "agent w1 " + reason + ": Lost one", since: isoMin(12) }];
  snap.sources = [
    { name: "orca", lastOk: isoMin(0), interval: "5s", note: "one run only" },
    { name: "git", lastOk: isoMin(0), interval: "10s" },
  ];
  show(snap);
  const pills = findAll(elementById("chrome-sources"), "pill");
  if (pills.length !== 2 || findAll(pills[0], "pill-note").length !== 1 || pills[0].textContent.indexOf("one run only") === -1 ||
      !/one run only/.test(pills[0].getAttribute("title"))) fail("sources: the note is not shown: " + pills.map((p) => p.textContent));
  if (pills.length === 2 && findAll(pills[1], "pill-note").length) fail("sources: a source without a note shows one");
  for (const view of ["office", "org"]) {
    if (viewRoot(view).textContent.indexOf("▲ terminal no longer listed") === -1) fail(view + ": does not say that the terminal is gone");
  }
  show(empty);
  inTheme("");
}

if (failures.length) {
  console.error(failures.length + " failure(s)");
  process.exit(1);
}
console.log("OK: every view rendered with empty and with demo data");
