// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { consoleApi, type LicenseStatusDTO } from './api'
import './i18n'
import { LicenseKeyActivation } from './license-key-activation'

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

describe('LicenseKeyActivation (Stage 2 1-click switch)', () => {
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

    const input = screen.getByLabelText(/license key/i)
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

    fireEvent.change(screen.getByLabelText(/license key/i), {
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

  it('displays sudo olivares edition-switch fallback when 1-click switch unit is disabled', async () => {
    vi.spyOn(consoleApi, 'activateLicenseKey').mockResolvedValue({
      result: 'activated',
      message: 'Run the command on the server to finish.',
      edition: 'business',
      finished: false,
      switching: false,
      edition_switch_available: false,
      command: 'sudo olivares edition-switch',
    })

    renderWithQuery(<LicenseKeyActivation switchAvailable={false} />)

    fireEvent.change(screen.getByLabelText(/license key/i), {
      target: { value: 'OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE' },
    })
    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    await waitFor(() => {
      expect(
        document.querySelector('[data-slot="license-key-fallback"]'),
      ).toBeTruthy()
    })
    expect(screen.getByText(/sudo olivares edition-switch/i)).toBeTruthy()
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
    expect(screen.getByLabelText(/license key/i)).toBeTruthy()
  })
})
