// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// The microphone inside the real composer: dictated words join what was typed, the field
// keeps the focus, and nothing is sent until the person presses Send.
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, renderIntel } from '@/test/intel'
import { queryKeys } from '@/lib/api/query'
import type { RunDTO } from '@/lib/api/sessions/types'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 'tnt-demo',
    isSuperadmin: false,
    can: () => true,
  }),
}))

const api = vi.hoisted(() => ({
  listProfiles: vi.fn(),
  listWorkspaces: vi.fn(),
  input: vi.fn(),
  inputText: vi.fn(),
  getRun: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))

vi.mock('@/features/dictation/capture', () => ({
  canCapture: () => true,
  startCapture: vi.fn().mockResolvedValue({
    stop: vi.fn().mockResolvedValue(new Float32Array(16_000)),
    cancel: vi.fn(),
  }),
}))
vi.mock('@/features/dictation/recognizer', () => ({
  loadRecognizer: vi.fn().mockResolvedValue(undefined),
  transcribe: vi.fn().mockResolvedValue('and run the tests.'),
}))

import { transcribe } from '@/features/dictation/recognizer'
import { WorkComposer } from '@/components/layout/work-composer'

const RUNNING: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run_live',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
}

/** Dictation is Engineer's (EDITIONS): an Engineer license on the commercial build.*/
function engineer() {
  const queryClient = createTestQueryClient()
  queryClient.setQueryData(queryKeys.serverInfo, {
    edition: 'enterprise',
    licensed_edition: 'engineer',
  })
  return { queryClient }
}

beforeEach(() => {
  api.listProfiles.mockResolvedValue({ items: [], has_more: false })
  api.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
})

describe('dictation in the composer', () => {
  it('adds the words to what was typed, keeps the focus there and sends nothing', async () => {
    const user = userEvent.setup()
    renderIntel(
      <WorkComposer attached={{ run: RUNNING, group: 'active' }} />,
      engineer(),
    )
    const field = await screen.findByTestId('launcher-input')
    await user.type(field, 'Fix the build')

    const dictate = screen.getByRole('button', { name: 'Dictate' })
    await user.click(dictate)
    await waitFor(() => expect(dictate).toHaveAttribute('aria-pressed', 'true'))
    await user.click(dictate)

    await waitFor(() =>
      expect(field).toHaveValue('Fix the build and run the tests.'),
    )
    expect(field).toHaveFocus()
    expect(api.inputText).not.toHaveBeenCalled()
    expect(api.input).not.toHaveBeenCalled()
  })

  it('keeps what is typed while the words are being transcribed', async () => {
    let finish: (text: string) => void = () => {}
    vi.mocked(transcribe).mockImplementationOnce(
      () => new Promise<string>((resolve) => (finish = resolve)),
    )
    const user = userEvent.setup()
    renderIntel(
      <WorkComposer attached={{ run: RUNNING, group: 'active' }} />,
      engineer(),
    )
    const field = await screen.findByTestId('launcher-input')
    await user.type(field, 'Fix the build')
    const dictate = screen.getByRole('button', { name: 'Dictate' })
    await user.click(dictate)
    await waitFor(() => expect(dictate).toHaveAttribute('aria-pressed', 'true'))
    await user.click(dictate)

    // The person goes on typing while the recognizer works.
    await user.type(field, ' now')
    finish('and run the tests.')
    await waitFor(() =>
      expect(field).toHaveValue('Fix the build now and run the tests.'),
    )
  })

  it('cannot dictate into a session that cannot take a turn', async () => {
    renderIntel(
      <WorkComposer
        attached={{ run: { ...RUNNING, state: 'stopped' }, group: 'active' }}
      />,
      engineer(),
    )
    expect(
      await screen.findByRole('button', { name: 'Dictate' }),
    ).toBeDisabled()
  })
})

/** Composer dictation is parameterized with DICTATION_MIN_EDITION = 'community':
 * Community, Engineer, Business, and Enterprise all draw attach and the microphone. */
describe('composer dictation is available from Community upward', () => {
  const draw = (facts?: Record<string, string>) => {
    const queryClient = createTestQueryClient()
    if (facts) queryClient.setQueryData(queryKeys.serverInfo, facts)
    renderIntel(<WorkComposer attached={{ run: RUNNING, group: 'active' }} />, {
      queryClient,
    })
  }

  it('draws attach and the microphone on a Community engine', async () => {
    draw({ edition: 'community', licensed_edition: 'community' })
    const attach = await screen.findByRole('button', { name: 'Attach a file' })
    const dictate = await screen.findByRole('button', { name: 'Dictate' })
    expect(attach).toBeVisible()
    expect(dictate).toBeVisible()
    expect(attach.compareDocumentPosition(dictate)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
  })

  it.each(['community', 'engineer', 'business', 'enterprise'])(
    'draws attach, then the microphone, on a %s licence',
    async (licensed) => {
      draw({ edition: 'enterprise', licensed_edition: licensed })
      const attach = await screen.findByRole('button', {
        name: 'Attach a file',
      })
      const dictate = await screen.findByRole('button', { name: 'Dictate' })
      expect(attach.compareDocumentPosition(dictate)).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      )
    },
  )
})
