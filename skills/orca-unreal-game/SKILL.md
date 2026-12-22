---
name: orca-unreal-game
description: >-
  Multi-agent Unreal Engine 5 game development workflow for Orca Mission Control
  (`unreal-game` theme). Use when coordinating UE5 C++/Blueprint workers, art and
  level design, PIE playtesting, asset pack vetting, or Unreal Editor and UBT/UAT
  commandlet locks in an Unreal game repository.
---

# Unreal Game Studio Workflow (Orca Mission Control)

Use this skill for Unreal Engine 5 game repositories configured with the `unreal-game` theme (`mc init --theme unreal-game`).

## Studio Roles & Delegation Boundaries

Use role IDs from `mission-control/roles.json`:
- **Command (`executive`, `pm`)**: architecture, replication/save-format design, specs, sequencing, and final reviews.
- **Engineering (`eng-lead`, `eng-gameplay`, `eng-world`, `eng-ui`, `eng-data`, `eng-net`, `eng-tools`)**: C++ modules, gameplay mechanics, PCG/world generation, CommonUI/UMG, DataAssets/CSV schemas, networking/save, build tooling.
- **Quality Assurance (`qa-lead`, `qa-build`, `qa-second`, `qa-pr`, `qa-play`, `qa-balance`, `qa-perf`)**: build/test loops, review-and-fix, PIE verification, balance simulation, frame/GPU budgets.
- **Graphics Design (`gfx-lead`, `gfx-scout`, `gfx-env`, `gfx-level`, `gfx-ui`, `gfx-anim`, `gfx-review`)**: art bible, Fab/third-party asset vetting, set dressing, level grey-box, UI/UX, rigs/animation, visual screenshot reviews.

**Do not delegate to lightweight/local coding workers**:
- Core multiplayer replication and save-format architecture
- Final milestone sign-offs
- Interactive Unreal Editor manipulation (through an MCP connector or in the GUI)

## Exclusive Lock Discipline (Mandatory)

Unreal Engine has two exclusive resources. Always acquire the matching lock before touching them, beat it during long operations, and release it immediately when done:

1. **Interactive Unreal Editor (`--name editor`)** — required before driving the editor through an MCP connector, editing `.umap`/`.uasset` files in the editor, lighting/dressing passes, or PIE sessions:
   ```sh
   mc lock acquire --name editor --holder <agent-id> --item <id> --text "Grey-box lighting pass"
   # ... perform editor work ...
   mc lock release --name editor --holder <agent-id>
   ```
2. **Headless Commandlets (`--name commandlet`)** — required before running UBT/UAT builds, cooking, PCG bakes, or headless Unreal automation tests (may run concurrently with an interactive editor lock only if targeting an isolated build checkout; never overlap two commandlets):
   ```sh
   mc lock acquire --name commandlet --holder <agent-id> --item <id> --text "UBT build + automation tests"
   # ... run build/tests ...
   mc lock release --name commandlet --holder <agent-id>
   ```

Run `mc lock beat --name <lock> --holder <agent-id>` every few minutes while you hold a lock: one that goes silent (10 minutes for `editor`, 45 for `commandlet`) is free for the next agent. If `beat` exits with `4`, stop: you no longer hold it. Scripts use `acquire --no-renew`. The locks are shared by all checkouts on the machine. If `acquire` exits with `3`, or `mc lock` warns about a held lock in the old folder, do not start: ask its holder first.

## Pipeline: Spec -> Build -> QA -> Final Review

1. **Spec**: Write a self-contained spec naming exact target files (disjoint across parallel workers), constraints, and acceptance checks.
2. **Dispatch parallel workers** on disjoint files:
   ```sh
   mc dispatch --role eng-gameplay --model <worker-model> \
     --title "Door interaction component" --spec-file specs/T-12.md --item T-12
   ```
3. **QA & Visual Review**:
   - Run automated C++/script tests and log the verdict via `mc event --type build --level pass|fail --text "..."`.
   - For visual/UI/level work, capture PIE screenshots and run a visual review against the project's art bible.
4. **Asset Pack Hygiene**:
   - Never commit large third-party Fab/Marketplace binary packs directly to git.
   - Record every pack's name, license, and version in an asset ledger in the repository (for example `docs/assets.md`) before referencing it.

## Verification

- Verify editor/commandlet locks are released before ending a session: `mc lock status --name editor && mc lock status --name commandlet`.
- Ensure all automated tests pass and tracker evidence is recorded before marking any item done.
