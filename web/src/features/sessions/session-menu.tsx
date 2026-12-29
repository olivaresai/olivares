// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A SESSION ROW'S ACTIONS MENU: wake (a sleeping one), rename, pin, unread, snooze, done, archive, copy its
// link, id or transcript, delete. The rail opens it (`work-rail.tsx`: right-click, `⋯`, Shift+F10);
// this file says what is in it and does it, against the engine's own routes.
//
// ⛔ ONE LIST OF VERBS. The menu draws `verbs(session, pin)` and the command palette lists
//    the same list for the session in front (`useSessionVerbsInPalette`), so the palette
//    can never offer a verb the menu leaves out, or word it differently.
//
// ⛔ THE MENU NAMES ONLY WHAT WILL WORK. An item the person's role cannot do is left out,
//    and an item the session's state refuses (Delete on a running session) is shown
//    disabled with the reason, the way the engine would refuse it. A session Olivares
//    observes and did not start has no run, so it has nothing to rename, archive or
//    delete: only the copies.
//
// ⛔ THE DIALOGS OUTLIVE THE MENU. The menu's content unmounts when an item is chosen,
//    so Rename and Delete keep their state here, in the surface that owns the list.
import { transcriptText, CopyRefused, type Copied } from './session-context'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  Archive,
  ArchiveRestore,
  FileDown,
  Link,
  Pencil,
  Pin,
  PinOff,
  Play,
  ScrollText,
  Sparkles,
  SquareAsterisk,
  SquareTerminal,
  Trash2,
  type LucideIcon,
} from 'lucide-react'
import {
  ownFolderOf,
  TERMINAL_PERMISSION,
  useTerminalDrawer,
} from './terminal-drawer'
import {
  Fragment,
  useEffect,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from '@/components/ui/dropdown-menu'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { CommandKeys } from '@/components/layout/command-keys'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toaster'
import { copyPendingText } from '@/components/ui/use-copy'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { readsNativeRecord } from '@/features/agentops/provider-contract'
import type { RunDTO } from '@/lib/api/sessions/types'
import { downloadBlob } from '@/lib/api/download'
import { ApiError } from '@/lib/api/errors'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { useAuth } from '@/lib/auth/context'
import { useObjectActionsStore } from '@/stores/object-actions'
import {
  TITLE_STYLES,
  usePreferencesStore,
  type TitleStyle,
} from '@/stores/preferences'
import { sessionsKeys } from './api'
import { useOfferUndo } from './list-undo'
import {
  isAsleepRun,
  isDeletableRun,
  primaryRun,
  sessionReference,
  sessionTitle,
  type Grants,
  type UnifiedSession,
} from './provenance'
import { addressOf, SESSION_PARAM } from './session-address'
import { SessionMarkItems } from './session-mark-items'
import { DeleteRunDialog } from './run-actions'
import { useSessionMarks } from './use-session-marks'
import './i18n'

/** What each title style is called in the menu (`rowActions` keys). */
const TITLE_STYLE_LABEL = {
  short: 'rowActions.titleShort',
  sentence: 'rowActions.titleSentence',
  long: 'rowActions.titleLong',
} as const satisfies Record<TitleStyle, string>

/** The address that opens this session on the Sessions screen, as a whole URL. */
function sessionLink(session: UnifiedSession): string {
  const url = new URL('/sessions', window.location.origin)
  url.searchParams.set(SESSION_PARAM, addressOf(session))
  return url.toString()
}

type MenuDialog = {
  kind: 'rename' | 'delete'
  run: RunDTO
  /** The row it was opened from, where focus goes back when it closes. */
  address: string
} | null

/** The pin, as the caller keeps it: the rail already owns the pinned set and its key. */
export interface MenuPin {
  pinned: boolean
  /** Null when there is nowhere to keep a pin (no run, or no tenant). */
  onTogglePin: (() => void) | null
}

/** One verb of a session, as the menu draws it and the palette lists it. */
export interface SessionVerb {
  id:
    | 'wake'
    | 'rename'
    | 'pin'
    | 'archive'
    | 'terminal'
    | 'copyLink'
    | 'copyId'
    | 'copyTranscript'
    | 'exportMarkdown'
    | 'delete'
  /** Where the menu draws it: the title style follows `name`, the marks follow `pin`. */
  group: 'name' | 'pin' | 'keep' | 'copy' | 'remove'
  label: string
  icon: LucideIcon
  /** The keybinding command that does the same, drawn as the person's own keys. */
  command?: string
  /** Shown, not run: what the session's state refuses, in words. */
  disabledReason?: string
  danger?: boolean
  /** It only reads or copies: it stays on while the engine cannot be reached. */
  offlineOk?: boolean
  run: () => void
}

/**
 * The menu of a session row: `items(session, pin)` for the open menu, `verbs(session,
 * pin)` for the palette, and `dialogs` rendered once beside whatever shows the session.
 */
export function useSessionMenu(
  grants: Grants,
  /** Where focus goes when a dialog opened from a row's menu closes: that row. It says
   * whether it found one; when it did not (a thread with no list beside it), the dialog
   * gives focus back to what had it before it opened. */
  returnFocus?: (address: string) => boolean | void,
): {
  items: (session: UnifiedSession, pin: MenuPin) => ReactNode
  verbs: (session: UnifiedSession, pin: MenuPin) => SessionVerb[]
  dialogs: ReactNode
} {
  const { t } = useTranslation('sessions')
  const { activeTenant, can, principal } = useAuth()
  const qc = useQueryClient()
  const offerUndo = useOfferUndo()
  const [dialog, setDialog] = useState<MenuDialog>(null)
  const titleStyle = usePreferencesStore((s) => s.titleStyle)
  const setTitleStyle = usePreferencesStore((s) => s.setTitleStyle)
  // The person's own unread, snooze and done: the hook the thread header's menu sends them with.
  const marks = useSessionMarks()
  const offline = useOfflineGuard()

  const invalidate = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) }),
      qc.invalidateQueries({ queryKey: sessionsKeys.all(activeTenant) }),
    ])
  // A ROW THE ACTION TOOK OUT OF THE LIST (archived, deleted) leaves it only when the list
  // is read again, after focus went back to it: once that read lands, focus that fell
  // to the page goes to the row, or to the rail when the row is gone.
  const refocus = (address: string) => {
    const at = document.activeElement
    if (!at || at === document.body) returnFocus?.(address)
  }
  const settle = (address: string) =>
    void invalidate().then(() => refocus(address))
  const onErr = (err: unknown) =>
    toast.error(err instanceof ApiError ? err.message : t('card.actionFailed'))

  // Every verb here carries the tenant it was asked in, as the archive does.
  const rename = useMutation({
    mutationFn: ({
      run,
      name,
      tenant,
    }: {
      run: RunDTO
      name: string
      tenant: string | null
    }) => agentOpsApi.rename(run.run_ref, name, { tenant }),
    onSuccess: () => {
      setDialog(null)
      void invalidate()
    },
    onError: onErr,
  })
  const wake = useMutation({
    mutationFn: ({ run, tenant }: { run: RunDTO; tenant: string | null }) =>
      agentOpsApi.resume(run.run_ref, undefined, { tenant }),
    onSuccess: () => void invalidate(),
    onError: onErr,
  })
  const retitle = useMutation({
    mutationFn: ({
      run,
      style,
      tenant,
    }: {
      run: RunDTO
      style: TitleStyle
      tenant: string | null
    }) => agentOpsApi.generateTitle(run.run_ref, { style }, { tenant }),
    onSuccess: () => void invalidate(),
    onError: onErr,
  })
  const archive = useMutation({
    mutationFn: ({
      run,
      on,
      tenant,
    }: {
      run: RunDTO
      on: boolean
      address: string
      name: string
      tenant: string | null
    }) =>
      on
        ? agentOpsApi.archive(run.run_ref, { tenant })
        : agentOpsApi.unarchive(run.run_ref, { tenant }),
    onSuccess: (archived, { run, on, address, name, tenant }) => {
      // AN ARCHIVE IS UNDONE, NOT CONFIRMED: the notice offers Undo for a few seconds (and
      // Ctrl+Z in the rail takes it), and a switch of organization meanwhile does not send
      // it to the wrong one.
      if (on)
        offerUndo({
          message: t('undo.archived', { name }),
          expect: [
            {
              ref: run.run_ref,
              still: (now) =>
                !!archived.archived_at &&
                now.archived_at === archived.archived_at,
            },
          ],
          restore: () => agentOpsApi.unarchive(run.run_ref, { tenant }),
          tenant,
          then: () => refocus(address),
        })
      else toast.success(t('rowActions.unarchived'))
      settle(address)
    },
    onError: onErr,
  })

  const copy = (read: Promise<Copied>) => {
    // A transcript is read page by page, after the click's moment to write has passed:
    // copyPendingText writes inside the click and fills the copy when the read resolves.
    void copyPendingText(read.then((c) => c.text))
      .then(() => read)
      .then((c) => {
        toast.success(
          c.unreadable > 0
            ? t('rowActions.copiedPartial', { n: c.unreadable })
            : t('context.copied'),
        )
        if (c.clipped > 0) toast.warning(t('rowActions.clipped'))
      })
      // A refused read reaches here as the clipboard's own error: the read's reason is
      // the one to say. An insecure context or a denied permission is said too, because
      // the value is not on screen to select instead.
      .catch((err: unknown) => void say(read, err))
  }

  const say = async (read: Promise<Copied>, err: unknown) => {
    const cause = await read.then(
      () => err,
      (readErr: unknown) => readErr,
    )
    toast.error(
      cause instanceof CopyRefused
        ? t(cause.key)
        : cause instanceof ApiError
          ? cause.message
          : t('rowActions.copyFailed'),
    )
  }

  /** The text as a file the browser saves: the same read as Copy, written to a .md file
   * through the console's one download helper. */
  const save = (read: Promise<Copied>, name: string) => {
    void read
      .then((c) => {
        downloadBlob(
          new Blob([c.text], { type: 'text/markdown' }),
          `${name.replace(/[^\p{L}\p{N}._-]+/gu, '-').slice(0, 60) || 'session'}.md`,
        )
        if (c.unreadable > 0)
          toast.warning(t('rowActions.copiedPartial', { n: c.unreadable }))
        if (c.clipped > 0) toast.warning(t('rowActions.clipped'))
      })
      .catch((err: unknown) => void say(read, err))
  }

  const text = (value: string): Promise<Copied> =>
    Promise.resolve({ text: value, unreadable: 0, clipped: 0 })

  const transcript = (run: RunDTO, forFile = false) =>
    transcriptText(
      run,
      t('rowActions.you'),
      run.provider_driver
        ? toolName(run.provider_driver)
        : t('rowActions.assistant'),
      undefined,
      forFile,
    )

  const verbs = (session: UnifiedSession, pin: MenuPin): SessionVerb[] => {
    const run = primaryRun(session.runs)
    const deletable = run ? isDeletableRun(run) : false
    const list: SessionVerb[] = []
    // The one next step of a session that sleeps, first. The engine wakes another person's
    // session for nobody, so nobody else is offered it.
    if (
      run &&
      grants.runWrite &&
      isAsleepRun(run) &&
      !launchedByAnother(run, principal?.user_id)
    )
      list.push({
        id: 'wake',
        group: 'name',
        label: t('sleep.wake'),
        icon: Play,
        run: () => wake.mutate({ run, tenant: activeTenant }),
      })
    if (run && grants.runWrite)
      list.push({
        id: 'rename',
        group: 'name',
        label: t('rowActions.rename'),
        icon: Pencil,
        run: () =>
          setDialog({ kind: 'rename', run, address: addressOf(session) }),
      })
    if (pin.onTogglePin)
      list.push({
        id: 'pin',
        group: 'pin',
        label: pin.pinned ? t('rail.unpin') : t('rail.pin'),
        icon: pin.pinned ? PinOff : Pin,
        command: 'rail.pin',
        run: pin.onTogglePin,
      })
    if (run && grants.runWrite)
      list.push({
        id: 'archive',
        group: 'keep',
        label: run.archived_at
          ? t('rowActions.unarchive')
          : t('rowActions.archive'),
        icon: run.archived_at ? ArchiveRestore : Archive,
        run: () =>
          archive.mutate({
            run,
            on: !run.archived_at,
            address: addressOf(session),
            name: sessionTitle(session, t('untitled')),
            tenant: activeTenant,
          }),
      })
    // The session's terminal, in its folder or in the folder of its own: the drawer under
    // the conversation, as Ctrl+J opens it. The palette lists it as well.
    if (
      run &&
      (run.workspace_ref || ownFolderOf(run)) &&
      can(TERMINAL_PERMISSION)
    )
      list.push({
        id: 'terminal',
        group: 'keep',
        label: t('rowActions.openTerminal'),
        icon: SquareTerminal,
        command: 'surface.terminal',
        run: () => useTerminalDrawer.getState().setOpen(run.run_ref, true),
      })
    list.push(
      {
        id: 'copyLink',
        group: 'copy',
        label: t('rowActions.copyLink'),
        icon: Link,
        offlineOk: true,
        run: () => copy(text(sessionLink(session))),
      },
      {
        id: 'copyId',
        group: 'copy',
        label: t('rowActions.copyId'),
        icon: SquareAsterisk,
        // The id the CLI and the API take: the run's. A session with no run has
        // only its observed reference.
        offlineOk: true,
        run: () => copy(text(run?.run_ref ?? sessionReference(session))),
      },
    )
    if (
      run &&
      grants.runRead &&
      can('sessions:output:read') &&
      readsNativeRecord(run)
    )
      list.push(
        {
          id: 'copyTranscript',
          group: 'copy',
          label: t('rowActions.copyTranscript'),
          icon: ScrollText,
          offlineOk: true,
          run: () => copy(transcript(run)),
        },
        {
          id: 'exportMarkdown',
          group: 'copy',
          label: t('rowActions.exportMarkdown'),
          icon: FileDown,
          offlineOk: true,
          run: () => save(transcript(run, true), run.name || run.run_ref),
        },
      )
    if (run && grants.runAdmin)
      list.push({
        id: 'delete',
        group: 'remove',
        label: t('rowActions.delete'),
        icon: Trash2,
        danger: true,
        disabledReason: deletable ? undefined : t('rowActions.stopFirst'),
        run: () =>
          setDialog({ kind: 'delete', run, address: addressOf(session) }),
      })
    // ⛔ A VERB THAT WRITES IS REFUSED HERE, NOT IN WHAT DRAWS IT, while the engine cannot
    //    be reached: the menu, the palette and any later caller run the same
    //    `run`, so none of them can send (or queue for the reconnect) what the line says is off.
    return offline
      ? list.map((verb) =>
          verb.offlineOk ? verb : { ...verb, run: offline.refuse },
        )
      : list
  }

  const items = (session: UnifiedSession, pin: MenuPin) => {
    const run = primaryRun(session.runs)
    const list = verbs(session, pin)
    const draw = (group: SessionVerb['group']) =>
      list
        .filter((verb) => verb.group === group)
        .map((verb) => <VerbItem key={verb.id} verb={verb} />)
    const removals = draw('remove')
    return (
      <>
        {draw('name')}
        {run &&
        grants.runWrite &&
        can('sessions:output:read') &&
        readsNativeRecord(run) ? (
          // The title is cut from the conversation, so the engine asks for the output
          // permission as well as the write one; the item is left out without both, and
          // for a tool whose messages the engine does not read (readsNativeRecord).
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <Sparkles />
              {t('rowActions.regenerateTitle')}
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuRadioGroup value={titleStyle}>
                {TITLE_STYLES.map((style) => (
                  <DropdownMenuRadioItem
                    key={style}
                    value={style}
                    // A radio group does not report choosing the style it already holds,
                    // and choosing it again is how a person asks for another go.
                    onSelect={() => {
                      setTitleStyle(style)
                      retitle.mutate({ run, style, tenant: activeTenant })
                    }}
                  >
                    {t(TITLE_STYLE_LABEL[style])}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        ) : null}
        {draw('pin')}
        {grants.runRead ? (
          <SessionMarkItems session={session} marks={marks} />
        ) : null}
        {draw('keep')}
        {run && (grants.runWrite || pin.onTogglePin) ? (
          <DropdownMenuSeparator />
        ) : null}
        {draw('copy')}
        {removals.length > 0 ? (
          <Fragment>
            <DropdownMenuSeparator />
            {removals}
          </Fragment>
        ) : null}
      </>
    )
  }

  const onCloseAutoFocus = (e: Event) => {
    if (!dialog || !returnFocus) return
    if (returnFocus(dialog.address) === false) return
    e.preventDefault()
  }
  const dialogs = (
    <>
      {dialog?.kind === 'rename' ? (
        <RenameSessionDialog
          key={dialog.run.run_ref}
          current={dialog.run.name ?? ''}
          pending={rename.isPending}
          onOpenChange={(open) => !open && setDialog(null)}
          onCloseAutoFocus={onCloseAutoFocus}
          onSubmit={(name) =>
            rename.mutate({ run: dialog.run, name, tenant: activeTenant })
          }
        />
      ) : null}
      {dialog?.kind === 'delete' ? (
        <DeleteRunDialog
          key={dialog.run.run_ref}
          run={dialog.run}
          open
          onOpenChange={(open) => !open && setDialog(null)}
          onCloseAutoFocus={onCloseAutoFocus}
          onDeleted={() => settle(dialog.address)}
        />
      ) : null}
    </>
  )

  return { items, verbs, dialogs }
}

/** One verb as a menu item: its icon and words, the person's own keys, and the reason
 * the session's state refuses it, the way the engine would. */
function VerbItem({ verb }: { verb: SessionVerb }) {
  const Icon = verb.icon
  return (
    <DropdownMenuItem
      disabled={verb.disabledReason !== undefined}
      offlineOk={verb.offlineOk}
      onSelect={verb.run}
      className={verb.danger ? 'text-bad' : undefined}
    >
      <Icon />
      {verb.label}
      {verb.command ? <CommandKeys command={verb.command} /> : null}
      {verb.disabledReason ? (
        <span className="ml-auto pl-3 text-caption text-text-3">
          {verb.disabledReason}
        </span>
      ) : null}
    </DropdownMenuItem>
  )
}

/**
 * THE SESSION IN FRONT IS THE PALETTE'S OBJECT. While a session is open (or selected in
 * the list), the palette opens on its verbs: the menu's own list, less what its state
 * refuses, under the session's title. Nothing is offered that the menu would not
 * offer, so the palette asks the engine for nothing the person may not do.
 */
export function useSessionVerbsInPalette(
  verbs: (session: UnifiedSession, pin: MenuPin) => SessionVerb[],
  session: UnifiedSession | null,
  pin: MenuPin,
) {
  const { t } = useTranslation('sessions')
  // The verbs run as the menu would run them now: a renewed tenant or a moved pin
  // reaches an entry chosen from a palette that was opened before it.
  const latest = useRef({ verbs, pin })
  useEffect(() => {
    latest.current = { verbs, pin }
  })
  const label = session ? sessionTitle(session, t('untitled')) : ''
  const signature = session
    ? verbs(session, pin)
        .filter((verb) => verb.disabledReason === undefined)
        .map((verb) => `${verb.id}:${verb.label}`)
        .join('|')
    : ''
  useEffect(() => {
    if (!session || !signature) return
    const now = () =>
      latest.current
        .verbs(session, latest.current.pin)
        .filter((verb) => verb.disabledReason === undefined)
    const selection = {
      label,
      actions: now().map((verb) => ({
        id: verb.id,
        label: verb.label,
        command: verb.command,
        offlineOk: verb.offlineOk,
        run: () =>
          now()
            .find((v) => v.id === verb.id)
            ?.run(),
      })),
    }
    useObjectActionsStore.getState().set(selection)
    return () => {
      if (useObjectActionsStore.getState().current === selection)
        useObjectActionsStore.getState().set(null)
    }
  }, [session, label, signature])
}

/** The name, edited in place; empty gives the session back its derived name. */
function RenameSessionDialog({
  current,
  pending,
  onOpenChange,
  onCloseAutoFocus,
  onSubmit,
}: {
  current: string
  pending: boolean
  onOpenChange: (open: boolean) => void
  onCloseAutoFocus: (e: Event) => void
  onSubmit: (name: string) => void
}) {
  const { t } = useTranslation('sessions')
  const [name, setName] = useState(current)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!pending) onSubmit(name.trim())
  }
  return (
    <Dialog open onOpenChange={(o) => (pending ? undefined : onOpenChange(o))}>
      <DialogContent className="max-w-md" onCloseAutoFocus={onCloseAutoFocus}>
        <DialogHeader>
          <DialogTitle>{t('rowActions.renameTitle')}</DialogTitle>
          <DialogDescription>
            {t('rowActions.renameDescription')}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-3">
          <Field label={t('rowActions.renameLabel')}>
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoFocus
            />
          </Field>
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              onClick={() => onOpenChange(false)}
              disabled={pending}
              offlineOk
            >
              {t('rowActions.cancel')}
            </Button>
            <Button type="submit" variant="primary" disabled={pending}>
              {pending && <Spinner className="size-3.5" />}
              {t('rowActions.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
