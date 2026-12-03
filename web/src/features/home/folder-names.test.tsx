// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// OVERVIEW CALLS A FOLDER BY ITS NAME. A person's own folder lives in a directory named by
// their account's id; «My files» is its name. A Recent row and a Running tile say the name,
// and the id is nowhere in what they paint or put on hover.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from '@/features/sessions/provenance'
import { renderIntel, screen, waitFor } from '@/test/intel'
import { RecentWork } from './recent-work'
import { RunningTiles } from './running-tiles'

import './i18n'
import '@/features/sessions/i18n'
import '@/features/agentops/i18n'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const ACCOUNT = '0b6f6c1e-9d2a-4f3b-8c7d-5e4a3b2c1d0f'
const PERSONAL = `/var/lib/olivares/personal/tenant-1/${ACCOUNT}`

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: true,
    reads_agent_transcripts: true,
    run_ref: 'run-7c1d',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    provider_driver: 'claude',
    last_event_seq: 1,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    workspace_ref: 'ws-personal',
    workspace_path: PERSONAL,
    started_at: new Date(Date.now() - 60_000).toISOString(),
    ...over,
  }
}

const auth = {
  principal: { kind: 'user', user_id: ACCOUNT } as never,
  can: () => true,
}

const MY_FILES = {
  workspace_ref: 'ws-personal',
  name: 'My files',
  personal: true,
  root_path: PERSONAL,
  mount_mode: 'rw',
  max_read_bytes: 0,
  dlp_mode: 'off',
  state: 'active',
}

/** The engine answers the one folder the rows name; Overview reads no folder list for it. */
function folders() {
  const list = vi.spyOn(agentOpsApi, 'listWorkspaces')
  const one = vi.spyOn(agentOpsApi, 'getWorkspace').mockResolvedValue(MY_FILES)
  return { list, one }
}

afterEach(() => vi.restoreAllMocks())

describe('Overview names a person’s own folder «My files»', () => {
  it('in a Recent row, and never the account id, on hover either', async () => {
    const { list, one } = folders()
    renderIntel(
      <RecentWork sessions={mergeSessions([], [run()])} state="ready" />,
      { auth },
    )
    const row = screen.getByTestId('home-recent-row')
    await waitFor(() => expect(row).toHaveTextContent('Claude Code · My files'))
    expect(row.textContent).not.toContain(ACCOUNT)
    expect(row.getAttribute('title') ?? '').not.toContain(ACCOUNT)
    expect(one).toHaveBeenCalledWith('ws-personal', expect.anything())
    expect(list).not.toHaveBeenCalled()
  })

  it('in a Running tile', async () => {
    folders()
    renderIntel(
      <RunningTiles
        sessions={mergeSessions([], [run()])}
        title="Running"
        openAll={false}
        costs={false}
      />,
      { auth },
    )
    const tile = screen.getByTestId('home-running-tile')
    await waitFor(() =>
      expect(tile).toHaveTextContent('Claude Code · My files'),
    )
    expect(tile.textContent).not.toContain(ACCOUNT)
  })

  it('and keeps the directory’s name for a person who may not read folders', () => {
    const { list, one } = folders()
    renderIntel(
      <RecentWork
        sessions={mergeSessions(
          [],
          [run({ workspace_ref: 'ws-shop', workspace_path: '/srv/work/shop' })],
        )}
        state="ready"
      />,
      {
        auth: {
          ...auth,
          can: (permission: string) => permission !== 'sessions:workspace:read',
        },
      },
    )
    expect(screen.getByTestId('home-recent-row')).toHaveTextContent(
      'Claude Code · shop',
    )
    expect(one).not.toHaveBeenCalled()
    expect(list).not.toHaveBeenCalled()
  })
})
