#!/usr/bin/env bash
# List stuck agents from the running Mission Control dashboard (read-only).
#
# Prints one tab-separated line per stuck agent:
#   <id>	<role>	<model>	<minutes>m	<reason>	<title>
# Prints nothing when no agent is stuck. Needs curl and python3.
#
# Exit codes:
#   0  no agents are stuck
#   1  one or more agents are stuck (printed to stdout)
#   2  the dashboard cannot be reached or returned invalid JSON, or python3
#      does not work
#
# A warning on stderr says when the dashboard has had no news from Orca for a
# while, of the workers or of their terminals: somebody stuck may then be missing
# from the list. There is one line for the workers and one for their terminals.
# Other sources that are late (git, the tracker) are not mentioned. One more line
# says when the list of workers does not cover every run: the workers of other
# runs are not seen then.
#
# Run it from inside the project directory (or pass MC_REPO). The address is
# found as mc-daemon.sh finds it:
#   MC_ADDR, else first line of $MC_DATA/listen-addr, else 127.0.0.1:7777.
#   Wildcard listen addresses (0.0.0.0:PORT, [::]:PORT) map to 127.0.0.1:PORT.
set -euo pipefail

REPO="${MC_REPO:-$(pwd)}"
DATA="${MC_DATA:-$REPO/mission-control/data}"
ADDR="${MC_ADDR:-}"
if [ -z "$ADDR" ] && [ -s "$DATA/listen-addr" ]; then
  ADDR="$(head -n 1 "$DATA/listen-addr" | tr -d '[:space:]')"
fi
ADDR="${ADDR:-127.0.0.1:7777}"
ADDR="${ADDR#http://}"
case "$ADDR" in
  0.0.0.0:*) LOCAL_ADDR="127.0.0.1:${ADDR##*:}" ;;
  \[::\]:*) LOCAL_ADDR="127.0.0.1:${ADDR##*:}" ;;
  *) LOCAL_ADDR="$ADDR" ;;
esac

# On a Mac without the Command Line Tools python3 is there but only fails.
if ! python3 -c "" >/dev/null 2>&1; then
  echo "mc-stuck: python3 is needed to read the dashboard's answer" >&2
  exit 2
fi

URL="http://${LOCAL_ADDR}/api/state"
if ! BODY="$(curl -fsS -m 5 "$URL" 2>/dev/null)"; then
  echo "mc-stuck: cannot reach dashboard at $URL" >&2
  exit 2
fi

printf '%s' "$BODY" | python3 -c '
import json
import re
import sys
from datetime import datetime, timezone

def parse_ts(val):
    if not val or not isinstance(val, str):
        return None
    s = val.strip()
    if not s:
        return None
    if s.endswith("Z"):
        s = s[:-1] + "+00:00"
    # Go writes up to nine digits and leaves trailing zeros out; Python 3.9
    # reads only three or six.
    s = re.sub(r"\.(\d+)", lambda m: "." + (m.group(1) + "000000")[:6], s)
    try:
        dt = datetime.fromisoformat(s)
    except ValueError:
        return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    if dt.year <= 1970:
        return None
    return dt

def clean(val, fallback="-"):
    if not val:
        return fallback
    # Titles come from other agents: no control characters into the terminal.
    s = "".join(c if c.isprintable() else " " for c in str(val))
    s = " ".join(s.split())
    return s if s else fallback

try:
    snap = json.load(sys.stdin)
    if not isinstance(snap, dict):
        raise ValueError("snapshot is not a JSON object")
    # Something else on that port must not read as "nobody is stuck".
    if "agents" not in snap or "generatedAt" not in snap:
        raise ValueError("not a Mission Control snapshot")
except Exception as exc:
    sys.stderr.write(f"mc-stuck: invalid dashboard response: {exc}\n")
    sys.exit(2)

now = parse_ts(snap.get("generatedAt")) or datetime.now(timezone.utc)
since_by_id = {}
for att in snap.get("attention") or []:
    if isinstance(att, dict) and att.get("kind") == "agent" and att.get("ref"):
        ts = parse_ts(att.get("since"))
        if ts is not None:
            since_by_id[att["ref"]] = ts
    if isinstance(att, dict) and att.get("kind") == "stale" and att.get("ref") in ("orca", "orca-activity"):
        sys.stderr.write("mc-stuck: " + clean(att.get("text")) + "\n")

for src in snap.get("sources") or []:
    if isinstance(src, dict) and src.get("name") == "orca" and src.get("note"):
        sys.stderr.write("mc-stuck: the list of workers: " + clean(src.get("note")) + "; stuck workers of other runs may be missing\n")

rows = []
for a in snap.get("agents") or []:
    if not isinstance(a, dict) or not a.get("stuck"):
        continue
    aid = clean(a.get("id"))
    role = clean(a.get("role"))
    model = clean(a.get("actualModel") or a.get("model"))
    reason = clean(a.get("stuckReason"), "stuck")
    title = clean(a.get("title"))
    since = since_by_id.get(a.get("id")) or parse_ts(a.get("updated")) or parse_ts(a.get("started"))
    if since is not None:
        mins = max(0, int((now - since).total_seconds() // 60))
        mins_str = f"{mins}m"
        sort_key = (since.timestamp(), aid)
    else:
        mins_str = "?m"
        sort_key = (float("inf"), aid)
    rows.append((sort_key, f"{aid}\t{role}\t{model}\t{mins_str}\t{reason}\t{title}"))

if not rows:
    sys.exit(0)

rows.sort(key=lambda r: r[0])
for _, line in rows:
    print(line)
sys.exit(1)
'
