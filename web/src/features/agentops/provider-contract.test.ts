// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Whether the engine reads a session's conversation is the ENGINE's answer
// (`reads_conversation` on the run). The console keeps no list of tool names for it, except
// the compatibility policy for an engine that does not send the field yet: Claude Code and
// Codex, the two tools the engine read before it said so.
import { describe, expect, it } from 'vitest'
import { readsAgentTranscripts, readsNativeRecord } from './provider-contract'
import type { RunDTO } from '@/lib/api/sessions/types'

/** A run as an older engine answers it: without the reader flags, which the generated type
 * requires. The cases that prove the console copes with that answer cast it so. */
const older = (run: Pick<RunDTO, 'provider_driver'>) =>
  run as Pick<
    RunDTO,
    'provider_driver' | 'reads_conversation' | 'reads_agent_transcripts'
  >

describe('readsNativeRecord', () => {
  it('follows the engine for a driver it has learned to read', () => {
    // A tool the console has never heard of: the engine says it reads it.
    expect(
      readsNativeRecord({ provider_driver: 'acme', reads_conversation: true }),
    ).toBe(true)
  })

  it('follows the engine for a driver whose conversation it does not read', () => {
    expect(
      readsNativeRecord({
        provider_driver: 'opencode',
        reads_conversation: false,
      }),
    ).toBe(false)
    // The engine decides in both directions: a name the old list held is not enough.
    expect(
      readsNativeRecord({
        provider_driver: 'claude',
        reads_conversation: false,
      }),
    ).toBe(false)
    expect(
      readsNativeRecord({
        provider_driver: 'codex',
        reads_conversation: false,
      }),
    ).toBe(false)
  })

  describe('an older engine that does not send the field', () => {
    it("keeps today's behavior for Claude Code and Codex", () => {
      expect(readsNativeRecord(older({ provider_driver: 'claude' }))).toBe(true)
      expect(readsNativeRecord(older({ provider_driver: 'codex' }))).toBe(true)
    })

    it('asks for no other tool, and not for a legacy run that names none', () => {
      expect(readsNativeRecord(older({ provider_driver: 'opencode' }))).toBe(
        false,
      )
      expect(readsNativeRecord(older({ provider_driver: 'gemini-cli' }))).toBe(
        false,
      )
      expect(readsNativeRecord(older({ provider_driver: 'acme' }))).toBe(false)
      expect(readsNativeRecord(older({ provider_driver: undefined }))).toBe(
        false,
      )
      expect(readsNativeRecord(older({}))).toBe(false)
    })

    it('treats a field that is not a boolean as absent', () => {
      expect(
        readsNativeRecord({
          provider_driver: 'opencode',
          reads_conversation: null as unknown as boolean,
        }),
      ).toBe(false)
      expect(
        readsNativeRecord({
          provider_driver: 'claude',
          reads_conversation: undefined as unknown as boolean,
        }),
      ).toBe(true)
    })
  })
})

// Whether the engine reads the transcripts of the subagents a session spawns is the engine's
// answer too (`reads_agent_transcripts`): the Activity tab opens a subagent row only where the
// engine would serve it. An engine that does not send the field is taken to read them for
// Claude Code only, as before.
describe('readsAgentTranscripts', () => {
  it('follows the engine for a driver it has learned to read, and for one it does not', () => {
    expect(
      readsAgentTranscripts({
        provider_driver: 'acme',
        reads_agent_transcripts: true,
      }),
    ).toBe(true)
    expect(
      readsAgentTranscripts({
        provider_driver: 'codex',
        reads_agent_transcripts: false,
      }),
    ).toBe(false)
    // In both directions: a name the old rule held is not enough.
    expect(
      readsAgentTranscripts({
        provider_driver: 'claude',
        reads_agent_transcripts: false,
      }),
    ).toBe(false)
  })

  describe('an older engine that does not send the field', () => {
    it("keeps today's behavior: Claude Code only", () => {
      expect(readsAgentTranscripts(older({ provider_driver: 'claude' }))).toBe(
        true,
      )
      expect(readsAgentTranscripts(older({ provider_driver: 'codex' }))).toBe(
        false,
      )
      expect(readsAgentTranscripts(older({ provider_driver: 'acme' }))).toBe(
        false,
      )
      expect(readsAgentTranscripts(older({ provider_driver: undefined }))).toBe(
        false,
      )
      expect(readsAgentTranscripts(older({}))).toBe(false)
    })

    it('treats a field that is not a boolean as absent', () => {
      expect(
        readsAgentTranscripts({
          provider_driver: 'claude',
          reads_agent_transcripts: null as unknown as boolean,
        }),
      ).toBe(true)
    })
  })
})
