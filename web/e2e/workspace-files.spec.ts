// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'
import {
  existsSync,
  lstatSync,
  mkdtempSync,
  readFileSync,
  readlinkSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { sessionToken } from './live-session'

process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1'
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const PASSWORD = 'correct-horse-battery-staple-42'
const PNG =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='

test('workspace files: rendered previews, confined HTML and URL continuity', async ({
  page,
}, testInfo) => {
  test.skip(!setupToken, 'Run via scripts/web-e2e.sh with a fresh engine')
  test.setTimeout(240_000)
  page.setDefaultTimeout(10_000)
  const folder = mkdtempSync(join(tmpdir(), 'olivares-workspace-preview-'))
  const scriptRequests: string[] = []
  page.on('request', (request) => {
    if (new URL(request.url()).pathname === '/__workspace_html_script_ran')
      scriptRequests.push(request.url())
  })
  let ref = ''
  let headers: Record<string, string> | undefined
  try {
    await page.goto('/setup')
    await page.locator('#token').fill(setupToken)
    await page.locator('#setup-email').fill('admin@example.com')
    await page.locator('#setup-password').fill(PASSWORD)
    await page.getByRole('button', { name: /create administrator/i }).click()
    await page.waitForURL('**/sessions')

    const token = await sessionToken(page)
    const who = await page.request.get('/v1/auth/whoami', {
      headers: { Authorization: `Bearer ${token}` },
    })
    expect(who.ok()).toBe(true)
    const tenant = (await who.json()).grants[0].tenant as string
    headers = { Authorization: `Bearer ${token}`, 'X-Olivares-Tenant': tenant }
    const registered = await page.request.post('/v1/m/sessions/workspaces', {
      headers,
      data: {
        name: 'File preview fixture',
        root_path: folder,
        mount_mode: 'rw',
        dlp_mode: 'off',
      },
    })
    expect(registered.ok()).toBe(true)
    ref = (await registered.json()).workspace_ref as string
    const base = `/v1/m/sessions/workspaces/${encodeURIComponent(ref)}`
    const docs = await page.request.post(`${base}/files/dir`, {
      headers,
      params: { path: 'docs' },
    })
    expect(docs.ok(), `create docs/: HTTP ${docs.status()}`).toBe(true)
    const write = async (path: string, content: string, binary = false) => {
      const response = await page.request.put(`${base}/files/raw`, {
        headers: {
          ...headers,
          'Content-Type': binary
            ? 'application/octet-stream'
            : 'text/plain; charset=utf-8',
        },
        params: { path },
        data: binary ? Buffer.from(content, 'base64') : content,
      })
      expect(response.ok(), `write ${path}: HTTP ${response.status()}`).toBe(
        true,
      )
    }
    await write('docs/README.md', '# Guide\n\nA **rendered** document.\n')
    await write(
      'page.html',
      '<script>document.documentElement.dataset.scriptRan="true";fetch("/__workspace_html_script_ran")</script><h1>Safe HTML</h1>',
    )
    await write('pixel.png', PNG, true)
    await write(
      'vector.svg',
      '<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="green"/></svg>',
    )
    await write('retry.md', '# Recovered\n')
    const longName = `long-filename-${'readable-name-'.repeat(12)}.txt`
    await write(longName, 'A file with a long name.\n')

    await page.goto('/sessions?tab=workspaces')
    await page
      .getByRole('row')
      .filter({ hasText: 'File preview fixture' })
      .getByRole('button', { name: 'Browse files', exact: true })
      .click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText('docs', { exact: true }).click()
    expect(new URL(page.url()).searchParams.get('path')).toBe('docs')
    await dialog.getByText('README.md', { exact: true }).click()
    await expect(
      dialog.getByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeVisible()
    expect(new URL(page.url()).searchParams.get('file')).toBe('docs/README.md')
    await page.reload()
    await expect(
      dialog.getByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeVisible()
    await dialog.getByRole('button', { name: 'Source', exact: true }).click()
    await expect(dialog.locator('.cm-content')).toContainText(
      'A **rendered** document.',
    )
    await dialog.getByRole('button', { name: 'Rendered', exact: true }).click()
    await expect(
      dialog.getByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeVisible()
    await page.goBack()
    await expect(
      dialog.getByText('Select a file to view or edit.'),
    ).toBeVisible()
    expect(new URL(page.url()).searchParams.has('file')).toBe(false)
    await page.goForward()
    await expect(
      dialog.getByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeVisible()

    for (const theme of ['light', 'dark']) {
      await page.evaluate(
        (value) =>
          new Promise<void>((resolve) => {
            document.documentElement.setAttribute('data-theme', value)
            document.documentElement.classList.toggle('dark', value === 'dark')
            requestAnimationFrame(() => requestAnimationFrame(() => resolve()))
          }),
        theme,
      )
      await page.waitForFunction(
        () =>
          document.getAnimations().every((animation) => {
            const target = (animation.effect as KeyframeEffect | null)?.target
            return (
              animation.playState !== 'running' ||
              animation.effect?.getComputedTiming().iterations === Infinity ||
              !(target instanceof Element) ||
              !target.closest('[role="dialog"]')
            )
          }),
        undefined,
        { timeout: 10_000 },
      )
      for (const width of [1440, 390]) {
        await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
        const overflow = await dialog.evaluate((element) => ({
          client: element.clientWidth,
          scroll: element.scrollWidth,
          viewport: window.innerWidth,
          offenders: Array.from(element.querySelectorAll<HTMLElement>('*'))
            .filter((child) => child.scrollWidth > child.clientWidth)
            .slice(0, 8)
            .map((child) => ({
              tag: child.tagName,
              className: child.className,
              client: child.clientWidth,
              scroll: child.scrollWidth,
            })),
        }))
        // CSS pixels can round one way for the sheet and another for its content.
        expect(
          overflow.scroll <= overflow.client + 1,
          JSON.stringify(overflow),
        ).toBe(true)
        expect(
          (
            await new AxeBuilder({ page })
              .include('[role="dialog"]')
              .withTags(['wcag2a', 'wcag2aa', 'wcag21aa'])
              .analyze()
          ).violations,
        ).toEqual([])
        await page.screenshot({
          path: testInfo.outputPath(`workspace-files-${theme}-${width}.png`),
          fullPage: true,
        })
      }
    }

    await dialog.getByRole('button', { name: 'root', exact: true }).click()
    await dialog.getByText('page.html', { exact: true }).click()
    const frame = dialog.getByTitle('HTML preview: page.html')
    await expect(frame).toHaveAttribute('sandbox', '')
    await expect(
      page
        .frameLocator('iframe[title="HTML preview: page.html"]')
        .getByRole('heading', {
          name: 'Safe HTML',
        }),
    ).toBeVisible()
    await expect(
      page
        .frameLocator('iframe[title="HTML preview: page.html"]')
        .locator('html'),
    ).not.toHaveAttribute('data-script-ran', 'true')
    expect(scriptRequests).toEqual([])

    await dialog.getByRole('button', { name: 'root', exact: true }).click()
    for (const name of ['pixel.png', 'vector.svg']) {
      await dialog.getByText(name, { exact: true }).click()
      const image = dialog.getByRole('img', { name, exact: true })
      await expect(image).toBeVisible()
      await expect
        .poll(() =>
          image.evaluate((element: HTMLImageElement) => element.naturalWidth),
        )
        .toBeGreaterThan(0)
      await dialog.getByRole('button', { name: 'root', exact: true }).click()
    }

    const removed = await page.request.delete(`${base}/files`, {
      headers,
      params: { path: 'retry.md' },
    })
    expect(removed.ok()).toBe(true)
    await dialog.getByText('retry.md', { exact: true }).click()
    await expect(dialog.getByRole('alert')).toBeVisible()
    await write('retry.md', '# Recovered\n')
    await dialog.getByRole('button', { name: 'Retry', exact: true }).click()
    await expect(
      dialog.getByRole('heading', { name: 'Recovered', level: 2 }),
    ).toBeVisible()
    await page.setViewportSize({ width: 1440, height: 900 })
    await dialog.getByRole('button', { name: 'root', exact: true }).click()
    await dialog.getByRole('button', { name: 'New file', exact: true }).click()
    const create = page.getByRole('dialog', { name: 'New file', exact: true })
    await create.getByLabel('File name (relative path)').fill('created.txt')
    await create.getByRole('button', { name: 'Create', exact: true }).click()
    await dialog.getByText('created.txt', { exact: true }).click()
    await dialog.getByRole('button', { name: 'Edit', exact: true }).click()
    await dialog.locator('.cm-content').fill('Saved from the console.')
    await dialog.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(
      dialog.getByRole('button', { name: 'Edit', exact: true }),
    ).toBeVisible()
    // The dialog's viewer pane is narrower than 44rem, so Download lives under More actions.
    await expect(
      dialog.getByRole('button', { name: 'Download', exact: true }),
    ).toBeHidden()
    const narrowDownloadEvent = page.waitForEvent('download')
    await dialog
      .getByRole('button', { name: 'More actions', exact: true })
      .click()
    await page.getByRole('menuitem', { name: 'Download', exact: true }).click()
    const narrowDownload = await narrowDownloadEvent
    expect(readFileSync((await narrowDownload.path())!, 'utf8')).toBe(
      'Saved from the console.',
    )
    await dialog.getByTestId('upload-input').setInputFiles({
      name: 'uploaded.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('Uploaded from the console.'),
    })
    await expect(
      dialog.getByText('uploaded.txt', { exact: true }),
    ).toBeVisible()
    await page.setViewportSize({ width: 1920, height: 1080 })
    await page.goto(
      `/workspace?workspace=${encodeURIComponent(ref)}&file=created.txt`,
    )
    await expect(
      page.getByRole('heading', { name: 'Workspace', exact: true }),
    ).toBeVisible()
    await expect(
      page.getByRole('treeitem', { name: 'created.txt', exact: true }),
    ).toBeVisible()
    // On a wide viewer (>= 44rem), Download is shown as a toolbar button and More actions is hidden.
    await expect(
      page.getByRole('button', { name: 'More actions', exact: true }),
    ).toBeHidden()
    const wideDownloadButton = page.getByRole('button', {
      name: 'Download',
      exact: true,
    })
    await expect(wideDownloadButton).toBeVisible()
    const wideDownloadEvent = page.waitForEvent('download')
    await wideDownloadButton.click()
    const wideDownload = await wideDownloadEvent
    expect(readFileSync((await wideDownload.path())!, 'utf8')).toBe(
      'Saved from the console.',
    )
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.keyboard.press('Control+Alt+p')
    await page.getByRole('combobox', { name: 'Go to file' }).fill('README')
    await expect(
      page.getByRole('option').filter({ hasText: 'README.md' }),
    ).toBeVisible()
    await page.getByRole('combobox', { name: 'Go to file' }).press('Enter')
    await expect(
      page.getByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeVisible()
    await page.keyboard.press('Control+Shift+f')
    await page
      .getByRole('combobox', { name: 'Search in files' })
      .fill('rendered')
    await expect(
      page.getByRole('option').filter({ hasText: 'rendered' }),
    ).toBeVisible()
    await page.getByRole('combobox', { name: 'Search in files' }).press('Enter')
    await expect(page.locator('.cm-content')).toContainText(
      'A **rendered** document.',
    )
    expect(new URL(page.url()).searchParams.get('line')).toBe('3')
    await page.keyboard.press('Control+Alt+p')
    await page
      .getByRole('combobox', { name: 'Go to file' })
      .fill('no-such-file-unique')
    await expect(page.getByText(/Nothing matched/)).toBeVisible()
    const searchRoute = '**/files/search?**'
    await page.route(searchRoute, (route) =>
      route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'temporarily_unavailable' }),
      }),
    )
    await page
      .getByRole('combobox', { name: 'Go to file' })
      .fill('retry-search')
    await expect(page.getByRole('dialog').getByRole('alert')).toBeVisible()
    await page.unroute(searchRoute)
    await page
      .getByRole('dialog')
      .getByRole('button', { name: 'Retry', exact: true })
      .click()
    await expect(page.getByRole('dialog').getByRole('alert')).toHaveCount(0)
    await page.keyboard.press('Escape')
    const empty = await page.request.post(`${base}/files/dir`, {
      headers,
      params: { path: 'empty' },
    })
    expect(empty.ok()).toBe(true)
    await page.goto(
      `/workspace?workspace=${encodeURIComponent(ref)}&path=empty`,
    )
    await expect(
      page.getByText('This folder is empty.', { exact: true }),
    ).toBeVisible()

    // /workspace shows a file whose one line is 400 characters, under a
    // long path, and neither the page nor the file view scrolls sideways; Add folder is the
    // page's one primary.
    let deep = ''
    for (let level = 1; level <= 6; level++) {
      deep = `${deep}nested-folder-level-${level}/`
      const made = await page.request.post(`${base}/files/dir`, {
        headers,
        params: { path: deep.slice(0, -1) },
      })
      expect(made.ok(), `create ${deep}: HTTP ${made.status()}`).toBe(true)
    }
    const longFile = `${deep}long-line.txt`
    await write(longFile, `${'word '.repeat(40)}${'x'.repeat(200)}\n`)
    // Below `sm` the header's actions wait behind its More button: count them wide.
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto(
      `/workspace?workspace=${encodeURIComponent(ref)}&file=${encodeURIComponent(longFile)}`,
    )
    const content = page.locator('.cm-content')
    await expect(content).toContainText('xxxxxxxxxx')
    await expect(content).toHaveClass(/cm-lineWrapping/)
    const primaries = page.locator(
      'a.bg-accent:visible, button.bg-accent:visible',
    )
    await expect(primaries).toHaveCount(1)
    await expect(primaries).toHaveAccessibleName('Add folder')
    const setTheme = (theme: string) =>
      page.evaluate((value) => {
        document.documentElement.setAttribute('data-theme', value)
        document.documentElement.classList.toggle('dark', value === 'dark')
      }, theme)
    for (const [width, theme] of [
      [1440, 'light'],
      [1440, 'dark'],
      [390, 'light'],
      [390, 'dark'],
    ] as const) {
      await page.setViewportSize({ width, height: width > 400 ? 900 : 844 })
      await setTheme(theme)
      await expect(content).toContainText('xxxxxxxxxx')
      const sizes = await page.evaluate(() => {
        const scroller = document.querySelector<HTMLElement>('.cm-scroller')!
        const editor = document.querySelector<HTMLElement>(
          '[data-slot="code-editor"]',
        )!
        return {
          viewport: window.innerWidth,
          page: document.documentElement.scrollWidth,
          editorRight: editor.getBoundingClientRect().right,
          scroll: scroller.scrollWidth,
          client: scroller.clientWidth,
        }
      })
      const said = `${width} px: ${JSON.stringify(sizes)}`
      expect(sizes.page <= sizes.viewport, said).toBe(true)
      expect(sizes.editorRight <= sizes.viewport, said).toBe(true)
      // CSS pixels can round one way for the scroller and another for its content.
      expect(sizes.scroll <= sizes.client + 1, said).toBe(true)
    }
    await page.keyboard.press('Control+Alt+p')
    await page
      .getByRole('combobox', { name: 'Go to file' })
      .fill('long-filename')
    const longResult = page.getByRole('option').filter({ hasText: longName })
    await expect(longResult).toBeVisible()
    const resultWidth = await longResult.evaluate((element) => ({
      client: element.clientWidth,
      scroll: element.scrollWidth,
    }))
    expect(
      resultWidth.scroll <= resultWidth.client + 1,
      JSON.stringify(resultWidth),
    ).toBe(true)
    await page.keyboard.press('Escape')
  } finally {
    if (ref && headers) {
      const deleted = await page.request.delete(
        `/v1/m/sessions/workspaces/${encodeURIComponent(ref)}`,
        { headers },
      )
      expect
        .soft(deleted.ok(), `cleanup workspace: HTTP ${deleted.status()}`)
        .toBe(true)
    }
    rmSync(folder, { recursive: true, force: true })
  }
})

// Delete and Move act on the entry the file view shows. A symbolic link is the link, never
// the file it leads to, and a name that ends in a space is that name, beside the file whose
// name has none. It runs on the engine the journey above set up, as its administrator.
test('workspace files: Delete and Move act on the entry shown', async ({
  page,
}) => {
  test.skip(!setupToken, 'Run via scripts/web-e2e.sh with a fresh engine')
  test.setTimeout(120_000)
  page.setDefaultTimeout(10_000)
  const folder = mkdtempSync(join(tmpdir(), 'olivares-workspace-entry-'))
  const at = (name: string) => join(folder, name)
  let ref = ''
  let headers: Record<string, string> | undefined
  try {
    writeFileSync(at('2026.log'), 'important-2026-data\n')
    symlinkSync('2026.log', at('latest.log'))
    symlinkSync('2026.log', at('current.log'))
    for (const name of ['a.txt', 'b.txt']) {
      writeFileSync(at(name), `real ${name}\n`)
      writeFileSync(at(`${name} `), `spaced ${name}\n`)
    }

    await page.goto('/login')
    await page.locator('#email').fill('admin@example.com')
    await page.locator('#password').fill(PASSWORD)
    await page.getByRole('button', { name: /^sign in$/i }).click()
    await page.waitForURL((url) => !url.pathname.startsWith('/login'))
    const token = await sessionToken(page)
    const who = await page.request.get('/v1/auth/whoami', {
      headers: { Authorization: `Bearer ${token}` },
    })
    expect(who.ok()).toBe(true)
    const tenant = (await who.json()).grants[0].tenant as string
    headers = { Authorization: `Bearer ${token}`, 'X-Olivares-Tenant': tenant }
    const registered = await page.request.post('/v1/m/sessions/workspaces', {
      headers,
      data: {
        name: 'Entry actions fixture',
        root_path: folder,
        mount_mode: 'rw',
        dlp_mode: 'off',
      },
    })
    expect(registered.ok()).toBe(true)
    ref = (await registered.json()).workspace_ref as string

    await page.setViewportSize({ width: 1440, height: 900 })
    const openEntry = async (name: string, shows: string) => {
      await page.goto(
        `/workspace?workspace=${encodeURIComponent(ref)}&file=${encodeURIComponent(name)}`,
      )
      await expect(page.locator('.cm-content')).toContainText(shows)
    }
    const gone = (name: string) =>
      expect
        .poll(() => lstatSync(at(name), { throwIfNoEntry: false }))
        .toBeUndefined()
    // The file view shows Move and Delete in its toolbar where it has room for them, and
    // under More actions where it has not: the step takes the one this width gives.
    const act = async (name: string) => {
      const inToolbar = page.getByRole('button', { name, exact: true })
      const more = page.getByRole('button', {
        name: 'More actions',
        exact: true,
      })
      await expect(inToolbar.or(more)).toBeVisible()
      if (await more.isVisible()) {
        await more.click()
        await page.getByRole('menuitem', { name, exact: true }).click()
      } else {
        await inToolbar.click()
      }
    }
    const deleteEntry = async (name: string, shows: string) => {
      await openEntry(name, shows)
      await act('Delete')
      await page
        .getByRole('dialog')
        .getByRole('button', { name: 'Delete', exact: true })
        .click()
      await gone(name)
    }
    const moveEntry = async (name: string, shows: string, to: string) => {
      await openEntry(name, shows)
      await act('Move / rename')
      const dialog = page.getByRole('dialog')
      await dialog.getByRole('textbox').fill(to)
      await dialog.getByRole('button', { name: /Move/ }).click()
      await gone(name)
    }

    await deleteEntry('latest.log', 'important-2026-data')
    expect(readFileSync(at('2026.log'), 'utf8')).toBe('important-2026-data\n')
    await moveEntry('current.log', 'important-2026-data', 'renamed.log')
    expect(lstatSync(at('renamed.log')).isSymbolicLink()).toBe(true)
    expect(readlinkSync(at('renamed.log'))).toBe('2026.log')
    expect(lstatSync(at('2026.log')).isFile()).toBe(true)
    expect(readFileSync(at('2026.log'), 'utf8')).toBe('important-2026-data\n')

    await deleteEntry('a.txt ', 'spaced a.txt')
    expect(readFileSync(at('a.txt'), 'utf8')).toBe('real a.txt\n')
    await moveEntry('b.txt ', 'spaced b.txt', 'b-moved.txt')
    expect(readFileSync(at('b-moved.txt'), 'utf8')).toBe('spaced b.txt\n')
    expect(readFileSync(at('b.txt'), 'utf8')).toBe('real b.txt\n')
    expect(existsSync(at('b.txt '))).toBe(false)
  } finally {
    if (ref && headers) {
      const deleted = await page.request.delete(
        `/v1/m/sessions/workspaces/${encodeURIComponent(ref)}`,
        { headers },
      )
      expect
        .soft(deleted.ok(), `cleanup workspace: HTTP ${deleted.status()}`)
        .toBe(true)
    }
    rmSync(folder, { recursive: true, force: true })
  }
})
