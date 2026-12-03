// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The DR settings register the backup disk Cockpit prepared and mounted as the
// schedule's local target. The engine asks that change for the administrative step-up,
// retention on or off (core/api/dr_schedule_target_register_test.go). This runs the
// real privileged mutation: the refusal opens the ceremony instead of an error, and the
// ceremony resumes the same save, with retention and the restore gate as they were.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: () => true,
    isSuperadmin: true,
    principal: { aal: 1, superadmin: true },
  }),
}))

const api = vi.hoisted(() => ({
  getSchedule: vi.fn(),
  updateSchedule: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, drApi: { ...actual.drApi, ...api } }
})

import { ApiError } from '@/lib/api/errors'
import { useStepUpStore } from '@/stores/step-up'
import { BackupSchedule } from './backup-schedule'

const DISK = '/mnt/olivares-backups/617359a8-818f-4d2d-a901-cc4b7b2911a1'

const saved = {
  enabled: true,
  cron: '0 2 * * *',
  retain_days: 7,
  require_dual_control_restore: true,
  rpo_hours: 24,
}

let queryClient: QueryClient | undefined
let view: ReturnType<typeof render> | undefined

function renderSchedule() {
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  view = render(
    <QueryClientProvider client={queryClient}>
      <BackupSchedule />
    </QueryClientProvider>,
  )
}

describe('BackupSchedule backup disk (local target)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useStepUpStore.getState().clear()
  })

  afterEach(() => {
    view?.unmount()
    useStepUpStore.getState().clear()
    queryClient?.clear()
    view = undefined
    queryClient = undefined
  })

  it('registers a disk through the step-up ceremony and resumes the same save', async () => {
    api.getSchedule.mockResolvedValue({ ...saved, local_target: '' })
    api.updateSchedule
      .mockRejectedValueOnce(
        new ApiError(403, 'step_up_required', 'assurance level too low'),
      )
      .mockResolvedValueOnce({ ...saved, local_target: DISK })
    const user = userEvent.setup()
    renderSchedule()

    await user.type(await screen.findByLabelText(/backup disk/i), DISK)
    await user.click(screen.getByRole('button', { name: /save schedule/i }))

    // The refusal is the ceremony's, not an error toast.
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    const request = useStepUpStore.getState().request
    expect(request?.owner.current()).toBe(true)
    expect(toast.error).not.toHaveBeenCalled()
    expect(toast.warning).not.toHaveBeenCalled()
    expect(api.updateSchedule).toHaveBeenCalledTimes(1)
    const first = api.updateSchedule.mock.calls[0][0]
    expect(first).toMatchObject({
      local_target: DISK,
      enabled: true,
      cron: '0 2 * * *',
      retain_days: 7,
      require_dual_control_restore: true,
    })

    // The step-up done, the same save goes again: the same disk, retention and gate.
    await act(async () => {
      request?.retry?.()
    })
    await waitFor(() => expect(api.updateSchedule).toHaveBeenCalledTimes(2))
    expect(api.updateSchedule.mock.calls[1][0]).toEqual(first)
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('does not send the disk when a save leaves it alone', async () => {
    api.getSchedule.mockResolvedValue({ ...saved, local_target: DISK })
    api.updateSchedule.mockResolvedValue({ ...saved, local_target: DISK })
    const user = userEvent.setup()
    renderSchedule()

    expect(await screen.findByLabelText(/backup disk/i)).toHaveValue(DISK)
    const cron = screen.getByLabelText(/cron expression/i)
    await user.clear(cron)
    await user.type(cron, '0 3 * * *')
    await user.click(screen.getByRole('button', { name: /save schedule/i }))

    await waitFor(() => expect(api.updateSchedule).toHaveBeenCalledTimes(1))
    // A disk named again is checked for a mount and asks for a system administrator:
    // a cron change must not depend on either.
    expect(api.updateSchedule.mock.calls[0][0]).not.toHaveProperty(
      'local_target',
    )
    expect(api.updateSchedule.mock.calls[0][0]).toMatchObject({
      cron: '0 3 * * *',
      retain_days: 7,
    })
  })

  it('sends an empty target to go back to the engine directory', async () => {
    api.getSchedule.mockResolvedValue({ ...saved, local_target: DISK })
    api.updateSchedule.mockResolvedValue({ ...saved })
    const user = userEvent.setup()
    renderSchedule()

    await user.clear(await screen.findByLabelText(/backup disk/i))
    await user.click(screen.getByRole('button', { name: /save schedule/i }))

    await waitFor(() => expect(api.updateSchedule).toHaveBeenCalledTimes(1))
    expect(api.updateSchedule.mock.calls[0][0]).toMatchObject({
      local_target: '',
      retain_days: 7,
    })
  })
})
