// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The engine asks for the administrative step-up before a backup is downloaded
// or deleted, and with the dual-control gate armed it holds a delete (202) until a
// distinct administrator account deletes the same backup. The list says both.
// Restoring one asks for the same step-up; approving a held restore
// offers it through the same path.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '@/lib/api/errors'
import { useStepUpStore } from '@/stores/step-up'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

const raw = vi.hoisted(() => ({ apiFetchRaw: vi.fn() }))
vi.mock('@/lib/api/client', async (orig) => ({
  ...((await orig()) as object),
  apiFetchRaw: raw.apiFetchRaw,
}))

const api = vi.hoisted(() => ({
  deleteBackup: vi.fn(),
  listPendingRestores: vi.fn(),
  approveRestore: vi.fn(),
}))
vi.mock('./api', async (orig) => {
  const actual = (await orig()) as typeof import('./api')
  return { ...actual, drApi: { ...actual.drApi, ...api } }
})

import { BackupList } from './backup-list'
import { PendingRestores } from './pending-restores'
import type { BackupListItem } from './types'

const backup: BackupListItem = {
  id: 'olivares-20261112-090000-sqlite.drbundle',
  filename: 'olivares-20261112-090000-sqlite.drbundle',
  size_bytes: 2048,
  created_at: '2026-11-12T09:00:00Z',
  engine: 'sqlite',
  tenant_count: 2,
  notes: '',
}

let qc: QueryClient | undefined
function wrap(ui: ReactElement) {
  qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

describe('BackupList delete and download', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useStepUpStore.getState().clear()
  })
  afterEach(() => {
    useStepUpStore.getState().clear()
    qc?.clear()
  })

  it('says a delete held by the dual-control gate is waiting, not done', async () => {
    api.deleteBackup.mockResolvedValue({
      awaiting_approval: true,
      request_id: 'drd_1',
      initiator: 'user:a',
    })
    const user = userEvent.setup()
    wrap(<BackupList data={[backup]} isLoading={false} onRetry={vi.fn()} />)

    await user.click(
      screen.getByRole('button', { name: `Delete ${backup.filename}` }),
    )
    await user.click(await screen.findByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(String(toast.success.mock.calls[0][0])).toContain(
      'a second administrator account must delete this backup too',
    )
    expect(String(toast.success.mock.calls[0][0])).not.toBe('Backup deleted')
  })

  it('shows who asked for a pending delete and what deleting it does', async () => {
    const user = userEvent.setup()
    wrap(
      <BackupList
        data={[{ ...backup, delete_requested_by: 'user:a' }]}
        isLoading={false}
        onRetry={vi.fn()}
      />,
    )
    expect(screen.getByText('Delete requested by user:a')).toBeInTheDocument()

    await user.click(
      screen.getByRole('button', { name: `Delete ${backup.filename}` }),
    )
    expect(
      await screen.findByText(/user:a asked to delete/),
    ).toBeInTheDocument()
  })

  it('offers the step-up when a download needs it, without an error toast', async () => {
    raw.apiFetchRaw.mockRejectedValue(
      new ApiError(403, 'step_up_required', 'assurance level too low'),
    )
    const user = userEvent.setup()
    wrap(<BackupList data={[backup]} isLoading={false} onRetry={vi.fn()} />)

    await user.click(
      screen.getByRole('button', { name: `Download ${backup.filename}` }),
    )

    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(useStepUpStore.getState().request?.retry).toBeTypeOf('function')
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('offers the step-up when approving a restore needs it, without an error toast', async () => {
    api.listPendingRestores.mockResolvedValue({
      items: [
        {
          request_id: 'drr_1',
          upload_id: 'upload-1',
          initiator: 'user:a',
          created_at: '2026-11-14T09:00:00Z',
        },
      ],
    })
    api.approveRestore.mockRejectedValue(
      new ApiError(403, 'step_up_required', 'assurance level too low'),
    )
    const user = userEvent.setup()
    wrap(<PendingRestores />)

    await user.click(
      await screen.findByRole('button', { name: 'Approve & Restore' }),
    )
    await user.type(
      screen.getByLabelText('Passphrase', { exact: true }),
      'correct horse battery staple',
    )
    await user.click(screen.getByRole('button', { name: 'Approve & Restore' }))
    await user.type(
      screen.getByRole('textbox', { name: /confirmation phrase/i }),
      'RESTORE',
    )
    await user.click(
      screen.getByRole('button', { name: 'Approve & Restore Now' }),
    )

    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(api.approveRestore).toHaveBeenCalledWith('upload-1', {
      request_id: 'drr_1',
      passphrase: 'correct horse battery staple',
    })
    expect(useStepUpStore.getState().request?.retry).toBeTypeOf('function')
    expect(toast.error).not.toHaveBeenCalled()
  })
})
