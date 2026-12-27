// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A container started without the image's seccomp or AppArmor profile starts no session, or none
// once there are two people: the console says so, with the setting that allows it, before a person
// meets the refusal.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import { renderWithProviders } from '@/test/intel'
import { postureApi, type SecurityPosture } from './api'
import { NoSessionStarts, SecondPersonStopsSessions } from './host-refusal'

type Confinement = NonNullable<SecurityPosture['confinement']>

const given = { state: 'given' as const, reason: '', remedy: '' }

/** The engine's answer for a node whose host refuses what `found` says. */
function engineFound(found: Partial<Confinement>) {
  return vi.spyOn(postureApi, 'get').mockResolvedValue({
    confinement: {
      default: 'native',
      available: ['native'],
      folder: { mode: 'landlock', abi: 7, reason: '' },
      launches_refused: false,
      ceilings: { state: 'shared', reason: '' },
      mounts: given,
      process_view: given,
      ...found,
    },
  } as SecurityPosture)
}

const administrator = {
  activeTenant: 't1',
  can: (permission: string) => permission === 'audit:read',
}

beforeEach(() => vi.restoreAllMocks())
afterEach(() => vi.restoreAllMocks())

describe('no session starts on this server', () => {
  it('says so with the reason and the setting that allows it', async () => {
    engineFound({
      mounts: {
        state: 'unanswered',
        reason: 'fork/exec /proc/self/exe: operation not permitted',
        remedy: "start the container with this version's seccomp profile",
      },
    })
    renderWithProviders(<NoSessionStarts />, { auth: administrator })
    expect(
      await screen.findByText('Sessions cannot start on this server yet'),
    ).toBeVisible()
    expect(
      screen.getByText(
        /what a session needs here \(fork\/exec \/proc\/self\/exe: operation not permitted\)/,
      ),
    ).toBeVisible()
    expect(
      screen.getByText(
        "To allow it: start the container with this version's seccomp profile.",
      ),
    ).toBeVisible()
  })

  it('says a host without Landlock starts none', async () => {
    engineFound({
      folder: { mode: 'none', abi: 0, reason: 'this kernel has no Landlock' },
      launches_refused: true,
    })
    renderWithProviders(<NoSessionStarts />, { auth: administrator })
    expect(
      await screen.findByText(
        /Sessions cannot start here: this kernel has no Landlock/,
      ),
    ).toBeVisible()
  })

  it.each([
    ['gives the mounts', {}],
    [
      'refuses the mounts, where sessions start with Landlock alone',
      {
        mounts: {
          state: 'refused' as const,
          reason: 'permission denied',
          remedy: 'load the profile',
        },
      },
    ],
  ])('says nothing where the host %s', async (_, found) => {
    const asked = engineFound(found)
    const { container } = renderWithProviders(<NoSessionStarts />, {
      auth: administrator,
    })
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
    await asked.mock.results[0]!.value
    expect(container).toBeEmptyDOMElement()
  })

  it('asks nothing for a person who may not read the posture', () => {
    const asked = engineFound({})
    const { container } = renderWithProviders(<NoSessionStarts />, {
      auth: { ...administrator, can: () => false },
    })
    expect(asked).not.toHaveBeenCalled()
    expect(container).toBeEmptyDOMElement()
  })

  it('says nothing when the posture cannot be read', async () => {
    const asked = vi
      .spyOn(postureApi, 'get')
      .mockRejectedValue(new Error('no answer'))
    const { container } = renderWithProviders(<NoSessionStarts />, {
      auth: administrator,
    })
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
    expect(container).toBeEmptyDOMElement()
  })
})

describe('a second person stops the sessions of this server', () => {
  it('says so with the reason and the setting that allows it', async () => {
    engineFound({
      process_view: {
        state: 'refused',
        reason: 'make the mount namespace private: permission denied',
        remedy: "load the image's AppArmor profile",
      },
    })
    renderWithProviders(<SecondPersonStopsSessions />, { auth: administrator })
    expect(
      await screen.findByText(
        'With two or more people, no session starts on this server',
      ),
    ).toBeVisible()
    expect(
      screen.getByText(
        /\(make the mount namespace private: permission denied\), so no session, terminal or SFTP session starts/,
      ),
    ).toBeVisible()
    expect(
      screen.getByText("To allow it: load the image's AppArmor profile."),
    ).toBeVisible()
  })

  it('says nothing where each person can have a view of their own', async () => {
    const asked = engineFound({})
    const { container } = renderWithProviders(<SecondPersonStopsSessions />, {
      auth: administrator,
    })
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
    await asked.mock.results[0]!.value
    expect(container).toBeEmptyDOMElement()
  })
})
