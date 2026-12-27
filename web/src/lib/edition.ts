// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { TFunction } from 'i18next'

/**
 * Whether a server-info `edition` names a Community build: a build fact, not a license. A
 * Community engine answers the Business routes with 501, so a page asks `isCommunityEdition`
 * instead of probing for the refusal. Only an answer that says "community" counts: an absent
 * edition (an embedder that names none) is unknown, and the page then asks as it always did.
 */
export function isCommunityEdition(edition: string | undefined): boolean {
  return edition === 'community'
}

/** The server identifies the licensed build by either of these wire values. A Community
 * build enforces its own placement even when it holds a commercial license. */
export function commercialBuild<T extends { edition?: string }>(
  info: T | undefined,
): info is T {
  return ['business', 'enterprise'].includes(info?.edition ?? '')
}

/** Values reported by the server. The enterprise value identifies contractual scope. */
export type EditionKey = 'community' | 'engineer' | 'business' | 'enterprise'

const LICENSED_EDITIONS: readonly string[] = [
  'engineer',
  'business',
  'enterprise',
]

/**
 * Which edition to name, from server-info's (or the license read's) build `edition` and
 * `licensed_edition`. Olivares AI Engineer and Olivares AI Business use the licensed build. Its build
 * string is "enterprise": on it the edition the live license entitles decides, and with no live
 * license (the engine sends community) it serves Community and is named so, as `olivares version`,
 * `olivares license status` and Settings › Edition name it; only an answer without a licensed
 * edition this console knows names the build, Business. A Community build is Community whatever
 * license it holds: it switches to the licensed build first. Undefined for a build this console
 * does not know.
 */
export function editionKey(
  edition: string | undefined,
  licensed?: string,
): EditionKey | undefined {
  if (edition === 'community') return 'community'
  if (edition !== 'enterprise') return undefined
  if (licensed === 'community') return 'community'
  return licensed !== undefined && LICENSED_EDITIONS.includes(licensed)
    ? (licensed as EditionKey)
    : 'business'
}

/** An edition by its product name, which every language keeps in Latin script. */
export function nameOfEdition(key: EditionKey, t: TFunction): string {
  return t(`settings:edition.editions.${key}`)
}

/** A build's edition as the product names it (editionKey), or undefined for a build it does
 * not know. Pass the live license's `licensed_edition` so the licensed build names the edition
 * and the scope of any contract. */
export function editionName(
  edition: string | undefined,
  t: TFunction,
  licensed?: string,
): string | undefined {
  const key = editionKey(edition, licensed)
  return key ? nameOfEdition(key, t) : undefined
}
