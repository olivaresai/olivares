// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { EDITION_SLOTS } from '@/features/edition-slots'
import { usePreferencesStore } from '@/stores/preferences'
import { useSidePanel } from './side-panel'
import { useNavigate, useRouterState } from '@tanstack/react-router'
import { AppLink } from '@/components/ui/app-link'
import { useEffect, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Kbd } from '@/components/ui/kbd'
import { useViewAccess } from '@/features/navigation/authorization'
import { FEATURE_VIEWS } from '@/features/registry'
import { useKeybindings } from '@/lib/keybindings/effective'
import { moveFirstList } from '@/lib/keybindings/list-navigation'
import {
  auditKeybindings,
  chordKeys,
  isInsideList,
  isTypingTarget,
  modalIsOpen,
  navLeader,
  resolveBinding,
} from '@/lib/keybindings/model'
import {
  COMMAND_GROUP,
  commandOpens,
  KEY_GROUPS,
  KEYBINDINGS,
  NAV_LEADER,
  navShortcuts,
  NAV_SEQUENCE_TIMEOUT_MS,
} from '@/lib/keybindings/table'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useAuth } from '@/lib/auth/context'
import {
  isSessionAddress,
  SESSION_PARAM,
} from '@/features/sessions/session-address'
import { useWorkspaceStore } from '@/stores/workspace'
import { useAskStore } from '@/stores/ask'
import { useCommandStore } from '@/stores/command'
import { useModuleOn } from '@/stores/modules'
import { useWorkspaceSearchStore } from '@/stores/workspace-search'
import { useNewSession } from './new-session'
import { COMPOSER_INPUT_ID } from './work-composer-id'

/** Commands whose names the shell's own strings carry (nav.json), not common.json. */
const SHELL_COMMANDS: ReadonlySet<string> = new Set(['session.new'])
const SHELL_CONTEXTS: ReadonlySet<string> = new Set(['outsideField'])

/** A session the person has open, as the router addresses it. */
interface OpenedSession {
  to: '/sessions'
  search: { session: string }
}

/**
 * Global keyboard shortcuts. `g`+letter navigation sequences, and every
 * chord the DECLARED TABLE holds, resolved through it rather than matched by hand.
 *
 * ⛔ THIS IS ALSO THE PAGE THAT DOCUMENTS THEM, and that is the design: the overlay
 *    RENDERS the table, so the documentation cannot drift from the behaviour. A row
 *    that fires and is not listed, or is listed and does not fire, is not reachable
 *    from here.
 *
 * ⛔ AND IT REPORTS WHAT IT COULD NOT HONOUR. An invalid rule is ignored — never fatal
 *    — but silence would leave the operator pressing a key that does nothing with no
 *    way to learn why, so the page names it.
 */
export function GlobalShortcuts() {
  const { t } = useTranslation(['common', 'nav'])
  const navigate = useNavigate()
  const panel = useSidePanel()
  // The same permission projection the sidebar, palette and directories use.
  const { listed, navigable } = useViewAccess()
  const boundary = useAuthBoundary()
  const { can } = useAuth()
  const sessionsOn = useModuleOn('sessions')
  const workspace = useWorkspaceStore((s) => s.activeWorkspace)
  // Who is acting and where, not which credential: a renewal keeps the same person in
  // the same tenant and workspace, so it must not forget the previous session.
  const scope = `${boundary.principal ?? ''}|${boundary.tenant ?? ''}|${workspace ?? ''}`
  // Primitives, so the effect below runs when the address changes and not on every render.
  const path = useRouterState({ select: (s) => s.location.pathname })
  const sessionParam = useRouterState({
    select: (s) =>
      (s.location.search as Record<string, unknown>)[SESSION_PARAM],
  })
  const history = useRef<{
    scope: string
    current: OpenedSession | null
    previous: OpenedSession | null
    /** The session the URL still named when the scope changed: it belongs to the old scope. */
    stale: string | null
  }>({ scope, current: null, previous: null, stale: null })
  useEffect(() => {
    const h = history.current
    const opened: OpenedSession | null =
      path === '/sessions' &&
      typeof sessionParam === 'string' &&
      isSessionAddress(sessionParam)
        ? { to: path, search: { session: sessionParam } }
        : null
    if (h.scope !== scope) {
      // Nothing recorded since the last change means the URL still names the same old
      // session, so keep ignoring it through a second switch.
      const url = opened?.search.session ?? null
      history.current = {
        scope,
        current: null,
        previous: null,
        stale: h.current || h.stale === url ? url : null,
      }
    }
    const next = history.current
    if (!opened) return
    if (opened.search.session === next.stale) return
    next.stale = null
    if (opened.search.session !== next.current?.search.session) {
      next.previous = next.current
      next.current = opened
    } else if (opened.to !== next.current.to) next.current = opened
  }, [scope, path, sessionParam])
  const helpTitle = useRef<HTMLHeadingElement>(null)
  const helpOpen = useCommandStore((s) => s.helpOpen)
  const setHelpOpen = useCommandStore((s) => s.setHelpOpen)
  // The help belongs to this shell: a sign-out does not leave it open for the next person.
  useEffect(() => () => setHelpOpen(false), [setHelpOpen])
  // The rows print the person's own keys, the ones the handler below fires on.
  const { valid, problems } = auditKeybindings(useKeybindings())
  const newSession = useNewSession()
  const commandLabel = (command: string) =>
    SHELL_COMMANDS.has(command)
      ? t(`nav:shell.keys.command.${command}`)
      : t(`common:keys.command.${command}`)
  const contextLabel = (when: string) =>
    SHELL_CONTEXTS.has(when)
      ? t(`nav:shell.keys.when.${when}`)
      : t(`common:keys.when.${when}`)

  const visible = navShortcuts().filter(({ featureId }) => {
    const view = FEATURE_VIEWS.find((v) => v.id === featureId)
    return !!view && !view.hideInNav && listed(view)
  })

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || e.repeat) return
      // THE SHELL NEVER STEALS A KEYSTROKE FROM A FIELD. Every rule below is
      // shell-wide (no `when`), so this guard is what keeps `/` and `?` from firing
      // while the operator is typing a session name — including into the launcher,
      // which listens for its own chords itself, in its own context.
      const typing = isTypingTarget(e.target)
      if (typing) navLeader.disarm()

      // ⌘K FIRST, and it is the one chord that still works while typing: the palette
      // is how an operator LEAVES a field they opened by accident. It moved here from
      // `command-menu.tsx` so the console has ONE keyboard authority and one table.
      const chordCommand = resolveBinding(KEYBINDINGS, e, {
        outsideField: !typing,
        // A list surface's own handler owns its keys, so the shell's bare `j`/`k`
        // row movement applies only when the event is outside one.
        outsideList: !typing && !isInsideList(e.target),
        sessionHistory:
          !!history.current.previous && !helpOpen && !modalIsOpen(),
        fileSearch:
          sessionsOn && can('sessions:workspace:read') && !modalIsOpen(),
      })
      if (chordCommand === 'shell.sidebar' || chordCommand === 'shell.panel') {
        if (e.defaultPrevented || e.repeat || e.isComposing || modalIsOpen())
          return
        if (chordCommand === 'shell.sidebar') {
          e.preventDefault()
          const prefs = usePreferencesStore.getState()
          prefs.setNavCollapsed(prefs.navCollapsed !== true)
        } else if (panel?.title) {
          e.preventDefault()
          panel.setOpen(!panel.open)
        }
        return
      }
      if (chordCommand === 'palette.open') {
        e.preventDefault()
        useCommandStore.getState().toggle()
        return
      }
      if (chordCommand === 'ask.open' && EDITION_SLOTS.ask) {
        e.preventDefault()
        useAskStore.getState().toggle()
        return
      }
      // The previous-session jump is the other chord that works WHILE TYPING, for the
      // same reason as the palette: it is three modified keys, so it cannot be typed
      // into a session name by accident, and one chord is the whole point of the feature.
      if (chordCommand === 'session.previous') {
        if (e.repeat || e.isComposing || e.defaultPrevented) return
        const previous = history.current.previous
        const view = FEATURE_VIEWS.find((v) => v.path === previous?.to)
        if (!previous || !view || !navigable(view)) return
        e.preventDefault()
        navLeader.disarm()
        void navigate({
          to: previous.to as never,
          search: previous.search as never,
        })
        return
      }
      if (chordCommand === 'files.goTo' || chordCommand === 'files.search') {
        // Windows reports AltGr as Ctrl+Alt, and AltGr+P types a character on some layouts.
        if (
          e.repeat ||
          e.isComposing ||
          e.defaultPrevented ||
          e.getModifierState('AltGraph') ||
          !sessionsOn ||
          !can('sessions:workspace:read') ||
          (chordCommand === 'files.search' &&
            !can('sessions:workspace-content:read'))
        )
          return
        e.preventDefault()
        navLeader.disarm()
        useWorkspaceSearchStore
          .getState()
          .show(chordCommand === 'files.goTo' ? 'name' : 'content')
        return
      }
      if (typing) return

      if (chordCommand === 'help.toggle') {
        e.preventDefault()
        navLeader.disarm()
        setHelpOpen(!helpOpen)
        return
      }
      if (chordCommand === 'launcher.focus') {
        // `/` focuses the composer. The element is found by id rather than by a ref
        // through three components: this module must not import the composer, whose
        // queries would then load in every chunk that only wanted to move focus.
        //
        // ⛔ AND WHERE NO COMPOSER IS MOUNTED, THE KEY STILL REACHES ONE. The composer
        //    used to be in the shell, so the field was on every route and a missing
        //    element could only mean "this principal may not start runs". It is now
        //    mounted by the two screens where starting work IS the work, so
        //    a missing element usually means "you are somewhere else" — and the honest
        //    answer to `/` there is to go where the work is, not to swallow the key.
        //    `/sessions` is the destination because it mounts the composer beside the
        //    list the run will join; nothing is auto-typed and nothing is auto-started.
        // With two narratives the focused column's own composer is the target. A focused
        // column with no composer (nothing to type to) is not a reason to type into the
        // other column's, so the id fallback is for the one-narrative case.
        const focusedColumn = document.querySelector('[data-focused="true"]')
        const field = focusedColumn
          ? focusedColumn.querySelector('textarea')
          : document.getElementById(COMPOSER_INPUT_ID)
        e.preventDefault()
        navLeader.disarm()
        if (field instanceof HTMLElement) {
          field.focus()
        } else {
          void navigate({ to: '/sessions' as never } as never)
        }
        return
      }

      if (helpOpen || modalIsOpen()) return

      // The leader machinery — never with a modifier, never with shift held. It is NOT
      // in the table: a leader sequence is two keystrokes with a timeout and a
      // destination read from the feature registry, not a chord, and a second copy of
      // that list here would go stale against the registry.
      const bare = !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey
      const now = Date.now()
      if (bare && e.key === NAV_LEADER) {
        navLeader.arm(now + NAV_SEQUENCE_TIMEOUT_MS)
        return
      }
      // An armed sequence takes the letter first: `g n` goes to Alerting, while `n`
      // alone starts a new session.
      // The letter is the sequence's even when it names no place this person is offered:
      // marked handled, so a page's own bare key (`a` approves on the queue) never fires
      // on the second half of `g a`.
      if (bare && navLeader.armed(now)) {
        navLeader.disarm()
        e.preventDefault()
        const binding = visible.find((b) => b.key === e.key)
        if (!binding) return
        const view = FEATURE_VIEWS.find((v) => v.id === binding.featureId)
        if (!view) return
        void navigate({ to: view.path as never })
        return
      }
      // The rows below fire on their keys as the person has them (Settings › Keyboard),
      // with a modifier or Shift if they chose one: the resolver decides, not the event.
      // BARE `j`/`k` MOVE THE PAGE'S LIST: the first focusable grid receives the arrow the letter stands for, so its own handler — clamping,
      // Enter-to-open — moves the row. Placed AFTER the armed-sequence consume, so an
      // armed `g k` navigates to Knowledge and can never move a list.
      if (chordCommand === 'list.next' || chordCommand === 'list.previous') {
        if (e.repeat || e.isComposing || e.defaultPrevented) return
        const arrow = chordCommand === 'list.next' ? 'ArrowDown' : 'ArrowUp'
        if (moveFirstList(arrow)) e.preventDefault()
        return
      }
      if (chordCommand === 'session.new') {
        e.preventDefault()
        newSession()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [
    helpOpen,
    setHelpOpen,
    navigate,
    visible,
    newSession,
    navigable,
    panel,
    can,
    sessionsOn,
  ])

  return (
    <Dialog open={helpOpen} onOpenChange={setHelpOpen}>
      <DialogContent
        className="max-w-lg"
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          helpTitle.current?.focus()
        }}
        // The dialog primitive gives focus back to what had it when the help opened; from
        // the account menu that was a menu item, gone by now, and focus fell to <body>.
        onCloseAutoFocus={(e) => {
          const el = useCommandStore.getState().takeOpener()
          if (el?.isConnected) {
            e.preventDefault()
            el.focus()
          }
        }}
      >
        <DialogHeader>
          <DialogTitle ref={helpTitle} tabIndex={-1}>
            {t('common:shortcuts.title')}
          </DialogTitle>
          <DialogDescription>
            {t('common:shortcuts.description')}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          {/* THE TABLE, RENDERED. Not a hand-written list beside it: a row that fires
              and is not printed here would be a keyboard secret, and a row printed here
              that does not fire would be a lie — and both are possible the moment the
              two are separate lists. One boxed list per group, as Settings › Keyboard
              draws the same rows. */}
          {KEY_GROUPS.map((group) => {
            const rows = valid.filter(
              ({ rule }) =>
                COMMAND_GROUP[rule.command] === group &&
                commandOpens(listed, rule.command),
            )
            if (rows.length === 0) return null
            return (
              <KeyGroup
                key={group}
                id={`help-keys-${group}`}
                title={t(`common:keys.group.${group}`)}
              >
                {rows.map(({ rule }, i) => (
                  <BoxedListRow
                    key={`${rule.command}:${i}`}
                    role="listitem"
                    className="justify-between"
                    data-testid={`keybinding-${rule.command}`}
                  >
                    <span className="min-w-0 text-body">
                      {commandLabel(rule.command)}
                      {rule.when ? (
                        <span className="ms-1.5 text-caption text-text-2">
                          {contextLabel(rule.when)}
                        </span>
                      ) : null}
                    </span>
                    <span className="flex shrink-0 gap-1">
                      {chordKeys(rule.keys).map((token) => (
                        <Kbd key={token}>{token}</Kbd>
                      ))}
                    </span>
                  </BoxedListRow>
                ))}
              </KeyGroup>
            )
          })}

          {visible.length > 0 ? (
            <KeyGroup
              id="help-keys-navigation"
              title={t('common:shortcuts.navigation')}
            >
              {visible.map(({ key, featureId }) => (
                <BoxedListRow
                  key={featureId}
                  role="listitem"
                  className="justify-between"
                >
                  <span className="min-w-0 truncate text-body">
                    {t(`nav:items.${featureId}`)}
                  </span>
                  <span className="flex shrink-0 gap-1">
                    <Kbd>{NAV_LEADER}</Kbd>
                    <Kbd>{key}</Kbd>
                  </span>
                </BoxedListRow>
              ))}
            </KeyGroup>
          ) : null}

          {/* PRECEDENCE, STATED. It is the whole rule, and an operator who reads two
              rows with the same keys needs to know which one wins. */}
          <p className="text-caption text-text-2">
            {t('common:keys.precedence')}
          </p>

          {problems.length > 0 ? (
            // IGNORED, NEVER FATAL — AND NEVER SILENT. A rule the console could not
            // honour is named here, or the operator presses a key that does nothing
            // with no way to find out why.
            <p
              className="text-caption text-danger"
              data-testid="keybinding-problems"
            >
              {t('common:keys.problems', {
                count: problems.length,
                commands: problems
                  .map((p) => p.rule.command || p.rule.keys)
                  .join(', '),
              })}
            </p>
          ) : null}

          {/* The keys are the person's to change, in the one place that edits them: a
              router link, so it opens in a new tab too; a plain click goes there and closes
              this help. It takes the text's colour with an underline, and the focus outline
              every element has. */}
          <AppLink
            href="/settings?section=keyboard"
            onClick={(e) => {
              if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0)
                setHelpOpen(false)
            }}
            className="self-start rounded-sm underline underline-offset-2"
          >
            {t('common:shortcuts.changeKeys')}
          </AppLink>
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** One titled group of the help: its heading names the list, as Settings › Keyboard. */
function KeyGroup({
  id,
  title,
  children,
}: {
  id: string
  title: string
  children: ReactNode
}) {
  return (
    <section aria-labelledby={id} className="flex flex-col gap-2">
      <h3 id={id} className="text-overline text-text-2">
        {title}
      </h3>
      <BoxedList role="list">{children}</BoxedList>
    </section>
  )
}
