// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page, type Response } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { sessionToken } from './live-session'

// The terminal in the browser, on a real engine: a shell opens in a registered folder,
// runs git there, cannot write outside it, is recorded in the audit ledger, survives a
// reload, and is refused to a person without the right to write the folder. The session
// pane mounts the same component; its tab is covered by the console's component tests,
// because a session needs a vendor tool signed in.
process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'terminal-journey-password-42'

test.describe.configure({ retries: 0 })
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

const screen = (page: Page) => page.getByTestId('terminal-screen')

// The terminal a person opens comes where they look: its box meets the viewport. The spec never
// scrolls to it; the console must bring it there.
const onScreen = (page: Page) =>
  screen(page).evaluate((el) => {
    const r = el.getBoundingClientRect()
    return (
      r.width > 0 &&
      r.height > 0 &&
      r.bottom > 0 &&
      r.right > 0 &&
      r.top < window.innerHeight &&
      r.left < window.innerWidth
    )
  })

// typeLine does not wait: the screen shows the typed line at once, before the shell runs it. So
// the text a wait looks for after it must not be in the line itself, or the wait passes on the
// echo; a command builds such text with printf.
async function typeLine(page: Page, line: string) {
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.type(line)
  await page.keyboard.press('Enter')
}

// The folder this journey registered: a fresh engine lists a folder of its own first.
async function browseFolder(page: Page) {
  await page
    .getByRole('row', { name: /Terminal folder/ })
    .getByRole('button', { name: 'Browse files' })
    .click()
}

async function openFolderTerminal(page: Page) {
  await page.goto('/sessions?tab=workspaces')
  await browseFolder(page)
  // The folder settings cards above the tabs load asynchronously and expand once ready;
  // wait for them so a late response does not shift the Terminal tab or Open terminal
  // button while it is being clicked.
  await expect(
    page.getByRole('radiogroup', { name: 'Default permission' }),
  ).toBeVisible()
  await page.getByRole('tab', { name: 'Terminal', exact: true }).click()
}

// A running shell asks before it ends: the tab's close, then the dialog's.
async function closeRunning(page: Page) {
  await page.getByRole('button', { name: 'Close Terminal 1' }).click()
  await page
    .getByRole('button', { name: 'Close terminal', exact: true })
    .click()
}

// A full-screen curses program, written into the folder so the shell can read it: it draws on
// the alternate screen at its own coordinates, reads keys one at a time (an arrow comes as an
// escape sequence the program decodes), redraws on a resize, and prints the word it was given
// after it gives the screen back.
const CURSES_PROGRAM = `import curses
def main(s):
    s.keypad(True)
    h, w = s.getmaxyx()
    s.addstr(0, 0, "CURSES-READY %dx%d" % (w, h))
    s.addstr(h - 1, 0, "curses-bottom-row")
    s.refresh()
    word = ""
    while True:
        c = s.get_wch()
        if c == curses.KEY_RESIZE:
            h, w = s.getmaxyx()
            s.erase()
            s.addstr(0, 0, "RESIZED %dx%d" % (w, h))
        elif c == curses.KEY_UP:
            s.addstr(1, 0, "ARROW-UP")
        elif c in ("\\n", "\\r", curses.KEY_ENTER):
            return word
        elif isinstance(c, str):
            word += c
            s.addstr(2, 0, "GOT " + word)
        s.refresh()
print("curses-done word=" + curses.wrapper(main))
`

// The rows the screen shows now. The screen's text also holds xterm's live region, which
// keeps what was printed, so what must be gone from the screen is read from the rows only.
const rows = (page: Page) => screen(page).locator('.xterm-accessibility-tree')

const sizeOf = async (page: Page, mark: string) => {
  const text = (await rows(page).textContent()) ?? ''
  const m = new RegExp(`${mark} (\\d+)x(\\d+)`).exec(text)
  expect(m, `${mark} on screen: ${text.slice(0, 200)}`).not.toBeNull()
  return { cols: Number(m![1]), rows: Number(m![2]) }
}

// By real use: what a person runs in a terminal, through the real PTY. A
// prompt that waits for input and takes a paste, Ctrl+C reaching the program in front, a long
// install redrawing its progress in place, a full-screen program drawing and reading keys and
// a resize, and the screen it gives back.
async function realPrograms(page: Page, folder: string) {
  // A prompt that waits: it is on the screen before anything is typed, and a paste answers it.
  // Every text a step waits for is built by the program, never typed verbatim: the echo of the
  // typed line would otherwise satisfy the wait before the program has run.
  await typeLine(page, `read -r -p "$(printf '%s? ' Name)" n; echo "hello, $n"`)
  await expect(screen(page)).toContainText('Name? ', { timeout: 20_000 })
  await page.locator('.xterm-helper-textarea').evaluate((el) => {
    const data = new DataTransfer()
    data.setData('text/plain', 'Ada Lovelace')
    el.dispatchEvent(
      new ClipboardEvent('paste', { clipboardData: data, bubbles: true }),
    )
  })
  await page.keyboard.press('Enter')
  await expect(screen(page)).toContainText('hello, Ada Lovelace', {
    timeout: 20_000,
  })

  // Copy takes what the screen shows to the clipboard.
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
  await page.keyboard.press('Control+Shift+A')
  await page.keyboard.press('Control+Shift+C')
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()), {
      timeout: 10_000,
    })
    .toContain('hello, Ada Lovelace')

  // The copy leaves the whole screen selected, and with a selection Ctrl+C copies: a click
  // in the screen clears it, as a person's would, before the program is interrupted. xterm's
  // own layers lie over the rows, so the click is dispatched where they are without waiting
  // for the rows to be the topmost element.
  await rows(page).click({ force: true })
  await typeLine(page, 'clear')

  // Ctrl+C reaches the program in front of the shell, not the page.
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.type(
    "sh -c 'printf %s-%s sleep ready; echo; exec sleep 300'",
  )
  await expect(rows(page)).toContainText('exec sleep 300', { timeout: 10_000 })
  await page.keyboard.press('Enter')
  await expect(rows(page)).toContainText('sleep-ready', { timeout: 10_000 })
  await page.keyboard.press('Control+c')
  await typeLine(page, 'echo interrupted=$?')
  await expect(screen(page)).toContainText('interrupted=130', {
    timeout: 20_000,
  })

  // A long install: for five seconds a progress line is redrawn in place on one row, as npm
  // does, then the summary goes under it. The row shows the last state only.
  await typeLine(
    page,
    `clear; for i in $(seq 1 50); do printf '\\rinstalling %d/50' $i; sleep 0.1; done; printf '\\nadded %d packages\\n' 50`,
  )
  await expect(rows(page)).toContainText('added 50 packages', {
    timeout: 30_000,
  })
  await expect(rows(page)).toContainText('installing 50/50')
  await expect(rows(page)).not.toContainText('installing 49/50')

  // A full-screen program: it draws on its own screen, at its own rows.
  fs.writeFileSync(path.join(folder, 'tui.py'), CURSES_PROGRAM)
  await typeLine(page, 'clear; echo before-curses; python3 tui.py')
  await expect(rows(page)).toContainText('CURSES-READY', {
    timeout: 20_000,
  })
  await expect(rows(page)).toContainText('curses-bottom-row')
  await expect(rows(page)).not.toContainText('before-curses')
  const first = await sizeOf(page, 'CURSES-READY')
  expect(
    first.cols,
    'the program sees the screen the drawer has',
  ).toBeGreaterThan(40)

  // Keys reach it one at a time; an arrow arrives as the key it is.
  await page.keyboard.type('abc')
  await expect(rows(page)).toContainText('GOT abc', { timeout: 10_000 })
  await page.keyboard.press('ArrowUp')
  await expect(rows(page)).toContainText('ARROW-UP', { timeout: 10_000 })

  // A narrower window: the program is told and redraws at the new size. (The folder page
  // holds its content to about 1,000 px, so the window goes under that.)
  const viewport = page.viewportSize()!
  await page.setViewportSize({ width: 820, height: viewport.height })
  await expect(rows(page)).toContainText('RESIZED', { timeout: 20_000 })
  const narrow = await sizeOf(page, 'RESIZED')
  expect(narrow.cols, 'the program is told the new width').toBeLessThan(
    first.cols,
  )
  // Back to the first width; the key goes after the redraw, which wipes the screen.
  await page.setViewportSize(viewport)
  await expect(rows(page)).toContainText(`RESIZED ${first.cols}x`, {
    timeout: 20_000,
  })
  await page.keyboard.type('d')
  await expect(rows(page)).toContainText('GOT abcd', { timeout: 10_000 })

  // On exit the shell's own screen comes back, as it was, with the program's answer under it.
  await page.keyboard.press('Enter')
  await expect(rows(page)).toContainText('curses-done word=abcd', {
    timeout: 20_000,
  })
  await expect(rows(page)).toContainText('before-curses')
  await expect(rows(page)).not.toContainText('CURSES-READY')
}

// The programs a person uses, run as a person runs them on the engine's host: an npx install
// prompt answered, a real npm installation with its output, vim editing and saving a file, and
// htop drawn, used, resized and left. Nothing reaches a registry: the package is a local one,
// packed in the folder. Each program is the host's own; a missing one fails the journey.
const PACKAGE_JSON = JSON.stringify({
  name: 'olv-hello',
  version: '1.0.0',
  bin: { 'olv-hello': 'cli.js' },
})
const PACKAGE_CLI = "#!/usr/bin/env node\nconsole.log('olv-hello ran')\n"
// npm reads its cache and its settings from the folder, and asks as it asks a person: a clean
// environment, so a CI variable of the runner does not turn the prompt off.
const NPM_ENV =
  'env -i HOME="$PWD" PATH="$PATH" TERM="$TERM" npm_config_cache="$PWD/.npm-cache" npm_config_update_notifier=false npm_config_fund=false npm_config_audit=false'

async function realApplications(page: Page, folder: string) {
  await typeLine(
    page,
    'clear; for p in vim htop npm npx; do command -v "$p" >/dev/null && echo "have-$p" || echo "MISSING-$p"; done',
  )
  for (const p of ['vim', 'htop', 'npm', 'npx'])
    await expect(rows(page), `${p} on the engine's host`).toContainText(
      `have-${p}`,
      { timeout: 20_000 },
    )

  // A package of the folder's own, packed by npm in the terminal.
  console.log('terminal journey: pack')
  fs.mkdirSync(path.join(folder, 'olv-hello'), { recursive: true })
  fs.writeFileSync(path.join(folder, 'olv-hello', 'package.json'), PACKAGE_JSON)
  fs.writeFileSync(path.join(folder, 'olv-hello', 'cli.js'), PACKAGE_CLI, {
    mode: 0o755,
  })
  await typeLine(page, `clear; ${NPM_ENV} npm pack ./olv-hello`)
  await expect(rows(page)).toContainText('olv-hello-1.0.0.tgz', {
    timeout: 60_000,
  })

  // npx asks before it installs what is not there, and runs it once the person says yes.
  console.log('terminal journey: npx')
  await typeLine(
    page,
    `clear; ${NPM_ENV} npx --package=./olv-hello-1.0.0.tgz olv-hello`,
  )
  await expect(rows(page)).toContainText('Ok to proceed?', {
    timeout: 60_000,
  })
  await page.keyboard.type('y')
  await page.keyboard.press('Enter')
  await expect(rows(page)).toContainText('olv-hello ran', { timeout: 60_000 })

  // A real installation, its output on the screen, and what it installed runs.
  console.log('terminal journey: npm install')
  await typeLine(
    page,
    `clear; mkdir -p app && cd app && ${NPM_ENV} npm init -y >/dev/null && ${NPM_ENV} npm install ../olv-hello-1.0.0.tgz`,
  )
  await expect(rows(page)).toContainText(/added 1 package/, {
    timeout: 120_000,
  })
  await typeLine(page, './node_modules/.bin/olv-hello; cd ..')
  await expect(rows(page)).toContainText('olv-hello ran', { timeout: 20_000 })
  expect(
    fs.existsSync(path.join(folder, 'app', 'node_modules', 'olv-hello')),
  ).toBe(true)

  // vim: it takes the screen, a word is typed and saved, and the shell's screen comes back.
  console.log('terminal journey: vim')
  await typeLine(
    page,
    'clear; echo before-vim; vim -u NONE -i NONE -N -n notes.txt',
  )
  // vim's own status line, not the command typed above it: the file is new and vim owns the screen.
  await expect(rows(page)).toContainText('[New]', { timeout: 20_000 })
  await expect(rows(page)).not.toContainText('before-vim')
  // vim may still be draining xterm's terminal-capability replies right after drawing [New];
  // retry `i` only while the status line has not yet entered insert mode.
  await expect
    .poll(
      async () => {
        const text = (await rows(page).textContent()) ?? ''
        if (!text.includes('-- INSERT --')) await page.keyboard.type('i')
        return (await rows(page).textContent()) ?? ''
      },
      { timeout: 10_000, intervals: [200, 300, 500] },
    )
    .toContain('-- INSERT --')
  // On a loaded host vim can be in insert mode before its status line says so, and a retried
  // `i` is then text: Ctrl+U takes back whatever this insert typed before the words.
  await page.keyboard.press('Control+u')
  await page.keyboard.type('edited in vim')
  await expect(rows(page)).toContainText('edited in vim', { timeout: 10_000 })
  // Ctrl+C leaves insert mode as Escape does; the console keeps Escape for closing the
  // terminal's panel, and Ctrl+C is the key this journey already proves reaches the program.
  await page.keyboard.press('Control+c')
  await expect(rows(page)).not.toContainText('-- INSERT --', {
    timeout: 10_000,
  })
  await page.keyboard.type(':wq')
  await page.keyboard.press('Enter')
  await expect(rows(page)).toContainText('before-vim', { timeout: 20_000 })
  await expect
    .poll(() => fs.readFileSync(path.join(folder, 'notes.txt'), 'utf8'), {
      timeout: 10_000,
    })
    .toBe('edited in vim\n')

  // htop: it draws, answers a key (its help and back), redraws at a new width, and quits.
  console.log('terminal journey: htop')
  await typeLine(page, 'clear; echo before-htop; HTOPRC="$PWD/.htoprc" htop')
  await expect(rows(page)).toContainText('Quit', { timeout: 30_000 })
  await expect(rows(page)).not.toContainText('before-htop')
  // Its help screen opens on its own header (its last line, «Press any key to return», can be
  // below the rows a short window shows), and any key brings the meters back.
  await page.keyboard.press('h')
  await expect(rows(page)).toContainText('Released under the GNU GPL', {
    timeout: 20_000,
  })
  await page.keyboard.press('Space')
  await expect(rows(page)).not.toContainText('Released under the GNU GPL', {
    timeout: 20_000,
  })
  const viewport = page.viewportSize()!
  const isTerminalSize = (r: Response) =>
    r.request().method() === 'POST' &&
    new URL(r.url()).pathname.endsWith('/size')
  const narrowResize = page.waitForResponse(isTerminalSize, { timeout: 20_000 })
  await page.setViewportSize({ width: 820, height: viewport.height })
  expect((await narrowResize).ok()).toBe(true)
  await expect(rows(page)).toContainText('Quit', { timeout: 20_000 })
  const restoreResize = page.waitForResponse(isTerminalSize, {
    timeout: 20_000,
  })
  await page.setViewportSize(viewport)
  expect((await restoreResize).ok()).toBe(true)
  await page.keyboard.press('q')
  await expect(rows(page)).toContainText('before-htop', { timeout: 20_000 })
  await expect(rows(page)).not.toContainText('Quit')
}

test('a terminal in a folder: git status, confined, recorded, resumed, closed, refused', async ({
  page,
  browser,
}, testInfo) => {
  test.skip(!setupToken, 'Requires a fresh engine and PLAYWRIGHT_SETUP_TOKEN')
  // vim, htop, an npx prompt and an npm install follow the programs of the first pass.
  test.setTimeout(540_000)
  const captures =
    process.env.E2E_CAPTURE_DIR ?? testInfo.outputPath('captures')
  fs.mkdirSync(captures, { recursive: true })

  // A real folder with a Git repository and one untracked file, and a place outside it. The
  // place is not under /tmp: a confined terminal has a /tmp of its own and does not see what the
  // host keeps there, so a place there tells nothing about the refusal. A place it sees, outside
  // its folder (the home directory, a short path the screen keeps on one line), must be refused.
  const folder = fs.mkdtempSync(path.join(os.tmpdir(), 'olv-terminal-folder-'))
  const outside = fs.mkdtempSync(path.join(os.homedir(), '.olv-terminal-out-'))
  execFileSync('git', ['init', '-q', '-b', 'main'], { cwd: folder })
  fs.writeFileSync(path.join(folder, 'hello.txt'), 'hello\n')

  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('admin@example.com')
  await page.locator('#setup-password').fill(password)
  const setupResponse = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === '/v1/setup' &&
      r.request().method() === 'POST',
  )
  await page.getByRole('button', { name: /create administrator/i }).click()
  const setup = await setupResponse
  if (!setup.ok()) {
    await page.locator('#token').fill('')
    await page.locator('#setup-password').fill('')
  }
  expect(setup.ok(), `Setup HTTP status: ${setup.status()}`).toBe(true)
  await page.waitForURL('**/sessions', { timeout: 15_000 })

  const token = await sessionToken(page)
  const who = await page.request.get('/v1/auth/whoami', {
    headers: { Authorization: `Bearer ${token}` },
  })
  expect(who.ok()).toBe(true)
  const tenant = (await who.json()).grants[0].tenant as string
  const headers = {
    Authorization: `Bearer ${token}`,
    'X-Olivares-Tenant': tenant,
  }
  const registered = await page.request.post('/v1/m/sessions/workspaces', {
    headers,
    data: { name: 'Terminal folder', root_path: folder, mount_mode: 'rw' },
  })
  expect(registered.ok(), `register folder: HTTP ${registered.status()}`).toBe(
    true,
  )
  const ref = (await registered.json()).workspace_ref as string
  const terminals = `/v1/m/sessions/workspaces/${encodeURIComponent(ref)}/terminals`

  // OPENING THE TAB STARTS NOTHING: the shell starts when a person asks.
  const starts: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === terminals)
      starts.push(r.url())
  })
  await openFolderTerminal(page)
  await expect(
    page.getByRole('button', { name: 'Open terminal' }),
  ).toBeVisible()
  expect(starts).toHaveLength(0)

  // Open, and run git status in the folder.
  await page.getByRole('button', { name: 'Open terminal' }).click()
  await expect.poll(() => onScreen(page)).toBe(true)
  await expect(screen(page)).toContainText(folder, { timeout: 30_000 })
  expect(starts).toHaveLength(1)
  await typeLine(page, 'git status')
  await expect(screen(page)).toContainText('Untracked files', {
    timeout: 20_000,
  })
  await expect(screen(page)).toContainText('hello.txt')

  // The same confinement as a session: the folder is writable, nothing outside it is.
  await typeLine(page, 'touch inside-ok; echo inside=$?')
  await expect(screen(page)).toContainText('inside=0', { timeout: 20_000 })
  expect(fs.existsSync(path.join(folder, 'inside-ok'))).toBe(true)
  await typeLine(page, `touch ${outside}/escaped; echo outside=$?`)
  // Where the host gives the read-only mounts, the mount answers before Landlock, in its own
  // words. The refusal itself is the exit status and the file that is not there.
  await expect(screen(page)).toContainText(
    /Read-only file system|Permission denied/,
    { timeout: 20_000 },
  )
  await expect(screen(page)).toContainText('outside=1')
  expect(fs.existsSync(path.join(outside, 'escaped'))).toBe(false)

  await page.screenshot({
    path: path.join(captures, 'terminal-1280-light.png'),
  })
  const violations = (
    await new AxeBuilder({ page })
      .include('[data-testid="session-terminal"]')
      .analyze()
  ).violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
  expect(violations.map((v) => `${v.id}: ${v.help}`)).toEqual([])

  // Every start and every command line is in the audit ledger: one start and the three
  // lines typed above. (The ledger seals each line's text in the event's metadata; the list
  // names the events, the offline archive carries the text.)
  const audit = await page.request.get('/v1/audit', {
    headers,
    params: { limit: '500' },
  })
  expect(audit.ok()).toBe(true)
  const actions = ((await audit.json()).items as { action: string }[]).map(
    (event) => event.action,
  )
  expect(actions.filter((a) => a === 'sessions.terminal.start')).toHaveLength(1)
  expect(actions.filter((a) => a === 'sessions.terminal.command')).toHaveLength(
    3,
  )
  const exported = await page.request.get('/v1/audit/export', { headers })
  console.log(
    `audit export: HTTP ${exported.status()}, carries the typed line: ${(await exported.text()).includes('git status')}`,
  )

  // A reload finds the same shell: its earlier output is still on the screen. The folder is
  // in the page's address, so the reload reopens it.
  await page.reload()
  await page.getByRole('tab', { name: 'Terminal', exact: true }).click()
  await expect(screen(page)).toContainText('Untracked files', {
    timeout: 30_000,
  })
  expect(starts).toHaveLength(1)

  // A terminal programs recognize, and history the server keeps: after a reload the first of
  // 5,000 lines is still there to scroll to.
  await typeLine(page, 'echo id=$TERM,$COLORTERM')
  await expect(screen(page)).toContainText('id=xterm-256color,truecolor', {
    timeout: 20_000,
  })
  await typeLine(page, "seq 1 5000; printf '%s%s\\n' seq done")
  await expect(screen(page)).toContainText('seqdone', { timeout: 30_000 })
  await page.reload()
  await page.getByRole('tab', { name: 'Terminal', exact: true }).click()
  await expect(screen(page)).toContainText('seqdone', { timeout: 30_000 })
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.press('Control+Shift+Home')
  await expect(screen(page)).toContainText(/1\s*2\s*3\s*4\s*5/, {
    timeout: 20_000,
  })
  await page.keyboard.press('Control+Shift+End')
  await expect(screen(page)).toContainText('seqdone')
  expect(starts).toHaveLength(1)

  console.log('terminal journey: real programs')
  await realPrograms(page, folder)
  console.log('terminal journey: real applications')
  await realApplications(page, folder)

  // Close ends the shell.
  await closeRunning(page)
  await expect(
    page.getByRole('button', { name: 'Open terminal' }),
  ).toBeVisible()

  // A person without the right to write the folder is refused, and nothing starts.
  const viewerMail = 'viewer@example.com'
  const created = await page.request.post('/v1/users', {
    headers,
    data: {
      email: viewerMail,
      password,
      tenant,
      role: 'viewer',
    },
  })
  expect(created.ok(), `create viewer: HTTP ${created.status()}`).toBe(true)
  const login = await page.request.post('/v1/auth/login', {
    data: { email: viewerMail, password },
  })
  expect(login.ok()).toBe(true)
  const viewerToken = (await login.json()).token as string
  const refused = await page.request.post(terminals, {
    headers: {
      Authorization: `Bearer ${viewerToken}`,
      'X-Olivares-Tenant': tenant,
    },
    data: { rows: 24, cols: 80 },
  })
  expect([403, 404]).toContain(refused.status())

  // At 390 px, on a touch screen: the terminal fits and the keys a touch keyboard lacks are there.
  const phone = await browser.newContext({
    baseURL: testInfo.project.use.baseURL,
    storageState: await page.context().storageState(),
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
  })
  const small = await phone.newPage()
  await openFolderTerminal(small)
  await small.getByRole('button', { name: 'Open terminal' }).click()
  // At 390 px the terminal is placed below the fold, and xterm draws nothing while it is off screen:
  // the console brings the one a person opened into view, and its prompt shows with no scroll here.
  await expect.poll(() => onScreen(small)).toBe(true)
  await expect(screen(small)).toContainText(folder.slice(-12), {
    timeout: 30_000,
  })
  await expect(small.getByTestId('terminal-keys')).toBeVisible()
  await small.getByRole('button', { name: 'Ctrl+C' }).click()
  await typeLine(small, 'echo narrow=$((6*7))')
  await expect(screen(small)).toContainText('narrow=42', { timeout: 20_000 })
  const overflow = await small.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  await small.screenshot({
    path: path.join(captures, 'terminal-390-light.png'),
  })
  const lightBg = await screen(small).evaluate(
    (el) => getComputedStyle(el).backgroundColor,
  )
  await small.emulateMedia({ colorScheme: 'dark' })
  await expect
    .poll(
      () =>
        small.evaluate((before) => {
          const root = document.documentElement
          const el = document.querySelector('[data-testid="terminal-screen"]')
          const bg = el ? getComputedStyle(el).backgroundColor : before
          const transitioning = document
            .getAnimations()
            .some(
              (a) => a instanceof CSSTransition && a.playState === 'running',
            )
          return (
            root.classList.contains('dark') && bg !== before && !transitioning
          )
        }, lightBg),
      { timeout: 10_000 },
    )
    .toBe(true)
  await small.screenshot({ path: path.join(captures, 'terminal-390-dark.png') })
  const darkViolations = (
    await new AxeBuilder({ page: small })
      .include('[data-testid="session-terminal"]')
      .analyze()
  ).violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
  expect(darkViolations.map((v) => `${v.id}: ${v.help}`)).toEqual([])
  await closeRunning(small)
  await phone.close()

  fs.rmSync(folder, { recursive: true, force: true })
  fs.rmSync(outside, { recursive: true, force: true })
})
