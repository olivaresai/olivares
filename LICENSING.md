# Licensing

Olivares AI is **open core**. Olivares AI Community is available for free under
the **GNU Affero General Public License, version 3 (`AGPL-3.0-only`)**. It has no limit on users
and does not include the capabilities of the paid editions. On top of it sit the paid editions.
Commercial Olivares AI Engineer and Olivares AI Business modules are withheld from the public
repository (`olivaresai/olivares`) and shipped only in the commercial binary and packages: the public
tree contains only the AGPL-3.0-only Community implementation and the documented seams where
withheld capabilities attach ([`cmd/olivares/wire_noenterprise.go`](cmd/olivares/wire_noenterprise.go)). The paid
editions never cap your users: self-hosted user accounts are unlimited in every edition.

**Which capability is in which edition is written in one place:
[`docs/editions.md`](docs/editions.md).** This file does not repeat it, so the two
cannot disagree. That page also states that no edition counts users and that the
Olivares AI Community binary does not read a license to turn a capability on or off.

The three self-hosted editions are **Olivares AI Community**, **Olivares AI Engineer** and **Olivares AI Business**.
Olivares AI Community is free under AGPL-3.0-only, with unlimited users.
Olivares AI Engineer costs **US$19/month or US$190/year** per server (unlimited users, one legal entity, one active server at a time; see [olivares.ai/pricing](https://olivares.ai/pricing)).
Olivares AI Business costs **US$99/month or US$990/year** per server (unlimited users, one legal entity, one active server at a time; what an online buyer agrees to is stated on [olivares.ai/pricing](https://olivares.ai/pricing) and [olivares.ai/legal/terms-of-purchase](https://olivares.ai/legal/terms-of-purchase), not in this file).
Olivares AI Enterprise covers
terms agreed in a contract and the capabilities that depend on them: additional entities,
deployments or IdPs, air-gap mirrors, custom LTS, and scoped upstream credentials
minted by OAuth 2.0 token exchange (RFC 8693). Contact **enterprise@olivares.ai**
for Olivares AI Enterprise.

Olivares AI Business includes four capability families in one subscription: **Regulated
Operations**, **AI Runtime Security**, **Compliance Packs** and **Identity & Scale**.
You can enable or disable each family; none is sold separately. The families retain
separate code, repository and license-grant boundaries. What each family holds is
in [`docs/editions.md`](docs/editions.md).

The reasoning behind each cut is
[Open core & licensing](docs-site/src/content/docs/explanation/open-core-and-licensing.md)
(*Why this model*). In every case the open substrate stays open and the module is
new code layered on top: the open build answers instead of degrading (an
absent subcommand, an unknown sink kind, or a `501` that names the module). The
Olivares AI Business threat-intel catalog is compiled into the binary; optional signed, versioned feed
artifacts are pinned and applied by the operator, and Olivares AI operates no curated
feed distribution and publishes no release cadence.

We offer a **commercial license** that provides a private *exception* to the
AGPL's obligations (for organizations that cannot comply with them). The
commercial capabilities are included in Olivares AI Engineer or Olivares AI Business as
[`docs/editions.md`](docs/editions.md) places them (Olivares AI Business holds the base line and the four
families above), under commercial terms, except the few that
that page places in Olivares AI Enterprise. Olivares AI Enterprise scope is
negotiated. The open and
commercial editions are **not** identical. Paid Engineer and Business modules are withheld
from the public Community export and built in the commercial tree (the GitLab `ee/` model),
while the open Community binary refuses withheld capabilities at its documented edition seams. The
AGPL/Apache split itself is the classic dual-licensing frontier (MySQL, Qt,
MinIO, Grafana).

## What is open, what is commercial

Where each capability ships (Olivares AI Community, Olivares AI Engineer, Olivares AI Business or Olivares AI Enterprise) and why is the placement table in [`docs/editions.md`](docs/editions.md). That table is the only one. Maturity per capability is stated in [Limits](docs-site/src/content/docs/start/honesty-and-limits.md). The full list of reserved seams is declared in the public tree itself ([`cmd/olivares/wire_noenterprise.go`](cmd/olivares/wire_noenterprise.go)): a capability the open binary reserves answers `403 edition_required` or `501` / no-ops, and its comment says so.


Olivares AI Community is free software under AGPL-3.0 and holds what `docs/editions.md` lists for it. Olivares AI Engineer and Olivares AI Business are licensed builds that add the capabilities listed for them. A capability placed above the running edition answers `403 edition_required` and names the edition. What you stored stays readable (`GET`, `HEAD`) and removable (`DELETE`) where the capability keeps records (including evaluations), and `olivares dr backup` exports it offline; a view computed from other data (the access map, usage views, local traces, the session cockpit) closes. A subscription is the credential you download signed commercial binaries and packages with. User accounts are unlimited in every edition: no edition enforces a seat cap, and the binary's seat seam is an unconditional no-op.

## License by directory (the frontier)

| Path           | License                        | SPDX identifier                  |
|----------------|--------------------------------|----------------------------------|
| `/cmd`         | GNU AGPL v3.0                  | `AGPL-3.0-only`                  |
| `/core`        | GNU AGPL v3.0                  | `AGPL-3.0-only`                  |
| `/modules`     | GNU AGPL v3.0                  | `AGPL-3.0-only`                  |
| `/web`         | GNU AGPL v3.0                  | `AGPL-3.0-only`                  |
| `/sdk`         | Apache License 2.0             | `Apache-2.0`                    |
| `/connectors`  | Apache License 2.0             | `Apache-2.0`                    |
| `/clients`     | Apache License 2.0             | `Apache-2.0`                    |
| `/enterprise` (separate private repository, not in this repo) | Olivares AI Commercial License | `LicenseRef-Olivares-Commercial`|

Why two open-source licenses:

- **Cmd, core, modules and web are AGPL** so the network-use copyleft (AGPL §13)
  closes the SaaS free-rider gap: anyone who modifies Olivares AI and offers it
  as a network service must publish their modified source.
- **The SDK and connector interfaces are Apache-2.0** so the community can build
  and ship connectors and integrations with zero copyleft friction. The moat is
  the breadth of the connector ecosystem; a copyleft SDK would suppress it.

The full license texts live in the repository:

- `LICENSE` (repo root), `core/LICENSE`, `modules/LICENSE`, `web/LICENSE`:
  GNU AGPL v3.0 text.
- `sdk/LICENSE`, `connectors/LICENSE`, `clients/go/LICENSE`, `clients/typescript/LICENSE`, `clients/python/LICENSE`, `clients/java/LICENSE`, `clients/generator/LICENSE`: Apache License 2.0 text, plus the repository-root `NOTICE`.
- `LICENSES/LicenseRef-Olivares-Commercial.txt`: the commercial terms notice/stub
  (what an online buyer agrees to is stated on [olivares.ai/legal/terms-of-purchase](https://olivares.ai/legal/terms-of-purchase) and [olivares.ai/pricing](https://olivares.ai/pricing), and Olivares AI Enterprise is governed by its executed contract; the `enterprise/`
  tree itself is maintained in a separate private repository).
- `LICENSES/`: canonical copies of every license text used in the repo, as
  required by the [REUSE specification](https://reuse.software/).

Every source file carries an SPDX header from the first commit (for `AGPL-3.0-only` files, followed by the section 7(a) notice pointing to [`DISCLAIMER.md`](DISCLAIMER.md); `Apache-2.0` files carry the first two lines with `Apache-2.0`):

```go
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
```

CI verifies the header on every source file (`scripts/check-spdx.sh`); a missing
or wrong header fails the build.

### Why `AGPL-3.0-only` (not `-or-later`)

All contributions are licensed to Olivares AI under the CLA (see *Contributing*),
whose outbound-license clause (Harmony outbound option five, “Any License”, the
selection this project requires on every signed form) lets Olivares AI relicense
them, including adopting a future AGPL version if one is published. That
relicensing authority comes from the CLA's license grant (contributors retain
copyright in their work: see [`CLA.md`](.github/CLA.md)), **not** from the public grant's
version clause. `-only`
therefore costs us nothing in flexibility while giving the dual-licensor more
control: downstream users are bound to AGPLv3 exactly and cannot unilaterally
move the public grant to an unvetted future AGPL version. It is also the literal
reading of the project's stated choice ("AGPLv3") and matches the dual-licensed
projects we model on (e.g. Grafana ships `AGPL-3.0-only`). The commercial
exception is a separate private contract and is unaffected by this choice.

## Warranty and liability

**The free software comes with no warranty of any kind, and nobody accepts liability for what
happens when you run it, including loss of your data.** That is not a formality: a misconfiguration can block legitimate work and interrupt production, or let through
exactly what you meant to stop.

- **AGPL-3.0-only material** is disclaimed by sections 15 and 16 of the license
  (`LICENSES/AGPL-3.0-only.txt`, lines 587–596 and 598–608: section 16 names *"LOSS OF DATA OR
  DATA BEING RENDERED INACCURATE"* at lines 604–606).
- **Apache-2.0 material** is disclaimed by sections 7 and 8
  (`LICENSES/Apache-2.0.txt`, lines 144–152 and 154–164).
- On top of both, the project states its own supplemental disclaimer, the term AGPL-3.0-only
  section 7(a) expressly permits (`LICENSES/AGPL-3.0-only.txt`, lines 349–354), covering data
  loss and corruption, business interruption, lost profits and revenue, substitute-procurement
  costs, high-risk uses, compliance outcomes and third-party components.

**Read [`DISCLAIMER.md`](DISCLAIMER.md) before you deploy.** It is the full text, it protects
every contributor as well as Olivares AI, and it expressly does **not** restrict any right the
open licenses grant you.

**Commercial subscriptions are a separate contract.** For subscriptions bought online, what a buyer agrees to is stated on the website's published pages ([olivares.ai/legal/terms-of-purchase](https://olivares.ai/legal/terms-of-purchase) and [olivares.ai/pricing](https://olivares.ai/pricing)), not in this file; for Olivares AI Enterprise, the executed contract governs. Commercial terms never attach
to code you obtained under the open licenses, and no commercial agreement modifies the open
licenses' own disclaimers or any right you hold under them.

## Buying the commercial exception

You need the commercial license if you cannot or do not want to meet
the AGPL obligations: e.g. an internal policy that forbids AGPL, embedding in a
closed-source product, or running a modified network service without publishing
your changes. Using any of the `enterprise/` modules also requires the
Olivares AI Engineer or Olivares AI Business entitlement that includes it (for Olivares AI Business, the base line or the family), or an Olivares AI Enterprise
agreement for the capabilities placed there, independently of AGPL compliance. Otherwise,
use the free AGPL build.

- **Commercial license, modules, custom terms, support (dedicated contact):**
  **enterprise@olivares.ai**

Support per edition and the Olivares AI Enterprise first-response targets (non-binding, not
penalty-backed SLAs) are published in [`SUPPORT.md`](.github/SUPPORT.md).
The **Olivares AI Enterprise** relationship also covers commercial/legal terms: data-residency
*architecture support*, dedicated deployment, and **indemnification**, which are
contractual, never features of the binary (data residency is part of Olivares AI Business;
indemnification terms are pending a legal decision). None of these contractual terms
is a feature of the binary or gated by the license key. The **AGPL core** is never
gated by any license key. For online subscriptions, the purchase terms are published at [olivares.ai/legal/terms-of-purchase](https://olivares.ai/legal/terms-of-purchase) and [olivares.ai/pricing](https://olivares.ai/pricing); `LICENSES/LicenseRef-Olivares-Commercial.txt` is a repository notice only and not the contract.

### What the subscription does and does not call home for

Olivares AI sends no mandatory telemetry. What a deployment connects to Olivares AI for depends on the edition and how its license was issued:

- **Olivares AI Community (`AGPL-3.0-only`).** Olivares AI Community needs no license key, has no remote kill switch, never reads a license to turn any Community capability on or off, and never calls Olivares AI.
- **Offline-verified commercial license files (including Olivares AI Enterprise air-gapped contracts).** An offline-signed license file or an Olivares AI Enterprise contract credential issued without an online lease is verified locally on the server with Ed25519 against the local clock and makes no call to `licenses.olivares.ai`.
- **Olivares AI Engineer and Olivares AI Business (bought online).** The server verifies the Ed25519 signature of the license file locally on the machine. A license bought online on `olivares.ai` opens no paid capabilities until the server is activated online with `licenses.olivares.ai`, with its activation key or, on the license-file route, with one approval in the customer portal (it does not work on a server that never reaches that service). An activated server holds a 72-hour lease and renews it every 12 hours while it can reach `licenses.olivares.ai`. If the server cannot reach `licenses.olivares.ai`, it keeps its paid capabilities until its current 72-hour lease expires. When `licenses.olivares.ai` refuses a renewal with a denial for that server (for example because the license was refunded, its term ended, or that server was released in the customer portal), paid capabilities stop at that renewal. A conflict refusal because another server holds the lease does not end a lease already running on the server; that server keeps its paid capabilities until its current 72-hour lease expires.
- **Downloads and updates.** Downloading commercial packages or builds, or running `olivares upgrade` without `--bundle` (or `--endpoint` pointing to your own mirror), connects to Olivares AI.
- **When no active license or lease runs.** Commercial capabilities answer `403 edition_required`, Olivares AI Community keeps working, and reading, verifying, exporting and removing the data stored on your server keep working.

## Trademarks

"Olivares AI"™ and the project logos are trademarks of **Francisco
Olivares**. "Olivares AI" is registered as a European Union trademark (EUTM 019380363, word
mark, classes 9 and 42, registered 2026-09-25).

The software licenses govern the code, not the marks, with one precision stated
rather than hidden: **Apache-2.0 section 6** (`LICENSES/Apache-2.0.txt`, lines
139–142) grants no trademark permission *"except as required for reasonable and
customary use in describing the origin of the Work and reproducing the content of
the NOTICE file"*, and that excepted use is granted by the license itself, and no
Olivares AI policy restricts it. AGPL-3.0-only grants no trademark rights.
Beyond that, you may use, modify and redistribute the code under its license, but
you may not use the Olivares AI name or logos to brand a fork or a competing
service in a way that implies endorsement. (Contact `enterprise@olivares.ai` for
permitted uses.)

## Contributing

Contributions are accepted under the **Developer Certificate of Origin**
(`DCO`): sign off every commit with `git commit -s`. The DCO check on pull
requests rejects commits without a `Signed-off-by` trailer (a required status
check, provisioned with the public repository).

Because Olivares AI is dual-licensed, external contributors are additionally
asked to sign the **Contributor License Agreement** ([`.github/CLA.md`](.github/CLA.md), based on the
Harmony Agreements) before their first contribution is merged. This keeps the
chain of licensing authority clean so the commercial exception can continue to be
offered. See [`.github/CLA.md`](.github/CLA.md) for the individual and entity terms and how to sign.
