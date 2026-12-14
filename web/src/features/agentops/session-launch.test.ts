// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeEach, describe, expect, it, vi } from 'vitest'

const ops = vi.hoisted(() => ({
  resolveProfile: vi.fn(),
  previewProfile: vi.fn(),
  listProfiles: vi.fn(),
  createProfile: vi.fn(),
  listWorkspaces: vi.fn(),
  createWorkspace: vi.fn(),
  createRun: vi.fn(),
  getRun: vi.fn(),
  input: vi.fn(),
  inputText: vi.fn(),
  queueAdd: vi.fn(),
}))
const http = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  delete: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', () => ({ agentOpsApi: ops }))
vi.mock('@/lib/api', () => ({ http }))

import { ApiError } from '@/lib/api/errors'
import { sentTurnsOf, useSentTurns } from '@/features/sessions/sent-turns'
import { useSessionStore } from '@/stores/session'
import {
  DEFAULT_PERMISSION,
  launchSession,
  needsApproval,
  PERMISSION_CHOICES,
  type QuickLaunch,
  type SessionLaunch,
} from './session-launch'

// A launch under an authority that holds: these tests are about what it sends, and
// that every request carries it.
const launchAuthority = {
  tenant: 'tenant-a',
  signal: new AbortController().signal,
  dispatchGuard: () => {},
}
const launch = (l: SessionLaunch) => launchSession(l, launchAuthority)
/** The quick form's launch: its choices and the first message it was asked. */
const startSession = ({ prompt, ...quick }: QuickLaunch & { prompt: string }) =>
  launch({ quick, message: prompt })

beforeEach(() => {
  vi.clearAllMocks()
  useSentTurns.setState({ byRun: {} })
  ops.resolveProfile.mockResolvedValue({
    profile: { profile_ref: 'ppf_new', driver: 'claude', state: 'active' },
    reason: 'own_login',
    created: false,
  })
  ops.listWorkspaces.mockResolvedValue({ items: [] })
  ops.createWorkspace.mockImplementation((b) =>
    Promise.resolve({ workspace_ref: 'ws_1', state: 'active', ...b }),
  )
  ops.createRun.mockResolvedValue({ run_ref: 'run_1', provider_driver: '' })
  ops.input.mockResolvedValue({ accepted: true })
  ops.inputText.mockResolvedValue({ accepted: true })
})

describe('the first-hour launch', () => {
  it.each([
    { speed: { fastMode: true }, field: 'fast_mode', value: true },
    { speed: { fastMode: false }, field: 'fast_mode', value: false },
    {
      speed: { serviceTier: 'priority' },
      field: 'service_tier',
      value: 'priority',
    },
  ])(
    'sends explicit quick-launch $field=$value',
    async ({ speed, field, value }) => {
      await startSession({
        driver: field === 'service_tier' ? 'codex' : 'claude',
        folder: '',
        permission: 'ask',
        prompt: '',
        ...speed,
      })
      expect(ops.createRun).toHaveBeenCalledWith(
        expect.objectContaining({ [field]: value }),
        launchAuthority,
      )
    },
  )
  it('sends the node chosen by Run on', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      permission: 'ask',
      prompt: '',
      runOn: 'node-remote',
    })
    expect(ops.createRun).toHaveBeenCalledWith(
      expect.objectContaining({ run_on: 'node-remote' }),
      launchAuthority,
    )
  })

  it('asks the engine for a new folder of its own when the person chose one', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      newFolder: true,
      permission: 'ask',
      prompt: '',
    })
    expect(ops.createRun).toHaveBeenCalledWith(
      expect.objectContaining({ new_folder: true, workspace_ref: '' }),
      launchAuthority,
    )
  })

  it('leaves a launch that names no folder to the engine, which starts it in «My files»', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      permission: 'ask',
      prompt: '',
    })
    expect(ops.createRun.mock.calls[0][0]).not.toHaveProperty('new_folder')
  })

  it('uses the supplied registration even when another folder has the same path', async () => {
    ops.listWorkspaces.mockResolvedValue({
      items: [
        { workspace_ref: 'ws_other', root_path: '/project', state: 'active' },
      ],
    })
    await startSession({
      driver: 'claude',
      folder: '/project',
      workspace_ref: 'ws_saved',
      permission: 'ask',
      prompt: '',
    })
    expect(ops.createRun).toHaveBeenCalledWith(
      expect.objectContaining({ workspace_ref: 'ws_saved' }),
      launchAuthority,
    )
    expect(ops.listWorkspaces).not.toHaveBeenCalled()
    expect(ops.createWorkspace).not.toHaveBeenCalled()
  })

  it('keeps the refusal of a deregistered folder without registering it again', async () => {
    const refused = new ApiError(
      400,
      'bad_request',
      'workspace_ref is not a registered workspace',
    )
    ops.createRun.mockImplementation(async (run) => {
      if (run.workspace_ref === 'ws_removed') throw refused
      return { run_ref: 'run_1', provider_driver: 'codex' }
    })
    await expect(
      startSession({
        driver: 'codex',
        folder: '/project',
        workspace_ref: 'ws_removed',
        permission: 'ask',
        prompt: 'hello',
      }),
    ).rejects.toBe(refused)
    expect(ops.listWorkspaces).not.toHaveBeenCalled()
    expect(ops.createWorkspace).not.toHaveBeenCalled()
    expect(ops.inputText).not.toHaveBeenCalled()
  })

  it('launches in the registered folder even when newer folders fill the first page', async () => {
    const saved = {
      workspace_ref: 'ws_saved',
      root_path: '/project',
      state: 'active',
      mount_mode: 'ro',
    }
    ops.listWorkspaces.mockImplementation(async (query) => ({
      items:
        query.root_path === '/project' && query.state === 'active'
          ? [saved]
          : Array.from({ length: 200 }, (_, n) => ({
              workspace_ref: `ws_${n}`,
              root_path: `/other/${n}`,
              state: 'active',
            })),
      has_more: !query.root_path,
    }))
    await startSession({
      driver: 'claude',
      folder: '/project',
      prompt: '',
      permission: 'ask',
    })
    expect(ops.createRun).toHaveBeenCalledWith(
      expect.objectContaining({ workspace_ref: 'ws_saved' }),
      launchAuthority,
    )
    expect(ops.createWorkspace).not.toHaveBeenCalled()
  })

  // acceptance: which profile a session runs under was chosen here and differently
  // in the CLI. It is the engine's one rule now; the console asks and never picks.
  it('starts on the profile the engine resolves for the tool, and picks none itself', async () => {
    ops.resolveProfile.mockResolvedValue({
      profile: {
        profile_ref: 'ppf_key',
        driver: 'claude',
        state: 'active',
        auth_source: 'managed_injection',
      },
      reason: 'api_key',
      provider: {
        provider_ref: 'prv_a',
        kind: 'anthropic',
        display_name: 'Team key',
      },
      created: true,
    })
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'ask',
    })
    expect(ops.resolveProfile).toHaveBeenCalledWith('claude', launchAuthority)
    expect(ops.createRun.mock.calls[0][0].provider_profile_ref).toBe('ppf_key')
    expect(ops.listProfiles).not.toHaveBeenCalled()
    expect(ops.createProfile).not.toHaveBeenCalled()
  })

  // A person who may not set an account up (a member, anyone placed in a department) cannot
  // ask the engine to set one up: the session runs on the profile its rule already has for
  // them, the one an administrator prepared and assigned, and nothing is made.
  it('starts a person who may not set an account up on the profile the engine already has for them', async () => {
    ops.previewProfile.mockResolvedValue({
      reason: 'api_key',
      profile: { profile_ref: 'ppf_department', driver: 'claude' },
    })
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'ask',
      reusesProfile: true,
    })
    expect(ops.previewProfile).toHaveBeenCalledWith('claude', {
      tenant: launchAuthority.tenant,
      signal: launchAuthority.signal,
    })
    expect(ops.resolveProfile).not.toHaveBeenCalled()
    expect(ops.createRun.mock.calls[0][0].provider_profile_ref).toBe(
      'ppf_department',
    )
  })

  // A member who signed in her own account and for whom nothing else was prepared: the
  // engine's decision names that account, and the session starts on it.
  it("starts a member on her own signed-in account when the engine's decision names it", async () => {
    ops.previewProfile.mockResolvedValue({
      reason: 'account',
      profile: { profile_ref: 'ppf_her_own', driver: 'claude' },
    })
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'ask',
      reusesProfile: true,
    })
    expect(ops.resolveProfile).not.toHaveBeenCalled()
    expect(ops.createRun.mock.calls[0][0].provider_profile_ref).toBe(
      'ppf_her_own',
    )
  })

  // Nothing such a person can start on: the engine's refusal is the answer, said as it is
  // (the form words sign_in_required with what they can do), and nothing else is asked.
  it("says the engine's refusal when such a person has nothing to start on, and asks nothing else", async () => {
    const refusal = new ApiError(
      409,
      'sign_in_required',
      'Nothing is ready for you to start Claude Code on.',
    )
    ops.previewProfile.mockRejectedValue(refusal)
    await expect(
      startSession({
        driver: 'claude',
        folder: '',
        prompt: '',
        permission: 'ask',
        reusesProfile: true,
      }),
    ).rejects.toBe(refusal)
    expect(ops.resolveProfile).not.toHaveBeenCalled()
    expect(ops.createRun).not.toHaveBeenCalled()
  })

  // A key of the person's own with no profile on it yet: the engine's decision names the key,
  // so the start names no profile and the tool, and the engine makes the profile there.
  it('starts such a person on a key of their own that has no profile yet, naming the tool and no profile', async () => {
    ops.previewProfile.mockResolvedValue({
      reason: 'api_key',
      provider: { provider_ref: 'prv_own', kind: 'openai' },
    })
    await startSession({
      driver: 'codex',
      folder: '',
      prompt: '',
      permission: 'ask',
      reusesProfile: true,
    })
    expect(ops.resolveProfile).not.toHaveBeenCalled()
    const req = ops.createRun.mock.calls[0][0]
    expect(req.driver).toBe('codex')
    expect(req).not.toHaveProperty('provider_profile_ref')
  })

  // The start refuses them for a reason of its own (they may not start sessions): that refusal
  // is the answer, as the engine said it; the form invents none.
  it("says the start's own refusal when the engine refuses a start on that key", async () => {
    ops.previewProfile.mockResolvedValue({
      reason: 'api_key',
      provider: { provider_ref: 'prv_own', kind: 'openai' },
    })
    const refusal = new ApiError(
      403,
      'forbidden',
      'This needs the "sessions:run:write" permission in this organization.',
    )
    ops.createRun.mockRejectedValue(refusal)
    await expect(
      startSession({
        driver: 'codex',
        folder: '',
        prompt: '',
        permission: 'ask',
        reusesProfile: true,
      }),
    ).rejects.toBe(refusal)
    expect(ops.resolveProfile).not.toHaveBeenCalled()
  })

  // A person who may set accounts up asks the resolve, and its refusal is the answer: the
  // form does not fall back to another question that would hide it.
  it("keeps the engine's refusal of the set-up as it is, and asks nothing else", async () => {
    const refusal = new ApiError(
      403,
      'forbidden',
      'This needs the "sessions:profile:write" permission in this organization.',
    )
    ops.resolveProfile.mockRejectedValue(refusal)
    await expect(
      startSession({
        driver: 'claude',
        folder: '',
        prompt: '',
        permission: 'ask',
      }),
    ).rejects.toBe(refusal)
    expect(ops.resolveProfile).toHaveBeenCalledWith('claude', launchAuthority)
    expect(ops.previewProfile).not.toHaveBeenCalled()
    expect(ops.createRun).not.toHaveBeenCalled()
  })

  // A tool with several profiles: the person chose one, and that one is the session's.
  it('starts on the profile the person chose, and does not ask the engine to resolve', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'ask',
      profileRef: 'ppf_b',
    })
    expect(ops.resolveProfile).not.toHaveBeenCalled()
    expect(ops.createRun.mock.calls[0][0].provider_profile_ref).toBe('ppf_b')
  })

  it("shows the engine's sentence when the tool has nothing to run on, and starts nothing", async () => {
    const sentence =
      'Claude Code is not signed in and Providers has nothing it can use. Sign it in under AI tools, or add an Anthropic key in Providers.'
    ops.resolveProfile.mockRejectedValue(
      new ApiError(409, 'conflict', sentence),
    )
    await expect(
      startSession({
        driver: 'claude',
        folder: '/home/dev/app',
        prompt: 'hi',
        permission: 'ask',
      }),
    ).rejects.toThrow(sentence)
    expect(ops.createWorkspace).not.toHaveBeenCalled()
    expect(ops.createRun).not.toHaveBeenCalled()
  })

  it('starts Claude Code with the chosen permission, in the folder, with the first message', async () => {
    await startSession({
      driver: 'claude',
      folder: '/home/dev/app',
      prompt: 'Run the tests',
      permission: 'editsAndCommands',
    })
    expect(ops.createWorkspace).toHaveBeenCalledWith(
      expect.objectContaining({
        root_path: '/home/dev/app',
        name: 'app',
        // The engine's folder default; Register workspace sends the same one
        // (agentops/workspaces-dlp-default.test.tsx).
        dlp_mode: 'off',
      }),
      launchAuthority,
    )
    expect(ops.createRun).toHaveBeenCalledWith(
      expect.objectContaining({
        provider_profile_ref: 'ppf_new',
        workspace_ref: 'ws_1',
        template_id: 'edits-and-commands',
      }),
      launchAuthority,
    )
    // acceptance: no model chosen, so none is sent and the engine resolves it.
    expect(ops.createRun.mock.calls[0][0]).not.toHaveProperty('model')
    expect(JSON.parse(ops.input.mock.calls[0][1])).toEqual({
      type: 'user',
      message: { role: 'user', content: 'Run the tests' },
    })
  })

  // Changed with N1 (Root 2026-10-02, acceptance): every preset applies to every tool, so
  // Codex starts with the chosen preset too (it used to get no template and no mode).
  it('starts Codex with a text turn and the same preset as any tool', async () => {
    ops.createRun.mockResolvedValue({
      run_ref: 'run_2',
      provider_driver: 'codex',
    })
    await startSession({
      driver: 'codex',
      folder: '',
      prompt: 'hello',
      permission: 'editsAndCommands',
    })
    expect(ops.createRun.mock.calls[0][0].template_id).toBe(
      'edits-and-commands',
    )
    expect(ops.createRun.mock.calls[0][0].workspace_ref).toBe('')
    expect(ops.inputText).toHaveBeenCalledWith(
      'run_2',
      'hello',
      undefined,
      launchAuthority,
    )
  })

  // acceptance: the New session dialog's model reaches the launch only when the user chose one.
  it('starts with the model chosen in New session', async () => {
    await startSession({
      driver: 'codex',
      folder: '',
      prompt: '',
      permission: 'ask',
      model: ' gpt-5.6-terra ',
    })
    expect(ops.createRun).toHaveBeenCalledTimes(1)
    expect(ops.createRun.mock.calls[0][0].model).toBe('gpt-5.6-terra')
  })

  it('sends no model when the provider default is kept', async () => {
    await startSession({
      driver: 'codex',
      folder: '',
      prompt: '',
      permission: 'ask',
      model: '',
    })
    expect(ops.createRun.mock.calls[0][0]).not.toHaveProperty('model')
  })

  // Design first-hour check: vault secrets travel by NAME; the server opens the values.
  it('names the chosen vault secrets on the launch, and only their names', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'editsOnly',
      secretEnv: [{ env: 'GITHUB_TOKEN', secret: 'env/github' }],
    })
    expect(ops.createRun.mock.calls[0][0].secret_env).toEqual([
      { env: 'GITHUB_TOKEN', secret: 'env/github' },
    ])
  })

  it('names no secret when none was chosen', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'editsOnly',
    })
    expect(ops.createRun.mock.calls[0][0].secret_env).toBeUndefined()
  })

  // the regression: the four names are a view over the engine's permission modes, so
  // each choice sends the value the engine already accepts.
  it.each([
    ['ask', 'default'],
    ['editsOnly', 'acceptEdits'],
    ['auto', 'auto'],
    ['full', 'bypassPermissions'],
    ['readOnly', 'plan'],
  ] as const)(
    'sends the %s choice as permission_mode %s',
    async (permission, mode) => {
      await startSession({
        driver: 'claude',
        folder: '',
        prompt: '',
        permission,
      })
      expect(ops.createRun.mock.calls[0][0].permission_mode).toBe(mode)
      expect(ops.createRun.mock.calls[0][0]).not.toHaveProperty('template_id')
    },
  )

  it('never starts a session in Full unless Full was chosen', async () => {
    expect(DEFAULT_PERMISSION).not.toBe('full')
    expect(PERMISSION_CHOICES).toContain('full')
    expect(PERMISSION_CHOICES).toContain(DEFAULT_PERMISSION)
    // And on the wire: the usual default is dontAsk under the engine's built-in
    // allowlist (an empty mode with its reference), never bypassPermissions.
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: DEFAULT_PERMISSION,
    })
    const run = ops.createRun.mock.calls[0][0]
    expect(run.permission_mode).toBe('')
    expect(run.template_id).toBe('edits-and-commands')
  })
  // managed credentials travel by NAME; the broker's helper carries the use.
  it('names the chosen managed credentials on the launch, and only their names', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'editsOnly',
      credentials: ['prod-db', 'build-host'],
    })
    expect(ops.createRun.mock.calls[0][0].credentials).toEqual([
      'prod-db',
      'build-host',
    ])
  })

  it('names no credential when none was chosen', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'editsOnly',
    })
    expect(ops.createRun.mock.calls[0][0].credentials).toBeUndefined()
  })
  it.each(['grok', 'opencode'] as const)(
    'starts %s on its resolved profile with the chosen preset',
    async (driver) => {
      ops.createRun.mockResolvedValue({
        run_ref: 'run_3',
        provider_driver: driver,
      })
      await startSession({
        driver,
        folder: '/home/dev/app',
        prompt: '',
        permission: 'readOnly',
      })
      expect(ops.resolveProfile).toHaveBeenCalledWith(driver, launchAuthority)
      expect(ops.createRun.mock.calls[0][0]).toEqual(
        expect.objectContaining({
          permission_mode: 'plan',
          name: '',
        }),
      )
      expect(ops.createRun.mock.calls[0][0].template_id).toBeUndefined()
    },
  )

  it('sends no message when none was typed', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '  ',
      permission: 'ask',
    })
    expect(ops.input).not.toHaveBeenCalled()
    expect(ops.createRun.mock.calls[0][0].permission_mode).toBe('default')
  })

  // acceptance: the engine refused Codex's first turn (a refused key) and the dialog said
  // "The session did not start" while the session ran on, with no trace of the message.
  it('opens a session whose first message was refused, with the message and the reason', async () => {
    vi.useFakeTimers()
    const reason =
      'the provider reports that this profile is not authenticated (auth_required); a turn cannot be started'
    ops.createRun.mockResolvedValue({
      run_ref: 'run_3',
      provider_driver: 'codex',
    })
    ops.inputText.mockRejectedValue(new ApiError(409, 'conflict', reason))
    const started = startSession({
      driver: 'codex',
      folder: '',
      prompt: 'Say hi.',
      permission: 'editsAndCommands',
    })
    await vi.runAllTimersAsync()
    expect((await started).run_ref).toBe('run_3')
    expect(sentTurnsOf('run_3')).toEqual([{ text: 'Say hi.', refused: reason }])
    vi.useRealTimers()
  })

  it('notes a first message the engine took', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: ' hello ',
      permission: 'ask',
    })
    expect(sentTurnsOf('run_1')).toEqual([{ text: 'hello' }])
  })

  // review on 3cf9f18a: a start that completes after a sign-out notes nothing.
  it('notes nothing when the sign-in changed while the start was out', async () => {
    // Claude Code takes its first message as a stream-json line (agentOpsApi.input).
    ops.input.mockImplementation(async () => {
      useSessionStore.getState().setSession({
        csrfToken: 'csrf-other',
        sessionId: 'sess-other',
        expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
      })
      return { accepted: true }
    })
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: 'hello',
      permission: 'ask',
    })
    expect(sentTurnsOf('run_1')).toBeUndefined()
    expect(useSentTurns.getState().byRun).toEqual({})
  })

  it('still fails when the tool stopped as it started', async () => {
    vi.useFakeTimers()
    ops.inputText.mockRejectedValue(
      new ApiError(
        409,
        'conflict',
        'stopped',
        undefined,
        {},
        {
          run_ref: 'run_2',
          reason: 'codex exited',
        },
      ),
    )
    ops.createRun.mockResolvedValue({
      run_ref: 'run_2',
      provider_driver: 'codex',
    })
    const started = startSession({
      driver: 'codex',
      folder: '',
      prompt: 'hello',
      permission: 'ask',
    })
    const failed = expect(started).rejects.toThrow('stopped')
    await vi.runAllTimersAsync()
    await failed
    expect(sentTurnsOf('run_2')).toBeUndefined()
    vi.useRealTimers()
  })
})

//: the New session form chooses an effort beside the model, and the launch sends it.
describe('the quick form effort', () => {
  it('is sent with the model, and is empty when none was chosen', async () => {
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'ask',
      model: 'haiku-5-5',
      effort: 'high',
    })
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: 'ask',
    })
    const [chosen, none] = ops.createRun.mock.calls.map((c) => c[0])
    expect(chosen).toMatchObject({ model: 'haiku-5-5', effort: 'high' })
    expect(none.effort).toBe('')
    expect(none).not.toHaveProperty('model')
  })
})

// The quick form and the advanced dialog launch the same choices, the profile the engine
// resolved, a registered folder, a permission mode and a first message, as one run.
describe('the same choices from either New session form', () => {
  it('launch the same run', async () => {
    ops.listWorkspaces.mockResolvedValue({
      items: [
        { workspace_ref: 'ws_1', root_path: '/home/dev/app', state: 'active' },
      ],
    })
    await startSession({
      driver: 'claude',
      folder: '/home/dev/app',
      prompt: 'Run the tests',
      permission: 'editsOnly',
    })
    // The run the advanced dialog builds for them (run-create-first-message.test.tsx
    // pins how it builds it).
    await launch({
      run: {
        name: '',
        transport: 'stream-json',
        permission_mode: 'acceptEdits',
        effort: '',
        model: '',
        workspace_ref: 'ws_1',
        isolation: 'native',
        env_allow: [],
        provider_profile_ref: 'ppf_new',
      },
      message: 'Run the tests',
    })
    const [quick, advanced] = ops.createRun.mock.calls.map((c) => c[0])
    expect(advanced).toEqual(quick)
    expect(quick).toMatchObject({ name: '' })
    expect(ops.input).toHaveBeenCalledTimes(2)
    expect(ops.input.mock.calls[1][1]).toBe(ops.input.mock.calls[0][1])
  })
})

// First messages and folder paths never become unique names, even with invisible characters.
describe('an unnamed launch', () => {
  it('keeps the name empty for any first message or folder', async () => {
    await startSession({
      driver: 'claude',
      folder: '/home/dev/app',
      permission: 'ask',
      prompt:
        'Fix the\u200b bug \u2800in\u0007 the\u202e app\ufe0f \u200b to run',
    })
    expect(ops.createRun.mock.calls[0][0]).toMatchObject({
      name: '',
    })
    await startSession({
      driver: 'claude',
      folder: '/home/dev/a\u200bpp',
      permission: 'ask',
      prompt: '',
    })
    expect(ops.createRun.mock.calls[1][0]).toMatchObject({
      name: '',
    })
    // A long folder path does not become a session name either.
    await startSession({
      driver: 'claude',
      folder: `/home/dev/${'n'.repeat(250)}`,
      permission: 'ask',
      prompt: '',
    })
    expect(ops.createRun.mock.calls[2][0].name).toBe('')
  })
})

//: the engine refuses a name another session holds (409), the rule for a name a
// person chose. A launch the person did not name sends none: the engine titles the
// session from its first message, so the same first words, or the same tool and folder
// with no message, start a second session instead of a 409.
describe('a launch the person did not name', () => {
  beforeEach(() => {
    const held = new Set<string>()
    ops.createRun.mockImplementation(async (body: { name: string }) => {
      if (body.name && held.has(body.name))
        throw new ApiError(
          409,
          'conflict',
          `Another session is already named "${body.name}".`,
        )
      held.add(body.name)
      return { run_ref: `run_${held.size}`, provider_driver: 'claude' }
    })
  })

  it.each(['Fix the failing test in billing', ''])(
    'starts twice with the same first message %j',
    async (prompt) => {
      const quick = {
        driver: 'claude',
        folder: '/home/dev/app',
        permission: 'ask',
        prompt,
      } as const
      await startSession(quick)
      await expect(startSession(quick)).resolves.toMatchObject({
        run_ref: expect.any(String),
      })
      expect(ops.createRun.mock.calls.map((c) => c[0].name)).toEqual(['', ''])
    },
  )

  it('still sends the name a person typed', async () => {
    await launch({
      run: {
        name: '  deploy-api ',
        transport: 'stream-json',
        permission_mode: 'default',
        effort: '',
        model: '',
        workspace_ref: '',
        isolation: 'native',
        env_allow: [],
        provider_profile_ref: 'ppf_new',
      },
      message: 'Run the tests',
    })
    expect(ops.createRun.mock.calls[0][0].name).toBe('deploy-api')
  })
})

//: a launch that waits for an approval answers 202 waiting_approval; one whose
// worktree is still being set up answers pending. No child takes input yet. The first
// message goes to the session's queue on the server, which sends it once the session
// runs and shows it meanwhile, whatever happens to this page (a reload, another device).
describe.each(['waiting_approval', 'pending'])(
  'a first message whose launch is %s',
  (initialState) => {
    const waiting = {
      run_ref: 'run_5',
      provider_driver: 'codex',
      state: initialState,
    }
    beforeEach(() => {
      ops.createRun.mockResolvedValue(waiting)
      ops.queueAdd.mockResolvedValue({ id: 'q1', text: 'say hello' })
    })

    const start = () =>
      startSession({
        driver: 'codex',
        folder: '',
        prompt: ' say hello ',
        permission: 'editsAndCommands',
      })

    it('goes to the session queue on the server, under the launch authority, and the session opens at once', async () => {
      expect((await start()).run_ref).toBe('run_5')
      expect(ops.queueAdd).toHaveBeenCalledTimes(1)
      const [ref, text, request] = ops.queueAdd.mock.calls[0]
      expect([ref, text]).toEqual(['run_5', 'say hello'])
      expect(request).toMatchObject({
        tenant: 'tenant-a',
        signal: launchAuthority.signal,
        dispatchGuard: launchAuthority.dispatchGuard,
      })
      // Nothing is held in this tab and nothing polls: the queue is the engine's.
      expect(ops.inputText).not.toHaveBeenCalled()
      expect(ops.getRun).not.toHaveBeenCalled()
      expect(sentTurnsOf('run_5')).toBeUndefined()
    })

    it('is said as not sent, with the reason, when the queue refuses it', async () => {
      ops.queueAdd.mockRejectedValue(
        new ApiError(503, 'unavailable', 'The server could not save it.'),
      )
      await start()
      expect(sentTurnsOf('run_5')).toEqual([
        { text: 'say hello', refused: 'The server could not save it.' },
      ])
      expect(ops.inputText).not.toHaveBeenCalled()
    })
  },
)

// The engine names the refusal by its code (409 approval_required); its sentence may
// change or be translated, so the form never reads it.
describe('a launch the gate holds for an approval', () => {
  it('is detected by its code', () => {
    expect(
      needsApproval(
        new ApiError(409, 'approval_required', 'Approve it first.'),
      ),
    ).toBe(true)
  })

  it('is not guessed from a sentence', () => {
    expect(
      needsApproval(
        new ApiError(409, 'conflict', 'This session needs a human approval.'),
      ),
    ).toBe(false)
    expect(needsApproval(new Error('needs human approval'))).toBe(false)
  })
})

it('starts two sessions with the same first words without reserving a name', async () => {
  const names = new Set<string>()
  ops.createRun.mockImplementation(async (body) => {
    if (body.name && names.has(body.name)) {
      throw new ApiError(
        409,
        'module_error',
        'Another session is already named this',
      )
    }
    names.add(body.name)
    return {
      run_ref: `run_${ops.createRun.mock.calls.length}`,
      provider_driver: '',
    }
  })
  const input: QuickLaunch & { prompt: string } = {
    driver: 'claude',
    folder: '/srv/contabilidad',
    permission: 'ask',
    prompt: 'Hello, can you help with today’s invoice?',
  }
  const first = await startSession(input)
  const second = await startSession(input)
  expect(second.run_ref).not.toBe(first.run_ref)
  expect(ops.createRun.mock.calls.map(([body]) => body.name)).toEqual(['', ''])
  expect(ops.input).toHaveBeenCalledTimes(2)
})

// The Community floor (owner decision 2026-11-16 08:15Z, item 3): Edit files and run
// commands is New session's default, and its rules are the engine's own
// (modules/sessions/permission_edits_and_commands.go), not a session template. A server
// that serves no session templates still starts it.
describe('Edit files and run commands, the New session default', () => {
  it('starts with its built-in rules and never reads the session templates', async () => {
    http.get.mockRejectedValue(
      new ApiError(404, 'not_found', 'session templates are not served here'),
    )
    expect(DEFAULT_PERMISSION).toBe('editsAndCommands')
    await startSession({
      driver: 'claude',
      folder: '',
      prompt: '',
      permission: DEFAULT_PERMISSION,
    })
    expect(
      http.get.mock.calls.filter(([path]) =>
        String(path).includes('/sessions/templates'),
      ),
    ).toEqual([])
    expect(ops.createRun).toHaveBeenCalledWith(
      expect.objectContaining({
        permission_mode: '',
        template_id: 'edits-and-commands',
      }),
      launchAuthority,
    )
  })
})
