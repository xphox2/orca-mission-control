// Mission Control — Pipeline view.
//
// Branch, head and subject, changed-file count; pull request number, title
// (linked), state and checks; the last build line with its level; the newest
// reviews. Empty states are said in plain words. All text goes through MC.h.
(function () {
  "use strict";

  const { h } = MC;

  // Level class for a checks verdict; "pending" is treated as a warning and
  // "none" gets no colour.
  const CHECK_CLASS = { pass: "lvl-pass", fail: "lvl-fail", pending: "lvl-warn" };

  function card(title, children) {
    const kids = (children || []).filter((c) => c !== null && c !== undefined && c !== false);
    return h("div", { class: "card" }, h("div", { class: "card-title" }, title), ...kids);
  }

  function checksBadge(checks) {
    if (!checks || checks === "none") return h("span", { class: "dim" }, "no checks");
    return h("span", { class: "badge " + (CHECK_CLASS[checks] || "lvl-info") }, checks);
  }

  function reviewClass(text) {
    const s = String(text || "");
    if (/\bAPPROVE\b/i.test(s)) return "review-item lvl-pass";
    if (/\bCHANGES REQUIRED\b|\bREJECT\b|\bFAIL\b/i.test(s)) return "review-item lvl-warn";
    return "review-item";
  }

  MC.registerView({
    id: "pipeline",
    title: "Pipeline",
    order: 40,
    render(root, state) {
      const p = state.pipeline || {};

      // Branch card: branch, head, subject, changed-file count.
      const branchKids = [];
      if (p.branch) {
        branchKids.push(h("div", { class: "pipeline-body" }, h("span", { class: "mono" }, p.branch)));
        if (p.head || p.subject) {
          branchKids.push(
            h(
              "div", { class: "card-meta" },
              h("span", { class: "mono" }, p.head || ""),
              p.subject ? " " + p.subject : ""
            )
          );
        }
        branchKids.push(
          h(
            "div", { class: "card-meta" },
            p.dirty > 0
              ? p.dirty + " changed file" + (p.dirty === 1 ? "" : "s")
              : "working tree clean"
          )
        );
      } else {
        branchKids.push(h("p", { class: "empty" }, "No branch data yet"));
      }

      // Pull request card: number, linked title, state, checks.
      const prKids = [];
      if (p.prNumber) {
        const titleText = p.prTitle || "PR #" + p.prNumber;
        const title = /^https?:\/\//.test(p.prUrl || "")
          ? h("a", { href: p.prUrl, target: "_blank", rel: "noopener noreferrer" }, titleText)
          : h("span", {}, titleText);
        prKids.push(h("div", { class: "pipeline-body" }, title));
        prKids.push(
          h(
            "div", { class: "card-meta" },
            "#" + p.prNumber, " · ", p.prState || "unknown state", " · ", checksBadge(p.checks)
          )
        );
      } else {
        prKids.push(h("p", { class: "empty" }, "No pull request for this branch"));
      }

      // Build card: the last build line with its level.
      const buildKids = [];
      if (p.lastBuild) {
        const lvl = p.buildLevel ? "lvl-" + p.buildLevel : "";
        buildKids.push(
          h(
            "div",
            { class: lvl ? "build-line " + lvl : "build-line" },
            p.buildLevel ? h("span", { class: "badge " + lvl }, p.buildLevel) : null,
            h("span", {}, p.lastBuild)
          )
        );
      } else {
        buildKids.push(h("p", { class: "empty" }, "No builds recorded"));
      }

      // Reviews card: the newest review events' text.
      const reviews = p.reviews || [];
      const reviewKids = reviews.length
        ? [h("div", { class: "review-list" }, ...reviews.map((text) => h("div", { class: reviewClass(text) }, text)))]
        : [h("p", { class: "empty" }, "No reviews yet")];

      root.append(
        h(
          "div", { class: "columns" },
          h("div", { class: "column column-plain" },
            card("Branch", branchKids),
            card("Build", buildKids)),
          h("div", { class: "column column-plain" },
            card("Pull request", prKids),
            card("Reviews", reviewKids))
        )
      );
    },
  });
})();
