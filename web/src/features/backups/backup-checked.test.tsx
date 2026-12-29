// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The table of copies says which copy the scheduled restore test checked, from the
// schedule's last_verify_bundle, and claims nothing for the copies it did not check.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import type { ReactElement } from 'react'
import { describe, expect, it } from 'vitest'
import { formatDateTime } from '@/lib/format'
import { BackupList } from './backup-list'
import './i18n'
import type { BackupListItem } from './types'

const copy = (filename: string, created_at: string): BackupListItem => ({
  id: filename,
  filename,
  size_bytes: 2048,
  created_at,
  engine: 'sqlite',
  tenant_count: 1,
  notes: '',
})
const older = copy('olivares-20261110-030000.drbundle', '2026-11-10T03:00:00Z')
const newer = copy('olivares-20261111-030000.drbundle', '2026-11-11T03:00:00Z')
const at = '2026-11-12T03:00:00Z'

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const rowOf = (filename: string) =>
  screen.getAllByRole('row').find((r) => r.textContent?.includes(filename))!

describe('the table of copies: Checked', () => {
  it('marks the copy the last restore test checked, and only that one', () => {
    wrap(
      <BackupList
        data={[newer, older]}
        isLoading={false}
        onRetry={() => {}}
        checked={{
          last_verify_bundle: newer.filename,
          last_verify_status: 'completed',
          last_verify: at,
        }}
      />,
    )
    expect(
      screen.getByRole('columnheader', { name: 'Checked' }),
    ).toBeInTheDocument()
    expect(
      within(rowOf(newer.filename)).getByText(`Checked ${formatDateTime(at)}`),
    ).toBeInTheDocument()
    expect(
      within(rowOf(older.filename)).queryByText(/^Checked/),
    ).not.toBeInTheDocument()
    expect(
      within(rowOf(older.filename)).getByText('Not reported'),
    ).toBeInTheDocument()
  })

  it('says a failed restore test failed on the copy it checked', () => {
    wrap(
      <BackupList
        data={[newer, older]}
        isLoading={false}
        onRetry={() => {}}
        checked={{
          last_verify_bundle: newer.filename,
          last_verify_status: 'failed',
          last_verify: at,
        }}
      />,
    )
    expect(
      within(rowOf(newer.filename)).getByText('Check failed'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/^Checked /)).not.toBeInTheDocument()
  })

  it('says a restore test of a copy that misses unknown content is incomplete', () => {
    wrap(
      <BackupList
        data={[newer, older]}
        isLoading={false}
        onRetry={() => {}}
        checked={{
          last_verify_bundle: newer.filename,
          last_verify_status: 'failed',
          last_verify_failure_reason: 'unknown_content',
          last_verify: at,
        }}
      />,
    )
    expect(
      within(rowOf(newer.filename)).getByText(
        `Checked ${formatDateTime(at)}, incomplete`,
      ),
    ).toBeInTheDocument()
  })

  it('does not say a check failed on the copy when the server stopped during it', () => {
    wrap(
      <BackupList
        data={[newer, older]}
        isLoading={false}
        onRetry={() => {}}
        checked={{
          last_verify_bundle: newer.filename,
          last_verify_status: 'failed',
          last_verify_failure_reason: 'interrupted',
          last_verify: at,
        }}
      />,
    )
    expect(
      within(rowOf(newer.filename)).getByText('Not reported'),
    ).toBeInTheDocument()
    expect(screen.queryByText('Check failed')).not.toBeInTheDocument()
  })
})
