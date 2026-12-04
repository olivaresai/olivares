// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// No tab of the console ever paints data fetched for a person other than the one
// now signed in, whichever tab the change happened in.
//
// Each "tab" is the production app loaded on its own: `vi.resetModules()` before each import
// gives it its own stores, API client wiring, query client and `Providers` (React and the
// libraries stay shared, as the browser shares nothing else between tabs either). What tabs
// do share is what a browser shares: the session cookie (the engine double), localStorage,
// and a BroadcastChannel (an in-memory one, so a test decides which tab is asleep).
//
// The engine double answers a GET by the cookie, as the engine does for a browser session
// (a GET needs no CSRF token), and a write by the CSRF token. Every answer for person A
// carries the marker `of-A`. A sign-in signs in `nextLogin`; `serial` names a later session
// of the same person.
import { act, cleanup, render, waitFor, within } from '@testing-library/react'
import type { QueryClient } from '@tanstack/react-query'
import { useEffect, useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Whoami } from '@/lib/api/types'

type Person = 'A' | 'B'
const TENANT = 'tenant-shared'

const envelope = (p: Person) => ({
  csrf_token: `csrf-${p}${serial}`,
  session_id: `session-${p}${serial}`,
  expires_at: new Date(Date.now() + 3_600_000).toISOString(),
})
const identity = (p: Person): Whoami => ({
  kind: 'user',
  user_id: `user-${p}`,
  actor: `user-${p}`,
  display_name: `Person of-${p}`,
  superadmin: false,
  grants: [{ tenant: TENANT, role: 'member', permissions: [] }],
})

let cookie: Person | null
let nextLogin: Person
let serial: string

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
const unauthenticated = () =>
  json(401, { error: { code: 'unauthenticated', message: 'no session' } })

function engine(input: RequestInfo | URL, init?: RequestInit) {
  const url = new URL(String(input), 'http://console.test')
  const method = init?.method ?? 'GET'
  const csrf = new Headers(init?.headers).get('X-CSRF-Token')
  // A write must carry the CSRF token of the session the cookie holds.
  const writer =
    cookie && csrf === `csrf-${cookie}${serial}` ? (cookie as Person) : null
  const route = `${method} ${url.pathname}`
  switch (route) {
    case 'GET /v1/server-info':
      return Promise.resolve(json(200, { setup_required: false }))
    case 'GET /v1/auth/browser-session':
      return Promise.resolve(
        cookie ? json(200, envelope(cookie)) : unauthenticated(),
      )
    case 'POST /v1/auth/login':
      cookie = nextLogin
      return Promise.resolve(json(200, envelope(nextLogin)))
    case 'POST /v1/auth/logout':
      if (!writer) return Promise.resolve(unauthenticated())
      cookie = null
      return Promise.resolve(new Response(null, { status: 204 }))
    case 'POST /v1/auth/refresh':
      return Promise.resolve(unauthenticated())
    case 'GET /v1/auth/whoami':
      return Promise.resolve(
        cookie ? json(200, identity(cookie)) : unauthenticated(),
      )
    case 'GET /v1/m/rows':
      return Promise.resolve(
        cookie ? json(200, { items: [`row-of-${cookie}`] }) : unauthenticated(),
      )
    case 'POST /v1/m/rows':
      if (!cookie) return Promise.resolve(unauthenticated())
      return Promise.resolve(
        writer
          ? new Response(null, { status: 204 })
          : json(403, { error: { code: 'csrf_invalid', message: 'csrf' } }),
      )
    default:
      return Promise.resolve(
        json(404, { error: { code: 'not_found', message: route } }),
      )
  }
}

/** The browser's BroadcastChannel, in memory. A tab whose channel is asleep misses what is
 * posted meanwhile, as a page in the back-forward cache or a discarded tab does. */
class MemoryChannel {
  static open = new Set<MemoryChannel>()
  static posted: unknown[] = []
  onmessage: ((e: MessageEvent) => void) | null = null
  asleep = false
  readonly name: string
  constructor(name: string) {
    this.name = name
    MemoryChannel.open.add(this)
  }
  postMessage(data: unknown) {
    MemoryChannel.posted.push(structuredClone(data))
    for (const other of MemoryChannel.open)
      if (other !== this && other.name === this.name && !other.asleep) {
        const copy = structuredClone(data)
        queueMicrotask(() =>
          other.onmessage?.(new MessageEvent('message', { data: copy })),
        )
      }
  }
  close() {
    MemoryChannel.open.delete(this)
  }
}

interface Tab {
  /** Every paint of the rows view: whose console it was, and which rows it showed. */
  painted: { person: string | null; rows: string[] }[]
  container: HTMLElement
  auth: () => {
    status: string
    principal: Whoami | null
    login: (r: { email: string; password: string }) => Promise<unknown>
    logout: () => Promise<void>
  }
  client: () => QueryClient
  session: () => {
    sessionId: string | null
    principalEpoch: number
    ended: () => void
  }
  /** A write from this tab, sent as the console sends one (with this tab's CSRF token). */
  write: () => Promise<unknown>
  /** This tab's channel; null in a browser without BroadcastChannel. */
  channel: MemoryChannel | null
}

type UseAuth = () => { principal: Whoami | null }

/** Opens one tab of the console: the production `Providers` from a module graph of its own,
 * signed in as whoever holds the cookie, and waits until it shows `shows`. `extra` renders
 * beside the shell, inside the routes. */
async function openTab(
  extra?: (useAuth: UseAuth) => ReactNode,
  shows = 'row-of-A',
): Promise<Tab> {
  vi.resetModules()
  const [{ Providers }, { useAuth }, { apiFetch }, { useSessionStore }, rq] =
    await Promise.all([
      import('@/app/providers'),
      import('@/lib/auth/context'),
      import('@/lib/api/client'),
      import('@/stores/session'),
      import('@tanstack/react-query'),
    ])
  const before = new Set(MemoryChannel.open)
  const painted: Tab['painted'] = []
  let auth!: ReturnType<typeof useAuth>
  let client!: QueryClient

  /** A tenant-scoped list, read the way console screens read. */
  function Rows() {
    const { principal, activeTenant } = useAuth()
    const rows = rq.useQuery({
      queryKey: ['rows', activeTenant],
      queryFn: ({ signal }) =>
        apiFetch<{ items: string[] }>('/v1/m/rows', { signal }),
      enabled: !!activeTenant,
    })
    const items = rows.data?.items ?? []
    painted.push({ person: principal?.user_id ?? null, rows: items })
    return (
      <ul aria-label="rows">
        {items.map((r) => (
          <li key={r}>{r}</li>
        ))}
      </ul>
    )
  }
  /** Stands for the shell: the rows view exists only while someone is signed in. */
  function App() {
    const current = useAuth()
    const qc = rq.useQueryClient()
    useEffect(() => {
      auth = current
      client = qc
    }, [current, qc])
    return (
      <>
        {current.status === 'authenticated' ? (
          <Rows />
        ) : (
          <p>signed out ({current.status})</p>
        )}
        {extra?.(useAuth)}
      </>
    )
  }
  const { container } = render(
    <Providers>
      <App />
    </Providers>,
  )
  await within(container).findByText(shows)
  const mine = [...MemoryChannel.open].filter((c) => !before.has(c))
  return {
    painted,
    container,
    auth: () => auth,
    client: () => client,
    session: () => useSessionStore.getState(),
    write: () => apiFetch('/v1/m/rows', { method: 'POST', body: {} }),
    channel: mine[0] ?? null,
  }
}

const settle = () => act(() => new Promise((r) => setTimeout(r, 0)))

/** The changes of person posted, without the checks a page load asks the other tabs for. */
const changes = () =>
  MemoryChannel.posted.filter(
    (m) => (m as { type?: string }).type === 'principal-changed',
  )

/** What this tab was served for `person` is nowhere: not painted for anyone else, not shown,
 * not in its caches. */
function expectNothingOf(tab: Tab, person: Person) {
  const marker = `of-${person}`
  expect(
    tab.painted.filter(
      (p) =>
        p.person !== `user-${person}` && p.rows.some((r) => r.includes(marker)),
    ),
  ).toEqual([])
  expect(within(tab.container).queryByText(new RegExp(marker))).toBeNull()
  const queries = tab
    .client()
    .getQueryCache()
    .getAll()
    .map((q) => ({ key: q.queryKey, data: q.state.data }))
  expect(JSON.stringify(queries)).not.toContain(marker)
}
const expectNothingOfA = (tab: Tab) => expectNothingOf(tab, 'A')

/** A's console never painted rows read for anybody but A. */
function neverPaintedOthersFor(tab: Tab, person: string, marker: string) {
  expect(
    tab.painted.filter(
      (p) => p.person === person && p.rows.some((r) => !r.includes(marker)),
    ),
  ).toEqual([])
}

beforeEach(() => {
  cookie = 'A'
  nextLogin = 'B'
  serial = ''
  MemoryChannel.open.clear()
  MemoryChannel.posted = []
  sessionStorage.clear()
  localStorage.clear()
  vi.stubGlobal('BroadcastChannel', MemoryChannel)
  vi.spyOn(globalThis, 'fetch').mockImplementation(engine)
})

afterEach(() => {
  // Unmount first: a tab left open would answer the next test's events.
  cleanup()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('a change of person in one tab reaches every other tab before it paints again', () => {
  it("B signs in in tab 2: tab 1 drops A's data and lands on B's console", async () => {
    const one = await openTab()
    const two = await openTab()
    await act(async () => {
      await two.auth().login({ email: 'b@example.test', password: 'synthetic' })
    })
    // Tab 1 refetches what it shows, as it does on focus or when the data goes stale.
    await act(async () => {
      await one
        .client()
        .refetchQueries({ queryKey: ['rows'] })
        .catch(() => {})
    })
    await settle()
    expectNothingOfA(one)
    neverPaintedOthersFor(one, 'user-A', 'of-A')
    await waitFor(() => expect(one.auth().principal?.user_id).toBe('user-B'))
    expect(await within(one.container).findByText('row-of-B')).toBeTruthy()
    expectNothingOfA(one)
    neverPaintedOthersFor(one, 'user-A', 'of-A')
  })

  it('A signs out in tab 2: tab 1 empties its cache and shows the sign-in screen', async () => {
    const one = await openTab()
    const two = await openTab()
    await act(async () => {
      await two.auth().logout()
    })
    await settle()
    expect(cookie).toBeNull()
    await within(one.container).findByText(/signed out/)
    expect(one.session().sessionId).toBeNull()
    expectNothingOfA(one)
  })

  it('the message says only that the principal changed, with an opaque epoch', async () => {
    await openTab()
    const two = await openTab()
    await act(async () => {
      await two.auth().logout()
    })
    expect(changes()).toHaveLength(1)
    const [message] = changes() as Record<string, unknown>[]
    expect(Object.keys(message!).sort()).toEqual(['epoch', 'type'])
    expect(message).toMatchObject({
      type: 'principal-changed',
      epoch: expect.stringMatching(/^[0-9a-f]{32}$/),
    })
    const mark = localStorage.getItem('olivares.principal')
    expect(mark).toBe(message!.epoch)
    const everything = JSON.stringify(MemoryChannel.posted) + mark
    for (const secret of ['csrf-', 'session-', 'user-', TENANT, 'of-A'])
      expect(everything).not.toContain(secret)
  })

  it("a tab that slept through the change checks when it wakes, before painting A's data again", async () => {
    const one = await openTab()
    const two = await openTab()
    one.channel!.asleep = true // in the back-forward cache, or frozen in the background
    await act(async () => {
      await two.auth().logout()
    })
    await settle()
    // Asleep, it heard nothing.
    expect(one.session().sessionId).toBe('session-A')
    one.channel!.asleep = false
    // The page comes back from the back-forward cache: the check runs in the same task.
    act(() => {
      window.dispatchEvent(
        Object.assign(new Event('pageshow'), { persisted: true }),
      )
      expect(one.session().sessionId).toBeNull()
    })
    await within(one.container).findByText(/signed out/)
    expectNothingOfA(one)
  })

  it('a background tab checks when it becomes visible again', async () => {
    const one = await openTab()
    const two = await openTab()
    one.channel!.asleep = true
    await act(async () => {
      await two.auth().logout()
    })
    await settle()
    expect(one.session().sessionId).toBe('session-A')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
      expect(one.session().sessionId).toBeNull()
    })
    await within(one.container).findByText(/signed out/)
    expectNothingOfA(one)
  })

  it('without BroadcastChannel the storage event carries the change', async () => {
    vi.stubGlobal('BroadcastChannel', undefined)
    const one = await openTab()
    const two = await openTab()
    expect(one.channel).toBeNull()
    await act(async () => {
      await two.auth().logout()
    })
    const mark = localStorage.getItem('olivares.principal')
    expect(mark).toMatch(/^[0-9a-f]{32}$/)
    // What the browser delivers to every OTHER tab of the origin when tab 2 writes the mark.
    act(() => {
      window.dispatchEvent(
        new StorageEvent('storage', {
          key: 'olivares.principal',
          newValue: mark,
          storageArea: localStorage,
        }),
      )
    })
    await within(one.container).findByText(/signed out/)
    expect(one.session().sessionId).toBeNull()
    expectNothingOfA(one)
  })
})

describe('the routed tree belongs to one principal', () => {
  it("B signs in over A in the same tab: no view keeps A in its own state or paints under A's name", async () => {
    let seen: string[] = []
    /** A view that keeps whom it was first shown for in its own state, as a form prefilled
     * from the person's data does. */
    const remembers = (useAuth: UseAuth) => {
      function Remembers() {
        const { principal } = useAuth()
        const [first] = useState(principal?.user_id ?? 'nobody')
        seen.push(first)
        return <p data-testid="remembered">{first}</p>
      }
      return <Remembers />
    }
    const one = await openTab(remembers)
    expect(seen.at(-1)).toBe('user-A')
    seen = []
    await act(async () => {
      await one.auth().login({ email: 'b@example.test', password: 'synthetic' })
    })
    await waitFor(() => expect(one.auth().principal?.user_id).toBe('user-B'))
    await within(one.container).findByText('row-of-B')
    await settle()
    expect(seen.length).toBeGreaterThan(0)
    expect(seen.filter((who) => who === 'user-A')).toEqual([])
    neverPaintedOthersFor(one, 'user-A', 'of-A')
    expectNothingOfA(one)
  })
})

const wake = () => document.dispatchEvent(new Event('visibilitychange'))

describe('a sign-in in a tab that was signed out reaches every other tab', () => {
  // The review of, finding 1, as its reviewer wrote it.
  it("A signs in in tab 2, which was on the sign-in page: tab 1 drops B's data", async () => {
    const one = await openTab()
    const two = await openTab()
    // A signs out in tab 2: both tabs are on the sign-in page, nobody holds the cookie.
    await act(async () => {
      await two.auth().logout()
    })
    await settle()
    await within(one.container).findByText(/signed out/)
    expect(cookie).toBeNull()
    // B signs in in tab 1. Tab 1 is B's console.
    nextLogin = 'B'
    await act(async () => {
      await one.auth().login({ email: 'b@example.test', password: 'synthetic' })
    })
    await within(one.container).findByText('row-of-B')
    await settle()
    // A signs in in tab 2, which is still on the sign-in page. The cookie is A's now.
    nextLogin = 'A'
    await act(async () => {
      await two.auth().login({ email: 'a@example.test', password: 'synthetic' })
    })
    await within(two.container).findByText('row-of-A')
    await settle()
    await settle()
    expect(cookie).toBe('A')
    // Tab 1, untouched, shows nothing of B and holds nothing of B.
    const shown = within(one.container).queryByText(/of-B/)
    const session = one.session().sessionId
    // Tab 1 refetches what it shows, as it does on focus or when the data goes stale.
    await act(async () => {
      await one
        .client()
        .refetchQueries({ queryKey: ['rows'] })
        .catch(() => {})
    })
    await settle()
    const mixed = one.painted.filter(
      (p) => p.person === 'user-B' && p.rows.some((r) => !r.includes('of-B')),
    )
    expect({
      stillShowsB: shown?.textContent ?? null,
      session,
      paintedForBWithOthersRows: mixed,
    }).toEqual({
      stillShowsB: null,
      session: expect.not.stringMatching(/^session-B$/),
      paintedForBWithOthersRows: [],
    })
  })

  it("the same person signing in again from a tab without a session: the other tab's writes carry the new session", async () => {
    const one = await openTab()
    const two = await openTab()
    // Tab 1 sleeps through A's sign-out in tab 2: it still holds A's first session.
    one.channel!.asleep = true
    await act(async () => {
      await two.auth().logout()
    })
    await settle()
    expect(one.session().sessionId).toBe('session-A')
    one.channel!.asleep = false
    // A signs in again in tab 2, which holds no session: a new session of the same person.
    nextLogin = 'A'
    serial = '-2'
    await act(async () => {
      await two.auth().login({ email: 'a@example.test', password: 'synthetic' })
    })
    await settle()
    await waitFor(() => expect(one.session().sessionId).toBe('session-A-2'))
    // Its CSRF token is the new session's: the engine accepts its write.
    await act(async () => {
      await one.write()
    })
  })

  it('a sign-in that completed by a full page load (SSO) is found by the next wake, which asks the engine', async () => {
    const one = await openTab()
    // A's session ended on the server, and B signed in in another tab by single sign-on:
    // that tab's page loaded again, and page-load recovery installs a session silently.
    // Tab 1 is asleep and misses the check that page load asks for.
    one.channel!.asleep = true
    cookie = 'B'
    await openTab(undefined, 'row-of-B')
    expect(changes()).toEqual([])
    expect(one.session().sessionId).toBe('session-A')
    one.channel!.asleep = false
    act(wake)
    await within(one.container).findByText('row-of-B')
    expect(one.session().sessionId).toBe('session-B')
    expectNothingOfA(one)
    neverPaintedOthersFor(one, 'user-A', 'of-A')
    // Finding it out is no change of this tab's to announce.
    expect(changes()).toEqual([])
  })
})

describe('a browser that will not keep the mark or open the channel', () => {
  it('a tab that slept through the change while localStorage refuses writes asks the engine when it wakes', async () => {
    const one = await openTab()
    const two = await openTab()
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('storage refused', 'QuotaExceededError')
    })
    one.channel!.asleep = true
    await act(async () => {
      await two.auth().logout()
    })
    await settle()
    expect(one.session().sessionId).toBe('session-A')
    one.channel!.asleep = false
    act(wake)
    await within(one.container).findByText(/signed out/)
    expect(one.session().sessionId).toBeNull()
    expectNothingOfA(one)
  })

  it('a browser that refuses to open a BroadcastChannel still mounts the console and hears the storage event', async () => {
    vi.stubGlobal(
      'BroadcastChannel',
      class {
        constructor() {
          throw new DOMException('channel refused', 'SecurityError')
        }
      },
    )
    const one = await openTab()
    const two = await openTab()
    expect(one.channel).toBeNull()
    await act(async () => {
      await two.auth().logout()
    })
    const mark = localStorage.getItem('olivares.principal')
    expect(mark).toMatch(/^[0-9a-f]{32}$/)
    act(() => {
      window.dispatchEvent(
        new StorageEvent('storage', {
          key: 'olivares.principal',
          newValue: mark,
          storageArea: localStorage,
        }),
      )
    })
    await within(one.container).findByText(/signed out/)
    expectNothingOfA(one)
  })
})

describe('changes that cross', () => {
  // The review of, finding 3: both tabs end before either message lands, so each
  // hears the other's change and the mark holds only the one written last (tab 2's).
  it('both tabs end at once and B signs in in the tab that wrote last: its next wake leaves it signed in', async () => {
    const one = await openTab()
    const two = await openTab()
    cookie = null // the session expired on the server
    act(() => {
      // Each hears its own terminal 401 before the other's message lands.
      one.session().ended()
      two.session().ended()
    })
    await settle()
    nextLogin = 'B'
    await act(async () => {
      await two.auth().login({ email: 'b@example.test', password: 'synthetic' })
    })
    await within(two.container).findByText('row-of-B')
    await settle()
    act(() => {
      wake()
      expect(two.session().sessionId).toBe('session-B')
    })
    await settle()
    expect(two.session().sessionId).toBe('session-B')
  })

  it('both tabs end at once while the browser already holds a new sign-in: neither ends the console it installed on its next wake', async () => {
    const one = await openTab()
    const two = await openTab()
    // B signed in by single sign-on in a third tab whose page then loaded again (silent).
    cookie = 'B'
    act(() => {
      one.session().ended()
      two.session().ended()
    })
    // Each heard the other's change and installed what the cookie holds.
    await within(one.container).findByText('row-of-B')
    await within(two.container).findByText('row-of-B')
    await settle()
    const epochs = [one.session().principalEpoch, two.session().principalEpoch]
    act(() => {
      wake()
      expect(one.session().sessionId).toBe('session-B')
      expect(two.session().sessionId).toBe('session-B')
    })
    await settle()
    expect([
      one.session().principalEpoch,
      two.session().principalEpoch,
    ]).toEqual(epochs)
  })
})

describe('rules that hold', () => {
  it('an expiry seen by tab 2 (its read and its refresh answer 401) ends tab 1 with an empty cache', async () => {
    const one = await openTab()
    const two = await openTab()
    cookie = null // the session expired on the server
    await act(async () => {
      await two
        .client()
        .refetchQueries({ queryKey: ['rows'] })
        .catch(() => {})
    })
    await settle()
    await within(two.container).findByText(/signed out/)
    await within(one.container).findByText(/signed out/)
    expect(one.session().sessionId).toBeNull()
    expectNothingOfA(one)
  })

  it('a tab opened after the change does not end itself on its first wake', async () => {
    const one = await openTab()
    const two = await openTab()
    await act(async () => {
      await two.auth().login({ email: 'b@example.test', password: 'synthetic' })
    })
    await within(one.container).findByText('row-of-B')
    await settle()
    const three = await openTab(undefined, 'row-of-B')
    const posted = MemoryChannel.posted.length
    const { sessionId, principalEpoch } = three.session()
    act(wake)
    await settle()
    expect(three.session().sessionId).toBe(sessionId)
    expect(three.session().principalEpoch).toBe(principalEpoch)
    expect(MemoryChannel.posted).toHaveLength(posted)
  })
})

describe('a sign-in that completed by a full page load in another tab', () => {
  // The review of, round 2: page-load recovery installs the new session silently, so a
  // tab that holds the previous person's session learns of it only by asking the engine.

  it("a tab that stays on screen is asked to check, and paints none of B's answers under A's name", async () => {
    const one = await openTab()
    // B signed in by single sign-on in another tab, whose page loaded again. Tab 1 stays on
    // screen (another window): no wake, no visibility change.
    cookie = 'B'
    const before = MemoryChannel.posted.length
    await openTab(undefined, 'row-of-B')
    // The page load asked the other tabs to check, and said nothing else.
    expect(MemoryChannel.posted.slice(before)).toEqual([
      { type: 'principal-check' },
    ])
    // Tab 1 refetches what it shows, as a live view does on its interval.
    await act(async () => {
      await one
        .client()
        .refetchQueries({ queryKey: ['rows'] })
        .catch(() => {})
    })
    await settle()
    neverPaintedOthersFor(one, 'user-A', 'of-A')
    await within(one.container).findByText('row-of-B')
    expect(one.session().sessionId).toBe('session-B')
    expectNothingOfA(one)
    // Finding it out is no change of person to announce.
    expect(changes()).toEqual([])
  })

  it("while the engine has not said whose session the cookie holds, no answer is painted under A's name", async () => {
    const one = await openTab()
    one.channel!.asleep = true
    cookie = 'B'
    await openTab(undefined, 'row-of-B')
    one.channel!.asleep = false
    expect(one.session().sessionId).toBe('session-A')
    // The engine is slow to say whose session the cookie holds; every other read is fast.
    let release!: () => void
    const held = new Promise<void>((r) => {
      release = r
    })
    vi.mocked(globalThis.fetch).mockImplementation(async (input, init) => {
      const path = new URL(String(input), 'http://console.test').pathname
      if (path === '/v1/auth/browser-session') await held
      return engine(input, init)
    })
    // Tab 1 comes back: it asks the engine and, on the same event, refetches what it shows.
    act(() => {
      wake()
      void one
        .client()
        .refetchQueries({ queryKey: ['rows'] })
        .catch(() => {})
    })
    await settle()
    await settle()
    neverPaintedOthersFor(one, 'user-A', 'of-A')
    expect(within(one.container).queryByText('row-of-B')).toBeNull()
    await act(async () => {
      release()
      await held
    })
    await within(one.container).findByText('row-of-B')
    expect(one.session().sessionId).toBe('session-B')
    expectNothingOfA(one)
    neverPaintedOthersFor(one, 'user-A', 'of-A')
  })
})
