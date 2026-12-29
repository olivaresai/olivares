// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TERMINAL DRAWER OF A SESSION, under its work surface.
//
// A session works in a folder; the drawer holds that folder's terminals (session-terminal.tsx)
// at the bottom of the session's surface, shut or open, and the terminals outlive both: they
// are kept by the terminal store, not by the drawer. The host also lends the conversation
// two acts, each one a person's click: run a code block's command in a terminal, and carry
// selected terminal output to the message being written.
//
// On a phone, and in a window too short for two, an open drawer covers the whole session
// until it is shut: the conversation keeps its size and its place under it, out of sight and
// of the keyboard's reach (work-surface.tsx reads `data-covers`).
//
// ⛔ A SHUT DRAWER STARTS NOTHING. Opening it (its toggle or Mod+J) is the person asking for
//    a shell: one starts when the folder has none, and the screen takes the keys. Closing
//    the last terminal shuts the drawer.
import { CommandKeys } from '@/components/layout/command-keys'
import { useQuery } from '@tanstack/react-query'
import {
  ChevronDown,
  ChevronUp,
  Folder,
  Maximize2,
  Minimize2,
  Terminal as TerminalIcon,
} from 'lucide-react'
import {
  useEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { create } from 'zustand'
import { Button } from '@/components/ui/button'
import {
  agentOpsApi,
  agentOpsKeys,
  RUN_TERMINAL_PREFIX,
} from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { cn } from '@/lib/utils'
import { useMaxHeight, useMinWidth } from '@/lib/hooks/use-min-width'
import {
  readSessionDraft,
  sessionDraftKey,
  writeSessionDraft,
} from '@/lib/session-drafts'
import { folderName as directoryName } from './folder'
import { useFolderNames } from './folder-names'
import { RunInTerminalContext, type RunInTerminal } from './run-in-terminal'
import { useRunFolder } from './session-context-pane'
import { TerminalPanel, useTerminalGroup } from './session-terminal'
import './i18n'

interface DrawerState {
  open: Record<string, boolean>
  maximized: Record<string, boolean>
  setOpen: (run: string, open: boolean) => void
  toggle: (run: string) => void
  toggleMaximized: (run: string) => void
}

/** Whether the drawer of a session (by its run) is open, and whether it takes the column. */
export const useTerminalDrawer = create<DrawerState>()((set) => ({
  open: {},
  maximized: {},
  setOpen: (run, open) => set((s) => ({ open: { ...s.open, [run]: open } })),
  toggle: (run) => set((s) => ({ open: { ...s.open, [run]: !s.open[run] } })),
  toggleMaximized: (run) =>
    set((s) => ({ maximized: { ...s.maximized, [run]: !s.maximized[run] } })),
}))

/** Whether the viewport has no room for the conversation and the terminal together: a phone's
 * one column, or a window lower than the two need. */
function useTerminalCovers(): boolean {
  const wide = useMinWidth(761)
  const short = useMaxHeight(499)
  return !wide || short
}

/** A code fence long enough that the output cannot close it. */
export function fenced(text: string): string {
  let fence = '```'
  while (text.includes(fence)) fence += '`'
  return `${fence}\n${text.replace(/\n+$/, '')}\n${fence}`
}

/**
 * The session's folder for a terminal, as the Files tab resolves it: a worktree's own
 * registration, not the reference the session was launched with.
 */
function useTerminalFolder(run: RunDTO | undefined) {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const canRead = can('sessions:workspace:read')
  const query = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'workspace',
      run?.workspace_ref,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.getWorkspace(run!.workspace_ref!, {
        tenant: activeTenant!,
        signal,
      }),
    enabled: canRead && !!activeTenant && !!run?.workspace_ref,
  })
  const folder = useRunFolder({
    run,
    workspace: canRead ? query.data : undefined,
    canRead,
    loading: query.isPending && query.fetchStatus !== 'idle',
    failed: query.isError,
    onRetry: () => void query.refetch(),
  })
  return folder.actual ?? null
}

/** The permission a terminal in a folder needs: the one the engine's terminal and SFTP routes
 * ask (modules/sessions terminal_api.go). The folder's write is not it: a member writes in
 * their folder through sessions and files, and has no terminal. */
export const TERMINAL_PERMISSION = 'sessions:terminal:write'

/** The terminal place of a session that works in a folder of its own, which no registered
 * folder holds («A new folder for this session»): the run's own terminals, in that folder.
 * Undefined for a session in a registered folder, whose terminal is its folder's. */
export function ownFolderOf(run: RunDTO | undefined): string | undefined {
  return run && !run.workspace_ref && run.workspace_path
    ? `${RUN_TERMINAL_PREFIX}${run.run_ref}`
    : undefined
}

export interface TerminalPlace {
  run: RunDTO
  workspaceRef: string
  root: string
}

/** The session's folder, where the person may use a terminal in it; else null. The
 * cockpit's terminal panes ask it too, so a pane opens where the drawer would. */
export function useTerminalPlace(
  run: RunDTO | undefined,
): TerminalPlace | null {
  const { can } = useAuth()
  const folder = useTerminalFolder(run)
  const own = ownFolderOf(run)
  const allowed = (!!run?.workspace_ref || !!own) && can(TERMINAL_PERMISSION)
  if (!run || !allowed) return null
  if (own) return { run, workspaceRef: own, root: run.workspace_path! }
  if (!folder) return null
  return { run, workspaceRef: folder.workspace_ref, root: folder.root_path }
}

/**
 * Wraps a session's column. Where the person may use a terminal in the session's folder,
 * it gives the conversation `useRunInTerminal`.
 */
export function TerminalHost({
  run,
  children,
}: {
  run: RunDTO | undefined
  children: ReactNode
}) {
  const place = useTerminalPlace(run)
  if (!place) return <>{children}</>
  return <HostWithFolder {...place}>{children}</HostWithFolder>
}

function HostWithFolder({
  run,
  workspaceRef,
  root,
  children,
}: TerminalPlace & { children: ReactNode }) {
  const runRef = run.run_ref
  const group = useTerminalGroup(workspaceRef, root, runRef)
  const api = useMemo<RunInTerminal>(
    () => ({
      run: (command) => {
        useTerminalDrawer.getState().setOpen(runRef, true)
        group.run(command)
      },
    }),
    [group, runRef],
  )
  return (
    <RunInTerminalContext.Provider value={api}>
      {children}
    </RunInTerminalContext.Provider>
  )
}

/**
 * The session's drawer, under the whole work surface, Details included: the terminal keeps
 * the width of the sheet whatever the panes beside the conversation do.
 */
export function TerminalDrawer({ run }: { run: RunDTO | undefined }) {
  const place = useTerminalPlace(run)
  return place ? <SessionTerminalDrawer {...place} /> : null
}

function SessionTerminalDrawer({ run, workspaceRef, root }: TerminalPlace) {
  const { t } = useTranslation('sessions')
  const { activeTenant, principal } = useAuth()
  const folderNames = useFolderNames([workspaceRef])
  const group = useTerminalGroup(workspaceRef, null, run.run_ref)
  const groupView = useSyncExternalStore(group.subscribe, group.getView)
  const open = useTerminalDrawer((s) => s.open[run.run_ref] ?? false)
  const maximized = useTerminalDrawer((s) => s.maximized[run.run_ref] ?? false)
  const covers = useTerminalCovers()
  const { toggle, setOpen, toggleMaximized } = useTerminalDrawer.getState()
  const count = groupView.items.length

  // Opening the drawer asks for a shell: one starts when there is none.
  const wasOpen = useRef(false)
  useEffect(() => {
    if (open && !wasOpen.current && count === 0) group.create()
    wasOpen.current = open
  }, [open, count, group])
  // Closing the last terminal shuts the drawer; a refused start stays to say why.
  const hadTerminals = useRef(count > 0)
  useEffect(() => {
    if (hadTerminals.current && count === 0 && !groupView.problem)
      setOpen(run.run_ref, false)
    hadTerminals.current = count > 0
  }, [count, groupView.problem, run.run_ref, setOpen])
  // Shutting the drawer takes away what had the keyboard: the keyboard goes back to its
  // toggle, where a person who shut it with a key can open it again.
  const drawerRef = useRef<HTMLElement>(null)
  const wasShown = useRef(open)
  useEffect(() => {
    const shut = wasShown.current && !open
    wasShown.current = open
    const el = drawerRef.current
    const focus = document.activeElement
    if (shut && el && (!focus || focus === document.body || el.contains(focus)))
      el.querySelector<HTMLElement>('[data-slot="terminal-toggle"]')?.focus()
  }, [open])
  const draftKey = sessionDraftKey(activeTenant, principal, run.run_ref)

  // Selected output goes into the message being written, where the person reads it, edits
  // it and sends it or not. Nothing reaches the agent from here.
  const sendToAgent = draftKey
    ? (text: string, title: string) => {
        const block = `${t('terminal.contextLabel', { name: title })}\n${fenced(text)}`
        const draft = readSessionDraft(draftKey)
        writeSessionDraft(
          draftKey,
          draft ? `${draft}\n\n${block}\n` : `${block}\n`,
        )
      }
    : undefined

  // The folder by the name it was registered under («My files»), never the directory its
  // owner's account id names; the path stays on hover.
  const folderName =
    folderNames.get(workspaceRef) ?? directoryName(root) ?? root
  const toggleButton = (
    <Button
      variant="ghost"
      size="sm"
      className="shrink-0 gap-2"
      data-slot="terminal-toggle"
      aria-expanded={open}
      onClick={() => toggle(run.run_ref)}
    >
      <TerminalIcon aria-hidden />
      {/* Open on a phone, the row is the terminals' own: the word is for the ear. */}
      <span className={cn(open && 'max-sm:sr-only')}>
        {t('terminal.title')}
      </span>
      {!open && count > 0 ? (
        <span className="text-caption text-muted-foreground">{count}</span>
      ) : null}
      <CommandKeys command="surface.terminal" className="max-sm:hidden" />
      {open ? <ChevronDown aria-hidden /> : <ChevronUp aria-hidden />}
    </Button>
  )
  // Over the whole session there is nothing left to take.
  const maximizeButton = covers ? null : (
    <Button
      variant="ghost"
      size="icon"
      aria-label={maximized ? t('terminal.restore') : t('terminal.maximize')}
      title={maximized ? t('terminal.restore') : t('terminal.maximize')}
      aria-pressed={maximized}
      onClick={() => toggleMaximized(run.run_ref)}
      offlineOk
    >
      {maximized ? <Minimize2 aria-hidden /> : <Maximize2 aria-hidden />}
    </Button>
  )

  return (
    <section
      ref={drawerRef}
      aria-label={t('terminal.drawer')}
      data-testid="terminal-drawer"
      data-covers={(open && covers) || undefined}
      className={cn(
        // A well under the page, as every surface machine text stands in; its bar is a pane.
        'flex min-h-0 shrink-0 flex-col border-t border-line-strong bg-well',
        // Maximized, it takes the column; the conversation keeps a sliver.
        open && maximized && !covers && 'shrink flex-[100_1_0%]',
        open && covers && 'absolute inset-0 z-30 border-t-0',
      )}
    >
      {open ? (
        <div
          className={cn(
            'flex min-h-0 flex-col pb-2',
            maximized || covers ? 'flex-1' : 'h-[min(24rem,50dvh)]',
          )}
        >
          <TerminalPanel
            group={group}
            onSendToAgent={sendToAgent}
            projectRef={run.workspace_ref}
            place={
              // The folder's name in the regular face (monospace is the shell's, beside
              // it), cut at its width and whole, with its path, on hover.
              <span
                data-slot="terminal-place"
                title={
                  root && root !== folderName
                    ? `${folderName} \u00b7 ${root}`
                    : folderName
                }
                className="flex min-w-0 max-w-40 shrink items-center gap-1 text-caption text-text-2 max-sm:hidden"
              >
                <Folder aria-hidden className="size-3.5 shrink-0" />
                <span className="truncate">{folderName}</span>
              </span>
            }
            trail={
              <>
                {maximizeButton}
                {toggleButton}
              </>
            }
          />
        </div>
      ) : (
        <div className="flex h-9 items-center bg-[var(--pane,var(--frame))] px-2">
          {toggleButton}
        </div>
      )}
    </section>
  )
}
