# Orca Mission Control

Standalone, portable live studio dashboard for **Orca** multi-agent projects — with built-in domain themes and agent skills for **Unreal Game Development**, **Reverse Engineering**, **Application Development**, and **Infrastructure & Ops**.

One Go binary (`mc`), standard library only, zero JavaScript build step, read-only localhost HTTP API. Install once and reuse across all your projects without duplicating dashboard code or shell scripts into every repository.

## Built-In Studio Themes & Agent Skills

| Theme ID | Studio Tone | Rooms & Workstation | Bundled Skill |
|---|---|---|---|
| `unreal-game` | **Unreal Game Studio** | Executive, Graphics, Engineering, QA & CI · `Unreal Editor` | `orca-unreal-game` |
| `reverse-engineering` | **Reverse Engineering Lab** | Ops Command, Reconstruction Lab, Static Analysis, Dynamic & Runtime · `Disassembly Rig` | `orca-reverse-engineering` |
| `app-dev` | **Application Development Studio** | Product HQ, Design & UX, Platform & API, QA & Release · `Staging Preview` | `orca-app-dev` |
| `devops-infra` | **Infrastructure & Ops Command** | Incident Command, Security & Audit, Infrastructure, SRE & Reliability · `Cluster Console` | `orca-devops-infra` |

Plus the core `orca-mission-control` skill covering `mc init`, `mc dispatch`, `mc presence`, `mc lock`, and safe public-repo practices.

You can also switch visual themes live in the Office toolbar dropdown (and press **`F`** for edge-to-edge full-screen focus mode with an auto-hidden top-right hover HUD, **`Esc`** to exit).

## Install Once

```sh
git clone https://github.com/xphox2/orca-mission-control.git
cd orca-mission-control
go build -o ~/.local/bin/mc ./cmd/mc
go build -o ~/.local/bin/mcfake ./cmd/mcfake
go build -o ~/.local/bin/track ./cmd/track
```

Install all 5 bundled `SKILL.md` packs globally (to `~/.agents/skills/` and symlinked into `~/.claude/skills/` and `~/.gemini/config/skills/` when present):

```sh
mc skills install --global
```

## Quick Start in Any Project

```sh
# 1. Initialize your project with a theme (installs config, roles, .gitignore, and matching skills)
cd /path/to/your-project
mc init --theme unreal-game --name "MyGame" --editor-host "Unreal Editor"
# or: mc init --theme reverse-engineering --name "ProtoLab"
# or: mc init --theme app-dev --name "WebPortal"
# or: mc init --theme devops-infra --name "ProdInfra"

# 2. Start the read-only local dashboard (http://127.0.0.1:7777)
mc serve --orca-run <run-id>

# 3. Dispatch Orca workers onto their studio desks
mc dispatch --role eng-gameplay --model local/coder-32b \
  --title "Add a settings page" --spec-file specs/T-1.md --item T-1

# 4. Coordinate exclusive workstation / heavy commandlet locks
mc lock acquire --name editor --holder lead --item T-1 --text "Lighting pass"
mc lock release --name editor --holder lead
```

### Locks: One Editor, One Heavy Lane

Two agents must not drive the same workstation, or run two heavy jobs, at once. `mc lock` keeps them apart; the Org view shows both locks with their holder and when they expire. The two locks are independent of each other.

```sh
mc lock acquire --name editor --holder ui-1 --item T-1 --text "Lighting pass"
mc lock beat    --name editor --holder ui-1        # every few minutes while working
mc lock release --name editor --holder ui-1
mc lock status                                     # --json for the fields the dashboard shows
```

- **One pair of locks per machine.** The files are in `~/.orca-mission-control/locks`, outside every checkout, so agents in different worktrees share them. All projects of one user on one machine share them too. `MC_LOCK_DIR` (an absolute path) moves the folder, for tests or to give unrelated projects their own; agents and the dashboard must all use the same one. The commands work from any directory; run them in the project (or with `--repo`) so that the feed gets a line.
- **Is an `mc` before 0.3.1 still in use?** It keeps its locks in each project's `mission-control/data/locks`. While a lock file is still there, `mc lock` and `mc serve` warn, and `mc lock status` lists it as `(old location)` on stderr and under `oldLocation` with `--json`, also when it has expired. `acquire` refuses a lock that is still held there with exit code `3` and names the file: release it with the old `mc`, or delete the file once you know that its holder is gone. Only the project you are in (or `--repo`) is searched, not other checkouts; from a directory without a project that folder is not known: `mc lock status` and `mc lock acquire` say so on stderr, and `acquire` then takes the lock when it is free in the new folder. So while an old `mc` is still in use, run `acquire` in the project or with `--repo`. An old `mc` does not see the new locks, so update every copy, then delete the old `.json` files.
- **A silent holder loses the lock.** It expires when no `beat` or renewing `acquire` came within its time-to-live: 10 minutes for `editor`, 45 for `commandlet`, or `--ttl` (30 seconds to 4 hours). The next agent then takes it over.
- **Scripts** that take the lock, run and release it should use `acquire --no-renew`, so that a second run under the same agent ID is refused instead of joining the first, and `--token <run>` on `acquire`, `beat` and `release`, so that a run which lost its lock cannot touch the lock of a later one.
- **Exit codes:** `0` success, `2` usage error, `3` it is held, here or in the old folder, `4` you do not hold it (stop: your lock may have expired and been taken), `1` anything else.
- **A damaged lock file is an error, never a free lock.** Make sure nobody is using the workstation, then delete the `.json` file that the message names. This goes for one in the old folder too.
- On a system without file locks (Windows) `acquire`, `beat` and `release` fail: they could not keep two agents apart.

### Who Is Stuck

The Office and Org views show what Orca reports, not only what agents say about themselves. A finished or failed worker stays on the floor for **30 seconds** and then leaves; the feed keeps its line and the Office toolbar counts the last hour, from the start of the dashboard on. A line that the dashboard wrote itself, for a worker that never reported its end, is gone after a restart. With follow-up work it comes back to its desk with its role and title. Jobs that ended before the dashboard started are not shown as new. A worker that needs somebody stays, marked `▲`, and is listed under **Needs help**, longest first, with the reason:

| Reason | When |
|---|---|
| `waiting for permission` | its terminal shows a permission prompt |
| `waiting for an answer` | it asked a question or a decision is pending |
| `blocked` | it said so |
| `not started` | it was dispatched 10 minutes ago and has not begun a turn; until then it shows `starting` |
| `stopped without reporting` | its agent has been idle for 2 minutes, the task is not over |
| `no longer listed by Orca` | complete lists have been without it for 2 minutes |
| `terminal no longer listed` | Orca still lists the worker as unfinished, but its terminal has been missing from every full answer about the terminals for 10 minutes; also when it was gone before the dashboard started |
| `silent for 12m` | no step reported to Orca and no event for 10 minutes; one long command is one step |
| `no news for …` | after an hour, for example `no news for 1h 20m`: nothing new from or about the worker for that long, up to the last time Orca listed any workers, and none of the reasons above can be told: it has no terminal, its activity cannot be read, or it is in no list any more that would show it missing. It may still be at work |

Each desk also shows how long ago its worker last reported a step to Orca, and which model it really runs on when that is not the one asked for (`asked for X, running Y`). `activity unknown` means that Orca gives no activity time for that worker, `(last known)` that Orca could not be asked just now, or that its list no longer covers that worker; nobody becomes stuck on old data for the first hour, and while Orca cannot list any workers no time counts. An agent that is not an Orca worker, such as the lead, shows the time of its last event. When Orca lists the workers of one run only (`--orca-run`, or a server started in a terminal that belongs to a run), the `orca` source in the header says `one run only`: workers of other runs are not shown then. It says `not every run` when the pages of the list do not agree on what they cover, or do not say it. A worker that such a list lacks is not called missing, unless the list is of the same run as the one that had it.

Of the workers that Orca dropped before they finished, the 100 dropped last stay on the floor.

An agent known only from events (the lead, or anything that uses `mc event`) turns `idle` 30 minutes after its last one, and leaves the floor after 30 more. One that is `waiting` stays.

`scripts/mc-stuck.sh` prints the same list for a script or a lead agent, one tab-separated line per stuck worker (ID, role, model, minutes, reason, title). It exits `0` when nobody is stuck, `1` when somebody is, and `2` when the dashboard cannot be read. It needs `curl` and `python3`, and warns on stderr, with one line for each, when Orca's list of workers or their activity could not be read for a while, because somebody stuck may then be missing. It warns in the same way, with the same exit code, when the list does not cover every run or does not say what it covers. Run it in the project directory or set `MC_REPO`.

### Automatic Lead Session Presence (Claude Code / Hooks)

Add to `.claude/settings.local.json` in your project:

```json
{
  "hooks": {
    "UserPromptSubmit": [
      { "hooks": [ { "type": "command", "command": "mc presence working", "timeout": 5 } ] }
    ],
    "Stop": [
      { "hooks": [ { "type": "command", "command": "mc presence waiting", "timeout": 5 } ] }
    ]
  }
}
```

### Preview Without Live Agents

```sh
mcfake --reset
mc serve
```

Or click **Preview busy office** directly in the Office view — each theme has its own realistic busy preview cast.

## Project Config (`mission-control/config.json`)

```json
{
  "name": "MyProject",
  "theme": "unreal-game",
  "editorHost": "Unreal Editor",
  "addr": "127.0.0.1:7777",
  "orcaRun": "",
  "defaultLeadAgent": "lead",
  "defaultLeadRole": "executive",
  "defaultLeadModel": "claude",
  "compute": {
    "enabled": false,
    "name": "Local Rack",
    "modelPrefixes": ["local/", "ollama/", "vllm/"]
  }
}
```

### Local Compute

The **Compute** tab and the rack in the Office count the workers that run on your own hardware: every working agent whose model starts with one of `compute.modelPrefixes` takes a slot. This needs no set-up. Three more settings are optional and have no default:

| Setting | Meaning |
|---|---|
| `slots` | how many workers the rack serves at once; without it the pages show the number in use and no total |
| `contextBudget` | how many tokens of context the rack holds for all workers together; without it there is no total either |
| `command` | a status command that says what the rack runs now; it does not run while `enabled` is `false`, which is what `mc init` writes. Without a command the Compute tab says that none is configured |

To add a status command to a project that `mc init` set up, change `enabled` as well as adding `command` (`mc init --enable-compute` writes `true` from the start, but names no command):

```json
"compute": {
  "enabled": true,
  "name": "Local Rack",
  "command": "/usr/local/bin/rack-status",
  "slots": 4,
  "contextBudget": 500000,
  "modelPrefixes": ["local/"]
}
```

The status command is a program or script of your own: a name on the `PATH` or an absolute path, and nothing else, because it is started without a shell and without arguments. The dashboard runs it at the start and then every three minutes, so it must only read. It is stopped when it takes longer than three minutes.

**`mc serve` runs the program that `compute.command` names, and that name comes from the project's config file** (`mission-control/config.json` or `.mission-control.json`). So a config file written by somebody else can make `mc serve` run a program on your machine, with your rights. Look at `compute` in it before you start the dashboard in a repository that is not yours, or use `mc serve --no-compute`. When a command is going to run, `mc serve` says which one in a line at the start.

The command exits with `0` and prints two lines on stdout:

```text
mode: day shift
model: coder-32b
```

The text goes up to the end of the line and is shown as it is; `mode` is whatever you call the state of the rack. Upper and lower case of the two names do not matter, the first line of each counts, also when it has no text, and other lines are ignored. If one of the two is missing or empty it is shown as unknown. If neither has a text, or the command fails, the tooltip of the `compute` source in the header has the error at once. The source is stale, and listed under what needs attention, when the last good answer is nine minutes old, or at once when there has not been one.

`"enabled": false` (or leaving out `command`), and `mc serve --no-compute`, mean that no command runs. There is no `compute` source then, so nothing can become stale, and the workers are still counted. In a config file without `enabled`, a `command` runs.

## Security & Public-Repo Safety

See [SECURITY.md](SECURITY.md) for the full threat model and checklist. In short:
- Read-only HTTP API (`GET`/`HEAD` only, `405` on all other methods).
- `mc serve` runs one program that a config file can name: `compute.command`. Check it before you use a config file from somebody else (see [Local Compute](#local-compute)).
- Localhost-only by default (`127.0.0.1:7777`), strict CSP (`default-src 'self'`), `X-Frame-Options: DENY`, zero `innerHTML`, zero external CDNs.
- Runtime logs and events live in `mission-control/data/` (gitignored); lock files live in `~/.orca-mission-control/locks`, outside every checkout.

## Development & Tests

```sh
go build ./...
go vet ./...
go test -race ./...
```
