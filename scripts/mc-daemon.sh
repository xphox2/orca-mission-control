#!/usr/bin/env bash
# Portable daemon helper for Orca Mission Control.
# Run from inside any Orca / Unreal Engine project directory (or pass MC_REPO):
#
#   mc-daemon.sh start   [--orca-run RUN_ID] [--addr ADDR]
#   mc-daemon.sh stop
#   mc-daemon.sh restart [--orca-run RUN_ID] [--addr ADDR]
#   mc-daemon.sh status
set -euo pipefail

MC_BIN="${MC_BIN:-$(command -v mc || true)}"
if [ -z "$MC_BIN" ]; then
  echo "mc-daemon: 'mc' binary not found in PATH (install Orca-Mission-Control first)" >&2
  exit 1
fi

REPO="${MC_REPO:-$(pwd)}"
DATA="${MC_DATA:-$REPO/mission-control/data}"
ADDR="${MC_ADDR:-}"
if [ -z "$ADDR" ] && [ -s "$DATA/listen-addr" ]; then
  ADDR="$(head -n 1 "$DATA/listen-addr" | tr -d '[:space:]')"
fi
ADDR="${ADDR:-127.0.0.1:7777}"
case "$ADDR" in
  0.0.0.0:*) LOCAL_ADDR="127.0.0.1:${ADDR##*:}" ;;
  \[::\]:*)  LOCAL_ADDR="127.0.0.1:${ADDR##*:}" ;;
  *)         LOCAL_ADDR="$ADDR" ;;
esac
mkdir -p "$DATA"
PIDFILE="$DATA/server.pid"
LOGFILE="$DATA/server.log"

running() {
  [ -f "$PIDFILE" ] || return 1
  local pid
  pid="$(cat "$PIDFILE" 2>/dev/null || true)"
  [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null && ps -p "$pid" -o command= 2>/dev/null | grep -q -- "mc serve"
}

cmd="${1:-status}"; shift || true
case "$cmd" in
  start)
    if running; then
      echo "server: already running (pid $(cat "$PIDFILE")) on http://$LOCAL_ADDR"
      exit 0
    fi
    : > "$LOGFILE"
    nohup "$MC_BIN" serve --addr "$ADDR" --repo "$REPO" "$@" >> "$LOGFILE" 2>&1 &
    pid=$!
    echo "$pid" > "$PIDFILE"
    for _ in $(seq 1 40); do
      if curl -fsS -m 1 "http://$LOCAL_ADDR/api/health" >/dev/null 2>&1; then
        echo "server: started (pid $pid) -> http://$LOCAL_ADDR (repo $REPO)"
        grep -i 'warning' "$LOGFILE" >&2 || true # nobody reads the log of a server that runs
        exit 0
      fi
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.25
    done
    echo "server: failed to become healthy on http://$LOCAL_ADDR" >&2
    tail -n 20 "$LOGFILE" >&2 || true
    kill "$pid" 2>/dev/null || true
    rm -f "$PIDFILE"
    exit 1
    ;;
  stop)
    if running; then
      pid="$(cat "$PIDFILE")"
      kill "$pid" 2>/dev/null || true
      for _ in $(seq 1 50); do
        kill -0 "$pid" 2>/dev/null || break
        sleep 0.1
      done
      rm -f "$PIDFILE"
      echo "server: stopped"
    else
      rm -f "$PIDFILE"
      echo "server: not running"
    fi
    ;;
  restart)
    "$0" stop || true
    "$0" start "$@"
    ;;
  status)
    if running; then
      echo "server: running (pid $(cat "$PIDFILE"))"
    else
      echo "server: not running"
    fi
    curl -s -m 3 "http://$LOCAL_ADDR/api/health" 2>/dev/null && echo || echo "dashboard not answering on http://$LOCAL_ADDR"
    ;;
  *)
    echo "usage: $0 start|stop|restart|status [--orca-run RUN_ID]" >&2
    exit 2
    ;;
esac
