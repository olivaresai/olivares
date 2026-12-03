// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The list ceiling of the administration page (V6) and of the lists of the models folder,
// moved here unchanged so the Community console reads it without importing a file the
// export places above Community (ci/edition-paths.tsv: web/src/features/console/api.ts
// names it on its member, invitation and agent lists). features/models/api.ts re-exports it.

/** The REAL ceiling of the generic repository (`maxLimit`, `core/internal/store/sqlstore`). It is
 *  asked for in full on the lists of `features/models`, `features/model-ops` and `features/agent-artifacts`
 *  —NOT on «every list of this module»: the executive dashboard's KPI and the roles section of the
 *  console call `models` and `model-access`/`model-groups` on their own and still have no ceiling;
 *  they are declared in — because the
 *  defect it fixes is not one of performance: without `limit` the engine pages at 100 and the console
 *  dropped the `has_more` it does publish, so a truncated list read as complete. Asking for a thousand
 *  does not remove the truncation: it makes it DECLARABLE.
 *
 *  It is named `EVIDENCE_PAGE` because it was born with the evidence surfaces; the name is kept
 *  so as not to split in two a constant that is ONE —two copies of the same ceiling age apart—. */
export const EVIDENCE_PAGE = 1000
