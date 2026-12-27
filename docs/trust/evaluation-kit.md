<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Evaluation kit

The Olivares AI evaluation kit is a buyer-operated proof-of-value package for
platform engineering, security, compliance and procurement teams. It takes an
evaluator from the shortest verified product path through a structured assessment
and a decision-ready results report. The kit exercises the real binary; the demo
estate supplies synthetic data, while the engine, enforcement and audit trail remain
the production code paths.

## Order of use

1. [Quickstart](../../docs-site/src/content/docs/start/quickstart.md): install Olivares AI
   Community on a server, open the console from another computer, create the first
   administrator, connect a provider and start a session.
2. [Adopter checklist](./adopter-checklist.md): record the operational path from
   install to the first drift finding (Olivares AI Engineer), first deny and first
   verified evidence export (Olivares AI Business).
3. [Evaluation guide](./evaluation-guide.md): execute the phased proof of value and
   retain evidence for every numbered criterion.
4. [Evaluation report template](./evaluation-report-template.md): record results,
   findings, measured time-to-hero and the procurement verdict.

## Prerequisites

| Requirement | Evaluation baseline |
|---|---|
| Hardware | 2 CPU cores and 4 GB RAM |
| Operating system | Linux amd64 or arm64 |
| Go | 1.27.5 or later when building from source |
| Task | [taskfile.dev](https://taskfile.dev), used as the build runner |
| pnpm | Required for the embedded web console build |
| Operator tooling | A shell with `curl` and Python 3 for the quickstart commands |

Optional tooling and infrastructure depend on evaluation scope: `cosign` for release
signature verification, Docker for the container path, and Postgres for HA topology
evaluation. There is no self-serve paid trial license. Olivares AI Community is free open
source (AGPL-3.0) for a full self-hosted evaluation, and an organization that evaluates
Olivares AI Engineer or Olivares AI Business can write to `enterprise@olivares.ai` to
discuss an evaluation arrangement. [Editions](../editions.md) places each capability.

## Expected duration

Record the time that the adopter path takes in your environment. The complete evaluation guide is structured as a 10-business-day proof
of value: deployment and supply-chain verification on days 1–2, the governance loop
on days 3–6, and compliance and enterprise readiness on days 7–10.

Do not advance past a failed supply-chain or startup gate without documenting the
blocker. Each later result should point to retained evidence in the completed report.

