// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useCallback } from 'react'
import {
  isPaidEdition,
  type Edition,
  type PaidEdition,
} from '@/components/ui/edition-note'
import { commercialBuild } from '@/lib/edition'
import { useServerInfo } from '@/lib/hooks/use-server-info'

type EditionFacts = {
  edition?: string
  /** The signed entitlement. The enterprise value includes contractual scope.
   * Absent on an engine that does not name it. */
  licensed_edition?: string
  license?: { status: string; support_profile?: string }
}

/** A build is not a licence. Only current valid commercial facts get a badge: the edition
 * the engine names, else the guess from the support profile. */
export function commercialEdition(
  info: EditionFacts | undefined,
): PaidEdition | null {
  if (!commercialBuild(info)) return null
  if (info.licensed_edition !== undefined)
    return isPaidEdition(info.licensed_edition) ? info.licensed_edition : null
  if (info.license?.status !== 'valid') return null
  return info.license.support_profile === 'enterprise'
    ? 'enterprise'
    : 'business'
}

/** The editions in the engine's order: each holds what the ones before it hold. */
const EDITION_ORDER: readonly Edition[] = [
  'community',
  'engineer',
  'business',
  'enterprise',
]

/**
 * Whether the licensed edition holds what `minimum` holds: the engine's own rule
 * (license.EditionCovers, core/license/envelope.go). An absent minimum is always held; an
 * unknown or absent licensed value holds nothing above Community.
 */
export function editionCovers(
  licensed: string | null | undefined,
  minimum?: PaidEdition,
): boolean {
  if (!minimum) return true
  const rank = (EDITION_ORDER as readonly unknown[]).indexOf(licensed)
  return rank >= EDITION_ORDER.indexOf(minimum)
}

/** A registry view or a closed row: the lowest edition that holds it, if any, and whether
 * what it stores stays readable below that edition. */
type Placed = { minEdition?: PaidEdition; readsBelow?: boolean }

/** What navigation asks of a view: `listedBelow` is an open read of every edition. */
type Listed = Placed & { listedBelow?: boolean }

/** A successful server-info response supplies the current licence. A failed
 * refresh retires its cached entitlement until a subsequent request succeeds. */
export function useHeldEdition(): {
  status: 'pending' | 'failed' | 'resolved'
  answered: boolean
  licensed: string | undefined
} {
  const info = useServerInfo()
  const answered = info.isSuccess === true
  const facts: EditionFacts | undefined = answered ? info.data : undefined
  return {
    status: answered ? 'resolved' : info.isError ? 'failed' : 'pending',
    answered,
    licensed: commercialBuild(facts) ? facts.licensed_edition : undefined,
  }
}

/** Stored data can be read under a lower licence only in the build that carries the
 * capability. Wait for a successful server answer before opening the read or its controls. */
/** Whether a license status holds the grant: Verified.Edition in core/license/envelope.go
 * also holds it during grace and for a perpetual licence. */
export function licenseInEffect(status: string | undefined): boolean {
  return status === 'valid' || status === 'grace' || status === 'perpetual'
}

export function useLicensedCapability(minimum: PaidEdition) {
  const info = useServerInfo()
  const facts = info.isSuccess === true ? info.data : undefined
  const licensed = commercialBuild(facts) ? facts.licensed_edition : undefined
  const status = facts?.license?.status
  const active = licenseInEffect(status)
  const resolved =
    active || ['none', 'expired', 'revoked', 'invalid'].includes(status ?? '')
  const readsStored =
    resolved && EDITION_ORDER.some((edition) => edition === licensed)
  const canAuthor = active && editionCovers(licensed, minimum)
  // The engine's license status (none, invalid, valid, grace, expired, revoked) of a
  // commercial build; undefined on a Community build or before the engine answers.
  const licenseStatus = commercialBuild(facts)
    ? facts.license?.status
    : undefined
  return { readsStored, canAuthor, licenseStatus }
}

/**
 * Whether a view (or a closed row) opens at the edition this installation holds. Below its
 * edition a view whose stored data stays readable (`readsBelow`) still opens while its
 * module runs (`moduleOn`); with the module off there is nothing to read. The open read of
 * every edition (`listedBelow`, the proof of origin) is never the edition's to
 * close: with its module off, turning that module on opens it (the engine lets any edition
 * turn on a module that serves such a read, core/api moduleAboveEdition), so the route says
 * that instead of the edition line. This is the route's question (RequirePermission) and the
 * page links'; what navigation lists is `useListedAtEdition`.
 */
export function useOpensAtEdition(): (
  view: Listed,
  moduleOn?: boolean,
) => boolean {
  const { answered, licensed } = useHeldEdition()
  const readsStored = EDITION_ORDER.some((edition) => edition === licensed)
  return useCallback(
    (view: Listed, moduleOn = true) =>
      editionCovers(licensed, view.minEdition) ||
      (answered &&
        view.readsBelow === true &&
        (view.listedBelow === true || (readsStored && moduleOn))),
    [answered, licensed, readsStored],
  )
}

/** Whether a view that opens here opens only for what it stored: it reads below its edition,
 * and the license does not hold that edition. Its reads and removals are offered there, and
 * nothing computed or created is (stored-only.ts). */
export function useStoredOnlyView(): (view: Listed) => boolean {
  const { answered, licensed } = useHeldEdition()
  return useCallback(
    (view: Listed) =>
      answered &&
      view.readsBelow === true &&
      view.listedBelow !== true &&
      !editionCovers(licensed, view.minEdition),
    [answered, licensed],
  )
}

/**
 * Whether navigation lists a view (the sidebar, the palette and the `g` keys share the
 * answer): only where the edition held here holds it. A view that reads below its edition
 * still opens at its address (`useOpensAtEdition`) and is a closed row for an
 * administrator, but it is no entry of the Community console: Community shows what
 * Community has. `listedBelow` is the one exception, an open read of every edition.
 */
export function useListedAtEdition(): (view: Listed) => boolean {
  const { answered, licensed } = useHeldEdition()
  return useCallback(
    (view: Listed) =>
      editionCovers(licensed, view.minEdition) ||
      (answered && view.listedBelow === true),
    [answered, licensed],
  )
}

/**
 * A capability the engine places on a route outside the modules (server-info
 * `placement.routes`, keyed by the stable capability an edition refusal carries): the edition
 * that holds it, and whether the edition held here holds it. Read from the engine's own
 * table after it answers. An unanswered placement is closed.
 */
export function usePlacedCapability(capability: string): {
  held: boolean
  edition?: PaidEdition
} {
  const info = useServerInfo()
  const opens = useOpensAtEdition()
  const edition = info.data?.placement?.routes.find(
    (row) => row.capability === capability,
  )?.edition
  return {
    held: info.isSuccess === true && opens({ minEdition: edition }),
    edition,
  }
}
