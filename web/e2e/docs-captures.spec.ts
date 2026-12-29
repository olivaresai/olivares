// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { randomBytes, randomUUID } from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { expect, test } from '@playwright/test'
import { Aal3Policy } from './aal3-policy'
import { journeyShellLink } from './browser-session'
import {
  activeAgentStopBanner,
  servesPaidCapture,
  encabezadoDeDialogo,
  encabezadoDelDialogoAbierto,
  encabezadoDePagina,
} from './capture-target'
import { cropTo, textInCapture, tomar } from './docs-capture-helpers'
import { openWorkingFold } from './open-working-fold'
import { esperarExportacionDePostura } from './posture-export-terminal'
import { EXTENSION_ROUTES } from '../src/features/extension-routes'
import { rutasExtraDeCaptura } from '../src/features/capture-routes'
import census from '../src/features/route-census.json' with { type: 'json' }
import { newCanonicalId } from '../src/lib/canonical-id'
import type { components } from '../src/lib/api/openapi.gen'

/** What this capture reads of a protocol-binding spec: the engine's draft answer. */
interface ProtocolBindingSpec {
  id: string
  generation: number
  state: string
  validation: { verdict: string }
}

// Capture the running console in English, with seeded data and declared response
// fixtures, in both themes. The runner supplies the engine and tenant; PNGs and
// per-image evidence go under playwright-report/docs.

const demoTenant = process.env.DEMO_TENANT ?? ''

const DEMO_EMAIL = process.env.DEMO_EMAIL ?? 'demo@olivares.local'
const DEMO_PASSWORD = 'olivares-demo-estate'

// The left navigation is present after account adoption.
const navReady = journeyShellLink

// The Edition page of the settings, where a server is activated with its key.
const ACTIVATION_PATH = '/settings?section=edition'
const LICENSE_READ = /\/v1\/console\/license(?:\?|$)/
const activationPanel = (page: import('@playwright/test').Page) =>
  page.locator('[data-slot="license-key-activation"]')

// Answers GET /v1/console/license with a whole answer: a server without a license, as the engine describes it
// (cmd/olivares/license_service.go, statusFor), plus the fields of the state the image shows. Nothing of the
// license of the run is in it, so the images are the same whichever edition takes them.
async function answerLicense(
  page: import('@playwright/test').Page,
  state: Partial<components['schemas']['LicenseStatus']> = {},
) {
  const unlicensed: components['schemas']['LicenseStatus'] = {
    edition: 'community',
    hot_apply: true,
    status: 'none',
    source: 'none',
    managed_externally: false,
  }
  await page.route(LICENSE_READ, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback()
    await route.fulfill({ json: { ...unlicensed, ...state } })
  })
}

// One entry per view the docs reference. `settle` gives slow views (graph
// layout, charts) extra time after networkidle before the shot. `live` views
// poll continuously, so networkidle never fires — they settle on a timer only.
// Each heading identifies the requested view, including redirects. A title change
// requires reviewing the corresponding capture.
// Prepare workspace selection through the interface after login; tenant changes can
// clear a preloaded selection.
// Wait for loading before counting data rows; skeleton rows are also table rows.
async function esperaTablasCargadas(page: import('@playwright/test').Page) {
  // DataTable may expose a grid role, so find its table element. Allow table-free
  // views, then wait for aria-busy to clear. Views without tables must wait for their
  // own loaded element.
  await page
    .locator('table')
    .first()
    .waitFor({ timeout: 5_000 })
    .catch(() => {})
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0, {
    timeout: 20_000,
  })
}

// Choose the communications workspace and wait for its read to settle before capturing.
async function eligeWorkspaceK3YEspera(page: import('@playwright/test').Page) {
  await eligeWorkspaceConcretoK3(page)
  await esperaTablasCargadas(page)
}

// Communications requires a concrete workspace. Treat an absent switcher or choice as
// missing seed data.
async function eligeWorkspaceConcretoK3(page: import('@playwright/test').Page) {
  const conmutador = page.getByRole('button', { name: 'All workspaces' })
  // A page that needs one asks for it itself, with no switcher in the bar.
  const pregunta = page.getByRole('combobox', { name: 'Choose a workspace' })
  try {
    await conmutador.or(pregunta).first().waitFor({ timeout: 8_000 })
    if (await pregunta.isVisible()) {
      await pregunta.click()
      await page.getByRole('option').first().click()
      return
    }
    await conmutador.click()
  } catch {
    throw new Error(
      'docs-captures: could not open the workspace switcher for /communications*: the ' +
        'product only mounts it with MORE THAN ONE (workspace-switcher.tsx:44). It is SEEDING, not a ' +
        'broken selector.',
    )
  }
  const alguno = page
    .getByRole('menuitem')
    .filter({ hasNotText: 'All workspaces' })
    .first()
  try {
    await alguno.waitFor({ timeout: 8_000 })
  } catch {
    throw new Error(
      'docs-captures: the switcher offers no concrete workspace, so /communications* ' +
        'can only show «Select a workspace». It is SEEDING, not a broken selector.',
    )
  }
  await alguno.click()
}

// Provision a new account and its first tenant membership atomically, then sign in
// normally. Handoffs uses editor and administration uses admin. Generate a password per
// run and keep it out of captures, evidence and logs.
async function provisionaMiembroK3(
  page: import('@playwright/test').Page,
  rol: 'viewer' | 'editor' | 'admin',
  { temporaryPassword = false }: { temporaryPassword?: boolean } = {},
) {
  const api = page.request
  const entrada = await api.post('/v1/auth/login', {
    data: { email: DEMO_EMAIL, password: DEMO_PASSWORD },
  })
  expect(
    entrada.status(),
    'docs-captures: the demo superadmin could not sign in to provision the handoffs actor',
  ).toBe(200)
  const admin = ((await entrada.json()) as { token: string }).token
  const cabeceras = {
    Authorization: `Bearer ${admin}`,
    'X-Olivares-Tenant': demoTenant,
    'Content-Type': 'application/json',
  }
  // An address of the organization: the account is on screen in the member lists and the audit trail.
  const email = `${rol}.${randomBytes(4).toString('hex')}@larkspur.example`
  let clave = randomBytes(24).toString('base64url')
  const creado = await api.post('/v1/users', {
    headers: cabeceras,
    data: JSON.stringify({
      email,
      password: clave,
      tenant: demoTenant,
      role: rol,
    }),
  })
  expect(
    creado.status(),
    'docs-captures: POST /v1/users del actor editor',
  ).toBe(201)
  const nuevo = (await creado.json()) as {
    id: string
    membership: { user_id: string; tenant: string; role: string }
  }
  const usuario = nuevo.id
  expect(nuevo.membership).toMatchObject({
    user_id: usuario,
    tenant: demoTenant,
    role: rol,
  })
  if (!temporaryPassword) clave = await eligeSuPropiaClave(api, email, clave)
  if (rol === 'admin') await grantChannelAdministration(api, cabeceras, usuario)
  if (rol === 'editor') await seedMemberHandoff(api, cabeceras, usuario)
  const listado = await api.get('/v1/members', { headers: cabeceras })
  expect(listado.status()).toBe(200)
  const padron = (await listado.json()) as {
    items: { user_id: string; role: string }[]
  }
  expect(padron.items).toContainEqual(
    expect.objectContaining({ user_id: usuario, role: rol }),
  )
  return {
    email,
    clave,
    procedencia: {
      kind: 'tenant-member',
      role: rol,
      tenant: demoTenant,
      user_id: usuario,
      basis:
        'provisioned atomically through POST /v1/users with the demo superadmin ' +
        'login, then signed in through the normal login form',
    },
    // The next views list the people of the organization, and this member is not one of them.
    retira: async () => {
      const retirado = await api.delete(`/v1/members/${usuario}`, {
        headers: cabeceras,
      })
      expect(
        retirado.status(),
        `docs-captures: remove the provisioned member: ${await retirado.text()}`,
      ).toBeLessThan(300)
    },
  }
}

// A password an administrator typed opens only the page that replaces it. Replace it through the API, as that
// page does, so the login form of the capture lands on the product.
async function eligeSuPropiaClave(
  api: import('@playwright/test').APIRequestContext,
  email: string,
  temporal: string,
) {
  const entrada = await api.post('/v1/auth/login', {
    data: { email, password: temporal },
  })
  expect(entrada.status(), 'docs-captures: provisioned member login').toBe(200)
  const propia = randomBytes(24).toString('base64url')
  const cambio = await api.post('/v1/account/password', {
    headers: {
      Authorization: `Bearer ${((await entrada.json()) as { token: string }).token}`,
    },
    data: { current_password: temporal, new_password: propia },
  })
  expect(
    cambio.status(),
    `docs-captures: the provisioned member chooses a password: ${await cambio.text()}`,
  ).toBeLessThan(300)
  return propia
}

// The recipient exists only at capture time. Offer real owned work from the
// dataset's tenant administrator before the new member signs in.
async function seedMemberHandoff(
  api: import('@playwright/test').APIRequestContext,
  ownerHeaders: Record<string, string>,
  recipient: string,
) {
  const login = await api.post('/v1/auth/login', {
    data: { email: 'emma.carter@larkspur.example', password: DEMO_PASSWORD },
  })
  expect(login.status(), 'handoff sender login').toBe(200)
  const headers = {
    Authorization: `Bearer ${(await login.json()).token as string}`,
    'X-Olivares-Tenant': demoTenant,
  }
  const spaces = await api.get('/v1/workspaces', { headers })
  expect(spaces.status()).toBe(200)
  const workspace = ((await spaces.json()) as { items: { id: string }[] })
    .items[0]
  expect(workspace, 'handoff workspace').toBeTruthy()
  const channels = await api.get(
    `/v1/m/sessions/channels?workspace_id=${workspace.id}&limit=100`,
    { headers },
  )
  expect(channels.status()).toBe(200)
  const channel = (
    (await channels.json()) as { items: { id: string; version: number }[] }
  ).items[0]
  expect(channel, 'handoff sender channel').toBeTruthy()
  // The new member needs a current read grant on the carrier's channel. The
  // dataset owner grants only that access, retaining administration itself.
  const granted = await api.post(
    `/v1/m/sessions/channels/${channel.id}/grants`,
    {
      headers: {
        ...ownerHeaders,
        'Idempotency-Key': newCanonicalId(),
        'If-Match': `"v${channel.version}"`,
      },
      data: {
        subject: { kind: 'user', ref: recipient },
        can_read: true,
        can_write: false,
        can_admin: false,
      },
    },
  )
  expect(granted.status(), 'handoff recipient channel read grant').toBe(200)
  const who = await api.get('/v1/auth/whoami', { headers })
  expect(who.status()).toBe(200)
  const input = {
    workspace_id: workspace.id,
    work_kind: 'implementation',
    title: 'Review release readiness',
    brief_md: 'Review the service checks and record the release decision.',
    priority: 'p1',
    owner_kind: 'user',
    owner_ref: ((await who.json()) as { user_id: string }).user_id,
    provenance_kind: 'human',
    provenance_ref: 'release-readiness',
    context_refs: [],
    acceptance: [
      {
        criterion_key: 'release-decision',
        ordinal: 0,
        statement: 'Record the release readiness decision.',
        required: true,
      },
    ],
  }
  const workPath = '/v1/m/sessions/work-items'
  const plan = await api.post(`${workPath}?mode=plan`, { headers, data: input })
  expect(plan.status(), 'handoff work plan').toBe(200)
  const planned = (await plan.json()) as { verdict: string; plan_hash: string }
  expect(planned.verdict).toBe('LIMPIO')
  expect(planned.plan_hash).toMatch(/^[0-9a-f]{64}$/)
  const created = await api.post(`${workPath}?mode=apply`, {
    headers: {
      ...headers,
      'Idempotency-Key': randomUUID(),
      'If-Plan-Hash': planned.plan_hash,
    },
    data: input,
  })
  expect(created.status(), 'handoff work apply').toBe(200)
  const work = (await created.json()) as { result_id: string; verdict: string }
  expect(work.verdict).toBe('LIMPIO')
  expect(work.result_id).toBeTruthy()
  const source = await api.get(`${workPath}/${work.result_id}`, { headers })
  expect(source.status(), 'handoff source work read').toBe(200)
  const etag = source.headers()['etag']
  expect(etag, 'handoff source work version').toMatch(/^"v[1-9][0-9]*"$/)
  const offered = await api.post('/v1/m/sessions/handoffs', {
    headers: {
      ...headers,
      'Idempotency-Key': newCanonicalId(),
      'If-Match': etag,
    },
    data: {
      channel_id: channel.id,
      work_item_id: work.result_id,
      recipient: { kind: 'user', ref: recipient },
      handoff: {
        summary: 'Service checks are ready for review.',
        next_action: 'Record the release decision.',
      },
      ack_deadline: new Date(Date.now() + 24 * 60 * 60 * 1000).toISOString(),
    },
  })
  expect(offered.status(), `handoff offer: ${await offered.text()}`).toBe(201)
}

// The demo superadmin's bearer and tenant headers, for a capture that changes the estate through the product API
// beside the page.
async function cabecerasDelSuperadmin(page: import('@playwright/test').Page) {
  const entrada = await page.request.post('/v1/auth/login', {
    data: { email: DEMO_EMAIL, password: DEMO_PASSWORD },
  })
  expect(entrada.status(), 'docs-captures: demo superadmin login').toBe(200)
  return {
    Authorization: `Bearer ${((await entrada.json()) as { token: string }).token}`,
    'X-Olivares-Tenant': demoTenant,
  }
}

// The workspace a page chooses is kept in the person's server preferences, where it follows them into every later
// capture (the top bar would read that workspace's name). Delete the saved choice so the next view starts as the first.
async function sueltaElWorkspaceElegido(page: import('@playwright/test').Page) {
  const api = page.request
  const cabeceras = await cabecerasDelSuperadmin(page)
  const ruta = '/v1/m/consoleviews/ui-state'
  const leido = await api.get(ruta, { headers: cabeceras })
  expect(leido.status(), 'docs-captures: preference cleanup read').toBe(200)
  const claves = Object.keys(
    ((await leido.json()) as { preferences?: Record<string, string> })
      .preferences ?? {},
  ).filter((k) => k.startsWith('olivares.workspace'))
  if (claves.length === 0) return
  const guardado = await api.put(ruta, {
    headers: cabeceras,
    data: { preferences: Object.fromEntries(claves.map((k) => [k, null])) },
  })
  expect(guardado.status(), 'docs-captures: preference cleanup save').toBe(200)
}

// A second writer moves a work item between the plan the page showed and the apply the page sends: it changes the
// brief through the product API, so the item's version is no longer the one the page read. Two briefs alternate, so
// each call changes the item whatever its state.
async function otroEscritorCambiaElItem(
  page: import('@playwright/test').Page,
  itemId: string,
) {
  const api = page.request
  const cabeceras = await cabecerasDelSuperadmin(page)
  const ruta = `/v1/m/sessions/work-items/${itemId}`
  const leido = await api.get(ruta, { headers: cabeceras })
  expect(leido.status(), 'docs-captures: second writer read').toBe(200)
  const etag = leido.headers()['etag']
  const actual = ((await leido.json()) as { item: { brief_md: string } }).item
    .brief_md
  const NOTA = ' Keep the weekday baseline.'
  const brief_md = actual.endsWith(NOTA)
    ? actual.slice(0, -NOTA.length)
    : actual + NOTA
  const plan = await api.patch(`${ruta}?mode=plan`, {
    headers: { ...cabeceras, 'If-Match': etag },
    data: { brief_md },
  })
  expect(plan.status(), 'docs-captures: second writer plan').toBe(200)
  const { plan_hash } = (await plan.json()) as { plan_hash: string }
  const aplicado = await api.patch(`${ruta}?mode=apply`, {
    headers: {
      ...cabeceras,
      'If-Match': etag,
      'If-Plan-Hash': plan_hash,
      'Idempotency-Key': randomUUID(),
    },
    data: { brief_md },
  })
  expect(
    aplicado.status(),
    `docs-captures: second writer apply: ${await aplicado.text()}`,
  ).toBe(200)
}

async function seedProtocolDraft(page: import('@playwright/test').Page) {
  const api = page.request
  const login = await api.post('/v1/auth/login', {
    data: { email: DEMO_EMAIL, password: DEMO_PASSWORD },
  })
  expect(login.status()).toBe(200)
  const headers = {
    Authorization: `Bearer ${(await login.json()).token as string}`,
    'X-Olivares-Tenant': demoTenant,
  }
  const spaces = await api.get('/v1/workspaces', { headers })
  expect(spaces.status()).toBe(200)
  const workspace = ((await spaces.json()) as { items: { id: string }[] })
    .items[0]
  expect(workspace, 'protocol draft workspace').toBeTruthy()
  const input = {
    workspace_id: workspace.id,
    binding_key: 'release-readiness',
    generation: 1,
    protocol: 'a2a',
    protocol_version: '1.0.1',
    direction: 'outbound',
    local_kind: 'work_item',
    local_selector: { work_kind: 'implementation' },
    peer_authority: 'https://peer.example.invalid',
    remote_resource_kind: 'agent',
    remote_resource_ref: 'agent:release-review',
    mapping_schema: 'olivares.protocol-binding/v1',
    mapping: [
      {
        source: 'work.title',
        target: 'message.text',
        cardinality: 'one_to_one',
        transform: 'text',
      },
    ],
    known_losses: [],
    rule_refs: ['rule:release-readiness'],
    permission_profile_ref: 'permission:release-readiness',
    currency_policy: 'pinned',
  }
  const endpoint = '/v1/m/sessions/protocol-binding-specs'
  const listed = await api.get(
    `${endpoint}?workspace_id=${workspace.id}&binding_key=${input.binding_key}&generation=1&limit=100`,
    { headers },
  )
  expect(listed.status()).toBe(200)
  const existing = (
    (await listed.json()) as { items: ProtocolBindingSpec[] }
  ).items.find((spec) => spec.generation === input.generation)
  // A retry after apply reads the same generation rather than creating it again.
  let spec = existing
  if (!spec) {
    const plan = await api.post(`${endpoint}?mode=plan`, {
      headers,
      data: input,
    })
    expect(plan.status(), `protocol draft plan: ${await plan.text()}`).toBe(200)
    const planned = (await plan.json()) as { plan_hash: string }
    expect(planned.plan_hash).toMatch(/^[0-9a-f]{64}$/)
    const applied = await api.post(`${endpoint}?mode=apply`, {
      headers: {
        ...headers,
        'Idempotency-Key': randomUUID(),
        'If-Plan-Hash': planned.plan_hash,
      },
      data: input,
    })
    expect(
      applied.status(),
      `protocol draft apply: ${await applied.text()}`,
    ).toBe(201)
    spec = ((await applied.json()) as { spec: ProtocolBindingSpec }).spec
  }
  expect(spec.state).toBe('draft')
  expect(spec.validation.verdict).toBe('UNKNOWN')
  const read = await api.get(`${endpoint}/${spec.id}`, { headers })
  expect(read.status()).toBe(200)
  expect(await read.json()).toMatchObject({
    ...input,
    id: spec.id,
    state: 'draft',
  })
  return {
    spec_id: spec.id,
    workspace_id: workspace.id,
    validation: spec.validation,
    binding_property:
      'A live binding requires reconciliation against a reachable peer; this offline estate authors a draft specification.',
  }
}

// The channel administration view is read as a freshly provisioned tenant administrator, who holds no grant on
// the channels the dataset seeded. The demo owner administers them and grants that person the same, as an
// administrator would when adding someone to the team.
async function grantChannelAdministration(
  api: import('@playwright/test').APIRequestContext,
  cabeceras: Record<string, string>,
  usuario: string,
) {
  const espacios = await api.get('/v1/workspaces', { headers: cabeceras })
  expect(espacios.status(), 'docs-captures: /v1/workspaces as the owner').toBe(
    200,
  )
  const lista = (
    (await espacios.json()) as { items: { id: string; is_default?: boolean }[] }
  ).items
  const espacio = lista.find((w) => w.is_default) ?? lista[0]
  expect(espacio, 'docs-captures: the estate has no workspace').toBeTruthy()
  const canales = await api.get(
    `/v1/m/sessions/channels?workspace_id=${espacio!.id}&limit=100`,
    { headers: cabeceras },
  )
  expect(canales.status(), 'docs-captures: the channel list as the owner').toBe(
    200,
  )
  const items = (
    (await canales.json()) as { items: { id: string; version: number }[] }
  ).items
  expect(
    items.length,
    'docs-captures: no channels are seeded; the demo dataset did not create the communications plane',
  ).toBeGreaterThan(0)
  for (const canal of items) {
    const concedido = await api.post(
      `/v1/m/sessions/channels/${canal.id}/grants`,
      {
        // A grant is written against the channel version it was read at.
        headers: {
          ...cabeceras,
          'Idempotency-Key': randomUUID(),
          'If-Match': `"v${canal.version}"`,
        },
        data: JSON.stringify({
          subject: { kind: 'user', ref: usuario },
          can_read: true,
          can_write: true,
          can_admin: true,
        }),
      },
    )
    expect(
      concedido.status(),
      `docs-captures: granting administration of channel ${canal.id}: ${await concedido.text()}`,
    ).toBeLessThan(300)
  }
}

// The card the adoption overview is framed on: the nearest card around the live telemetry title.
const tarjetaDeTelemetria = (page: import('@playwright/test').Page) =>
  page
    .getByText(/^Per session$/i)
    .first()
    .locator('xpath=ancestor::div[contains(@class, "rounded-lg")][1]')

// The deployment-wide AAL3 policy the step-up capture raises; see aal3-policy.ts.
let aal3Policy: Aal3Policy | undefined

const A_MANO: {
  id: string
  path: string
  settle?: number
  live?: boolean
  heading?: RegExp
  prepara?: (page: import('@playwright/test').Page) => Promise<void>
  // The post-navigation hook may return a data witness for the capture.
  // check-capture-view-keys.py validates hook names because the app tsconfig excludes
  // e2e files.
  despues?: (
    page: import('@playwright/test').Page,
  ) => Promise<void | Record<string, unknown>>
  // Runs after the capture, pass or fail, for a view whose `prepara` changed deployment
  // state that later captures must not inherit.
  limpia?: (page: import('@playwright/test').Page) => Promise<void>
  // Use a provisioned tenant member when scoped access excludes the demo global
  // account.
  actor?: 'k3-tenant-viewer' | 'k3-tenant-editor' | 'k3-tenant-admin'
  // The provisioned member still signs in with the password the administrator typed.
  temporaryPassword?: boolean
  // Modal captures temporarily close the dialog to change the theme.
  modal?: boolean
  // The alert a view that shows a refusal exists to show: it must be on the page, and no other alert may be.
  aviso?: RegExp
  // A capture can name a target surface instead of the page heading.
  objetivo?: (
    page: import('@playwright/test').Page,
  ) => import('@playwright/test').Locator
  // Crop the fixed-size viewport and record the crop rectangle.
  recorte?: (
    page: import('@playwright/test').Page,
  ) => Promise<{ x: number; y: number; width: number; height: number }>
}[] = [
  // Expose the requested dialog, tab or menu state. Install response interceptions
  // before navigation.
  {
    id: 'work-decisions',
    path: '/work',
    heading: /^Work$/,
    settle: 800,
    live: true,
    // Open Decisions after the view mounts; it requires sessions:decision:read.
    despues: async (page) => {
      await page.getByRole('tab', { name: /^decisions$/i }).click()
    },
  },
  {
    id: 'work-decisions-paginated',
    path: '/work',
    heading: /^Work$/,
    settle: 800,
    live: true,
    // Load another page to show that earlier decisions remain in the list.
    despues: async (page) => {
      await page.getByRole('tab', { name: /^decisions$/i }).click()
      // Wait for loading before checking pagination.
      await esperaTablasCargadas(page)
      // Wait for Load more itself; an immediate count cannot distinguish slow loading
      // from absent seed data.
      const mas = page.getByRole('button', { name: /^load more$/i }).first()
      try {
        await mas.waitFor({ timeout: 8_000 })
      } catch {
        throw new Error(
          'docs-captures: no hay boton «Load more» en las decisiones de /work tras esperarlo ' +
            '8 s: el estate no tiene una segunda pagina. Es SEMBRADO (B14), no un selector roto.',
        )
      }
      await mas.click()
    },
  },
  {
    id: 'work-apply-refused',
    path: '/work',
    settle: 800,
    live: true,
    // The state is an apply the engine refused. The page plans "Mark ready" for a draft item and shows the plan;
    // a second writer then changes the item through the API; the page applies with the version it read, which is no
    // longer the item's, and the engine refuses it. Nothing here answers for the engine: the request is the page's own.
    aviso: /Someone else changed this item/,
    // Two dialogs are open (the item sheet and the apply dialog), so the target is the apply dialog's own title.
    objetivo: (page) =>
      page
        .getByRole('dialog')
        .getByRole('heading', { name: /^Mark '.+' ready$/ }),
    despues: async (page) => {
      const fila = page.locator('[data-slot="work-item-row"]').filter({
        hasText: 'Why does the nightly eval suite drift on weekends?',
      })
      await fila.click()
      const itemId = new URL(page.url()).searchParams.get('item')
      expect(
        itemId,
        'docs-captures: the row did not open its item',
      ).toBeTruthy()
      await page
        .locator('[data-slot="work-detail"]')
        .getByRole('button', { name: 'Mark ready' })
        .click()
      const dialogo = page.getByRole('dialog', { name: /^Mark '.+' ready$/ })
      // The verdict of the plan is in its closed details: open them, read it, and close them again.
      const detalles = dialogo.getByText('Details', { exact: true })
      await detalles.click()
      await expect(
        dialogo.getByText('Clean', { exact: true }).first(),
        'docs-captures: the plan was not shown, clean, before the apply',
      ).toBeVisible()
      await detalles.click()
      await otroEscritorCambiaElItem(page, itemId as string)
      const envio = page.waitForRequest(
        (r) =>
          r.method() === 'POST' &&
          new URL(r.url()).searchParams.get('mode') === 'apply',
      )
      await dialogo.getByRole('button', { name: 'Apply', exact: true }).click()
      await envio
      await expect(dialogo.getByRole('alert')).toBeVisible()
    },
  },
  {
    id: 'templates-readonly',
    path: '/workspace-templates',
    heading: /^Templates$/,
    settle: 800,
    // The state is a member who may read templates and cannot change them: a tenant viewer, signed in
    // through the login form. The demo account is a superadmin, whom the console never asks for a
    // permission, so no change to what whoami reports could make it read-only.
    actor: 'k3-tenant-viewer',
    despues: async (page) => {
      // The page must have loaded its templates, and every action that writes must be refused to this member.
      await esperaTablasCargadas(page)
      // The header and the empty "Your templates" group each offer New template.
      const nuevas = page.getByRole('button', { name: 'New template' })
      await expect(nuevas.first()).toBeVisible()
      for (const nueva of await nuevas.all()) {
        await expect(
          nueva,
          'docs-captures: templates-readonly offers New template to a viewer',
        ).toBeDisabled()
      }
      // The built-ins are folded under a closed disclosure: open it first.
      await page.getByText(/^Built-in templates \(\d+\)$/).click()
      await page
        .getByRole('button', { name: 'Actions', exact: true })
        .first()
        .click()
      for (const accion of ['Edit', 'Duplicate', 'Archive']) {
        await expect(
          page.getByRole('menuitem', { name: accion, exact: true }).first(),
          `docs-captures: templates-readonly offers ${accion} to a viewer`,
        ).toBeDisabled()
      }
      await page.keyboard.press('Escape')
    },
  },
  {
    id: 'workflow-runs-error',
    path: '/automations',
    heading: /^Automations$/,
    settle: 800,
    // A history request failure must show a retryable error rather than an empty
    // history.
    prepara: async (page) => {
      await page.route('**/v1/m/orchestration/**/runs**', async (route) => {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ error: { message: 'upstream unavailable' } }),
        })
      })
    },
  },
  {
    id: 'list-truncated',
    // The partial-list notice over a list the engine serves one page of: the organization's workspaces. People is
    // no longer one: the roster follows every cursor to the end (console/api.ts memberRoster), so a page that says
    // has_more with no cursor is an invalid answer there, and the page shows that error instead.
    path: '/console?tab=scopes',
    heading: /^Administration$/,
    settle: 800,
    prepara: async (page) => {
      await page.route(/\/v1\/workspaces(?:\?|$)/, async (route) => {
        const res = await route.fetch()
        const cuerpo = await res.json()
        cuerpo.has_more = true
        await route.fulfill({ response: res, json: cuerpo })
      })
    },
    despues: async (page) => {
      await expect(
        page.getByText(/^Loaded \d+ rows; there are more$/),
        'docs-captures: list-truncated shows no partial-list notice',
      ).toBeVisible()
    },
  },
  {
    id: 'access-map',
    path: '/access-map',
    settle: 1500,
    heading: /^Access map$/,
  },
  {
    id: 'reach',
    path: '/reach',
    settle: 1500,
    heading: /^Reach$/,
  },
  { id: 'inventory', path: '/inventory', heading: /^Discovered resources$/ },
  {
    id: 'communications-protocol-bindings',
    path: '/communications/protocol-bindings',
    heading: /^Protocol bindings$/,
    // Choose a concrete workspace after the view mounts; All workspaces cannot supply
    // this scope.
    despues: async (page) => {
      const draft = await seedProtocolDraft(page)
      // The switcher requires multiple workspaces; its absence is a seed-data
      // precondition.
      const conmutador = page.getByRole('button', { name: 'All workspaces' })
      // Keep both waiting and clicking within the same error boundary.
      try {
        await conmutador.waitFor({ timeout: 8_000 })
        await conmutador.click()
      } catch {
        throw new Error(
          'docs-captures: could not open the workspace switcher: the product only mounts it ' +
            'with MORE THAN ONE (workspace-switcher.tsx:44). With zero or one it does not exist, and this view ' +
            'cannot choose a scope. It is SEEDING, not a broken selector.',
        )
      }
      // Choose a concrete workspace by excluding All workspaces, rather than by
      // position.
      const alguno = page
        .getByRole('menuitem')
        .filter({ hasNotText: 'All workspaces' })
        .first()
      try {
        await alguno.waitFor({ timeout: 8_000 })
      } catch {
        throw new Error(
          'docs-captures: the switcher offers no concrete workspace, so ' +
            '/communications/protocol-bindings can only show «Select a workspace». It is ' +
            'SEEDING, not a broken selector.',
        )
      }
      await alguno.click()
      await expect(page.locator('main li button').first()).toBeVisible()
      await expect(page.locator('main li button').first()).toContainText(
        'release-readiness',
      )
      return draft
    },
  },
  // Require each communications route to show its own heading rather than login or an
  // authorization error.
  {
    id: 'communications',
    path: '/communications',
    heading: /^Communications$/,
    despues: eligeWorkspaceK3YEspera,
  },
  {
    id: 'communications-inbox',
    path: '/communications/inbox',
    heading: /^Communications inbox$/,
    despues: eligeWorkspaceK3YEspera,
  },
  {
    id: 'communications-new',
    path: '/communications/new',
    heading: /^New channel$/,
    // The form is photographed as a person fills it in: through its own controls, ready to create. A name is what
    // the form requires, and the person who creates the channel is in it already; the harness submits nothing.
    limpia: sueltaElWorkspaceElegido,
    despues: async (page) => {
      // The estate has more than one workspace, and the page asks which one holds the channel.
      await eligeWorkspaceConcretoK3(page)
      await page.getByLabel(/^Name/).fill('Release announcements')
      await page
        .getByLabel(/^Description/)
        .fill('Where a release is announced before it reaches the whole team.')
      await expect(
        page.locator('[data-slot="grant-row"]'),
        'docs-captures: communications-new has no grant to show',
      ).toHaveCount(1)
      await expect(
        page.getByRole('button', { name: 'Create channel' }),
        'docs-captures: the filled form cannot create a channel',
      ).toBeEnabled()
    },
  },
  // Choose a workspace and require the Handoffs tab to be selected.
  {
    id: 'communications-handoffs',
    path: '/communications/handoffs',
    heading: /^Handoffs$/,
    actor: 'k3-tenant-editor',
    despues: async (page) => {
      // Arm the first collection-read witness before choosing a workspace. Missing,
      // denied or unavailable evidence cannot qualify a capture.
      const lectura = page.waitForResponse(
        (r) =>
          r.request().method() === 'GET' &&
          new URL(r.url()).pathname === '/v1/m/sessions/inbox/handoffs',
        { timeout: 20_000 },
      )
      await eligeWorkspaceConcretoK3(page)
      const respuesta = await lectura.catch(() => {
        throw new Error(
          'docs-captures: /communications/handoffs no pidio su coleccion tras elegir workspace; ' +
            'sin lectura no hay testigo y sin testigo no se fotografia.',
        )
      })
      const pedido = new URL(respuesta.url())
      const workspaceId = pedido.searchParams.get('workspace_id') ?? ''
      if (respuesta.status() !== 200) {
        throw new Error(
          `docs-captures: GET /v1/m/sessions/inbox/handoffs contesto ${respuesta.status()} a este ` +
            `actor (workspace ${workspaceId}). Ni un 503 ni un 403 son permiso ni lista vacia.`,
        )
      }
      const cuerpo = (await respuesta.json()) as {
        items?: unknown
        has_more?: unknown
      }
      if (
        !Array.isArray(cuerpo.items) ||
        typeof cuerpo.has_more !== 'boolean'
      ) {
        throw new Error(
          'docs-captures: la coleccion de handoffs contesto 200 sin la forma {items, has_more}.',
        )
      }
      // Resolve the visible workspace name with the collection request principal and
      // headers.
      const propias = await respuesta.request().allHeaders()
      const espacios = await page.request.get('/v1/workspaces', {
        headers: {
          authorization: propias['authorization'] ?? '',
          'x-olivares-tenant': propias['x-olivares-tenant'] ?? '',
        },
      })
      expect(
        espacios.status(),
        'docs-captures: /v1/workspaces con el mismo actor, para nombrar el workspace leido',
      ).toBe(200)
      const lista = (await espacios.json()) as
        | { id: string; name: string }[]
        | { items?: { id: string; name: string }[] }
      const todos = Array.isArray(lista) ? lista : (lista.items ?? [])
      const nombre = todos.find((w) => w.id === workspaceId)?.name ?? ''
      if (!nombre) {
        throw new Error(
          `docs-captures: the workspace ${workspaceId} of the read does not exist for this actor.`,
        )
      }
      await expect(
        page.locator('main').getByText(nombre, { exact: true }).first(),
        `docs-captures: the door does not show the workspace ${nombre} for which it read its collection`,
      ).toBeVisible()
      expect(
        cuerpo.items.length,
        'the member inbox must contain a real offered handoff',
      ).toBeGreaterThan(0)
      const testigo = {
        read: 'GET /v1/m/sessions/inbox/handoffs',
        status: 200,
        workspace_id: workspaceId,
        workspace: nombre,
        state: pedido.searchParams.get('state'),
        limit: pedido.searchParams.get('limit'),
        items: cuerpo.items.length,
        has_more: cuerpo.has_more,
      }
      const pestanna = page.getByRole('tab', { name: 'Handoffs' })
      try {
        await pestanna.waitFor({ timeout: 8_000 })
      } catch {
        throw new Error(
          'docs-captures: /communications/handoffs does not mount the «Handoffs» tab. It is offered ' +
            'under sessions:delivery:read, so this is SEEDING (the actor lacks the permission) ' +
            'or the registry entry stopped opening it.',
        )
      }
      const seleccionada = await pestanna.getAttribute('aria-selected')
      if (seleccionada !== 'true') {
        throw new Error(
          'docs-captures: the /communications/handoffs door opened another tab ' +
            `(aria-selected=${seleccionada}). The capture would show another screen with this id.`,
        )
      }
      // The selected tab must finish loading; its heading alone does not prove a
      // successful collection read.
      try {
        await esperaTablasCargadas(page)
      } catch {
        throw new Error(
          'docs-captures: /communications/handoffs did not finish loading (the table is still aria-busy). ' +
            'If the engine answers 503 to /v1/m/sessions/inbox/handoffs, K3 is not active and the ' +
            'photo would be the table skeleton.',
        )
      }
      // Role locators skip hidden alerts and avoid selector strings that Tailwind might
      // treat as classes.
      const errores = await page
        .locator('[data-slot="data-table"]')
        .getByRole('alert')
        .count()
      if (errores > 0) {
        throw new Error(
          'docs-captures: /communications/handoffs draws an ERROR in its collection (role="alert"). ' +
            'With K3 not activated the engine answers 503: the capture would show the failure, not the door.',
        )
      }
      return testigo
    },
  },
  // The administration capability view requires a tenant admin. A global account cannot
  // submit its scoped access question.
  {
    id: 'communications-administration',
    path: '/communications/administration',
    actor: 'k3-tenant-admin',
    heading: /^Channel administration$/,
    despues: eligeWorkspaceConcretoK3,
  },
  // These routes are mounted outside the feature registry.
  { id: 'settings', path: '/settings', heading: /^General$/ },
  {
    id: 'status-page',
    path: '/status-page',
    heading: /^Olivares AI — Status$/,
  },
  // The page a person reaches while their password is one an administrator typed: a member provisioned with
  // one signs in and lands on it. The form is not submitted.
  {
    id: 'choose-password',
    path: '/choose-password',
    actor: 'k3-tenant-viewer',
    temporaryPassword: true,
    heading: /^Choose your own password$/,
  },
  {
    id: 'sessions',
    path: '/sessions',
    live: true,
    settle: 2500,
    // The hook below switches to the table, whose page heading is "Table".
    heading: /^Table$/,
    // Filter to launched sessions, whose run records supply the metrics shown in the
    // guide.
    despues: async (page) => {
      // The source filter is in the Table tab.
      await page.getByTestId('sessions-list-menu').click()
      await page.getByRole('menuitem', { name: 'Show as table' }).click()
      await page.getByRole('combobox', { name: 'All sources' }).click()
      await page.getByRole('option', { name: 'Launched', exact: true }).click()
      // Blur keyboard focus so the capture does not retain the selector focus ring.
      await page.evaluate(() =>
        (document.activeElement as HTMLElement | null)?.blur(),
      )
    },
  },
  // The session's agents as one lineage in the pinned Agents tab of its side pane. The checkout refactor's Explore
  // subagent starts a general-purpose subagent, which starts another Explore subagent: the engine reads that
  // lineage from the transcripts Claude Code keeps under its configuration home, which the demo stand-in keeps as
  // the real tool does (scripts/demo-tools/demo-tool.py). The deepest agent is chosen, so its card shows under
  // the tree.
  {
    id: 'session-agents-lineage',
    path: '/sessions',
    live: true,
    settle: 2500,
    objetivo: (page) => page.getByTestId('session-lineage'),
    despues: async (page) => {
      await openWorkingFold(page)
      const fila = page
        .getByTestId('rail-row')
        .filter({ hasText: 'Refactor cart totals in checkout' })
        .first()
      const address = await fila.getAttribute('data-address', {
        timeout: 30_000,
      })
      expect(address, 'the rail row of the checkout session').toBeTruthy()
      await page.goto(`/sessions?session=${address}&panel=agents`)
      const lineage = page.getByTestId('session-lineage')
      // Every agent that started another is unfolded from the start (session-lineage.tsx), so the deepest
      // level is drawn once the engine has read the transcripts.
      const deepest = lineage.locator(
        '[data-testid="lineage-node"][aria-level="4"]',
      )
      await expect(
        deepest,
        'the Agents tab draws the session, its subagent and two nested ones: four levels',
      ).toHaveCount(1, { timeout: 60_000 })
      await deepest.click()
      await expect(page.getByTestId('lineage-card')).toBeVisible({
        timeout: 15_000,
      })
      const levels = await lineage
        .locator('[role="treeitem"]')
        .evaluateAll((items) =>
          items.map((item) => Number(item.getAttribute('aria-level'))),
        )
      return {
        lineage_agents: levels.length,
        lineage_levels: Math.max(...levels),
      }
    },
  },
  {
    id: 'capabilities',
    path: '/capabilities',
    heading: /^Extensions$/,
    despues: async (page) => {
      for (const name of ['GitHub', 'Postgres analytics (read-only)', 'Sentry'])
        await expect(
          page.getByRole('article', { name, exact: true }),
        ).toContainText('Run without approval')
    },
  },
  {
    id: 'identity',
    path: '/identity',
    settle: 1500,
    heading: /^People$/,
  },
  { id: 'identities', path: '/identities', heading: /^Identities$/ },
  { id: 'agentRisk', path: '/agent-risk', heading: /^Agent risk$/ },
  { id: 'vault', path: '/vault', heading: /^Vault$/ },
  { id: 'usage', path: '/usage', heading: /^Usage$/ },
  { id: 'operations', path: '/operations', heading: /^Server$/ },
  // The three steps of how-to/install-a-license, framed on the panel each one is about. The demo has no license
  // service, so each one answers the page's one read (GET /v1/console/license) with what the engine documents for
  // a server in that state; the page itself is the product's.
  {
    id: 'activation-key',
    path: ACTIVATION_PATH,
    objetivo: (page) => activationPanel(page).getByRole('heading'),
    prepara: (page) => answerLicense(page),
    despues: async (page) => {
      // The field hides what is typed: the image shows dots, never a key.
      await activationPanel(page)
        .getByLabel('Activation key')
        .fill('OAI-XXXXX-XXXXX-XXXXX-XXXXX-XXXXX')
    },
    // The next card starts 12 px away: the frame ends in the gap, before its edge.
    recorte: (page) => cropTo(page, [activationPanel(page)], 10),
  },
  {
    id: 'activation-progress',
    path: ACTIVATION_PATH,
    // The page asks the server every two seconds, which never leaves the network idle.
    live: true,
    objetivo: (page) => activationPanel(page).getByRole('heading'),
    prepara: (page) =>
      answerLicense(page, {
        edition_switch_available: true,
        edition_switch_status: { phase: 'restarting', edition: 'engineer' },
        key_activation: { edition: 'engineer', state: 'unfinished' },
      }),
    despues: async (page) => {
      await expect(
        page.locator('[data-slot="license-switch-progress"]'),
      ).toBeVisible()
      // The service restarts: from here on the server does not answer.
      await page.unroute(LICENSE_READ)
      await page.route(LICENSE_READ, (route) =>
        route.abort('connectionrefused'),
      )
      await expect(
        page.getByText('Restarting service, reconnecting...'),
      ).toBeVisible()
    },
    recorte: (page) =>
      cropTo(
        page,
        [
          page.locator('[data-slot="license-key-state"]'),
          activationPanel(page),
        ],
        10,
      ),
  },
  {
    id: 'activation-done',
    path: ACTIVATION_PATH,
    objetivo: (page) =>
      page
        .locator('[data-slot="license-facts"]')
        .getByRole('heading', { name: 'Olivares AI Engineer' }),
    prepara: (page) =>
      answerLicense(page, {
        // One build serves every paid edition, and calls itself this; the license decides which one.
        edition: 'enterprise',
        license_edition: 'engineer',
        licensed_edition: 'engineer',
        status: 'valid',
        source: 'data-dir',
        licensee: 'Larkspur Freight',
        renewed_by: 'service',
        active_on_this_server: true,
        key_activation: {
          edition: 'engineer',
          state: 'active',
          next_refresh: new Date(Date.now() + 86_400_000).toISOString(),
        },
      }),
    recorte: (page) =>
      cropTo(
        page,
        [
          page.locator('[data-slot="license-key-state"]'),
          page.locator('[data-slot="license-facts"]'),
        ],
        10,
      ),
  },
  {
    id: 'stored-budgets',
    path: '/stored-budgets',
    heading: /^Budgets$/,
    settle: 1500,
  },
  // The cost page of Olivares AI Business: the month's spend, its trend and what it went to.
  {
    id: 'finops',
    path: '/finops',
    heading: /^Cost & FinOps$/,
    settle: 2000,
  },
  {
    id: 'security',
    path: '/security',
    heading: /^(Security|Posture)$/,
    // The sample estate has one stopped agent, and Security says so first.
    aviso: activeAgentStopBanner,
  },
  {
    id: 'dashboards',
    path: '/dashboards',
    settle: 1000,
    heading: /^Executive overview$/,
  },
  {
    id: 'killswitch',
    path: '/killswitch',
    objetivo: (page) =>
      page
        .getByRole('alert')
        .getByRole('heading', { name: /^[1-9]\d* agent stops? active$/ }),
    aviso: activeAgentStopBanner,
  },
  {
    id: 'claude-policy',
    path: '/claude-policy',
    heading: /^Managed policy$/,
    // The page ends with its two findings: the frame does too.
    recorte: async (page) => {
      const barra = await page.getByRole('banner').boundingBox()
      if (!barra) throw new Error('docs-captures: claude-policy has no bar')
      const marco = await cropTo(page, [
        page.getByRole('banner'),
        page
          .locator('[data-slot="card"]')
          .filter({ hasText: 'Policy drift & posture' })
          .last(),
      ])
      return { ...marco, x: Math.ceil(barra.x), width: Math.floor(barra.width) }
    },
  },
  { id: 'models', path: '/models', heading: /^Models$/ },
  {
    id: 'observability',
    path: '/observability',
    heading: /^Observability & interop$/,
    settle: 800,
    // Frame the live bus counters; absent per-standard health values remain unavailable
    // rather than zero.
    despues: async (page) => {
      // Align the section heading explicitly; partial visibility does not trigger
      // scrollIntoViewIfNeeded.
      const anclaObs = page.getByRole('heading', {
        name: 'Records by source',
      })
      await anclaObs.evaluate((el) => el.scrollIntoView(true))
      // At the scroll limit, the last section cannot always align with the top of the
      // container.
    },
  },
  // The counters section alone: its title, its table and the note below it.
  {
    id: 'observability-counters',
    path: '/observability',
    heading: /^Observability & interop$/,
    settle: 800,
    despues: async (page) => {
      await page
        .getByRole('heading', { name: 'Records by source' })
        .evaluate((el) => el.scrollIntoView(true))
    },
    // The columns the guides name: the two after them, and the line under the table, are the hours of the capture
    // itself. The heading's box is as wide as its card, so the frame ends where the first of those columns starts.
    recorte: async (page) => {
      const ultima = page
        .getByRole('grid')
        .filter({
          has: page.getByRole('columnheader', { name: 'By signal' }),
        })
        .getByRole('row')
        .last()
        .getByRole('gridcell')
        .first()
      const marco = await cropTo(
        page,
        [page.getByRole('heading', { name: 'Records by source' }), ultima],
        16,
      )
      const horas = await page
        .getByRole('columnheader', { name: 'First seen' })
        .boundingBox()
      const fila = await ultima.boundingBox()
      if (!horas || !fila)
        throw new Error('docs-captures: observability-counters has no table')
      return {
        ...marco,
        width: Math.floor(horas.x - marco.x),
        height: Math.floor(fila.y + fila.height - marco.y),
      }
    },
  },
  {
    id: 'knowledge',
    path: '/knowledge',
    settle: 1500,
    heading: /^Knowledge$/,
  },
  { id: 'catalog', path: '/catalog', settle: 1000, heading: /^Catalog$/ },
  {
    id: 'health',
    path: '/health',
    live: true,
    settle: 2500,
    heading: /^Health$/,
  },
  {
    id: 'audit',
    path: '/audit',
    settle: 1000,
    heading: /^Audit ledger$/,
  },
  {
    id: 'compliance',
    path: '/compliance',
    settle: 1000,
    heading: /^Compliance$/,
  },
  { id: 'retention', path: '/retention', settle: 1000, heading: /^Retention$/ },
  {
    id: 'workspace',
    path: '/workspace',
    settle: 1500,
    // The page heading names the page; the selected workspace name is its subtitle.
    heading: /^Workspace overview$/,
    // The workspace switcher requires multiple workspaces; the demo supplies Billing.
    // The sidebar's scope switcher names the organization and lists the workspaces in its menu.
    prepara: async (page) => {
      await page.locator('[data-slot="scope-switcher"]').click()
      await page.getByRole('menuitem', { name: /Billing/i }).click()
    },
  },
  { id: 'evals', path: '/evals', settle: 1000, heading: /^Evals$/ },
  {
    id: 'backups',
    path: '/backups',
    settle: 1000,
    heading: /^Backups$/,
  },
  { id: 'updates', path: '/updates', settle: 1000, heading: /^Updates$/ },
  // Parameterized and first-boot routes use their own setup below.
  // The place is Now in the menu's words and its page says Overview (nav.json places.now).
  { id: 'home', path: '/now', settle: 1000, heading: /^Overview$/ },
  {
    id: 'onboarding',
    path: '/onboarding',
    settle: 1000,
    heading: /^Setup$/,
  },
  {
    id: 'console',
    path: '/console',
    settle: 1000,
    heading: /^Administration$/,
  },
  {
    id: 'sourceDiff',
    path: '/console/sources/diff',
    settle: 1000,
    heading: /^Source diff$/,
    // The state is a comparison of two refs with its changed files. The diff is read live from a running GitHub or
    // GitLab source, which an offline estate does not have: the page then shows its blank form and "A source is
    // required", which passes every other shutter check. This view is held until a source answers (see the held list).
    despues: async (page) => {
      await expect(
        page.getByRole('listbox', { name: 'Changed files' }),
        'docs-captures: sourceDiff shows no diff; the estate has no running Git host source',
      ).toBeVisible({ timeout: 5_000 })
    },
  },
  {
    id: 'permissions',
    path: '/permissions',
    settle: 1000,
    heading: /^Permissions$/,
    // What each role may do and the policies that are on (the gallery's caption). An administrator lands on the
    // Approvals queue, a page of its own whose heading says Approvals; the policies are the page's other section,
    // which `?tab=policies` opens and whose heading says Permissions.
    despues: async (page) => {
      await page.goto(new URL('/permissions?tab=policies', page.url()).href)
    },
  },
  {
    id: 'routine-policies',
    path: '/routine-policies',
    settle: 1000,
    heading: /^Routine policies$/,
  },
  {
    id: 'agentcore-export',
    path: '/agentcore-export',
    settle: 1000,
    heading: /^AgentCore export$/,
  },
  {
    id: 'deploy',
    path: '/deploy',
    settle: 1000,
    heading: /^Deployment$/,
  },
  {
    id: 'git-publication',
    path: '/git-publication',
    settle: 1000,
    heading: /^Git publication$/,
  },
  {
    id: 'work',
    path: '/work',
    settle: 1000,
    live: true,
    heading: /^Work$/,
    // The list stays a skeleton until the live connection opens; a shot before that shows no work.
    despues: async (page) => {
      await expect(page.getByText('Live', { exact: true }).first()).toBeVisible(
        { timeout: 20_000 },
      )
    },
  },
  { id: 'estate', path: '/estate', heading: /^Configured resources$/ },
  {
    id: 'agentops',
    path: '/agentops',
    settle: 1000,
    live: true,
    // /agentops is a second door into Sessions and mounts that screen.
    heading: /^Sessions$/,
  },
  {
    id: 'sessions-cockpit',
    path: '/sessions/cockpit',
    settle: 1000,
    live: true,
    // Olivares AI Engineer: on a Community engine the page keeps its heading and says the
    // edition line; with an Engineer licence it is the grid of the person's sessions.
    heading: /^Cockpit$/,
  },
  {
    // The same page by its conversations: two sessions read and answered side by side.
    id: 'sessions-cockpit-conversations',
    path: '/sessions/cockpit',
    settle: 1500,
    live: true,
    heading: /^Cockpit$/,
    despues: async (page) => {
      await page
        .getByRole('radiogroup', { name: 'Show as' })
        .getByRole('radio', { name: 'Conversations' })
        .click()
      await expect(page.getByTestId('conversation-item').first()).toBeVisible({
        timeout: 30_000,
      })
    },
  },
  {
    id: 'session-schedules',
    path: '/sessions/schedules',
    settle: 1000,
    // Olivares AI Engineer: a person's recurring session schedules, each with the reason its
    // last start was refused on its row.
    heading: /^Session schedules$/,
  },
  // Capture the clean-install AI tools state and its next action.
  {
    id: 'agent-tools',
    path: '/agent-tools',
    heading: /^AI tools$/,
    // The tool rows appear only after the host inventory refresh; before that the page body is empty.
    despues: async (page) => {
      await page
        .getByText('Default sign-in')
        .first()
        .waitFor({ timeout: 20_000 })
    },
  },
  // The API key page is Providers, beside AI tools; the profile, binding and account
  // pages are doors into AI tools.
  {
    id: 'providers',
    path: '/providers',
    settle: 1000,
    heading: /^Providers$/,
  },
  {
    id: 'provider-profiles',
    path: '/provider-profiles',
    settle: 1000,
    heading: /^AI tools$/,
  },
  {
    id: 'provider-bindings',
    path: '/provider-bindings',
    settle: 1000,
    heading: /^AI tools$/,
  },
  {
    id: 'provider-accounts',
    path: '/provider-accounts',
    settle: 1000,
    heading: /^AI tools$/,
  },
  {
    id: 'agent-artifacts',
    path: '/agent-artifacts',
    settle: 1000,
    heading: /^Agent artifacts$/,
  },
  {
    id: 'workspace-templates',
    path: '/workspace-templates',
    settle: 1000,
    heading: /^Templates$/,
  },
  {
    id: 'eventing',
    path: '/eventing',
    settle: 1000,
    heading: /^Webhooks$/,
  },
  {
    id: 'automations',
    path: '/automations',
    settle: 1000,
    heading: /^Automations$/,
  },
  {
    id: 'inference-proxy',
    path: '/inference-proxy',
    settle: 1000,
    heading: /^Inference proxy$/,
  },
  { id: 'alerting', path: '/alerting', settle: 1000, heading: /^Alerting$/ },
  {
    id: 'model-operations',
    path: '/model-operations',
    settle: 1000,
    heading: /^Model operations$/,
  },
  {
    id: 'adoption',
    path: '/adoption',
    settle: 1000,
    heading: /^Adoption$/,
    // Use the telemetry trend for seeded metrics; the demo does not populate
    // organization analytics.
    despues: async (page) => {
      // The lens selector is inside the Trend tab.
      const pestana = page.getByRole('tab', { name: /^Trend$/ })
      try {
        await pestana.waitFor({ timeout: 8_000 })
        await pestana.click()
      } catch {
        throw new Error(
          'docs-captures: no se encontro la pestana `Trend` en /adoption ' +
            '(adoption-view.tsx:95). El selector de lente vive dentro de ella.',
        )
      }
      const selector = page.getByRole('combobox', { name: 'Lens' })
      try {
        await selector.waitFor({ timeout: 8_000 })
        await selector.click()
      } catch {
        throw new Error(
          'docs-captures: could not open the lens selector of /adoption (aria-label `Lens`, ' +
            'adoption-view.tsx:236). If the control changed name, the capture would keep coming out ' +
            'with the `analytics` lens, which is empty BY DESIGN and reads as missing seeding.',
        )
      }
      // Choose the live telemetry lens by its label.
      await page.getByRole('option', { name: /^Per session$/i }).click()
    },
  },
  {
    // Overview shows both lenses by default. Organization analytics stays empty in this
    // demo.
    id: 'adoption-overview',
    path: '/adoption',
    settle: 1000,
    heading: /^Adoption$/,
    // Frame the telemetry acceptance card rather than the empty organization analytics card: pinned just under
    // the page header, then cropped to the card, so the image starts at its title and stops before the
    // official-versus-observed comparison below it.
    despues: async (page) => {
      const tarjeta = tarjetaDeTelemetria(page)
      try {
        await tarjeta.waitFor({ timeout: 8_000 })
      } catch {
        throw new Error(
          'docs-captures: no encuentro la tarjeta `Per session` en /adoption ' +
            '(adoption-view.tsx:109). Sin ella la foto encuadra la tarjeta `analytics`, que esta ' +
            'a cero POR DISENO, y se lee como que el producto no mide la aceptacion.',
        )
      }
      try {
        // The tool table and the token chart render after the tiles; the box is read once they have. The
        // table is found by its Acceptance column, which does not depend on the markup's ARIA roles.
        await tarjeta
          .getByText(/^acceptance$/i)
          .first()
          .waitFor({ timeout: 8_000 })
      } catch {
        throw new Error(
          'adoption-overview: la tarjeta de telemetria viva no mostro su tabla de herramientas: ' +
            'sin ella la tarjeta no esta completa y NO se guarda una imagen a medias',
        )
      }
      await tarjeta.evaluate((el) => {
        // A margin keeps the card clear of the sticky page header whatever its height.
        el.style.scrollMarginTop = '72px'
        el.scrollIntoView({ block: 'start' })
      })
      // The token chart animates in; the box is read after it.
      await page.waitForTimeout(800)
    },
    recorte: async (page) => {
      const caja = await tarjetaDeTelemetria(page).boundingBox()
      const vista = page.viewportSize()
      if (!caja || !vista) {
        throw new Error(
          'adoption-overview: no encuentro la tarjeta de telemetria viva — el recorte no se ' +
            'puede calcular y NO se guarda una imagen a ciegas',
        )
      }
      const y = Math.max(0, Math.round(caja.y - 12))
      const alto = Math.round(caja.height + 24)
      if (y + alto > vista.height) {
        throw new Error(
          `adoption-overview: la tarjeta (${Math.round(caja.height)} px) no cabe bajo la cabecera ` +
            `en una vista de ${vista.height} px: el recorte saldria truncado y NO se guarda`,
        )
      }
      return {
        x: Math.max(0, Math.round(caja.x - 12)),
        y,
        width: Math.round(caja.width + 24),
        height: alto,
      }
    },
  },
  {
    id: 'recordings',
    path: '/recordings',
    settle: 1000,
    heading: /^Recordings$/,
  },
  ...(EXTENSION_ROUTES.some((route) => route.id === 'postureExport')
    ? [
        {
          id: 'posture-export',
          path: '/posture-export',
          settle: 1000,
          heading: /^Posture export$/,
          // Run a posture export before capturing its result.
          despues: async (page: import('@playwright/test').Page) => {
            const boton = page.getByRole('button', { name: 'Export posture' })
            try {
              await boton.waitFor({ timeout: 8_000 })
              await boton.click()
            } catch {
              throw new Error(
                'docs-captures: no se encontro el boton `Export posture` en /posture-export ' +
                  '(i18n `export.action`). Sin el, la captura sale con los filtros vacios y no ensena ' +
                  'lo unico que esta vista tiene que ensenar.',
              )
            }
            // Require the successful export terminal; a failure or missing terminal cannot
            // qualify the capture.
            await esperarExportacionDePostura(page)
          },
        },
      ]
    : []),
  {
    id: 'orchestration',
    path: '/orchestration',
    settle: 1000,
    heading: /^Orchestration$/,
  },
  { id: 'voice', path: '/voice', settle: 1000, heading: /^Voice & realtime$/ },
  {
    id: 'sandbox',
    path: '/sandbox',
    settle: 1000,
    heading: /^Testing sandbox$/,
  },
  {
    id: 'platforms',
    path: '/platforms',
    settle: 1000,
    heading: /^Platforms$/,
  },
  {
    id: 'rate-limits',
    path: '/rate-limits',
    settle: 1000,
    heading: /^Rate Limits$/,
  },
  {
    id: 'attestation',
    path: '/attestation',
    settle: 1000,
    heading: /^Supply-chain attestation$/,
  },
  {
    id: 'api-playground',
    path: '/api-playground',
    settle: 1000,
    heading: /^API playground$/,
    // Send a request before opening History; the tab lists requests made in this
    // session.
    despues: async (page) => {
      // Select the seeded agents endpoint before Send can mount.
      const filtro = page.getByPlaceholder('Filter endpoints…')
      try {
        await filtro.waitFor({ timeout: 8_000 })
        await filtro.fill('/v1/agents')
      } catch {
        throw new Error(
          'docs-captures: no se encontro el filtro de endpoints en /api-playground ' +
            '(i18n `filterPlaceholder`). Sin el, elegir un endpoint entre 765 es a ciegas.',
        )
      }
      // Match the collection endpoint exactly so its detail route cannot make the
      // locator ambiguous.
      const endpoint = page.getByRole('button', {
        name: /^GET\s+\/v1\/agents$/,
      })
      try {
        await endpoint.waitFor({ timeout: 8_000 })
        await endpoint.click()
      } catch {
        throw new Error(
          'docs-captures: could not pick `GET /v1/agents` in the endpoint tree ' +
            '(endpoint-tree.tsx:120). Without a selection there is no request panel and no Send button.',
        )
      }
      const enviar = page.getByRole('button', { name: 'Send' })
      try {
        await enviar.waitFor({ timeout: 8_000 })
        await enviar.click()
      } catch {
        throw new Error(
          'docs-captures: could not send a request in /api-playground (`Send` button, i18n ' +
            '`send`). Without a request there is no history: the `History` tab would come out empty and the ' +
            'capture would not show the function it documents.',
        )
      }
      const pestana = page.getByRole('tab', { name: /^History/ })
      try {
        await pestana.waitFor({ timeout: 8_000 })
        await pestana.click()
      } catch {
        throw new Error(
          'docs-captures: no se encontro la pestana `History` en /api-playground ' +
            '(api-playground-view.tsx:185).',
        )
      }
      // The summary line and the group counts are the size of this release's API: they change with every release.
      await page.evaluate(() => {
        const resumen = /^\d[\d,]* endpoints across \d+ groups/
        for (const el of Array.from(
          document.querySelectorAll<HTMLElement>('main *'),
        ))
          if (el.children.length === 0 && resumen.test(el.textContent ?? ''))
            el.style.visibility = 'hidden'
        for (const el of Array.from(
          document.querySelectorAll<HTMLElement>(
            'nav[aria-label="API endpoints"] button > span:last-child',
          ),
        ))
          if (/^\d+$/.test(el.textContent ?? '')) el.style.visibility = 'hidden'
      })
      await expect(
        page.getByText(/endpoints across/),
        'docs-captures: api-playground still prints the endpoint and route counts',
      ).toBeHidden()
    },
  },
  {
    id: 'logs',
    path: '/logs',
    settle: 1000,
    live: true,
    heading: /^Logs$/,
    // The stream prints the engine's own lines, and some of them name the folders of the machine that took the
    // shot. The viewer's search keeps the access log: one line per API request, with its method, route and status.
    despues: async (page) => {
      await page
        .getByRole('textbox', { name: 'Search in log messages' })
        .fill('api request')
      // The message cell holds the message and its attributes behind a disclosure, so its text is never the bare
      // message: the cell is found by the name it starts with.
      await expect(
        page.getByRole('cell', { name: /^api request/ }).first(),
        'docs-captures: logs shows no access-log line',
      ).toBeVisible()
    },
  },
  // The guide connector list is the Connectors tab. Its named example connectors are
  // seeded before navigation.
  {
    id: 'guias-connectors',
    path: '/console?tab=connectors',
    heading: /^Administration$/,
    settle: 800,
  },
  // Under an AAL3 policy, a password session shows the elevated-authentication notice
  // rather than privileged connector configuration. The demo estate has no such policy
  // and the API cannot raise it from a password session, so `prepara` sets it through
  // the console (aal3-policy.ts) and `limpia` puts it back for the captures after it.
  {
    id: 'guias-config-step-up',
    path: '/console?tab=connectors',
    settle: 800,
    modal: true,
    prepara: async (page) => {
      // The passkey ceremony and the restore after it run inside this test's time.
      test.slow()
      const browser = page.context().browser()
      if (!browser)
        throw new Error('docs-captures: the AAL3 policy needs a browser handle')
      aal3Policy = new Aal3Policy(browser, new URL(page.url()).origin, {
        email: DEMO_EMAIL,
        password: DEMO_PASSWORD,
        tenant: demoTenant,
      })
      await aal3Policy.enable()
    },
    limpia: async () => {
      await aal3Policy?.restore()
      aal3Policy = undefined
    },
    // The target is the assurance panel heading inside Edit connector.
    objetivo: (page) =>
      encabezadoDeDialogo(page, 'Step-up authentication required'),
    despues: async (page) => {
      await page
        .getByRole('row', { name: /claude-code-prod/ })
        .getByRole('button', { name: /^edit$/i })
        .click()
      await page.getByRole('dialog').waitFor({ state: 'visible' })
    },
  },
]

const VIEWS: (typeof A_MANO)[number][] = [
  ...rutasExtraDeCaptura(EXTENSION_ROUTES, A_MANO).map(
    ({ id, path, heading }) => ({
      id,
      path,
      heading: new RegExp(
        `^${heading.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`,
      ),
    }),
  ),
  ...A_MANO,
]

// Use a 1440×900 viewport at scale factor two: the size every published capture has, so a page and its
// neighbors line up. The pixel density preserves small text at the cost of larger PNGs.
// The zone is pinned so a capture does not show where it was taken (Settings prints the viewer's zone).
test.use({
  viewport: { width: 1440, height: 900 },
  deviceScaleFactor: 2,
  trace: 'off',
  timezoneId: 'UTC',
  // A still taken halfway through the sweep of a "Working" label shows a grey block over the word.
  contextOptions: { reducedMotion: 'reduce' },
})

// Require a declared target or heading before capturing a view.
function viewTargetOf(
  page: import('@playwright/test').Page,
  view: (typeof VIEWS)[number],
): import('@playwright/test').Locator {
  if (view.objetivo) return view.objetivo(page)
  if (view.heading) return encabezadoDePagina(page, view.heading)
  throw new Error(
    `${view.id}: la entrada no declara ni \`heading\` ni \`objetivo\``,
  )
}

// The members a view provisioned, to be removed after it, pass or fail.
const provisioned: (() => Promise<void>)[] = []

// The tenant role each provisioned actor signs in with.
const ROL_DEL_ACTOR = {
  'k3-tenant-viewer': 'viewer',
  'k3-tenant-editor': 'editor',
  'k3-tenant-admin': 'admin',
} as const

// README AND DOCS-HOME GALLERY IMAGES. scripts/docs-captures-publications.txt names, for each target id, the repository
// path its WebP pair is published at; this file says which screen each one photographs. The run writes every pair under
// PUBLISH_DIR at that path, and scripts/docs-captures.sh copies it to the repository under PUBLICAR=1. The paths exist
// once, in the .txt: nothing below spells one.
const PUBLISH_DIR = 'playwright-report/docs/publish'

// THE TWO PASSES OF A RUN (scripts/docs-captures.sh). The README and gallery images are taken first, on the
// canonical Larkspur Freight estate alone; every other view after the harness fills the estate to its per-surface
// targets, whose agent stops and extra approval requests would otherwise stand on the README's Overview.
// DOCS_CAPTURE_PASS=publications takes only those images, =estate everything else; unset, a run takes both.
const CAPTURE_PASS = process.env.DOCS_CAPTURE_PASS
const takesPublications = CAPTURE_PASS !== 'estate'
const takesEstate = CAPTURE_PASS !== 'publications'
const ESTATE_PASS_ONLY =
  'the publications pass takes the README and gallery images only'
const THEMES_OF_ESTATE = takesEstate ? (['light', 'dark'] as const) : []
const PUBLISHED_TARGETS = new Map(
  fs
    .readFileSync('../scripts/docs-captures-publications.txt', 'utf8')
    .split('\n')
    .filter((entry) => entry.trim() && !entry.startsWith('#'))
    .map((entry): [string, { edition: string; stem: string }] => {
      const [id, edition, stem] = entry.trim().split(/\s+/)
      return [id, { edition, stem }]
    }),
)

// The browser encodes the WebP: no encoder is needed on the host. A page of its own keeps the page under test (and
// its content security policy) out of it.
async function writeWebp(
  page: import('@playwright/test').Page,
  png: string,
  outPath: string,
) {
  const sheet = await page.context().newPage()
  try {
    const b64 = await sheet.evaluate(async (payload) => {
      const img = new Image()
      img.src = `data:image/png;base64,${payload}`
      await img.decode()
      const canvas = document.createElement('canvas')
      canvas.width = img.naturalWidth
      canvas.height = img.naturalHeight
      canvas.getContext('2d')?.drawImage(img, 0, 0)
      const blob = await new Promise<Blob | null>((r) =>
        canvas.toBlob(r, 'image/webp', 0.86),
      )
      if (!blob || blob.type !== 'image/webp')
        throw new Error('this browser did not encode WebP')
      const bytes = new Uint8Array(await blob.arrayBuffer())
      let binary = ''
      for (let i = 0; i < bytes.length; i += 0x8000)
        binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
      return `${canvas.width}x${canvas.height} ${btoa(binary)}`
    }, fs.readFileSync(png).toString('base64'))
    const [dims, payload] = b64.split(' ')
    expect(dims, `${outPath}: the published size`).toBe('2880x1800')
    fs.mkdirSync(path.dirname(outPath), { recursive: true })
    fs.writeFileSync(outPath, Buffer.from(payload, 'base64'))
  } finally {
    await sheet.close()
  }
}

// The estate's session whose folder the harness edited after the run started (scripts/docs-captures.sh): its Changes
// pane lists the two files. It is the session of the gallery's third image.
const SESSION_WITH_CHANGES: (typeof VIEWS)[number] = {
  id: 'session-changed-files',
  path: '/sessions',
  live: true,
  settle: 2500,
  objetivo: (page) => page.getByTestId('session-narrative'),
  despues: async (page) => {
    // Opening the session, its turn and its Changes pane takes longer than one view's budget.
    test.slow()
    await openWorkingFold(page)
    const fila = page
      .getByTestId('rail-row')
      .filter({ hasText: 'Refactor cart totals in checkout' })
      .first()
    const address = await fila.getAttribute('data-address', {
      timeout: 60_000,
    })
    expect(address, 'the rail row of the checkout session').toBeTruthy()
    await page.goto(`/sessions?session=${address}`)
    await page.getByTestId('session-narrative').waitFor({ timeout: 60_000 })
    // The second turn's edit shows the lines it changed: its recorded call carries the old and new text
    // (scripts/demo-tools/conversations.json), so the image shows a real diff beside the Changes pane, not two
    // file names. The edit is in its turn's work row (a <details> above the reply), which carries the edit glyph.
    const work = page
      .getByTestId('conversation-work')
      .filter({ has: page.locator('[data-glyph="edit"]') })
      .last()
    await expect(work).toBeVisible({ timeout: 60_000 })
    if (!(await work.evaluate((d) => (d as HTMLDetailsElement).open)))
      await work.locator(':scope > summary').click()
    const diff = work.getByTestId('conversation-diff').first()
    await expect(diff).toBeVisible({ timeout: 60_000 })
    await expect(diff.locator('.text-success').first()).toBeVisible()
    await expect(diff.locator('.text-danger').first()).toBeVisible()
    // The context pane shows what the session changed, whichever tab it opened on.
    await page
      .getByTestId('session-context')
      .getByRole('radio', { name: /^Changes/ })
      .click()
    await expect(page.getByTestId('session-changes')).toBeVisible()
    await expect(page.getByText('Reading Git status…')).toHaveCount(0, {
      timeout: 60_000,
    })
    // The end of the conversation, where the button that goes there is not drawn.
    const latest = page.getByRole('button', { name: 'Jump to latest' })
    await expect(async () => {
      if (await latest.isVisible()) await latest.click({ timeout: 1_000 })
      await expect(latest).toBeHidden({ timeout: 1_000 })
    }).toPass({ timeout: 15_000 })
    await expect(diff).toBeInViewport()
  },
}

// Two windows that give the same 2880x1800 image. The larger one holds the whole of a page whose last card the usual
// one would cut.
const WINDOW = { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 }
const LARGE_WINDOW = {
  viewport: { width: 1680, height: 1050 },
  deviceScaleFactor: 2880 / 1680,
}

// Each publication uses a named screen and its checks. The target list records the required edition.
const PUBLICATIONS: {
  id: string
  vista?: (typeof VIEWS)[number]
  window?: typeof WINDOW
}[] = [
  {
    id: 'gallery-01-hero-now',
    vista: VIEWS.find((v) => v.id === 'home'),
  },
  {
    id: 'gallery-02-cockpit',
    vista: VIEWS.find((v) => v.id === 'sessions-cockpit'),
  },
  { id: 'gallery-03-session', vista: SESSION_WITH_CHANGES },
  {
    id: 'gallery-04-ai-tools',
    vista: VIEWS.find((v) => v.id === 'agent-tools'),
    window: LARGE_WINDOW,
  },
  {
    id: 'gallery-05-connect-account',
    vista: {
      id: 'connect-account',
      path: '/agent-tools',
      objetivo: (page) =>
        page
          .getByRole('dialog')
          .getByRole('heading', { name: /Sign in to Claude Code/ }),
      despues: async (page) => {
        await page
          .getByTestId('tool-claude')
          .getByRole('button', { name: /^Sign in\b/ })
          .click()
        const dialog = page.getByRole('dialog', {
          name: /Sign in to Claude Code/,
        })
        // Claude Code has more than one sign-in method, so the dialog waits for a choice.
        await expect(
          dialog.getByRole('radio', { name: 'Claude subscription' }),
        ).toBeChecked()
        await dialog.getByRole('button', { name: 'Continue' }).click()
        await expect(
          dialog.getByRole('link', { name: 'Open the sign-in page' }),
        ).toBeVisible()
        await expect(
          dialog.getByLabel('Code from the sign-in page'),
        ).toBeVisible()
      },
    },
  },
  { id: 'gallery-06-identity', vista: VIEWS.find((v) => v.id === 'identity') },
  {
    id: 'gallery-07-permissions',
    vista: VIEWS.find((v) => v.id === 'permissions'),
  },
  {
    id: 'gallery-08-access-map',
    // The graph, which the page opens from its list, of one folder: the people, their sessions and what each session
    // reads or writes. The whole estate is wider than the window, and its first and last columns would be cut.
    vista: {
      ...VIEWS.find((v) => v.id === 'access-map')!,
      path: '/access-map?view=graph',
      settle: 1000,
      despues: async (page) => {
        const nodes = page.locator('.react-flow__node')
        await expect(nodes.first()).toBeVisible({ timeout: 60_000 })
        const all = await nodes.count()
        await page.getByPlaceholder(/Search origin/).fill('data-pipelines')
        await expect
          .poll(() => nodes.count(), { timeout: 15_000 })
          .toBeLessThan(all)
        const pane = (await page.locator('.react-flow').boundingBox())!
        await expect(async () => {
          for (const node of await nodes.all()) {
            const box = (await node.boundingBox())!
            expect(box.x).toBeGreaterThanOrEqual(pane.x)
            expect(box.x + box.width).toBeLessThanOrEqual(pane.x + pane.width)
          }
        }).toPass({ timeout: 15_000 })
      },
    },
  },
  {
    id: 'gallery-09-budgets-finops',
    vista: VIEWS.find((v) => v.id === 'finops'),
  },
  {
    id: 'gallery-10-audit',
    // What the sessions of one tool left in the record. Unfiltered, the newest entries are the reads this harness makes.
    // Codex: the administrator ran most of its sessions, and Community names only the sessions of the reader.
    vista: {
      ...VIEWS.find((v) => v.id === 'audit')!,
      path: '/audit?tool=codex',
      despues: async (page) =>
        expect(
          page.getByText('Session started', { exact: true }).first(),
        ).toBeVisible({ timeout: 60_000 }),
    },
  },
  {
    id: 'gallery-11-integrations',
    vista: VIEWS.find((v) => v.id === 'capabilities'),
  },
  {
    id: 'gallery-12-executive-overview',
    vista: VIEWS.find((v) => v.id === 'dashboards'),
  },
  {
    id: 'gallery-13-cockpit-parallel',
    vista: VIEWS.find((v) => v.id === 'sessions-cockpit-conversations'),
  },
  {
    id: 'gallery-14-agents-lineage',
    vista: VIEWS.find((v) => v.id === 'session-agents-lineage'),
    window: LARGE_WINDOW,
  },
]

// The title of a view's test; the afterEach below finds the view by it.
const tituloDeVista = (id: string) => `capture ${id}`

// The Sessions screen offers a person who signed in with a password a passkey, once (passkey-offer.tsx). Each person
// the run signs in answers «Not now» the first time, as a person does; the answer is kept with their notices on the
// server, so no later view of the run draws the offer either, and no still carries it.
const passkeyOfferDeclined = new Set<string>()
async function declinePasskeyOffer(
  page: import('@playwright/test').Page,
  email: string,
) {
  if (passkeyOfferDeclined.has(email)) return
  if (new URL(page.url()).pathname.replace(/\/+$/, '') !== '/sessions') return
  const offer = page.getByText(/^Sign in next time with a passkey/)
  const notNow = page
    .locator('div', { has: offer })
    .last()
    .getByRole('button', { name: 'Not now', exact: true })
  // The offer waits for the server's answer on passkeys and for this person's own: give it the time those reads take.
  const shown = await notNow
    .waitFor({ state: 'visible', timeout: 10_000 })
    .then(
      () => true,
      () => false,
    )
  if (shown) {
    const saved = page.waitForResponse(
      (res) =>
        res.request().method() === 'PUT' &&
        res.url().includes('/v1/m/consoleviews/ui-state') &&
        res.ok(),
    )
    await notNow.click()
    await expect(offer).toBeHidden()
    await saved
  }
  passkeyOfferDeclined.add(email)
}

// WHAT A README OR GALLERY IMAGE MAY NEVER SHOW, besides the retired names every published image is checked for
// (NEVER_PUBLISHED in docs-capture-helpers.ts): agents stopped by the estate's filler, two tools' usage limits at one
// copied share, or an Overview whose strip and Needs you section disagree on how much needs the person.
async function assertCleanPublication(
  page: import('@playwright/test').Page,
  id: string,
) {
  const stops = /agent stops? active|\d+ agents? stopped/i
  expect(await textInCapture(page, stops), `${id}: ${stops}`).toEqual([])
  const shares = (
    await page
      .locator('[data-slot="status-bar"] [role="group"]')
      .allInnerTexts()
  ).map((text) => text.replace(/\s+/g, ' ').trim())
  expect(
    new Set(shares).size,
    `${id}: two tools show one copied usage share (${shares.join(' | ')})`,
  ).toBe(shares.length)
  const strip = page.getByTestId('sessions-strip')
  const needs = page.getByTestId('now-needs')
  if ((await strip.count()) > 0 && (await needs.count()) > 0) {
    const said = (await strip.innerText()).match(/(\d+) needs? you/)
    const section = (await needs.locator('h2 + span').innerText()).trim()
    expect(
      said?.[1] ?? '0',
      `${id}: the strip and the Needs you section count the same`,
    ).toBe(section)
  }
}

// One view in both themes, from one page load. `publication` makes it a README or gallery image: the shot is taken
// under the target's own id and then written as WebP at the path docs-captures-publications.txt names.
async function captureView(
  page: import('@playwright/test').Page,
  request: import('@playwright/test').APIRequestContext,
  view: (typeof VIEWS)[number],
  publication?: { id: string; stem: string; edition: string },
) {
  const id = publication?.id ?? view.id
  const connect = id === 'gallery-05-connect-account'
  const origin = connect ? process.env.DOCS_CONNECT_ORIGIN : undefined
  const tenant = connect ? process.env.DOCS_CONNECT_TENANT : demoTenant
  if (connect && (!origin || !tenant))
    throw new Error(
      'The connect-account capture needs its fresh signed-out engine',
    )
  if (connect) await page.emulateMedia({ colorScheme: 'light' })
  const placement =
    publication?.edition ??
    census.edition_paths[view.path as keyof typeof census.edition_paths] ??
    (census.business_paths.includes(view.path) ? 'business' : 'community')
  if (placement !== 'community') {
    const info = await request.get('/v1/server-info')
    expect(info.ok()).toBe(true)
    const { edition, licensed_edition } = await info.json()
    const available = servesPaidCapture(placement, edition, licensed_edition)
    const required =
      placement === 'engineer' ? 'Olivares AI Engineer' : 'Olivares AI Business'
    const reason = `${id} needs a candidate binary serving ${required}`
    if (!available) {
      fs.mkdirSync('playwright-report/docs', { recursive: true })
      fs.writeFileSync(
        path.join('playwright-report', 'docs', `${id}.evidence.json`),
        JSON.stringify({ id, skipped: reason }),
      )
    }
    test.skip(!available, reason)
  }
  await page.addInitScript(
    ([tenant, theme]) => {
      localStorage.setItem(
        'olivares.tenant',
        JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
      )
      localStorage.setItem(
        'olivares.lang',
        JSON.stringify({ state: { lang: 'en' }, version: 0 }),
      )
      // The theme store reads a plain string before first paint.
      localStorage.setItem('olivares.theme', theme)
    },
    [tenant!, connect ? 'system' : 'light'],
  )

  // Use an exact sidebar link for the global account and the ordinary member
  // login for scoped captures.
  const actor = view.actor
    ? await provisionaMiembroK3(page, ROL_DEL_ACTOR[view.actor], view)
    : undefined
  if (actor) provisioned.push(actor.retira)
  const login = page.waitForResponse(
    (response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname === '/v1/auth/login',
  )
  await page.goto(origin ? new URL('/login', origin).href : '/login')
  await page.locator('#email').fill(actor ? actor.email : DEMO_EMAIL)
  await page.locator('#password').fill(actor ? actor.clave : DEMO_PASSWORD)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  const loginResponse = await login
  expect(loginResponse.status()).toBe(200)

  if (actor) {
    // A member login need not mount the global account sidebar; require departure
    // from the login route.
    await page.waitForURL((u) => !u.pathname.startsWith('/login'), {
      timeout: 60_000,
    })
  } else {
    await expect(navReady(page)).toBeVisible({
      timeout: 60_000,
    })
  }

  // The packages of the server recommend olivares-documents, a system package that a capture host does not
  // install: the composer of an installed server does not carry the notice for one that lacks it.
  await page.route('**/v1/server-info', async (route) => {
    const res = await route.fetch()
    const info = (await res.json()) as Record<string, unknown>
    delete info.document_conversion_unavailable
    delete info.document_conversion_unavailable_code
    await route.fulfill({ response: res, json: info })
  })
  // Prepare authenticated state before navigation so it is present when the view
  // mounts.
  if (view.prepara) await view.prepara(page)

  await page.goto(origin ? new URL(view.path, origin).href : view.path)
  await declinePasskeyOffer(page, actor ? actor.email : DEMO_EMAIL)
  // Apply state that requires the mounted view after navigation.
  const testigo = view.despues ? await view.despues(page) : undefined
  if (publication) await assertCleanPublication(page, id)

  for (const theme of ['light', 'dark'] as const) {
    if (theme === 'dark' && connect) {
      // The system theme changes with the dialog open, preserving this pending login.
      await page.emulateMedia({ colorScheme: 'dark' })
      await expect(page.locator('html')).toHaveClass(/dark/)
    } else if (theme === 'dark') {
      // Close a blocking modal, change the theme and reopen it without
      // navigating.
      if (view.modal) {
        await page.keyboard.press('Escape')
        await expect(page.getByRole('dialog')).toBeHidden()
      }
      // Use the theme control so store-driven charts update too: the account
      // menu's Theme submenu. Header-free views use the CSS-class fallback.
      const cuenta = page.getByRole('button', { name: /, Account$/ })
      if ((await cuenta.count()) > 0) {
        await cuenta.click()
        await page
          .getByRole('menuitemradio', { name: 'Dark', exact: true })
          .click()
      } else {
        // This fallback applies to CSS-token views without a theme control. The
        // class and image-hash assertions still verify the change.
        await page.locator('html').evaluate((el) => el.classList.add('dark'))
      }
      await expect(page.locator('html')).toHaveClass(/dark/)
      if (view.modal && view.despues) await view.despues(page)
    }
    // Move the pointer away from captured controls to clear hover state.
    await page.mouse.move(0, 0)
    await tomar(page, {
      id,
      theme,
      ruta: view.path,
      objetivo: viewTargetOf(page, view),
      settle: view.settle,
      live: view.live,
      recorte: view.recorte,
      actor: actor?.procedencia,
      testigo: testigo || undefined,
      aviso: view.aviso,
    })
    if (publication)
      await writeWebp(
        page,
        `playwright-report/docs/${id}-${theme}.png`,
        `${PUBLISH_DIR}/${publication.stem}-${theme}.webp`,
      )
  }
}

test.describe('Docs captures over real seeded data', () => {
  // A view is photographed once the page has gone quiet; the default 30 s runs out on a loaded build host.
  test.describe.configure({ timeout: 180_000 })

  test.skip(
    !demoTenant,
    'DEMO_TENANT not set — run via scripts/docs-captures.sh',
  )

  // A view that changed deployment state cleans up even when its capture failed, so one
  // red view cannot turn every later capture red.
  test.afterEach(async ({ page }, testInfo) => {
    // lower() can outwait a hook's default 30 s budget; a hook killed mid-restore would
    // leave the policy raised and blame the next view. The budget is lower()'s own waits
    // plus margin.
    testInfo.setTimeout(120_000)
    const view =
      VIEWS.find((v) => testInfo.title === tituloDeVista(v.id)) ??
      PUBLICATIONS.find((p) => testInfo.title === tituloDeVista(p.id))?.vista
    if (view) await view.limpia?.(page)
    for (const retira of provisioned.splice(0)) await retira()
    // A renamed test would match no view above and leave the policy raised for the next one.
    expect(
      aal3Policy,
      'docs-captures: a view left the AAL3 policy raised',
    ).toBeUndefined()
  })

  // Capture both themes from one page load; toggle the theme without navigating again.
  if (takesEstate) {
    for (const view of VIEWS) {
      test(tituloDeVista(view.id), async ({ page, request }) => {
        await captureView(page, request, view)
      })
    }
  }

  // The README and docs-home images: the same screens at 1440x900 and scale factor two, as light and dark WebP pairs
  // of 2880x1800.
  test.describe('README and gallery images', () => {
    for (const objetivo of takesPublications ? PUBLICATIONS : [])
      test.describe(() => {
        test.use(objetivo.window ?? WINDOW)
        test(tituloDeVista(objetivo.id), async ({ page, request }) => {
          const target = PUBLISHED_TARGETS.get(objetivo.id)
          expect(
            target,
            `${objetivo.id}: scripts/docs-captures-publications.txt names no path for it`,
          ).toBeTruthy()
          expect(
            objetivo.vista,
            `${objetivo.id}: its capture view must be declared`,
          ).toBeTruthy()
          await captureView(page, request, objetivo.vista!, {
            id: objetivo.id,
            ...target!,
          })
        })
      })
  })

  // Capture the drift overlay while open in both themes.
  for (const theme of THEMES_OF_ESTATE) {
    test(`capture access-map-drift — ${theme}`, async ({ page }) => {
      await page.addInitScript(
        ([tenant, th]) => {
          localStorage.setItem(
            'olivares.tenant',
            JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
          )
          localStorage.setItem(
            'olivares.lang',
            JSON.stringify({ state: { lang: 'en' }, version: 0 }),
          )
          localStorage.setItem('olivares.theme', th)
        },
        [demoTenant, theme],
      )

      await page.goto('/login')
      await page.locator('#email').fill(DEMO_EMAIL)
      await page.locator('#password').fill(DEMO_PASSWORD)
      await page.getByRole('button', { name: /^sign in$/i }).click()
      await expect(navReady(page)).toBeVisible({
        timeout: 60_000,
      })

      await page.goto('/access-map?view=graph')
      await expect(page.locator('.react-flow__node').first()).toBeAttached({
        timeout: 60_000,
      })
      await page.getByRole('button', { name: /permitted vs observed/i }).click()
      // Identify the overlay by its own heading while the page heading remains visible.
      await tomar(page, {
        id: 'access-map-drift',
        theme,
        ruta: '/access-map (overlay drift)',
        objetivo: page.getByRole('complementary').getByRole('heading', {
          level: 2,
          name: 'Worth a look',
          exact: true,
        }),
        settle: 1500,
      })
    })
  }

  // Open each console tab at its address: the strip leaves out a tab that this edition only names.
  const CONSOLE_TABS = [
    { id: 'console-agents', tab: 'agents', trigger: /^agents$/i },
    {
      id: 'console-bindings',
      tab: 'bindings',
      trigger: /^source bindings$/i,
    },
  ]
  for (const theme of THEMES_OF_ESTATE) {
    for (const tab of CONSOLE_TABS) {
      test(`capture ${tab.id} — ${theme}`, async ({ page }) => {
        await page.addInitScript(
          ([tenant, th]) => {
            localStorage.setItem(
              'olivares.tenant',
              JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
            )
            localStorage.setItem(
              'olivares.lang',
              JSON.stringify({ state: { lang: 'en' }, version: 0 }),
            )
            localStorage.setItem('olivares.theme', th)
          },
          [demoTenant, theme],
        )

        await page.goto('/login')
        await page.locator('#email').fill(DEMO_EMAIL)
        await page.locator('#password').fill(DEMO_PASSWORD)
        await page.getByRole('button', { name: /^sign in$/i }).click()
        await expect(navReady(page)).toBeVisible({
          timeout: 60_000,
        })

        await page.goto(`/console?tab=${tab.tab}`)
        // These tabs share a page heading; the selected-tab marker identifies the
        // captured state.
        await tomar(page, {
          id: tab.id,
          theme,
          ruta: `/console (tab ${tab.id})`,
          objetivo: encabezadoDePagina(page, 'Administration'),
          marcadores: [
            page.getByRole('tab', { name: tab.trigger, selected: true }),
          ],
          settle: 1000,
        })
      })
    }
  }

  // These scenes exercise session panels and workspace browsing.
  // Invitation provisioning must satisfy any AAL3 policy; an error page cannot
  // substitute for it.

  // Open a launched session with a run; name missing seed data before attempting a tab
  // that cannot exist.

  async function abreSesionOperada(page: import('@playwright/test').Page) {
    // Launched rows and their Origin values live in the Table tab.
    await page.getByTestId('sessions-list-menu').click()
    await page.getByRole('menuitem', { name: 'Show as table' }).click()
    await esperaTablasCargadas(page)
    // The Live tab is for the person who started the session, while it has not ended: take the
    // administrator's own.
    const fila = page
      .getByRole('row')
      .filter({ hasText: 'Launched' })
      .filter({ hasText: 'Refactor cart totals' })
      .first()
    try {
      await fila.waitFor({ timeout: 8_000 })
    } catch {
      throw new Error(
        'docs-captures: there is no `Launched` session in /agentops. The Live, ' +
          'Governance and Lifecycle tabs only exist with `run` (sessions/session-card.tsx:285-295), ' +
          'so this is a SEEDING gap, not a broken selector.',
      )
    }
    await fila.click()
  }

  const ESCENAS_VIDEO: {
    id: string
    escena: number
    ruta: string
    // Live session streams cannot reach networkidle.
    live?: boolean
    prepara: (page: import('@playwright/test').Page) => Promise<void>
    // Resolve dynamic dialog headings asynchronously through their accessible label.
    objetivo: (
      page: import('@playwright/test').Page,
    ) =>
      | import('@playwright/test').Locator
      | Promise<import('@playwright/test').Locator>
    // The selected-tab marker identifies state within the dialog.
    marcadores?: (
      page: import('@playwright/test').Page,
    ) => import('@playwright/test').Locator[]
  }[] = [
    {
      id: 'video-05-edge-honesty',
      escena: 5,
      ruta: '/access-map',
      objetivo: (page) => encabezadoDePagina(page, 'Access map'),
      prepara: async (page) => {
        await page.goto('/access-map?view=graph')
        // Require a graph edge before capturing the interaction.
        const arista = page.locator('.react-flow__edge').first()
        await expect(arista).toBeAttached({ timeout: 60_000 })
        // A curved SVG edge may miss a bounding-box-center hover. Dispatch the hover
        // events to the edge itself.
        await arista.dispatchEvent('mouseover')
        await arista.dispatchEvent('mouseenter')
      },
    },
    // Choose a launched row with a run: Live, Governance and Lifecycle tabs depend on
    // it.

    {
      id: 'video-07-live',
      live: true,
      escena: 7,
      ruta: '/agentops (session card, tab Live)',
      prepara: async (page) => {
        await page.goto('/agentops')
        await abreSesionOperada(page)
        await page.getByRole('tab', { name: /^live$/i }).click()
      },
      // Resolve the dynamic session heading through the dialog label.
      objetivo: (page) => encabezadoDelDialogoAbierto(page),
      marcadores: (page) => [
        page
          .getByRole('dialog')
          .getByRole('tab', { name: /^live$/i, selected: true }),
      ],
    },
    {
      id: 'video-08-governance',
      live: true,
      escena: 8,
      ruta: '/agentops (session card, tab Governance)',
      prepara: async (page) => {
        await page.goto('/agentops')
        await abreSesionOperada(page)
        await page.getByRole('tab', { name: /^governance$/i }).click()
      },
      // Resolve the dynamic session heading through the dialog label.
      objetivo: (page) => encabezadoDelDialogoAbierto(page),
      marcadores: (page) => [
        page
          .getByRole('dialog')
          .getByRole('tab', { name: /^governance$/i, selected: true }),
      ],
    },
    {
      id: 'video-10-workspace-browser',
      live: true,
      escena: 10,
      ruta: '/agentops (tab Workspaces, Browse files)',
      prepara: async (page) => {
        await page.goto('/agentops')
        await page.getByTestId('sessions-list-menu').click()
        await page.getByRole('menuitem', { name: /^workspaces$/i }).click()
        // Wait for the workspace panel to load before judging whether Browse files is
        // absent.
        await esperaTablasCargadas(page)
        // A folder with a repository of the demo: each row has its Browse files, and the first is the
        // administrator's personal folder.
        const abrir = page
          .getByRole('row')
          .filter({ hasText: 'storefront-web' })
          .getByRole('button', { name: /^browse files$/i })
        try {
          await abrir.waitFor({ timeout: 8_000 })
        } catch {
          throw new Error(
            'docs-captures: the Workspaces tab of /agentops has no «Browse files». ' +
              'The panel is empty (agentops/workspaces-panel.tsx uses `workspaces.empty`), so ' +
              'it is a SEEDING gap, not a broken selector.',
          )
        }
        await abrir.click()
      },
      objetivo: (page) => encabezadoDelDialogoAbierto(page),
    },
  ]
  for (const theme of THEMES_OF_ESTATE) {
    for (const escena of ESCENAS_VIDEO) {
      test(`capture ${escena.id} (guion escena ${escena.escena}) — ${theme}`, async ({
        page,
      }) => {
        // Keep the normal test timeout; increasing it cannot make a sub-pixel graph
        // target actionable.
        await page.addInitScript(
          ([tenant, th]) => {
            localStorage.setItem(
              'olivares.tenant',
              JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
            )
            localStorage.setItem(
              'olivares.lang',
              JSON.stringify({ state: { lang: 'en' }, version: 0 }),
            )
            localStorage.setItem('olivares.theme', th)
          },
          [demoTenant, theme],
        )

        await page.goto('/login')
        await page.locator('#email').fill(DEMO_EMAIL)
        await page.locator('#password').fill(DEMO_PASSWORD)
        await page.getByRole('button', { name: /^sign in$/i }).click()
        await expect(navReady(page)).toBeVisible({ timeout: 60_000 })

        await escena.prepara(page)
        await tomar(page, {
          id: escena.id,
          theme,
          ruta: escena.ruta,
          objetivo: await escena.objetivo(page),
          marcadores: escena.marcadores?.(page),
          settle: 1200,
          live: escena.live,
        })
      })
    }
  }
})

// Capture login without an authenticated session so it cannot redirect to the app.
test.describe('Docs captures — las patas sin autenticar', () => {
  test.skip(!takesEstate, ESTATE_PASS_ONLY)
  test.skip(
    !demoTenant,
    'DEMO_TENANT not set — run via scripts/docs-captures.sh',
  )

  const PUBLICAS: {
    id: string
    path: string
    heading: RegExp
    prepara?: (page: import('@playwright/test').Page) => Promise<void>
  }[] = [
    {
      id: 'login',
      path: '/login',
      heading: /^Sign in$/,
      // An empty field shows the product's placeholder, you@example.com: not an address of the Larkspur cast, the
      // only one a published image may show (scripts/footage/deny-list.txt email-not-demo). The shot is the form
      // as a member of the estate starts to fill it in.
      prepara: async (page) => {
        await page.locator('#email').fill('emma.carter@larkspur.example')
        await page.evaluate(() =>
          (document.activeElement as HTMLElement | null)?.blur(),
        )
      },
    },
    // A valid invitation capture requires its token and authorized provisioning. An
    // AAL3 requirement must be satisfied rather than bypassed.
  ]

  for (const theme of ['light', 'dark'] as const) {
    for (const vista of PUBLICAS) {
      test(`capture ${vista.id} — ${theme}`, async ({ page }) => {
        await page.addInitScript((th) => {
          localStorage.setItem(
            'olivares.lang',
            JSON.stringify({ state: { lang: 'en' }, version: 0 }),
          )
          localStorage.setItem('olivares.theme', th)
        }, theme)

        await page.goto(vista.path)
        // Require the requested path so a sign-in redirect cannot qualify as this
        // public page.
        expect(
          new URL(page.url()).pathname,
          `${vista.id}: the navigation ended on another route — was a session started?`,
        ).toBe(vista.path)
        await vista.prepara?.(page)
        await tomar(page, {
          id: vista.id,
          theme,
          ruta: vista.path,
          objetivo: encabezadoDePagina(page, vista.heading),
        })
      })
    }
  }
})

// Setup uses a separate unseeded engine whose server-info reports setup_required. Skip
// without SETUP_BASE_URL; require both the final path and heading. Keep the literal
// path for registry coverage.
const VISTA_SETUP = {
  id: 'setup',
  path: '/setup',
  heading: /^Create the administrator$/,
}

test.describe('Docs captures — el asistente de primer arranque', () => {
  const setupBase = process.env.SETUP_BASE_URL
  test.skip(!takesEstate, ESTATE_PASS_ONLY)
  test.skip(
    !setupBase,
    'SETUP_BASE_URL not set — run via scripts/docs-captures.sh (needs the UNSEEDED engine)',
  )

  for (const theme of ['light', 'dark'] as const) {
    test(`capture setup — ${theme}`, async ({ page }) => {
      await page.addInitScript((th) => {
        localStorage.setItem(
          'olivares.lang',
          JSON.stringify({ state: { lang: 'en' }, version: 0 }),
        )
        localStorage.setItem('olivares.theme', th)
      }, theme)

      await page.goto(`${setupBase}${VISTA_SETUP.path}`)
      expect(
        new URL(page.url()).pathname,
        'setup: the navigation ended on another route — did the second engine come already installed?',
      ).toBe(VISTA_SETUP.path)
      await tomar(page, {
        id: VISTA_SETUP.id,
        theme,
        ruta: VISTA_SETUP.path,
        objetivo: encabezadoDePagina(page, VISTA_SETUP.heading),
      })
    })
  }
})

// Resolve the recording session ID from the seeded engine and skip without it. The
// viewer heading proves page identity and loading, not the exact backend row. Keep the
// parameterized path literal for registry coverage.
const VISTA_VISOR = { id: 'session-viewer', path: '/session-viewer/$id' }

test.describe('Docs captures — el visor de sesion (ruta parametrica)', () => {
  const sessionId = process.env.DEMO_SESSION_ID
  test.skip(!takesEstate, ESTATE_PASS_ONLY)
  test.skip(
    !sessionId || !demoTenant,
    'DEMO_SESSION_ID not set — run via scripts/docs-captures.sh (resuelve el id del estate sembrado)',
  )

  for (const theme of ['light', 'dark'] as const) {
    test(`capture session-viewer — ${theme}`, async ({ page }) => {
      await page.addInitScript(
        ([tenant, th]) => {
          localStorage.setItem(
            'olivares.tenant',
            JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
          )
          localStorage.setItem(
            'olivares.lang',
            JSON.stringify({ state: { lang: 'en' }, version: 0 }),
          )
          localStorage.setItem('olivares.theme', th)
        },
        [demoTenant, theme],
      )
      await page.goto('/login')
      await page.locator('#email').fill(DEMO_EMAIL)
      await page.locator('#password').fill(DEMO_PASSWORD)
      await page.getByRole('button', { name: /^sign in$/i }).click()
      await expect(navReady(page)).toBeVisible({
        timeout: 60_000,
      })

      const ruta = `/session-viewer/${sessionId}`
      await page.goto(ruta)
      expect(
        new URL(page.url()).pathname,
        `session-viewer: the navigation ended on ${new URL(page.url()).pathname} — does the id no longer exist?`,
      ).toBe(ruta)
      await tomar(page, {
        id: VISTA_VISOR.id,
        theme,
        ruta,
        settle: 1500,
        objetivo: encabezadoDePagina(page, /^Session Recording Viewer$/),
      })
    })
  }
})
