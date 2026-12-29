// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { renderWithProviders } from '@/test/intel'
import { runPreviewSnippet, SessionLinkChip } from './session-link-chip'

const known = {
  process_state: 'stopped',
  peers: [],
  reads_conversation: false,
  reads_agent_transcripts: false,
  run_ref: 'run_child',
  canonical_sid: 'osn_child',
  name: 'Fix OAuth redirect',
  provider_driver: 'claude',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'stopped',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: false,
  critical: false,
} as RunDTO

describe('SessionLinkChip', () => {
  it("draws the tool's mark whole and says the state after the name, also to a screen reader", () => {
    renderWithProviders(
      <SessionLinkChip href="/sessions?session=osn_child" runs={[known]} />,
      { auth: {} },
    )
    const chip = screen.getByRole('link', {
      name: 'Open session Fix OAuth redirect, Done',
    })
    const shape = chip.querySelector('[data-shape]')!
    expect(shape).toHaveAttribute('data-shape', 'check')
    expect(chip.lastElementChild).toBe(shape)
    expect(chip.querySelector('[data-testid="tool-mark"]')).not.toBeNull()
  })

  it("is named by the words its writer gave it, so a voice can ask for what it shows, and by the session's own", () => {
    renderWithProviders(
      <SessionLinkChip
        href="/sessions?session=osn_child"
        label="the login work"
        rawLabel="the login work"
        runs={[known]}
      />,
      { auth: {} },
    )
    expect(
      screen.getByRole('link', {
        name: 'the login work, Open session Fix OAuth redirect, Done',
      }),
    ).toHaveTextContent('the login work')
  })

  it('says a session sleeps, and never the engine’s own mark for it', () => {
    const asleep = {
      ...known,
      reason: 'hibernated_on_boot',
      hibernated: true,
    } as RunDTO
    renderWithProviders(
      <SessionLinkChip href="/sessions?session=osn_child" runs={[asleep]} />,
      { auth: {} },
    )
    const chip = screen.getByRole('link', {
      name: 'Open session Fix OAuth redirect, Asleep',
    })
    expect(chip.querySelector('[data-shape]')).toHaveAttribute(
      'data-shape',
      'moon',
    )
    expect(runPreviewSnippet(asleep)).toBeNull()
    expect(runPreviewSnippet({ ...known, reason: 'exit 143' })).toBe('exit 143')
  })

  it('says no state and draws no mark for a session the console does not know', () => {
    renderWithProviders(
      <SessionLinkChip href="/sessions?session=osn_gone" runs={[]} />,
      { auth: {} },
    )
    const chip = screen.getByRole('link', { name: 'Open session gone' })
    expect(chip.querySelector('svg')).toBeNull()
    expect(chip.children).toHaveLength(1)
  })
})
