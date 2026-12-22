// Mission Control — Plan progress view.
//
// Overall bar, then the phase → subphase → item tree: each group is a
// collapsible row with its bar and done/total (and cancelled count when
// above 0); items show a status badge, owner, QA round and evidence (URLs as
// links). Which rows are expanded lives in this module's variables so the
// choice survives re-renders; top-level phases in progress start expanded.
// Below the tree, the 30 newest ledger lines. All text goes through MC.h.
(function () {
  "use strict";

  const { h, statusClass } = MC;

  // Statuses that count as "in progress" for the default expansion rule.
  const ACTIVE = new Set(["spec", "building", "qa", "review"]);

  // Expansion state kept across renders: decided holds the IDs whose open
  // state is known (defaulted or toggled by the user), open the IDs that are
  // currently expanded.
  const expand = { decided: new Set(), open: new Set() };

  function fmtTime(iso) {
    const d = new Date(iso);
    if (isNaN(d.getTime())) return "—";
    const p = (n) => String(n).padStart(2, "0");
    return (
      d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " +
      p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds())
    );
  }

  function bar(done, total) {
    return h(
      "div", { class: "bar" },
      h("div", { class: "bar-fill", style: "width:" + MC.percent(done, total) + "%" })
    );
  }

  function inProgress(node) {
    if (node.children && node.children.length) return node.children.some(inProgress);
    return ACTIVE.has(node.status);
  }

  // Evidence is a URL: link it when it looks like one, plain mono text otherwise.
  function link(url) {
    return /^https?:\/\//.test(url || "")
      ? h("a", { href: url, target: "_blank", rel: "noopener noreferrer" }, url)
      : h("span", { class: "mono" }, url);
  }

  // A leaf: stacked head line (ID, title, status badge) plus owner/evidence/note below.
  function itemRow(item) {
    const head = h(
      "div", { class: "tree-item-head" },
      h("span", { class: "mono board-card-id" }, item.id),
      h("span", {}, item.title || ""),
      item.status ? h("span", { class: "badge " + statusClass(item.status) }, item.status) : null
    );
    const details = [];
    const meta = [];
    if (item.owner) meta.push("owner " + item.owner);
    if (item.model) meta.push(item.model);
    if (item.qaRound > 0) meta.push("QA round " + item.qaRound);
    if (meta.length) details.push(h("div", { class: "tree-item-sub dim" }, meta.join(" · ")));
    if (item.evidence && item.evidence.length) {
      const evKids = [];
      item.evidence.forEach((u, i) => {
        if (i) evKids.push(", ");
        evKids.push(link(u));
      });
      details.push(h("div", { class: "tree-item-sub dim" }, "evidence: ", evKids));
    }
    if (item.note) details.push(h("div", { class: "tree-item-sub dim" }, item.note));
    return h("div", { class: "tree-row tree-item" }, head, ...details);
  }

  // A group (phase or subphase): full clickable row with toggle, ID, title, bar and done/total.
  function groupRow(node, isOpen, onToggle) {
    const done = node.done || 0;
    const total = node.total || 0;
    const counts =
      done + "/" + total +
      (node.cancelled > 0 ? " (" + node.cancelled + " cancelled)" : "");
    return h(
      "div",
      {
        class: "tree-row tree-group",
        role: "button",
        tabindex: "0",
        "aria-expanded": isOpen ? "true" : "false",
        onclick: onToggle,
        onkeydown: (e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onToggle();
          }
        },
      },
      h("span", { class: "dim tree-caret" }, isOpen ? "▾" : "▸"),
      h("span", { class: "mono board-card-id" }, node.id),
      h("span", { class: "tree-title" }, node.title || ""),
      h(
        "span", { class: "tree-progress dim" },
        bar(done, total),
        h("span", { class: "tree-progress-text mono" }, counts)
      )
    );
  }

  // The row for one node plus, when it is an open group, its nested children.
  function nodesFor(node, isTop) {
    const isGroup = !!(node.children && node.children.length);
    if (!isGroup) return [itemRow(node)];
    if (!expand.decided.has(node.id)) {
      expand.decided.add(node.id);
      // Top-level phases start expanded when in progress; deeper groups open.
      if (isTop ? inProgress(node) : true) expand.open.add(node.id);
    }
    const isOpen = expand.open.has(node.id);
    const row = groupRow(node, isOpen, () => {
      if (expand.open.has(node.id)) expand.open.delete(node.id);
      else expand.open.add(node.id);
      expand.decided.add(node.id);
      MC.render();
    });
    if (!isOpen) return [row];
    return [
      row,
      h("div", { class: "tree-children" }, node.children.flatMap((c) => nodesFor(c, false))),
    ];
  }

  // The 30 newest ledger lines as a simple table.
  function ledgerSection(lines) {
    if (!lines.length) return h("p", { class: "empty" }, "No ledger entries yet");
    const rows = lines.map((l) =>
      h(
        "tr", {},
        h("td", { class: "mono dim col-nowrap" }, fmtTime(l.time)),
        h("td", { class: "mono col-nowrap" }, l.id),
        h(
          "td", { class: "col-nowrap" },
          l.from ? h("span", { class: "badge " + statusClass(l.from) }, l.from) : "",
          " → ",
          l.to ? h("span", { class: "badge " + statusClass(l.to) }, l.to) : ""
        ),
        h("td", { class: "dim col-nowrap" }, l.by || ""),
        h("td", { class: "dim" }, l.note || "")
      )
    );
    return h(
      "div", {},
      h("div", { class: "section-head" }, "Recent ledger (" + lines.length + ")"),
      h(
        "div", { class: "table-wrap" },
        h(
          "table", { class: "grid" },
          h(
            "thead", {},
            h("tr", {},
              h("th", {}, "time"), h("th", {}, "item"), h("th", {}, "move"),
              h("th", {}, "by"), h("th", {}, "note"))
          ),
          h("tbody", {}, rows)
        )
      )
    );
  }

  MC.registerView({
    id: "plan",
    title: "Plan progress",
    order: 50,
    render(root, state) {
      const t = state.tracker || {};
      const phases = t.phases || [];
      const ledger = (t.ledger || []).slice(0, 30);
      const done = t.done || 0;
      const total = t.total || 0;
      const pct = MC.percent(done, total);

      const overall = h(
        "div", { class: "card overall-card" },
        h("div", { class: "card-title" }, "Overall"),
        bar(done, total),
        h(
          "div", { class: "card-meta" },
          done + " / " + total + " (" + pct + "%)" +
          ((t.cancelled || 0) > 0 ? " · " + t.cancelled + " cancelled" : "")
        )
      );

      const tree = phases.length
        ? h("div", { class: "tree" }, phases.flatMap((p) => nodesFor(p, true)))
        : h("p", { class: "empty" }, "No plan data yet");

      root.append(overall, tree, ledgerSection(ledger));
    },
  });
})();
