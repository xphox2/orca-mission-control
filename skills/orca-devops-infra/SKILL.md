---
name: orca-devops-infra
description: >-
  Multi-agent infrastructure, cloud, security, and SRE workflow for Orca Mission
  Control (`devops-infra` theme). Use when coordinating Terraform/IaC plans,
  networking, Kubernetes rollouts, CI/CD pipelines, security audits, change-window
  locks, and SLO verification across Orca workers.
---

# Infrastructure & Ops Command Workflow (Orca Mission Control)

Use this skill for cloud, networking, Kubernetes, CI/CD, and security operations repositories configured with `mc init --theme devops-infra`.

## Ops Roles

Use role IDs from `mission-control/roles.json`:
- **Incident Command (`ops-lead`, `ops-pm`)**: change-window approvals, architecture sign-off, rollback plans, postmortems.
- **Infrastructure Bay (`infra-lead`, `infra-iac`, `infra-net`, `infra-k8s`, `infra-ci`)**: Terraform/OpenTofu/Pulumi modules, VPC/firewall/TLS/DNS, Kubernetes/container rollouts, CI/CD runners.
- **SRE & Reliability (`sre-lead`, `sre-obs`, `sre-chaos`, `sre-pr`)**: SLOs, metrics/logging/alerts, backup/restore and failover drills, blast-radius change review.
- **Security & Audit (`sec-lead`, `sec-iam`, `sec-audit`, `sec-supply`)**: threat modeling, least-privilege IAM, secret scanning, CIS hardening, SBOM/CVE supply-chain review.

## Change-Window Lock Discipline (Mandatory)

Never allow concurrent mutations against live cloud state or production clusters:

1. **Cluster / State Mutation Lock (`--name editor`)** — required before running `terraform apply`, Kubernetes rollouts, firewall/DNS cutovers, or database failovers:
   ```sh
   mc lock acquire --name editor --holder <agent-id> --item <id> --text "Prod canary rollout + rollback watch"
   # ... apply and verify SLOs ...
   mc lock release --name editor --holder <agent-id>
   ```
2. **Load / Chaos / Backup Verification Lock (`--name commandlet`)** — required before running load generators, failover drills, or heavy cluster scans:
   ```sh
   mc lock acquire --name commandlet --holder <agent-id> --item <id> --text "Staging failover & restore drill"
   mc lock release --name commandlet --holder <agent-id>
   ```

Run `mc lock beat --name <lock> --holder <agent-id>` every few minutes while you hold a lock: one that goes silent (10 minutes for `editor`, 45 for `commandlet`) is free for the next agent. If `beat` exits with `4`, stop: you no longer hold it. Scripts use `acquire --no-renew`. The locks are shared by all checkouts on the machine. If `acquire` exits with `3`, or `mc lock` warns about a held lock in the old folder, do not start: ask its holder first.

## Safe Infrastructure Pipeline

1. **Read-Only Audit & Plan First**: Always produce a dry-run (`terraform plan`, `kubectl diff`, policy/lint checks) and inspect the exact blast radius (`add` / `change` / `destroy`) before requesting approval.
2. **Dispatch Dry-Run & Hardening Workers**:
   ```sh
   mc dispatch --role infra-iac --model <worker-model> \
     --title "Zero-downtime ingress module update" --spec-file specs/OPS-21.md --item OPS-21
   mc dispatch --role sec-audit --model <reviewer-model> \
     --title "Least-privilege IAM review for OPS-21" --spec-file specs/OPS-21-sec.md --item OPS-21
   ```
3. **Human Gate for Destructive or Production Applies**:
   - Post an explicit question (`mc event --type question --level warn --text "Approve prod apply: 2 add, 1 change, 0 destroy"`) whenever a change touches production, deletes resources, or alters IAM/network boundaries.
4. **Secret Hygiene**:
   - Never commit `.tfvars` secrets, kubeconfigs, private keys, tokens, or raw Terraform state files.
   - Redact sensitive outputs before posting to `mc event`.

## Verification

- Validate IaC (`terraform validate`, `tflint`, policy checks) and log the result with `mc event --type build --level pass`.
- Confirm post-deploy health checks and SLO error budgets stay green before releasing the change-window lock.
