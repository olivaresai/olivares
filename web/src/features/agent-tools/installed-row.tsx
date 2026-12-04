// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ChevronRight } from 'lucide-react'
import { AppLink } from '@/components/ui/app-link'
import type { ComponentProps, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

/** An item's link: a page of the console moves by the router, a `#tool-…` box is on this page. */
function ItemLink({
  href,
  ...props
}: { href: string } & Omit<ComponentProps<'a'>, 'href'>) {
  return href.startsWith('/') ? (
    <AppLink href={href} {...props} />
  ) : (
    <a href={href} {...props} />
  )
}

/** One kind of resource on one line: its label and what it holds. The chevron opens its
 * detail: each item as a link to its own page, and what decides the row. */
export function InstalledRow({
  label,
  items,
  line,
  state,
  hint,
}: {
  label: string
  items: { key: string; label: string; detail?: string; href?: string }[]
  /** The row's one line when it is not the item names. */
  line?: string
  /** A read still running or failed, or an edition notice: said instead of the items. */
  state?: ReactNode
  hint?: ReactNode
}) {
  const { t } = useTranslation('agentTools')
  const listed = !state && items.length > 0
  const head = (
    <>
      <h3 className="w-32 shrink-0 text-body font-medium text-text">{label}</h3>
      {state ? (
        typeof state === 'string' ? (
          <span
            role="status"
            className="min-w-0 flex-1 break-words text-caption text-text-2"
          >
            {state}
          </span>
        ) : (
          state
        )
      ) : (
        <span
          className={
            listed
              ? 'min-w-0 flex-1 truncate text-body text-text-2'
              : 'min-w-0 flex-1 text-body text-text-3'
          }
        >
          {listed
            ? (line ?? items.map((item) => item.label).join(' · '))
            : t('installed.none')}
        </span>
      )}
    </>
  )
  if (!listed && !hint)
    return <li className="flex items-center gap-4 px-4 py-3">{head}</li>
  return (
    <li>
      <details className="group">
        <summary className="flex cursor-pointer list-none items-center gap-4 px-4 py-3 hover:bg-hover [&::-webkit-details-marker]:hidden focus-ring">
          {head}
          <ChevronRight
            aria-hidden
            className="size-4 shrink-0 text-text-3 transition-transform group-open:rotate-90 motion-reduce:transition-none"
          />
        </summary>
        <div className="flex flex-col gap-2 px-4 pb-3 sm:ps-40">
          {listed ? (
            <ul className="flex flex-wrap gap-x-4 gap-y-1">
              {items.map((item) => (
                <li key={item.key} className="min-w-0">
                  {item.href ? (
                    <ItemLink
                      href={item.href}
                      className="break-words text-body text-foreground underline underline-offset-4"
                    >
                      {item.label}
                    </ItemLink>
                  ) : (
                    <span className="break-words text-body text-text">
                      {item.label}
                    </span>
                  )}
                  {item.detail ? (
                    <span className="ms-1.5 text-overline text-text-3">
                      {item.detail}
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          ) : null}
          {hint ? <p className="text-caption text-text-3">{hint}</p> : null}
        </div>
      </details>
    </li>
  )
}
