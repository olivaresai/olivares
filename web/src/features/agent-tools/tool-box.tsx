// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// One boxed list per installed tool (a GNOME boxed list): the tool row, then a row per
// profile, then "+ Add profile". What the engine prints about the install (paths, the
// probe, the log) lives behind the tool's menu, not in the list.
import { MoreHorizontal, Plus } from 'lucide-react'
import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Card, CardHeader, CardTitle } from '@/components/ui/card'
import { DisabledReason } from '@/components/ui/disabled-reason'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { ToolMark } from '@/features/agentops/tool-mark'

export function ToolBox({
  driver,
  name,
  version,
  source,
  updateTo,
  onUpdateTo,
  onUpdate,
  onDetails,
  updateDisabled,
  updateDisabledReason,
  onAdd,
  children,
}: {
  driver: string
  name: string
  version?: string
  /** Where the tool comes from, when not from its vendor alone: «ACP Registry». */
  source?: string
  /** A release newer than `version` that the engine knows exists: «Update to x». */
  updateTo?: string
  /** Review `updateTo` (the page's install review). */
  onUpdateTo?: () => void
  /** Plan the latest release of the tool, from the menu, while the newest is unknown. */
  onUpdate?: () => void
  updateDisabled?: boolean
  /** Why update actions are disabled, shown beside the button when `updateDisabled` is true. */
  updateDisabledReason?: string
  /** Open the install details sheet. */
  onDetails: () => void
  /** Open Add profile; omitted for a tool that has no profiles. */
  onAdd?: () => void
  /** The profile rows (`li`) or, for a service, its own panel. */
  children: ReactNode
}) {
  const { t } = useTranslation('agentTools')
  const id = useId()
  return (
    <Card
      id={`tool-${driver}`}
      role="region"
      tabIndex={-1}
      aria-labelledby={id}
      data-testid={`tool-${driver}`}
      className="overflow-hidden"
    >
      <CardHeader className="flex-wrap items-center gap-y-2">
        <ToolMark driver={driver} size="lg" />
        <CardTitle id={id}>{name}</CardTitle>
        {version ? (
          <span className="text-overline text-text-3">{version}</span>
        ) : null}
        {source ? (
          <span className="text-overline text-text-3">{source}</span>
        ) : null}
        <span className="flex-1" />
        {updateTo && onUpdateTo ? (
          <DisabledReason
            mode="native"
            layout="inline"
            disabled={!!updateDisabled}
            reason={updateDisabledReason || t('tool.updateUnavailable')}
          >
            <Button
              variant="outline"
              size="sm"
              disabled={updateDisabled}
              onClick={onUpdateTo}
            >
              {t('tool.updateTo', { version: updateTo })}
            </Button>
          </DisabledReason>
        ) : null}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon"
              aria-label={t('tool.menu', { name })}
              title={t('tool.menu', { name })}
            >
              <MoreHorizontal />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {onUpdate ? (
              <DropdownMenuItem
                disabled={updateDisabled}
                title={
                  updateDisabled
                    ? updateDisabledReason || t('tool.updateUnavailable')
                    : undefined
                }
                onSelect={onUpdate}
              >
                {t('tool.update')}
              </DropdownMenuItem>
            ) : null}
            <DropdownMenuItem onSelect={onDetails}>
              {t('tool.details')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </CardHeader>
      {/* A note belongs to the row above it: no line between them. */}
      <ul className="divide-y divide-line border-t border-line [&>li:has(+[data-note])]:border-b-0">
        {children}
        {onAdd ? (
          <li>
            <Button
              variant="ghost"
              className="h-12 w-full justify-start rounded-none px-4 text-text-2"
              onClick={onAdd}
              aria-label={t('profiles.addTo', { name })}
            >
              <Plus aria-hidden />
              {t('profiles.add')}
            </Button>
          </li>
        ) : null}
      </ul>
    </Card>
  )
}
