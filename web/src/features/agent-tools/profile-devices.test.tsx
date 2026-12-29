// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The GPUs of a profile: an administrator of the organization lists them, the console refuses
// what the engine would, and the write carries the whole list. Whoever else reads the profile
// reads them as text.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { waitFor } from '@testing-library/react'
import { renderIntel, screen, userEvent, within } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

import { deviceProblems, typedDevices } from './profile-devices-api'
import { ProfileRuntime, ProfileRuntimeSummary } from './profile-runtime'
import './i18n'

const gpu0 = {
  name: 'gpu0',
  nodes: ['/dev/nvidia0', '/dev/nvidiactl'],
  cdi: ['nvidia.com/gpu=0'],
}
// A tool whose launch takes no model or effort: the GPUs are all its runtime holds here.
const account = (session_devices?: (typeof gpu0)[]) =>
  ({
    account_ref: 'ppf_g',
    name: 'gemini-a',
    driver: 'gemini-cli',
    environment_ref: 'xenv_1',
    state: 'active',
    home_mode: 'managed',
    home_generation: 1,
    home_relative: '',
    isolation_level: 'shared',
    auth_source: 'provider_account_home',
    identity: '',
    identity_source: 'none',
    created_at: '2026-10-01T10:00:00Z',
    updated_at: '2026-10-01T10:00:00Z',
    ...(session_devices ? { session_devices } : {}),
  }) as ProviderAccountDTO

const open = (devices?: (typeof gpu0)[], admin = true) =>
  renderIntel(<ProfileRuntime account={account(devices)} />, {
    auth: {
      activeTenant: 't1',
      can: (permission: string) => admin && permission === 'tenant:admin',
    },
  })

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(agentOpsApi, 'patchProfile').mockResolvedValue({} as never)
})

describe('the GPUs of a profile', () => {
  it('adds one by its device paths and its container name', async () => {
    const user = userEvent.setup()
    open()
    const group = screen.getByRole('group', { name: 'GPUs and accelerators' })
    expect(
      within(group).queryByRole('button', { name: 'Save GPUs' }),
    ).toBeNull()
    await user.click(within(group).getByRole('button', { name: 'Add a GPU' }))
    expect(
      within(group).getByRole('textbox', { name: 'GPU name' }),
    ).toHaveValue('gpu0')
    await user.type(
      within(group).getByRole('textbox', { name: 'Device paths' }),
      '/dev/nvidiactl{Enter}/dev/nvidia0',
    )
    await user.type(
      within(group).getByRole('textbox', { name: 'Container device names' }),
      'nvidia.com/gpu=0',
    )
    await user.click(within(group).getByRole('button', { name: 'Save GPUs' }))
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_g',
        { session_devices: [gpu0] },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('withdraws the last one with an empty list', async () => {
    const user = userEvent.setup()
    open([gpu0])
    await user.click(screen.getByRole('button', { name: 'Remove gpu0' }))
    await user.click(screen.getByRole('button', { name: 'Save GPUs' }))
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_g',
        { session_devices: [] },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('sends nothing the engine would refuse, and says which field and why', async () => {
    const user = userEvent.setup()
    open()
    await user.click(screen.getByRole('button', { name: 'Add a GPU' }))
    const nodes = screen.getByRole('textbox', { name: 'Device paths' })
    await user.click(screen.getByRole('button', { name: 'Save GPUs' }))
    expect(
      screen.getByText('Add a device path, a container device name or both.'),
    ).toBeVisible()
    await user.type(nodes, '/dev/sda')
    expect(nodes).toBeInvalid()
    expect(
      screen.getByText('/dev/sda is not the path of a GPU or accelerator.'),
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Save GPUs' }))
    expect(agentOpsApi.patchProfile).not.toHaveBeenCalled()
  })

  it("says the engine's own refusal", async () => {
    vi.mocked(agentOpsApi.patchProfile).mockRejectedValueOnce(
      new ApiError(
        400,
        'bad_request',
        'session_devices: gpu0 is declared twice',
      ),
    )
    const user = userEvent.setup()
    open([gpu0])
    await user.type(screen.getByRole('textbox', { name: 'GPU name' }), 'a')
    await user.click(screen.getByRole('button', { name: 'Save GPUs' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'session_devices: gpu0 is declared twice',
    )
  })

  it('takes up to eight', () => {
    open(Array.from({ length: 8 }, (_, n) => ({ ...gpu0, name: `gpu${n}` })))
    const add = screen.getByRole('button', { name: 'Add a GPU' })
    expect(add).toBeDisabled()
    expect(add).toHaveAccessibleDescription('A profile takes up to 8.')
  })

  it('reads them as text for whoever does not administer the organization', () => {
    const { unmount } = open([gpu0], false)
    const runtime = screen.getByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('GPUs and accelerators')).toBeVisible()
    expect(
      within(runtime).getByText('/dev/nvidia0 /dev/nvidiactl nvidia.com/gpu=0'),
    ).toBeVisible()
    expect(within(runtime).queryByRole('textbox')).toBeNull()
    expect(within(runtime).queryByRole('button')).toBeNull()
    unmount()
    // None declared, and nothing else to read: no section at all.
    open(undefined, false)
    expect(screen.queryByRole('region', { name: 'Runtime' })).toBeNull()
  })

  it('names them to whoever may only read the profile', () => {
    renderIntel(<ProfileRuntimeSummary account={account([gpu0])} />, {
      auth: { activeTenant: 't1', can: () => false },
    })
    expect(screen.getByText('gpu0')).toBeVisible()
  })
})

describe('what the engine refuses in a list of GPUs', () => {
  const problemsOf = (over: { name?: string; nodes?: string; cdi?: string }) =>
    deviceProblems(
      typedDevices([
        {
          name: 'gpu0',
          nodes: '/dev/kfd /dev/dri/renderD128',
          cdi: '',
          ...over,
        },
      ]),
    )[0]!

  it('takes the accelerators of each vendor and refuses any other device', () => {
    expect(Object.values(problemsOf({})).some(Boolean)).toBe(false)
    expect(problemsOf({ nodes: '/dev/dxg\n/dev/kvm' }).node).toBe('/dev/kvm')
    expect(problemsOf({ nodes: '/dev/nvidia0/../sda' }).node).toBe(
      '/dev/nvidia0/../sda',
    )
    expect(problemsOf({ cdi: 'amd.com/gpu=all' }).cdi).toBeUndefined()
    expect(problemsOf({ cdi: 'gpu=0' }).cdi).toBe('gpu=0')
    expect(problemsOf({ name: 'GPU 0' }).name).toBe(true)
    expect(problemsOf({ nodes: '' }).none).toBe(true)
  })

  it('refuses a name used twice and a list that is too long', () => {
    const twice = deviceProblems([gpu0, gpu0])
    expect(twice.map((problem) => problem.twice)).toEqual([false, true])
    const nodes = Array.from({ length: 17 }, (_, n) => `/dev/nvidia${n}`)
    expect(problemsOf({ nodes: nodes.join('\n') }).manyNodes).toBe(true)
  })
})
