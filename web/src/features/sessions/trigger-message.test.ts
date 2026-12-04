// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { parseTriggerMessage } from './trigger-message'

describe('parseTriggerMessage (V6)', () => {
  it('parses scheduled_session_turn XML envelopes from the engine', () => {
    const text = [
      '<scheduled_session_turn schedule="nightly-audit" task="Nightly security audit" trigger="cron">',
      'Run the full dependency audit and summarize any findings.',
      '</scheduled_session_turn>',
    ].join('\n')
    expect(parseTriggerMessage(text)).toEqual({
      kind: 'automation',
      title: 'Nightly security audit',
      body: 'Run the full dependency audit and summarize any findings.',
    })
  })

  it('parses pr_watch_event XML envelopes and extracts PR label', () => {
    const text = [
      '<pr_watch_event repository="olivaresai/olivares" number="42">',
      'Check suite failed on commit abc1234.',
      '</pr_watch_event>',
    ].join('\n')
    const parsed = parseTriggerMessage(text)
    expect(parsed).not.toBeNull()
    expect(parsed?.kind).toBe('pr_watch')
    expect(parsed?.title).toContain('#42')
    expect(parsed?.body).toContain('Check suite failed on commit abc1234.')
  })

  it('parses [Scheduled resume] automated resume prompts', () => {
    const parsed = parseTriggerMessage(
      '[Scheduled resume] Rate limit cleared — continue the migration.',
    )
    expect(parsed).toEqual({
      kind: 'automation',
      title: 'Scheduled resume',
      body: 'Rate limit cleared — continue the migration.',
    })
  })

  it('parses [Automation: ...] and [PR Watch ...] headers', () => {
    expect(
      parseTriggerMessage('[Automation: Release check]\nVerify CI status.'),
    ).toEqual({
      kind: 'automation',
      title: 'Release check',
      body: 'Verify CI status.',
    })
    expect(
      parseTriggerMessage('[PR Watch #128]\nReview requested by @alice.'),
    ).toEqual({
      kind: 'pr_watch',
      title: '#128',
      body: 'Review requested by @alice.',
    })
  })

  it('returns null for normal human messages', () => {
    expect(
      parseTriggerMessage('Please fix the failing test in main.go'),
    ).toBeNull()
    expect(parseTriggerMessage('')).toBeNull()
    expect(
      parseTriggerMessage('Look at <scheduled_session_turn> docs'),
    ).toBeNull()
  })
})
