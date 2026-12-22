// Mission Control — Org chart view.
//
// The editor-lock strip sits above the departments; the Executive department
// runs across the top; the remaining departments are equal-width columns
// beneath; an "Unassigned" row sits below them. Every role is a card showing
// the role name (leads marked), its runsOn model, and one block per agent in
// the roster: state badge, model, tracker item and title, elapsed time since
// started, age of updated, and the truncated lastOutput in a monospace line.
// A role with no agents shows "idle" and its duty.
//
// All text goes through MC.h (textContent), never innerHTML.
(function () {
  "use strict";

  // Toggle for expanding historical finished unassigned workers (kept across renders).
  let showFinishedUnassigned = false;

  // Truncate a string for a one-line display.
  function trunc(s, n) {
    s = String(s);
    return s.length > n ? s.slice(0, n - 1) + "…" : s;
  }

  // Resolve an agent's display state, including Orca-only workers whose
  // state field is empty while liveness/orcaState is populated.
  function effectiveState(a) {
    if (a.state) return a.state;
    if (a.liveness === "exited") {
      return a.orcaState === "succeeded" || a.orcaState === "completed" ? "done" : "failed";
    }
    if (a.orcaState === "working") return "working";
    return "idle";
  }

  function isFinished(a) {
    const s = effectiveState(a);
    return s === "done" || s === "failed";
  }

  function modelsDiffer(dispatched, actual) {
    const d = String(dispatched || "").trim().toLowerCase();
    const a = String(actual || "").trim().toLowerCase();
    if (!d || !a || d === a) return false;
    if (d.indexOf("/") === -1 && a.indexOf("/") !== -1) {
      return d !== a.slice(a.indexOf("/") + 1);
    }
    return true;
  }

  function formatAgentModel(a) {
    const dispatched = String((a && a.model) || "").trim();
    const actual = String((a && a.actualModel) || "").trim();
    if (actual && dispatched && modelsDiffer(dispatched, actual)) {
      return { text: "asked for " + dispatched + ", running " + actual, mismatch: true };
    }
    return { text: actual || dispatched, mismatch: false };
  }

  // One agent block, inside its role card or the Unassigned row.
  function agentBlock(a) {
    const state = effectiveState(a);
    const startedAge = MC.age(a.started);
    const updatedAge = MC.age(a.updated);
    const activeAge = MC.age(a.lastActivity);
    const modelInfo = formatAgentModel(a);
    const metaParts = [];
    if (a.item && a.id) metaParts.push(a.id);
    if (a.starting) {
      metaParts.push("starting");
    } else if (activeAge !== "never") {
      metaParts.push("active " + activeAge + " ago" + (a.activityOld ? " (last known)" : ""));
    } else if (!isFinished(a) && state !== "idle") {
      metaParts.push("activity unknown");
    }
    if (startedAge !== "never" || updatedAge !== "never") {
      // Each time is only named when it is known: "started never" says
      // nothing, and an agent that only Orca knows about has no start time.
      if (startedAge !== "never") metaParts.push("started " + startedAge);
      if (updatedAge !== "never") metaParts.push("updated " + updatedAge + " ago");
      if (startedAge === "never" && updatedAge === "never") {
        metaParts.push("no event timestamps");
      }
    } else if (a.orcaState || a.liveness) {
      const orca = [a.orcaState, a.liveness].filter(Boolean).join(" · ");
      metaParts.push("orca: " + orca);
    } else {
      metaParts.push("no event timestamps");
    }

    return MC.h(
      "div",
      {
        class: "agent-block agent-" + state.replace(/[^a-z]/g, "") + (a.stuck ? " agent-stuck" : ""),
        title: a.id || "",
      },
      MC.h(
        "div",
        { class: "agent-head" },
        MC.h("span", { class: "badge " + MC.statusClass(state) }, state),
        a.stuck
          ? MC.h("span", { class: "badge office-stuck-badge" }, "▲ " + (a.stuckReason || "stuck"))
          : null,
        a.item
          ? MC.h("span", { class: "mono agent-item" }, a.item)
          : a.id
            ? MC.h("span", { class: "mono agent-item" }, a.id)
            : null,
        modelInfo.text
          ? MC.h("span", { class: modelInfo.mismatch ? "mono agent-model office-model-mismatch" : "mono dim agent-model" }, modelInfo.text)
          : null
      ),
      a.title ? MC.h("div", { class: "agent-title" }, a.title) : null,
      MC.h("div", { class: "agent-meta dim" }, metaParts.join(" · ")),
      a.lastOutput
        ? MC.h("div", { class: "mono agent-output", title: a.lastOutput }, trunc(a.lastOutput, 120))
        : null
    );
  }

  // One role in the roster.
  function roleCard(role) {
    const agents = [];
    for (const id of role.agentIds || []) {
      const a = MC.agent(id);
      if (a) agents.push(a);
    }
    const card = MC.h(
      "div",
      { class: "card role-card" },
      MC.h(
        "div",
        { class: "card-title" },
        role.name || role.id || "?",
        role.lead ? MC.h("span", { class: "lead-mark", title: "role lead" }, "lead") : null
      ),
      MC.h("div", { class: "card-meta" }, "runs on " + (role.runsOn || "?"))
    );
    if (agents.length) {
      for (const a of agents) card.append(agentBlock(a));
    } else {
      card.append(
        MC.h(
          "div",
          { class: "role-idle" },
          MC.h("span", { class: "badge s-idle" }, "idle"),
          MC.h("span", { class: "dim role-duty" }, role.duty || "")
        )
      );
    }
    return card;
  }

  // One department: a column-head plus its role cards, either stacked in a
  // column or spread across the top.
  function departmentBlock(dept, asColumn) {
    return MC.h(
      "div",
      { class: asColumn ? "org-dept column" : "org-dept org-top" },
      MC.h("div", { class: "column-head" }, dept.name || dept.id || "?"),
      MC.h(
        "div",
        { class: asColumn ? "column-roles" : "org-top-roles" },
        ...(dept.roles || []).map(roleCard)
      )
    );
  }

  // The lock strip, above the departments: both locks, the exclusive
  // workstation first. For a held lock the holder, how long it has been held,
  // the item when there is one, the text, and when the snapshot carries an
  // expiry how long is left. For a free lock the label and "free". An older
  // snapshot without commandletLock shows the commandlet lock as free rather
  // than printing "undefined".
  function editorLockStrip(state) {
    const editor = state.editorLock || null;
    const commandlet = state.commandletLock || null;
    const theme = (MC.activeTheme && MC.activeTheme()) || (state.project && state.project.theme) || "unreal-game";
    const rawHost = String((state.project && state.project.editorHost) || "").trim();
    const defaultByTheme = {
      "unreal-game": "Unreal editor",
      "reverse-engineering": "Disassembly rig",
      "app-dev": "Staging preview",
      "devops-infra": "Cluster console",
    };
    const label = !rawHost
      ? (defaultByTheme[theme] || "Workstation")
      : (theme === "unreal-game" && !/unreal/i.test(rawHost) ? rawHost + " Unreal editor" : rawHost);
    return MC.h(
      "div",
      { class: "org-lock" + (editor || commandlet ? " lock-held" : "") },
      lockLine(label, editor),
      lockLine(theme === "unreal-game" ? "Commandlets" : "Commandlet lock", commandlet)
    );
  }

  // One lock of the strip.
  function lockLine(label, lock) {
    if (!lock) {
      return MC.h("span", { class: "dim" }, label + ": free");
    }
    const agent = MC.agent(lock.agentId);
    const role = agent ? MC.role(agent.role) : undefined;
    const exp = expiresIn(lock.expires);
    const parts = [
      MC.h("span", { class: "lock-label" }, label + ": held by"),
      MC.h("span", { class: "mono" }, lock.agentId || "?"),
      role ? MC.h("span", {}, "(" + (role.name || role.id) + ")") : null,
      agent && agent.model ? MC.h("span", { class: "mono dim" }, agent.model) : null,
      lock.item ? MC.h("span", { class: "mono" }, lock.item) : null,
      MC.h("span", {}, "for " + MC.age(lock.since)),
      exp ? MC.h("span", {}, "expires in " + exp) : null,
      lock.text ? MC.h("span", { class: "dim" }, "— " + lock.text) : null
    ];
    // The strip's flex gap only separates the two lock lines, so the parts
    // of one line carry their own spaces.
    const out = [];
    for (const p of parts) {
      if (p === null || p === undefined || p === false) continue;
      if (out.length) out.push(" ");
      out.push(p);
    }
    return MC.h("span", {}, ...out);
  }

  // "5m" until an ISO timestamp, at least 1m while it is in the future;
  // null when the field is missing or already past (the collector never
  // sends an expired lock, so that should not happen).
  function expiresIn(iso) {
    if (!iso) return null;
    const t = Date.parse(iso);
    if (isNaN(t) || t <= 0) return null;
    const ms = t - Date.now();
    if (ms <= 0) return null;
    return Math.max(1, Math.floor(ms / 60000)) + "m";
  }

  MC.registerView({
    id: "org",
    title: "Org chart",
    order: 10,
    render(root, state) {
      const departments = state.departments || [];
      const agents = state.agents || [];

      root.append(editorLockStrip(state));

      if (departments.length) {
        // Executive across the top; every other department a column beneath.
        const top = departments.find((d) => d.id === "executive");
        const rest = departments.filter((d) => d !== top);
        if (top) root.append(departmentBlock(top, false));
        if (rest.length) {
          root.append(
            MC.h("div", { class: "columns org-departments" }, ...rest.map((d) => departmentBlock(d, true)))
          );
        }
      } else {
        root.append(MC.h("p", { class: "empty" }, "No departments configured."));
      }

      // Agents whose role is empty (or not a known role) have no card above.
      // Active unassigned agents are always shown; historical finished Orca
      // workers are tucked behind a toggle so they do not flood the page.
      const unassigned = agents.filter((a) => !a.role || !MC.role(a.role));
      const active = unassigned.filter((a) => !isFinished(a));
      const finished = unassigned.filter((a) => isFinished(a));

      const headSummary = [];
      if (active.length) headSummary.push(active.length + " active");
      if (finished.length) headSummary.push(finished.length + " finished");

      const sectionKids = [
        MC.h(
          "div",
          { class: "column-head" },
          MC.h("span", {}, "Unassigned"),
          headSummary.length ? MC.h("span", { class: "dim" }, headSummary.join(" · ")) : null
        ),
      ];

      if (!unassigned.length) {
        sectionKids.push(MC.h("p", { class: "empty" }, "No unassigned agents."));
      } else {
        if (active.length) {
          sectionKids.push(MC.h("div", { class: "unassigned-list" }, ...active.map(agentBlock)));
        } else {
          sectionKids.push(MC.h("p", { class: "empty" }, "No active unassigned agents."));
        }
        if (finished.length) {
          sectionKids.push(
            MC.h(
              "div",
              { class: "unassigned-footer" },
              MC.h(
                "button",
                {
                  type: "button",
                  class: "btn-quiet",
                  onclick: () => {
                    showFinishedUnassigned = !showFinishedUnassigned;
                    MC.render();
                  },
                },
                (showFinishedUnassigned ? "Hide " : "Show ") +
                  finished.length +
                  " finished unassigned worker" +
                  (finished.length === 1 ? "" : "s")
              )
            )
          );
          if (showFinishedUnassigned) {
            sectionKids.push(MC.h("div", { class: "unassigned-list" }, ...finished.map(agentBlock)));
          }
        }
      }

      root.append(MC.h("div", { class: "org-unassigned" }, ...sectionKids));
    },
  });
})();
