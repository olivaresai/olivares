// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// E4d — the Inspect action is real: the sheet fetches getBackup(id) and
// renders the decoded manifest (engine, tenants, sealed key names) verbatim.
import { renderWithProviders } from '@/test/intel'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { formatBytes } from '@/lib/format'

const { api } = vi.hoisted(() => ({
  api: {
    getBackup: vi.fn(),
  },
}))

vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, drApi: { ...actual.drApi, ...api } }
})

import { BackupInspectSheet } from './backup-inspect-sheet'
import { BackupList } from './backup-list'

beforeEach(() => vi.clearAllMocks())

const detail = {
  id: 'bk_1',
  filename: 'olivares-2026-07-18.drbundle',
  size_bytes: 2048,
  manifest: {
    engine: 'sqlite',
    created_at: '2026-07-18T09:00:00Z',
    tenants: [
      {
        tenant: 'tenant-a',
        head_seq: 2,
        head_hash: 'aa',
        checkpoints: 1,
        verified_at_backup: true,
      },
      {
        tenant: 'tenant-b',
        head_seq: 0,
        head_hash: '',
        checkpoints: 0,
        verified_at_backup: true,
      },
    ],
    keys: [
      { file: 'audit.enc', name: 'audit-signing', role: 'audit' },
      { file: 'license.enc', name: 'license', role: 'other' },
    ],
  },
}

describe('BackupInspectSheet', () => {
  it('fetches and renders the manifest for the inspected backup', async () => {
    api.getBackup.mockResolvedValue(detail)
    renderWithProviders(
      <BackupInspectSheet backupId="bk_1" onClose={vi.fn()} />,
    )

    await waitFor(() => expect(api.getBackup).toHaveBeenCalledWith('bk_1'))
    expect(
      await screen.findByText('olivares-2026-07-18.drbundle'),
    ).toBeInTheDocument()
    expect(screen.getByText('sqlite')).toBeInTheDocument()
    expect(screen.getByText('tenant-a')).toBeInTheDocument()
    expect(screen.getByText('tenant-b')).toBeInTheDocument()
    expect(screen.getByText('audit-signing')).toBeInTheDocument()
    // The size reads as the console's one byte formatter writes it.
    expect(screen.getByText(formatBytes(2048))).toBeInTheDocument()
  })

  it('fetches nothing while closed', () => {
    renderWithProviders(
      <BackupInspectSheet backupId={null} onClose={vi.fn()} />,
    )
    expect(api.getBackup).not.toHaveBeenCalled()
  })
})

const linkReason =
  'the stored path no longer resolves to itself (it, or a folder above it, became a link), so the backup did not follow it; register the folder again at its real path, or replace the link with a bind mount'
const downloadReason = 'model files that download again'

describe('BackupInspectSheet, paths left out', () => {
  it('prints each reason as text under its path and never asks to copy a path by hand', async () => {
    api.getBackup.mockResolvedValue({
      ...detail,
      manifest: {
        ...detail.manifest,
        not_included: [
          {
            kind: 'folder',
            name: 'team-folder',
            path: '/srv/team/linked',
            reason: linkReason,
          },
          {
            kind: 'data',
            name: 'ollama',
            path: '/var/lib/olivares/ollama',
            reason: downloadReason,
          },
        ],
      },
    })
    renderWithProviders(
      <BackupInspectSheet backupId="bk_1" onClose={vi.fn()} />,
    )

    // The reason is the text of the entry itself, not a hover attribute: a keyboard,
    // touch or screen-reader user reads it with the path.
    const linkEntry = (await screen.findByText(`Reason: ${linkReason}`))
      .parentElement as HTMLElement
    expect(linkEntry).toHaveTextContent('/srv/team/linked')
    expect(linkEntry).not.toHaveAttribute('title')
    const downloadEntry = screen.getByText(`Reason: ${downloadReason}`)
      .parentElement as HTMLElement
    expect(downloadEntry).toHaveTextContent('/var/lib/olivares/ollama')

    // With a link reason on the list, the hint must not tell a person to copy the path.
    expect(screen.queryByText(/back them up yourself/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/not copied/i)).not.toBeInTheDocument()
    expect(
      screen.getByText(/reason under each one says what/i),
    ).toBeInTheDocument()
  })
})

describe('BackupList inspect action', () => {
  it('clicking the Eye opens the manifest sheet for that row', async () => {
    api.getBackup.mockResolvedValue(detail)
    const user = userEvent.setup()
    renderWithProviders(
      <BackupList
        data={[
          {
            id: 'bk_1',
            filename: 'olivares-2026-07-18.drbundle',
            size_bytes: 2048,
            created_at: '2026-07-18T09:00:00Z',
            engine: 'sqlite',
            tenant_count: 2,
            notes: '',
          },
        ]}
        isLoading={false}
        onRetry={vi.fn()}
      />,
    )

    expect(screen.getByText(formatBytes(2048))).toBeInTheDocument()
    await user.click(
      screen.getByRole('button', {
        name: 'Inspect olivares-2026-07-18.drbundle',
      }),
    )
    await waitFor(() => expect(api.getBackup).toHaveBeenCalledWith('bk_1'))
    expect(await screen.findByText('tenant-a')).toBeInTheDocument()
  })
})
