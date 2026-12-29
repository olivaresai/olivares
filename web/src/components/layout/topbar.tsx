// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Search } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ShellHeaderSlot } from '@/components/ui/page-actions'
import { useCommandStore } from '@/stores/command'
import { BrandMark, ConsoleBrand } from './brand'
import { NotificationBell } from './notification-bell'
import { SidePanelToggle } from './side-panel'
import { TopbarSearchSlot } from './topbar-search'
import { DestinationSections } from './destination-sections'

/**
 * THE HEADER BAR: one flat 52 px row with the place's name and its pages
 * (destination-sections.tsx), the page's actions and notifications. The places and search live in
 * the left navigation; below 761 px, where that is not drawn, the bar opens with the mark, takes
 * search as one more quiet icon, wraps, and gives the place's pages a second row, and the phone
 * bar's More opens the navigation as a drawer. The version, the engine, the stops and Stop all
 * live in the status bar (status-bar.tsx); the theme and settings in the account menu. Its
 * hairline shows once a document scrolls under it (index.css).
 *
 * The side panel's toggle shows only on a page that declares a panel (side-panel.tsx).
 */
export function Topbar() {
  const { t } = useTranslation(['nav', 'common'])
  const setCommandOpen = useCommandStore((s) => s.setOpen)

  return (
    <header
      data-slot="topbar"
      className="flex h-[52px] min-h-[52px] shrink-0 flex-nowrap items-center gap-4 border-b border-line bg-canvas pr-3 pl-4.5 max-[760px]:h-auto max-[760px]:flex-wrap max-[760px]:gap-2.5 max-[760px]:px-4 print:hidden"
    >
      {/* On a phone there is no sidebar: the bar opens with the mark, a decoration. */}
      <ConsoleBrand place="mark" className="size-6 shrink-0 min-[761px]:hidden">
        <BrandMark className="size-6 shrink-0 text-text min-[761px]:hidden" />
      </ConsoleBrand>
      <DestinationSections />
      <div className="ml-auto flex shrink-0 items-center gap-1.5 max-[760px]:-mr-1 max-[760px]:gap-0">
        {/* A place whose list is a query (the Ledger) puts its own field here. */}
        <TopbarSearchSlot
          fallback={
            <Button
              variant="ghost"
              size="icon"
              offlineOk
              onClick={() => setCommandOpen(true)}
              aria-label={t('nav:shell.searchCommands')}
              title={t('nav:shell.searchCommands')}
              aria-keyshortcuts="Control+K Meta+K"
              className="min-[761px]:hidden"
            >
              <Search aria-hidden />
            </Button>
          }
        />
        <ShellHeaderSlot part="actions" />
        <NotificationBell />
        <SidePanelToggle />
      </div>
    </header>
  )
}
