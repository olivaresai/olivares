// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Security area, row 1: the security page shows a fresh install's real posture,
// confinement, sign-in and audit state, from the engine's one read in the person's
// organization.
/// <reference types="node" />
import { existsSync } from 'node:fs'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/intel'
import i18n from 'i18next'
import { formatDateTime } from '@/lib/format'
import { componentEvidenceFixture } from '@/features/attestation/fixtures'
import type { SecurityPosture } from './api'

const get = vi.fn()
const guardrails = vi.fn(() => null)
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    postureApi: {
      ...actual.postureApi,
      get: (...a: unknown[]) => get(...a),
    },
  }
})
const kill = vi.hoisted(() => ({ state: vi.fn(), engage: vi.fn() }))
vi.mock('@/features/killswitch/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/killswitch/api')>()
  return { ...actual, killswitchApi: { ...actual.killswitchApi, ...kill } }
})
const evidence = vi.hoisted(() => vi.fn())
vi.mock('@/features/attestation/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/attestation/api')>()
  return {
    ...actual,
    attestationApi: { ...actual.attestationApi, components: evidence },
  }
})
const held = vi.hoisted(() => ({
  engineer: false,
  resolved: true,
  slot: 'fixture' as 'fixture' | 'build' | 'empty',
}))
vi.mock('@/lib/hooks/use-server-info', async (load) => ({
  ...(await load<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => ({
    isSuccess: held.resolved,
    data: held.resolved
      ? {
          edition: held.engineer ? 'enterprise' : 'community',
          licensed_edition: held.engineer ? 'engineer' : 'community',
        }
      : undefined,
  }),
}))
vi.mock('@/features/edition-slots', async (load) => {
  const actual = await load<typeof import('@/features/edition-slots')>()
  return {
    ...actual,
    EDITION_SLOTS: {
      ...actual.EDITION_SLOTS,
      get postureGuardrails() {
        if (held.slot === 'build') return actual.EDITION_SLOTS.postureGuardrails
        return held.slot === 'fixture' ? guardrails : undefined
      },
    },
  }
})

const { PostureCard } = await import('./posture-card')
const { VIEWS } = await import('./views')
const { FEATURE_VIEWS } = await import('@/features/registry')

/** What a fresh Community install answers: native only, password sign-in, a ledger
 * with a few links and nothing attested yet. */
const fresh = (): SecurityPosture => ({
  confinement: {
    default: 'native',
    available: ['native'],
    folder: { mode: 'landlock', abi: 4, reason: '' },
    launches_refused: false,
    ceilings: { state: 'applied', reason: '' },
    mounts: { state: 'given', reason: '', remedy: '' },
    process_view: { state: 'given', reason: '', remedy: '' },
  },
  sign_in: {
    sso_configured: false,
    sso_required: false,
    sso_required_saved: false,
    admin_step_up: 'none',
    admin_step_up_default: true,
    admin_step_up_asks: 'none',
  },
  audit: {
    ok: true,
    chain_ok: true,
    checked: 7,
    checkpoint_status: 'pending',
    checkpoints: 0,
    latest_attested_seq: 0,
  },
  // A Community node: the agent hooks and the MCP gate enforce here, the proxy and the
  // A2A gate belong to editions it does not run. The blocks are the records the engine
  // writes: the Claude Code hook targets the tool-use id and names the tool apart, a
  // Codex refusal is an evidence claim that names no tool, the MCP gate targets the tool.
  enforcement: {
    points: [
      { id: 'claude_code_hook', state: 'on', blocks_today: 2 },
      { id: 'codex_hook', state: 'on', blocks_today: 1 },
      { id: 'grok_hook', state: 'off', blocks_today: 0 },
      { id: 'inference_proxy', state: 'not_in_edition', edition: 'engineer' },
      { id: 'mcp_gate', state: 'off', blocks_today: 1 },
      { id: 'a2a_gate', state: 'not_in_edition', edition: 'business' },
    ],
    points_on: 2,
    blocks_today: 4,
    uncounted_points: [],
    since: '2026-11-16T00:00:00Z',
    recent_blocks: [
      {
        point: 'claude_code_hook',
        action: 'hook.tool.deny',
        actor: 'avery@acme.io',
        target_kind: 'claude.tool.use',
        target_id: 'toolu_01HookWrite',
        tool: 'Write',
        occurred_at: '2026-11-16T09:12:00Z',
        seq: 41,
      },
      {
        point: 'codex_hook',
        action: 'codex.hook.deny.claim',
        actor: 'codex-agent',
        target_kind: 'core.evidence_operation',
        target_id: 'op-5f1c',
        tool: '',
        occurred_at: '2026-11-16T08:40:00Z',
        seq: 39,
      },
      {
        point: 'mcp_gate',
        action: 'mcp.tool.deny',
        actor: 'ci-agent',
        target_kind: 'mcp.tool',
        target_id: 'github.delete_repo',
        tool: 'github.delete_repo',
        occurred_at: '2026-11-16T08:02:00Z',
        seq: 37,
      },
    ],
  },
})

const auditor = (permission: string) =>
  permission === 'audit:read' || permission === 'security:finding:read'

function mount(can: (permission: string) => boolean = auditor) {
  return renderWithProviders(<PostureCard />, {
    auth: { activeTenant: 't1', can },
  })
}

/** The page once the engine answered. */
async function loaded(): Promise<HTMLElement> {
  await screen.findByText('What holds every session')
  return screen.getByRole('region', { name: 'Posture' })
}

/** One thing that holds a session, found by its name. */
const wall = (name: string) => screen.getByText(name).closest('li')!

beforeEach(async () => {
  await i18n.changeLanguage('en')
  get.mockReset().mockResolvedValue(fresh())
  guardrails.mockReset()
  kill.state.mockReset()
  kill.engage.mockReset()
  evidence.mockReset()
  held.engineer = false
  held.resolved = true
  held.slot = 'fixture'
})

describe('the security posture', () => {
  it('shows a fresh install: folder confinement, password sign-in, an intact ledger', async () => {
    mount()
    const posture = await loaded()
    const walls = within(wall('Its own folder'))
    expect(walls.getByText('On')).toBeVisible()
    expect(
      within(posture).getByText(/confined to their own folder \(Landlock\)/),
    ).toBeVisible()
    expect(
      within(posture).getByText(/No container runtime was found/),
    ).toBeVisible()
    expect(within(posture).getByText('Sign-in')).toBeVisible()
    expect(
      within(posture).getByText(
        'People sign in with a password. Administrative changes ask for nothing more.',
      ),
    ).toBeVisible()
    expect(within(posture).getByText('Signed record')).toBeVisible()
    expect(within(posture).getByText('Intact')).toBeVisible()
    expect(
      within(posture).getByText(/its 7 events; no signed checkpoint/),
    ).toBeVisible()
    expect(get).toHaveBeenCalledWith(expect.objectContaining({ tenant: 't1' }))
  })

  it('says containers where the node has a container runtime, and step-up when asked', async () => {
    const p = fresh()
    p.confinement = {
      ...p.confinement!,
      available: ['native', 'container'],
    }
    p.sign_in = {
      ...p.sign_in,
      sso_configured: true,
      sso_required: true,
      sso_required_saved: true,
      admin_step_up: 'passkey',
      admin_step_up_default: false,
      admin_step_up_asks: 'passkey',
    }
    get.mockResolvedValue(p)
    mount()
    await loaded()
    expect(
      within(wall('A container of its own')).getByText('When a session asks'),
    ).toBeVisible()
    expect(
      screen.getByText(
        'People your identity provider serves must sign in through it. Administrative changes ask for a passkey again.',
      ),
    ).toBeVisible()
  })

  it('says sessions cannot start on a node without Landlock, with the reason', async () => {
    const p = fresh()
    p.confinement = {
      ...p.confinement!,
      folder: {
        mode: 'none',
        abi: 0,
        reason: 'this Linux kernel has no Landlock',
      },
      launches_refused: true,
    }
    get.mockResolvedValue(p)
    mount()
    expect(await screen.findByText('Sessions blocked')).toBeVisible()
    expect(
      screen.getByText(/Sessions cannot start here: this Linux kernel has no/),
    ).toBeVisible()
  })

  it.each([
    [
      'refused' as const,
      /refuses the read-only mounts of a session \(permission denied\), so Landlock alone/,
    ],
    [
      'unanswered' as const,
      /could not try the read-only mounts of a session \(permission denied\): no session starts/,
    ],
  ])('says when the read-only mounts are %s', async (state, sentence) => {
    const p = fresh()
    p.confinement = {
      ...p.confinement!,
      mounts: {
        state,
        reason: 'permission denied',
        remedy: 'load the profile',
      },
    }
    get.mockResolvedValue(p)
    mount()
    expect(await screen.findByText(sentence)).toBeVisible()
    expect(screen.getByText('To allow it: load the profile.')).toBeVisible()
  })

  it('says that a second person stops sessions here, and one setting once', async () => {
    const p = fresh()
    const refused = {
      state: 'refused' as const,
      reason: 'permission denied',
      remedy: 'load the profile',
    }
    p.confinement = {
      ...p.confinement!,
      mounts: refused,
      process_view: refused,
    }
    get.mockResolvedValue(p)
    mount()
    expect(
      await screen.findByText(
        /no view of only its own processes \(permission denied\): with two or more people on this server/,
      ),
    ).toBeVisible()
    expect(screen.getAllByText('To allow it: load the profile.')).toHaveLength(
      1,
    )
    expect(
      within(wall('Its own processes')).getByText('Refused by this host'),
    ).toBeVisible()
  })

  it('says sessions run under their memory and task ceilings', async () => {
    mount()
    const posture = await loaded()
    expect(within(posture).getByText('Session ceilings')).toBeVisible()
    expect(within(posture).getByText('Applied')).toBeVisible()
    expect(
      within(posture).getByText(/in a systemd scope of its own/),
    ).toBeVisible()
  })

  it('says sessions run without their ceilings, with the reason', async () => {
    const p = fresh()
    p.confinement = {
      ...p.confinement!,
      ceilings: {
        state: 'missing',
        reason: "the engine's user has no user manager (no runtime directory)",
      },
    }
    get.mockResolvedValue(p)
    mount()
    expect(await screen.findByText('Missing')).toBeVisible()
    expect(
      screen.getByText(
        /without their memory and task ceilings on this host: the engine's user has no user manager/,
      ),
    ).toBeVisible()
  })

  it('says the ceilings are not known before the engine checked them', async () => {
    const p = fresh()
    p.confinement = {
      ...p.confinement!,
      ceilings: { state: 'unknown', reason: '' },
    }
    get.mockResolvedValue(p)
    mount()
    expect(await screen.findByText('Not known')).toBeVisible()
    expect(screen.getByText(/has not checked yet/)).toBeVisible()
  })

  it('says a saved require-SSO this build does not enforce is not enforced', async () => {
    const p = fresh()
    p.sign_in = { ...p.sign_in, sso_configured: true, sso_required_saved: true }
    get.mockResolvedValue(p)
    mount()
    expect(
      await screen.findByText(/this build does not enforce it/),
    ).toBeVisible()
  })

  it('says the default step-up asks a passkey holder for the passkey', async () => {
    const p = fresh()
    p.sign_in = { ...p.sign_in, admin_step_up_asks: 'passkey' }
    get.mockResolvedValue(p)
    mount()
    expect(
      await screen.findByText(/Administrative changes ask for a passkey again/),
    ).toBeVisible()
    expect(screen.getByText('Step-up')).toBeVisible()
  })

  it('says it does not know a confinement the engine was not told', async () => {
    get.mockResolvedValue({ ...fresh(), confinement: null })
    mount()
    expect(await screen.findByText(/confine a session in/)).toBeVisible()
    expect(screen.queryByText('Its own folder')).toBeNull()
  })

  // The engine reports these five and no more: the card names nothing else, and a check the
  // engine has not made is left out rather than guessed.
  it('names only what the engine reported about this server', async () => {
    const p = fresh()
    const unasked = { state: 'unknown' as const, reason: '', remedy: '' }
    p.confinement = {
      ...p.confinement!,
      mounts: unasked,
      process_view: unasked,
    }
    get.mockResolvedValue(p)
    mount()
    const posture = await loaded()
    expect(wall('Its own folder')).toBeVisible()
    expect(within(posture).queryByText('Files it may not change')).toBeNull()
    expect(within(posture).queryByText('Its own processes')).toBeNull()
    expect(posture).not.toHaveTextContent(/seccomp|SELinux|system call/i)
  })

  it('says a ledger that does not verify is broken', async () => {
    const p = fresh()
    p.audit = { ...p.audit!, ok: false, checkpoint_status: 'failed' }
    get.mockResolvedValue(p)
    mount()
    expect(await screen.findByText('Broken')).toBeVisible()
    expect(screen.getByText(/does not verify/)).toBeVisible()
  })

  // The key service that holds the checkpoint key did not answer: the ledger is not broken.
  it('does not call broken a ledger whose checkpoints nobody could verify', async () => {
    get.mockResolvedValue({ ...fresh(), audit: null })
    mount()
    expect(
      await screen.findByText(/whether its audit ledger holds/),
    ).toBeVisible()
    expect(screen.queryByText('Broken')).toBeNull()
  })

  it('reads an answer without its sections as not known, and does not throw', async () => {
    // The list envelope a mocked read answers by default: no section of a posture.
    get.mockResolvedValue({ items: [], has_more: false })
    mount()
    const posture = await loaded()
    expect(
      within(posture).getByText('This node has not said how people sign in.'),
    ).toBeVisible()
    expect(
      within(posture).getByText(/whether its audit ledger holds/),
    ).toBeVisible()
    expect(within(posture).getByText(/confine a session in/)).toBeVisible()
    expect(
      within(posture).getByText(/enforcement points it runs/),
    ).toBeVisible()
    expect(within(posture).getAllByText('Not known').length).toBeGreaterThan(2)
  })

  it('reads a malformed section as not known, and the others as told', async () => {
    get.mockResolvedValue({ ...fresh(), sign_in: 'password', audit: {} })
    mount()
    expect(
      await screen.findByText('This node has not said how people sign in.'),
    ).toBeVisible()
    expect(screen.getByText(/whether its audit ledger holds/)).toBeVisible()
    expect(wall('Its own folder')).toBeVisible()
  })
})

// The kill switch stands beside what holds a session, for the person whose page it is.
describe('the kill switch in the overview', () => {
  const admin = (permission: string) =>
    permission === 'audit:read' || permission === 'governance:killswitch:admin'

  it('shows its state and stops nothing before the one confirmation', async () => {
    const user = userEvent.setup()
    kill.state.mockResolvedValue({ estate_stopped: false, active: [] })
    kill.engage.mockResolvedValue({ id: 'ks-1', revoked_approvals: 0 })
    mount(admin)
    expect(
      await screen.findByRole('region', { name: 'Nothing is stopped' }),
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Stop all agents' }))
    expect(kill.engage).not.toHaveBeenCalled()
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Stop all agents' }),
    )
    await waitFor(() => expect(kill.engage).toHaveBeenCalledTimes(1))
    expect(kill.engage.mock.calls[0]).toEqual([
      expect.objectContaining({ scope_kind: 'estate' }),
      { tenant: 't1' },
    ])
  })

  it('offers the stop while the posture cannot be read', async () => {
    get.mockRejectedValue(new Error('offline'))
    kill.state.mockRejectedValue(new Error('offline'))
    mount(admin)
    expect(
      await screen.findByRole('button', { name: 'Stop all agents' }),
    ).toBeEnabled()
  })

  it('leads to starting again once all is stopped', async () => {
    kill.state.mockResolvedValue({
      estate_stopped: true,
      active: [
        {
          id: 'ks-1',
          scope_kind: 'estate',
          status: 'active',
          engaged_at: '2026-11-16T09:12:00Z',
          engaged_by: 'user:u-1',
          revoked_approvals: 0,
        },
      ],
    })
    mount(admin)
    expect(
      await screen.findByRole('link', { name: 'Ask to start again' }),
    ).toHaveAttribute('href', '/killswitch')
    expect(screen.queryByRole('button', { name: 'Stop all agents' })).toBeNull()
  })

  it('is not drawn for a person whose kill switch page does not open', async () => {
    mount()
    await loaded()
    expect(screen.queryByText('Kill switch')).toBeNull()
    expect(kill.state).not.toHaveBeenCalled()
  })
})

describe('what is installed', () => {
  const reader = (permission: string) =>
    permission === 'audit:read' ||
    permission === 'observability:attestation:read'

  it("says the engine's verdict and counts each kind of part", async () => {
    evidence.mockResolvedValue(componentEvidenceFixture)
    mount(reader)
    const title = await screen.findByRole('heading', {
      name: 'What is installed',
    })
    const card = title.closest('[data-slot="card"]') as HTMLElement
    expect(card).toHaveTextContent('Olivares AI v-test')
    expect(card).toHaveTextContent('Not verifiable')
    expect(card).toHaveTextContent('1 AI tool')
    expect(card).toHaveTextContent('0 of 1 verified')
    expect(
      within(card).getByRole('link', { name: 'See the evidence' }),
    ).toHaveAttribute('href', '/attestation')
  })

  it('draws nothing where the evidence page does not open', async () => {
    mount()
    await loaded()
    expect(screen.queryByText('What is installed')).toBeNull()
    expect(evidence).not.toHaveBeenCalled()
  })
})

/** One cell of the figures strip, found by its label. */
async function figure(label: string): Promise<HTMLElement> {
  const figures = await screen.findByRole('group', {
    name: 'Posture figures',
  })
  return within(figures)
    .getByText(label)
    .closest('[data-slot="figure"]') as HTMLElement
}

// The figures strip (blocks today, enforcement points on, guardrails on).
describe('the posture figures', () => {
  it('leads with the blocks of today, the points on and where guardrails live', async () => {
    mount()
    const blocks = await figure('Blocks today')
    expect(blocks).toHaveTextContent('4')
    // It names what it counts, and a complete total says nothing partial.
    expect(blocks).toHaveTextContent(
      'From Claude Code hook, Codex hook, Grok Build hook, and MCP gate, since midnight UTC',
    )
    expect(blocks).not.toHaveTextContent('Partial')
    expect(await figure('Enforcement points on')).toHaveTextContent('2 of 6')
    // Community holds no guardrails: it says where they are and reads nothing for them.
    const guards = await figure('Guardrails on')
    expect(guards).toHaveTextContent('Engineer')
    expect(guards).toHaveTextContent('Part of Olivares AI Engineer')
    expect(guardrails).not.toHaveBeenCalled()
  })

  // The engine omits a point's count when it could not measure it (blocks_today is
  // omitempty on the Go type): it never writes null there.
  it('marks a point without a measured count as partial', async () => {
    const p = fresh()
    p.enforcement!.points[3] = { id: 'inference_proxy', state: 'on' }
    p.enforcement!.points_on = 3
    p.enforcement!.uncounted_points = ['inference_proxy']
    get.mockResolvedValue(p)
    mount()
    const blocks = await figure('Blocks today')
    expect(blocks).toHaveTextContent('Partial: no count from Inference proxy.')
    expect(blocks).toHaveTextContent('From Claude Code hook')
  })

  it.each(['empty', 'build', 'fixture'] as const)(
    'sends no guardrails request while the licence is unresolved (%s edition slot)',
    async (slot) => {
      held.slot = slot
      held.resolved = false
      const { http } = await import('@/lib/api/client')
      const transport = vi.spyOn(http, 'get')
      try {
        mount()
        const guards = await figure('Guardrails on')
        expect(guards).toBeVisible()
        expect(guards.textContent).toBe(
          'Guardrails onEngineerPart of Olivares AI Engineer',
        )
        expect(guardrails).not.toHaveBeenCalled()
        expect(transport.mock.calls.map(([path]) => path)).not.toContain(
          '/v1/m/security/enforcement',
        )
      } finally {
        transport.mockRestore()
      }
    },
  )

  it('shows the static edition notice when the build has no Engineer slot', async () => {
    held.engineer = true
    held.slot = 'empty'
    mount()
    expect((await figure('Guardrails on')).textContent).toBe(
      'Guardrails onEngineerPart of Olivares AI Engineer',
    )
  })

  it('says it does not know the points or the blocks the engine was not told', async () => {
    get.mockResolvedValue({ ...fresh(), enforcement: null })
    mount()
    expect(await figure('Blocks today')).toHaveTextContent('Not known')
    expect(await figure('Enforcement points on')).toHaveTextContent('Not known')
    expect(
      screen.getByText(
        'This node has not said which enforcement points it runs.',
      ),
    ).toBeVisible()
  })
})

// The split: enforcement points with their state beside the recent blocks.
describe('enforcement points and recent blocks', () => {
  it('lists the points with their state and the blocks of today', async () => {
    mount()
    const list = await screen.findByRole('region', {
      name: 'Enforcement points',
    })
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(6)
    expect(rows[0]).toHaveTextContent('Claude Code hook')
    expect(rows[0]).toHaveTextContent('On')
    expect(rows[0]).toHaveTextContent('2 blocks today')
    expect(rows[1]).toHaveTextContent('Codex hook')
    expect(rows[1]).toHaveTextContent('1 block today')
    expect(rows[2]).toHaveTextContent('Grok Build hook')
    expect(rows[2]).toHaveTextContent('Off')
    expect(rows[2]).toHaveTextContent('0 blocks today')
    expect(rows[3]).toHaveTextContent('Inference proxy')
    expect(rows[3]).toHaveTextContent('Part of Olivares AI Engineer')
    expect(rows[3]).not.toHaveTextContent(/blocks? today/)
    expect(rows[4]).toHaveTextContent('MCP gate')
    expect(rows[4]).toHaveTextContent('Off')
    expect(rows[4]).toHaveTextContent('1 block today')
    expect(rows[5]).toHaveTextContent('A2A gate')
    expect(rows[5]).toHaveTextContent('Part of Olivares AI Business')
  })

  // Review finding 5: the row shows what was refused, never the hook's tool-use id.
  it('lists the latest blocks, newest first, naming the point, the tool and who', async () => {
    mount()
    const recent = await screen.findByRole('region', { name: 'Recent blocks' })
    const rows = within(recent).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(rows[0]).toHaveTextContent('Write')
    expect(rows[0]).not.toHaveTextContent('toolu_')
    expect(rows[0]).toHaveTextContent('Claude Code hook')
    expect(rows[0]).toHaveTextContent('avery@acme.io')
    expect(rows[0]).toHaveTextContent(formatDateTime('2026-11-16T09:12:00Z'))
    // A Codex refusal's record names no tool: it says so, and never shows the operation id.
    expect(rows[1]).toHaveTextContent('A tool call the record does not name')
    expect(rows[1]).not.toHaveTextContent('op-5f1c')
    expect(rows[1]).toHaveTextContent('Codex hook')
    expect(rows[2]).toHaveTextContent('github.delete_repo')
    expect(rows[2]).toHaveTextContent('MCP gate')
  })

  it('says when no block is recorded', async () => {
    const p = fresh()
    p.enforcement = { ...p.enforcement!, blocks_today: 0, recent_blocks: [] }
    get.mockResolvedValue(p)
    mount()
    const recent = await screen.findByRole('region', { name: 'Recent blocks' })
    expect(within(recent).getByText('No blocks recorded.')).toBeVisible()
  })
})

describe('where the posture page lives', () => {
  // CONCEPT.md §1.3: Seguridad › Postura is /security, Community. The Engineer security
  // folder answers /security where the tree holds it (this page yields to it, `yieldsTo`);
  // the export withholds that folder, and there this page is /security.
  it('declares /security, yielding it to the Engineer security page', () => {
    expect(VIEWS).toHaveLength(1)
    expect(VIEWS[0]).toMatchObject({
      id: 'securityPosture',
      path: '/security',
      permission: 'audit:read',
      yieldsTo: 'security',
    })
  })

  it('answers /security exactly where the Engineer page is absent', () => {
    const engineer = existsSync('src/features/security/edition-views.tsx')
    const onSecurity = FEATURE_VIEWS.filter((v) => v.path === '/security')
    expect(onSecurity.map((v) => v.id)).toEqual([
      engineer ? 'security' : 'securityPosture',
    ])
  })
})
