// Mission Control — persistent chrome.
//
// Two strips that are always visible, filled by app.js on every snapshot:
//
//   attention — one line per attention entry with level colour, kind, text
//               and age, or a quiet "Nothing needs attention" line;
//   sources   — one pill per data source with name, age of last success, and
//               a stale marker whose tooltip carries the last error.
//
// Renders from the whole snapshot; keeps no state. All text goes through
// MC.h (textContent), never innerHTML.
(function () {
  "use strict";

  function attentionAge(a) {
    const raw = MC.age(a.since);
    if (raw !== "never") return raw;
    return a.kind === "stale" ? "never ok" : "—";
  }

  MC.registerChrome({
    id: "attention",
    render(root, state) {
      const items = state.attention || [];
      if (!items.length) {
        root.append(MC.h("div", { class: "attention-ok dim" }, "Nothing needs attention"));
        return;
      }
      for (const a of items) {
        const level = a.level === "fail" ? "lvl-fail" : "lvl-warn";
        const marker = a.level === "fail" ? "✕" : "▲";
        root.append(
          MC.h(
            "div",
            {
              class: "attention-line " + level,
              "data-ref": a.ref || null,
            },
            MC.h("span", { class: "attention-marker", "aria-hidden": "true" }, marker),
            MC.h("span", { class: "attention-kind" }, a.kind || "?"),
            MC.h("span", { class: "attention-text" }, a.text || ""),
            MC.h("span", { class: "attention-age dim" }, attentionAge(a))
          )
        );
      }
    },
  });

  MC.registerChrome({
    id: "sources",
    render(root, state) {
      const sources = state.sources || [];
      if (!sources.length) {
        root.append(MC.h("span", { class: "dim" }, "No sources yet."));
        return;
      }
      for (const s of sources) {
        const age = MC.age(s.lastOk);
        const pill = MC.h(
          "span",
          { class: s.stale ? "pill stale" : "pill" },
          MC.h("span", { class: "pill-name" }, s.name || "?"),
          MC.h("span", { class: "pill-age dim" }, age),
          s.note ? MC.h("span", { class: "pill-note" }, s.note) : null,
          s.stale ? MC.h("span", { class: "pill-stale-mark" }, "stale") : null
        );
        if (s.error) pill.setAttribute("title", s.error);
        else if (s.stale) pill.setAttribute("title", "stale (last ok: " + age + ")");
        else pill.setAttribute("title", (s.name || "source") + ": last ok " + age + (age === "never" ? "" : " ago"));
        if (s.note) pill.setAttribute("title", pill.getAttribute("title") + " (" + s.note + ")");
        root.append(pill);
      }
    },
  });
})();
