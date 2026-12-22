// Mission Control — Live feed view.
//
// Events newest first: time (local HH:MM:SS), type, agent (role name and
// model when known), text, level colour. The text filter and the type
// checkboxes live in this module's variables so they survive re-renders;
// input focus and cursor selection are preserved across 5-second refreshes.
(function () {
  "use strict";

  const { h, statusClass } = MC;

  // Filter state: a text substring, a Set of visible types (null = all),
  // and focus/selection tracking so periodic re-renders do not steal focus.
  const filter = { text: "", types: null, focused: false, selStart: null, selEnd: null };
  if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
    window.addEventListener("hashchange", () => {
      filter.focused = false;
    });
  }

  function clock(iso) {
    const d = new Date(iso);
    if (isNaN(d.getTime())) return "--:--:--";
    const p = (n) => String(n).padStart(2, "0");
    return p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  }

  function num(n) {
    return Number(n || 0).toLocaleString("en-US");
  }

  // Derive visual level from ev.level first, then from ev.state so failed
  // or blocked agent events do not render as neutral info.
  function effectiveLevel(ev) {
    if (ev.level) return "lvl-" + ev.level;
    if (ev.state === "failed") return "lvl-fail";
    if (ev.state === "blocked") return "lvl-warn";
    if (ev.state === "done") return "lvl-pass";
    return "lvl-info";
  }

  // "Role name · model" when the agent is known; null when nothing is known.
  function agentLabel(ev) {
    const a = ev.agent;
    if (!a || (!a.role && !a.model && !a.id)) return null;
    const role = a.role ? MC.role(a.role) : undefined;
    const name = role ? role.name : a.role || a.id;
    const kids = [];
    if (name) kids.push(name);
    if (a.model) {
      if (kids.length) kids.push(" · ");
      kids.push(h("span", { class: "mono" }, a.model));
    }
    return h("span", { class: "dim feed-agent" }, kids);
  }

  function messageText(ev) {
    if (ev.text) return ev.text;
    const a = ev.agent;
    if (a && (a.item || a.title)) {
      return [a.item, a.title].filter(Boolean).join(" — ");
    }
    return "";
  }

  function row(ev) {
    const lvl = effectiveLevel(ev);
    const mainKids = [];
    const agent = agentLabel(ev);
    if (agent) mainKids.push(agent);
    if (ev.state && (ev.type === "agent.state" || ev.type === "agent.done")) {
      mainKids.push(h("span", { class: "badge " + statusClass(ev.state) }, ev.state));
    }
    const text = messageText(ev);
    if (text) mainKids.push(h("span", { class: "feed-text" }, text));
    if (ev.tokens > 0) mainKids.push(h("span", { class: "dim mono" }, "(" + num(ev.tokens) + " tokens)"));

    return h(
      "div",
      { class: "feed-row " + lvl },
      h("span", { class: "mono dim feed-time" }, clock(ev.time)),
      h("span", { class: "mono feed-type" }, ev.type || "?"),
      h("div", { class: "feed-main" }, mainKids)
    );
  }

  function matches(ev) {
    if (filter.types && !filter.types.has(ev.type)) return false;
    const q = filter.text.trim().toLowerCase();
    if (!q) return true;
    const a = ev.agent || {};
    const role = a.role ? MC.role(a.role) : undefined;
    const hay = [
      ev.type, ev.state, ev.level, ev.text, ev.ref,
      a.id, a.role, role ? role.name : "", a.model, a.item, a.title,
    ]
      .filter(Boolean)
      .join(" ")
      .toLowerCase();
    return hay.includes(q);
  }

  MC.registerView({
    id: "feed",
    title: "Live feed",
    order: 30,
    render(root, state) {
      const feed = state.feed || [];

      // One checkbox per type present in the feed, plus any type still
      // selected by the filter so it can be turned back off.
      const types = [...new Set(feed.map((e) => e.type))].sort();
      for (const t of filter.types || []) if (!types.includes(t)) types.push(t);

      const input = h("input", {
        type: "text",
        placeholder: "Filter events…",
        value: filter.text,
        onfocus: () => {
          filter.focused = true;
        },
        onblur: () => {
          // Defer the connected check past synchronous DOM replacement in MC.render().
          const check = () => {
            if (typeof document.contains !== "function" || document.contains(input)) {
              filter.focused = false;
            }
          };
          if (typeof queueMicrotask === "function") queueMicrotask(check);
          else check();
        },
        oninput: (e) => {
          filter.text = e.target.value;
          filter.selStart = e.target.selectionStart;
          filter.selEnd = e.target.selectionEnd;
          paint();
        },
        onkeyup: (e) => {
          filter.selStart = e.target.selectionStart;
          filter.selEnd = e.target.selectionEnd;
        },
        onclick: (e) => {
          filter.selStart = e.target.selectionStart;
          filter.selEnd = e.target.selectionEnd;
        },
      });

      const boxes = types.map((t) => {
        const cb = h("input", { type: "checkbox" });
        cb.checked = !filter.types || filter.types.has(t);
        return { t, cb };
      });
      const syncTypes = () => {
        const checked = boxes.filter((b) => b.cb.checked).map((b) => b.t);
        filter.types = checked.length === boxes.length ? null : new Set(checked);
        paint();
      };
      for (const b of boxes) b.cb.addEventListener("change", syncTypes);

      const countEl = h("span", { class: "dim" }, "");
      const resetBtn = h(
        "button",
        {
          type: "button",
          class: "btn-quiet",
          onclick: () => {
            filter.text = "";
            filter.types = null;
            filter.selStart = null;
            filter.selEnd = null;
            input.value = "";
            for (const b of boxes) b.cb.checked = true;
            paint();
          },
        },
        "Reset"
      );
      const metaEl = h("span", { class: "toolbar-meta" }, countEl);

      const list = h("div", {});
      const paint = () => {
        const shown = feed.filter(matches);
        const filtered = Boolean(filter.text.trim() || filter.types);
        countEl.textContent = filtered
          ? shown.length + " of " + feed.length + " events"
          : feed.length + " event" + (feed.length === 1 ? "" : "s");
        if (filtered) metaEl.replaceChildren(countEl, resetBtn);
        else metaEl.replaceChildren(countEl);
        if (shown.length) {
          list.className = "feed-list";
          list.replaceChildren(...shown.map(row));
        } else {
          list.className = "";
          list.replaceChildren(
            h("p", { class: "empty" }, feed.length ? "No events match the filter" : "No events yet")
          );
        }
      };
      paint();

      root.append(
        h(
          "div", { class: "toolbar" },
          input,
          ...boxes.map((b) => h("label", {}, b.cb, " ", b.t)),
          feed.length ? metaEl : null
        ),
        list
      );

      if (filter.focused && typeof input.focus === "function") {
        input.focus();
        if (typeof input.setSelectionRange === "function" && filter.selStart !== null) {
          input.setSelectionRange(filter.selStart, filter.selEnd ?? filter.selStart);
        }
      }
    },
  });
})();
