// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ComponentProps, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { STATE_TITLE } from '@/components/ui/state-primitives'
import { cn } from '@/lib/utils'
import { ThemeToggle } from './theme-toggle'
import { ConsoleBrand, Wordmark } from './brand'

/** Shell for the unauthenticated surfaces (login, first-boot setup, invitations):
 * the product's lockup, then the page's one small sheet (`AuthSheet`), centred
 * in one column on the frame ground, with a corner theme toggle.
 *
 * ONE COLUMN. The page is the form: the lockup names the product, the sheet
 * does the one job, and nothing stands beside it (the slogan column that used
 * to sit on the left is gone). The lockup is the product's own mark and traced
 * name, set larger than in the sidebar; it holds no control, so the tab order
 * stays skip link, theme toggle, then the form.
 *
 * On a phone the column keeps the page's 16 px gutter, so the sheet runs edge
 * to edge inside it; the column grows with its content and the page scrolls,
 * so a long step (the second-factor enrolment) never slides under the lockup.
 * From 432 px up the sheet is 400 px wide (CONCEPT 4.12): the column is that
 * plus the two gutters.
 *
 * ⛔ WHY THE CONTENT GOES IN `<main>` AND NOT IN A `<div>` — measured on 2026-08-18 when capturing these
 *    screens for the public documentation: `/login` and `/accept-invite` rendered **with no
 *    `main` region at all**, and `<main id="main-content">` exists only in `app-layout.tsx`, which is the
 *    AUTHENTICATED layout. That is: the whole app satisfies the block bypass (WCAG 2.4.1) except
 *    precisely on the screens a customer sees BEFORE having an account.
 *
 *    And there is a detail that makes it worse than it sounds: the ERROR pages —`not-found.tsx`,
 *    `route-error.tsx`— do bring their `<main>`. The landmark structure was in place everywhere
 *    except the front door, so a screen reader that navigates by landmarks
 *    found nothing to jump to precisely where there is a form to fill in.
 *
 * ⚠ The `id` is the SAME as the authenticated layout's on purpose. There are never two screens at once, and
 *   having the anchor named the same in both halves of the product is what lets the skip
 *   link —today only in the authenticated layout— work here the day it is added, without a second name. */
export function AuthShell({ children }: { children: ReactNode }) {
  const { t } = useTranslation('common')
  return (
    <div className="relative flex min-h-svh flex-col bg-frame">
      <a
        href="#main-content"
        onClick={() => {
          document.getElementById('main-content')?.focus()
        }}
        className="sr-only z-50 rounded-md outline-none focus-visible:not-sr-only focus-visible:absolute focus-visible:left-2 focus-visible:top-2 focus-visible:bg-accent focus-visible:px-3 focus-visible:py-2 focus-visible:text-body focus-visible:font-medium focus-visible:text-accent-foreground focus-ring"
      >
        {t('common:a11y.skipToContent')}
      </a>
      <div className="absolute top-4 right-4 z-10">
        <ThemeToggle />
      </div>
      <main
        id="main-content"
        tabIndex={-1}
        className="flex flex-1 flex-col outline-none"
      >
        <div className="mx-auto flex w-full max-w-[27rem] flex-1 flex-col justify-center gap-7 px-4 py-14">
          <ConsoleBrand place="public">
            <Wordmark className="gap-3 self-center [&>svg:first-child]:size-[2.125rem] [&>svg:last-child]:h-[1.1875rem]" />
          </ConsoleBrand>
          {children}
        </div>
      </main>
    </div>
  )
}

/** The one sheet of a public page: 400 px of the canvas surface inside the one
 * line every panel has, holding the page's h1 (`AuthTitle`), its sentence and
 * its form at an even 18 px rhythm. */
export function AuthSheet({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="auth-sheet"
      className={cn(
        'flex w-full flex-col gap-4.5 rounded-panel bg-canvas p-6 shadow-[var(--shadow-card)] sm:p-8',
        className,
      )}
      {...props}
    />
  )
}

/** The h1 of a public page: the 22 px title a page that is one message wears. */
export function AuthTitle(props: ComponentProps<'h1'>) {
  return <h1 className={STATE_TITLE} {...props} />
}
