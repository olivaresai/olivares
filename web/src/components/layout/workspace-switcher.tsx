// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { Check, ChevronsUpDown, Layers } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useAuth } from '@/lib/auth/context'
import { useWorkspaceStore } from '@/stores/workspace'

/** The maximum the generic repository accepts (`maxLimit`, sqlstore/generic.go:29). */
const WORKSPACE_PAGE = 1000

/** The workspace card of the sidebar (redesign §3.2): the initial on an accent tile, the
 * name, and the slug beneath it. Every available workspace is selectable, including
 * the sole workspace. All workspaces remains an explicit scope choice. */
function WorkspaceCardFace({ name, detail }: { name: string; detail: string }) {
  return (
    <>
      <span
        aria-hidden
        className="grid size-7 shrink-0 place-items-center rounded-lg bg-active text-[13px] leading-none font-bold text-text"
      >
        {name.trim().charAt(0).toUpperCase() || '·'}
      </span>
      <span className="flex min-w-0 flex-1 flex-col text-left">
        <span
          className="line-clamp-2 break-words text-body font-semibold text-text"
          title={name}
        >
          {name}
        </span>
        <span
          className="line-clamp-2 break-words text-caption text-text-3"
          title={detail}
        >
          {detail}
        </span>
      </span>
    </>
  )
}

const CARD_CLASS =
  'flex w-full min-w-0 items-center gap-2.5 rounded-card border border-line bg-surface p-2 outline-none'

/** The workspaces of the active organization, and the one in force. */
export function useWorkspaceChoices() {
  const { t } = useTranslation(['nav', 'common'])
  const { activeTenant, can } = useAuth()
  // The organization's departments are read by who may read the organization (tenant:read,
  // the route's permission). A member works in their own department and is never asked: the
  // refused read was a 403 on every page they opened, the New session dialog's included.
  const mayList = can('tenant:read')
  const { activeWorkspace, setActiveWorkspace } = useWorkspaceStore()

  // ⛔ THE SWITCHER IS CLAMPED TOO, and here the clamp does not hide rows: it prevents SWITCHING. With
  //    more workspaces than the page, the missing one cannot be chosen from the header and there is
  //    nothing on screen that says so. The store's ceiling (`maxLimit`) is requested.
  //
  //    ⛔ AND THE FUNCTION IS WRAPPED, not passed by reference: react-query calls the `queryFn` with
  //    its CONTEXT as the first argument, so as soon as the client accepts a parameter, a
  //    `queryFn: consoleApi.listWorkspaces` would pass it `{ client, queryKey, signal, … }` as the
  //    query string. The compiler caught it when the parameter was added; in JavaScript it would have traveled.
  const { data } = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant, { limit: WORKSPACE_PAGE }),
    queryFn: () => consoleApi.listWorkspaces({ limit: WORKSPACE_PAGE }),
    enabled: !!activeTenant && mayList,
    staleTime: 60_000,
  })

  const workspaces = data?.items ?? []
  const incompleta = data?.has_more === true
  const active = workspaces.find((w) => w.id === activeWorkspace)
  // ⛔ «ALL» IS A CLAIM, AND WITH THE LIST CLAMPED IT CAN BE FALSE. If there is a saved active
  //    workspace and it is not on the page, `active` comes out empty and the label fell back to «All» —
  //    while the id STAYS in the store and the views KEEP sending it as a filter. That is: the
  //    header said «all workspaces» with a filter applied. It is distinguished: with no selection it is
  //    «All»; with a selection that could not be resolved, it says it could not be.
  //    The external cross-check returned it as a HIGH finding.
  const label = active
    ? active.name
    : activeWorkspace
      ? t('nav:workspace.unresolved')
      : t('nav:workspace.all')

  const detail = active
    ? active.slug
    : t('nav:shell.workspaceCount', { count: workspaces.length })

  return {
    workspaces,
    incompleta,
    active,
    activeWorkspace,
    setActiveWorkspace,
    label,
    detail,
  }
}

type WorkspaceChoices = ReturnType<typeof useWorkspaceChoices>

/** The workspaces as menu items: All, then each active one. */
export function WorkspaceMenuItems({ choices }: { choices: WorkspaceChoices }) {
  const { t } = useTranslation(['nav', 'common'])
  const { workspaces, incompleta, activeWorkspace, setActiveWorkspace } =
    choices
  return (
    <>
      <DropdownMenuLabel>{t('nav:workspace.switch')}</DropdownMenuLabel>
      {/* The engine says there are more than were loaded: one not loaded cannot be chosen here. */}
      {incompleta ? (
        <DropdownMenuLabel className="font-normal text-warning">
          {t('nav:workspace.truncated')}
        </DropdownMenuLabel>
      ) : null}
      <DropdownMenuItem onSelect={() => setActiveWorkspace(null)}>
        <span className="flex min-w-0 flex-col">
          <span className="truncate" title={t('nav:workspace.all')}>
            {t('nav:workspace.all')}
          </span>
          <span
            className="truncate font-mono text-caption text-muted-foreground"
            title={t('nav:workspace.allHint')}
          >
            {t('nav:workspace.allHint')}
          </span>
        </span>
        {activeWorkspace === null && <Check className="ml-auto text-text" />}
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      {workspaces
        .filter((w) => w.status === 'active')
        .map((w) => (
          <DropdownMenuItem
            key={w.id}
            onSelect={() => setActiveWorkspace(w.id, w.name)}
          >
            <span className="flex min-w-0 flex-col">
              <span className="truncate" title={w.name}>
                {w.name}
              </span>
              <span
                className="truncate font-mono text-caption text-muted-foreground"
                title={
                  w.is_default
                    ? `${w.slug} · ${t('nav:workspace.default')}`
                    : w.slug
                }
              >
                {w.slug}
                {w.is_default ? ` · ${t('nav:workspace.default')}` : ''}
              </span>
            </span>
            {w.id === activeWorkspace && (
              <Check className="ml-auto text-text" />
            )}
          </DropdownMenuItem>
        ))}
    </>
  )
}

export function WorkspaceSwitcher({
  className,
  variant = 'row',
}: { className?: string; variant?: 'row' | 'card' } = {}) {
  const { t } = useTranslation(['nav', 'common'])
  const choices = useWorkspaceChoices()
  const { workspaces, label, detail } = choices

  if (workspaces.length === 0) {
    if (variant !== 'card') return null
    const only = workspaces[0]
    return (
      <div data-slot="workspace-card" className={cn(CARD_CLASS, className)}>
        <WorkspaceCardFace
          name={only?.name ?? t('nav:workspace.all')}
          detail={only?.slug ?? t('nav:workspace.allHint')}
        />
      </div>
    )
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        {variant === 'card' ? (
          // No aria-label: the name is the card's own text, workspace and detail, as
          // in the row below (WCAG 2.5.3); the menu button role says it switches.
          <button
            type="button"
            data-slot="workspace-card"
            className={cn(
              CARD_CLASS,
              'cursor-pointer hover:bg-hover focus-ring',
              className,
            )}
          >
            <WorkspaceCardFace name={label} detail={detail} />
            <ChevronsUpDown
              aria-hidden
              className="size-3.5 shrink-0 text-text-3"
            />
          </button>
        ) : (
          // `min-w-0 shrink`: a narrow host truncates this label rather than letting it
          // push its neighbours out; the full name stays the accessible name and is
          // offered as a tooltip.
          <Button
            variant="ghost"
            size="base"
            className={cn('min-w-24 max-w-[14rem] shrink gap-1.5', className)}
            title={label}
          >
            <Layers className="size-4 text-muted-foreground" />
            <span className="min-w-0 flex-1 truncate text-left" title={label}>
              {label}
            </span>
            <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
          </Button>
        )}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <WorkspaceMenuItems choices={choices} />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
