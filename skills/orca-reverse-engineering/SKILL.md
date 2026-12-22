---
name: orca-reverse-engineering
description: >-
  Multi-agent reverse engineering lab workflow for Orca Mission Control
  (`reverse-engineering` theme). Use when coordinating static binary/firmware/web
  analysis, dynamic Frida/GDB/Rizin instrumentation, protocol recovery, evidence
  ledgers, and clean-room reconstruction across Orca workers.
---

# Reverse Engineering Lab Workflow (Orca Mission Control)

Use this skill for authorized reverse-engineering, binary analysis, protocol research, and clean-room reconstruction projects configured with `mc init --theme reverse-engineering`.

## Authorization & Safety Boundaries (Non-Negotiable)

- Operate **strictly on authorized targets** (owned software, open-source/research binaries, authorized security engagements, or clean-room interoperability research).
- **Never commit** proprietary target binaries, firmware dumps, captured credentials, session cookies, private keys, or live user PII to version control or Mission Control event logs.
- Keep all live captures, PCAPs, memory dumps, and target artifacts in gitignored directories (`artifacts/`, `mission-control/data/`).

## Lab Roles

Use role IDs from `mission-control/roles.json`:
- **Ops Command (`re-lead`, `re-pm`)**: scope definition, authorization check, unknown/obligation ledger, final synthesis.
- **Static Analysis (`re-static-lead`, `re-binary`, `re-decomp`, `re-protocol`, `re-firmware`, `re-managed`)**: binary layout (ELF/PE/Mach-O), disassembly, decompilation & struct recovery, wire/IPC formats, firmware unpacking, Electron/JS/WASM/APK analysis.
- **Dynamic & Runtime (`re-dyn-lead`, `re-frida`, `re-debug`, `re-device`, `re-verify`)**: Frida instrumentation, GDB/LLDB/Rizin sessions, isolated sandbox/device runs, static-vs-runtime correlation and version diffs.
- **Reconstruction Lab (`re-rec-lead`, `re-reimpl`, `re-tests`, `re-report`)**: clean-room specification, independent implementation, differential fixture parity testing, evidence bundle reporting.

## Exclusive Rig Lock Discipline

Shared analysis hardware and active debug targets cannot be driven by two agents simultaneously:

1. **Interactive Device / Debugger Rig (`--name editor`)** — acquire before attaching GDB/LLDB/Frida to a shared test device, emulator, JTAG rig, or sandbox VM:
   ```sh
   mc lock acquire --name editor --holder <agent-id> --item <id> --text "Frida IPC trace on test device"
   # ... capture trace ...
   mc lock release --name editor --holder <agent-id>
   ```
2. **Heavy Batch Analysis (`--name commandlet`)** — acquire before running long headless decompilation sweeps, firmware extraction, or fuzzing campaigns:
   ```sh
   mc lock acquire --name commandlet --holder <agent-id> --item <id> --text "Batch decompile + differential fuzz"
   mc lock release --name commandlet --holder <agent-id>
   ```

Run `mc lock beat --name <lock> --holder <agent-id>` every few minutes while you hold a lock: one that goes silent (10 minutes for `editor`, 45 for `commandlet`) is free for the next agent. If `beat` exits with `4`, stop: you no longer hold it. Scripts use `acquire --no-renew`. The locks are shared by all checkouts on the machine. If `acquire` exits with `3`, or `mc lock` warns about a held lock in the old folder, do not start: ask its holder first.

## Evidence-First Pipeline

1. **Triage & Static Decomposition**: Dispatch parallel static workers across disjoint modules, binaries, or protocol layers:
   ```sh
   mc dispatch --role re-protocol --model <worker-model> \
     --title "Recover session framing header" --spec-file specs/RE-108.md --item RE-108
   ```
2. **Track Unknowns Explicitly**: Never guess unobserved behavior — log open questions (`mc event --type question --level warn --text "..."`) and close them only with static offsets or runtime trace evidence.
3. **Correlate Static with Runtime**: Cross-check every critical hypothesis (struct sizes, state machines, API contracts) with live traces or differential tests via `re-verify`.
4. **Clean-Room Reconstruction**: Separate analysis notes (specifications, schemas, test vectors) from reimplementation code, and verify behavioral parity with automated differential test suites.

## Verification

- Every resolved finding cites concrete evidence (address/offset, symbol, packet fixture, or runtime trace).
- Differential tests pass and report via `mc event --type build --level pass --text "..."`.
- Rig locks are released and `git status` confirms no binaries, dumps, or secrets are staged.
