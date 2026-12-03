// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// The session-start line is the first thing a session thread shows. It named itself in
// English in every console language ("Session started · claude-opus-5 · 4 tools", FILM3
// review 2026-10-16), because the frame mapper built the sentence. The mapper now keeps
// the facts (model, tool count) and the sentence comes from the sessions catalog.
import { describe, expect, it, vi } from 'vitest'

import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import './i18n'
import { mapConversationFrames } from './conversation-frames'
import { systemText } from './conversation-text'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const init = (tools: string[]) =>
  JSON.stringify({
    type: 'system',
    subtype: 'init',
    cwd: '/home/operator/project',
    tools,
    model: 'claude-opus-5',
    uuid: '63eb7de3-80c1-4123-ab73-16fd414fcf60',
  })

function startLine(lng: string, tools: string[]): string {
  const [item] = mapConversationFrames([init(tools)])
  return systemText(i18n.getFixedT(lng), item!)
}

describe('session-start line', () => {
  it('keeps the English wording, with the count agreeing with its noun', () => {
    expect(startLine('en', ['Bash', 'Read', 'Write', 'Task'])).toBe(
      'Session started · Claude Opus 5 · 4 tools',
    )
    expect(startLine('en', ['Bash'])).toBe(
      'Session started · Claude Opus 5 · 1 tool',
    )
  })

  it.each(LANGUAGE_CODES.filter((l) => l !== 'en'))(
    'is not English in %s',
    (lng) => {
      const line = startLine(lng, ['Bash', 'Read', 'Write', 'Task'])
      expect(line).not.toMatch(/Session started|\btools\b/)
      expect(line).toContain('Claude Opus 5')
      expect(line).toContain('4')
    },
  )

  // dev row 7.5a: the start of a session on this server's network says so.
  it("says this server's network where the session's launch has it, and only there", () => {
    const [item] = mapConversationFrames([init(['Bash'])])
    const en = i18n.getFixedT('en')
    expect(systemText(en, item!, undefined, undefined, true)).toBe(
      "Session started · Claude Opus 5 · 1 tool · Network: this server's network",
    )
    expect(systemText(en, item!)).not.toContain('Network')
    const frenchNetwork = 'Réseau : le réseau de ce serveur' // language-data: the French catalog's sentence under test
    expect(
      systemText(i18n.getFixedT('fr'), item!, undefined, undefined, true),
    ).toContain(frenchNetwork)
  })

  it('says nothing about tools when the frame lists none', () => {
    const withTools = startLine('de', ['Bash', 'Read'])
    expect(withTools.split(' · ')).toHaveLength(3)
    expect(startLine('de', []).split(' · ')).toHaveLength(2)
  })
})

// the regression: a limit that stopped the turn is one sentence in the person's words, with the
// reset time; the window names come from the catalog in every language.
describe('the limit that stopped the turn', () => {
  const stop = (info: Record<string, unknown>) =>
    mapConversationFrames([
      JSON.stringify({
        type: 'rate_limit_event',
        rate_limit_info: { status: 'rejected', ...info },
      }),
    ])[0]!
  const now = new Date('2026-10-23T12:00:00Z')

  it('names the window, how much was used and the weekday it resets', () => {
    const resetsAt = Date.parse('2026-10-26T03:00:00Z') / 1000
    const item = stop({
      rateLimitType: 'seven_day',
      utilization: 0.93,
      resetsAt,
    })
    const time = new Date(resetsAt * 1000).toLocaleString('en', {
      hourCycle: 'h23',
      weekday: 'short',
      hour: '2-digit',
      minute: '2-digit',
    })
    expect(systemText(i18n.getFixedT('en'), item, now)).toBe(
      `Claude Code reached its weekly limit (93% used); it resets ${time}`,
    )
  })

  it('uses the chosen language for the reset weekday', async () => {
    const resetsAt = Date.parse('2026-10-26T03:00:00Z') / 1000
    // A language switch fetches that language's auth dictionary, which this test does
    // not use. It answers empty, so the test reads nothing from the tree
    // (src/test/disk-reads.ts).
    const online = globalThis.fetch
    const dictionaries = vi.spyOn(globalThis, 'fetch')
    dictionaries.mockImplementation((input, init) => {
      if (!/\/(i18n|locales)\//.test(String(input))) return online(input, init)
      return Promise.resolve(new Response('{}'))
    })
    try {
      await i18n.changeLanguage('ja')
      const time = new Intl.DateTimeFormat('ja', {
        weekday: 'short',
        hour: '2-digit',
        minute: '2-digit',
        hourCycle: 'h23',
      }).format(new Date(resetsAt * 1000))
      expect(
        systemText(i18n.getFixedT('en'), stop({ resetsAt }), now),
      ).toContain(time)
    } finally {
      await i18n.changeLanguage('en')
      dictionaries.mockRestore()
    }
  })

  it('says only the time when it resets today, and nothing it does not know', () => {
    const resetsAt = Date.parse('2026-10-23T15:45:00Z') / 1000
    const today = new Date(resetsAt * 1000)
    const sameDay = today.toDateString() === now.toDateString()
    const line = systemText(
      i18n.getFixedT('en'),
      stop({ rateLimitType: 'five_hour', resetsAt }),
      now,
    )
    expect(line).toMatch(/^Claude Code reached its 5-hour limit; it resets /)
    // Today, wherever the test runs, is the time alone; another day adds the weekday.
    expect(line).toContain(
      today.toLocaleString(
        'en',
        sameDay
          ? { hourCycle: 'h23', hour: '2-digit', minute: '2-digit' }
          : {
              hourCycle: 'h23',
              weekday: 'short',
              hour: '2-digit',
              minute: '2-digit',
            },
      ),
    )
    expect(systemText(i18n.getFixedT('en'), stop({}), now)).toBe(
      'Claude Code reached its usage limit',
    )
  })

  it.each(LANGUAGE_CODES.filter((l) => l !== 'en'))(
    'is not English in %s',
    (lng) => {
      const line = systemText(
        i18n.getFixedT(lng),
        stop({ rateLimitType: 'seven_day', utilization: 0.5 }),
        now,
      )
      expect(line).not.toMatch(/reached|weekly|used/)
      expect(line).toContain('50')
    },
  )
})
