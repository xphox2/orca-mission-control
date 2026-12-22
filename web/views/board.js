// Mission Control — Board view.
//
// Six columns in pipeline order. `todo` is collapsed to a count per phase;
// spec/building/qa/review show one card per item (ID, title, owner, model,
// QA round when above 0, note); done shows the 15 most recently done items
// from the ledger. A separate strip lists blocked items with what blocks
// them. Column header counts come from tracker.stages. All text goes through MC.h.
(function () {
  "use strict";

  const { h, statusClass } = MC;

  // Pipeline order of the six board columns.
  const STAGES = ["todo", "spec", "building", "qa", "review", "done"];
  const DONE_SHOWN = 15;

  // Collect every leaf item (a node without children) by status, and index
  // every node by ID so done cards can display item titles.
  function indexTree(node, byStatus, byId) {
    if (node.id) byId[node.id] = node;
    if (node.children && node.children.length) {
      for (const c of node.children) indexTree(c, byStatus, byId);
    } else if (node.status) {
      (byStatus[node.status] || (byStatus[node.status] = [])).push(node);
    }
  }

  function countLeaves(node, status) {
    if (node.children && node.children.length) {
      return node.children.reduce((n, c) => n + countLeaves(c, status), 0);
    }
    return node.status === status ? 1 : 0;
  }

  // A dim meta line built from the given parts, joined with " · "; empty
  // parts are dropped and the line is omitted when nothing is left.
  function metaRow(parts) {
    const kept = parts.filter((p) => p !== null && p !== undefined && p !== false && p !== "");
    if (!kept.length) return null;
    const kids = [];
    kept.forEach((p, i) => {
      if (i) kids.push(" · ");
      kids.push(p);
    });
    return h("div", { class: "card-meta" }, kids);
  }

  function fmtTimeShort(iso) {
    const d = new Date(iso);
    if (isNaN(d.getTime())) return "";
    const p = (n) => String(n).padStart(2, "0");
    return p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
  }

  // One tracker item as a card: ID, title, owner, model, QA round, note.
  function itemCard(item) {
    return h(
      "div", { class: "card" },
      h(
        "div", { class: "board-card-head" },
        h("span", { class: "mono board-card-id" }, item.id),
        item.qaRound > 0 ? h("span", { class: "badge s-qa" }, "QA r" + item.qaRound) : null
      ),
      h("div", { class: "card-title" }, item.title || ""),
      metaRow([
        item.owner ? "owner " + item.owner : null,
        item.model ? h("span", { class: "mono" }, item.model) : null,
      ]),
      item.note ? h("div", { class: "dim card-note" }, item.note) : null
    );
  }

  // One ledger line that moved an item to done, enriched with its title from
  // the tracker tree when present.
  function doneCard(line, byId) {
    const node = byId[line.id];
    const age = MC.age(line.time);
    const when = age !== "never" ? age + " ago" : fmtTimeShort(line.time);
    return h(
      "div", { class: "card" },
      h(
        "div", { class: "board-card-head" },
        h("span", { class: "mono board-card-id" }, line.id),
        when ? h("span", { class: "dim mono", title: fmtTimeShort(line.time) }, when) : null
      ),
      node && node.title ? h("div", { class: "card-title" }, node.title) : null,
      metaRow([
        line.by ? "by " + line.by : null,
        fmtTimeShort(line.time) || null,
      ]),
      line.note ? h("div", { class: "dim card-note" }, line.note) : null
    );
  }

  function columnHead(stage, count) {
    return h(
      "div", { class: "column-head" },
      h("span", {}, stage),
      h("span", { class: "badge " + statusClass(stage) }, String(count))
    );
  }

  function emptyColumn(text) {
    return h("p", { class: "empty" }, text);
  }

  MC.registerView({
    id: "board",
    title: "Board",
    order: 20,
    render(root, state) {
      const tracker = state.tracker || {};
      const stages = tracker.stages || {};
      const phases = tracker.phases || [];
      const ledger = tracker.ledger || [];

      const byStatus = {};
      const byId = {};
      for (const p of phases) indexTree(p, byStatus, byId);

      // The 15 most recently done items; the ledger is newest first, and an
      // item is listed once.
      const doneSeen = new Set();
      const doneItems = [];
      for (const line of ledger) {
        if (line.to === "done" && line.id && !doneSeen.has(line.id)) {
          doneSeen.add(line.id);
          doneItems.push(line);
          if (doneItems.length === DONE_SHOWN) break;
        }
      }

      const blocked = byStatus.blocked || [];

      const strip = h(
        "div", { class: blocked.length ? "card blocked-strip has-blocked" : "card blocked-strip" },
        h(
          "div", { class: "blocked-strip-head" },
          h("span", { class: "card-title" }, "Blocked"),
          h("span", { class: "badge " + (blocked.length ? "s-blocked" : "s-none") }, String(blocked.length)),
          !blocked.length ? h("span", { class: "dim" }, "Nothing is blocked") : null
        ),
        ...blocked.map((item) =>
          h(
            "div", { class: "blocked-item" },
            h("span", { class: "mono board-card-id" }, item.id), " ",
            h("span", {}, item.title || ""),
            item.blockedBy && item.blockedBy.length
              ? h("span", { class: "dim" }, " — blocked by " + item.blockedBy.join(", "))
              : null,
            item.note ? h("div", { class: "dim card-note" }, item.note) : null
          )
        )
      );

      const columns = STAGES.map((stage) => {
        let body;
        if (stage === "todo") {
          // Collapsed: one compact row per phase with title and leaf count.
          const rows = phases
            .map((p) => ({ id: p.id, title: p.title || "", n: countLeaves(p, "todo") }))
            .filter((r) => r.n > 0);
          body = rows.length
            ? [
                h(
                  "div", { class: "board-todo-list" },
                  ...rows.map((r) =>
                    h(
                      "div", { class: "board-todo-row", title: r.id + (r.title ? " — " + r.title : "") },
                      h("span", { class: "mono board-todo-id" }, r.id),
                      r.title ? h("span", { class: "dim board-todo-title" }, r.title) : null,
                      h("span", { class: "mono board-todo-count" }, String(r.n))
                    )
                  )
                ),
              ]
            : [emptyColumn("None")];
        } else if (stage === "done") {
          body = doneItems.length ? doneItems.map((l) => doneCard(l, byId)) : [emptyColumn("None yet")];
          if ((stages.done || 0) > doneItems.length) {
            body.push(
              h("p", { class: "dim card-meta" }, "showing the " + doneItems.length + " most recent of " + stages.done)
            );
          }
        } else {
          const items = byStatus[stage] || [];
          body = items.length ? items.map(itemCard) : [emptyColumn("None")];
        }
        return h(
          "div", { class: "column" },
          columnHead(stage, stages[stage] || 0),
          body
        );
      });

      root.append(
        strip,
        h("div", { class: "columns board-columns" }, columns)
      );
    },
  });
})();
