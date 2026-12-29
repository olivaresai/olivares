// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ChevronDown,
  ChevronRight,
  GitBranch,
  GitCommitHorizontal,
  Minus,
  Plus,
  RefreshCw,
} from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Kbd } from '@/components/ui/kbd'
import { FileTypeIcon } from '@/components/ui/file-type-icon'
import { PathText } from '@/components/ui/path-text'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tag } from '@/components/ui/tag'
import { Textarea } from '@/components/ui/textarea'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import {
  useAuthBoundary,
  type AuthBoundary,
} from '@/lib/api/sessions/auth-boundary'
import type {
  RunDTO,
  RunGitAction,
  RunGitRequest,
} from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { useKeptForm } from '@/lib/kept-text'
import { cn } from '@/lib/utils'
import { chordHint } from '@/lib/keybindings/model'
import { currentControlFence } from '@/features/agentops/work-fence'
import { useStepUpOwner, type StepUpAttempt } from '@/stores/step-up'
import { GitConflicts, unmergedFile } from './session-git-conflicts'
import { GitHunks } from './session-git-hunks'
import { LineCounts } from './session-branch-changes'
import { SessionPush, type GitStatus } from './session-push'
import './i18n'

/** Where the Git panel sits: `panel` is the Changes pane's, which also pushes and opens the
 * pull request; `lane` is a race session's, whose commit is merged into the session, never
 * published; `init` is the header's, only an Initialize Git button where the folder is not
 * a repository, with the panel's read and write path. */
type GitVariant = 'panel' | 'lane' | 'init'

/** The engine's 404 for a session folder that is not a Git repository, when it names it:
 * a state no poll changes, so the status is not read again by itself. */
const notRepository = (error: unknown) =>
  error instanceof ApiError && error.code === 'not_a_git_repository'

/** The engine's status reads untracked files one by one, so the only folder it lists
 * whole («platform-api/») is a Git repository of its own inside the session folder. The
 * engine does not stage one (Git would write a gitlink the list never shows), so Stage
 * all leaves it out and its row says why. */
const ownRepository = (file: GitStatus['files'][number]) =>
  file.path.endsWith('/')

/** The session folder's Git status: one read that the panel, the header's button and the
 * Changes pane share through its cache. `follow` re-reads it while the session works;
 * `cached` only sees what another reader fetched, and asks for nothing itself. */
export function useRunGit(
  run: RunDTO | undefined,
  epoch: number,
  read: 'once' | 'follow' | 'cached',
) {
  const { activeTenant } = useAuth()
  return useQuery({
    queryKey: agentOpsKeys.runGit(activeTenant, epoch, run?.run_ref ?? ''),
    queryFn: ({ signal }): Promise<GitStatus> =>
      agentOpsApi.gitStatus(run!.run_ref, { signal }),
    enabled:
      read !== 'cached' &&
      !!activeTenant &&
      !!run?.workspace_path &&
      run?.state !== 'cleaned',
    refetchInterval: (query) =>
      read === 'follow' &&
      (run?.state === 'running' || run?.state === 'idle') &&
      !notRepository(query.state.error) &&
      query.state.data?.repository !== false
        ? 5_000
        : false,
    retry: false,
  })
}

/** The session folder's Git, in one of its places (`GitVariant`). */
export function SessionGit({
  run,
  variant = 'panel',
  onViewDiff,
}: {
  run: RunDTO
  variant?: GitVariant
  /** Opens a file's diff in the Changes pane beside the panel; without it, no View diff. */
  onViewDiff?: (path: string) => void
}) {
  const boundary = useAuthBoundary()
  // Discard a draft and pending UI when the run or authenticated actor changes.
  return (
    <SessionGitPanel
      key={`${boundary.epoch}:${run.run_ref}`}
      run={run}
      boundary={boundary}
      variant={variant}
      onViewDiff={onViewDiff}
    />
  )
}

function SessionGitPanel({
  run,
  boundary,
  variant,
  onViewDiff,
}: {
  run: RunDTO
  boundary: AuthBoundary
  variant: GitVariant
  onViewDiff?: (path: string) => void
}) {
  const { t } = useTranslation('sessions')
  const kept = useKeptForm(`commit:${run.run_ref}`)
  const { activeTenant, can } = useAuth()
  const offlineGuard = useOfflineGuard()
  const client = useQueryClient()
  const captureOwner = useStepUpOwner()
  const id = useId()
  const [message, setMessage] = useState('')
  const [branchName, setBranchName] = useState('')
  const [creating, setCreating] = useState(false)
  // The commit box opened by hand, before anything is staged; and its message box, which
  // takes the focus when a person opens it.
  const [writing, setWriting] = useState(false)
  const messageBox = useRef<HTMLTextAreaElement | null>(null)
  const focusMessage = useRef(false)
  useEffect(() => {
    if (!writing || !focusMessage.current) return
    focusMessage.current = false
    messageBox.current?.focus()
  }, [writing])
  // The subject of the commit made here: the pull request's title starts from it.
  const [subject, setSubject] = useState('')
  const key = agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref)
  // The header's button reads once; the panel and a race session's panel follow a live session.
  const status = useRunGit(
    run,
    boundary.epoch,
    variant === 'init' ? 'once' : 'follow',
  )
  // A turn that ends may have changed the folder: its Git status, and the uncommitted
  // changes the Changes view lists, are read at once, not on the next poll. The engine
  // shows a session that answered its turn as idle.
  const turnState = useRef(run.state)
  useEffect(() => {
    const ended = turnState.current === 'running' && run.state !== 'running'
    turnState.current = run.state
    if (!ended) return
    for (const queryKey of [
      agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref),
      agentOpsKeys.runChanges(activeTenant, run.run_ref),
      agentOpsKeys.runWorktreeDiff(activeTenant, run.run_ref),
      agentOpsKeys.runCheckpoints(activeTenant, run.run_ref),
    ])
      void client.invalidateQueries(
        { queryKey },
        // The header and the panel both follow the turn: a read in flight is kept.
        { cancelRefetch: false },
      )
  }, [run.state, run.run_ref, activeTenant, boundary.epoch, client])
  const mutation = useMutation({
    mutationKey: [...key, 'action'],
    mutationFn: async ({
      action,
      body,
      attempt,
      tenant,
    }: {
      action: RunGitAction
      body: RunGitRequest
      attempt: StepUpAttempt
      // Captured at the click: a paused action resumed after a tenant switch still goes
      // to the tenant that started it.
      tenant: string | null
    }) => {
      attempt.dispatchGuard()
      // A folder with no repository has no status to say it is writable; the engine
      // refuses an init the folder does not permit. Git writes require sessions:git:write.
      if (
        !can('sessions:git:write') ||
        (action !== 'init' && !status.data?.writable)
      )
        throw new Error(t('git.readOnly'))
      const request = {
        tenant,
        signal: attempt.signal,
        dispatchGuard: attempt.dispatchGuard,
        sessionEffects: attempt.sessionEffects,
      }
      const fence = await currentControlFence(run, request)
      attempt.dispatchGuard()
      return agentOpsApi.gitAction(
        run.run_ref,
        action,
        fence === undefined ? body : { ...body, work_lease_fence: fence },
        request,
      )
    },
    onSuccess: async (_answer, { action, body, attempt, tenant }) => {
      if (!attempt.current()) return
      if (action === 'commit') {
        kept.forget()
        setMessage('')
        setWriting(false)
        setSubject(body.message?.split('\n')[0] ?? '')
      }
      if (action === 'branch' && body.create) {
        setBranchName('')
        setCreating(false)
      }
      // Refresh Git status before clearing the pending state, and invalidate companion
      // change/diff/checkpoint reads in parallel without stalling Git controls on them.
      void client.invalidateQueries({
        queryKey: agentOpsKeys.runChanges(tenant, run.run_ref),
      })
      void client.invalidateQueries({
        queryKey: agentOpsKeys.runWorktreeDiff(tenant, run.run_ref),
      })
      void client.invalidateQueries({
        queryKey: agentOpsKeys.runCheckpoints(tenant, run.run_ref),
      })
      await client.invalidateQueries({
        queryKey: agentOpsKeys.runGit(tenant, boundary.epoch, run.run_ref),
      })
    },
  })
  const writable = can('sessions:git:write') && status.data?.writable === true
  const disabled = !writable || mutation.isPending || status.isError
  const act = (action: RunGitAction, body: RunGitRequest) =>
    mutation.mutate({
      action,
      body,
      attempt: captureOwner().begin(),
      tenant: activeTenant,
    })
  if (!run.workspace_path || run.state === 'cleaned') return null
  // Older servers identify a plain folder with 404; current servers return status.
  const noRepository =
    status.data?.repository === false ||
    (status.error instanceof ApiError && status.error.status === 404)
  const initButton =
    noRepository &&
    can('sessions:git:write') &&
    status.data?.writable !== false ? (
      <Button
        variant="secondary"
        size="sm"
        disabled={mutation.isPending}
        onClick={() => act('init', {})}
      >
        <GitBranch className="size-3.5" aria-hidden="true" />
        {t('git.init')}
      </Button>
    ) : null
  if (variant === 'init') return initButton
  const data = noRepository ? undefined : status.data
  // A file in conflict is listed with the paused operation, not as staged or unstaged.
  const stagedFiles =
    data?.files.filter(
      (f) => f.index !== ' ' && f.index !== '?' && !unmergedFile(f),
    ) ?? []
  const unstagedFiles =
    data?.files.filter((f) => f.worktree !== ' ' && !unmergedFile(f)) ?? []
  const stageable = unstagedFiles.filter((f) => !ownRepository(f))
  const staged = stagedFiles.length > 0
  // Why Commit cannot run, the first that applies. What the panel already says (the person
  // may not write, the status failed) describes it where it stands, said once. While a
  // request runs it says Working… and needs no reason.
  const saidAbove = !writable
    ? `${id}-read-only`
    : status.isError
      ? `${id}-status`
      : undefined
  const commitReason =
    mutation.isPending || saidAbove
      ? undefined
      : !staged
        ? t('git.nothingStaged')
        : !message.trim()
          ? t('git.noMessage')
          : undefined
  // THE COMMIT BOX OPENS WHEN THERE IS SOMETHING TO COMMIT: a staged file, a message being
  // written, or a person who asks for it. Otherwise it is one quiet line, not a disabled box
  // and its sentences.
  const composing = staged || writing || message.trim() !== ''
  const clean = !!data && data.files.length === 0
  return (
    <section
      data-testid="session-git"
      className="flex min-w-0 flex-col gap-2.5"
      aria-labelledby={`${id}-title`}
    >
      {/* THE FOLDER'S GIT IN ONE CARD: its branch, a new one and whether it is clean. */}
      <div
        data-testid="git-card"
        className="flex min-w-0 flex-col divide-y divide-line rounded-card bg-surface shadow-[var(--shadow-card)]"
      >
        {/* THE BRANCH KEEPS ITS NAME: the picker takes the row's room, never less than
            12rem (the whole row where it is narrower). New, the state and Refresh follow it
            on the same line while they fit, and go together under it, at its end, in a
            narrow rail, rather than cut the branch to one letter. */}
        <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 py-1.5 ps-3 pe-2">
          <h3 id={`${id}-title`} className="sr-only">
            {t('git.title')}
          </h3>
          <div
            data-testid="git-branch-row"
            className="flex min-w-[min(100%,12rem)] flex-1 items-center gap-1.5"
          >
            <GitBranch
              className="size-4 shrink-0 text-text-3"
              aria-hidden="true"
            />
            {data ? (
              <>
                <label htmlFor={`${id}-branch`} className="sr-only">
                  {t('git.branch')}
                </label>
                {/* A detached HEAD is no branch to choose: the select says so, empty. */}
                <Select
                  value={data.branch || undefined}
                  disabled={disabled}
                  onValueChange={(name) =>
                    act('branch', { name, create: false })
                  }
                >
                  <SelectTrigger
                    id={`${id}-branch`}
                    className="min-w-0 flex-1 font-mono"
                  >
                    <SelectValue placeholder={t('git.detached')} />
                  </SelectTrigger>
                  <SelectContent>
                    {[
                      ...(data.branch && !data.branches.includes(data.branch)
                        ? [data.branch]
                        : []),
                      ...data.branches,
                    ].map((name) => (
                      <SelectItem key={name} value={name} className="font-mono">
                        {name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </>
            ) : (
              <span className="min-w-0 flex-1 truncate text-caption font-medium text-text">
                {t('git.title')}
              </span>
            )}
          </div>
          <div
            data-testid="git-branch-actions"
            className="ms-auto flex shrink-0 items-center gap-1.5"
          >
            {data ? (
              <>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={disabled}
                  aria-label={t('git.newBranch')}
                  aria-expanded={creating}
                  onClick={() => setCreating(!creating)}
                >
                  <Plus aria-hidden="true" />
                  {t('git.new')}
                </Button>
                <Tag
                  data-testid="git-state"
                  tone={clean ? 'ok' : 'warn'}
                  title={clean ? t('git.clean') : undefined}
                >
                  {clean
                    ? t('git.cleanShort')
                    : t('git.changed', {
                        count: data.files.length,
                        n: `${data.files.length}${data.truncated ? '+' : ''}`,
                      })}
                </Tag>
              </>
            ) : null}
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label={t('git.refresh')}
              disabled={status.isFetching || mutation.isPending}
              onClick={() => void status.refetch()}
            >
              <RefreshCw aria-hidden="true" />
            </Button>
          </div>
        </div>
        {creating && data ? (
          <form
            className="flex min-w-0 flex-col gap-2 px-3 py-2.5"
            onSubmit={(e) => {
              e.preventDefault()
              if (!disabled && branchName.trim())
                act('branch', { name: branchName.trim(), create: true })
            }}
          >
            <label htmlFor={`${id}-branch-name`} className="text-caption">
              {t('git.branchName')}
            </label>
            <Input
              id={`${id}-branch-name`}
              value={branchName}
              maxLength={512}
              disabled={disabled}
              onChange={(e) => setBranchName(e.target.value)}
            />
            <div className="flex gap-2">
              <Button
                size="sm"
                type="submit"
                disabled={disabled || !branchName.trim()}
              >
                {t('git.createBranch')}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                type="button"
                onClick={() => setCreating(false)}
                offlineOk
              >
                {t('git.cancel')}
              </Button>
            </div>
          </form>
        ) : null}
        {status.isPending ? (
          <p
            className="px-3 py-2 text-caption text-muted-foreground"
            role="status"
          >
            {t('git.loading')}
          </p>
        ) : null}
        {noRepository ? (
          <div className="flex flex-wrap items-center gap-2 px-3 py-2">
            <p
              id={`${id}-status`}
              className="text-caption text-muted-foreground"
            >
              {notRepository(status.error)
                ? t('git.noRepositoryChanges')
                : t('git.noRepository')}
            </p>
            {initButton}
          </div>
        ) : status.isError ? (
          <p
            id={`${id}-status`}
            role="alert"
            className="px-3 py-2 text-caption text-destructive"
          >
            {status.error.message}
          </p>
        ) : null}
        {data && !writable ? (
          <p
            id={`${id}-read-only`}
            className="px-3 py-2 text-caption text-muted-foreground"
          >
            {t('git.readOnly')}
          </p>
        ) : null}
      </div>
      {mutation.isError ? (
        <p role="alert" className="text-caption text-destructive">
          {mutation.error.message}
        </p>
      ) : null}
      {data ? (
        <>
          {data.operation ? (
            <GitConflicts
              run={run}
              status={{ ...data, operation: data.operation }}
            />
          ) : null}
          {data.files.length ? (
            <>
              <GitFiles
                run={run}
                label={t('git.staged')}
                files={stagedFiles}
                action="unstage"
                disabled={disabled}
                onAct={(path) => act('unstage', { paths: [path] })}
                more={
                  onViewDiff ? (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => onViewDiff(stagedFiles[0].path)}
                    >
                      {t('changes.viewDiff')}
                    </Button>
                  ) : null
                }
              />
              <GitFiles
                run={run}
                label={t('git.unstaged')}
                files={unstagedFiles}
                action="stage"
                disabled={disabled}
                onAct={(path) => act('stage', { paths: [path] })}
                more={
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={disabled || stageable.length === 0}
                    onClick={() =>
                      act('stage', {
                        paths: stageable.map((f) => f.path),
                      })
                    }
                  >
                    {t('git.stageAll')}
                  </Button>
                }
              />
            </>
          ) : null}
          {data.truncated ? (
            <p className="text-caption text-muted-foreground">
              {t('git.truncated')}
            </p>
          ) : null}
          {composing ? (
            <form
              data-testid="commit-composer"
              className="flex min-w-0 flex-col gap-2 rounded-card border border-line bg-surface p-3"
              onSubmit={(e) => {
                e.preventDefault()
                if (!disabled && staged && message.trim())
                  act('commit', { message })
              }}
            >
              <Field
                label={t('git.commitMessage')}
                htmlFor={`${id}-message`}
                description={t('git.commitHint')}
              >
                <Textarea
                  kept={kept.field('message')}
                  ref={messageBox}
                  value={message}
                  rows={2}
                  maxLength={8192}
                  disabled={disabled}
                  onChange={(e) => setMessage(e.target.value)}
                  aria-keyshortcuts="Control+Enter Meta+Enter"
                  // Enter starts a new line; Ctrl or ⌘ with Enter commits.
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                      e.preventDefault()
                      // requestSubmit() does not click Commit, so its gate is skipped:
                      // the key says why it does nothing while the engine is out.
                      if (offlineGuard) return offlineGuard.refuse()
                      e.currentTarget.form?.requestSubmit()
                    }
                  }}
                />
              </Field>
              {/* What Commit does, before it is pressed. */}
              {staged && data.branch ? (
                <p
                  data-testid="commit-does"
                  className="text-caption text-text-2"
                >
                  <Trans
                    t={t}
                    i18nKey="git.commitDoes"
                    count={stagedFiles.length}
                    values={{
                      n: `${stagedFiles.length}${data.truncated ? '+' : ''}`,
                    }}
                    components={{
                      branch: <PathText value={data.branch} copy={false} />,
                    }}
                  />
                </p>
              ) : null}
              <div className="flex flex-wrap items-center gap-2">
                <DisabledReason
                  mode="native"
                  disabled={!!commitReason}
                  reason={commitReason ?? t('git.commit')}
                >
                  <Button
                    size="sm"
                    type="submit"
                    // While the folder has uncommitted changes, Commit is the next step.
                    variant={data.files.length ? 'primary' : 'secondary'}
                    className="self-start"
                    disabled={mutation.isPending || !!saidAbove}
                    aria-describedby={saidAbove}
                    aria-keyshortcuts="Control+Enter Meta+Enter"
                  >
                    {mutation.isPending ? t('git.working') : t('git.commit')}
                    {/* Drawn, not text: the button's name stays Commit (WCAG 2.5.3).
                        A key inside a button takes the button's ink, and a disabled
                        button fades as a whole: the chip dims with Commit. */}
                    <Kbd
                      aria-hidden
                      data-keys={chordHint('Mod+Enter')}
                      className="before:content-[attr(data-keys)]"
                    />
                  </Button>
                </DisabledReason>
                {/* Opened by hand with nothing staged and nothing written: it folds back. */}
                {!staged && !message.trim() ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    type="button"
                    onClick={() => setWriting(false)}
                    offlineOk
                  >
                    {t('git.cancel')}
                  </Button>
                ) : null}
              </div>
            </form>
          ) : (
            <div
              data-testid="commit-collapsed"
              className="flex min-w-0 items-center gap-2 rounded-tile border border-dashed border-line py-1 ps-3 pe-1 text-caption text-text-2"
            >
              <GitCommitHorizontal
                aria-hidden="true"
                className="size-4 shrink-0 text-text-3"
              />
              <span className="min-w-0 flex-1 truncate">
                {t('git.nothingStagedShort')}
              </span>
              {/* A person who may not write is told so in the card above: no box to open. */}
              {writable ? (
                <Button
                  variant="ghost"
                  size="sm"
                  aria-expanded={false}
                  onClick={() => {
                    setWriting(true)
                    focusMessage.current = true
                  }}
                >
                  {t('git.writeMessage')}
                </Button>
              ) : null}
            </div>
          )}
          {/* Then where the commit goes: pushed, and its pull request. Empty, it takes no room. */}
          {variant === 'panel' ? (
            <div
              data-testid="git-push"
              className="min-w-0 border-t border-line pt-2.5 empty:hidden"
            >
              <SessionPush
                run={run}
                status={data}
                uncommitted={data.files.length > 0}
                subject={subject}
              />
            </div>
          ) : null}
        </>
      ) : null}
    </section>
  )
}

/** A file's Git letter in its own ink: added and untracked green, deleted red, a conflict
 * amber, every other change (modified, renamed, copied, type) blue. */
function statusInk(code: string): string {
  switch (code) {
    case 'A':
    case '?':
      return 'bg-ok-soft text-ok'
    case 'D':
      return 'bg-bad-soft text-bad'
    case 'U':
      return 'bg-warn-soft text-warn'
    default:
      return 'bg-info-soft text-info'
  }
}

/** One of the panel's two lists of the folder's files: what is staged, each with Unstage,
 * or what is not, each with Stage, and each with the lines it gained and lost. A file
 * changed in both is in both; an empty list is not shown. A file's own changes open under
 * the list, each with its Stage or Unstage. `more` is the list's own act, at the end of its
 * heading (View diff, Stage all). */
function GitFiles({
  run,
  label,
  files,
  action,
  disabled,
  onAct,
  more,
}: {
  run: RunDTO
  label: string
  files: GitStatus['files']
  action: 'stage' | 'unstage'
  disabled: boolean
  onAct: (path: string) => void
  more?: ReactNode
}) {
  const { t } = useTranslation('sessions')
  const id = useId()
  const [open, setOpen] = useState<string | null>(null)
  if (!files.length) return null
  const Icon = action === 'stage' ? Plus : Minus
  const shown = files.some((f) => f.path === open) ? open : null
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex min-h-8 items-center justify-between gap-2">
        <h4 id={id} className="text-caption font-medium">
          {label}{' '}
          <span className="font-normal text-muted-foreground tabular-nums">
            {files.length}
          </span>
        </h4>
        {more}
      </div>
      <BoxedList
        role="list"
        aria-labelledby={id}
        className="max-h-60 overflow-y-auto"
      >
        {files.map((file) => (
          // The pane is narrow: the file keeps the width its name needs, and the counts and the
          // actions go to a second line when both do not fit on one.
          <BoxedListRow
            key={file.path}
            role="listitem"
            className="flex-wrap gap-x-2.5 gap-y-1"
          >
            <span
              data-slot="git-file-status"
              className={cn(
                'inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded-sm px-1 font-mono text-mono-s font-bold',
                statusInk(action === 'stage' ? file.worktree : file.index),
              )}
              aria-label={t('git.fileStatus', {
                index: file.index,
                worktree: file.worktree,
              })}
            >
              {action === 'stage' ? file.worktree : file.index}
            </span>
            <span className="inline-flex shrink-0 text-text-2 [&>svg]:size-4">
              <FileTypeIcon path={file.path} />
            </span>
            <PathText
              value={file.path}
              copy={false}
              className="min-w-40 flex-1"
            />
            {ownRepository(file) ? (
              <span className="shrink-0 text-caption text-muted-foreground">
                {t('git.ownRepository')}
              </span>
            ) : (
              <span className="ml-auto flex shrink-0 items-center gap-1">
                <LineCounts file={file} />
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-expanded={shown === file.path}
                  aria-controls={
                    shown === file.path ? `${id}-hunks` : undefined
                  }
                  aria-label={
                    action === 'stage'
                      ? t('git.showHunksUnstaged', { path: file.path })
                      : t('git.showHunksStaged', { path: file.path })
                  }
                  onClick={() =>
                    setOpen(shown === file.path ? null : file.path)
                  }
                >
                  {shown === file.path ? (
                    <ChevronDown aria-hidden="true" />
                  ) : (
                    <ChevronRight aria-hidden="true" />
                  )}
                </Button>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  disabled={disabled}
                  aria-label={
                    action === 'stage'
                      ? t('git.stage', { path: file.path })
                      : t('git.unstage', { path: file.path })
                  }
                  onClick={() => onAct(file.path)}
                >
                  <Icon aria-hidden="true" />
                </Button>
              </span>
            )}
          </BoxedListRow>
        ))}
      </BoxedList>
      {shown !== null ? (
        <GitHunks
          id={`${id}-hunks`}
          run={run}
          path={shown}
          sides={[action === 'stage' ? 'unstaged' : 'staged']}
        />
      ) : null}
    </div>
  )
}
