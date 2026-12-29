<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Internationalization: current posture and roadmap

> Procurement asks two distinct questions here: *what languages does the product
> support today* and *what comes next*. Both below. Companion artifact: the accessibility ACR
> (`docs/accessibility/VPAT-olivares-admin.md`): language and accessibility are
> assessed together in EU public procurement (EN 301 549 / EAA).

## Today (verified in-tree, 2026-11-14)

| Surface | Languages | Mechanism |
|---|---|---|
| Product console (`web/`) | **11 locales: English, Spanish, German, French, Italian, Japanese, Korean, Russian, Chinese, Ukrainian, Portuguese** | Fully externalized strings: namespaced locale JSON (`web/src/lib/i18n/locales/{en,es,de,fr,it,ja,ko,ru,zh,uk,pt}/`), i18next with browser language detection, persisted user choice, and `<html lang>` kept in sync (an accessibility requirement, WCAG 3.1.1, see the ACR); cross-locale key parity is CI-gated (`scripts/check-i18n-parity.mjs`) |
| Product documentation site (`docs-site/`) | **7 languages: English (authoritative) + es, zh, ru, ja, de, fr** (the list of `docs-site/src/site-locales.mjs`) | Astro/Starlight; every English page has a file in each of the other six languages, except those that `docs-site/i18n-parity-waivers.json` names with the reason (checked 2026-12-27); every translated page carries a banner disclosing machine translation and linking the authoritative English page |
| README | **10 languages: English + de, es, fr, ja, ko, pt, ru, uk, zh** (the files `README*.md`) | `README.{de,es,fr,ja,ko,pt,ru,uk,zh}.md`, per-locale in-page nav anchors verified |
| Public marketing website (separate repo) | **13 languages: en, es, fr, de, it, pt, nl, ja, ko, ru, uk, zh, pl** | Per-locale static builds; the list is `locales` in the site's `astro.config.mjs` |
| Trust & procurement package (this directory), SECURITY/SUPPORT | English (the lingua franca of security review) | Markdown |
| EU procurement aid | The MCC-AI clauses themselves are published by the Commission in **24 EU languages**: useful to buyers regardless of our doc languages ([mcc-ai-crosswalk.md](./mcc-ai-crosswalk.md)) | - |

Documentation exists in the 7 languages of the docs-site row. The README promises
three more (ko, pt, uk) and the website six more (it, nl, pl, ko, pt, uk), so a reader
of the README or the site in one of those languages follows a link to English
documentation. Which pages of the site link to documentation by locale is decided in the
site repository and is not checked here.

Translation status: non-English docs-site pages are machine translations behind
an explicit banner (machine-translated · English is authoritative · native review
pending); the README translations carry no such banner today. Spanish had a full
native review pass over the 2026-06-29 snapshot (console and all docs-site pages
as of that date); pages edited since then, including the 2026-08-01 count
corrections, have not had a native pass, so the conservative Spanish banner
stays. Native-speaker review of de, fr, it, ja, ko, pt, ru, uk and zh is still **pending**.

Architecture readiness: adding a console locale is **additive**, translate the
JSON namespaces and register the locale; no string extraction work remains,
because no UI strings are hard-coded (that work is done).

## Roadmap

| Phase | Content | Status / trigger |
|---|---|---|
| 1 | Console EN/ES | **Shipped** |
| 2 | docs-site full Spanish locale | **Shipped** (verified 2026-08-01) |
| 3 | Console DE/FR/JA/RU/ZH; docs-site + README in de/fr/ja/ru/zh (machine-translated, banner-disclosed) | **Shipped** (verified 2026-08-01) |
| 4 (pending) | Native-speaker review of the machine-translated locales: de, fr, it, ja, ko, pt, ru, uk, zh (Spanish already reviewed) | Not started. No date. |
| 4a | Console IT | **Shipped** (model-reviewed translation; native Italian review pending) |
| 4b | Console KO | **Shipped** (model-reviewed translation; native Korean review pending) |
| 4c | Console UK and PT; README UK, KO and PT | **Shipped** (model-translated; native Ukrainian and Portuguese review pending) |
| 5 (candidate) | Docs-site and README **IT**; docs-site **PT**, **UK** and **KO**; localized VPAT/ACR summaries | When a customer requires it. No date. |

Not planned: right-to-left languages, which need a review of the interface as well as
a translation. The CJK locales (ja, zh, ko) shipped as machine translation; dedicated
CJK typography tuning beyond the default font stack has not been done.
