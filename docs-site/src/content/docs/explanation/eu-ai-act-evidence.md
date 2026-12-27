---
title: EU AI Act evidence from runtime data
description: >-
  What the EU AI Act asks for, which records an Olivares AI server already keeps,
  what you still write yourself, and from which date the high-risk rules apply.
---

The EU AI Act (Regulation (EU) 2024/1689) asks for records: what an AI system did, who watched it and
who could stop it. A server that starts the tools and records their work already has many of them.

:::caution[Not legal advice]
No file from Olivares AI is a certificate. Your duties depend on two questions for your counsel: is
your system high-risk, and are you its provider or its deployer?
:::

## What Olivares AI gives you

| Article | The law asks for | Olivares AI gives you | Edition |
|---|---|---|---|
| 4 | Steps that help your staff understand AI | A file with your terms of use for AI, who accepted them and when, and the training that you recorded | Business |
| 9 | A risk management system | A suggested risk level for each agent. A person decides | Business |
| 11 and Annex IV | Technical documentation | One file for each AI system. It marks the sections that you must write | Business |
| 12 | Automatic records of events | The [signed record](/reference/glossary/#signed-record-ledger). `olivares audit verify` shows whether someone changed it | Every edition |
| 14 | People who can watch and stop the system | [Approvals](/how-to/cookbook/hitl-approvals/) before an action, and the [kill switch](/how-to/cookbook/kill-switch-drill/) | Every edition |
| 15 | Accuracy, robustness and security | The results of the tests that you run on the answers of a model (evals) | Engineer |
| 19 and 26 | Automatic records kept for at least six months | The signed record stays on your server, and no retention schedule deletes it | Every edition |
| 72 | A plan to watch the system in use | Security findings, alerts, and access that nobody expected | Engineer |

Each edition includes the ones before it: Community, Engineer, Business.

## What you write yourself

- The purpose of the system, its design and the reasons for your choices.
- The data that trained it, the quality and the bias of that data, and the computing power it took.
- The notice to people that they are talking to an AI, and the mark on AI-generated content (Article 50).
- The EU declaration of conformity (Article 47).

## From which date

Regulation (EU) 2026/1744 moved the rules for high-risk systems to **December 2, 2027** for the systems
in Annex III and to **August 2, 2028** for the ones in Annex I. Other articles have their own dates.
Olivares AI Business lists them, each with its source, in **Compliance > Regulatory calendar**, and
`olivares compliance calendar --framework eu_ai_act` prints the same list.

## Get the files

These need Olivares AI Business.

- **Evidence package.** In **Compliance > Evidence**, choose the EU AI Act and export the package as
  JSON, CSV or OSCAL. The package is sealed, so a later change is visible.
- **Annex IV file.** Send your own notes, as JSON, to
  `POST /v1/m/compliance/eu-ai-act/annex-iv?system_ref=<system>`. The sections that the server cannot
  fill say `operator_input_required`. Download the file from
  `GET /v1/m/compliance/eu-ai-act/annex-iv/{id}/export`.
- **AI literacy file.** `GET /v1/m/compliance/eu-ai-act/literacy/export` returns it as JSON or CSV.

The console has no page yet for the last two. A Business server describes these routes in
`/openapi.beta.json`.

## Where the records are

On your own server, in a database that you run. You decide where to send a copy. What people ask a tool
goes to the vendor of its model: [Limits](/start/honesty-and-limits/) says which ones.
