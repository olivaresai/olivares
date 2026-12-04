// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What the console read for one person is never shown to the next person on the
// same tab, however the first person's session ended.
//
// The app is the production one: `Providers` (the API client wiring, page-load restore, the
// query client and AuthProvider) with a view that reads tenant-scoped rows the way every
// console screen does. Only `fetch` is a double. It plays an engine that answers by the
// CSRF token the request carries, so each answer belongs to exactly one person, and every
// answer for person A carries the marker `of-A`.
//
// The four ways a tab changes hands: A's session expires, an administrator revokes it, any
// request answers 401, or B signs in over A. Two more cases keep A's requests in flight
// across the change and answer them after B has signed in.
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import type { QueryClient } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Providers } from '@/app/providers'
import { apiFetch } from '@/lib/api/client'
import { createQueryClient, queryKeys } from '@/lib/api/query'
import { useAuth, type AuthContextValue } from '@/lib/auth/context'
import type { Whoami } from '@/lib/api/types'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceStore } from '@/stores/workspace'

type Person = 'A' | 'B'
const TENANT = 'tenant-shared'

const envelope = (p: Person) => ({
  csrf_token: `csrf-${p}`,
  session_id: `session-${p}`,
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

/** The engine double: who holds the cookie, whose session is alive, which answers wait. */
let server: {
  cookie: Person | null
  alive: Record<Person, boolean>
  holdRows: Record<Person, boolean>
  holdArchive: boolean
}
let held: { what: string; release: () => void }[]

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
const unauthenticated = () =>
  json(401, { error: { code: 'unauthenticated', message: 'no session' } })

function hold(
  what: string,
  signal: AbortSignal | null | undefined,
  answer: () => Response,
): Promise<Response> {
  return new Promise((resolve, reject) => {
    held.push({ what, release: () => resolve(answer()) })
    signal?.addEventListener('abort', () =>
      reject(new DOMException('The request was aborted.', 'AbortError')),
    )
  })
}

function engine(input: RequestInfo | URL, init?: RequestInit) {
  const url = new URL(String(input), 'http://console.test')
  const method = init?.method ?? 'GET'
  const csrf = new Headers(init?.headers).get('X-CSRF-Token')
  const who: Person | null =
    csrf === 'csrf-A' ? 'A' : csrf === 'csrf-B' ? 'B' : null
  const live = who !== null && server.alive[who]
  const route = `${method} ${url.pathname}`
  switch (route) {
    case 'GET /v1/server-info':
      return Promise.resolve(json(200, { setup_required: false }))
    case 'GET /v1/auth/browser-session':
      return Promise.resolve(
        server.cookie ? json(200, envelope(server.cookie)) : unauthenticated(),
      )
    case 'POST /v1/auth/login':
      server.cookie = 'B'
      return Promise.resolve(json(200, envelope('B')))
    case 'POST /v1/auth/refresh':
      // The sessions here end for good: a dead session is never renewed.
      return Promise.resolve(unauthenticated())
    case 'GET /v1/auth/whoami':
      return Promise.resolve(
        live ? json(200, identity(who)) : unauthenticated(),
      )
    case 'GET /v1/m/rows': {
      if (!live) return Promise.resolve(unauthenticated())
      const rows = () => json(200, { items: [`row-of-${who}`] })
      return server.holdRows[who]
        ? hold(`rows-${who}`, init?.signal, rows)
        : Promise.resolve(rows())
    }
    case 'POST /v1/m/rows/archive': {
      if (!live) return Promise.resolve(unauthenticated())
      const done = () => json(200, { archived: `of-${who}` })
      return server.holdArchive
        ? hold(`archive-${who}`, init?.signal, done)
        : Promise.resolve(done())
    }
    default:
      return Promise.resolve(
        json(404, { error: { code: 'not_found', message: route } }),
      )
  }
}

let auth: AuthContextValue
let client: QueryClient
/** Every paint of the rows view: whose console it was, and which rows it showed. */
let painted: { person: string | null; rows: string[] }[]

/** A tenant-scoped list with a write, written the way console screens are. */
function Rows() {
  const { principal, activeTenant } = useAuth()
  const qc = useQueryClient()
  const rows = useQuery({
    queryKey: ['rows', activeTenant],
    queryFn: ({ signal }) =>
      apiFetch<{ items: string[] }>('/v1/m/rows', { signal }),
    enabled: !!activeTenant,
  })
  const archive = useMutation({
    mutationKey: ['rows', activeTenant, 'archive'],
    mutationFn: (row: string) =>
      apiFetch<{ archived: string }>('/v1/m/rows/archive', {
        method: 'POST',
        body: { row },
      }),
    // The common optimistic-free pattern: write the answer into the list it changed.
    onSuccess: (answer) =>
      qc.setQueryData<{ items: string[] }>(['rows', activeTenant], (old) => ({
        items: [...(old?.items ?? []), `archived-${answer.archived}`],
      })),
  })
  const items = rows.data?.items ?? []
  painted.push({ person: principal?.user_id ?? null, rows: items })
  return (
    <>
      <ul aria-label="rows">
        {items.map((r) => (
          <li key={r}>{r}</li>
        ))}
      </ul>
      <button onClick={() => archive.mutate(items[0] ?? 'none')}>
        Archive
      </button>
    </>
  )
}

/** Stands for the shell: the rows view exists only while someone is signed in. */
function App() {
  const current = useAuth()
  const qc = useQueryClient()
  useEffect(() => {
    auth = current
    client = qc
  }, [current, qc])
  return current.status === 'authenticated' ? (
    <Rows />
  ) : (
    <p>signed out ({current.status})</p>
  )
}

const settle = () => act(() => new Promise((r) => setTimeout(r, 0)))

async function signInAsA() {
  server.cookie = 'A'
  render(
    <Providers>
      <App />
    </Providers>,
  )
  await screen.findByText('row-of-A')
}

/** B signs in; returns once B is the principal the console paints for. */
async function signInAsB() {
  await act(async () => {
    await auth.login({ email: 'b@example.test', password: 'synthetic' })
  })
  await waitFor(() => expect(auth.principal?.user_id).toBe('user-B'))
  await settle()
}

/** B's own rows reach B's screen. */
async function bSeesOwnRows() {
  expect(await screen.findByText('row-of-B')).toBeTruthy()
}

/** Nothing A was served is on B's screen, in the query cache or in the mutation cache. */
function expectNothingOfA() {
  const shownToB = painted.filter(
    (p) => p.person === 'user-B' && p.rows.some((r) => r.includes('of-A')),
  )
  expect(shownToB).toEqual([])
  expect(screen.queryByText(/of-A/)).toBeNull()
  const queries = client
    .getQueryCache()
    .getAll()
    .map((q) => ({ key: q.queryKey, data: q.state.data }))
  const mutations = client
    .getMutationCache()
    .getAll()
    .map((m) => ({
      key: m.options.mutationKey,
      variables: m.state.variables,
      data: m.state.data,
    }))
  expect(JSON.stringify(queries)).not.toContain('of-A')
  expect(JSON.stringify(mutations)).not.toContain('of-A')
}

beforeEach(() => {
  server = {
    cookie: null,
    alive: { A: true, B: true },
    holdRows: { A: false, B: false },
    holdArchive: false,
  }
  held = []
  painted = []
  sessionStorage.clear()
  localStorage.clear()
  useSessionStore.getState().clear()
  // A new page load: recovery has not run yet.
  useSessionStore.setState({ ready: false, endReason: null })
  useTenantStore.getState().clear()
  useWorkspaceStore.getState().clear()
  vi.spyOn(globalThis, 'fetch').mockImplementation(engine)
})

afterEach(() => {
  cleanup()
  useSessionStore.getState().clear()
  useTenantStore.getState().clear()
  vi.restoreAllMocks()
})

describe('a tab that changes hands never shows the previous person their data', () => {
  it("A's session expires, B signs in on the same tenant: B never sees A's rows", async () => {
    await signInAsA()
    // Time passes beyond A's expiry; the next request finds the session dead.
    server.alive.A = false
    useSessionStore.setState({
      expiresAt: new Date(Date.now() - 1_000).toISOString(),
    })
    await act(async () => {
      await client.refetchQueries({ queryKey: ['rows'] })
    })
    await screen.findByText(/signed out/)
    expect(useSessionStore.getState().endReason).toBe('expired')

    await signInAsB()
    expectNothingOfA()
    await bSeesOwnRows()
    expectNothingOfA()
  })

  it("an administrator revokes A's session, B signs in: B never sees A's rows", async () => {
    await signInAsA()
    server.alive.A = false
    await act(async () => {
      await client.refetchQueries({ queryKey: queryKeys.whoami })
    })
    await screen.findByText(/signed out/)
    expect(useSessionStore.getState().endReason).toBe('ended')

    await signInAsB()
    expectNothingOfA()
    await bSeesOwnRows()
    expectNothingOfA()
  })

  it("a write answers 401, B signs in: neither A's rows nor A's write survive", async () => {
    await signInAsA()
    server.alive.A = false
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    await screen.findByText(/signed out/)

    await signInAsB()
    expectNothingOfA()
    await bSeesOwnRows()
    expectNothingOfA()
  })

  it("B signs in over A's live session: B never sees A's rows", async () => {
    await signInAsA()
    await signInAsB()
    expectNothingOfA()
    await bSeesOwnRows()
    expectNothingOfA()
  })

  it("A's read in flight when the session ends is cancelled, and its late answer is dropped", async () => {
    await signInAsA()
    server.holdRows.A = true
    await act(async () => {
      void client.invalidateQueries({ queryKey: ['rows'] })
    })
    expect(held.map((h) => h.what)).toEqual(['rows-A'])
    // The session ends on another request while A's read is still out.
    server.alive.A = false
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    await screen.findByText(/signed out/)

    server.alive.A = true // the late answer is A's real data
    await signInAsB()
    expectNothingOfA()
    await act(async () => {
      for (const h of held) h.release()
    })
    await settle()
    expectNothingOfA()
    await bSeesOwnRows()
    expectNothingOfA()
  })

  it("A's write in flight when the session ends cannot write its answer into B's view", async () => {
    await signInAsA()
    server.holdArchive = true
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    await settle()
    expect(held.map((h) => h.what)).toEqual(['archive-A'])
    // An administrator revokes A while the write is out.
    server.alive.A = false
    await act(async () => {
      await client.refetchQueries({ queryKey: queryKeys.whoami })
    })
    await screen.findByText(/signed out/)

    server.alive.A = true
    await signInAsB()
    expectNothingOfA()
    await act(async () => {
      for (const h of held) h.release()
    })
    await settle()
    expectNothingOfA()
    await bSeesOwnRows()
    expectNothingOfA()
  })
})

describe('the person is part of every cache entry that can hold person-scoped data', () => {
  const signedInAs = (p: Person) => {
    useSessionStore.getState().setSession({
      csrfToken: `csrf-${p}`,
      sessionId: `session-${p}`,
      expiresAt: envelope(p).expires_at,
    })
    useSessionStore.getState().setPrincipal(`user:user-${p}`)
  }

  it('the same key read by two people is two entries; whoami and server info are one', () => {
    const qc = createQueryClient()
    signedInAs('A')
    qc.setQueryData(['rows', TENANT], { items: ['row-of-A'] })
    qc.setQueryData(queryKeys.serverInfo, { version: 'x' })
    useSessionStore.getState().clear()
    signedInAs('B')
    expect(qc.getQueryData(['rows', TENANT])).toBeUndefined()
    expect(qc.getQueryData(queryKeys.serverInfo)).toEqual({ version: 'x' })
    const hashes = qc
      .getQueryCache()
      .getAll()
      .map((q) => q.queryHash)
    expect(hashes).toHaveLength(2)
    expect(new Set(hashes).size).toBe(2)
  })

  it('a renewal keeps the principal; another session or a credential end does not', () => {
    signedInAs('A')
    const start = useSessionStore.getState().principalEpoch
    // A renewal rotates the CSRF token and keeps the session id.
    useSessionStore.getState().setSession({
      csrfToken: 'csrf-A-renewed',
      sessionId: 'session-A',
      expiresAt: envelope('A').expires_at,
    })
    useSessionStore.getState().setPrincipal('user:user-A')
    expect(useSessionStore.getState()).toMatchObject({
      principalKey: 'user:user-A',
      principalEpoch: start,
    })
    // Another session installed over it: whose it is is unknown until whoami answers.
    signedInAs('B')
    expect(useSessionStore.getState()).toMatchObject({
      principalKey: 'user:user-B',
      principalEpoch: start + 1,
    })
    // whoami names someone else for the installed credential.
    useSessionStore.getState().setPrincipal('user:user-A')
    expect(useSessionStore.getState().principalEpoch).toBe(start + 2)
    useSessionStore.getState().ended()
    expect(useSessionStore.getState()).toMatchObject({
      principalKey: null,
      principalEpoch: start + 3,
    })
    // A second notice of the same end is not another change.
    useSessionStore.getState().ended()
    expect(useSessionStore.getState().principalEpoch).toBe(start + 3)
  })
})
