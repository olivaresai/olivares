<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# EU CRA readiness pack

This document is the gate documentation for the EU Cyber Resilience Act (CRA)
readiness pack for Olivares AI. It covers the reporting playbook, release-note
support-period declarations, and the secure-update statement needed before the
first EU market placement.

> **The value of this document is stating status and obligations as they are.**
> Release readiness for the EU Cyber Resilience Act follows published release lines.
> This pack documents the Article 14 reporting process; it does not claim registration,
> certification, conformity assessment, or CE marking.

## TL;DR

| Area | Current status | Operator / maintainer action |
|---|---|---|
| CRA applicability | Olivares AI is a product with digital elements. Obligations apply upon EU market placement. | Maintain Article 14 readiness for GA release lines distributed in the EU. |
| Reporting regime | Article 14 reporting has applied since 2026-09-11, or applies from launch day if the product is first placed on the EU market after that date. | T0 is set by a prompt initial assessment reaching reasonable certainty: procedure in [`CRA-ART14-RUNBOOK.md`](CRA-ART14-RUNBOOK.md) §0-1. |
| Reporting channel | **One** electronic submission through the ENISA single reporting platform, open since 2026-09-11, to the coordinator for Spain, INCIBE-CERT. ENISA has access to it at the same time (Art 14(7), 16(1)). | Prepare EU Login in advance. Register, and start the validation, only with the first real notification, as ENISA advises: [`CRA-ART14-RUNBOOK.md`](CRA-ART14-RUNBOOK.md) §2. |
| User notification | After becoming aware, inform impacted users and, where appropriate, all users; where necessary give corrective or mitigating measures they can deploy, in an easily processable structured machine-readable format where appropriate. If the manufacturer does not inform users in a timely manner, a notified coordinator CSIRT may do so where proportionate and necessary to prevent or mitigate impact (Art 14(8)). | Make and record a prompt, risk-based scope/content/channel decision; use the existing incident communications process. |
| Support period | Security fixes follow the active published release line. The support period is declared per substantially modified version from expected use; five years is a statutory safeguard unless expected use is shorter, not the default. | Declare each EU-market release line and its end of support at placement; re-confirm with counsel. |
| Secure updates | Signed releases, patch releases, rollback guidance, and release verification already exist. | Keep the release notes header and `scripts/verify-release.sh` path intact. |

## Applicability & role

Olivares AI integrates, manages and secures the AI tools your teams use on
infrastructure you run. It is delivered as software, so it is treated here as a
product with digital elements for CRA readiness purposes.

The open-source steward versus manufacturer distinction is handled conservatively:
while source development alone is not represented here as market placement, a
monetized distribution of Olivares AI to EU users makes Olivares AI the
manufacturer for that product line. The conclusion for this repo is therefore:
**manufacturer at monetized EU market placement**. If first EU market placement
happens on or after 2026-09-11, the Article 14 reporting regime is live from
launch day; if it happened earlier, the regime would still start on 2026-09-11.
Either way: the day this product is on the EU market on or after that date,
reporting is live.

Main CRA obligations such as conformity assessment, CE marking, and the
technical documentation file apply from 2027-12-11 and are out of scope for this
pack. They remain watch items, not current claims.

## Reporting playbook

Awareness (T0) is not a discretionary choice: it is the earliest UTC instant at which a
**prompt initial assessment** of the signal reaches a **reasonable degree of certainty**
that one of the two Article 14 triggers below is met (Commission guidance C/2026/6013,
¶211-215). The raw intake/detection timestamp is recorded separately from T0, and a
negative or watch decision is recorded with the same rigour as a positive one. The
operational procedure (record format, deadline computation, submission steps) lives in
[`CRA-ART14-RUNBOOK.md`](CRA-ART14-RUNBOOK.md); this section keeps the decision criteria
and the pre-shaped payloads.

### Flow: actively exploited vulnerability

The controlling legal test is Article 3(42): **reliable evidence that a malicious actor
has exploited the vulnerability contained in Olivares AI in a system without the system
owner's permission**. Severity scores, lab exploitability, or a CVE's existence do not by
themselves meet it. Strong evidence inputs toward the test:

- CISA KEV listing for the vulnerability or affected component.
- Credible evidence of in-the-wild exploitation.
- Validated user or customer report showing exploitation of their deployment.

Reporting deadlines:

- Early warning: without undue delay and in any event no later than 24 hours after awareness.
- Vulnerability notification: unless already supplied, without undue delay and in any event
  no later than 72 hours after awareness.
- Final report: no later than 14 days after a corrective or mitigating measure
  is available.

### Flow: severe incident

Start this flow when an incident impacting product security meets either Article 14(5)
test: (a) it negatively affects, or is **capable** of negatively affecting, the
product's ability to protect the **availability**, authenticity, integrity, or
confidentiality of sensitive or important data or functions; or (b) it has led, or is
capable of leading, to the introduction or execution of malicious code in the product or
in a user's systems. Availability is expressly included and completed compromise is not
required; only events with no product-security dimension at all stay in the ordinary
incident process.

Reporting deadlines:

- Early warning: without undue delay and in any event no later than 24 hours after awareness.
- Incident notification: unless already supplied, without undue delay and in any event no
  later than 72 hours after awareness.
- Final report: within 1 month after the **actual submission** of the 72-hour
  notification (Art 14(4)(c)): record that submission instant; the clock does not run
  from T0.

### Channel and prerequisite

CRA reporting is **one electronic submission** through the ENISA single reporting
platform (SRP), <https://portal.cra-srp.enisa.europa.eu>, open since 2026-09-11. The
manufacturer selects the coordinator CSIRT of its main establishment. For Spain that is
INCIBE-CERT, which the platform shows as "CSIRT Spain". ENISA has access to the report at the
same time (Art 14(7), 16(1)), so there is no separate filing to ENISA.

There is no registration in advance either. ENISA's guidance is to prepare an **EU Login**
and to start the manufacturer validation only when there is a real notification to send: the
validation runs in parallel with the report and does not block it. What to prepare is the
readiness chain in [`CRA-ART14-RUNBOOK.md`](CRA-ART14-RUNBOOK.md) §8 (EU Login, offline
payloads, verification of the route at the release gate). This document does **not** claim
that the chain is complete.

## Templates

Shaped to ENISA's SRP Glossary, as updated on 2026-12-21: the fields differ by **stage**
and by **flow**, and the sensitivity assessment is captured at 24 h where possible and is
obligatory-if-available at 72 h. The Glossary has no CVSS field: give the score in the
description of the severity. The live form of the platform prevails at submission time.

### Template: early warning (≤24h)

```text
CRA early warning

Notification type:            actively exploited vulnerability | severe incident
Notification level:           early warning

Common (obligatory):
- Manufacturer / steward name and contact:
- Product name / affected version(s) / release line:  Olivares AI /
- Title of the notification:
- Summary (known facts so far, short; analysis belongs to the 72h notification):
- Date and time you became aware (UTC):

Member States where the product is known to be made available (required if known):

INCIDENT FLOW ONLY (obligatory):
- Unlawful or malicious acts suspected:  yes (describe) / no / unknown

Optional at this stage:
- Product type/category:
- Sensitivity indication (what is sensitive and why):
```

### Template: notification (≤72h)

```text
CRA notification (unless already supplied at 24h)

Common:
- Manufacturer / product / version identification (as at 24h, updated):
- Timeline so far (UTC):

VULNERABILITY FLOW (obligatory):
- General information about the affected product:
- General nature of the exploit and the vulnerability:
- Corrective or mitigating measures taken:
- Measures users can take:
- Sensitivity assessment (obligatory if available): what is sensitive, why,
  TLP/PAP where supported

INCIDENT FLOW (obligatory):
- General information about the nature of the incident:
- Time of detection / occurrence:
- Initial assessment:
- Corrective or mitigating measures taken:
- Measures users can take:
- Sensitivity assessment (obligatory if available):

Delayed-dissemination request (optional, reasoned — Art 16(2), DR (EU) 2026/881):
- Requested delay + justified cybersecurity ground + strictly necessary period:
- Particularly exceptional circumstances (vulnerability flow only): which of the
  three conditions, and the facts:

Optional:
- CVSS v3.1 vector:
- Indicators of compromise / detection notes:
- Cross-references (GHSA / CVE / OSV):
```

### Template: final report (two distinct triggers)

```text
CRA final report

Clock anchor (record the exact UTC instant):
- VULNERABILITY flow: due ≤14 days after a corrective or mitigating measure
  became AVAILABLE at: ____ (not 14 days from T0)
- INCIDENT flow: due ≤1 month after the actual SUBMISSION of the 72h
  notification at: ____

Common:
- Manufacturer / product / version identification:
- Corrective or mitigating measures taken:
- Measures users can take:

VULNERABILITY FLOW (obligatory):
- Description of the vulnerability, including severity and impact:
- Malicious actor information (obligatory if available):
- Details of the security update or other corrective measures available:

INCIDENT FLOW (obligatory):
- Detailed description of the incident, including severity and impact:
- Type of threat, or likely root cause:
- Corrective/mitigating measures applied and ongoing:

Supporting record (internal, retained):
- Exploitation assessment + evidence retained:
- Verification performed on the corrective measure:
- User-notification record (scope, channel, timestamps):
- Cross-references (GHSA / CVE / OSV / EUVD):
```

## Integration with the existing CVD chain

1. A report enters through [`SECURITY.md`](../SECURITY.md) and is triaged under
   the coordinated disclosure process.
2. Triage starts the prompt initial assessment at once and records it: raw intake
   timestamp, evidence considered, and the decision: positive (T0 set at the earliest
   reasonable-certainty instant), negative, or watch with a re-evaluation checkpoint.
   The 24/72-hour clocks run from T0, not from the end of analysis; the final-report
   periods run from their distinct anchors stated above.
3. Engineering follows [`PSIRT-RUNBOOK.md`](PSIRT-RUNBOOK.md): private handling, a
   `security/<id>` backport from each affected release line (or `main` while no tagged
   release exists), a patched signed release, and advisory publication.
4. The SRP filing runs in parallel with the GHSA path in
   [`security-advisories.md`](security-advisories.md) and **never waits for it**. CRA
   reporting does not replace GHSA, CVE, OSV, changelog, or release-note output, and
   the GHSA embargo does not bind the authorities: the coordinator normally disseminates
   the report onward (Art 16(2), delay only on a reasoned request the coordinator
   decides), market-surveillance authorities receive what they need (Art 16(3)), and for
   a severe incident the coordinator can require public disclosure in the public
   interest (Art 17(2)). Mark sensitivity in every submission.
   **Early-window caveat:** during 2026-09-11 through 2027-12-10, whether Articles
   16, 17, and 63 independently apply is **UNKNOWN** from the enacted transition text.
   Rely on neither guaranteed secrecy nor guaranteed embargo, and obtain counsel if an
   authority proposes compulsory publicity in that interval.
5. After becoming aware, impacted users, and where appropriate all users, are informed
   with the measures they can deploy (Art 14(8); targeted communication is acceptable,
   and it never waits for the public advisory).

## Support-period declarations

> **Updated 2026-07-28** against the
> Commission's final guidance C(2026) 5252 of 27 July 2026, whose support-period
> chapter states the five-year minimum "operates only as a safeguard" and is "not to
> be considered as the default": the period is determined per substantially modified
> version from its expected use time.

The declared structure, re-confirm with counsel at first release:

- **Olivares AI Community (AGPL) edition**: public releases with public security fixes for the
  current release line; the declared support period per line follows the release
  cadence and is stated in this table when the first line is placed on the market.
- **Olivares AI Business and Olivares AI Enterprise (term-only, v4)**: every Olivares AI Business and Olivares AI Enterprise entitlement
  (runtime, the Olivares AI Business base line, capability families, source exception, Rolling channel
  and its security support) lasts until the prepaid `paid_through` date (plus
  an issuer-attested grace extension of up to 7 days for involuntary renewal
  failure, at most once per rolling 365 days). At that boundary the commercial
  build's entitlement gate
  refuses new work of the paid capabilities it covers. It never gates reading,
  verifying or exporting evidence already produced, nor the evaluation of a
  deny-closed security control, so paid code does not stop as a whole. Assess
  that limited stop against the Recital 60 and Commission FAQ §4.5.2 premise of a
  support period tied to the active subscription; re-confirm it with counsel.
  The paid-through end date (month and year) is displayed at the time of purchase per Article 13(19). No payment earns a
  perpetual, frozen-line or fallback right, so no frozen historical Olivares AI Business or
  Olivares AI Enterprise line requires a post-term security channel.
- Security updates issued during any support period remain retrievable for at least
  ten years from issue (Article 13(9)) without granting executable entitlement.
- Security fixes follow the remediation targets in [`SECURITY.md`](../SECURITY.md).

| Release line | First placed on EU market | End of support |
|---|---|---|
| 1.x (Olivares AI Community) | 2026-12-05 | Until the next release: fixes ship as the next signed release ([`SECURITY.md`](../SECURITY.md)) |
| 0.x (Olivares AI Community) | 2026-10-12 | 2026-12-05, when 1.x replaced it |
| 26.10 (Olivares AI Community) | 2026-10-01 | 2026-10-12, when 0.x replaced it |

**Condition of validity** (from the fallback re-adjudication): the per-module hard
lock at term end must exist and be regression-tested before first sale: without it
the term-tied support-period premise fails. The current entitlement gate refuses
selected operations, not every paid module. Its presence alone does not establish
this condition; confirm coverage and the support-period declaration with counsel
before first sale.

## Secure update mechanism

Security updates are distributed as signed releases, verified by
[`scripts/verify-release.sh`](../scripts/verify-release.sh), and documented as
patch releases that are separable from feature upgrades. The operator-facing
statement lives in
[`UPGRADE-AND-ROLLBACK.md`](UPGRADE-AND-ROLLBACK.md#13-security-updates-cra-statement),
including rollback guidance and the free-of-charge / without-undue-delay update
commitment.

## Out of scope / non-claims

- No conformity assessment claim.
- No CE marking claim.
- No technical documentation file claim; that 2027-12-11 obligation is future
  work.
- No ENISA reporting-platform registration claim.
- No certification claim.
- No release history or support matrix claim beyond the table above.

## Ledger of claims

| Claim | Status |
|---|---|
| Olivares AI is ready to evaluate CRA reporting readiness. | The pack and [`CRA-ART14-RUNBOOK.md`](CRA-ART14-RUNBOOK.md) exist, and the official route is open. That the readiness chain of the runbook (§8) is complete is not claimed. |
| Article 14 reporting applies prior to EU market placement of a GA release line. | Not claimed. Obligations attach upon EU market placement of each active release line. |
| First EU market placement after 2026-09-11 must be treated as reporting-live from launch day. | Claimed as the conservative launch rule for this project. |
| ENISA platform / coordinator CSIRT registration is complete. | Not claimed. Prepare EU Login in advance; registration and manufacturer validation begin with a specific real notification. |
| Support period for future EU-market major release lines defaults to 5 years. | Not claimed; each substantially modified version's period will be declared from expected use, subject to the statutory five-year safeguard and shorter-expected-use exception. |

## Primary sources

- European Commission, Cyber Resilience Act policy page:
  <https://digital-strategy.ec.europa.eu/en/policies/cyber-resilience-act>
- Regulation (EU) 2024/2847, EUR-Lex CELEX 32024R2847:
  <https://eur-lex.europa.eu/legal-content/EN/TXT/?uri=CELEX:32024R2847>
- Commission services, FAQs on the Cyber Resilience Act (non-binding; v1.3 of
  2026-07-01 as consulted 2026-07-27): §4.5.2 subscription-tied support period,
  §4.2.5 tailor-made carve-out, §4.3.2 latest-version escape:
  <https://ec.europa.eu/newsroom/dae/redirection/document/122331>
- Commission guidance C/2026/6013, Official Journal of 2026-11-17, first published on
  2026-07-27 as C(2026) 5252 (non-binding; five years as safeguard not default ¶126, period per
  substantially modified version ¶128, awareness ¶211-215). Those paragraphs were read on
  2026-12-23: <https://eur-lex.europa.eu/legal-content/EN/TXT/?uri=OJ:C_202606013>
- ENISA, single reporting platform (SRP), read on 2026-12-23:
  [overview](https://www.enisa.europa.eu/topics/product-security/vulnerability-services/eu-incident-response-and-cyber-crisis-management/single-reporting-platform-srp),
  [FAQ](https://www.enisa.europa.eu/topics/product-security/vulnerability-services/eu-incident-response-and-cyber-crisis-management/single-reporting-platform-srp/frequently-asked-questions),
  [SRP Glossary](https://www.enisa.europa.eu/topics/product-security/single-reporting-platform-srp/cra-srp-glossary2),
  [list of coordinators](https://www.enisa.europa.eu/topics/product-security/vulnerability-services/eu-incident-response-and-cyber-crisis-management/single-reporting-platform-srp/list-of-csirts-designated-as-coordinators)
- INCIBE-CERT, reporting under the CRA, read on 2026-12-23:
  <https://www.incibe.es/en/incibe-cert/about-us/reporting-vulnerabilities-incidents-CRA>
- Commission Delegated Regulation (EU) 2026/881 (delayed-dissemination conditions):
  <https://eur-lex.europa.eu/eli/reg_del/2026/881/oj/eng>
- Regulation (EEC, Euratom) 1182/71 (time-period rules: hour clocks include weekends
  and holidays): <https://eur-lex.europa.eu/eli/reg/1971/1182/1971-06-08/eng>

CRA article references used here include Articles 13, 14, 16, 17, 63, 69, and 71.

## Verification and watch

Legal text read: 2026-07-28. The ENISA and INCIBE-CERT pages and the paragraphs of the
Commission guidance cited here: 2026-12-23.

Watch items:

- ENISA's SRP FAQ, SRP Glossary and list of coordinators, which change: verify the templates
  against the Glossary before a real report.
- The Spanish act that designates the coordinator, and Spain's market-surveillance authority:
  only a draft Royal Decree was identified on 2026-07-28; never cite the draft as law.
- Any Article 14(10) implementing act on notification formats → re-verify templates.
- 2027-12-11: conformity assessment, CE marking, and technical documentation
  obligations apply.
