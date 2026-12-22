---
name: orca-app-dev
description: >-
  Multi-agent full-stack application development workflow for Orca Mission Control
  (`app-dev` theme). Use when coordinating backend API/data workers, frontend/UX
  engineers, design systems, staging preview locks, and E2E/browser QA across Orca
  workers for web, mobile, or desktop applications.
---

# Application Development Studio Workflow (Orca Mission Control)

Use this skill for web, desktop, or mobile application repositories configured with `mc init --theme app-dev`.

## Studio Roles

Use role IDs from `mission-control/roles.json`:
- **Product HQ (`prod-lead`, `pm`)**: architecture, API/schema contracts, task decomposition, and final PR sign-off.
- **Platform & API (`be-lead`, `be-api`, `be-data`, `be-auth`, `be-tools`)**: HTTP/RPC endpoints, database schemas & migrations, auth/billing/webhooks, background jobs, CLIs/SDKs.
- **QA & Release (`qa-lead`, `qa-build`, `qa-e2e`, `qa-pr`, `qa-perf`)**: review-and-fix loop, unit/integration CI, Playwright/browser E2E flows, PR review, Core Web Vitals & accessibility checks.
- **Design & UX Studio (`fe-lead`, `fe-ui`, `fe-design`, `fe-review`)**: frontend architecture, pages/forms/views, design tokens & components, visual screenshot reviews across desktop and mobile viewports.

## Exclusive Environment Lock Discipline

1. **Shared Staging / Preview Rig (`--name editor`)** — acquire before running destructive database migrations on a shared staging DB, mutating shared preview deployments, or driving an exclusive local browser/mobile simulator session:
   ```sh
   mc lock acquire --name editor --holder <agent-id> --item <id> --text "Staging migration + checkout smoke test"
   mc lock release --name editor --holder <agent-id>
   ```
2. **Heavy E2E / Build Suites (`--name commandlet`)** — acquire before running full browser matrix suites or heavyweight production builds on a shared workstation:
   ```sh
   mc lock acquire --name commandlet --holder <agent-id> --item <id> --text "Playwright full E2E matrix"
   mc lock release --name commandlet --holder <agent-id>
   ```

Run `mc lock beat --name <lock> --holder <agent-id>` every few minutes while you hold a lock: one that goes silent (10 minutes for `editor`, 45 for `commandlet`) is free for the next agent. If `beat` exits with `4`, stop: you no longer hold it. Scripts use `acquire --no-renew`. The locks are shared by all checkouts on the machine. If `acquire` exits with `3`, or `mc lock` warns about a held lock in the old folder, do not start: ask its holder first.

## Parallel Full-Stack Pipeline

1. **Contract First**: Lock down shared types, OpenAPI/GraphQL/JSON schemas, and database migration specs before fanning out workers.
2. **Disjoint Parallel Dispatch**: Give each backend and frontend worker non-overlapping file ownership:
   ```sh
   mc dispatch --role be-api --model <worker-model> \
     --title "Webhook idempotency endpoint" --spec-file specs/APP-44.md --item APP-44
   mc dispatch --role fe-ui --model <worker-model> \
     --title "Responsive settings view" --spec-file specs/APP-45.md --item APP-45
   ```
3. **Automated + Visual QA**:
   - Run typecheck, lint, unit tests, and E2E tests; report status via `mc event --type build --level pass|fail --text "..."`.
   - For UI changes, verify desktop and narrow/mobile viewports with live browser checks or screenshots before approval.
4. **Security & Privacy Check**:
   - Verify auth/authorization checks on new endpoints, parameterized queries, no `innerHTML` XSS sinks, and zero hardcoded secrets.

## Verification

- All unit, typecheck, lint, and E2E checks pass cleanly.
- Staging/commandlet locks are released and `mc event --type review --level pass` records the final review verdict.
