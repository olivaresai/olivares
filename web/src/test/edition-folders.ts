// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * WHETHER THIS TREE HOLDS THE EDITION FOLDERS. A folder
 * `ci/edition-paths.tsv` places above Community is withheld from the Community export; this
 * development tree and the licensed build hold it. A census that sweeps the console's
 * sources reads its floor from the tree it runs in, so an exported tree is held to what it
 * contains and an empty sweep still cannot read as clean.
 *
 * Light on purpose (no registry import): a census that only reads files may use it.
 */
export const HOLDS_EDITION_FOLDERS =
  Object.keys(import.meta.glob('/src/features/*/edition-views.tsx')).length > 0

/**
 * The views whose source only the licensed overlay holds: policy export to AWS AgentCore is
 * Olivares AI Business, and session templates are Olivares AI Engineer as a whole (EDITIONS
 *), so this tree registers no view for them while their translations, labels and census
 * paths stay here. A licensed build registers them through the overlay's own edition folders;
 * the console's censuses count them as moved, not lost.
 */
export const OVERLAY_VIEW_IDS: readonly string[] = [
  'agentcoreExport',
  'workspace-templates',
]

/**
 * The overlay views whose nav labels this tree holds. The labels live with the edition folders
 * the licensed overlay builds on (features/governance/i18n/<language>/nav.json and
 * features/workspace-templates/, both Engineer in ci/edition-paths.tsv): this development tree
 * holds them, and the Community export withholds them with those folders. There no view of
 * theirs is registered, the navigation places only registered views (navigation/model.ts),
 * so nothing paints their key and no label is owed.
 */
export const OVERLAY_LABELLED_VIEW_IDS: readonly string[] =
  HOLDS_EDITION_FOLDERS ? OVERLAY_VIEW_IDS : []

/** The floor of a sweep over the whole console: `full` where the tree holds the edition
 * folders, `community` in the exported tree. */
export const floorFor = (full: number, community: number): number =>
  HOLDS_EDITION_FOLDERS ? full : community
