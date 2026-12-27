---
title: Open core & licensing
description: >-
  Olivares AI Community is free and open source under AGPL-3.0-only. The SDK, the connectors and
  the client libraries are Apache-2.0. Olivares AI Engineer, Business and Enterprise are commercial.
---

Olivares AI Community is free and open source, for any number of people. Olivares AI Engineer,
Olivares AI Business and Olivares AI Enterprise add capabilities that a license turns on. Their code
is private and is not in the public repository.

## What is open source

Each source file names its license in its first lines.

| Folder | License | What it holds |
|---|---|---|
| `cmd/`, `core/` | **AGPL-3.0-only** | The server and its command line |
| `modules/` | **AGPL-3.0-only** | The modules of Community, such as sessions, files, approvals, documents and Git publishing |
| `web/` | **AGPL-3.0-only** | The console |
| `sdk/`, `connectors/`, `clients/` | **Apache-2.0** | The SDK, the connectors and the client libraries |
| Not in the repository | **Commercial** | The paid editions, delivered as signed programs and packages |

## What the licenses let you do

- **Run it on your own server.** You can use, study, change and share Olivares AI Community. If you
  change it and other people use your version over a network, the AGPL says that you must offer them
  your changed source. If you run it as it is, this duty does not apply.
- **Write a connector.** The SDK is Apache-2.0, so you choose the license of your connector, and it
  can be a private one. A connector uses the SDK and never imports the code of the server.
- **Build a product on it without the AGPL duties.** Write to **enterprise@olivares.ai** for a
  commercial license.

## What each edition costs

| Edition | Price | What it gives you |
|---|---|---|
| Olivares AI Community | Free | Sessions with the official AI tools, files, terminal, Git, your own approvals, the signed record and backups. No license. |
| Olivares AI Engineer | US$19 a month or US$190 a year | Everything in Community, plus shared organization keys, skills, knowledge, MCP servers, rules, the access map, and usage and limits. One active server at a time. |
| Olivares AI Business | US$99 a month or US$990 a year | Everything in Engineer, plus sign-in with the organization's identity, departments, budgets, compliance, export of the record, high availability and the fleet. One legal entity and one active server at a time. |
| Olivares AI Enterprise | By contract | Everything in Business, plus what the contract names, such as several organizations, several active servers, installation without internet access and long-term versions. |

The price is per server, never per person: no edition limits the number of users. A license is active
on one server at a time, and you can
[move it to another server](/how-to/install-a-license/#move-the-license-to-another-server).

Olivares AI Business includes four families of capabilities: **Regulated Operations**,
**AI Runtime Security**, **Compliance Packs** and **Identity & Scale**. An administrator turns each
one on or off. None is sold separately.

Olivares AI Server is the installation image that sets up a machine with Olivares AI Community.

[`docs/editions.md`](https://github.com/olivaresai/olivares/blob/main/docs/editions.md) lists every
capability with its edition. The [pricing page](https://olivares.ai/pricing) has the current prices.

## What a license does

**Olivares AI Community needs no license and makes no call to us.** It does not contain the code of
the paid editions. When you ask it for a paid capability, the answer names the edition: the API
answers `403 edition_required` or `501 business_required`, and the command line exits with code 9. A
license does not add code to that program:
[install the program of the paid editions](/how-to/install-a-license/) in its place. Your data stays
where it is.

**A license bought online needs one activation.** Your server checks the license by itself and then
renews a 72-hour lease with `licenses.olivares.ai` about every 12 hours. If it cannot reach that
address, the paid capabilities work until the lease ends.

**An Olivares AI Enterprise contract can include an offline license.** A server with that license
makes no call to us.

**When a license ends, you keep your data.** The paid capabilities refuse new work. Community keeps
working, no account is limited or deleted, and you can read, export and remove what you stored.

## Why this model

The AGPL keeps the product open: whoever offers a changed version must share the change. Apache-2.0 on
the SDK and the connectors lets anyone connect a tool on their own terms. The paid editions pay for the
work.

## Contributing

Sign off each commit (DCO), and sign the contributor agreement (CLA) once before your first change is
merged. The [contribution guide](https://github.com/olivaresai/olivares/blob/main/.github/CONTRIBUTING.md)
has the steps.

## Related

- [Install a license](/how-to/install-a-license/): activate it, change to the paid program and move it.
- [Limits](/start/honesty-and-limits/): what Olivares AI does not do.
- [Security model](/explanation/security/security-model/): how the server protects what it stores.
