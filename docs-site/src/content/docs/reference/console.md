---
title: Console reference, every screen and the permission it needs
description: >-
  Every route the Olivares AI console publishes, grouped by the console's areas,
  with the RBAC permission each one requires and the reference page its in-product
  help link opens. Generated from the console's own route census.
---

:::note[Edition]
SSO with an OIDC or SAML provider, SCIM, directory roster sources (LDAP, Okta/Entra and agent/workload IdPs) and managed identity lifecycle, which fill the identity inventory, require Olivares AI Business. Reading the identity inventory stays in every edition. The access map and security findings are in Olivares AI Engineer and Olivares AI Business. Olivares AI Community keeps generic source ingestion, the resource catalog, local accounts, roles and bindings, policies and approvals. Olivares AI Community hides the paid console panels and CLI commands; their published API routes return HTTP `501`. Selecting a module does not add its Olivares AI Business implementation.
:::

This page is the map of the console. It lists **every route the application mounts** (
not a selection, not the ones somebody remembered to write up) with the permission a
principal needs to enter it and where to read more.

The console has **one navigation: the left sidebar**. It lists **Sessions**, **Files** and
**Tools**, then **More**, which opens **Overview**, **Rules**, **Usage**, **Audit**,
**People**, **Security** and **Operations** below it, with Settings at the bottom; the
edition and its license are a section of Settings. More starts closed, and a place under it
stays shown while you are on it or while something there waits for you (Rules with a pending
approval). Every screen sits in one place, and the row of links above a screen lists the
other screens of that place. A place appears only when your permissions allow at least one
of its screens, and an Olivares AI Business screen only on the Olivares AI Business edition. The sidebar folds to its
icons and opens again; on a narrow screen the same sidebar opens as a drawer from the menu
button. The top bar holds the page title, search (⌘K or Ctrl+K), notifications and the
account menu. The command palette searches the same screens with the same permissions. The
former area directory addresses (`/areas/…`) open the place that now holds their screens,
keeping the query and the fragment.

A new installation lists the first job only: Overview, Sessions, AI tools,
Approvals, the setup wizard and Settings. Every other screen is a preview there: its
address, API and CLI keep working, and navigation, the command palette and the shortcuts
do not list it. An installation that existed before the upgrade lists every screen it did,
and so does one whose administrator has chosen its modules, from its next start, or that
runs the seeded demo.

It is **generated**. The roster comes from `web/src/features/route-census.json`, the
append-only census that `registry.route-conservation.test.ts` pins against the built
router, so a screen cannot be added, moved or lost without this page changing with it.
Each screen's name and one-line description are the **console's own strings**, taken from
the same translation catalog the console renders, so what you read here is what you see in
the product. The tables below group those rows by area, after Overview and
before sign-in, setup and account. The nine former area directory addresses sit with the
routes mounted outside the feature registry; each now redirects to its place.

:::note[Permissions are enforced by the engine, not by this table]
The `Requires` column names the permission the console checks before offering a route,
using the effective permissions returned by the engine. The engine authorizes API
requests independently, including requests made outside the console. Navigation
visibility does not establish that a module is configured or ready to run.
See [Roles and permissions](/reference/modules/vi-governance/).
:::

## How to read this page

- **Screen**: the name the row above a screen and the command palette use.
- **Path**: the URL under your deployment's console origin. It is a published contract:
  a bookmark, a runbook deep link and a docs cross-reference are all this string.
- **Requires**: the RBAC permission. `any signed-in user` means the route is open to
  every authenticated principal; **no sign-in** means it is served before there is a
  session at all.
- **Reference**: the page the console's own help link opens for that screen.

The headings below are the registry areas the screens are grouped by in the route census:
Infrastructure, AI, Data & context, Work & communications, Automation, Security & identity,
Delivery, Oversight, then System & settings.

<!-- BEGIN GENERATED olivares-console-routes: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

The console publishes **74 routes**. Every one of them is in the tables below, with the
permission it requires and the reference page its in-product help link opens.
A screen marked Engineer or Business is in that edition and the editions above it; a
Community console answers its address by naming the edition.

### Overview

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Overview | `/now` | Estate overview and health at a glance | any signed-in user | [docs home](/) |

### Infrastructure

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Resources | `/estate` | What you have set up, and how its parts depend on each other, work items included. | `tenant:admin` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Inventory · **[Engineer](https://olivares.ai/pricing)** | `/inventory` | Agents, MCP servers and models that connectors have observed, and when each was last seen. | `inventory:catalog:read` | reference/modules/i-inventory (Olivares AI Engineer) |
| Workspace | `/workspace` | Agents, sessions, resources and activity scoped to one workspace | `sessions:workspace:read` | [reference/modules/xx-multi-tenancy](/reference/modules/xx-multi-tenancy/) |

### AI

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| AI tools | `/agent-tools` | See the accounts sessions run as; installing and signing in the tools is for deployment administrators | `sessions:account:read` | [how-to/add-a-provider](/how-to/add-a-provider/) |
| Operate sessions | `/agentops` | Start sessions and follow what each one does, including the ones Olivares finds | `sessions:run:read` | [how-to/run-claude-code-with-olivares](/how-to/run-claude-code-with-olivares/) |
| Model operations · **[Engineer](https://olivares.ai/pricing)** | `/model-operations` | Owned models, admission and deployments | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| Models · **[Engineer](https://olivares.ai/pricing)** | `/models` | Models, routing and governance | `models:catalog:read` | reference/modules/x-models (Olivares AI Engineer) |
| Platforms · **[Engineer](https://olivares.ai/pricing)** | `/platforms` | Provider platform surfaces, compliance matrix and per-platform model lifecycle; reference, not your servers | `models:platforms:read` | reference/modules/x-models (Olivares AI Engineer) |
| Provider accounts | `/provider-accounts` | List named provider accounts and adopt an existing provider profile as an account | `sessions:account:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Source bindings | `/provider-bindings` | Link configured sources to provider profiles | `sessions:profile-binding:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Provider profiles | `/provider-profiles` | Register and administer the provider homes sessions launch under, and read their configuration on demand | `sessions:profile:write` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Providers | `/providers` | Register the API keys and endpoints sessions launch with; test, rotate and revoke them | `sessions:provider:read` | [how-to/add-a-provider](/how-to/add-a-provider/) |
| Rate limits · **[Engineer](https://olivares.ai/pricing)** | `/rate-limits` | Anthropic rate-limit inventory and its availability (read-only reference) | `models:ratelimits:read` | reference/modules/x-models (Olivares AI Engineer) |
| Sandbox · **[Engineer](https://olivares.ai/pricing)** | `/sandbox` | Isolated agent testing and replay | `sandbox:run:read` | reference/modules/xvii-sandbox (Olivares AI Engineer) |
| Sessions | `/sessions` | Start sessions and follow what each one does, including the ones Olivares finds | `sessions:live:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Voice · **[Engineer](https://olivares.ai/pricing)** | `/voice` | Voice and realtime sessions | `voice:session:read` | reference/modules/xvi-voice (Olivares AI Engineer) |
| Templates · **[Engineer](https://olivares.ai/pricing)** | `/workspace-templates` | Reusable snapshots of hooks, settings, connectors and policies for workspace sessions | `sessions:template:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |

### Data & context

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Agent artifacts · **[Engineer](https://olivares.ai/pricing)** | `/agent-artifacts` | Skills, MCP extensions and instruction files: registry, posture and supply-chain BOM | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| Extensions · **[Engineer](https://olivares.ai/pricing)** | `/capabilities` | Govern MCP servers, skills and tools | `capabilities:catalog:read` | reference/modules/v-capabilities (Olivares AI Engineer) |
| Catalog · **[Business](https://olivares.ai/pricing)** | `/catalog` | Curated, approved agents and capabilities | `catalog:entry:read` | reference/modules/xiv-catalog (Olivares AI Business) |
| Knowledge · **[Engineer](https://olivares.ai/pricing)** | `/knowledge` | Knowledge bases, RAG and data lineage | `knowledge:kb:read` | reference/modules/viii-knowledge (Olivares AI Engineer) |

### Work & communications

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Channels · **[Engineer](https://olivares.ai/pricing)** | `/communications` | Messages between people and sessions, and the channels that carry them | `sessions:channel:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Channel administration · **[Engineer](https://olivares.ai/pricing)** | `/communications/administration` | Manage channels and their access; this never lets you read their messages | `sessions:channel:admin` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Handoffs · **[Engineer](https://olivares.ai/pricing)** | `/communications/handoffs` | Work others offer to hand over to you: read it, then accept or reject | `sessions:delivery:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Communications inbox · **[Engineer](https://olivares.ai/pricing)** | `/communications/inbox` | Messages sent to you: open each one and acknowledge it | `sessions:delivery:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| New channel · **[Engineer](https://olivares.ai/pricing)** | `/communications/new` | Create a channel and choose who may use it | `sessions:channel:write` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Protocol bindings · **[Engineer](https://olivares.ai/pricing)** | `/communications/protocol-bindings` | Connect agents to other agents and to MCP servers, and see whether each connection works | `sessions:protocol-binding:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Cockpit · **[Engineer](https://olivares.ai/pricing)** | `/sessions/cockpit` | Your sessions at work at once, the ones that need you first | `sessions:run:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Session schedules · **[Engineer](https://olivares.ai/pricing)** | `/sessions/schedules` | Sessions that start on a cadence on their owner's behalf, and why a start was refused | `sessions:schedule:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |
| Work · **[Engineer](https://olivares.ai/pricing)** | `/work` | Shared work: items, dependencies, acceptance and decisions | `sessions:work:read` | [reference/modules/ii-sessions](/reference/modules/ii-sessions/) |

### Automation

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Alerting · **[Engineer](https://olivares.ai/pricing)** | `/alerting` | Route findings to destinations and inspect deliveries | `notify:route:read` | reference/modules/xv-notify (Olivares AI Engineer) |
| Webhooks · **[Engineer](https://olivares.ai/pricing)** | `/eventing` | Outbound webhook subscriptions, the captured event log, deliveries and the dead-letter queue | `eventing:subscription:read` | reference/modules/eventing (Olivares AI Engineer) |

### Security & identity

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Access map · **[Engineer](https://olivares.ai/pricing)** | `/access-map` | What each agent reads and writes (R/RW) | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| Agent risk | `/agent-risk` | How much each agent may do, the risk it carries and what was decided about it. | `governance:agent-risk:read` | [reference/modules/vi-governance](/reference/modules/vi-governance/) |
| Policy export · **[Business](https://olivares.ai/pricing)** | `/agentcore-export` | Plan, review and apply the projection of this tenant's governance rules onto AWS AgentCore as Cedar policies; planning writes nothing | `governance:agentcore-export:admin` | [reference/modules/vi-governance](/reference/modules/vi-governance/) |
| Managed policy · **[Engineer](https://olivares.ai/pricing)** | `/claude-policy` | Managed policy, hooks, MCP, sandbox and policy-as-code | `governance:claude-policy:read` | [how-to/connectors/claude-code-hooks-pep](/how-to/connectors/claude-code-hooks-pep/) |
| Identities | `/identities` | The identities, groups and agent bindings behind every action, kept by hand or filled from a directory. | `governance:identity:read` | [reference/modules/vi-governance](/reference/modules/vi-governance/) |
| People | `/identity` | SSO, SCIM and the identities your agents use | `user:read` | [reference/modules/vi-governance](/reference/modules/vi-governance/) |
| Inference proxy · **[Engineer](https://olivares.ai/pricing)** | `/inference-proxy` | Proxy gates, egress DLP rules and device approvals | `inferenceproxy:config:read` | reference/modules/inferenceproxy (Olivares AI Engineer) |
| Kill switch | `/killswitch` | Emergency stop, two-person recovery and guardian containment | `governance:killswitch:admin` | [how-to/cookbook/kill-switch-drill](/how-to/cookbook/kill-switch-drill/) |
| Permissions | `/permissions` | Identity, roles and approvals | `governance:identity:read` | [reference/modules/vi-governance](/reference/modules/vi-governance/) |
| Routine policies · **[Engineer](https://olivares.ai/pricing)** | `/routine-policies` | Cadence floors, concurrency caps, approval requirements, cron allowlists and blocked environments for Claude Code routines | `governance:routine:read` | [reference/modules/vi-governance](/reference/modules/vi-governance/) |
| Security · **[Engineer](https://olivares.ai/pricing)** | `/security` | Guardrails, forensics and anomalies | `security:finding:read` | reference/modules/ix-security (Olivares AI Engineer) |

### Delivery

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Git publication | `/git-publication` | Push commits, open pull requests and merge through approved Git targets | `gitpublish:target:read` | [reference/modules/gitpublish](/reference/modules/gitpublish/) |

### Oversight

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Adoption · **[Business](https://olivares.ai/pricing)** | `/adoption` | Productivity, acceptance & model mix | `adoption:metrics:read` | reference/modules/claudeadoption (Olivares AI Business) |
| Supply chain | `/attestation` | Release attestation: SLSA, SBOM, VEX and Scorecard | `observability:attestation:read` | [how-to/verify-a-release](/how-to/verify-a-release/) |
| Ledger | `/audit` | Tamper-evident evidence ledger | `audit:read` | [explanation/security/security-model](/explanation/security/security-model/) |
| Dashboards · **[Business](https://olivares.ai/pricing)** | `/dashboards` | Executive KPIs and reporting | `tenant:admin` | reference/modules/xxi-executive-dashboards (Olivares AI Business) |
| Evals · **[Engineer](https://olivares.ai/pricing)** | `/evals` | Quality, evals and regression | `evals:run:read` | reference/modules/xii-evals (Olivares AI Engineer) |
| Health · **[Engineer](https://olivares.ai/pricing)** | `/health` | Agent and MCP uptime and SLAs | `health:status:read` | reference/modules/xxii-health (Olivares AI Engineer) |
| Observability · **[Engineer](https://olivares.ai/pricing)** | `/observability` | Ingestion health by standard and trace drill-down | `health:status:read` | reference/modules/observability (Olivares AI Engineer) |
| Operations | `/operations` | The host, its disks, the live sessions and their usage, over 24 hours, 7 or 30 days. | `health:read` | [reference/console](/reference/console/) |
| Reach · **[Engineer](https://olivares.ai/pricing)** | `/reach` | See which destinations each tool can reach, and which are waiting for approval. | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| Retention · **[Business](https://olivares.ai/pricing)** | `/retention` | How long each class of record is kept, the sweep that applies it and its sealed certificates | `compliance:retention:read` | reference/modules/xiii-compliance (Olivares AI Business) |
| Budgets · **[Business](https://olivares.ai/pricing)** | `/stored-budgets` | Consumption against each stored limit. Reserved capacity counts toward the limit. | `finops:budget:read` | reference/modules/xi-finops (Olivares AI Business) |
| Usage · **[Engineer](https://olivares.ai/pricing)** | `/usage` | What sessions used over the days you choose, beside each account's 5-hour and weekly limits. | `sessions:run:read` | [reference/console](/reference/console/) |

### System & settings

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| API playground | `/api-playground` | Interactively explore and test the server's API | `tenant:admin` | [reference/modules/xix-api-manage-as-code](/reference/modules/xix-api-manage-as-code/) |
| Backups | `/backups` | Encrypted server backups: create, schedule, download and restore | `system:admin` | [how-to/backup-and-restore](/how-to/backup-and-restore/) |
| Administration | `/console` | Users, SSO/IdP, workspaces, agent groups, roles, secrets, connectors, API keys and this installation's license | `tenant:admin` | [reference/modules/xx-multi-tenancy](/reference/modules/xx-multi-tenancy/) |
| Source diff · **[Engineer](https://olivares.ai/pricing)** | `/console/sources/diff` | Compare a base and a head revision of a connected Git repository, file by file | `system:admin` | [reference/console](/reference/console/) |
| Logs | `/logs` | The live engine log stream, with level and module filters, search and pause | `system:admin` | [how-to/troubleshooting](/how-to/troubleshooting/) |
| Setup | `/onboarding` | Step-by-step deployment configuration | `system:admin` | [start/quickstart](/start/quickstart/) |
| Updates | `/updates` | The version this engine runs, the newest signed release in its channel, and one action to install it | `system:admin` | [how-to/upgrade-and-rollback](/how-to/upgrade-and-rollback/) |
| Vault | `/vault` | Your passwords, notes and authenticator codes | any signed-in user | [reference/console](/reference/console/) |

### Sign-in, setup and account

These are mounted outside the feature registry. The ones marked **no sign-in** are
served before there is a session. They are the only console routes that are.

| Screen | Path | What it is | Requires | Reference |
|---|---|---|---|---|
| Start page | `/` | Opens your saved start page, or Sessions when no start page has been saved. | any signed-in user | none |
| Accept an invitation | `/accept-invite` | Where an emailed invitation link lands: the invitee sets a password and joins the workspace, with no prior session. | **no sign-in** | none |
| Choose a new password | `/choose-password` | Where a session that still holds a password an administrator typed must set its own before anything else; the engine refuses its other requests until it does. | **no sign-in** | none |
| Sign in | `/login` | The credential and token sign-in page for an already provisioned account. | **no sign-in** | none |
| Pair a device | `/pair` | Where a one-time device-pairing link lands: the new device signs in with no prior session. | **no sign-in** | none |
| Settings | `/settings` | Workspace and account settings | any signed-in user | none |
| First-run setup | `/setup` | The one-time page that turns a fresh deployment into a usable one: it consumes the setup token and creates the first owner account. | **no sign-in** | none |
| Public status | `/status-page` | Component health for people who are not signed in, refreshed on its own while the page is open. | **no sign-in** | none |
| Trust this server | `/trust` | Where a person downloads the server's own certificate authority, compares its fingerprint and follows the steps for their system, with no prior session. | **no sign-in** | none |

<!-- END GENERATED olivares-console-routes -->

## What this page does not tell you

It is a map, not a manual. It says which screens exist, where they live and who may open
them; it does not walk you through a task. For those, start at
[Paths by role](/start/paths-by-role/) or the [how-to guides](/how-to/self-hosting/).

Screens whose backend is deny-closed until an operator provisions it appear here like any
other: the route exists and the permission applies. Which module actuates and which is
gated is recorded in the [modules overview](/reference/modules/overview/), and the
[limits](/start/honesty-and-limits/) page states the general rule. An area
directory listing is not a live capability or readiness reading.
