<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# MCC-AI crosswalk: the EU model clauses for buying AI

The European Commission publishes model contract clauses that a public body can add when it buys an AI
system. This page says, clause by clause, what Olivares AI gives you, in which edition, and what stays
with the supplier of the AI system.

## The clauses

| Document | For | Contents |
|---|---|---|
| MCC-AI-High-Risk | High-risk AI | 21 articles in sections A to F, annexes A to H |
| MCC-AI-Light | AI that is not high-risk | 15 articles in sections A to C, annexes A to H |

Both are version February 2025. They come with a commentary, in 24 languages, from the
[Public Buyers Community](https://public-buyers-community.ec.europa.eu/communities/procurement-ai/resources/updated-eu-ai-model-contractual-clauses).
They are voluntary: the Commission calls them a working document in progress, and the buyer is responsible
for the use of them. Checked on 2026-12-23.

## Two ways to use this page

- **You buy an AI system from another supplier and run it with Olivares AI.** The clauses bind that
  supplier. Olivares AI gives you your own records, approvals and a way to stop the system.
- **You add the clauses to a contract for Olivares AI.** Olivares AI starts, approves and records AI tools.
  We do not consider it a high-risk AI system in normal use, so MCC-AI-Light is the realistic version. Your
  counsel decides for your case.

## MCC-AI-High-Risk, clause by clause

"Every edition" includes Olivares AI Community. [Editions](../editions.md) places each capability.

| Art. | Clause | What Olivares AI gives you | Edition | Where to check |
|---|---|---|---|---|
| 2 | Risk management system | A suggested risk level for each agent, which a person confirms or changes | Business | `GET /v1/m/compliance/risk` |
| 2 | Risk management system | Security findings about agents and sources | Engineer | `GET /v1/m/security/findings` |
| 3 | Data and data governance | A register of the data sets that you use for your own models | Engineer | `GET /v1/m/models/datasets` |
| 3 | Data and data governance | A bill of materials for each model that you own, and a record of the region where data stays | Business | `GET /v1/m/models/aiboms`, `GET /v1/m/compliance/residency` |
| 4 | Technical documentation and instructions for use | One technical file per AI system in the shape of Annex IV of the AI Act. It marks the sections that you or the supplier must write | Business | `POST /v1/m/compliance/eu-ai-act/annex-iv`, [template](./eu-ai-act-annex-iv.md) |
| 5 | Record-keeping | A signed record in which each entry depends on the one before. No retention schedule deletes it | Every edition | `olivares audit verify` |
| 5 | Record-keeping | Recording of privileged sessions, and an archive of the record in storage that lets nobody change it (WORM) | Business | `GET /v1/m/recording/sessions`, `olivares audit archive verify` |
| 6 | Transparency of the AI system | An inventory of agents, tools and connections, and a model card for each model that you own | Engineer | `GET /v1/m/models/owned-models/{id}/model-card` |
| 6 | Transparency of the AI system | **Not provided:** marks on AI-generated content (Article 50 of the AI Act) | None | Nothing to check |
| 7 | Human oversight | An action with risk waits until a person approves it, and a critical action needs two people. A kill switch stops one agent, the agents of one person or all of them | Every edition | `GET /v1/m/governance/approvals`, `GET /v1/m/governance/killswitch/state` |
| 7 | Human oversight | Emergency access with a reason and an end time | Business | `GET /v1/m/governance/breakglass` |
| 8 | Accuracy, robustness and cybersecurity | Signed releases that you can verify, and a vulnerability scan of every release | Every edition | [`scripts/verify-release.sh`](../../scripts/verify-release.sh), [`SECURITY.md`](../../SECURITY.md) |
| 8 | Accuracy, robustness and cybersecurity | Evals that score the answers of a model or an agent against your own test cases, and guardrails on the requests that go through the server's inference proxy | Engineer | `/v1/m/evals`, `/v1/m/inferenceproxy` |
| 8 | Accuracy, robustness and cybersecurity | Red-team runs | Business | `/v1/m/redteam` |
| 9 | Compliance with Section B | The state of each AI Act requirement that the server can check, and the gaps | Business | `GET /v1/m/compliance/frameworks/eu_ai_act/status` and `…/gaps` |
| 10 | Quality management system | **Partial.** Our development leaves evidence: automatic checks, signed releases and a public change history. Olivares AI has no certified quality system | Every edition | [soc2-readiness.md](./soc2-readiness.md) |
| 11 | Conformity assessment | Sealed evidence packages in JSON, CSV or OSCAL. The supplier does the assessment | Business | `GET /v1/m/compliance/evidence/{id}/export` |
| 12 | Fundamental rights impact assessment (optional) | **Not provided.** People do this assessment. The risk levels and the inventory are inputs | None | Nothing to check |
| 13 | Corrective actions | The kill switch, and signed patch releases. Our times to fix a vulnerability are targets, not guarantees | Every edition | [`SECURITY.md`](../../SECURITY.md) |
| 13 | Corrective actions | Findings with a state: open, triaged, resolved or dismissed | Engineer | `GET /v1/m/security/findings` |
| 14 | Explanation of individual decision-making (optional) | **Partial.** The history of a session: who started it, what they asked, what the tool did and what was approved. It does not explain why a model gave an answer | Every edition | `GET /v1/m/sessions/runs/{ref}/events` |
| 15 to 17 | Rights to data sets and their handover | Your data is on the server that you run: a SQLite or PostgreSQL database and the data directory | Every edition | [What leaves your network](#what-leaves-your-network) |
| 18 | Indemnities | A contract term, not a feature | Contract | Your contract |
| 19 | AI register (optional) | The inventory, the drift of the access map and the findings in JSON | Business | `GET /v1/m/posture/export` |
| 20 | Compliance and audit | An administrator reads the signed record, and checks it with a public key that is kept outside the server | Every edition | `olivares audit verify --pubkey` |
| 20 | Compliance and audit | A custom role for an auditor, who then reads the record and the evidence and changes nothing | Business | `GET /v1/m/governance/rbac/roles` |
| 21 | Costs | A contract term. The server shows the cost of each session | Every edition | `GET /v1/m/sessions/runs` |
| 21 | Costs | Spend by person, team and project | Business | `GET /v1/m/finops/spend/export` |

Annexes A to H describe the AI system itself: its purpose, data sets, technical documentation, instructions,
transparency, oversight, accuracy and security. The supplier writes them. Rows 3, 4 and 6 to 8 give you
material for them.

## MCC-AI-Light

Articles 2 to 8 are the same subjects as in the table. Article 9 joins compliance, information and
corrective actions (rows 9, 13 and 20). Articles 10 and 11 are the fundamental rights assessment and the
explanation (rows 12 and 14), and articles 12 to 15 are the rights to data sets and the indemnities (rows 15
to 18). The Light version has no articles for a quality management system, a conformity assessment, a register
or costs.

## What leaves your network

There is no mandatory telemetry. Olivares AI Community makes no call to Olivares AI. Olivares AI Engineer and
Olivares AI Business bought online call `licenses.olivares.ai` to activate the license and to renew its 72-hour
lease. An Olivares AI Enterprise contract can include a license that the server verifies on its own, without
that call. Everything else that leaves your network is something that you set up or run: calls to your model
APIs, SIEM and webhook outputs, an external embedding provider, `olivares upgrade`.

## Check it yourself

Install Olivares AI Community on one server and check the rows for "Every edition". To check the Engineer
and Business rows, write to `enterprise@olivares.ai` about an evaluation. There is no self-serve paid trial
license.
