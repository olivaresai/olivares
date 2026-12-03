// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION'S IDENTITY: the provider's mark, the tool, the model's name and the effort, as the
// engine reported them, in the four forms a session screen draws.
import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { KvList } from '@/components/ui/kv'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import { identityOf, SessionIdentity } from './session-identity'
import type { LiveDTO } from './types'
import './i18n'
import '@/features/agentops/i18n'

const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run_1',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: false,
  critical: false,
  provider_driver: 'claude',
  model_ref: 'claude-opus-5-5',
  effort: 'high',
}

const LIVE: LiveDTO = {
  session_ref: 'sess_1',
  live_ref: 'lr_1',
  attribution: 'observed',
  cc_state: 'active',
  input_tokens: 0,
  output_tokens: 0,
  cost_micro_usd: 0,
  event_count: 1,
  tool_call_count: 0,
  first_event_at: '2026-11-13T09:00:00Z',
  last_event_at: '2026-11-13T09:01:00Z',
  duration_seconds: 60,
  provider: 'codex',
  model_ref: 'gpt-5.5',
}

const launched = (over: Partial<RunDTO> = {}) =>
  mergeSessions([], [{ ...RUN, ...over }])[0]!

describe('identityOf — what the engine reported, never a guess', () => {
  it('reads the tool, the model and the effort of the session’s run', () => {
    expect(identityOf(launched())).toEqual({
      driver: 'claude',
      model: 'claude-opus-5-5',
      effort: 'high',
    })
  })

  it('names the model the turns ran on before the one the launch asked for', () => {
    expect(
      identityOf(
        launched({ model_ref: 'opus', usage_model_ref: 'claude-opus-5-5' }),
      ).model,
    ).toBe('claude-opus-5-5')
  })

  it('has no effort for a launch that chose none, and no model for one that named none', () => {
    expect(
      identityOf(launched({ effort: undefined, model_ref: undefined })),
    ).toEqual({ driver: 'claude', model: null, effort: null })
  })

  it('reads an observed session from its live row, which carries no effort', () => {
    const observed = mergeSessions([LIVE], [])[0]!
    expect(identityOf(observed)).toEqual({
      driver: 'codex',
      model: 'gpt-5.5',
      effort: null,
    })
  })
})

describe('SessionIdentity — four forms of one fact', () => {
  it('heads a thread with the mark and the tool, then the model and its effort', () => {
    render(
      <p data-testid="line">
        <SessionIdentity session={launched()} form="header" />
      </p>,
    )
    const line = screen.getByTestId('line')
    const parts = line.querySelectorAll(':scope > span')
    expect(parts).toHaveLength(2)
    expect(parts[0]).toHaveAttribute('data-part', 'session-identity')
    expect(parts[0]).toHaveAttribute('data-form', 'header')
    expect(
      within(parts[0] as HTMLElement).getByTestId('tool-mark'),
    ).toHaveAttribute('data-vendor', 'claude')
    expect(parts[0]).toHaveTextContent('Claude Code')
    expect(parts[1]).toHaveTextContent('Claude Opus 5.5 · High')
  })

  // The regression, measured at 390 px: the line under the name drew the mark alone and
  // «Claude Code» was nowhere in sight. Under the name, the line has the header's whole
  // width, so it names the tool beside its mark, the tool's name giving way last.
  it('says the same in one line on a phone, the tool named beside its mark', () => {
    render(<SessionIdentity session={launched()} form="phone" />)
    const phone = document.querySelector('[data-form="phone"]') as HTMLElement
    expect(phone).toHaveTextContent(/^Claude Code · Claude Opus 5\.5 · High$/)
    const tool = within(phone).getByTestId('thread-tool-phone')
    expect(tool).toHaveTextContent(/^Claude Code$/)
    expect(tool).not.toHaveClass('sr-only')
    expect(tool.className.split(/\s+/)).toEqual(
      expect.arrayContaining(['min-w-[4ch]', 'shrink-[0.25]', 'truncate']),
    )
    expect(phone.firstElementChild).toBe(within(phone).getByTestId('tool-mark'))
  })

  it('says the tool alone once on a phone when no model and no effort are known', () => {
    render(
      <SessionIdentity
        session={launched({ model_ref: undefined, effort: undefined })}
        form="phone"
      />,
    )
    const phone = document.querySelector('[data-form="phone"]') as HTMLElement
    expect(phone).toHaveTextContent(/^Claude Code$/)
  })

  //: the session's own account names the provider it runs on, beside the model and
  // the effort, on a desktop header and in the phone line.
  it('names the provider between the model and the effort in the header', () => {
    render(
      <p data-testid="line">
        <SessionIdentity
          session={launched()}
          form="header"
          provider="anthropic"
        />
      </p>,
    )
    const model = screen.getByTestId('thread-model')
    expect(model).toHaveTextContent(/^Claude Opus 5\.5 · Anthropic · High$/)
  })

  it('keeps the provider and the effort whole on a phone, the model’s name the one cut', () => {
    render(
      <SessionIdentity
        session={launched()}
        form="phone"
        provider="anthropic"
      />,
    )
    const phone = document.querySelector('[data-form="phone"]') as HTMLElement
    expect(phone).toHaveTextContent(
      'Claude Code · Claude Opus 5.5 · Anthropic · High',
    )
    expect(phone).toHaveAttribute(
      'title',
      'Claude Code · Claude Opus 5.5 · Anthropic · High',
    )
    const name = within(phone).getByText('Claude Opus 5.5', { exact: false })
    expect(name.className.split(/\s+/)).toContain('truncate')
    const rest = within(phone).getByText('· Anthropic · High', { exact: false })
    expect(rest.className.split(/\s+/)).toEqual(
      expect.arrayContaining(['shrink-0', 'whitespace-nowrap']),
    )
    expect(rest.className).not.toMatch(/hidden|truncate/)
  })

  it('says no provider for an account whose provider is not known', () => {
    render(
      <SessionIdentity session={launched()} form="phone" provider={null} />,
    )
    expect(document.querySelector('[data-form="phone"]')).toHaveTextContent(
      /^Claude Code · Claude Opus 5\.5 · High$/,
    )
  })

  it('gives the Details panel its Tool with the mark, the account and the model with its effort', () => {
    render(
      <KvList>
        <SessionIdentity
          session={launched()}
          form="panel"
          account="Kestrel Works"
        />
      </KvList>,
    )
    const row = (label: string) =>
      screen.getByText(label).closest('div') as HTMLElement
    expect(within(row('Tool')).getByTestId('tool-mark')).toBeInTheDocument()
    expect(row('Tool')).toHaveTextContent('Claude Code')
    expect(row('Account')).toHaveTextContent('Kestrel Works')
    expect(row('Model')).toHaveTextContent('Claude Opus 5.5 · High')
  })

  it('draws a chip for a row: the mark, the model and the effort, the tool said to a reader', () => {
    render(<SessionIdentity session={launched()} form="chip" />)
    const chip = document.querySelector('[data-form="chip"]') as HTMLElement
    expect(chip).toHaveAttribute('data-slot', 'tag')
    expect(chip).toHaveTextContent('Claude Code, Claude Opus 5.5 · High')
    expect(within(chip).getByText('Claude Code,')).toHaveClass('sr-only')
    expect(chip).toHaveAttribute(
      'title',
      'Claude Code · Claude Opus 5.5 · High',
    )
  })

  it('shows what is known: the model alone without an effort, the tool alone without a model', () => {
    const { unmount } = render(
      <SessionIdentity session={launched({ effort: undefined })} form="chip" />,
    )
    expect(document.querySelector('[data-form="chip"]')).toHaveTextContent(
      /^Claude Code, Claude Opus 5\.5$/,
    )
    unmount()
    render(
      <SessionIdentity
        session={launched({ effort: undefined, model_ref: undefined })}
        form="chip"
      />,
    )
    const chip = document.querySelector('[data-form="chip"]') as HTMLElement
    expect(chip).toHaveTextContent(/^Claude Code$/)
    expect(chip.querySelector('.sr-only')).toBeNull()
  })

  it('draws nothing for a session whose tool is not known', () => {
    const { container } = render(
      <SessionIdentity
        session={launched({
          provider_driver: undefined,
          model_ref: undefined,
          effort: undefined,
        })}
        form="chip"
      />,
    )
    expect(container).toBeEmptyDOMElement()
  })

  it('says an effort the engine sent in words it does not know as it came', () => {
    render(
      <SessionIdentity session={launched({ effort: 'ultra' })} form="chip" />,
    )
    expect(document.querySelector('[data-form="chip"]')).toHaveTextContent(
      'Claude Opus 5.5 · ultra',
    )
  })
})
