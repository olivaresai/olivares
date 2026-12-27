// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent } from '@/test/intel'
import { auditApi } from '@/lib/api/endpoints'
import { consoleApi } from '@/features/console/api'
import { EvidenceControls } from './evidence'
import './i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tenant-a',
  isSuperadmin: true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
const report = {
  ok: true,
  chain: { ok: true, checked: 12, break_at: 0, reason: '' },
  checkpoints: {
    ok: false,
    status: 'pending' as const,
    count: 0,
    latest_attested_seq: 0,
    first_bad_seq: 0,
    reason: 'no-checkpoints',
  },
}
beforeEach(() => {
  vi.restoreAllMocks()
  auth.activeTenant = 'tenant-a'
  auth.isSuperadmin = true
  vi.spyOn(auditApi, 'verify').mockResolvedValue(report)
  vi.spyOn(auditApi, 'pubkey').mockResolvedValue({
    algorithm: 'ed25519',
    public_key: 'public-verification-key',
  })
  vi.spyOn(consoleApi, 'keyCustody').mockResolvedValue({
    keys: [
      {
        purpose: 'audit',
        algorithm: 'ed25519',
        custody_mode: 'byok-file',
        fingerprint: 'fingerprint',
        prior_count: 0,
      },
    ],
  })
})
describe('Community verification', () => {
  it('does not request server key custody for a tenant administrator', async () => {
    auth.isSuperadmin = false
    renderIntel(<EvidenceControls filters={{}} />)
    await userEvent.click(screen.getByRole('button', { name: 'Verify chain' }))
    expect(await screen.findByText('Chain verified')).toBeVisible()
    expect(consoleApi.keyCustody).not.toHaveBeenCalled()
  })

  it('does not claim success or corruption when there are no entries to verify', async () => {
    vi.mocked(auditApi.verify).mockResolvedValue({
      ...report,
      ok: false,
      chain: { ...report.chain, checked: 0 },
    })
    renderIntel(<EvidenceControls filters={{}} />)
    await userEvent.click(screen.getByRole('button', { name: 'Verify chain' }))
    expect(await screen.findByText('No evidence yet')).toBeVisible()
    expect(screen.queryByText('Chain verified')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('verifies only when asked and distinguishes pending checkpoints from failure', async () => {
    renderIntel(<EvidenceControls filters={{}} />)
    expect(auditApi.verify).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Verify chain' }))
    expect(await screen.findByText('Chain verified')).toBeVisible()
    expect(screen.getByText('No signed checkpoints yet')).toBeVisible()
    expect(await screen.findByText('Provided key file')).toBeVisible()
    expect(await screen.findByText('public-verification-key')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Export' })).toBeNull()
    await userEvent.keyboard('{Escape}')
    expect(screen.getByRole('button', { name: 'Verify chain' })).toHaveFocus()
  })
  it('shows a broken record without a success notice', async () => {
    vi.mocked(auditApi.verify).mockResolvedValue({
      ...report,
      ok: false,
      chain: {
        ...report.chain,
        ok: false,
        break_at: 8,
        reason: 'hash-mismatch',
      },
    })
    renderIntel(<EvidenceControls filters={{}} />)
    await userEvent.click(screen.getByRole('button', { name: 'Verify chain' }))
    expect(
      await screen.findByText('Chain or checkpoint verification failed'),
    ).toBeVisible()
    expect(screen.getByText('Chain broken at seq 8')).toBeVisible()
    expect(screen.queryByText('Chain verified')).toBeNull()
  })
  // The key service that holds the checkpoint key was away: no checkpoint was found bad.
  it('names no bad checkpoint when nobody could verify them', async () => {
    vi.mocked(auditApi.verify).mockResolvedValue({
      ...report,
      ok: false,
      chain: {
        ...report.chain,
        ok: false,
        break_at: 8,
        reason: 'hash-mismatch',
      },
      checkpoints: {
        ...report.checkpoints,
        status: 'failed',
        reason: 'checkpoint-key-unavailable',
      },
    })
    renderIntel(<EvidenceControls filters={{}} />)
    await userEvent.click(screen.getByRole('button', { name: 'Verify chain' }))
    expect(await screen.findByText('Chain broken at seq 8')).toBeVisible()
    expect(screen.queryByText(/Checkpoint signature failed at seq/)).toBeNull()
  })
  it('explains why Verify chain is disabled without an active organization and clears the reason once set', () => {
    auth.activeTenant = ''
    const { rerender } = renderIntel(<EvidenceControls filters={{}} />)
    const disabledVerify = screen.getByRole('button', { name: 'Verify chain' })
    expect(disabledVerify).toBeDisabled()
    expect(disabledVerify).toHaveAccessibleDescription(
      'Select an organization to verify its audit chain.',
    )

    auth.activeTenant = 'tenant-a'
    rerender(<EvidenceControls filters={{}} />)
    const enabledVerify = screen.getByRole('button', { name: 'Verify chain' })
    expect(enabledVerify).toBeEnabled()
    expect(enabledVerify).not.toHaveAttribute('aria-describedby')
  })

  it('lets an operator retry an unavailable verification', async () => {
    vi.mocked(auditApi.verify).mockRejectedValueOnce(new Error('Unavailable'))
    renderIntel(<EvidenceControls filters={{}} />)
    await userEvent.click(screen.getByRole('button', { name: 'Verify chain' }))
    await userEvent.click(await screen.findByRole('button', { name: /retry/i }))
    expect(await screen.findByText('Chain verified')).toBeVisible()
  })
})
