# Changelog

This repository starts with version 0.3.3. The entries below it describe the versions before, whose source is not in the history here; they are kept because they explain how the program behaves. "Before 0.3.1" and the like matter only if you still have a copy of such a version.

## 0.3.4 — 2026-12-22

No worker stays on screen unnoticed, and follow-up work counts as a new job.

### Stuck workers

- New reason "no news", given after an hour, for example "no news for 1h 20m": nothing new from or about the worker for that long, and no other reason can be told, for example because it has no terminal or its activity cannot be read. Such a worker used to stay on screen for ever as if all were well. It may still be at work, so look before you stop it. While Orca cannot list any workers, no time counts and the time in the reason stands still.
- A worker that Orca cannot call live is now also reported when it stops without reporting or goes silent.
- An agent that called itself idle, but whose terminal hangs at work, is reported as silent.
- Follow-up work on a finished worker is a new job, also when Orca cannot call the worker live or only an event shows it. Either way it counts as working, also for the compute slots, and the stuck rules hold for it. The same outcome as before ends it, once Orca has listed the new job as unfinished; until then that outcome is taken for the end of the job before. Such a worker used to stay on screen as working for ever and keep its slot. The counter of finished jobs counts both jobs.
- A row in Orca's list that gives no state for a finished worker is not a new job: the worker stays finished and its job is counted once.
- A finished worker that reports `idle` leaves the screen like any other.

### Lists that do not cover every run

- Orca's list of workers counts as covering every run only when all of its pages say so. When they do not agree, or do not say what they cover, the `orca` source says "not every run", and no worker is called missing because of such a list. A list that cannot be read in full does not take the note away; when the pages that were read show a restriction, the note names that one.
- A list that is narrower than the one before no longer makes the workers of other runs look gone; their activity is marked "(last known)". A list of one run still shows that a worker of that run is missing, if Orca names the run, or if the dashboard asked for that run and Orca names no scope.
- When the list becomes wider, old failures that it shows for the first time are not announced as new.
- `scripts/mc-stuck.sh` warns on stderr when the list does not cover every run, or does not say what it covers. Its exit codes are the same.

### Other

- An agent that is not an Orca worker, such as the lead, shows the time of its last event instead of "activity unknown".
- When a command leaves a child process behind and its JSON output breaks off in the middle of a line, that is an error of the source and not an answer. Plain text is taken as it is.

### Known limit

- Follow-up work on a finished worker is not seen when the worker ended by its own "done" report and Orca never named the task as over. Such a worker stays "done" and takes no compute slot until an event or a row of Orca's list shows it at work. This was so before 0.3.4 as well. Start a new worker for new work, and the dashboard is exact.

## 0.3.3 — 2026-12-21

A compute panel that assumes nothing about your hardware, and a plain word about the program it can run.

**If you have a copy of an earlier version:** look at `compute` in the `config.json` of your projects. Keep `command`, `slots` and `contextBudget` only if the values are your own, because `mc init` used to fill them in. A status command must print the two lines described below. Scripts find the panel under `compute` in `/api/state`.

### Compute panel

- A status command runs only when `compute.command` names one and `compute.enabled` is not `false`. There is no default command. Without one the Compute tab says that none is configured; that is not an error, and no source becomes stale.
- The command prints `mode: <text>` and `model: <text>`. Each may be any text. The first line of each counts, also when it is empty, which is shown as unknown. The README has the settings and the format.
- `compute.slots` and `compute.contextBudget` have no default. Until you set them the pages show what is in use, without a total. When more is in use than you set, the Compute tab says "over capacity".
- New field `computeStatus` of `project` in `/api/state`: `on`, `off` (a command is configured and switched off) or `none`.
- "Preview busy office" shows the rack as your project has it set up: with a status command, without one, or with one that is switched off.

### Security

- `mc serve` runs the program that `compute.command` in the project's config file names, so a config file from somebody else can make it run a program. This was so before and is now written down in the README and in `SECURITY.md`. The program is started without a shell and without arguments, and is stopped after three minutes; its output is only read as text.
- `mc serve` names that command in one line at the start. `mc serve --no-compute` leaves it out.

### Commands and skills

- The help of `mc init --enable-compute` says what it does: it lets a status command run, and names none.
- The Unreal skill speaks of an editor connector and an asset ledger in general, and leaves their names to the project.

## 0.3.2 — 2026-12-21

Locks of an older `mc` are respected, and fewer false or missed reports of stuck workers.

### Locks

- `mc lock acquire` refuses a lock that an `mc` before 0.3.1 still holds in the project's old folder (`mission-control/data/locks`), with exit code 3 as for any held lock. The message names the file and how to release it: with the old `mc`, or by deleting the file once its holder is known to be gone. Until now it only warned and took the lock. An expired old lock is reported and does not stop anybody; a damaged one stops `acquire` with exit code 1. Other checkouts are not searched, and an old `mc` still does not see the new locks: keep updating every copy.
- Outside a project the old folder is not known, so `mc lock acquire` cannot refuse a lock that is held there. It says so in one line on stderr and goes on; a lock held in the new folder is refused as always. Run it in the project or pass `--repo` while an old `mc` is still in use.
- `mc lock status` outside a project prints a similar line on stderr, also with `--json`. It printed nothing there before; stdout is the same.
- `mc lock status` prints one line per lock on stdout; the lines about the old folder moved to stderr.
- `oldLocation` in `mc lock status --json` also has old locks that have expired (`"expired": true`) and files that cannot be read (`"error"`). It used to be left out when no old lock was held. A script that took every entry for a held lock must check `expired`.

### Commands

- `--help` and `-h` print the usage on stderr and exit with 2 for `mc` itself and for every command and subcommand. Before, `mc themes --help`, `mc skills list --help` and `mc version --help` ignored it and exited with 0, and the others exited with 1, except the `mc lock` commands. `themes`, `skills list` and `version` now also refuse flags they do not know.

### Stuck workers

- After Orca could not be reached for a while, healthy workers are no longer called silent on an answer from before.
- A worker that gets a terminal which had another job before, or follow-up work, is not called "stopped without reporting" because the turn of the earlier job ends.
- New reason "terminal no longer listed": Orca lists the worker as unfinished, but its terminal has been missing for 10 minutes from what Orca says about the terminals. Such a worker was never found. It also covers a terminal that was gone before the dashboard started, counted from the first look at it. Only a full and fresh answer counts, and a terminal that is listed without a state is not missing.
- A worker that Orca cannot call live is found as "not started" too.
- A slow list of workers no longer uses up the time of the other two `orca` commands, which switched off most of the stuck rules. Each now has 3 seconds from the end of the list of workers; one that is still running when the next round begins gets them once more, from the end of that round's list.
- When the activity is slow in every round, the dashboard uses the answer of the round before instead of losing the activity every other time. An answer older than 6 seconds is thrown away.
- An activity answer that was cut short or late, and lacks workers that are not finished, now leads to the warning that stuck workers may be missed. While the list of workers cannot be read, the activity is marked "last known".
- A worker that is stuck as "not started" does not say "starting" as well, and one that is at work when it is first listed does not say it at all.
- The `orca` source says "one run only" when Orca lists the workers of one run. In `/api/state` this is the new field `note` of a source.
- A command that leaves a child process behind no longer holds up its source beyond the time limit.
- Of the workers that Orca drops before they finish, the 100 dropped last stay on screen. The number used to grow until the dashboard was restarted.

### Cloud agents

- A model counts for Ollama Cloud or Antigravity only when that name is a whole part of the identifier: `my-ollama-cloud-proxy/x` does not. A tag may follow, as in `ollama-cloud:free`.

## 0.3.1 — 2026-12-21

The dashboard shows what workers really do, and locks can be relied on.

**If you have an `mc` before 0.3.1:** the lock files moved from each project's `mission-control/data/locks` to `~/.orca-mission-control/locks`. Update every copy of `mc` on the machine, restart the dashboard, and take locks that are held now again: an old `mc` and a new one do not honour each other's locks. The new one warns, in `mc lock`, in `mc serve` and in `mc lock status`, while the project's old folder still has a lock file; once nobody uses an old `mc`, delete the `.json` files there.

`track --by` and `TRACK_ROLE` call the role of the lead `lead`.

### Office and Org views

- A finished or failed worker leaves the floor after 30 seconds instead of 30 minutes. Failed looks different from done, and the Office toolbar counts both for the last hour. The server counts them, so a busy feed does not lower the number; jobs that ended before the dashboard started are not in it. The feed has a line for each, also when the worker itself never reported its end.
- A stuck worker stays, is marked, and is listed under "Needs help" with the reason: waiting for permission, waiting for an answer, blocked, not started, stopped without reporting, no longer listed by Orca, or silent. The one stuck longest comes first, there and in the full-screen callout.
- A new worker shows "starting" until its first turn, and is stuck as "not started" after 10 minutes.
- Each worker shows how long ago it last produced output, and the model it really runs on ("asked for X, running Y").
- New panel of cloud agents per provider, in the Office and on the Compute tab. It goes by the model really running; models with one of your `compute.modelPrefixes` are not counted.
- The Org view shows both locks with the time they expire.
- The Office page can be used by keyboard: a control keeps the focus when the page updates, the theme selector included. Full-screen mode has a callout for stuck workers and says when the connection is lost, `Escape` works with a checkbox focused, and holding `F` no longer flickers between the modes.
- The badge of the workstation holder names the workstation of the theme; it said "UE5" in all of them.
- The marks for stuck workers and the connection use the colours of the chosen theme.
- All of this works in every theme, and "Preview busy office" shows one of each.

### Workers

- Orca's own state decides whether a worker is working. A finished worker whose terminal is still open no longer counts as working or takes a compute slot, and a late event does not bring it back.
- All workers are read, not only the newest 100. A worker is "no longer listed" only after two complete lists without it.
- A worker with an unanswered question shows as waiting.
- A worker that gets follow-up work after it left comes back to its desk with its role, title and tokens. A late token count or note does not bring it back.
- An agent known only from events, such as the lead, is idle after 30 minutes without one and leaves after another 30.
- When Orca's activity cannot be read, the last known activity stays, marked "last known", nobody becomes stuck because of it, and after a while the dashboard says that stuck workers may be missed.
- After a restart of the dashboard, failures from before are not shown as new.
- The three `orca` commands run side by side. The ones for titles and activity get 3 seconds each; a slow one holds up the list of workers by half a second at most; its answer is used the next time.
- Lists in `/api/state` are `[]` when empty, never `null`. New: `finishedLastHour`.

### Locks

- One pair of locks per machine, shared by all checkouts. `MC_LOCK_DIR` moves the folder.
- Every `mc lock` command works from any directory. Without a project it changes the lock and says that no event was written.
- `mc lock status` also shows locks in the old folder (`oldLocation` in the JSON).
- `mc lock acquire --no-renew` refuses a lock that the same agent ID already holds; `--token` tells two runs of one agent apart.
- A lock file that is damaged or incomplete is an error, never a free lock.
- The dashboard shows the expiry of the latest `beat`, not of the first `acquire`.
- A stray word on the command line of `mc lock` or `mc event` is an error; the flags after it used to be ignored silently. `mc event` now exits with 2 for a usage error, as `mc lock` does. `--ttl 0` is refused.
- `mc lock status --json` has the fields the dashboard shows (`expires`, not `ttlSeconds`).
- On a system without file locks (Windows) `mc lock` fails instead of pretending to lock.

### Scripts

- New `scripts/mc-stuck.sh` lists stuck workers: exit code 0 for none, 1 for some, 2 when the dashboard cannot be read or `python3` does not work. It warns when the activity of the workers is not known.
- `scripts/mc-daemon.sh start` prints the warnings of the server it started.

## 0.3.0 — 2026-12-21

First version.

- One Go binary, `mc`, with a read-only dashboard on localhost: Office, Org chart, Board, Live feed, Pipeline, Plan and compute views.
- Four studio themes, each with its own roster: `unreal-game`, `reverse-engineering`, `app-dev`, `devops-infra`.
- `mc init`, `mc serve`, `mc dispatch`, `mc presence`, `mc event`, `mc lock`, `mc themes` and `mc skills`.
- Five bundled agent skills.
- `mcfake` writes demo data, `track` keeps a project plan, `scripts/mc-daemon.sh` runs the dashboard in the background.
