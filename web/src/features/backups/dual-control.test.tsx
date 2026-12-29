// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api } = vi.hoisted(() => ({
  api: {
    listPendingRestores: vi.fn(),
    approveRestore: vi.fn(),
    getSchedule: vi.fn(),
    updateSchedule: vi.fn(),
  },
}))

vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, drApi: { ...actual.drApi, ...api } }
})

// Decouple from i18n/toast/auth — exercise the component logic + the api call shape.
vi.mock('@/lib/hooks/use-privileged-mutation', () => ({
  usePrivilegedMutation: (opts: {
    mutationFn: (vars: unknown) => Promise<unknown>
    onDone?: (d: unknown, vars: unknown) => void
    onError?: (error: unknown, vars: unknown) => boolean
  }) => ({
    mutate: async (vars: unknown) => {
      try {
        opts.onDone?.(await opts.mutationFn(vars), vars)
      } catch (error) {
        if (!opts.onError?.(error, vars)) throw error
      }
    },
    isPending: false,
  }),
}))

import { ApiError } from '@/lib/api/errors'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { useClientSettings } from '@/features/settings/preferences'
import { drKeys } from './api'
import { BackupProtectionStatus, BackupSchedule } from './backup-schedule'
import { PendingRestores } from './pending-restores'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => vi.clearAllMocks())

describe('PendingRestores (dual-control queue)', () => {
  it('renders nothing when there are no pending restores', async () => {
    api.listPendingRestores.mockResolvedValue({ items: [] })
    const { container } = wrap(<PendingRestores />)
    await waitFor(() => expect(api.listPendingRestores).toHaveBeenCalled())
    expect(container.textContent).not.toMatch(/awaiting approval/i)
  })

  it('lists a pending restore with its initiator and an approve action', async () => {
    api.listPendingRestores.mockResolvedValue({
      items: [
        {
          request_id: 'drr_abc',
          upload_id: 'restore-upload-xyz.drbundle',
          initiator: 'alice',
          created_at: '2026-07-09T10:00:00Z',
        },
      ],
    })
    wrap(<PendingRestores />)
    expect(await screen.findByText(/awaiting approval/i)).toBeInTheDocument()
    expect(screen.getByText('alice')).toBeInTheDocument()
    expect(screen.getByText('drr_abc')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /approve/i })).toBeInTheDocument()
  })

  it('keeps the approve action and its dialog out of a brand accent (trust chrome)', async () => {
    api.listPendingRestores.mockResolvedValue({
      items: [
        {
          request_id: 'drr_abc',
          upload_id: 'restore-upload-xyz.drbundle',
          initiator: 'alice',
          created_at: '2026-07-09T10:00:00Z',
        },
      ],
    })
    wrap(<PendingRestores />)
    const row = await screen.findByRole('button', { name: /approve/i })
    expect(row.closest('[data-trust-chrome]')).not.toBeNull()
    await userEvent.click(row)
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveAttribute('data-trust-chrome')
  })
})

describe('BackupSchedule before the first backup', () => {
  it('says the restore test has nothing to test yet, and not once a backup ran', async () => {
    const fresh = {
      enabled: true,
      cron: '0 2 * * *',
      retain_days: 30,
      verify_cron: '0 3 * * 0',
    }
    api.getSchedule.mockResolvedValue(fresh)
    const { unmount } = wrap(<BackupSchedule />)
    expect(await screen.findByText(/nothing to test yet/i)).toBeVisible()
    unmount()
    api.getSchedule.mockResolvedValue({
      ...fresh,
      last_run: '2026-10-26T02:00:00Z',
      last_run_status: 'completed',
    })
    wrap(<BackupSchedule />)
    expect(await screen.findByText(/last verification/i)).toBeVisible()
    expect(screen.queryByText(/nothing to test yet/i)).toBeNull()
  })
})

describe('BackupSchedule dual-control toggle', () => {
  it.each([false, true])(
    'a re-read preserves drafts, and takes over a restore gate somebody else set (%s)',
    async (policyChanged) => {
      const saved = {
        enabled: true,
        cron: '0 2 * * *',
        retain_days: 30,
        verify_cron: '0 3 * * 0',
        last_backup: '2026-10-28T01:00:00Z',
        backup_age_seconds: 0,
      }
      api.getSchedule.mockResolvedValue(saved)
      const qc = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      render(
        <QueryClientProvider client={qc}>
          <BackupSchedule />
        </QueryClientProvider>,
      )
      const weekly = await screen.findByLabelText(/verification schedule/i)
      await userEvent.clear(weekly)
      await userEvent.type(weekly, '0 4 * * 0')
      const bucket = screen.getByLabelText(/offsite bucket/i)
      await userEvent.type(bucket, 'recovery')
      api.getSchedule.mockResolvedValue({
        ...saved,
        backup_age_seconds: 7200,
        require_dual_control_restore: policyChanged ? true : undefined,
      })
      await act(async () => {
        await qc.refetchQueries({ queryKey: drKeys.schedule() })
      })
      await screen.findByText(/2 hours old/)
      expect(weekly).toHaveValue('0 4 * * 0')
      expect(bucket).toHaveValue('recovery')
      if (policyChanged) {
        expect(
          screen.getByLabelText(/require dual-control for restore/i),
        ).toBeChecked()
        // The rest of their version is replaced only when the person says so.
        expect(
          screen.getByText(/A newer version was saved while you were editing/),
        ).toBeVisible()
        api.updateSchedule.mockResolvedValue({})
        await userEvent.click(
          screen.getByRole('button', { name: 'Save mine over it' }),
        )
        await waitFor(() =>
          expect(api.updateSchedule).toHaveBeenCalledWith(
            expect.objectContaining({
              verify_cron: '0 4 * * 0',
              require_dual_control_restore: true,
            }),
          ),
        )
      } else {
        expect(
          screen.getByRole('button', { name: /save schedule/i }),
        ).toBeEnabled()
      }
    },
  )
  it('writes nothing over a schedule somebody else saved behind the open page', async () => {
    const saved = { enabled: true, cron: '0 2 * * *', retain_days: 30 }
    api.getSchedule.mockResolvedValue(saved)
    wrap(<BackupSchedule />)
    const cron = await screen.findByLabelText(/cron expression/i)
    await userEvent.clear(cron)
    await userEvent.type(cron, '0 5 * * *')
    api.updateSchedule.mockClear()
    api.getSchedule.mockResolvedValue({ ...saved, retain_days: 90 })
    await userEvent.click(
      screen.getByRole('button', { name: /save schedule/i }),
    )
    expect(
      await screen.findByText(
        /A newer version was saved while you were editing/,
      ),
    ).toBeVisible()
    expect(api.updateSchedule).not.toHaveBeenCalled()
    expect(cron).toHaveValue('0 5 * * *')
    await userEvent.click(
      screen.getByRole('button', { name: 'Load the newer version' }),
    )
    expect(cron).toHaveValue('0 2 * * *')
  })
  it('shows failed verification independently and saves weekly cadence and offsite references', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: true,
      cron: '0 2 * * *',
      retain_days: 30,
      verify_cron: '0 3 * * 0',
      last_run_status: 'completed',
      last_verify_status: 'failed',
      last_verify_error: 'bundle authentication failed',
      rpo_hours: 24,
    })
    api.updateSchedule.mockResolvedValue({})
    wrap(<BackupSchedule />)
    expect(
      await screen.findByText('bundle authentication failed'),
    ).toBeVisible()
    const weekly = screen.getByLabelText(/verification schedule/i)
    await userEvent.clear(weekly)
    await userEvent.type(weekly, '0 4 * * 0')
    await userEvent.type(screen.getByLabelText(/offsite bucket/i), 'recovery')
    await userEvent.type(
      screen.getByLabelText(/credential reference/i),
      'store:dr/offsite',
    )
    await userEvent.click(
      screen.getByRole('button', { name: /save schedule/i }),
    )
    await waitFor(() =>
      expect(api.updateSchedule).toHaveBeenCalledWith(
        expect.objectContaining({
          verify_cron: '0 4 * * 0',
          offsite: expect.objectContaining({
            bucket: 'recovery',
            credential_ref: 'store:dr/offsite',
          }),
        }),
      ),
    )
  })
  it.each([
    ['none', /does not lock new copies/i],
    ['governance', /does not lock new copies/i],
    ['no_default', /does not lock new copies/i],
    ['unknown', /could not read the object lock/i],
  ])(
    'warns when the offsite bucket lock is %s',
    async (offsite_lock, warning) => {
      api.getSchedule.mockResolvedValue({
        enabled: true,
        cron: '0 2 * * *',
        retain_days: 30,
        offsite: {
          bucket: 'recovery',
          credential_ref: 'store:dr/offsite',
          gfs: { daily: 7, weekly: 4, monthly: 12, yearly: 0, keep_last: 1 },
        },
        offsite_lock,
      })
      wrap(<BackupSchedule />)
      expect(await screen.findByText(warning)).toBeVisible()
    },
  )
  it('names the COMPLIANCE mode as code, without raw backticks', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: true,
      cron: '0 2 * * *',
      retain_days: 30,
      offsite: {
        bucket: 'recovery',
        credential_ref: 'store:dr/offsite',
        gfs: { daily: 7, weekly: 4, monthly: 12, yearly: 0, keep_last: 1 },
      },
      offsite_lock: 'none',
    })
    wrap(<BackupSchedule />)
    const warning = await screen.findByText(/does not lock new copies/i)
    expect(warning.textContent).not.toContain('`')
    const modes = within(warning).getAllByText('COMPLIANCE')
    expect(modes.map((m) => m.tagName)).toEqual(['CODE', 'CODE'])
  })
  it('does not warn about a bucket with a default COMPLIANCE lock', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: true,
      cron: '0 2 * * *',
      retain_days: 30,
      offsite: {
        bucket: 'recovery',
        credential_ref: 'store:dr/offsite',
        gfs: { daily: 7, weekly: 4, monthly: 12, yearly: 0, keep_last: 1 },
      },
      offsite_lock: 'compliance',
    })
    wrap(<BackupSchedule />)
    expect(await screen.findByText(/last backup/i)).toBeVisible()
    expect(screen.queryByText(/does not lock new copies/i)).toBeNull()
    expect(screen.queryByText(/could not read the object lock/i)).toBeNull()
  })
  it('renders the restore command in its explanation without raw backticks', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: false,
      cron: '',
      retain_days: 30,
      require_dual_control_restore: false,
    })
    wrap(<BackupSchedule />)
    const command = await screen.findByText('olivares dr restore')
    expect(command.tagName).toBe('CODE')
    const hint = command.closest('p')!
    expect(hint.textContent).not.toContain('`')
    expect(
      within(hint).getByRole('button', { name: 'Copy command' }),
    ).toBeInTheDocument()
  })

  it('persists require_dual_control_restore when toggled and saved', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: false,
      cron: '',
      retain_days: 30,
      require_dual_control_restore: false,
    })
    api.updateSchedule.mockResolvedValue({})
    wrap(<BackupSchedule />)

    const toggle = await screen.findByLabelText(
      /require dual-control for restore/i,
    )
    await userEvent.click(toggle)
    await userEvent.click(
      screen.getByRole('button', { name: /save schedule/i }),
    )

    await waitFor(() =>
      expect(api.updateSchedule).toHaveBeenCalledWith(
        expect.objectContaining({ require_dual_control_restore: true }),
      ),
    )
  })

  // Disarming the gate is deliberately NOT immediate: the engine records
  // the request, keeps holding restores, and reports the gate as still on. With
  // nothing rendered, the toggle springing back to ON after a save reads as a
  // failed save — so the pending removal has to be visible and dated.
  it('shows a pending disarm instead of a toggle that silently springs back', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: false,
      cron: '',
      retain_days: 30,
      require_dual_control_restore: true,
      dual_control_disarm_effective_at: '2026-08-07T14:16:10Z',
    })
    wrap(<BackupSchedule />)

    const toggle = await screen.findByLabelText(
      /require dual-control for restore/i,
    )
    // The gate is still ARMED while the removal is pending, and the switch shows
    // what actually gates a restore, not what was last asked for.
    expect(toggle).toBeChecked()

    const note = await screen.findByText(/removal requested/i)
    expect(note).toHaveAttribute('role', 'status')
    expect(note.textContent ?? '').toMatch(/removal requested/i)
    expect(note.textContent ?? '').toMatch(
      new RegExp(new Date('2026-08-07T14:16:10Z').getFullYear().toString()),
    )
    // It must say the gate still holds — a note that only gave a date would read
    // as "already off, effective later".
    expect(note.textContent ?? '').toMatch(/second administrator/i)
  })

  it.each(LANGUAGE_CODES)(
    'formats the pending disarm in the selected %s language and clock',
    async (language) => {
      const previousLanguage = i18n.language
      const previousClock = useClientSettings.getState().clock
      const effectiveAt = '2026-08-07T14:16:10Z'
      api.getSchedule.mockResolvedValue({
        enabled: false,
        cron: '',
        retain_days: 30,
        require_dual_control_restore: true,
        dual_control_disarm_effective_at: effectiveAt,
      })
      // A language switch fetches that language's auth dictionary, which this view does
      // not use. It answers empty, so the test reads nothing from the tree
      // (src/test/disk-reads.ts).
      const online = globalThis.fetch
      const dictionaries = vi.spyOn(globalThis, 'fetch')
      dictionaries.mockImplementation((input, init) => {
        if (!/\/(i18n|locales)\//.test(String(input)))
          return online(input, init)
        return Promise.resolve(new Response('{}'))
      })
      try {
        await act(async () => {
          await i18n.changeLanguage(language)
        })
        useClientSettings.getState().setClock('24')
        wrap(<BackupSchedule />)
        const when = new Intl.DateTimeFormat(language, {
          dateStyle: 'medium',
          timeStyle: 'short',
          hourCycle: 'h23',
        }).format(new Date(effectiveAt))
        expect(
          await screen.findByText(
            i18n.t('backups:schedule.dualControlDisarmPending', { when }),
          ),
        ).toHaveAttribute('role', 'status')
      } finally {
        await act(async () => {
          await i18n.changeLanguage(previousLanguage)
        })
        useClientSettings.getState().setClock(previousClock)
        dictionaries.mockRestore()
      }
    },
  )

  // WHO asked is the load-bearing half of a two-person control: the second
  // administrator is being asked to let a removal stand, and until now the engine sent
  // the requester (dual_control_disarm_requested_by) while no component read it.
  it('names WHO requested the removal, not only when it lands', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: false,
      cron: '',
      retain_days: 30,
      require_dual_control_restore: true,
      dual_control_disarm_effective_at: '2026-08-07T14:16:10Z',
      dual_control_disarm_requested_by: 'ada@acme.example',
    })
    wrap(<BackupSchedule />)
    // Wait for the FORM, not for role=status: the loading spinner carries that role
    // too, so asserting on the first match reads an empty node and the cell passes or
    // fails for a reason that has nothing to do with the attribution.
    await screen.findByLabelText(/require dual-control for restore/i)

    const note = await screen.findByText(/removal requested/i)
    expect(note).toHaveAttribute('role', 'status')
    expect(note.textContent ?? '').toMatch(/ada@acme\.example/)
    // The date half must survive alongside it, so this does not pass by replacing
    // one fact with another.
    expect(note.textContent ?? '').toMatch(/second administrator/i)
  })

  // An empty value means the reference carries NO ACCOUNT ATTRIBUTION — a legacy token
  // actor, say — and never "nobody requested it". Interpolating it anyway would print a
  // blank where the operator reads an identity, so the attribution clause is omitted
  // rather than rendered empty. Without this cell the guard is a one-branch guard and an
  // always-true condition would look identical.
  it('omits the attribution clause when the requester is not attributable', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: false,
      cron: '',
      retain_days: 30,
      require_dual_control_restore: true,
      dual_control_disarm_effective_at: '2026-08-07T14:16:10Z',
      dual_control_disarm_requested_by: '',
    })
    wrap(<BackupSchedule />)
    await screen.findByLabelText(/require dual-control for restore/i)

    const note = await screen.findByText(/removal requested/i)
    expect(note).toHaveAttribute('role', 'status')
    // The pending note still appears in full …
    expect(note.textContent ?? '').toMatch(/removal requested/i)
    expect(note.textContent ?? '').toMatch(/second administrator/i)
    // … and carries no dangling "Requested by" with nothing after it.
    expect(note.textContent ?? '').not.toMatch(/requested by/i)
  })

  it('shows no pending-disarm note when none is pending', async () => {
    api.getSchedule.mockResolvedValue({
      enabled: false,
      cron: '',
      retain_days: 30,
      require_dual_control_restore: true,
    })
    wrap(<BackupSchedule />)
    await screen.findByLabelText(/require dual-control for restore/i)
    expect(screen.queryByText(/removal requested/i)).not.toBeInTheDocument()
  })
})

describe('Backups: a read that failed', () => {
  it('says the schedule could not be read and offers no form that would save over it', async () => {
    api.getSchedule.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    const user = userEvent.setup()
    wrap(<BackupSchedule />)

    expect(
      await screen.findByText('Could not load the backup schedule.'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /save schedule/i })).toBeNull()
    expect(screen.queryByText('Disabled')).toBeNull()
    expect(screen.queryByLabelText(/offsite bucket/i)).toBeNull()
    await user.click(screen.getByRole('button', { name: /retry/i }))
    await waitFor(() => expect(api.getSchedule).toHaveBeenCalledTimes(2))
  })

  it('draws no form while the first read waits for the network', async () => {
    onlineManager.setOnline(false)
    try {
      api.getSchedule.mockResolvedValue({
        enabled: true,
        cron: '0 2 * * *',
        retain_days: 30,
      })
      wrap(<BackupSchedule />)

      expect(await screen.findByText('Loading schedule...')).toBeInTheDocument()
      expect(
        screen.queryByRole('button', { name: /save schedule/i }),
      ).toBeNull()
      expect(screen.queryByText('Disabled')).toBeNull()
      expect(api.getSchedule).not.toHaveBeenCalled()
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('keeps the real schedule, and saves it, when a refresh after a good read fails', async () => {
    const saved = { enabled: true, cron: '0 2 * * *', retain_days: 30 }
    api.getSchedule.mockResolvedValue(saved)
    api.updateSchedule.mockResolvedValue(saved)
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={qc}>
        <BackupSchedule />
      </QueryClientProvider>,
    )
    const retain = await screen.findByLabelText(/retention/i)
    api.getSchedule.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    await act(async () => {
      await qc.refetchQueries({ queryKey: drKeys.schedule() })
    })

    expect(screen.getByLabelText(/cron expression/i)).toHaveValue('0 2 * * *')
    await userEvent.clear(retain)
    await userEvent.type(retain, '14')
    // The save reads the stored version first.
    api.getSchedule.mockResolvedValue(saved)
    await userEvent.click(
      screen.getByRole('button', { name: /save schedule/i }),
    )
    await waitFor(() =>
      expect(api.updateSchedule).toHaveBeenCalledWith(
        expect.objectContaining({
          enabled: true,
          cron: '0 2 * * *',
          retain_days: 14,
        }),
      ),
    )
  })

  it('says the protection status could not be read instead of showing nothing', async () => {
    api.getSchedule.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    wrap(<BackupProtectionStatus />)

    expect(
      await screen.findByText('Could not load the backup schedule.'),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
  })

  it('says the restores awaiting approval could not be read instead of hiding them', async () => {
    api.listPendingRestores.mockRejectedValue(
      new ApiError(500, 'internal', 'boom'),
    )
    wrap(<PendingRestores />)

    expect(
      await screen.findByText('Could not load the restores awaiting approval.'),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
  })
})
