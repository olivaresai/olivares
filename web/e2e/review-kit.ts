// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The review capture kit: what a screen of console-review-captures.spec.ts is made of, shared so a
// file other than the spec can declare screens. The 0.7 review set (C01-C26) stays in the spec; the
// 0.10 wave A screens live in e2e/wave-a/, one file per issue. Not a spec: Playwright runs none of it.
import { expect, type Locator, type Page } from '@playwright/test'
import { openWorkingFold } from './open-working-fold'

/** The engines scripts/docs-captures.sh boots; `estate` is the seeded Larkspur estate (PLAYWRIGHT_BASE_URL). */
export const ENGINES = {
  estate: '',
  fresh: process.env.FRESH_BASE_URL ?? '',
  ready: process.env.READY_BASE_URL ?? '',
  idle: process.env.IDLE_BASE_URL ?? '',
  setup: process.env.SETUP_BASE_URL ?? '',
}
export type Engine = keyof typeof ENGINES

/**
 * The sizes a screen is taken at, one letter each. L, D and M are the 0.7 review set's; W, X, M and N
 * are wave A's: 1440x900 and 390x844, each light and dark.
 */
export const SIZES = {
  L: { width: 1280, height: 800, theme: 'light' },
  D: { width: 1280, height: 800, theme: 'dark' },
  M: { width: 390, height: 844, theme: 'light' },
  W: { width: 1440, height: 900, theme: 'light' },
  X: { width: 1440, height: 900, theme: 'dark' },
  N: { width: 390, height: 844, theme: 'dark' },
} as const
export type Size = keyof typeof SIZES

/**
 * What every review picture pins whatever the capture host's own are: Settings writes the time zone it
 * reads, and dates and numbers follow the locale.
 */
export const REVIEW_CONTEXT = { timezoneId: 'UTC', locale: 'en-US' } as const

/** Below 761 px the console is the phone layout: the sidebar is a drawer behind the phone bar's More. */
export const isPhone = (size: Size) => SIZES[size].width < 761

/**
 * One review screen. `shot(part)` takes a picture of the window; a screen with two states takes two
 * parts. `shot(part, target)` takes the picture of that element only.
 */
export type Ctx = {
  page: Page
  size: Size
  go: (engine: Engine, path: string) => Promise<void>
  shot: (part?: string, target?: Locator) => Promise<void>
}
export type Screen = {
  id: string
  sizes: string
  slug: string
  engines: Engine[]
  run: (c: Ctx) => Promise<void>
  /** The Playwright tag in the test title; `@review` when absent (the 0.7 set). */
  tag?: string
}

/**
 * The status bar's own background reads, settled: the engine's state, the tools' 5-hour and weekly use, the
 * stops line and Stop all. They arrive after the page's heading, so a picture taken at the heading shows a
 * bar that differs from one screen to the next. The two usage groups are the estate's (Claude Code and
 * Codex report limits); they are drawn at desktop widths and present but hidden below 761 px, where the
 * phone shows the state, the stops line and Stop all. Call it before every picture of an estate screen.
 */
export async function settled(c: Ctx) {
  const bar = c.page.locator('[data-slot="status-bar"]')
  await expect(bar.locator('[data-engine-state="ready"]')).toBeVisible({
    timeout: 30_000,
  })
  await expect(bar.locator('[role="group"]')).toHaveCount(2, {
    timeout: 30_000,
  })
  if (!isPhone(c.size))
    await expect(bar.locator('[role="group"]').first()).toBeVisible()
  await expect(
    bar.getByRole('status').filter({ hasText: /stopped/ }),
  ).toBeVisible({ timeout: 30_000 })
  await expect(bar.getByRole('button', { name: 'Stop all' })).toBeVisible({
    timeout: 30_000,
  })
}

export const heading = (page: Page, name: string | RegExp) =>
  page.getByRole('heading', { name, level: 1 }).first()

/** At 390 px the sidebar is a drawer behind the phone bar's More. */
export async function openNavigation(c: Ctx) {
  if (isPhone(c.size)) {
    await c.page
      .locator('[data-slot="phone-navigation"]')
      .getByRole('button', { name: 'More', exact: true })
      .click()
    return c.page.locator('[data-slot="navigation-drawer"]')
  }
  return c.page.locator('[data-slot="sidebar"]')
}

/** The new-session start, with the estate's sessions listed beside it. */
export async function openStart(c: Ctx) {
  await c.go('estate', '/sessions')
  const start = c.page.getByTestId('work-start')
  if (!(await start.isVisible())) {
    await c.page
      .getByRole('button', { name: 'New session', exact: true })
      .filter({ visible: true })
      .first()
      .click()
  }
  await start.waitFor({ timeout: 30_000 })
  return start
}

export async function openSession(c: Ctx, name: string) {
  await c.go('estate', '/sessions')
  await openWorkingFold(c.page)
  const row = c.page.getByTestId('rail-row').filter({ hasText: name }).first()
  const address = await row.getAttribute('data-address', { timeout: 30_000 })
  expect(address, `the rail row of "${name}" carries its address`).toBeTruthy()
  await c.go('estate', `/sessions?session=${address}`)
  await c.page.getByTestId('session-narrative').waitFor({ timeout: 30_000 })
  return address
}

export async function openPage(c: Ctx, path: string, name: string | RegExp) {
  await c.go('estate', path)
  await heading(c.page, name).waitFor({ timeout: 30_000 })
}
