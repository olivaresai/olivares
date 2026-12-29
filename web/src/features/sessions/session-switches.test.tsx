// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The line a conversation carries where the session changed its effort or its account.
import { screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, testUserPrincipal } from '@/test/intel'

const api = vi.hoisted(() => ({ runEvents: vi.fn(), listProfiles: vi.fn() }))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))

import type { RunDTO } from '@/lib/api/sessions/types'
import type { ConversationItem } from './conversation-frames'
import { useSwitchLines, withSwitchLines } from './session-switches'

const RUN = {
  run_ref: 'run_1',
  state: 'idle',
  provider_driver: 'claude',
  acts_for: { kind: 'user', user_id: 'olivia' },
} as RunDTO

const event = (seq: number, detail: string, name = 'switched') => ({
  seq,
  event: name,
  detail,
  at: `2026-03-02T10:0${seq}:00Z`,
})

/** The lines as a reader sees them. */
function Lines({ enabled = true }: { enabled?: boolean }) {
  const lines = useSwitchLines(RUN, enabled)
  return (
    <ul>
      {lines.map((line) => (
        <li key={line.id}>{line.summary}</li>
      ))}
    </ul>
  )
}
const show = (user = 'olivia', enabled = true) =>
  renderIntel(<Lines enabled={enabled} />, {
    auth: { principal: testUserPrincipal(user, 1) },
  })

beforeEach(() => {
  vi.clearAllMocks()
  api.listProfiles.mockResolvedValue({
    items: [
      { profile_ref: 'ppf_a', driver: 'claude', display_name: 'Work' },
      { profile_ref: 'ppf_b', driver: 'claude', display_name: 'Spare' },
    ],
    has_more: false,
  })
})

describe('useSwitchLines', () => {
  it('says what the effort was and is, and leaves a change of model to the tool', async () => {
    api.runEvents.mockResolvedValue({
      items: [
        event(1, 'started', 'started'),
        event(
          2,
          'switched (in_place_relaunch): profile ppf_a->ppf_a, model opus->opus, effort medium->high',
        ),
        event(
          3,
          'switched (live_hot): profile ppf_a->ppf_a, model opus->haiku, effort high->high',
        ),
      ],
      has_more: false,
    })
    show()
    expect(await screen.findByRole('listitem')).toHaveTextContent(
      /Effort changed: Medium → High$/,
    )
    expect(api.listProfiles).not.toHaveBeenCalled()
  })

  it('names the two accounts, never a reference', async () => {
    api.runEvents.mockResolvedValue({
      items: [
        event(
          1,
          'switched (in_place_relaunch): profile ppf_a->ppf_b, model opus->opus, effort ->',
        ),
        event(
          2,
          'switched (in_place_relaunch): profile ppf_b->ppf_gone, model opus->opus, effort ->low',
        ),
      ],
      has_more: false,
    })
    show()
    await waitFor(() =>
      expect(screen.getAllByRole('listitem')[0]).toHaveTextContent(
        /Account changed: Work → Spare$/,
      ),
    )
    expect(screen.getAllByRole('listitem')[1]).toHaveTextContent(
      /Account changed · Effort changed: .+ → Low$/,
    )
    expect(document.body).not.toHaveTextContent('ppf_')
  })

  it('writes no line for a change whose outcome is unknown', async () => {
    api.runEvents.mockResolvedValue({
      items: [
        event(1, 'switch outcome unknown (live_hot): profile ppf_a->ppf_b'),
      ],
      has_more: false,
    })
    show()
    await waitFor(() => expect(api.runEvents).toHaveBeenCalledOnce())
    expect(screen.queryByRole('listitem')).toBeNull()
  })

  it("does not read the ledger of another person's session, nor before it is asked", () => {
    show('someone-else')
    show('olivia', false)
    expect(api.runEvents).not.toHaveBeenCalled()
  })
})

describe('withSwitchLines', () => {
  const said = (id: string, minute: number) =>
    ({
      id,
      kind: 'assistant',
      summary: id,
      at: `2026-03-02T10:${String(minute).padStart(2, '0')}:00Z`,
      raw: [],
    }) as ConversationItem
  const line = (minute: number) => ({ ...said('change', minute) })
  const ids = (items: ConversationItem[]) => items.map((i) => i.id)

  it('puts a change before the first thing said after it, or at the end', () => {
    const items = [said('a', 1), said('b', 5)]
    expect(ids(withSwitchLines(items, [line(3)]))).toEqual(['a', 'change', 'b'])
    expect(ids(withSwitchLines(items, [line(9)]))).toEqual(['a', 'b', 'change'])
  })

  it('leaves out a change made before what is on screen: an earlier page holds it', () => {
    const items = [said('a', 5), said('b', 6)]
    expect(withSwitchLines(items, [line(1)])).toEqual(items)
  })

  it('leaves a conversation that carries no times as it is', () => {
    const items = [{ ...said('a', 1), at: undefined }]
    expect(withSwitchLines(items, [line(3)])).toBe(items)
  })
})
