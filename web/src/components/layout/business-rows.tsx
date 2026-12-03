// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT A HIGHER EDITION ADDS HERE: after the page's own content, one closed, dashed row per
// capability it adds on this page (businessRows): «Business adds:», then its line, the edition's
// whole name and a chevron to that edition's page. The registered views placed above Community that a place
// closes are one row per edition, naming them and opening the first, whose address says the
// edition line. Faint and quiet: no accent, no tab, no page; nothing here starts what only
// that edition performs. For an administrator only, who can add a license (the license
// tab's gate): a member could never open what the rows describe. A row shows exactly where
// the edition held here does not hold it.
//
// Not under a work-frame page (Sessions, Files): that surface reaches the status bar, and a
// strip between them was a third bottom band on the work screen. There the same rows end the
// place's More menu (destination-sections.tsx), read from the same useBusinessRows.
import type { TFunction } from 'i18next'
import { useRouterState } from '@tanstack/react-router'
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'
import { Badge } from '@/components/ui/badge'
import { buttonVariants } from '@/components/ui/button'
import {
  EDITION_NAMES,
  PRICING_URL,
  type PaidEdition,
} from '@/components/ui/edition-note'
import { BUSINESS_URL, withheldEditionView } from '@/features/business-build'
import {
  useHeldEdition,
  useListedAtEdition,
} from '@/features/console/commercial-edition'
import { resolveLocation, viewLabel } from '@/features/navigation/model'
import { businessRows, type ClosedRow } from '@/features/navigation/places'
import { useAuth } from '@/lib/auth/context'
import { frameFor } from './page-frames'
import { localeTag } from '@/lib/i18n'

/** Settings > Edition: the editions side by side, and where a license is added. */
const EDITIONS_PAGE = '/settings?section=edition'

const ROW =
  'flex min-h-9 min-w-0 flex-1 items-center gap-2 rounded-ctl py-1.5 text-body text-text-3 outline-none transition-colors duration-fast hover:text-text-2 focus-ring'

/** The edition's word alone, for the lead-in «Business adds:»; the badge beside it says the whole name. */
const editionWord = (edition: PaidEdition) =>
  EDITION_NAMES[edition].replace(/^Olivares AI /, '')

/**
 * The closed rows of the page at this address: for a system administrator, on a place's lead
 * page itself (never an address under it: a work item, a recording's viewer), the rows whose
 * edition the one held here does not hold.
 */
export function useBusinessRows(): readonly ClosedRow[] {
  const { isSuperadmin } = useAuth()
  const { answered } = useHeldEdition()
  const listed = useListedAtEdition()
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const location = resolveLocation(pathname)
  // The page itself, never an address under it (a work item, a recording's viewer).
  const rows =
    answered &&
    isSuperadmin &&
    location.kind === 'view' &&
    location.view.path === pathname.replace(/\/+$/, '')
      ? businessRows(location.view.id, (row) => !listed(row))
      : []
  return rows
}

/** A view's localized name for a closed row: its nav label where the folder is mounted,
 *  else its edition capability or module name from the Community i18n bundles. */
function closedViewLabel(t: TFunction, view: string): string {
  const nav = t(`nav:items.${view}`, { defaultValue: '' })
  if (nav) return nav
  const cap = withheldEditionView(view)?.capability
  if (cap) {
    const own = t(`common:edition.capabilities.${cap}`, { defaultValue: '' })
    if (own) return own
    const mod = t(`settings:modules.names.${cap}`, { defaultValue: '' })
    if (mod) return mod
  }
  return viewLabel(t, view)
}

/** A row's words: the views it closes, joined in the language's own list form, or the
 *  capability's own line for a row that is not a registered view. */
export function closedRowLabel(
  t: TFunction,
  language: string,
  { id, path, views = [id] }: ClosedRow,
): string {
  if (!path) return t(`nav:business.${id}`)
  const labels = [...new Set(views.map((view) => closedViewLabel(t, view)))]
  return new Intl.ListFormat(localeTag(language), {
    type: 'conjunction',
  }).format(labels)
}

/** Where a row leads when it is not a registered view: the edition's own page. */
export function closedRowSite({ minEdition }: ClosedRow): string {
  return minEdition === 'business' ? BUSINESS_URL : PRICING_URL
}

export function BusinessRows() {
  const { t, i18n } = useTranslation(['nav', 'common', 'settings'])
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const rows = useBusinessRows()
  if (rows.length === 0 || frameFor(pathname) === 'work') return null
  return (
    <ul data-slot="business-rows" className="mt-6 flex flex-col gap-2">
      {rows.map((row) => {
        const edition = (
          <span className="ml-auto flex shrink-0 items-center gap-1.5">
            <Badge variant="neutral">{EDITION_NAMES[row.minEdition]}</Badge>
            <ChevronRight aria-hidden="true" className="size-3.5" />
          </span>
        )
        const label = closedRowLabel(t, i18n.language, row)
        return (
          <li
            key={row.id}
            className="flex items-center gap-2 rounded-ctl border border-dashed border-border px-3"
          >
            {/* Beside the link, not inside it: the link's own name stays the capability and the edition. */}
            <span className="shrink-0 text-body text-text-3">
              {t('closedRowLead', { edition: editionWord(row.minEdition) })}
            </span>
            {row.path ? (
              <AppLink href={row.path} className={ROW}>
                {label} {edition}
              </AppLink>
            ) : (
              <a
                href={closedRowSite(row)}
                target="_blank"
                rel="noopener noreferrer"
                className={ROW}
              >
                {label} {edition}
              </a>
            )}
            {/* The way on ( V27): the page that compares the editions. */}
            <AppLink
              href={EDITIONS_PAGE}
              className={buttonVariants({ variant: 'ghost', size: 'sm' })}
            >
              {t('seeEditions')}
            </AppLink>
          </li>
        )
      })}
    </ul>
  )
}
