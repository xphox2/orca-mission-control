# Security Policy & Public-Repo Safety

Orca Mission Control is designed to be safe to publish as open-source software without exposing private infrastructure, credentials, or project data.

## Architecture & Security Model

1. **Zero embedded secrets or project data**:
   - No API keys, SSH keys, tokens, private IP addresses, or internal hostnames live in this repository.
   - All live runtime artifacts (`events.jsonl`, logs, PID files, `listen-addr`) live inside each project's `mission-control/data/` directory, which is gitignored (`*` / `!.gitignore`).
   - Lock files live in `~/.orca-mission-control/locks` (or `MC_LOCK_DIR`), outside every checkout. They hold the holder's agent ID, the item and the text given to `mc lock`, and are readable by other users of the machine: no secrets in them. A lock token only tells two runs apart; it is not a credential.
   - The locks are advisory. They keep cooperating agents of one user apart; any program of that user can change or delete the files. Other users cannot write there with the default permissions (folder `0755`, files `0644`). If you set `MC_LOCK_DIR`, choose a folder that only you can write to. An `mc` before 0.3.1 kept its locks in each project's `mission-control/data/locks`; this one looks there only for the project it runs in, so an old `mc` in another checkout is not noticed. Outside a project it cannot look at all: `mc lock acquire` says so on stderr and goes on.
2. **Strictly read-only HTTP surface**:
   - `mc serve` exposes only `GET` and `HEAD` routes (`/`, `/api/state`, `/api/stream`, `/api/health`). Every other HTTP method returns `405 Method Not Allowed`.
   - The server never mutates git, GitHub, Orca, or project source files.
3. **Browser hardening**:
   - Every response sets `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, and `Content-Security-Policy: default-src 'self'; style-src 'self' 'unsafe-inline'`.
   - Zero external CDNs, fonts, scripts, or images.
   - All DOM nodes are constructed via `textContent` (`MC.h`); `innerHTML` is prohibited and actively rejected by the DOM test harness.
4. **Localhost-only by default**:
   - `mc serve` binds to `127.0.0.1:7777` by default.
   - Binding to a non-loopback address (`0.0.0.0`) emits an explicit warning because the dashboard exposes project plan items, agent titles, and event logs without authentication. Never expose `mc serve` directly to the public internet; use localhost or a private VPN/SSH tunnel.
5. **No shell interpolation**:
   - External commands (`orca`, `git`, `gh`, compute status command) are invoked via `exec.Command` argument arrays — never through `sh -c`.
6. **The config file of a project can name a program to run**:
   - `mc serve` runs the program named by `compute.command` in the project's `mission-control/config.json` or `.mission-control.json`, with the rights of the user who started it. **A config file from somebody else can therefore make `mc serve` run a program**, also one that lies in the same repository. `mc serve` looks for the file upward from the directory it is started in.
   - It runs only when `compute.command` is set and `compute.enabled` is not `false`: at the start of `mc serve` and then every three minutes. There is no default command, and `mc init` writes `"enabled": false`. In a file without `enabled` a command does run.
   - It is started without a shell and without arguments; the whole value is the name of the program. It is stopped after three minutes; programs that it started itself and left behind are not.
   - Its output is only parsed for the lines `mode:` and `model:`. These two texts, and its error output when it fails, are shown as text, never as markup, and nothing in them is executed.
   - `mc serve` names the command in one line at the start, before it is run. In a repository you do not trust, read the config file first or use `mc serve --no-compute`.

## Checklist Before Publishing Your Own Fork or Project

- Keep `mission-control/data/` in `.gitignore` (created automatically by `mc init`).
- Never put credentials, tokens, or secret keys inside `mc event --text`, `mc dispatch --title`, or `mission-control/config.json`.
- Before you run `mc serve` with a config file from somebody else, look at `compute.command`: it names a program that will run. If you publish a project with one, say what it does.
- Keep `addr` set to `127.0.0.1:<port>` unless you intentionally want LAN visibility on a trusted network.
