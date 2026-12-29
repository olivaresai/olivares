// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings > Updates says whether this server installs releases by itself, in every edition,
// and also where the console itself can neither check nor install one.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  consoleApi,
  type AutomaticUpdatesDTO,
  type HealthSummaryDTO,
} from '@/features/console/api'
import {
  UpdatesSettings,
  updatesApi,
} from '@/features/settings/updates-settings'
import { ApiError } from '@/lib/api/errors'
import { renderIntel, screen, waitFor, within } from '@/test/intel'

const NO: AutomaticUpdatesDTO = {
  answer: 'no',
  reason: 'unattended-upgrades is not installed.',
  command: 'sudo apt-get install -y unattended-upgrades',
}

const answer = (automatic_updates?: AutomaticUpdatesDTO) =>
  vi
    .spyOn(consoleApi, 'healthSummary')
    .mockResolvedValue({ automatic_updates } as HealthSummaryDTO)

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(updatesApi, 'get').mockRejectedValue(
    new ApiError(501, 'updates_unavailable', 'unavailable'),
  )
})

describe('Settings > Updates: automatic updates', () => {
  it('gives the answer, its reason and the command where the console cannot install', async () => {
    answer(NO)
    renderIntel(<UpdatesSettings />, { auth: {} })
    const title = await screen.findByRole('heading', {
      name: 'Automatic updates',
    })
    const card = title.closest<HTMLElement>('[data-slot="card"]')!
    expect(
      within(card).getByText(
        'This server does not install Olivares AI releases by itself.',
      ),
    ).toBeVisible()
    // The reason is the engine's English sentence, and says so to a screen reader.
    expect(within(card).getByText(NO.reason)).toHaveAttribute('lang', 'en')
    expect(within(card).getByText(NO.command!)).toBeVisible()
    expect(within(card).queryByRole('alert')).toBeNull()
    expect(card).not.toHaveAttribute('data-tone')
  })

  it('shows no card when the engine gives no answer', async () => {
    const read = answer()
    renderIntel(<UpdatesSettings />, { auth: {} })
    await screen.findByText(/Updates cannot be installed from the console/)
    await waitFor(() => expect(read).toHaveBeenCalled())
    expect(screen.queryByText('Automatic updates')).toBeNull()
  })
})
