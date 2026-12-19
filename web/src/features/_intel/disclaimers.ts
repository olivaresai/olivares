// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE DEFECT THIS CLOSES, and it is not where it first appeared to be.
//
// The Compliance console renders, at the top of its front page, an English sentence
// under Spanish copy: "Technical control-status mapping derived from observed
// platform evidence. NOT a certification and NOT legal advice."
//
// It looked like a hardcoded literal in web/src/features/compliance/fixtures.ts. It
// is not: that file is a TEST MIRROR and says so. The string is
// modules/compliance/report.go reportDisclaimer — a BACKEND constant stamped on every
// reporting response, which the console renders verbatim (DisclaimerNote, 20 call
// sites). Putting a translated key in a catalog and stopping there would have changed
// nothing a user sees: the console would still paint whatever the server sent.
//
// Why the console translates it rather than the engine:
//
//   - The engine has NO internationalisation at all. Measured 2026-08-08: zero Go
//     files read Accept-Language, and there is no message catalog. Translating there
//     means building that plumbing AND rendering sixteen legal paragraphs into six
//     languages — which our own rules route to a Codex sol-max pass, not to a
//     session's spare hour. That work is declared, not silently skipped.
//   - The reader's language is a console concern. The console already resolves it.
//
// What this must NOT become is the console INVENTING legal text. The rule the
// compliance views state (components.tsx: "the framework's OWN disclaimer from the
// engine, never invented") is preserved by three constraints:
//
//   1. Matching is EXACT against the engine's canonical English. Anything the engine
//      sends that is not byte-identical to a string below renders untouched. A
//      composed disclaimer (the OSCAL export appends its own sentence to this one) is
//      therefore NOT half-translated: it stays whole, in English.
//   2. scripts/check-i18n-disclaimers.mjs fails if a canonical string here stops
//      appearing verbatim in modules/compliance, so an edit to the Go wording cannot
//      leave a translation quietly claiming to be that text.
//   3. The same gate counts every engine disclaimer that has NO entry here and fails
//      when that number grows, so the residue is a number we publish rather than a
//      thing we forgot.

/**
 * KNOWN_DISCLAIMERS maps an engine disclaimer's canonical English, exactly as
 * modules/compliance emits it, to its key in the `intel` namespace under
 * `disclaimers.`.
 *
 * Adding an entry is a two-file change plus nine catalogs, and the gate enforces
 * both halves. Do not add one whose translation has not been reviewed for POLARITY:
 * every sentence here exists to say what the product is NOT.
 */
export const KNOWN_DISCLAIMERS: Readonly<Record<string, string>> = {
  // The dependency-free disclaimer gate reads single-quoted canonical keys.
  // prettier-ignore
  'Draft ISO/IEC 42001:2023 certification-readiness pack based on Olivares AI\'s current assessment and operator-supplied context. All artifacts are drafts; a competent person must review them before submission to a certification body, auditor or buyer. This pack provides neither certification nor conformity assurance nor legal advice. Certification requires an accredited body (ISO/IEC 42006:2025). Control status reflects current tenant evidence; gaps remain unsatisfied.':
    'aimsPack',
  'Technical control-status mapping derived from observed platform evidence. NOT a certification and NOT legal advice.':
    'report',
  // prettier-ignore
  'ICT third-party provider concentration-risk view derived strictly from live control-plane telemetry (configured providers, models, sessions, departments/workspaces, MCP servers, and stored DORA Registers of Information). It is decision support for Regulation (EU) 2022/2554 Art. 29 oversight; it does NOT include off-platform contractual spend or legal substitutability determinations and is NOT a compliance certification.':
    'doraConcentration',
  // prettier-ignore
  'EU AI Act Art. 4 AI literacy and policy-acknowledgment evidence export (Regulation (EU) 2024/1689 as amended by Regulation (EU) 2026/1744). Derived from committed tenant AI-use policy acceptances, active user roster coverage, and recorded operator training attestations. Technical evidence and decision support only — not legal advice or regulatory certification.':
    'euAiActLiteracy',
  // prettier-ignore
  'EU AI Act Art. 26 Deployer & Annex IV technical-documentation evidence bundle (Regulation (EU) 2024/1689 as amended by Regulation (EU) 2026/1744). Assembled from committed control-plane records and operator-supplied context. Sections the platform cannot observe are explicitly marked operator_input_required. Technical evidence and decision support only — not a conformity assessment or certification.':
    'euAiActDeployer',
  // prettier-ignore
  'GDPR Article 30 Record of Processing Activities (Regulation (EU) 2016/679) derived from live tenant, workspace, provider, model, connector, retention, and legal-hold metadata merged with optional operator legal input. Fields marked operator_input_required cannot be observed by the control plane and must be completed by the controller or Data Protection Officer. This export is decision support and technical evidence, not legal advice or regulatory certification.':
    'gdprRopa',
  // prettier-ignore
  'GDPR Article 35 Data Protection Impact Assessment evidence dossier (Regulation (EU) 2016/679) combining live technical safeguards with operator-supplied legal assessments. Every human legal judgment omitted from input is explicitly marked operator_input_required. This dossier is decision support, not legal advice or supervisory approval.':
    'gdprDpia',
  // prettier-ignore
  'GDPR Articles 15 and 20 Data Subject Access and Portability export (Regulation (EU) 2016/679). Third-party personal data and secret/credential material have been strictly excluded or redacted in accordance with Article 15(4) and accounted for in redaction_report. Review this bundle before disclosure to the data subject.':
    'gdprDsar',
}

/** The catalog key for an engine disclaimer, or null when we do not know it. */
export function disclaimerKey(text: string | undefined): string | null {
  if (!text) return null
  return KNOWN_DISCLAIMERS[text.trim()] ?? null
}
