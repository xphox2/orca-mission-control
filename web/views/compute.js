// Mission Control — Compute view.
//
// Mode and model of the local compute rack, the slots and the tokens in use
// (with a meter when the project sets a capacity), the cloud agents and the
// spend table. Mode and model come from the project's status command; without
// one the page says so. All text goes through MC.h.
(function () {
  "use strict";

  const { h } = MC;

  const { cloudProviders: CLOUD_PROVIDERS, classifyCloudProvider } = MC;

  function effectiveState(a) {
    if (!a) return "idle";
    if (a.state) return a.state;
    if (a.liveness === "exited") {
      return a.orcaState === "succeeded" || a.orcaState === "completed" ? "done" : "failed";
    }
    if (a.orcaState === "working") return "working";
    return "idle";
  }

  function summarizeCloud(state) {
    const providers = CLOUD_PROVIDERS.map((p) => Object.assign({}, p, {
      active: 0,
      waiting: 0,
      sessions: 0,
      tokens: 0,
    }));
    const byId = {};
    for (const p of providers) byId[p.id] = p;

    for (const a of (state && state.agents) || []) {
      const pid = classifyCloudProvider(a.actualModel || a.model);
      if (!pid) continue;
      const st = effectiveState(a);
      if (st === "working" || st === "reviewing") byId[pid].active++;
      else if (st === "waiting" || st === "blocked") byId[pid].waiting++;
    }
    for (const row of (state && state.spend) || []) {
      const pid = classifyCloudProvider(row.model);
      if (!pid) continue;
      byId[pid].sessions += Number(row.sessions || 0);
      byId[pid].tokens += Number(row.tokens || 0);
    }

    let totalActive = 0;
    let totalWaiting = 0;
    for (const p of providers) {
      totalActive += p.active;
      totalWaiting += p.waiting;
    }
    return { providers, totalActive, totalWaiting };
  }

  function cloudTable(cloud) {
    return h(
      "div", { class: "table-wrap" },
      h(
        "table", { class: "grid" },
        h(
          "thead", {},
          h("tr", {},
            h("th", {}, "provider"),
            h("th", { class: "num" }, "active"),
            h("th", { class: "num" }, "waiting"),
            h("th", { class: "num" }, "sessions"),
            h("th", { class: "num" }, "tokens"))
        ),
        h(
          "tbody", {},
          cloud.providers.map((p) =>
            h(
              "tr", {},
              h(
                "td", {},
                h("span", { class: "office-cloud-dot", style: "background:" + p.color }),
                " ",
                p.label
              ),
              h("td", { class: p.active > 0 ? "num mono" : "num dim" }, num(p.active)),
              h("td", { class: p.waiting > 0 ? "num mono" : "num dim" }, num(p.waiting)),
              h("td", { class: "num" }, num(p.sessions)),
              h("td", { class: "num" }, num(p.tokens))
            )
          )
        )
      )
    );
  }

  function num(n) {
    return Number(n || 0).toLocaleString("en-US");
  }

  // How full, for the text beside a bar. More in use than the project says it
  // has is not a share of anything.
  function share(used, total) {
    return used > total ? "over capacity" : MC.percent(used, total) + "%";
  }

  // A card with a bar, or with the text alone when there is no total.
  function meter(title, used, total, metaText) {
    if (!(total > 0)) {
      return h("div", { class: "card meter-card" }, h("div", { class: "card-title" }, title), h("div", { class: "card-meta" }, metaText));
    }
    const pct = Math.min(100, MC.percent(used, total));
    const fillClass = pct >= 95 ? "bar-fill fill-fail" : pct >= 80 ? "bar-fill fill-warn" : "bar-fill";
    return h(
      "div", { class: "card meter-card" },
      h("div", { class: "card-title" }, title),
      h(
        "div", { class: "bar" },
        h("div", { class: fillClass, style: "width:" + pct + "%" })
      ),
      h("div", { class: "card-meta" }, metaText)
    );
  }

  function spendTable(spend) {
    if (!spend.length) return h("p", { class: "empty" }, "No spend recorded yet");
    return h(
      "div", { class: "table-wrap" },
      h(
        "table", { class: "grid" },
        h(
          "thead", {},
          h("tr", {},
            h("th", {}, "model"),
            h("th", { class: "num" }, "sessions"),
            h("th", { class: "num" }, "tokens"))
        ),
        h(
          "tbody", {},
          spend.map((r) =>
            h(
              "tr", {},
              h("td", { class: "mono" }, r.model),
              h("td", { class: "num" }, num(r.sessions)),
              h("td", { class: "num" }, num(r.tokens))
            )
          )
        )
      )
    );
  }

  MC.registerView({
    id: "compute",
    title: "Compute",
    order: 60,
    render(root, state) {
      const g = state.compute || {};
      const spend = state.spend || [];
      const name = String((state.project && state.project.computeName) || "").trim() || "Compute";
      const cloud = summarizeCloud(state);

      const modeKids = [];
      const note = MC.computeStatusNote(state);
      if (note) {
        modeKids.push(h("p", { class: "empty" }, note + ", so mode and model are not shown. Slots and agents are counted from the workers."));
      } else if (!g.mode && !g.model) {
        modeKids.push(h("p", { class: "empty" }, name + " state unknown"));
      } else {
        modeKids.push(
          h(
            "div", { class: "compute-kv" },
            h("span", {}, "Mode: ", g.mode
              ? h("span", { class: "mono" }, g.mode)
              : h("span", { class: "dim" }, "unknown")),
            h("span", {}, "Model: ", g.model
              ? h("span", { class: "mono" }, g.model)
              : h("span", { class: "dim" }, "unknown"))
          )
        );
      }

      const slotsUsed = g.slotsUsed || 0;
      const slotsTotal = g.slotsTotal || 0;
      const contextUsed = g.contextUsed || 0;
      const budget = g.contextBudget || 0;

      root.append(
        h("div", { class: "card" }, h("div", { class: "card-title" }, name), ...modeKids),
        h(
          "div", { class: "columns" },
          h(
            "div", { class: "column column-plain" },
            meter(
              "Slots",
              slotsUsed,
              slotsTotal,
              slotsTotal > 0
                ? num(slotsUsed) + " of " + num(slotsTotal) + " slots (" + share(slotsUsed, slotsTotal) + ")"
                : num(slotsUsed) + " in use"
            )
          ),
          h(
            "div", { class: "column column-plain" },
            meter(
              "Context",
              contextUsed,
              budget,
              budget > 0
                ? "≈ " + num(contextUsed) + " of " + num(budget) + " tokens · " + share(contextUsed, budget) + " (estimate)"
                : "≈ " + num(contextUsed) + " tokens (estimate)"
            )
          )
        ),
        h(
          "div", { class: "card cloud-card" },
          h(
            "div", { class: "office-insp-head" },
            h("div", { class: "card-title" }, "Cloud Agents"),
            h("span", { class: "badge " + (cloud.totalActive > 0 ? "s-working" : "s-idle") },
              cloud.totalActive + " active" + (cloud.totalWaiting > 0 ? " · " + cloud.totalWaiting + " waiting" : ""))
          ),
          cloudTable(cloud)
        ),
        h(
          "div", { class: "card spend-card" },
          h("div", { class: "card-title" }, "Spend"),
          spendTable(spend)
        )
      );
    },
  });
})();
