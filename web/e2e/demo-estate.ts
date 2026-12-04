// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ONE ESTATE scripts/web-e2e-demo.sh BOOTS IS SHARED BY EVERY SPEC IT RUNS, AND THE DEMO
// OPERATOR'S INTERFACE STATE LIVES ON THE ENGINE (`/v1/m/consoleviews/ui-state`: the language,
// the theme and density, the folded navigation, the pane widths). A fresh browser context
// clears cookies and localStorage, not that: a spec that chose Spanish in Settings left every
// later spec, in any file, reading the console in Spanish, compact and dark (measured on the
// Business tree: the navigation read in Spanish where the specs expected English).
//
// So every test of the demo run starts from the state the operator had when the script
// booted the engine. The script writes that state to E2E_DEMO_UI_STATE before Playwright
// starts; this fixture puts it back before each test, reads it again and refuses to run the
// test when the engine kept something else. Outside the demo run (no E2E_DEMO_UI_STATE) it
// does nothing.
import { readFileSync } from 'node:fs'
import {
  expect,
  request as apiRequest,
  test as base,
  type APIRequestContext,
} from '@playwright/test'

export { expect }
export type { Browser, Locator, Page } from '@playwright/test'

const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'

interface QuietHours {
  enabled: boolean
  start: string
  end: string
  time_zone: string
  days: number[]
}

/** The interface state as the engine answers it; `stored` and `updated_at` are not state. */
export interface UiState {
  preferences?: Record<string, string>
  sidebar?: string
  show_edition_badge?: boolean
  pane_widths?: Record<string, number>
  quiet_hours?: QuietHours
}

const baselinePath = process.env.E2E_DEMO_UI_STATE ?? ''
const tenant = process.env.DEMO_TENANT ?? ''

function comparable(state: UiState) {
  return {
    preferences: state.preferences ?? {},
    // A person with no row reads the engine's default, the full navigation.
    sidebar: state.sidebar || 'full',
    show_edition_badge: state.show_edition_badge ?? true,
    pane_widths: state.pane_widths ?? {},
    quiet_hours: state.quiet_hours ?? null,
  }
}

/**
 * The PUT that turns `now` back into `baseline`. The engine merges: a preference set to null
 * and a pane set to 0 are removed, a named field replaces its value, an absent one is kept.
 * Quiet hours cannot be removed once kept, so a test that sets them where the baseline has
 * none leaves a state this refuses to call clean (see `restoreDemoEstate`).
 */
export function restorePatch(baseline: UiState, now: UiState): UiState | null {
  const want = comparable(baseline)
  const have = comparable(now)
  const patch: UiState & {
    preferences: Record<string, string | null>
    pane_widths: Record<string, number>
  } = { preferences: {}, pane_widths: {} }
  for (const key of new Set([
    ...Object.keys(want.preferences),
    ...Object.keys(have.preferences),
  ])) {
    if (want.preferences[key] !== have.preferences[key])
      patch.preferences[key] = want.preferences[key] ?? null
  }
  for (const id of new Set([
    ...Object.keys(want.pane_widths),
    ...Object.keys(have.pane_widths),
  ])) {
    if (want.pane_widths[id] !== have.pane_widths[id])
      patch.pane_widths[id] = want.pane_widths[id] ?? 0
  }
  if (want.sidebar !== have.sidebar) patch.sidebar = want.sidebar
  if (want.show_edition_badge !== have.show_edition_badge)
    patch.show_edition_badge = want.show_edition_badge
  if (
    want.quiet_hours &&
    JSON.stringify(want.quiet_hours) !== JSON.stringify(have.quiet_hours)
  )
    patch.quiet_hours = want.quiet_hours
  const out: Record<string, unknown> = { ...patch }
  if (!Object.keys(patch.preferences).length) delete out.preferences
  if (!Object.keys(patch.pane_widths).length) delete out.pane_widths
  return Object.keys(out).length ? (out as UiState) : null
}

let token = ''

async function operatorToken(api: APIRequestContext, fresh: boolean) {
  if (token && !fresh) return token
  const login = await api.post('/v1/auth/login', {
    data: { email: EMAIL, password: PASSWORD },
  })
  expect(
    login.status(),
    `the demo operator must sign in to reset the estate: ${await login.text()}`,
  ).toBe(200)
  token = ((await login.json()) as { token?: string }).token ?? ''
  expect(token, 'the demo sign-in answered no token').not.toBe('')
  return token
}

async function uiState(
  api: APIRequestContext,
  method: 'GET' | 'PUT',
  body?: UiState,
): Promise<UiState> {
  for (const fresh of [false, true]) {
    const response = await api.fetch('/v1/m/consoleviews/ui-state', {
      method,
      headers: {
        Authorization: `Bearer ${await operatorToken(api, fresh)}`,
        'X-Olivares-Tenant': tenant,
      },
      data: body,
    })
    // A spec that signs the operator out everywhere ends this token too: sign in again once.
    if (response.status() === 401 && !fresh) continue
    expect(
      response.status(),
      `${method} the operator's interface state: ${await response.text()}`,
    ).toBe(200)
    return (await response.json()) as UiState
  }
  throw new Error('unreachable')
}

/** Put the demo operator's interface state back to the one the script recorded at boot. */
export async function restoreDemoEstate(baseURL: string): Promise<void> {
  const baseline = JSON.parse(readFileSync(baselinePath, 'utf8')) as UiState
  const api = await apiRequest.newContext({ baseURL, ignoreHTTPSErrors: true })
  try {
    const now = await uiState(api, 'GET')
    const patch = restorePatch(baseline, now)
    if (!patch) return
    await uiState(api, 'PUT', patch)
    expect(
      comparable(await uiState(api, 'GET')),
      'the engine kept an interface state other than the one the demo run began with',
    ).toEqual(comparable(baseline))
  } finally {
    await api.dispose()
  }
}

export const test = base.extend<{ demoEstate: void }>({
  demoEstate: [
    async ({ baseURL }, use) => {
      if (baselinePath && tenant && baseURL) await restoreDemoEstate(baseURL)
      await use()
    },
    { auto: true },
  ],
})
