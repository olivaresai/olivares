// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TERMINALS OF A FOLDER, kept outside the screen.
//
// A shell lives on the server (modules/sessions/terminal.go); here lives what a person sees
// of it: the xterm.js screen with its scrollback, and the stream that feeds it. Both belong
// to a controller in a module-level registry, not to a React component, so leaving a
// session and coming back finds the same screens, scrollback and shells. A view only
// borrows a controller's screen (`mount`) and gives it back (`unmount`).
//
// Output arrives as server-sent events with the offset each chunk starts at, so a dropped
// connection resumes where it stopped, and a screen that was put away reads on from where
// it was: only a terminal on screen holds a stream (see `unmount`). Input goes out as plain requests, one at a time and
// in order, so what is typed arrives as it was typed.
//
// A shell has no time limit on the server: it runs until the person closes it, so the ids
// are remembered in this browser (not this tab) and a terminal left for an hour, or in a
// tab that was closed, is found again with its process and its output.
//
// ⛔ A RECONNECT NEVER STARTS A SHELL. Only `start` does, and only because a person asked
//    (a button, or a command they chose to run). A remembered id that the server no longer
//    holds is forgotten quietly.
import type { FitAddon } from '@xterm/addon-fit'
import type { SearchAddon } from '@xterm/addon-search'
import type { Terminal as XTerm } from '@xterm/xterm'
import { agentOpsApi, terminalRun } from '@/lib/api/sessions/api'
import { streamRefused, subscribeStream } from '@/features/shared/sse'
import { ApiError, NetworkError } from '@/lib/api/errors'
import { TERMINALS_PREFIX } from '@/lib/session-drafts'
import { useSessionStore } from '@/stores/session'
import { useStepUpStore } from '@/stores/step-up'
import { terminalFont, terminalTheme } from './terminal-theme'
import { unsafeCommand } from './run-in-terminal'
import { terminalShortcut } from './terminal-shortcuts'
import {
  linksIn,
  openTerminalLink,
  openWebAddress,
  webAddressTitle,
  type TerminalLink,
} from './terminal-links'

export type TerminalState =
  'pending' | 'starting' | 'live' | 'reconnecting' | 'ended'

export interface TerminalProblem {
  /** `step_up` needs the server's extra check first: the panel asks for it, naming the
   * terminal, and `retry` does again what was refused once it is met. The rest is shown
   * as is. */
  retry?: () => void
  kind:
    | 'step_up'
    | 'refused'
    | 'revoked'
    | 'busy'
    | 'failed'
    | 'unsafe'
    | 'closeFailed'
    | 'forgetFailed'
    | 'notSent'
    | 'stepUpDropped'
}

export interface TerminalView {
  /** The name a person gave the terminal; empty while it goes by its number. */
  title: string
  /** Its place in the order the folder's terminals were opened, for its default name. */
  number: number
  state: TerminalState
  exitCode: number | null
  hasSelection: boolean
  /** The shell's name, once the server has said it. */
  shell?: string
  /** The shell ended with a server restart; the server keeps its history until it is closed. */
  restarted?: boolean
  /** The shell ended because a legal hold was placed on its folder; translated by the console. */
  endedLegalHold?: boolean
  /**
   * Why the shell ended, in the exit frame's words (a server restart and legal_hold aside,
   * which are translated codes): a shell that ended before it took any input, which the server
   * keeps, ended, for ten minutes or until it is closed.
   */
  endedWhy?: string
}

const FIRST_RETRY_MS = 500
const RESIZE_DEBOUNCE_MS = 120
const MAX_RETRY_MS = 5000
const SCROLLBACK_LINES = 10_000
/** What an exit frame says of a shell that ended with a server restart. */
const RESTART_REASON = 'the server restarted'
/** How an exit frame's reason starts for a shell that ended before it took any input. */
const ENDED_BEFORE_INPUT = 'the shell ended before it took any input'
/** Exit frame reason code for a shell closed because a legal hold was placed on its folder. */
const LEGAL_HOLD_REASON = 'legal_hold'
/** Exit frame reasons that are codes, not words for a person: the plain end is shown. */
const CODE_REASONS = new Set(['access_revoked', 'access_unverified'])
/** How long after the person last acted in a terminal a program may set the clipboard. */
const CLIPBOARD_GESTURE_MS = 5000

/** A program may put text on the clipboard (OSC 52) only while the person is at this terminal. */
export function clipboardWriteAllowed(
  now: number,
  lastGesture: number | null,
  focused: boolean,
): boolean {
  return (
    focused && lastGesture !== null && now - lastGesture <= CLIPBOARD_GESTURE_MS
  )
}

export function problemOf(err: unknown): TerminalProblem {
  if (err instanceof ApiError) {
    if (err.code === 'step_up_required') return { kind: 'step_up' }
    if (err.status === 429) return { kind: 'busy' }
    if (err.status === 403 || err.status === 404) return { kind: 'refused' }
  }
  return { kind: 'failed' }
}

function decode(b64: string): Uint8Array {
  const raw = atob(b64)
  const bytes = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i)
  return bytes
}

/** What a controller needs from its group. */
interface Owner {
  readonly workspaceRef: string
  /** The session the terminals are opened from, whose network they have; null for the folder alone. */
  readonly session: string | null
  readonly tenant: string | null
  /** The folder paths in the output are read against; null where it is not known. */
  readonly root: string | null
  changed: () => void
  /** A start the server refused (dropped), or an input it did not take (kept). */
  refused: (
    c: TerminalController,
    problem: TerminalProblem,
    drop?: boolean,
  ) => void
  /** A remembered id the server no longer holds. */
  forget: (c: TerminalController) => void
  /** Clears the problem the group shows. */
  dismiss: () => void
}

let seq = 0

export class TerminalController {
  readonly key = `t${++seq}`
  private view: TerminalView
  private readonly listeners = new Set<() => void>()
  private serverId: string | null = null
  private offset = 0
  private resuming = false
  private stream: AbortController | null = null
  private unsent = ''
  private sending = false
  /** How many times in a row the input in front was sent again after a transient failure. */
  private inputRetries = 0
  /** This tab's input stream and the number of its last input: the engine applies each
   * numbered input once, in order. A new stream starts when a refused input is discarded. */
  private inputStream = newInputStreamId()
  private inputSeq = 0
  /** The input sent and not yet answered, sent again unchanged until it is. */
  private inFlight: { seq: number; data: string } | undefined
  /** The server asked for its extra check: input and the stream wait until it is met. */
  private steppingUp = false
  /** Something typed while the check was due was discarded; the terminal says so once it is met. */
  private dropped = false
  private resizeTimer: ReturnType<typeof setTimeout> | undefined
  private disposed = false
  /** Commands chosen before the shell was live; they run once it is. */
  private queued: string[] = []
  /** Output before this offset is history a fresh screen is being given back. */
  private replayEnd = 0
  /** Chunks of that history written to the screen and not yet parsed. */
  private replaying = 0
  /** When the person last typed, clicked or pasted in this terminal, or chose a command. */
  private gestureAt: number | null = null

  private ready: Promise<XTerm> | null = null
  private term: XTerm | null = null
  private fitAddon: FitAddon | null = null
  private searchAddon: SearchAddon | null = null
  private opened = false
  private inputLabel = ''
  private readonly container = document.createElement('div')

  private readonly owner: Owner

  constructor(owner: Owner, number: number, title = '', remembered?: string) {
    this.owner = owner
    this.container.className = 'h-full w-full'
    // Only the person acts through the page's events; what a program prints cannot.
    const gesture = () => (this.gestureAt = Date.now())
    for (const type of ['keydown', 'pointerdown', 'paste'])
      this.container.addEventListener(type, gesture, true)
    this.view = {
      title,
      number,
      state: remembered ? 'reconnecting' : 'pending',
      exitCode: null,
      hasSelection: false,
    }
    // A terminal found again is read once its screen is shown (see `follow`).
    if (remembered) {
      this.serverId = remembered
      this.resuming = true
    }
  }

  // --- what a view reads -------------------------------------------------------------

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }
  getView = () => this.view

  /** The server's id, to remember the terminal across a reload. */
  get id(): string | null {
    return this.serverId
  }

  getSelection(): string {
    return this.term?.getSelection() ?? ''
  }

  private set(patch: Partial<TerminalView>) {
    this.view = { ...this.view, ...patch }
    this.listeners.forEach((l) => l())
    this.owner.changed()
  }

  rename(title: string) {
    if (title.trim()) this.set({ title: title.trim() })
  }

  // --- the screen --------------------------------------------------------------------

  private ensureTerm(): Promise<XTerm> {
    this.ready ??= (async () => {
      const [
        fontFamily,
        { Terminal },
        { FitAddon },
        { SearchAddon },
        { WebLinksAddon },
        { Unicode11Addon },
        { ClipboardAddon },
      ] = await Promise.all([
        terminalFont(),
        import('@xterm/xterm'),
        import('@xterm/addon-fit'),
        import('@xterm/addon-search'),
        import('@xterm/addon-web-links'),
        import('@xterm/addon-unicode11'),
        import('@xterm/addon-clipboard'),
        import('@xterm/xterm/css/xterm.css'),
      ])
      const term = new Terminal({
        cursorBlink: true,
        fontFamily,
        fontSize: 13,
        scrollback: SCROLLBACK_LINES,
        allowProposedApi: true,
        // The WebGL renderer paints on a canvas: this keeps the rows as text a screen
        // reader (and the page) can read.
        screenReaderMode: true,
        theme: terminalTheme(),
        // A hyperlink a program names (OSC 8) opens as a printed address does: only
        // http(s), in a tab that cannot reach this page, and with no prompt. Its label
        // can hide the address, so the pointer on it shows the host and the address.
        linkHandler: {
          activate: (_event, uri) => openWebAddress(uri),
          hover: (_event, uri) => {
            const title = webAddressTitle(uri)
            if (title) this.container.title = title
          },
          leave: () => this.container.removeAttribute('title'),
        },
      })
      this.fitAddon = new FitAddon()
      this.searchAddon = new SearchAddon()
      term.loadAddon(this.fitAddon)
      term.loadAddon(this.searchAddon)
      term.loadAddon(new Unicode11Addon())
      term.unicode.activeVersion = '11'
      // Only an http(s) address opens, in a tab that cannot reach this page.
      term.loadAddon(new WebLinksAddon((_event, uri) => openWebAddress(uri)))
      // A program may put text on the clipboard (OSC 52) only while the person is at this
      // terminal, shortly after they acted in it; it may never read it.
      term.loadAddon(
        new ClipboardAddon(undefined, {
          readText: async () => '',
          writeText: async (_selection, text) => {
            const focused =
              document.hasFocus() &&
              this.container.contains(document.activeElement)
            if (!clipboardWriteAllowed(Date.now(), this.gestureAt, focused))
              return
            await navigator.clipboard.writeText(text)
          },
        }),
      )
      // A file named in the output opens at its line. A web address is the addon's above.
      term.registerLinkProvider({
        provideLinks: (y, callback) => {
          const line = term.buffer.active
            .getLine(y - 1)
            ?.translateToString(true)
          const links = line
            ? linksIn(line, this.owner.root).filter((l) => !l.external)
            : []
          callback(
            links.length === 0
              ? undefined
              : links.map((l) => ({
                  text: l.text,
                  range: {
                    start: { x: l.start + 1, y },
                    end: { x: l.end, y },
                  },
                  activate: () => openTerminalLink(l),
                })),
          )
        },
      })
      term.attachCustomKeyEventHandler((e) => {
        if (e.type !== 'keydown') return true
        const command = terminalShortcut(e)
        // Reading the scrollback keeps the shell's own Ctrl+A, Home and End.
        if (command === 'terminal.copy') this.copySelection()
        else if (command === 'terminal.selectAll') term.selectAll()
        else if (command === 'terminal.scrollTop') term.scrollToTop()
        else if (command === 'terminal.scrollBottom') term.scrollToBottom()
        // The drawer's own keys are not typed into the shell.
        return command === null
      })
      // What a screen answers while history is given back is an answer to a program that
      // asked long ago: it would land at today's prompt as junk.
      // shortcut: keys typed while history is parsed are dropped too (xterm gives one onData
      // for both); upgrade to telling a reply from a key when someone loses a keystroke.
      term.onData((data) => {
        if (this.replaying === 0) this.send(data)
      })
      term.onResize(({ rows, cols }) => this.resize(rows, cols))
      term.onSelectionChange(() =>
        this.set({ hasSelection: term.hasSelection() }),
      )
      this.term = term
      return term
    })()
    return this.ready
  }

  /** Shows the screen in `host`, and starts the shell if this terminal waits for one. */
  async mount(host: HTMLElement): Promise<void> {
    const term = await this.ensureTerm()
    // A view that went away while xterm loaded shows nothing, and reads nothing.
    if (this.disposed || !host.isConnected) return
    host.appendChild(this.container)
    if (!this.opened) {
      this.opened = true
      term.open(this.container)
      if (this.inputLabel)
        term.textarea?.setAttribute('aria-label', this.inputLabel)
      void this.enableWebgl(term)
    }
    this.fit()
    if (this.view.state === 'pending') void this.start(term.rows, term.cols)
    else {
      this.follow()
      this.runQueued()
    }
  }

  /** Gives the screen back; the terminal and its scrollback stay. The pointer leaves
   * with the screen, so no link's address is left on it. */
  unmount(host: HTMLElement) {
    if (this.container.parentElement !== host) return
    host.removeChild(this.container)
    this.container.removeAttribute('title')
    // ONLY A TERMINAL ON SCREEN READS ITS OUTPUT. Each stream holds one of the six
    // connections a browser keeps to the engine over HTTP/1.1 (`serve --insecure`, the
    // README's own start), and the session page holds three of its own: a third open
    // terminal left no connection for anything else. The shell runs on, the server keeps
    // its output, and the screen reads on from its offset when it is shown again.
    this.stream?.abort()
    this.stream = null
  }

  /** Reads the shell's output while its screen is shown. */
  private follow() {
    if (
      this.serverId &&
      !this.stream &&
      this.view.state !== 'ended' &&
      this.container.isConnected
    )
      this.attach(this.serverId)
  }

  private async enableWebgl(term: XTerm) {
    try {
      const { WebglAddon } = await import('@xterm/addon-webgl')
      if (this.disposed) return
      const webgl = new WebglAddon()
      webgl.onContextLoss(() => webgl.dispose())
      term.loadAddon(webgl)
    } catch {
      // No WebGL here: xterm's own renderer draws it.
    }
  }

  fit() {
    if (!this.container.isConnected) return
    try {
      this.fitAddon?.fit()
    } catch {
      // The host has no size yet; the next resize fits it.
    }
  }

  focus() {
    this.term?.focus()
  }

  recolor() {
    if (this.term) this.term.options.theme = terminalTheme()
  }

  setInputLabel(label: string) {
    this.inputLabel = label
    this.term?.textarea?.setAttribute('aria-label', label)
  }

  paste(text: string) {
    this.term?.paste(text)
  }

  /** The selection onto the clipboard; a refused write says nothing. */
  copySelection() {
    const text = this.getSelection()
    if (text) void navigator.clipboard.writeText(text).catch(() => {})
  }

  /** What the clipboard holds, typed into the shell as a paste. */
  pasteClipboard() {
    void navigator.clipboard
      .readText()
      .then((text) => this.paste(text))
      .catch(() => {})
  }

  selectAll() {
    this.term?.selectAll()
  }

  scrollToBottom() {
    this.term?.scrollToBottom()
  }

  /** The links on the rows in view, for a person on the keyboard. */
  visibleLinks(): TerminalLink[] {
    const term = this.term
    if (!term) return []
    const buffer = term.buffer.active
    const links: TerminalLink[] = []
    for (let y = buffer.viewportY; y < buffer.viewportY + term.rows; y++) {
      const line = buffer.getLine(y)?.translateToString(true)
      if (line) links.push(...linksIn(line, this.owner.root))
    }
    return links
  }

  noteShell(shell: string | undefined) {
    if (shell && shell !== this.view.shell) this.set({ shell })
  }

  findNext(query: string): boolean {
    return this.searchAddon?.findNext(query) ?? false
  }
  findPrevious(query: string): boolean {
    return this.searchAddon?.findPrevious(query) ?? false
  }
  clearSearch() {
    this.searchAddon?.clearDecorations()
  }

  // --- the connection ----------------------------------------------------------------

  // A shell a server restart ended leaves its history there until the person closes the
  // terminal, and so does one that ended before it took any input (for ten minutes), so
  // their id stays: closing it has the server forget the terminal. Any other end the server
  // explained (a legal hold placed on the folder) is shown with its reason; the server has
  // already forgotten that terminal. The reason is the exit frame's; none for an end the
  // stream did not explain.
  private end(code: number | null, reason?: string) {
    const restarted = reason === RESTART_REASON
    const endedLegalHold = reason === LEGAL_HOLD_REASON
    const endedWhy =
      reason && !restarted && !endedLegalHold && !CODE_REASONS.has(reason)
        ? reason
        : undefined
    this.stream?.abort()
    this.stream = null
    if (!restarted && !reason?.startsWith(ENDED_BEFORE_INPUT))
      this.serverId = null
    this.unsent = ''
    this.queued = []
    this.set({
      state: 'ended',
      exitCode: code,
      restarted,
      endedLegalHold,
      endedWhy,
    })
  }

  // Reads the output until the shell ends. A dropped connection is retried, from the offset
  // already shown, for as long as the server still holds the shell for this person (it
  // answers a refusal, 404 or 410 or 403, once it does not): the server has no time limit,
  // so neither has the view. A refusal (403) that is not for the extra check is not retried:
  // asking again cannot change it.
  private attach(id: string) {
    this.stream?.abort()
    const ctl = new AbortController()
    this.stream = ctl
    this.serverId = id
    // Only a terminal found again (a reload, another browser's) is given history back. A
    // shell started just now may ask its terminal something before the stream opens, and
    // waits for the answer.
    const restoring = this.resuming
    const run = async () => {
      let wait = FIRST_RETRY_MS
      while (!ctl.signal.aborted) {
        try {
          const options: Omit<Parameters<typeof subscribeStream>[0], 'path'> = {
            query: { from: String(this.offset) },
            token: useSessionStore.getState().csrfToken,
            tenant: this.owner.tenant,
            signal: ctl.signal,
            onOpen: () => {
              wait = FIRST_RETRY_MS
              this.resuming = false
              this.set({ state: 'live' })
              this.runQueued()
            },
            onMessage: (msg) => {
              if (ctl.signal.aborted) return
              if (msg.event === 'exit') {
                const body = JSON.parse(msg.data) as {
                  code?: number
                  reason?: string
                }
                this.end(body.code ?? null, body.reason)
                return
              }
              if (msg.event === 'replay') {
                // Only a screen that starts empty is given history back; one that dropped
                // its connection is shown what it missed, and may still be asked.
                if (restoring && this.offset === 0)
                  this.replayEnd = (JSON.parse(msg.data) as { end: number }).end
                return
              }
              if (msg.event !== 'out') return
              const frame = JSON.parse(msg.data) as { o: number; d: string }
              const bytes = decode(frame.d)
              // Bytes at or before the offset were shown already.
              const skip = Math.max(0, this.offset - frame.o)
              if (skip >= bytes.length) return
              this.offset = frame.o + bytes.length
              this.write(skip ? bytes.subarray(skip) : bytes, frame.o)
            },
          }
          // Each route is named literally, so the console's route census reads both: a registered
          // folder's terminal, and a session's own folder's under its run.
          const run = terminalRun(this.owner.workspaceRef)
          await (run === null
            ? subscribeStream({
                path: `/v1/m/sessions/workspaces/${encodeURIComponent(this.owner.workspaceRef)}/terminals/${encodeURIComponent(id)}/stream`,
                ...options,
              })
            : subscribeStream({
                path: `/v1/m/sessions/runs/${encodeURIComponent(run)}/terminals/${encodeURIComponent(id)}/stream`,
                ...options,
              }))
          if (this.view.state === 'ended') return // ended by an exit frame
        } catch (err) {
          if (ctl.signal.aborted) return
          const { status, code } = err as { status?: number; code?: string }
          // The step-up this server asks for lapsed: the server ended the stream and
          // refuses it until the check is met again, while the shell keeps running.
          // Retrying cannot meet it, so the person is asked, and the terminal reconnects
          // once it is done.
          if (status === 403 && code === 'step_up_required') {
            this.stream = null
            this.set({ state: 'reconnecting' })
            this.awaitStepUp()
            return
          }
          // Refused otherwise (the person's right to a terminal here was withdrawn, and the
          // server ended the shell with it): asking again would be refused again, so the
          // terminal ends and the person is told why, once. A reload that remembered it
          // forgets it.
          if (status === 403) {
            if (!this.resuming) this.end(null)
            this.owner.refused(this, { kind: 'revoked' }, this.resuming)
            return
          }
          // Any other refusal settles the stream (streamRefused): it is never asked again by
          // itself. A shell the server no longer holds (404, 410), or one it refuses: a reload
          // that remembered it forgets it.
          if (streamRefused(err)) {
            if (this.resuming) this.owner.forget(this)
            else this.end(null)
            return
          }
        }
        if (ctl.signal.aborted) return
        this.set({ state: 'reconnecting' })
        await new Promise((r) => setTimeout(r, wait))
        wait = Math.min(wait * 2, MAX_RETRY_MS)
      }
    }
    void run()
  }

  private write(bytes: Uint8Array, at: number) {
    if (at >= this.replayEnd || !this.term) {
      this.term?.write(bytes)
      return
    }
    this.replaying++
    this.term.write(bytes, () => {
      this.replaying--
      this.runQueued()
    })
  }

  /** Starts the shell in the folder; the size is the window the screen already has. */
  async start(rows: number, cols: number): Promise<void> {
    this.set({ state: 'starting' })
    this.offset = 0
    try {
      // Every write of this shell names the tenant its group was opened in
      // (`owner.tenant`), fixed for the group's life, never a read per
      // keystroke.
      const started = await agentOpsApi.startTerminal(
        this.owner.workspaceRef,
        {
          rows,
          cols,
          ...(this.owner.session ? { session: this.owner.session } : {}),
        },
        { tenant: this.owner.tenant },
      )
      if (this.disposed) {
        void agentOpsApi
          .closeTerminal(this.owner.workspaceRef, started.terminal, {
            tenant: this.owner.tenant,
          })
          .catch(() => {})
        return
      }
      this.resuming = false
      this.serverId = started.terminal
      this.noteShell(started.shell)
      this.follow()
    } catch (err) {
      // A refused start leaves nothing behind: the group says why.
      this.owner.refused(this, problemOf(err))
    }
  }

  /** Asks the person for the server's extra check, once; the stream waits until it is met,
   * then reconnects. What is typed meanwhile is discarded, never sent later: nobody proved
   * presence for it, and a terminal does not echo locally, so the person who passes the check
   * could not see what would run under it. The terminal says so once the check is met. */
  private awaitStepUp() {
    if (this.steppingUp) return
    this.steppingUp = true
    this.askStepUp()
  }

  private askStepUp() {
    this.owner.refused(
      this,
      { kind: 'step_up', retry: () => this.resume() },
      false,
    )
  }

  /** The extra check was met: the stream reconnects, and the person is told if something
   * they typed meanwhile was not sent. */
  private resume() {
    this.steppingUp = false
    this.owner.dismiss()
    this.follow()
    if (this.dropped) {
      this.dropped = false
      this.owner.refused(this, { kind: 'stepUpDropped' }, false)
    }
  }

  private async flush() {
    if (this.sending || this.steppingUp) return
    this.sending = true
    try {
      while ((this.inFlight || this.unsent) && this.serverId) {
        if (!this.inFlight) {
          // UTF-8 needs at most three bytes per UTF-16 code unit. Keep each
          // request below the server's 64 KiB limit, including non-ASCII paste.
          let chunkEnd = Math.min(this.unsent.length, Math.floor(65536 / 3))
          const last = this.unsent.charCodeAt(chunkEnd - 1)
          if (chunkEnd < this.unsent.length && last >= 0xd800 && last <= 0xdbff)
            chunkEnd--
          // One input at a time, numbered in this tab's stream: sent again unchanged until
          // the engine answers, which types it exactly once however often it arrives.
          this.inFlight = {
            seq: ++this.inputSeq,
            data: this.unsent.slice(0, chunkEnd),
          }
          this.unsent = this.unsent.slice(chunkEnd)
        }
        const input = this.inFlight
        try {
          await agentOpsApi.terminalInput(
            this.owner.workspaceRef,
            this.serverId,
            input.data,
            { tenant: this.owner.tenant },
            { stream: this.inputStream, seq: input.seq },
          )
        } catch (err) {
          // A shell the server no longer holds takes nothing more; what ended it, and
          // whether its history stays to be closed, is the stream's exit frame to say.
          if (
            err instanceof ApiError &&
            (err.status === 404 || err.status === 410)
          ) {
            this.inFlight = undefined
            this.unsent = ''
            this.owner.refused(this, { kind: 'notSent' }, false)
            return
          }
          if (problemOf(err).kind === 'step_up') {
            // What the check refused is discarded (awaitStepUp says why), with what followed it.
            // The engine types a stream's inputs only in order, so it would wait for the refused
            // one forever: what is typed after the check goes in a new stream, numbered from one.
            this.inFlight = undefined
            this.inputRetries = 0
            this.inputStream = newInputStreamId()
            this.inputSeq = 0
            this.unsent = ''
            this.dropped = true
            this.awaitStepUp()
            return
          }
          // A keystroke is never lost, and never typed twice. What the server could not
          // answer for now (the transport failed, the engine was briefly unavailable or
          // still busy) is sent again, the same input with the same number, after a
          // growing wait; the engine types it once even if it had arrived. The person hears
          // of it only when it still cannot be sent, and it stays queued.
          if (transientInputFailure(err) && this.inputRetries < INPUT_RETRIES) {
            const wait = 250 * 2 ** this.inputRetries++
            this.sending = false
            window.setTimeout(() => void this.flush(), wait)
            return
          }
          this.inputRetries = 0
          this.owner.refused(this, problemOf(err), false)
          return
        }
        this.inFlight = undefined
        this.inputRetries = 0
      }
    } finally {
      this.sending = false
    }
  }

  send(data: string) {
    if (!this.serverId || this.view.state === 'ended') return
    // Typing into a terminal that waits for the extra check sends nothing (awaitStepUp says
    // why), and asks for the check again once the person closed the dialog undone: this is
    // the way back to it.
    if (this.steppingUp) {
      this.dropped = true
      if (!useStepUpStore.getState().request) this.askStepUp()
      return
    }
    this.unsent += data
    void this.flush()
  }

  /** The commands chosen for this shell that it has not run yet. */
  pendingCommands(): string[] {
    return [...this.queued]
  }

  /** Types a command into the shell and runs it; before the shell is live, once it is. */
  run(command: string) {
    if (this.view.state === 'ended') return
    this.gestureAt = Date.now() // the person chose this command
    this.queued.push(command)
    this.runQueued()
  }

  private runNow(command: string) {
    // ^U clears what was typed; paste keeps a multi-line command in one piece (bracketed
    // paste where the shell asks for it); Enter runs it.
    this.send('\x15')
    this.term?.paste(command)
    this.send('\r')
    this.term?.focus()
  }

  // A command waits for a live shell, a screen that was opened (a screen that never was has
  // nowhere to paste through: a terminal found again behind a shut drawer) and the history.
  private runQueued() {
    if (this.view.state !== 'live' || !this.opened || this.replaying > 0) return
    const all = this.queued
    this.queued = []
    all.forEach((c) => this.runNow(c))
  }

  private resize(rows: number, cols: number) {
    clearTimeout(this.resizeTimer)
    this.resizeTimer = setTimeout(() => {
      if (this.serverId && this.view.state !== 'ended')
        void agentOpsApi
          .terminalSize(
            this.owner.workspaceRef,
            this.serverId,
            { rows, cols },
            { tenant: this.owner.tenant },
          )
          .catch(() => {})
    }, RESIZE_DEBOUNCE_MS)
  }

  /**
   * Ends the shell on the server and everything it started, or has the server forget the
   * history of one a restart ended. A shell the server no longer holds is closed already;
   * any other failure throws, because the shell still runs or its history stays.
   */
  async close(): Promise<void> {
    const id = this.serverId
    if (id) {
      try {
        await agentOpsApi.closeTerminal(this.owner.workspaceRef, id, {
          tenant: this.owner.tenant,
        })
      } catch (err) {
        const gone =
          err instanceof ApiError && (err.status === 404 || err.status === 410)
        if (!gone) throw err
      }
    }
    if (this.view.state !== 'ended') this.end(null)
  }

  /** Lets go of the screen and the connection; the shell keeps running on the server. */
  dispose() {
    this.disposed = true
    this.stream?.abort()
    this.stream = null
    clearTimeout(this.resizeTimer)
    this.container.remove()
    this.term?.dispose()
    this.term = null
  }
}

// --- the group of one folder ---------------------------------------------------------

export interface GroupView {
  items: readonly TerminalController[]
  active: string | null
  /** The terminal shown beside the active one, if any. */
  split: string | null
  problem: TerminalProblem | null
}

interface Remembered {
  /** `number` is missing in a list an earlier console kept, whose default names were English. */
  items: { id: string; title: string; number?: number }[]
  active: number
}

/** A remembered terminal's name and number; an earlier console's default name gives its number. */
function rememberedName(
  item: Remembered['items'][number],
  fallback: number,
): { title: string; number: number } {
  if (typeof item.number === 'number' && item.number > 0)
    return { title: item.title, number: item.number }
  const legacy = /^Terminal (\d+)$/.exec(item.title)
  return legacy
    ? { title: '', number: Number(legacy[1]) }
    : { title: item.title, number: fallback }
}

/** The list belongs to one person in one tenant and folder, and session where there is one;
 * without a person nothing is kept. It goes when the session ends here, or when another
 * person signs in (lib/session-drafts). */
const storageKey = (
  person: string | null,
  tenant: string | null,
  ref: string,
  session: string | null,
) => {
  if (!person) return null
  const owner = [person, tenant ?? '', ref, ...(session ? [session] : [])]
  return `${TERMINALS_PREFIX}${JSON.stringify(owner)}`
}

function readRemembered(key: string | null): Remembered | null {
  if (!key) return null
  try {
    const raw = window.localStorage.getItem(key)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Remembered
    return Array.isArray(parsed.items) ? parsed : null
  } catch {
    return null
  }
}

export class TerminalGroup implements Owner {
  private view: GroupView = {
    items: [],
    active: null,
    split: null,
    problem: null,
  }
  private readonly listeners = new Set<() => void>()
  private count = 0
  private readonly storage: string | null
  private disposed = false

  readonly workspaceRef: string
  readonly session: string | null
  readonly tenant: string | null
  /** Settles once the first adopt read the server's terminals of this person in this
   * folder (or could not): a view that starts a shell on its own waits for it, so a
   * terminal the server holds is shown instead of one more being started. */
  ready: Promise<void> = Promise.resolve()
  /** Set by the view that knows the folder's path. */
  root: string | null = null
  setRoot(root: string) {
    this.root = root
  }

  constructor(
    workspaceRef: string,
    session: string | null,
    tenant: string | null,
    person: string | null,
  ) {
    this.workspaceRef = workspaceRef
    this.session = session
    this.tenant = tenant
    this.storage = storageKey(person, tenant, workspaceRef, session)
    const remembered = readRemembered(this.storage)
    if (remembered) {
      const items = remembered.items
        .filter((i) => typeof i.id === 'string' && typeof i.title === 'string')
        .map((i, at) => {
          const { title, number } = rememberedName(i, at + 1)
          return new TerminalController(this, number, title, i.id)
        })
      this.count = Math.max(0, ...items.map((c) => c.getView().number))
      const active = items[remembered.active] ?? items[0] ?? null
      this.view = {
        items,
        active: active?.key ?? null,
        split: null,
        problem: null,
      }
    }
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }
  getView = () => this.view

  /** A controller's own state changed: remember the list. */
  changed = () => {
    if (!this.storage) return
    try {
      const active = this.view.items.findIndex(
        (c) => c.key === this.view.active,
      )
      const items = this.view.items.flatMap((c) =>
        c.id
          ? [{ id: c.id, title: c.getView().title, number: c.getView().number }]
          : [],
      )
      if (items.length === 0) window.localStorage.removeItem(this.storage)
      else
        window.localStorage.setItem(
          this.storage,
          JSON.stringify({ items, active: Math.max(active, 0) }),
        )
    } catch {
      // A browser without storage loses the way back to a shell after a reload, nothing else.
    }
  }

  private update(patch: Partial<GroupView>) {
    this.view = { ...this.view, ...patch }
    this.listeners.forEach((l) => l())
    this.changed()
  }

  /** A new terminal waits for the person's act; its screen starts the shell. */
  create(): TerminalController {
    this.count++
    const next = new TerminalController(this, this.count)
    this.update({
      items: [...this.view.items, next],
      active: next.key,
      problem: null,
    })
    return next
  }

  /** Shows `key`; the one that was active takes the other half of a split. */
  select(key: string) {
    if (key === this.view.active) return
    const split = this.view.split === key ? this.view.active : this.view.split
    this.update({ active: key, split })
  }

  step(by: 1 | -1) {
    const { items, active } = this.view
    if (items.length < 2) return
    const at = items.findIndex((c) => c.key === active)
    const next = items[(at + by + items.length) % items.length]
    if (next) this.select(next.key)
  }

  /** Splits: a new terminal beside the active one, or the split closed. */
  toggleSplit() {
    if (this.view.split) {
      this.update({ split: null })
      return
    }
    const former = this.view.active
    this.create()
    this.update({ split: former })
  }

  active(): TerminalController | undefined {
    return this.view.items.find((c) => c.key === this.view.active)
  }

  remove(c: TerminalController) {
    c.dispose()
    const items = this.view.items.filter((o) => o !== c)
    const at = this.view.items.indexOf(c)
    const active =
      this.view.active === c.key
        ? (items[Math.min(at, items.length - 1)]?.key ?? null)
        : this.view.active
    const split = this.view.split === c.key ? null : this.view.split
    this.update({ items, active, split: split === active ? null : split })
  }

  refused = (c: TerminalController, problem: TerminalProblem, drop = true) => {
    if (drop) this.remove(c)
    // A shell refused for the extra check opens again once it is met, with the commands
    // the person had chosen to run in it.
    if (problem.kind === 'step_up' && drop) {
      const commands = c.pendingCommands()
      problem = {
        ...problem,
        retry: () => {
          this.dismiss()
          const next = this.create()
          for (const command of commands) next.run(command)
        },
      }
    }
    this.update({ problem })
    // The limit is full of terminals this browser may not know: show them.
    if (problem.kind === 'busy') void this.adopt()
  }

  forget = (c: TerminalController) => this.remove(c)

  /** Closes a terminal; one the server did not end stays, and the person is told. */
  async close(c: TerminalController): Promise<void> {
    try {
      await c.close()
      this.remove(c)
    } catch (err) {
      const stepUp = err instanceof ApiError && err.code === 'step_up_required'
      // An ended terminal runs nothing: what stays on the server is its history.
      const kind =
        c.getView().state === 'ended' ? 'forgetFailed' : 'closeFailed'
      this.update({
        problem: stepUp
          ? {
              kind: 'step_up',
              retry: () => {
                this.dismiss()
                void this.close(c)
              },
            }
          : { kind },
      })
    }
  }

  dismiss() {
    if (this.view.problem) this.update({ problem: null })
  }

  /**
   * Takes in the terminals the server holds for this person in this folder that this
   * browser lost the ids of (another browser, cleared site data), so they can be used or
   * closed. It only attaches; it never starts a shell.
   */
  async adopt(): Promise<void> {
    let listed
    try {
      listed = await agentOpsApi.listTerminals(this.workspaceRef, {
        tenant: this.tenant ?? undefined,
        ...(this.session ? { session: this.session } : {}),
      })
    } catch {
      return // A list that cannot be read changes nothing; the person still has their own.
    }
    for (const held of listed.items)
      this.view.items.find((c) => c.id === held.terminal)?.noteShell(held.shell)
    // A remembered terminal the server does not hold is gone; it was never read, so
    // nothing else would find out until it was shown.
    const listedIds = new Set(listed.items.map((t) => t.terminal))
    for (const c of this.view.items)
      if (c.id && !listedIds.has(c.id) && c.getView().state === 'reconnecting')
        this.forget(c)
    // A terminal being started may be in this list before its controller knows its id.
    const starting = this.view.items.some((c) =>
      ['pending', 'starting'].includes(c.getView().state),
    )
    if (this.disposed || starting) return
    const known = new Set(this.view.items.map((c) => c.id))
    const lost = listed.items.filter((t) => !known.has(t.terminal))
    if (lost.length === 0) return
    const adopted = lost.map((t) => {
      const c = new TerminalController(this, ++this.count, '', t.terminal)
      c.noteShell(t.shell)
      return c
    })
    this.update({
      items: [...this.view.items, ...adopted],
      active: this.view.active ?? adopted[0]!.key,
    })
  }

  /** Runs a command a person chose in the active terminal, or in a new one. */
  run(command: string) {
    // A command that acts as keys is refused, and the person is told.
    if (unsafeCommand(command)) {
      this.update({ problem: { kind: 'unsafe' } })
      return
    }
    const target = this.active()
    if (target && target.getView().state !== 'ended') target.run(command)
    else this.create().run(command)
  }

  dispose() {
    this.disposed = true
    this.view.items.forEach((c) => c.dispose())
    this.view = { items: [], active: null, split: null, problem: null }
    this.listeners.forEach((l) => l())
  }
}

// --- the registry --------------------------------------------------------------------

const groups = new Map<string, TerminalGroup>()
let recolorObserver: MutationObserver | null = null

/** The group of a folder, or of a session in it, for this sign-in; the same one every time it
 * is asked. A session's terminals are its own: what its conversation runs in a terminal runs
 * with its network, never in a terminal of another session or of the folder alone. */
export function terminalGroup(
  tenant: string | null,
  generation: number,
  person: string | null,
  workspaceRef: string,
  session: string | null = null,
): TerminalGroup {
  const scope = `${tenant ?? ''}:${generation}:${person ?? ''}:`
  const key = `${scope}${JSON.stringify([workspaceRef, session])}`
  let group = groups.get(key)
  if (!group) {
    // Another sign-in or tenant never sees these terminals: their screens go.
    for (const [k, g] of groups)
      if (!k.startsWith(scope)) {
        g.dispose()
        groups.delete(k)
      }
    group = new TerminalGroup(workspaceRef, session, tenant, person)
    groups.set(key, group)
    group.ready = group.adopt()
    recolorObserver ??= new MutationObserver(() =>
      groups.forEach((g) => g.getView().items.forEach((c) => c.recolor())),
    )
    recolorObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['class', 'data-theme'],
    })
  }
  return group
}

/** For tests: forget every group without touching the server. */
export function resetTerminalGroups() {
  groups.forEach((g) => g.dispose())
  groups.clear()
}

/** How many times in a row a terminal sends its input again before it tells the person. */
const INPUT_RETRIES = 6

/** transientInputFailure says whether a failed terminal input may succeed when sent again:
 * the transport failed, or the engine answered that it was unavailable or still busy. */
function transientInputFailure(err: unknown): boolean {
  if (err instanceof NetworkError) return true
  return (
    err instanceof ApiError &&
    (err.status === 429 ||
      err.status === 502 ||
      err.status === 503 ||
      err.status === 504)
  )
}

/** newInputStreamId is a random id for one tab's input stream (letters and digits). */
function newInputStreamId(): string {
  const bytes = new Uint8Array(16)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}
