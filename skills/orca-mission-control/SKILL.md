---
name: orca-mission-control
description: >-
  Operate Orca Mission Control for any multi-agent project: initialize themes and
  rosters (`mc init`), run the live studio dashboard (`mc serve`), dispatch Orca
  workers onto seats (`mc dispatch`), update lead session presence (`mc presence`),
  and coordinate exclusive resource locks (`mc lock`). Use whenever setting up or
  operating Mission Control in an Orca project.
---

# Orca Mission Control Operations

Use this skill whenever you initialize, operate, or troubleshoot Orca Mission Control in a project.

## Core Rules

1. **Always start Orca workers through `mc dispatch`**, never a bare `orca orchestration worker-start`. Orca's worker list has no role, model, or tracker item; `mc dispatch` validates the role against `mission-control/roles.json`, starts the worker, and appends the `agent.start` event so the worker sits at the right desk.
2. **Keep the lead session's seat accurate** with `mc presence`:
   - `mc presence working "<short task>" [item-id]` when actively working or switching focus.
   - `mc presence waiting` when waiting on the owner.
   - Configure `.claude/settings.local.json` hooks (`UserPromptSubmit` -> `mc presence working`, `Stop` -> `mc presence waiting`) for automatic updates.
3. **Never write to `mission-control/data/events.jsonl` by hand** — always use `mc event`, `mc dispatch`, `mc presence`, or `mc lock` so flock locking, IDs, timestamps, and log rotation stay valid.
4. **Never commit runtime data or secrets**:
   - Keep `mission-control/data/` gitignored (`*` / `!.gitignore`).
   - Never put API keys, tokens, credentials, or private host secrets inside event texts, task titles, or `mission-control/config.json`.
   - Keep `mc serve` bound to `127.0.0.1:<port>` unless intentionally sharing on a trusted LAN.

## Initializing a Project

Pick the theme matching the project domain (`unreal-game`, `reverse-engineering`, `app-dev`, `devops-infra`):

```sh
mc themes
mc init --theme <theme-id> --name "<ProjectName>" --editor-host "<WorkstationLabel>"
```

Flags:
- `--with-tracker`: also creates a starter `tracking/tracker.json` for Plan/Board views.
- `--with-skill`: installs the core + domain `SKILL.md` into `.agents/skills/` (enabled by default).
- `--enable-compute` / `--no-compute`: writes `compute.enabled` as `true` or `false` (the default), which lets the optional compute status command run or not. Neither names a command. See **Local Compute** below.

## Daily Workflow Commands

```sh
# Start dashboard (auto-detects project root from cwd)
mc serve --orca-run <run-id>

# Dispatch a worker to a seat in roles.json
mc dispatch --role <role-id> --model <model-id> --title "<task>" \
  --spec-file <path> [--item <id>]

# Log builds, reviews, questions, and status notes
mc event --type build --level pass --text "All tests green"
mc event --type question --level warn --text "Need owner decision on X"
mc event --type review --level pass --text "PR approved — zero issues"

# Coordinate exclusive workstation / heavy commandlet access
mc lock acquire --name editor --holder <id> --item <item> --text "<what>"
mc lock beat    --name editor --holder <id>
mc lock release --name editor --holder <id>
mc lock status  --name editor

# Who needs help? Exit 0 nobody, 1 somebody (one line each), 2 dashboard not readable
scripts/mc-stuck.sh   # in the Orca Mission Control checkout; set MC_REPO to the project
```

## Lock Rules

- `beat` at least every few minutes. A lock whose holder is silent for its time-to-live (10m for `editor`, 45m for `commandlet`, or `--ttl`) is free for the next agent.
- Exit code `4` from `beat` means **stop**: you no longer hold the lock and somebody else may. Exit code `3` from `acquire` means that it is held: wait.
- A script that acquires, runs and releases uses `--no-renew`, and one `--token <run>` on all three commands, so two runs under one agent ID cannot share or release each other's lock.
- The locks are per machine (`~/.orca-mission-control/locks`), shared by all worktrees and projects. Leave `MC_LOCK_DIR` alone unless every agent and the dashboard use the same value.
- The commands work from any directory. Run them in the project, or pass `--repo`, so that the feed shows them.
- A warning about locks in the **old folder** means that somebody may still use an `mc` before 0.3.1. While such a lock is held, `acquire` in that project exits with `3` and names the file. Ask the holder it names, or the lead: it is released with the old `mc`, or by deleting the file once the holder is known to be gone. Never delete it just to get in. Run `mc lock` in the project or with `--repo`: elsewhere it cannot see that folder, and `acquire` only says so on stderr and goes on.
- A damaged lock file is an error, never a free lock. Do not delete it before making sure that nobody is using the workstation.

## Reading the Floor

- Finished and failed workers leave the Office and Org views after 30 seconds; the feed keeps their line. An empty desk is not a lost worker; one that gets follow-up work comes back with its role and title.
- Workers marked `▲` and listed under **Needs help** do not clear by themselves. Act on the reason: answer the question or permission prompt, unblock it, or look at the terminal of one that is `silent`, `not started` or `stopped without reporting`. With `terminal no longer listed` the terminal is probably closed, or its agent never reported anything to Orca: check the work and dispatch it again if needed. `no news` means that the dashboard could not tell anything for an hour: look at the worker yourself, it may still be at work. `starting` is normal for the first 10 minutes.
- `asked for X, running Y` means that the worker does not run on the model it was dispatched with.

## Local Compute

- The Compute tab counts the working agents whose model starts with one of `compute.modelPrefixes` in `mission-control/config.json`. `compute.slots` and `compute.contextBudget` add a total; set them only to what the project's hardware really serves, and leave them out when that is not known.
- `compute.command` names a read-only program (on the `PATH` or an absolute path, no arguments) that tells what the hardware runs now. With `"enabled": true` it runs every three minutes, exits with `0` and prints:

  ```text
  mode: <text>
  model: <text>
  ```

  The first line of each counts, also when it is empty (shown as unknown); other lines are ignored. Output without any text for the two, or a failing command, is an error of the `compute` source, which becomes stale if it goes on.
- `mc init` writes `"enabled": false`: a `command` added later runs only when that is changed to `true`. While it is off there is no `compute` source.
- `mc serve` runs whatever program `compute.command` names, without a shell. Never start the dashboard with a config file from somebody else before reading that line, and never add a command the owner has not asked for. `mc serve --no-compute` leaves it out.
- `No status command is configured` on that tab is not a fault. Ask for a command if the mode and model are needed.

## Verification

- Verify the server is healthy: `curl -fsS http://127.0.0.1:7777/api/health`
- Verify the active project name, theme, and roster: `curl -fsS http://127.0.0.1:7777/api/state`
- Press `F` in the Office view for edge-to-edge full-screen focus mode (`Esc` exits; move pointer to the top-right edge to reveal controls).
