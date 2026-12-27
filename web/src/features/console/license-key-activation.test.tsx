// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { consoleApi, type LicenseStatusDTO } from './api'
import './i18n'
import {
  formatWaited,
  LicenseKeyActivation,
  LicenseKeyActivationState,
} from './license-key-activation'

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

describe('LicenseKeyActivation (1-click switch)', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('activates a key, polls live edition_switch_status through restart drop, and completes', async () => {
    const activateSpy = vi
      .spyOn(consoleApi, 'activateLicenseKey')
      .mockResolvedValue({
        result: 'activated',
        message: 'Switching this server to Olivares AI Business...',
        edition: 'business',
        finished: false,
        switching: true,
        edition_switch_available: true,
        license: {
          edition: 'community',
          hot_apply: true,
          status: 'valid',
          source: 'data-dir',
          managed_externally: false,
          edition_switch_available: true,
          edition_switch_status: {
            phase: 'checking',
            edition: 'business',
            message: 'Checking license...',
          },
        } as LicenseStatusDTO,
      })

    let pollCount = 0
    vi.spyOn(consoleApi, 'getLicense').mockImplementation(async () => {
      pollCount++
      if (pollCount === 1) {
        return {
          edition: 'community',
          hot_apply: true,
          status: 'valid',
          source: 'data-dir',
          managed_externally: false,
          edition_switch_status: {
            phase: 'installing',
            edition: 'business',
            message: 'Installing olivares-business...',
          },
        } as LicenseStatusDTO
      }
      if (pollCount === 2) {
        // Simulate transient connection drop during service restart.
        throw new Error('Failed to fetch')
      }
      return {
        edition: 'business',
        licensed_edition: 'business',
        hot_apply: true,
        status: 'valid',
        source: 'data-dir',
        managed_externally: false,
        edition_switch_status: {
          phase: 'done',
          edition: 'business',
          message: 'Olivares AI Business is active.',
        },
      } as LicenseStatusDTO
    })

    renderWithQuery(
      <LicenseKeyActivation switchAvailable={true} pollIntervalMs={10} />,
    )

    const input = screen.getByLabelText(/activation key/i)
    fireEvent.change(input, {
      target: { value: 'OAI-ABCDE-FGHIJ-KLMNP-QRSTV-WXYZ2' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    await waitFor(() => {
      expect(activateSpy).toHaveBeenCalledWith({
        key: 'OAI-ABCDE-FGHIJ-KLMNP-QRSTV-WXYZ2',
        transfer: false,
      })
    })

    await waitFor(
      () => {
        const progress = screen.getByText(/Olivares AI Business is active/i)
        expect(progress).toBeTruthy()
      },
      { timeout: 2000 },
    )
    expect(pollCount).toBeGreaterThanOrEqual(3)
  })

  it('settles a refused switch poll, says it, and does not ask again', async () => {
    vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
      result: 'activated',
      message: 'Switching this server to Olivares AI Business...',
      edition: 'business',
      finished: false,
      switching: true,
      edition_switch_available: true,
      license: {
        edition: 'community',
        hot_apply: true,
        status: 'valid',
        source: 'data-dir',
        managed_externally: false,
        edition_switch_available: true,
        edition_switch_status: {
          phase: 'checking',
          edition: 'business',
          message: 'Checking license...',
        },
      } as LicenseStatusDTO,
    })
    const read = vi
      .spyOn(consoleApi, 'getLicense')
      .mockRejectedValue(
        new ApiError(403, 'forbidden', 'You may not read the license.'),
      )
    renderWithQuery(
      <LicenseKeyActivation switchAvailable={true} pollIntervalMs={10} />,
    )
    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-ABCDE-FGHIJ-KLMNP-QRSTV-WXYZ2' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'You may not read the license.',
    )
    // Thirty polling intervals: nothing asks it again.
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('ends the switch and takes a key again when the license was taken away before it', async () => {
    const community: LicenseStatusDTO = {
      edition: 'community',
      hot_apply: true,
      status: 'valid',
      source: 'data-dir',
      managed_externally: false,
      edition_switch_available: true,
    }
    vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
      result: 'activated',
      message: 'Switching Olivares AI Server to Olivares AI Business...',
      edition: 'business',
      finished: false,
      switching: true,
      edition_switch_available: true,
      license: {
        ...community,
        edition_switch_status: { phase: 'checking', edition: 'business' },
      },
    })
    const read = vi.spyOn(consoleApi, 'getLicense').mockResolvedValue({
      ...community,
      status: 'none',
      source: 'none',
      edition_switch_status: {
        phase: 'idle',
        message: 'No license is installed on this server.',
      },
    })
    const { container } = renderWithQuery(
      <LicenseKeyActivation switchAvailable={true} pollIntervalMs={10} />,
    )
    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-ABCDE-FGHIJ-KLMNP-QRSTV-WXYZ2' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))
    await waitFor(() => expect(read).toHaveBeenCalled())
    // Thirty polling intervals: nothing asks it again.
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(read).toHaveBeenCalledTimes(1)
    expect(
      container.querySelector('[data-slot="license-switch-progress"]'),
    ).toBeNull()
    expect(screen.getByLabelText(/activation key/i)).toBeEnabled()
  })

  it('says the server is preparing its store, and for how long, while it does not answer after the switch', async () => {
    vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
      result: 'activated',
      message: 'Switching this server to Olivares AI Business...',
      edition: 'business',
      finished: false,
      switching: true,
      edition_switch_available: true,
      license: {
        edition: 'community',
        hot_apply: true,
        status: 'valid',
        source: 'data-dir',
        managed_externally: false,
        edition_switch_available: true,
        edition_switch_status: { phase: 'restarting', edition: 'business' },
      } as LicenseStatusDTO,
    })
    // The first start after the switch prepares the store: nothing answers.
    vi.spyOn(consoleApi, 'getLicense').mockRejectedValue(
      new Error('Failed to fetch'),
    )

    renderWithQuery(
      <LicenseKeyActivation switchAvailable={true} pollIntervalMs={10} />,
    )
    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-ABCDE-FGHIJ-KLMNP-QRSTV-WXYZ2' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    await waitFor(
      () => {
        const note = document.querySelector(
          '[data-slot="license-switch-preparing"]',
        )
        expect(note?.textContent).toMatch(
          /prepares its store before it answers again/,
        )
        expect(note?.textContent).toMatch(/waiting \d+:\d\d/)
      },
      { timeout: 2000 },
    )
  })

  it('writes a wait as minutes and seconds', () => {
    expect(formatWaited(0)).toBe('0:00')
    expect(formatWaited(185)).toBe('3:05')
    expect(formatWaited(-4)).toBe('0:00')
  })

  it('shows 1-click Transfer confirmation on 409 in_use and retries with transfer=true', async () => {
    const activateSpy = vi
      .spyOn(consoleApi, 'activateLicenseKey')
      .mockResolvedValueOnce({
        result: 'in_use',
        message: 'Already active on another server.',
        finished: false,
        command: 'sudo olivares activate --transfer',
      })
      .mockResolvedValueOnce({
        result: 'activated',
        message: 'Olivares AI Business is active.',
        edition: 'business',
        finished: true,
      })

    renderWithQuery(<LicenseKeyActivation switchAvailable={true} />)

    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-11111-22222-33333-44444-55555' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    const transferBtn = await screen.findByRole('button', {
      name: /transfer to this server/i,
    })
    await act(async () => {
      fireEvent.click(transferBtn)
    })

    await waitFor(() => {
      expect(activateSpy).toHaveBeenNthCalledWith(2, {
        key: 'OAI-11111-22222-33333-44444-55555',
        transfer: true,
      })
    })
    expect(
      document.querySelector('[data-slot="license-key-done"]'),
    ).toBeTruthy()
  })

  it('leaves an unfinished switch to the activation state, and shows the fallback only for a noexec volume', async () => {
    const activate = vi.spyOn(consoleApi, 'activateLicenseKey')
    activate.mockResolvedValueOnce({
      result: 'activated',
      message:
        'License activated. Run the command below on the server to switch packages.',
      edition: 'business',
      finished: false,
      switching: false,
      edition_switch_available: false,
      command: 'sudo olivares activate',
    })
    const { container, unmount } = renderWithQuery(
      <LicenseKeyActivation switchAvailable={false} />,
    )
    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))
    await waitFor(() => expect(activate).toHaveBeenCalledTimes(1))
    await act(async () => {})
    expect(
      container.querySelector('[data-slot="license-key-fallback"]'),
    ).toBeNull()
    expect(container.textContent).not.toContain('sudo olivares')
    unmount()

    activate.mockResolvedValueOnce({
      result: 'activated',
      message:
        'License activated, but the data volume is mounted noexec so in-place binary switch cannot execute.',
      edition: 'business',
      finished: false,
      switching: false,
      edition_switch_available: false,
      error_code: 'ota_volume_noexec',
      command: 'olivares upgrade --edition business --yes',
    })
    const second = renderWithQuery(
      <LicenseKeyActivation switchAvailable={false} />,
    )
    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))
    await waitFor(() => {
      expect(
        second.container.querySelector('[data-slot="license-key-fallback"]'),
      ).toBeTruthy()
    })
    expect(second.container.textContent).toContain(
      'olivares upgrade --edition business --yes',
    )
  })

  it.each([
    [
      'license_starts_later',
      /takes effect when this server's clock reaches its start/i,
    ],
    ['clock_ahead', /its clock is ahead of the license service's/i],
  ])(
    'says the activation is stored and waits for the clock (%s), never an error',
    async (code, sentence) => {
      vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
        result: 'activated',
        message:
          "The license service activated this server, and this server stored the activation. The license takes effect at 12:06 by this server's clock.",
        edition: 'business',
        finished: false,
        switching: false,
        edition_switch_available: true,
        error_code: code,
      })

      const { container } = renderWithQuery(
        <LicenseKeyActivation switchAvailable={true} />,
      )
      fireEvent.change(screen.getByLabelText(/activation key/i), {
        target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
      })
      fireEvent.click(screen.getByRole('button', { name: /activate/i }))

      await waitFor(() => {
        expect(
          container.querySelector('[data-slot="license-key-waits-for-clock"]'),
        ).toBeTruthy()
      })
      expect(screen.getByText(sentence)).toBeTruthy()
      expect(screen.getByText(/takes effect at 12:06/)).toBeTruthy()
      expect(container.querySelector('[role="alert"]')).toBeNull()
      expect(
        container.querySelector('[data-slot="license-key-fallback"]'),
      ).toBeNull()
      expect(container.textContent).not.toContain('license.key.')
    },
  )

  it.each([
    [
      'activation_in_progress',
      /another activation or renewal of this server's license is in progress/i,
    ],
    [
      'activation_not_stored',
      /could not store its answer\. Activate again now with the same key/i,
    ],
  ])(
    "tells the person to activate again (%s), with the server's sentence",
    async (code, sentence) => {
      vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
        result: 'unreachable',
        message: 'Server sentence for this case.',
        finished: false,
        error_code: code,
      })

      const { container } = renderWithQuery(
        <LicenseKeyActivation switchAvailable={true} />,
      )
      fireEvent.change(screen.getByLabelText(/activation key/i), {
        target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
      })
      fireEvent.click(screen.getByRole('button', { name: /activate/i }))

      await waitFor(() => {
        expect(
          container.querySelector('[data-slot="license-key-activate-again"]'),
        ).toBeTruthy()
      })
      expect(screen.getByText(sentence)).toBeTruthy()
      expect(screen.getByText('Server sentence for this case.')).toBeTruthy()
      expect(container.textContent).not.toMatch(/could not be reached/i)
      expect(container.textContent).not.toContain('license.key.')
    },
  )

  it('shows the server lock error sentence for activation_lock_failed instead of hiding it', async () => {
    vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
      result: 'unreachable',
      message:
        "Could not take this server's activation lock (permission denied). Nothing was sent and nothing was changed.",
      finished: false,
      error_code: 'activation_lock_failed',
    })

    const { container } = renderWithQuery(
      <LicenseKeyActivation switchAvailable={true} />,
    )
    fireEvent.change(screen.getByLabelText(/activation key/i), {
      target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    await waitFor(() => {
      expect(
        container.querySelector('[data-slot="license-key-lock-failed"]'),
      ).toBeTruthy()
    })
    expect(
      screen.getByText(/Could not take this server's activation lock/i),
    ).toBeTruthy()
    expect(container.textContent).not.toContain('license.key.')
  })

  it('shows the data volume probe its own reason, whichever refused the switch', async () => {
    for (const [code, message] of [
      ['ota_volume_noexec', 'the data volume is mounted noexec'],
      [
        'ota_volume_unsafe',
        'run `chmod go-w /var/lib/olivares` and run the command again',
      ],
      ['ota_volume_unchecked', 'the data volume could not be checked'],
    ]) {
      vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
        result: 'activated',
        message,
        edition: 'business',
        finished: false,
        switching: false,
        edition_switch_available: false,
        error_code: code,
        command: 'olivares upgrade --edition business --yes',
      })
      const { unmount } = renderWithQuery(
        <LicenseKeyActivation switchAvailable={false} />,
      )
      fireEvent.change(screen.getByLabelText(/activation key/i), {
        target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
      })
      fireEvent.click(screen.getByRole('button', { name: /activate/i }))
      await waitFor(() => {
        expect(
          document.querySelector('[data-slot="license-key-fallback"]')
            ?.textContent,
        ).toContain(message)
      })
      unmount()
    }
  })

  it('renders cleanly with zero spinner and zero raw i18n key when switch status phase is idle', () => {
    const { container } = renderWithQuery(
      <LicenseKeyActivation
        switchAvailable={true}
        initialSwitchStatus={{
          phase: 'idle',
          message:
            'License absent or expired; entitled package channel removed while keeping olivares-business installed.',
        }}
      />,
    )

    expect(
      container.querySelector('[data-slot="license-switch-progress"]'),
    ).toBeNull()
    expect(container.querySelector('[role="status"]')).toBeNull()
    expect(container.querySelector('.animate-spin')).toBeNull()
    expect(container.textContent).not.toContain('license.key.switch.phase.idle')
    expect(container.textContent).not.toContain('phase.idle')
    expect(screen.getByLabelText(/activation key/i)).toBeTruthy()
  })

  it("says the paid release is not published yet and names the server's key-free step when the switch refused an older package", () => {
    const refused = {
      phase: 'failed' as const,
      edition: 'business',
      error_code: 'paid_package_older_than_engine',
      message:
        'The entitled package channel offers olivares-business 1.0.0, older than the Olivares AI Community 1.0.2 this server runs. Nothing was changed.',
    }
    const { container } = renderWithQuery(
      <>
        <LicenseKeyActivationState
          activation={{
            edition: 'business',
            state: 'unfinished',
            command: 'sudo olivares activate',
          }}
          switchStatus={refused}
        />
        <LicenseKeyActivation
          switchAvailable={true}
          initialSwitchStatus={refused}
        />
      </>,
    )

    const waiting =
      /Olivares AI Business is activated, but the private package repository does not hold Olivares AI Business for the version this server runs yet\. Nothing was changed/
    const state = container.querySelector('[data-slot="license-key-state"]')
    expect(state?.textContent).toMatch(waiting)
    expect(state?.textContent).toContain('sudo olivares activate')
    expect(state?.textContent).toContain('olivares-business 1.0.0')
    // One step on the page: the stopped switch is the state's to tell, not a second panel with another command.
    expect(
      container.querySelector('[data-slot="license-switch-progress"]'),
    ).toBeNull()
    expect(container.textContent).not.toContain('edition-switch')
    expect(container.textContent).not.toContain('waitingForRelease')
  })

  it.each(['licensed_build_pending', 'ota_volume_noexec'])(
    'says a container keeps its activation while its licensed build is not there (%s), and waits for no switch',
    (code) => {
      const pending = {
        phase: 'checking' as const,
        edition: 'business',
        error_code: code,
        message:
          'Pull the Olivares AI image 1.0.6 and start this server on it.',
      }
      const { container } = renderWithQuery(
        <>
          <LicenseKeyActivationState
            activation={{
              edition: 'business',
              state: 'unfinished',
              command: 'docker exec -it olivares olivares activate',
            }}
            switchStatus={pending}
          />
          <LicenseKeyActivation
            switchAvailable={true}
            initialSwitchStatus={pending}
          />
        </>,
      )
      const state = container.querySelector('[data-slot="license-key-state"]')
      expect(state?.textContent).toMatch(
        /activated for this server, but the licensed build for its image's version is not in the data volume yet/,
      )
      expect(state?.textContent).toContain(pending.message)
      expect(state?.textContent).not.toContain('docker exec')
      expect(
        container.querySelector('[data-slot="license-switch-progress"]'),
      ).toBeNull()
      expect(container.textContent).not.toContain('buildPending')
    },
  )

  it.each([
    [
      'network_unreachable',
      /could not reach the private package repository, or the repository did not answer\. Check this server's network, proxy and firewall; if they are fine, the repository is down for now/,
    ],
    [
      'signature_verification_failed',
      /could not verify the signature of the private package repository/,
    ],
    ['package_manager_busy', /busy with another operation/],
    [
      'package_swap_failed',
      /did not finish\. Run this command on the server to try again/,
    ],
  ])(
    "says why a switch stopped (%s), with the package manager's answer and the server's one step",
    (code, words) => {
      const { container } = renderWithQuery(
        <LicenseKeyActivationState
          activation={{
            edition: 'business',
            state: 'unfinished',
            command: 'sudo olivares activate',
          }}
          switchStatus={{
            phase: 'failed',
            edition: 'business',
            error_code: code,
            message: 'the package manager said this',
          }}
        />,
      )
      const state = container.querySelector('[data-slot="license-key-state"]')
      expect(state?.textContent).toMatch(words)
      expect(state?.textContent).toMatch(/no key/)
      expect(state?.getAttribute('data-reason')).toBe(code)
      expect(
        container.querySelector('[data-slot="license-key-switch-message"]')
          ?.textContent,
      ).toBe('the package manager said this')
      expect(container.querySelectorAll('code').length).toBeLessThanOrEqual(1)
      expect(state?.textContent).toContain('sudo olivares activate')
      expect(container.textContent).not.toContain('license.key.')
    },
  )

  it('asks for the key when the activation is stored but its license is not in effect', () => {
    const { container } = renderWithQuery(
      <LicenseKeyActivationState
        activation={{
          edition: 'business',
          state: 'unfinished',
          reason: 'license_not_in_effect',
          command: 'sudo olivares activate',
        }}
      />,
    )
    expect(container.textContent).toMatch(
      /its license is not in effect now .* enter the activation key/,
    )
    expect(container.textContent).toContain('sudo olivares activate')
  })

  it('shows no command while a switch runs', () => {
    const { container } = renderWithQuery(
      <LicenseKeyActivationState
        activation={{
          edition: 'business',
          state: 'unfinished',
          command: 'sudo olivares activate',
        }}
        switchStatus={{ phase: 'installing', edition: 'business' }}
      />,
    )
    expect(container.textContent).toMatch(/Switching this server to/)
    expect(container.textContent).not.toContain('sudo olivares activate')
  })
})
