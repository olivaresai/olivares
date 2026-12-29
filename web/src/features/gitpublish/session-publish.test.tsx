// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createTestQueryClient,
  renderIntel,
  screen,
  userEvent,
  waitFor,
  within,
} from '@/test/intel'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type {
  RunDTO,
  RunGitStatusDTO,
  RunShipPreviewDTO,
} from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useModulesStore } from '@/stores/modules'
import { gitpublishApi } from './api'
import { AuthorityNote } from './parts'
import { SessionPublish } from './session-publish'
import type { PublicationIntent, PublicationTarget, ShipResult } from './types'

const auth = vi.hoisted(() => ({
  can: (_permission: string): boolean => true,
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 'tenant-1', can: auth.can }),
}))

const RUN = '0b3f6c1e-5d2a-4c8e-9f10-2a3b4c5d6e7f'
const BRANCH = 'agent/2a3b4c5d6e7f'
const SHA = 'a'.repeat(40)
const TREE = 'b'.repeat(40)

const target: PublicationTarget = {
  id: 'tg-1',
  workspace_id: 'ws-1',
  host: 'github',
  push_prefix: 'agent/',
  merge_bases: ['main'],
  version: 2,
}

const run = {
  run_ref: RUN,
  state: 'idle',
  authz_workspace_id: 'ws-1',
  worktree_branch: BRANCH,
} as RunDTO

function applied(over: Partial<PublicationIntent> = {}): PublicationIntent {
  return {
    id: 'in-1',
    target_id: 'tg-1',
    target_version: 2,
    effect: 'push',
    operation_id: 'op-1',
    attempt: 1,
    state: 'applied',
    receipt: 'caused',
    requested: { ref: `refs/heads/${BRANCH}`, commit: SHA, tree: TREE },
    observed: { present: true, sha: SHA, merged: false },
    acknowledged: { acknowledged: true, status: 200 },
    ...over,
  }
}

beforeEach(() => {
  vi.restoreAllMocks()
  auth.can = () => true
  useModulesStore.getState().setOff([])
  vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({ items: [target] })
  vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({ items: [] })
  preview({ commit: ['README.md'], left_out: [], truncated: false })
})

/** What the engine says the ship would commit and leave out, read with the dialog. */
function preview(ship: RunShipPreviewDTO) {
  return vi
    .spyOn(agentOpsApi, 'gitShipPreview')
    .mockResolvedValue({ repository: true, ship } as RunGitStatusDTO)
}

async function paste(field: HTMLElement, value: string) {
  await userEvent.click(field)
  await userEvent.paste(value)
}

/** Opens the session's Publish dialog and requests the push of SHA/TREE. */
async function requestPush() {
  renderIntel(<SessionPublish run={run} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = await screen.findByRole('dialog', { name: 'Push a commit' })
  await paste(within(dialog).getByLabelText(/^Commit/), SHA)
  await paste(within(dialog).getByLabelText(/^Tree/), TREE)
  await userEvent.click(
    within(dialog).getByRole('button', { name: 'Request push' }),
  )
  return dialog
}

describe('publishing a session’s commit', () => {
  it('starts from the session’s run and branch', async () => {
    renderIntel(<SessionPublish run={run} />)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Publish' }),
    )
    const dialog = await screen.findByRole('dialog', { name: 'Push a commit' })
    expect(within(dialog).getByText(RUN)).toBeInTheDocument()
    // Fixed by the session, so not offered as optional.
    expect(
      within(dialog).getByText(/^The session this push comes from/),
    ).toBeInTheDocument()
    expect(within(dialog).getByLabelText(/Branch ref/)).toHaveValue(
      `refs/heads/${BRANCH}`,
    )
  })

  it('starts a branch outside the push prefix under it, where the engine accepts it', async () => {
    renderIntel(
      <SessionPublish
        run={{ ...run, worktree_branch: 'olivares/2a3b4c5d6e7f' }}
      />,
    )
    await userEvent.click(
      await screen.findByRole('button', { name: 'Publish' }),
    )
    const dialog = await screen.findByRole('dialog', { name: 'Push a commit' })
    expect(within(dialog).getByLabelText(/Branch ref/)).toHaveValue(
      'refs/heads/agent/olivares/2a3b4c5d6e7f',
    )
  })

  it('says that it works while the server pushes', async () => {
    vi.spyOn(gitpublishApi, 'push').mockReturnValue(new Promise(() => {}))
    const dialog = await requestPush()
    expect(
      await within(dialog).findByRole('button', { name: 'Working…' }),
    ).toBeDisabled()
    expect(
      within(dialog).getByText('Working…', { selector: '[aria-live]' }),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(/^Requires /)).not.toBeInTheDocument()
  })

  it('pushes through the existing route with the session run, never a path', async () => {
    const push = vi.spyOn(gitpublishApi, 'push').mockResolvedValue(applied())
    const dialog = await requestPush()

    expect(
      await within(dialog).findByText('The request is settled'),
    ).toBeInTheDocument()
    expect(push).toHaveBeenCalledTimes(1)
    const [targetId, body, request] = push.mock.calls[0]!
    expect(targetId).toBe('tg-1')
    expect(body).toMatchObject({
      ref: `refs/heads/${BRANCH}`,
      commit: SHA,
      tree: TREE,
      session_run: RUN,
    })
    expect(request).toEqual({ tenant: 'tenant-1' })
  })

  it.each(['github', 'gitlab'] as const)(
    'offers a draft pull request after an applied %s push',
    async (host) => {
      vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
        items: [{ ...target, host }],
      })
      vi.spyOn(gitpublishApi, 'push').mockResolvedValue(applied())
      const open = vi.spyOn(gitpublishApi, 'openPullRequest').mockResolvedValue(
        applied({
          id: 'in-2',
          effect: 'pull_request',
          requested: { head_ref: BRANCH, base: 'main', commit: SHA },
          observed: { present: true, number: 7, head_sha: SHA, merged: false },
        }),
      )
      const pushDialog = await requestPush()
      await userEvent.click(
        await within(pushDialog).findByRole('button', {
          name: 'Open a draft pull request',
        }),
      )

      const prDialog = await screen.findByRole('dialog', {
        name: 'Open a pull request',
      })
      expect(within(prDialog).getByLabelText(/Head branch/)).toHaveValue(BRANCH)
      expect(within(prDialog).getByLabelText(/^Commit/)).toHaveValue(SHA)
      expect(within(prDialog).getByLabelText('Open as a draft')).toBeChecked()
      await paste(within(prDialog).getByLabelText(/^Title/), 'Session change')
      await userEvent.click(
        within(prDialog).getByRole('button', { name: 'Request pull request' }),
      )
      expect(
        await within(prDialog).findByText('The request is settled'),
      ).toBeInTheDocument()
      expect(open.mock.calls[0]![1]).toMatchObject({
        head_ref: BRANCH,
        base: 'main',
        commit: SHA,
        title: 'Session change',
        draft: true,
      })
    },
  )

  it.each(['git', undefined] as const)(
    'offers no draft pull request after an applied push when host is %s',
    async (host) => {
      vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
        items: [{ ...target, host }],
      })
      vi.spyOn(gitpublishApi, 'push').mockResolvedValue(applied())
      const dialog = await requestPush()
      await within(dialog).findByText('The request is settled')
      expect(
        within(dialog).queryByRole('button', {
          name: 'Open a draft pull request',
        }),
      ).not.toBeInTheDocument()
    },
  )

  it('offers no pull request to someone who may not open one', async () => {
    auth.can = (p) => p !== 'gitpublish:pull_request:write'
    vi.spyOn(gitpublishApi, 'push').mockResolvedValue(applied())
    const dialog = await requestPush()
    await within(dialog).findByText('The request is settled')
    expect(
      within(dialog).queryByRole('button', {
        name: 'Open a draft pull request',
      }),
    ).not.toBeInTheDocument()
  })

  it('offers no pull request after a push the host did not apply', async () => {
    vi.spyOn(gitpublishApi, 'push').mockResolvedValue(
      applied({ state: 'uncertain', receipt: 'none' }),
    )
    const dialog = await requestPush()
    await within(dialog).findByText('The outcome on the host is uncertain')
    expect(
      within(dialog).queryByRole('button', {
        name: 'Open a draft pull request',
      }),
    ).not.toBeInTheDocument()
  })

  it('names the refusal when the session folder cannot feed the repository', async () => {
    vi.spyOn(gitpublishApi, 'push').mockRejectedValue(
      new ApiError(422, 'session_source_refused', 'refused'),
    )
    const dialog = await requestPush()
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent('session_source_refused')
    expect(alert).not.toHaveTextContent(
      'with a code this console does not describe',
    )
  })
})

describe('when there is nothing to publish to', () => {
  it('offers only the targets of the session’s own workspace', async () => {
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
      items: [
        { ...target, id: 'tg-2', workspace_id: 'ws-2', push_prefix: 'other/' },
        target,
      ],
    })
    renderIntel(<SessionPublish run={run} />)
    expect(
      await screen.findByRole('button', { name: 'Publish' }),
    ).toBeInTheDocument()
    expect(screen.queryByText('other/')).not.toBeInTheDocument()
  })

  it('reads nothing when Git publication is off on this installation', () => {
    useModulesStore.getState().setOff(['gitpublish'])
    renderIntel(<SessionPublish run={run} />)
    expect(gitpublishApi.targets).not.toHaveBeenCalled()
    expect(
      screen.queryByRole('button', { name: 'Publish' }),
    ).not.toBeInTheDocument()
  })

  it('reads nothing without the push permission', () => {
    auth.can = (p) => p !== 'gitpublish:push:write'
    renderIntel(<SessionPublish run={run} />)
    expect(gitpublishApi.targets).not.toHaveBeenCalled()
  })

  it('reads nothing for a cleaned session, whose folder is gone', () => {
    renderIntel(<SessionPublish run={{ ...run, state: 'cleaned' }} />)
    expect(gitpublishApi.targets).not.toHaveBeenCalled()
  })

  it('says a failed read of the targets, instead of hiding the action', async () => {
    vi.spyOn(gitpublishApi, 'targets').mockRejectedValue(
      new ApiError(500, 'internal', 'boom'),
    )
    renderIntel(<SessionPublish run={run} />)
    expect(
      await screen.findByRole('button', { name: /retry/i }),
    ).toBeInTheDocument()
  })
})

const PR_URL = 'https://github.com/acme/widgets/pull/7'

function shipped(over: Partial<ShipResult> = {}): ShipResult {
  return {
    state: 'shipped',
    branch: BRANCH,
    commit: SHA,
    committed: true,
    pull_request_url: PR_URL,
    push: applied(),
    pull_request: applied({
      id: 'in-2',
      effect: 'pull_request',
      requested: { head_ref: BRANCH, base: 'main', commit: SHA },
      observed: { present: true, number: 7, head_sha: SHA, merged: false },
    }),
    ...over,
  }
}

/** Opens the session's Ship dialog and ships it with the given title. */
async function ship(
  title = 'Add the export',
  queryClient = createTestQueryClient(),
) {
  renderIntel(<SessionPublish run={{ ...run, name: 'export button' }} />, {
    queryClient,
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Ship' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Ship this session',
  })
  const field = within(dialog).getByLabelText(/^Title/)
  await userEvent.clear(field)
  await paste(field, title)
  await userEvent.click(within(dialog).getByRole('button', { name: 'Ship' }))
  return dialog
}

describe('shipping a session', () => {
  it('commits, pushes and opens the pull request in one request, and links it', async () => {
    const send = vi.spyOn(gitpublishApi, 'ship').mockResolvedValue(shipped())
    const dialog = await ship()

    const link = await within(dialog).findByRole('link', {
      name: 'Pull request #7',
    })
    expect(link).toHaveAttribute('href', PR_URL)
    expect(link).toHaveAttribute('rel', expect.stringContaining('noopener'))
    expect(send).toHaveBeenCalledTimes(1)
    const [targetId, body, request] = send.mock.calls[0]!
    expect(targetId).toBe('tg-1')
    // The commit message is the title until it is changed; the run, never a path.
    expect(body).toMatchObject({
      session_run: RUN,
      title: 'Add the export',
      message: 'Add the export',
      base: 'main',
      draft: false,
    })
    expect(body.operation_id).toMatch(/^console:/)
    expect(request).toEqual({ tenant: 'tenant-1' })
  })

  it('starts with the session’s name as the title', async () => {
    renderIntel(<SessionPublish run={{ ...run, name: 'export button' }} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Ship' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Ship this session',
    })
    expect(within(dialog).getByLabelText(/^Title/)).toHaveValue('export button')
  })

  it('says that it is shipping while the server works, and names no access the person has', async () => {
    let answer!: (result: ShipResult) => void
    vi.spyOn(gitpublishApi, 'ship').mockReturnValue(
      new Promise((resolve) => {
        answer = resolve
      }),
    )
    const dialog = await ship()
    expect(
      await within(dialog).findByRole('button', { name: 'Shipping…' }),
    ).toBeDisabled()
    expect(
      within(dialog).getByText('Shipping…', { selector: '[aria-live]' }),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(/^Requires /)).not.toBeInTheDocument()

    answer(shipped())
    await within(dialog).findByRole('link', { name: 'Pull request #7' })
    expect(within(dialog).queryByText('Shipping…')).not.toBeInTheDocument()
  })

  it('names the access an act needs to a person without it', () => {
    auth.can = () => false
    renderIntel(<AuthorityNote action="push" />)
    expect(screen.getByText('Requires write access')).toBeInTheDocument()
  })

  it('shows the answer at once, while the folder is still being read again', async () => {
    const never = new Promise<never>(() => {})
    const before: RunShipPreviewDTO = {
      commit: ['a.txt'],
      left_out: [],
      truncated: false,
    }
    preview(before)
      .mockResolvedValueOnce({
        repository: true,
        ship: before,
      } as RunGitStatusDTO)
      .mockReturnValue(never)
    vi.spyOn(gitpublishApi, 'intents')
      .mockResolvedValueOnce({ items: [] })
      .mockReturnValue(never)
    vi.spyOn(gitpublishApi, 'ship')
      .mockResolvedValueOnce({
        state: 'awaiting_approval',
        branch: BRANCH,
        commit: SHA,
        committed: true,
        approval_id: 'appr-1',
      })
      .mockResolvedValueOnce(shipped())
    // What was read stays in the cache after the dialog closes, as in the console.
    const queryClient = createTestQueryClient()
    queryClient.setDefaultOptions({ queries: { retry: false } })
    let dialog = await ship(undefined, queryClient)
    await within(dialog).findByText('Waiting for another person’s approval')
    // What the ship committed is no longer listed as what it would commit.
    expect(within(dialog).queryByText('a.txt')).not.toBeInTheDocument()
    expect(
      within(dialog).getByText('Reading this session’s changes…'),
    ).toBeInTheDocument()
    // Nor in the dialog that is opened again meanwhile.
    await userEvent.click(within(dialog).getAllByText('Close')[0]!)
    await userEvent.click(await screen.findByRole('button', { name: 'Ship' }))
    dialog = await screen.findByRole('dialog', { name: 'Ship this session' })
    expect(within(dialog).queryByText('a.txt')).not.toBeInTheDocument()
    expect(
      within(dialog).getByText('Reading this session’s changes…'),
    ).toBeInTheDocument()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Ship' }))
    await within(dialog).findByRole('link', { name: 'Pull request #7' })
  })

  it('never renders a pull request link that is not https', async () => {
    vi.spyOn(gitpublishApi, 'ship').mockResolvedValue(
      shipped({ pull_request_url: 'javascript:alert(1)' }),
    )
    const dialog = await ship()
    await within(dialog).findByText('Pull request #7')
    expect(within(dialog).queryByRole('link')).not.toBeInTheDocument()
    expect(within(dialog).getByText('Pull request #7')).toBeInTheDocument()
  })

  it('names the shipped branch whole, through PathText', async () => {
    vi.spyOn(gitpublishApi, 'ship').mockResolvedValue(shipped())
    const dialog = await ship()
    const outcome = await within(dialog).findByRole('status')
    expect(outcome).toHaveTextContent(`Shipped: ${BRANCH} is pushed.`)
    // PathText gives the branch its own hover with the whole value; plain text has none.
    expect(within(outcome).getByTitle(BRANCH)).toBeInTheDocument()
  })

  it('says the push waits for another person and offers to ship again', async () => {
    const send = vi
      .spyOn(gitpublishApi, 'ship')
      .mockResolvedValueOnce({
        state: 'awaiting_approval',
        branch: BRANCH,
        commit: SHA,
        committed: true,
        approval_id: 'appr-1',
      })
      .mockResolvedValueOnce(shipped())
    const dialog = await ship()
    expect(
      await within(dialog).findByText('Waiting for another person’s approval'),
    ).toBeInTheDocument()
    expect(within(dialog).getByText(/approval appr-1/)).toBeInTheDocument()

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Ship again' }),
    )
    expect(
      await within(dialog).findByRole('link', { name: 'Pull request #7' }),
    ).toBeInTheDocument()
    // The same decision: the engine replays what landed and goes on after the approval.
    expect(send.mock.calls[1]![1].operation_id).toBe(
      send.mock.calls[0]![1].operation_id,
    )
  })

  it('says why a push with a credential waits, and how to ship without an approval', async () => {
    const held = {
      state: 'awaiting_approval' as const,
      branch: BRANCH,
      commit: SHA,
      committed: true,
      approval_id: 'appr-1',
      secret_path: 'config/app.env',
    }
    vi.spyOn(gitpublishApi, 'ship')
      .mockResolvedValueOnce(held)
      .mockResolvedValueOnce({ ...held, secret_commit: '9f2c1d7e'.repeat(5) })
    const dialog = await ship()
    const outcome = await within(dialog).findByRole('status')
    // The approval says that it sends the credential; the way out comes with it, for a
    // server where nobody else can approve.
    expect(outcome).toHaveTextContent(
      'The push waits because it contains what looks like a credential. An approval sends it as it is.',
    )
    expect(outcome).toHaveTextContent('It is in config/app.env.')
    expect(outcome).toHaveTextContent('git commit --amend')

    // Taken out in a new commit, the earlier one still gives it, and is named.
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Ship again' }),
    )
    await waitFor(() =>
      expect(within(dialog).getByRole('status')).toHaveTextContent(
        'git rebase -i 9f2c1d7e9f2c~1',
      ),
    )
    expect(within(dialog).getByRole('status')).not.toHaveTextContent('--amend')
  })

  it('says a pull request that was not opened after the push landed', async () => {
    vi.spyOn(gitpublishApi, 'ship').mockResolvedValue({
      state: 'incomplete',
      branch: BRANCH,
      commit: SHA,
      committed: true,
      push: applied(),
      pull_request_error: 'base_not_allowed',
    })
    const dialog = await ship()
    const outcome = await within(dialog).findByRole('status')
    expect(outcome).toHaveTextContent(
      `${BRANCH} is pushed, but the pull request was not opened (base_not_allowed)`,
    )
    expect(within(outcome).getByTitle(BRANCH)).toBeInTheDocument()
  })

  it('names the branch whole when the push did not apply', async () => {
    vi.spyOn(gitpublishApi, 'ship').mockResolvedValue({
      state: 'incomplete',
      branch: BRANCH,
      commit: SHA,
      committed: true,
      push: applied({ state: 'rejected' }),
    })
    const dialog = await ship()
    const outcome = await within(dialog).findByRole('status')
    expect(outcome).toHaveTextContent(
      `The push of ${BRANCH} did not apply (Rejected by the host).`,
    )
    expect(within(outcome).getByTitle(BRANCH)).toBeInTheDocument()
  })

  it('lists what it commits and, apart, what it leaves in the folder and why', async () => {
    const read = preview({
      commit: ['a.txt'],
      left_out: [
        { path: 'b.txt', reason: 'other_session' },
        {
          path: 'c.txt',
          reason: 'other_session',
          session_run: 'run-2',
          session_name: 'docs pass',
        },
        { path: 'notes.md', reason: 'outside_session' },
      ],
      truncated: true,
    })
    renderIntel(<SessionPublish run={run} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Ship' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Ship this session',
    })
    const commits = await within(dialog).findByRole('region', {
      name: 'This session’s changes, committed by the ship',
    })
    expect(within(commits).getAllByRole('listitem')).toHaveLength(1)
    expect(commits).toHaveTextContent('a.txt')
    const left = within(dialog).getByRole('region', {
      name: 'Left in the folder, uncommitted',
    })
    const rows = within(left).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(rows[0]).toHaveTextContent(
      'b.txtchanged outside this session, while another session of this folder was working',
    )
    expect(rows[0]).not.toHaveTextContent('your session')
    expect(rows[1]).toHaveTextContent('(your session docs pass)')
    expect(rows[2]).toHaveTextContent('notes.mdchanged outside this session')
    expect(left).toHaveTextContent(
      'More changes are left out than this list shows.',
    )
    expect(read).toHaveBeenCalledWith(RUN, expect.anything())
  })

  it('says when nothing of the session’s is left to commit', async () => {
    preview({
      commit: [],
      left_out: [{ path: 'b.txt', reason: 'unknown' }],
      truncated: false,
    })
    vi.spyOn(gitpublishApi, 'ship').mockRejectedValue(
      new ApiError(
        409,
        'nothing_to_ship',
        'm',
        undefined,
        {},
        {
          error: { code: 'nothing_to_ship', message: 'm' },
          reason: 'nothing_of_this_session',
        },
      ),
    )
    const dialog = await ship()
    expect(
      within(dialog).getByText('This session has no changes left to commit.'),
    ).toBeInTheDocument()
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent(
      'Nothing this session changed is left to commit.',
    )
  })

  it('shows the truncation note even when left_out is empty (N2)', async () => {
    preview({ commit: ['a.txt'], left_out: [], truncated: true })
    renderIntel(<SessionPublish run={run} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Ship' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Ship this session',
    })
    expect(
      await within(dialog).findByText(
        'More changes are left out than this list shows.',
      ),
    ).toBeInTheDocument()
  })

  it('shows what commits already on the branch will be pushed without naming unseen people', async () => {
    preview({
      commit: [],
      left_out: [{ path: 'other.txt', reason: 'other_person' }],
      truncated: false,
      push: {
        ahead: 2,
        other_commits: 1,
        commits: [
          {
            sha: '1111111111112222',
            subject: 'My session commit',
            by_this_session: true,
            yours: true,
            author: 'Ana Lima',
          },
          {
            sha: '3333333333334444',
            subject: 'Other branch commit',
            by_this_session: false,
          },
        ],
      },
    })
    renderIntel(<SessionPublish run={run} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Ship' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Ship this session',
    })
    expect(
      await within(dialog).findByText(
        'Nothing of this session to commit; the branch is ahead and its commits will be pushed.',
      ),
    ).toBeInTheDocument()
    const pushRegion = within(dialog).getByRole('region', {
      name: 'What will be pushed',
    })
    expect(pushRegion).toHaveTextContent(
      '2 commit(s) already on the branch (1 not made by this session).',
    )
    expect(pushRegion).toHaveTextContent('My session commit')
    expect(pushRegion).toHaveTextContent('Other branch commit')
    expect(dialog).toHaveTextContent(
      'another person was working in this folder at that time',
    )
  })

  it('names the engine’s refusal, such as a folder on no branch', async () => {
    vi.spyOn(gitpublishApi, 'ship').mockRejectedValue(
      new ApiError(409, 'no_branch', 'no_branch'),
    )
    const dialog = await ship()
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent('no_branch')
    expect(alert).toHaveTextContent('on no branch')
  })

  it('links the session’s pull request again after the dialog is closed', async () => {
    vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({
      items: [
        applied({
          id: 'in-2',
          effect: 'pull_request',
          requested: { head_ref: BRANCH, base: 'main', commit: SHA },
          observed: {
            present: true,
            number: 7,
            merged: false,
            url: PR_URL,
          },
        }),
        applied({
          id: 'in-3',
          effect: 'pull_request',
          requested: { head_ref: 'agent/other', base: 'main', commit: SHA },
          observed: {
            present: true,
            number: 9,
            merged: false,
            url: 'https://github.com/acme/widgets/pull/9',
          },
        }),
      ],
    })
    renderIntel(<SessionPublish run={run} />)
    const link = await screen.findByRole('link', { name: 'Pull request #7' })
    expect(link).toHaveAttribute('href', PR_URL)
    expect(
      screen.queryByRole('link', { name: 'Pull request #9' }),
    ).not.toBeInTheDocument()
  })

  it('drops only Publish where the Git panel pushes, and keeps the pull request links', async () => {
    vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({
      items: [
        applied({
          id: 'in-2',
          effect: 'pull_request',
          requested: { head_ref: BRANCH, base: 'main', commit: SHA },
          observed: { present: true, number: 7, merged: false, url: PR_URL },
        }),
      ],
    })
    renderIntel(<SessionPublish run={run} gitPanel />)
    expect(
      await screen.findByRole('button', { name: 'Ship' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Publish' })).toBeNull()
    expect(
      await screen.findByRole('link', { name: 'Pull request #7' }),
    ).toHaveAttribute('href', PR_URL)
  })
})
