---
title: Open core & licensing
description: >-
  Open core: Olivares AI Community is AGPL-3.0-only, the SDK and connectors are
  Apache-2.0, and the Olivares AI Engineer and Olivares AI Business editions are commercial. The AGPL build
  limits nobody by number of people, but it does not include the
  capabilities of the paid editions. What that means for self-hosters and connector authors.
---

Olivares AI is **open core**. Olivares AI Community is released under the GNU
Affero General Public License: sessions and chat, your own providers, a terminal, files,
changes and Git, with unlimited users, local accounts and built-in roles. Olivares AI Engineer
and Olivares AI Business add capabilities that a license on your server turns on. Their modules are
in the public `modules/` tree and the Community binary refuses them below their edition; the rest of
the commercial code is not in the public repository. Olivares AI Business includes four capability families in one
subscription. Olivares AI Enterprise covers negotiated scope. A commercial license provides
the legal exception to copyleft.


## The license boundary

Licensing follows the source tree. Every file carries an SPDX header, and the
boundary is enforced in CI (a connector may never import the engine):

| Path | License | What it is |
|---|---|---|
| `core/` | **AGPL-3.0-only** | the engine: ingest, event bus, data model, module runtime, API, authz, audit |
| `modules/` | **AGPL-3.0-only** | the 33 module packages behind the 37 selectable modules (inventory, the R/RW map, FinOps, evals, guardrails, …) |
| `web/` | **AGPL-3.0-only** | the React UI |
| `sdk/` | **Apache-2.0** | the connector/module interfaces, the gRPC contract and the shared types |
| `connectors/` | **Apache-2.0** | the connectors (Claude, OpenAI, pgAudit, eBPF, cloud, Slack, SIEM, …) |
| private overlay | **commercial** | the commercial code beyond the Engineer and Business modules in `modules/`, delivered as licensed binaries and absent from this repository (`LicenseRef-Olivares-Commercial`) |

The documentation site you are reading is part of the AGPL product. Which capability is
in which edition is written in one place, `docs/editions.md` in the repository; this page does
not repeat it.

## What this means for you

- **Self-hosting the product (AGPL).** You can run, study, modify and redistribute
  Olivares AI Community under the AGPL. The AGPL's network-use clause applies: if you
  offer a modified version to others over a network, you must offer them your
  modified source. For internal self-hosting this is rarely an issue; if you want to
  build a product *on top of* Olivares AI without that obligation, the commercial
  license exists for exactly that.
- **Building connectors (Apache-2.0).** The SDK and connectors are **Apache-2.0**:
  permissive, no copyleft. You can write a connector, keep it proprietary, and ship
  it however you like. The architectural boundary that makes this safe is enforced:
  an Apache-2.0 connector **never imports the AGPL engine**; it depends only on the
  SDK. That keeps the connector ecosystem free of copyleft friction.
- **A commercial license.** Organizations that need an exception to the AGPL
  obligations can contact **enterprise@olivares.ai** for a commercial agreement.
  Olivares AI Business includes the four capability families below in one subscription.
  Olivares AI Enterprise terms are negotiated; families are not sold separately.

## Editions and pricing

The three editions are Olivares AI Community, Olivares AI Engineer and Olivares AI Business.

| Edition | Price | Scope |
| --- | --- | --- |
| Olivares AI Community | Free, AGPL-3.0-only | Unlimited users; local accounts and built-in roles. No license. |
| Olivares AI Engineer | USD 19/month or USD 190/year | Unlimited users; one active server at a time. Everything in Community, plus what an advanced person or a small team manages: the cockpit, the access map, rules, skills, knowledge, MCP servers, usage and limits, shared providers and the secrets agents use. |
| Olivares AI Business | USD 99/month or USD 990/year | Unlimited users; one legal entity; one active instance at a time. Everything in Engineer, plus what a company needs: sign-in with the organization's identity, departments, oversight of other people, export and retention of the record, compliance and the fleet. |

With Olivares AI Enterprise, a company agrees by contract on the capabilities and service it needs on top of Olivares AI Business. The contract can cover multiple legal entities, additional deployments, air-gap mirrors, custom LTS, and scoped upstream credentials minted by OAuth 2.0 token exchange (RFC 8693).

Olivares AI Server is the installation image that sets up a machine with Olivares AI Community.

Olivares AI Business includes **Regulated Operations**, **AI Runtime Security**,
**Compliance Packs**, and **Identity & Scale**. A Business license entitles all four,
and you can enable or disable each family; none is sold separately. The Business modules
are in the public `modules/` tree and the Community binary refuses them below their edition;
the private implementation is distributed as commercial binaries, outside the public repository.


### Can I buy a capability family separately?

No. The four named families are included in the Olivares AI Business subscription. Choose
monthly or annual billing at [Pricing](https://olivares.ai/pricing).

### What if I need more than one active instance?

Contact **enterprise@olivares.ai** for Olivares AI Enterprise scope. An Olivares AI Engineer or Olivares AI Business license is
active on one server at a time; you can release a server in the customer portal to move the license to another server after the old server's current 72-hour lease expires (see the [Terms of Purchase](https://olivares.ai/legal/terms-of-purchase)). Olivares AI Enterprise covers several active instances.


## What is open vs commercial

The open binary is Olivares AI Community; the paid editions add capabilities it does not include.
The cockpit, the access map, the inventory, skills, knowledge, evals and the sandbox are Engineer:
the open build answers `403 edition_required` naming Olivares AI Engineer, and what you stored
stays readable where the module's page says so. FinOps budgets and spend analysis, compliance
frameworks and reports, SIEM push and active-passive HA leader routing are Olivares AI Business: the
open build refuses them and names Olivares AI Business (an API route answers `403 edition_required` or `501 business_required`, a CLI command exits
with code 9, an HA leader-routing switch stops the server from starting). Two boundaries are
worth calling out because the open build answers for them rather than faking them:
- **SSO**: configuring sign-in with an OIDC or SAML 2.0 identity provider is **Olivares AI Business**
  (base line); below Olivares AI Business the configuration answers `403 edition_required`. The Community build signs no one in through SSO (a login answers `501 sso_not_configured`); an identity provider stored earlier stays readable and can still be removed. Several active
  IdPs (per-tenant / by-domain), login-time group mapping, require-SSO and the inbound SCIM server are
  Olivares AI Business too; activating a second active IdP returns `multi_idp_requires_enterprise`.
- **User accounts**: **unlimited in every edition**. Neither the Community
  build nor any commercial build enforces a user seat limit: no license state
  (valid, expired, absent) caps, disables or deletes an account.

See [Limits](/start/honesty-and-limits/) for the full open-vs-commercial
picture.

## The license key never gates the open product

This is important and deliberate: in the open (AGPL) binary, license validation is
**attestation only**. The engine records who holds a license and its status; it
**never disables, degrades or blocks** any request, any module, or boot on a
license check, and it runs **offline** (an Ed25519 signature, no license server),
which is why the open product works air-gapped. The one place the license is
*consumed* rather than displayed is the licensed build, to entitle
the capabilities the commercial license covers: an Olivares AI Engineer or Olivares AI Business license bought online verifies its Ed25519 signature locally, activates the server online with `licenses.olivares.ai` (approved once in the customer portal), and renews a 72-hour lease every 12 hours, while an offline Olivares AI Enterprise contract license makes no call to the license service. Neither is ever a check in the open binary. It never caps users: accounts are unlimited in every edition. So the open
build is uncapped-by-license for the people it serves; what differs in the licensed
edition is the capabilities it runs beyond Community, not a license key flipping Community features
off inside the same binary.
The `403 edition_required` answers described above are not a license check: the open binary
is built as Olivares AI Community, which does not include the capabilities of Olivares AI
Engineer and Olivares AI Business, and a license installed on it does not add them.

## Why this model

The open edition does what one person needs to work with
an agent on a folder, and no edition limits it by number of people. Permissive-everything (MIT/Apache on the core) would give the core away with
no commercial footing. Source-available, non-OSS licenses (BSL, SSPL and similar)
would kill the open-source adoption that is the whole point of an extensible
connector ecosystem. So the model is **open core**: a copyleft product that is
credible on its own, a permissive SDK that keeps the connector
ecosystem frictionless, and commercial editions that add capabilities Community does
not include, plus a clean commercial exception.

## Contributing

Contributions are accepted under the project's contribution terms (the repository
ships both a DCO and a CLA, plus a trademark policy). See the repository's
`CONTRIBUTING` guide for the current process.

## Related

- [Install a license](/how-to/install-a-license/), where a purchased license goes, and
  the in-place Olivares AI Community → Olivares AI Business swap. This page explains the model; that one is the
  steps.
- [Security model](/explanation/security/security-model/): why attestation-only
  licensing matters for an air-gapped server.
