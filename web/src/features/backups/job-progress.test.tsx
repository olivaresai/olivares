// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import type { DRJob } from './types'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import './i18n'

const stream = vi.hoisted(() => ({
  snapshot: undefined as ((job: DRJob) => void) | undefined,
}))
vi.mock('@/features/shared/sse', () => ({
  useLiveStream: (options: { onSnapshot: (job: DRJob) => void }) => {
    stream.snapshot = options.onSnapshot
    return { status: 'open' }
  },
}))
import { JobProgress } from './job-progress'
import { drKeys } from './api'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

function show(jobId: string) {
  const client = new QueryClient()
  for (const key of [
    drKeys.backups(),
    drKeys.jobs(),
    drKeys.pending(),
    drKeys.schedule(),
  ]) {
    client.setQueryData(key, { items: [] })
  }
  const onFinished = vi.fn()
  const view = render(
    <QueryClientProvider client={client}>
      <JobProgress jobId={jobId} onFinished={onFinished} />
    </QueryClientProvider>,
  )
  return { client, onFinished, ...view }
}

it('shows the engine custody warning and preservation receipt when restore completes', () => {
  const receipt =
    'Sealer keys NOT restored: secret-store.key; previous state preserved as *.pre-restore-job'
  show('restore-job')
  act(() =>
    stream.snapshot?.({
      id: 'restore-job',
      kind: 'restore',
      status: 'completed',
      phase: 'restart_required',
      progress: 100,
      created_at: '',
      notes: receipt,
    }),
  )
  expect(screen.getByRole('status')).toHaveTextContent(receipt)
})

it('names each path a backup failed with unknown_content does not carry and what to do', () => {
  show('unknown-job')
  act(() =>
    stream.snapshot?.({
      id: 'unknown-job',
      kind: 'backup',
      status: 'failed',
      failure_reason: 'unknown_content',
      phase: 'complete',
      progress: 100,
      created_at: '',
      unknown_content: [
        '/var/lib/olivares/stray-notes.txt',
        '/var/lib/olivares/old-exports',
      ],
    }),
  )
  const notice = screen.getByRole('alert')
  expect(notice).toHaveTextContent('/var/lib/olivares/stray-notes.txt')
  expect(notice).toHaveTextContent('/var/lib/olivares/old-exports')
  expect(notice).toHaveTextContent(
    'OLIVARES_DR_LEAVE_OUT=stray-notes.txt,old-exports',
  )
  expect(notice).toHaveTextContent('/etc/olivares/olivares.env')
  expect(screen.getByText('Failed')).toBeInTheDocument()
})

it.each([
  ['backup', 'completed'],
  ['backup', 'failed'],
  ['restore', 'completed'],
  ['restore', 'failed'],
])(
  'refreshes %s job caches once when %s, not while running',
  (kind, status) => {
    const { client, onFinished } = show('job-1')
    const snapshot: DRJob = {
      id: 'job-1',
      kind,
      status: 'running',
      phase: 'working',
      progress: 50,
      created_at: '',
    }
    const keys = [drKeys.backups(), drKeys.jobs(), drKeys.pending()]
    act(() => stream.snapshot?.(snapshot))
    for (const key of keys)
      expect(client.getQueryState(key)?.isInvalidated).toBe(false)
    expect(onFinished).not.toHaveBeenCalled()
    const terminal = { ...snapshot, status, progress: 100 }
    act(() => stream.snapshot?.(terminal))
    for (const key of keys)
      expect(client.getQueryState(key)?.isInvalidated).toBe(true)
    expect(client.getQueryState(drKeys.schedule())?.isInvalidated).toBe(false)
    // A reconnect can replay the terminal snapshot: it must not refetch again.
    for (const key of keys) client.setQueryData(key, { items: [] })
    act(() => stream.snapshot?.(terminal))
    for (const key of keys)
      expect(client.getQueryState(key)?.isInvalidated).toBe(false)
    expect(onFinished).toHaveBeenCalledTimes(1)
  },
)

it.each(LANGUAGE_CODES)('names restore progress in %s', async (language) => {
  const previous = i18n.language
  // A language switch fetches that language's auth dictionary, which this view does
  // not use. It answers empty, so the test reads nothing from the tree
  // (src/test/disk-reads.ts).
  const online = globalThis.fetch
  const dictionaries = vi.spyOn(globalThis, 'fetch')
  dictionaries.mockImplementation((input, init) => {
    if (!/\/(i18n|locales)\//.test(String(input))) return online(input, init)
    return Promise.resolve(new Response('{}'))
  })
  try {
    await act(async () => {
      await i18n.changeLanguage(language)
    })
    show('localized-restore')
    const snapshot: DRJob = {
      id: 'localized-restore',
      kind: 'restore',
      status: 'pending',
      phase: 'preparing',
      progress: 0,
      created_at: '',
    }
    act(() => stream.snapshot?.(snapshot))
    expect(screen.getByText(i18n.t('backups:job.status.pending'))).toBeVisible()
    expect(
      screen.getByText(i18n.t('backups:job.phases.preparing')),
    ).toBeVisible()
    act(() =>
      stream.snapshot?.({
        ...snapshot,
        status: 'completed',
        phase: 'restart_required',
        progress: 100,
      }),
    )
    expect(
      screen.getByText(i18n.t('backups:job.phases.restart_required')),
    ).toBeVisible()
    expect(screen.queryByText('restart_required')).not.toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAccessibleName(
      i18n.t('backups:job.progressAria', {
        phase: i18n.t('backups:job.phases.restart_required'),
        progress: 100,
      }),
    )
  } finally {
    await act(async () => {
      await i18n.changeLanguage(previous)
    })
    dictionaries.mockRestore()
  }
})
