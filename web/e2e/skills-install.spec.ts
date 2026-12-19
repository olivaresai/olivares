// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { execFile } from 'node:child_process'
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { promisify } from 'node:util'
import { expect, test } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { sessionToken } from './live-session'

// The «From Git» leg fetches from a Git source the run serves over HTTPS inside its own network
// namespace, through the product's real importer and its real egress check. That source is on an
// ordinary public address, not a reserved one, because the importer refuses reserved addresses
// (loopback, private, the documentation ranges) by design; the namespace has no route out.
const gitSource = process.env.E2E_SKILLS_GIT_URL ?? ''
const gitCommit = process.env.E2E_SKILLS_GIT_COMMIT ?? ''

process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1'
test.describe.configure({ retries: 0 })
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

test('fresh skills catalog installs a builtin and assigns its immutable revision', async ({
  page,
}, testInfo) => {
  test.setTimeout(180_000)
  const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
  test.skip(!setupToken, 'Requires a fresh engine via scripts/web-e2e.sh')
  test.skip(
    !gitSource || !gitCommit,
    'Requires a local Git source: E2E_SKILLS_GIT_URL and E2E_SKILLS_GIT_COMMIT',
  )
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('skills@example.test')
  await page.locator('#setup-password').fill('skills-fixture-password-1515')
  await page.getByRole('button', { name: /create administrator/i }).click()
  await page.waitForURL('**/sessions')

  // Engineer modules `capabilities` and `skills` start off on a fresh instance (A1-007).
  const requiredModules = ['capabilities', 'skills']
  await page
    .getByRole('navigation', { name: 'Main navigation', exact: true })
    .getByRole('link', { name: 'Settings', exact: true })
    .click()
  await page
    .getByRole('navigation', { name: 'Settings sections' })
    .getByRole('button', { name: 'Modules', exact: true })
    .click()
  const settings = page.locator('[data-slot="modules-settings"]')
  await expect(settings).toBeVisible()
  let toggled = false
  for (const name of requiredModules) {
    const toggle = settings
      .locator(`[data-module="${name}"]`)
      .getByRole('switch')
    await expect(toggle).toBeVisible()
    if ((await toggle.getAttribute('aria-checked')) !== 'true') {
      await toggle.check()
      toggled = true
    }
  }
  if (toggled) {
    const allRunning = (modules: { name: string; running: boolean }[]) =>
      requiredModules.every((name) =>
        modules.some((m) => m.name === name && m.running),
      )
    const updated = page.waitForResponse(
      (r) =>
        new URL(r.url()).pathname === '/v1/console/modules' &&
        r.request().method() === 'PUT',
    )
    await settings.getByRole('button', { name: /^Apply \d+ changes?$/ }).click()
    const putResponse = await updated
    expect(putResponse.status()).toBe(200)
    const putState = (await putResponse.json()) as {
      restarting?: boolean
      modules: { name: string; running: boolean }[]
    }
    if (putState.restarting) {
      await page.waitForResponse(
        async (r) => {
          if (
            new URL(r.url()).pathname !== '/v1/console/modules' ||
            r.request().method() !== 'GET' ||
            r.status() !== 200
          )
            return false
          const state = (await r.json()) as {
            modules: { name: string; running: boolean }[]
          }
          return allRunning(state.modules)
        },
        { timeout: 120_000 },
      )
    } else {
      expect(allRunning(putState.modules)).toBe(true)
    }
  }

  const workspaces = page.waitForResponse(
    (r) => new URL(r.url()).pathname === '/v1/workspaces' && r.ok(),
  )
  await page.goto('/capabilities?tab=skills')
  const workspace = (await (await workspaces).json()).items[0]
  expect(workspace.id).toBeTruthy()
  await expect(
    page.getByRole('button', { name: 'Install ecc-security', exact: true }),
  ).toBeVisible()
  await expect(page.getByLabel('Workspace', { exact: true })).toHaveValue(
    workspace.id,
  )
  const published = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === '/v1/m/skills/packs' &&
      r.request().method() === 'POST',
  )
  const pinned = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === '/v1/m/skills/assignments' &&
      r.request().method() === 'POST',
  )
  await page
    .getByRole('button', { name: 'Install ecc-security', exact: true })
    .click()
  const publishedResponse = await published
  expect(publishedResponse.status()).toBe(201)
  const installed = await publishedResponse.json()
  const assignmentResponse = await pinned
  expect(assignmentResponse.status()).toBe(201)
  const assignment = await assignmentResponse.json()
  expect(installed.revision.source.kind).toBe('builtin')
  expect(installed.revision.source.source_digest).toMatch(/^[0-9a-f]{64}$/)
  expect(assignment.assignment.pack_revision_id).toBe(installed.revision.id)
  expect(assignment.assignment.target_id).toBe(workspace.id)
  await expect(
    page
      .getByRole('status')
      .filter({ hasText: 'Skill pack installed and assigned' }),
  ).toBeVisible()
  await expect(
    page.getByRole('gridcell', { name: 'ecc-security', exact: true }).first(),
  ).toBeVisible()
  // The run's own source, pinned by its commit. No code runs.
  await page.getByText('From Git', { exact: true }).focus()
  await page.keyboard.press('Enter')
  await page.getByLabel(/^Git URL/).fill(gitSource)
  await page.getByLabel('Git ref', { exact: true }).fill(gitCommit)
  await page
    .getByLabel('Subdirectory', { exact: true })
    .fill('skills/security-review')
  await page.getByLabel('Pack name', { exact: true }).fill('review-console')
  const gitPublished = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === '/v1/m/skills/packs' &&
      r.request().method() === 'POST',
  )
  const gitPinned = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === '/v1/m/skills/assignments' &&
      r.request().method() === 'POST',
  )
  await page
    .getByRole('button', { name: 'Install from Git', exact: true })
    .click()
  const gitResponse = await gitPublished
  const gitInstalled = await gitResponse.json()
  expect(
    gitResponse.status(),
    JSON.stringify(gitInstalled.error ?? gitInstalled.message),
  ).toBe(201)
  const gitAssignmentResponse = await gitPinned
  expect(gitAssignmentResponse.status()).toBe(201)
  const gitAssignment = await gitAssignmentResponse.json()
  expect(gitAssignment.assignment.pack_revision_id).toBe(
    gitInstalled.revision.id,
  )
  expect(gitAssignment.assignment.target_id).toBe(workspace.id)
  expect(gitInstalled.revision.source.resolved_commit).toBe(gitCommit)
  expect(gitInstalled.revision.source.source_digest).toMatch(/^[0-9a-f]{64}$/)
  await expect(
    page.getByRole('gridcell', { name: 'review-console', exact: true }),
  ).toBeVisible()

  // The catalog searches inside both imported packs, rather than only pack names.
  const member = gitInstalled.revision.members[0]
  const search = page.getByPlaceholder('Search names and descriptions')
  await search.fill(member.description.slice(0, 24))
  const gitRow = page.getByRole('row').filter({ hasText: 'review-console' })
  await expect(gitRow).toContainText(member.name)
  await expect(gitRow).toContainText('Department:')
  await gitRow.getByText(member.name, { exact: true }).click()
  await expect(page).toHaveURL(
    new RegExp(`skill=${encodeURIComponent(member.name)}`),
  )
  await expect(page.getByRole('dialog')).toContainText(member.description)
  await page.reload()
  await expect(page.getByRole('dialog')).toContainText(member.name)
  await page.goBack()
  await expect(page.getByRole('dialog')).toHaveCount(0)

  // The pack is enabled for one provider profile from its sheet: the sessions
  // on that profile get its skills, and the profile's selection lists them. The
  // profile's homes stay in the test's output folder, cleared before each run.
  {
    const profileRoot = testInfo.outputPath('skills-profile')
    const tenant = publishedResponse.request().headers()['x-olivares-tenant']
    expect(tenant).toBeTruthy()
    const authority = {
      Authorization: `Bearer ${await sessionToken(page)}`,
      'X-Olivares-Tenant': tenant,
    }
    await mkdir(join(profileRoot, 'config'), { recursive: true })
    await mkdir(join(profileRoot, 'home'), { recursive: true })
    const profileResponse = await page.request.post(
      '/v1/m/sessions/provider-profiles',
      {
        headers: authority,
        data: {
          driver: 'claude',
          config_home: join(profileRoot, 'config'),
          user_home: join(profileRoot, 'home'),
          display_name: 'Skills profile',
        },
      },
    )
    expect(profileResponse.status(), await profileResponse.text()).toBe(201)
    const profile = await profileResponse.json()
    await page.goto(
      `/capabilities?tab=skills&pack=${encodeURIComponent(gitInstalled.pack.id)}`,
    )
    const sheet = page.getByRole('dialog')
    await sheet.getByLabel('Assign to', { exact: true }).selectOption('profile')
    await sheet
      .getByLabel('Target', { exact: true })
      .selectOption(profile.profile_ref)
    const profilePinned = page.waitForResponse(
      (r) =>
        new URL(r.url()).pathname === '/v1/m/skills/assignments' &&
        r.request().method() === 'POST',
    )
    await sheet.getByRole('button', { name: 'Assign', exact: true }).click()
    const profilePinResponse = await profilePinned
    expect(profilePinResponse.status()).toBe(201)
    const profilePin = await profilePinResponse.json()
    expect(profilePin.assignment.target_kind).toBe('profile')
    expect(profilePin.assignment.target_id).toBe(profile.profile_ref)
    expect(profilePin.assignment.pack_revision_id).toBe(
      gitInstalled.revision.id,
    )
    await expect(
      sheet.getByRole('listitem').filter({ hasText: 'Skills profile' }),
    ).toContainText('Profile')
    const selection = await page.request.get(
      `/v1/m/skills/selection?target_kind=profile&target_id=${encodeURIComponent(profile.profile_ref)}`,
      { headers: authority },
    )
    expect(selection.status()).toBe(200)
    expect(
      (await selection.json()).members.map((m: { name: string }) => m.name),
    ).toContain(member.name)
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }

  const binary = process.env.OLIVARES_E2E_BINARY
  if (binary) {
    const credentialDir = await mkdtemp(join(tmpdir(), 'skills-cli-'))
    try {
      const tokenFile = join(credentialDir, 'token')
      await writeFile(tokenFile, await sessionToken(page), { mode: 0o600 })
      const tenant = publishedResponse.request().headers()['x-olivares-tenant']
      expect(tenant).toBeTruthy()
      const run = async (args: string[]) => {
        const { stdout } = await promisify(execFile)(
          binary,
          [
            'skills',
            ...args,
            '--server',
            process.env.PLAYWRIGHT_BASE_URL!,
            '--tenant',
            tenant,
            '--token-file',
            tokenFile,
            '-o',
            'json',
          ],
          {
            timeout: 90_000,
            env: {
              ...process.env,
              OLIVARES_CLI_CONFIG: join(credentialDir, 'client.yaml'),
            },
          },
        )
        return JSON.parse(stdout)
      }
      const catalog = await run(['ls', '--builtin'])
      expect(
        catalog.items.some(
          (item: { id: string }) => item.id === 'ecc-security',
        ),
      ).toBe(true)
      const cliBuiltin = await run([
        'install',
        '--builtin',
        'ecc-security',
        '--name',
        'security-cli',
        '--idempotency-key',
        'skills-e2e-builtin',
      ])
      expect(cliBuiltin.revision.source.source_digest).toBe(
        installed.revision.source.source_digest,
      )
      const cliPin = await run([
        'assign',
        cliBuiltin.pack.id,
        '--revision',
        cliBuiltin.revision.id,
        '--workspace',
        workspace.id,
      ])
      expect(cliPin.assignment.pack_revision_id).toBe(cliBuiltin.revision.id)
      const cliGit = await run([
        'install',
        '--git',
        gitSource,
        '--ref',
        gitCommit,
        '--subdir',
        'skills/security-review',
        '--name',
        'review-cli',
        '--idempotency-key',
        'skills-e2e-git',
      ])
      expect(cliGit.revision.source.resolved_commit).toBe(gitCommit)
      // Raw Git pack encoding can vary; the validated file manifest is canonical.
      expect(cliGit.revision.source.source_digest).toMatch(/^[0-9a-f]{64}$/)
      expect(cliGit.revision.manifest_digest).toBe(
        gitInstalled.revision.manifest_digest,
      )
      await expect(
        run([
          'install',
          '--git',
          gitSource,
          '--ref',
          gitCommit,
          '--subdir',
          'skills/security-review',
          '--name',
          'review-digest-refused',
          '--expected-digest',
          '0'.repeat(64),
          '--idempotency-key',
          'skills-e2e-git-digest-refused',
        ]),
      ).rejects.toMatchObject({
        code: 1,
        stderr: expect.stringContaining('"code":"source_changed"'),
      })
      const cliGitPin = await run([
        'assign',
        cliGit.pack.id,
        '--revision',
        cliGit.revision.id,
        '--workspace',
        workspace.id,
      ])
      expect(cliGitPin.assignment.pack_revision_id).toBe(cliGit.revision.id)
      expect(cliGitPin.assignment.target_id).toBe(workspace.id)
      const detail = await run(['get', cliBuiltin.pack.id])
      expect(detail.revisions[0].id).toBe(cliBuiltin.revision.id)
    } finally {
      await rm(credentialDir, { recursive: true, force: true })
    }
  }
  for (const theme of ['light', 'dark']) {
    await page.setViewportSize({ width: 1280, height: 900 })
    // The theme is chosen in the account menu.
    await page.getByRole('button', { name: /, Account$/ }).click()
    await page
      .getByRole('menuitemradio', { name: new RegExp(`^${theme}$`, 'i') })
      .click()
    await page.goto('/capabilities?tab=skills')
    await expect(
      page.getByRole('gridcell', { name: 'review-console', exact: true }),
    ).toBeVisible()
    await page.getByText('Built-in packs', { exact: true }).click()
    const accessibility = await new AxeBuilder({ page })
      .include('[role="tabpanel"]')
      .analyze()
    expect(accessibility.violations).toEqual([])
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 900 })
      await page
        .getByRole('grid', { name: 'Skills, agents, commands and rules' })
        .scrollIntoViewIfNeeded()
      await page.screenshot({
        path: testInfo.outputPath(`skills-${theme}-${width}.png`),
        fullPage: true,
      })
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true)
      const catalogRow = page
        .getByRole('row')
        .filter({ hasText: 'review-console' })
      await catalogRow.getByText(member.name, { exact: true }).click()
      await expect(page.getByRole('dialog')).toContainText(member.description)
      const sheetAxe = await new AxeBuilder({ page })
        .include('[role="dialog"]')
        .analyze()
      expect(sheetAxe.violations).toEqual([])
      await page.screenshot({
        path: testInfo.outputPath(`skill-detail-${theme}-${width}.png`),
        fullPage: true,
      })
      await page.keyboard.press('Escape')
    }
  }
})
