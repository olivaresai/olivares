// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT THE SESSION CHANGED, beside its conversation (TARGET §2, the Conductor concept): the
// files in the session's folder that changed since it started, newest first, and the lines of
// one of them under its row on click (file-in-place.tsx), or large, over the thread, to
// compare side by side, comment on a line and stage one change at a time. The engine reads the folder without running anything in it
// (modules/sessions/run_changes.go).
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, ChevronDown, ChevronRight, FileDiff } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox } from '@/components/ui/checkbox'
import { Button } from '@/components/ui/button'
import { Well } from '@/components/ui/well'
import { PathText } from '@/components/ui/path-text'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO, RunWorktreeDiffDTO } from '@/lib/api/sessions/types'
import { DiffDialog } from '@/components/ui/diff-dialog'
import {
  ChangedFileList,
  FilePicker,
  LineCommentForm,
  ReviewedMark,
  SessionBranchChanges,
  useFolderChanges,
  useOpenFile,
  ViewDiffButton,
} from './session-branch-changes'
import { FileInPlace, FileLines } from './file-in-place'
import { CodeDiff } from '@/components/ui/code-diff'
import { headUnavailable } from '@/features/shared/head-unavailable'
import { OpenInEditor } from '@/features/shared/open-in-editor'
import { RelTimeLabel } from '@/features/shared'
import { useAuth } from '@/lib/auth/context'
import { firstChangedLine } from '@/lib/editor-links'
import { ApiError } from '@/lib/api/errors'
import { formatBytes } from '@/lib/format'
import { useReviewed } from '@/stores/reviewed'
import { GitHunks } from './session-git-hunks'
import {
  hasCheckpoint,
  TurnCheckpoints,
  turnFilesNote,
} from './turn-checkpoints'
import './i18n'

/** While the agent works the list follows it; a finished session does not change. */
const WORKING_REFRESH_MS = 5_000

/** The engine's 404 for a folder that is not a Git repository: no read changes that. */
const notGitRepository = (error: unknown) =>
  error instanceof ApiError &&
  error.status === 404 &&
  error.code === 'not_a_git_repository'

/** One comparison the Changes picker offers. */
interface ScopeOption {
  value: string
  label: string
  disabled?: boolean
}

/** A file the Git panel asks to open on its diff, in the session `run`; `n` tells one
 * request from the next. */
export type DiffRequest = { run: string; path: string; n: number }

export function SessionChanges({
  run,
  openRequest,
}: {
  run: RunDTO
  openRequest?: DiffRequest | null
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant, can } = useAuth()
  const canReadFiles =
    !run.workspace_ref || can('sessions:workspace-content:read')
  const boundary = useAuthBoundary()
  const client = useQueryClient()
  const folderDiffKey = agentOpsKeys.runWorktreeDiff(activeTenant, run.run_ref)
  const reading = useOpenFile()
  const { open, place, setPlace } = reading
  // The file whose hunks, each staged or unstaged on its own, are asked for in the large view.
  const [hunksOf, setHunksOf] = useState<string | null>(null)
  const hunksOpen = open !== null && hunksOf === open
  const hunksId = useId()
  const [chosen, setScope] = useState('session')
  const working = run.state === 'running' || run.state === 'idle'
  const changes = useFolderChanges(run)
  const checkpoints = useQuery({
    queryKey: agentOpsKeys.runCheckpoints(activeTenant, run.run_ref),
    queryFn: ({ signal }) =>
      agentOpsApi.runCheckpoints(run.run_ref, { signal }),
    refetchInterval: working ? WORKING_REFRESH_MS : false,
  })
  // The folder's diff stands for Git once it compares the folder or finds no
  // repository. It is read from the cache: that query waits on this one, below.
  const folderAnswered = () => {
    const diff = client.getQueryState<RunWorktreeDiffDTO>(folderDiffKey)
    return diff?.data?.working_tree === true || notGitRepository(diff?.error)
  }
  // Read status first: a plain folder has no Git comparison to request.
  const git = useQuery({
    queryKey: agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref),
    queryFn: ({ signal }) => agentOpsApi.gitStatus(run.run_ref, { signal }),
    enabled: (query) =>
      (!!run.workspace_path || chosen === 'working') &&
      !folderAnswered() &&
      !notGitRepository(query.state.error),
    // The poll stops on the folder's answer too. TanStack compares the interval with
    // the last one; an `enabled` that reads the cache compares equal to itself.
    refetchInterval: (query) =>
      working &&
      chosen === 'working' &&
      !folderAnswered() &&
      query.state.data?.repository !== false &&
      !notGitRepository(query.state.error)
        ? WORKING_REFRESH_MS
        : false,
  })
  const folderDiff = useQuery({
    queryKey: folderDiffKey,
    queryFn: ({ signal }) => agentOpsApi.worktreeDiff(run.run_ref, { signal }),
    enabled:
      !run.worktree_branch &&
      !!run.workspace_path &&
      git.isSuccess &&
      git.data.repository !== false,
  })
  const uncommitted =
    folderDiff.data?.working_tree === true ||
    (folderDiff.error instanceof ApiError && folderDiff.error.status === 409) ||
    (chosen === 'branch' && folderDiff.isFetching)
  const gitFile = git.data?.files.filter((f) => f.path === open).at(-1)
  const emptyFile = {
    path: open!,
    size: 0,
    text: '',
    binary: false,
    truncated: false,
  }
  const turns = checkpoints.data?.available ? checkpoints.data.turns : []
  // Once the engine has compared a session's own folder with its last commit, its
  // uncommitted work has one scope, «Uncommitted changes» (the Working tree compares
  // the same), or none in a folder that is not a Git repository; a turn is offered
  // once there is one. A folder it cannot compare (no commit yet, 409) keeps the
  // Working tree: only Git's status lists the files there.
  const notRepository =
    git.data?.repository === false ||
    notGitRepository(folderDiff.error) ||
    notGitRepository(git.error)
  const known = folderDiff.data?.working_tree === true || notRepository
  const latest: ScopeOption = {
    value: 'latest',
    label: t('changes.latest'),
    disabled: !turns.length,
  }
  const scopes: ScopeOption[] = [
    { value: 'session', label: t('changes.session') },
    ...(known ? [] : [{ value: 'working', label: t('shared:diff.working') }]),
    ...(run.worktree_branch
      ? [{ value: 'branch', label: t('shared:diff.branch') }]
      : uncommitted
        ? [{ value: 'branch', label: t('branchChanges.folder.title') }]
        : []),
    ...(known && !turns.length ? [] : [latest]),
    ...[...turns].reverse().map((turn) => ({
      value: String(turn.seq),
      label: t('checkpoints.turn', { n: turn.seq }),
    })),
  ]
  const scope = scopes.some((s) => s.value === chosen) ? chosen : 'session'
  // The Git panel's View diff: its file opens here, compared with HEAD where a scope does
  // (the Working tree), else in the session's scope; never in a branch's list.
  const workingOffered = scopes.some((s) => s.value === 'working')
  const [handledRequest, setHandledRequest] = useState<DiffRequest | null>(null)
  if (
    canReadFiles &&
    openRequest &&
    openRequest.run === run.run_ref &&
    handledRequest !== openRequest
  ) {
    setHandledRequest(openRequest)
    if (workingOffered) setScope('working')
    else if (scope === 'branch') setScope('session')
    reading.enlarge(openRequest.path)
  }
  const turn =
    scope === 'latest'
      ? turns.at(-1)
      : turns.find((t) => String(t.seq) === scope)
  // The whole session is read from the first turn with a checkpoint.
  const baseline = scope === 'session' ? turns.find(hasCheckpoint) : turn
  const tip = scope === 'session' ? turns.at(-1) : turn
  const scopedFiles = turn
    ? turn.files
    : scope === 'session' && turns.length
      ? checkpoints.data?.files
      : undefined
  const file = useQuery({
    queryKey: [
      ...agentOpsKeys.runChanges(activeTenant, run.run_ref),
      'file',
      scope,
      scope === 'working' ? gitFile : undefined,
      baseline?.seq,
      tip?.seq,
      open,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi
        .changedFile(run.run_ref, open!, {
          signal,
          ...(tip
            ? {
                turn: tip.seq,
                side:
                  scope === 'session' ? ('current' as const) : ('end' as const),
              }
            : {}),
        })
        .catch((error: unknown) => {
          if (
            scope === 'working' &&
            (gitFile?.index === 'D' || gitFile?.worktree === 'D') &&
            error instanceof ApiError &&
            error.status === 404
          )
            return emptyFile
          throw error
        }),
    enabled: canReadFiles && open !== null,
    refetchInterval: working ? WORKING_REFRESH_MS : false,
  })
  // Compare the selected snapshot range; older sessions without checkpoints use HEAD.
  // Binary and cut-off files cannot be compared.
  const head = useQuery({
    queryKey: [
      ...agentOpsKeys.runChanges(activeTenant, run.run_ref),
      'file',
      scope,
      scope === 'working' ? gitFile : undefined,
      baseline?.seq,
      tip?.seq,
      open,
      'head',
    ],
    queryFn: ({ signal }) =>
      agentOpsApi
        .changedFile(run.run_ref, open!, {
          signal,
          ...(baseline
            ? { turn: baseline.seq, side: 'start' as const }
            : { rev: 'HEAD' as const }),
        })
        .catch((error: unknown) => {
          if (
            scope === 'working' &&
            gitFile?.index === '?' &&
            error instanceof ApiError &&
            error.status === 404
          )
            return emptyFile
          throw error
        }),
    enabled:
      canReadFiles &&
      open !== null &&
      (baseline !== undefined ||
        (!notRepository && (!run.workspace_path || git.isSuccess))) &&
      file.data !== undefined &&
      !file.data.binary &&
      !file.data.truncated,
    refetchOnWindowFocus: false,
  })
  const data = changes.data
  // One shape for the three reads a scope lists: a turn's or the session's files (status
  // and line counts), Git's status of the working tree, or the folder's written files.
  const files: {
    path: string
    added?: number
    removed?: number
    modified_at?: string
  }[] =
    scope === 'working'
      ? [...new Map((git.data?.files ?? []).map((f) => [f.path, f])).values()]
      : (scopedFiles ?? data?.files ?? [])
  // A reviewed mark holds only while the console can tell the file is the same:
  // a finished turn never changes; otherwise the folder's read must say when it
  // last wrote the file and its size. Without them the row shows no mark, and
  // the diff holds the mark for the two texts it compares.
  const revision = (path: string | null) => {
    const row = files.find((f) => f.path === path)
    if (turn && !turn.open) return JSON.stringify([turn.seq, row])
    const written = data?.files.find((f) => f.path === path)
    return written ? JSON.stringify([turn?.seq, row, written]) : null
  }
  const [reviewed, setReviewed] = useReviewed(
    `${run.run_ref}:${scope}:${open}`,
    // Without the folder's write time the revision is the two texts the reads give, each
    // as its length and a digest, so an edit that keeps the size still drops the mark. The
    // mark itself stays a plain string (path and revision); only the texts are digested.
    // Upgrade trigger: the engine names the file's blob in the changed-file read.
    revision(open) ??
      `text:${textRevision(head.data?.text)}:${textRevision(file.data?.text)}`,
  )
  // The diff and editor link share the same baseline.
  const committed =
    file.data &&
    !file.data.truncated &&
    head.data &&
    !head.data.binary &&
    !head.data.truncated
      ? head.data.text
      : undefined
  const firstChange =
    file.data && !file.data.binary
      ? firstChangedLine(committed, file.data.text)
      : undefined
  // The folder Olivares created for the run is named by the run's id: no name to show.
  const title =
    data?.folder && data.folder !== run.run_ref
      ? t('changes.title', { folder: data.folder })
      : t('changes.titleNoFolder')

  // The picker is as wide as its words. In the heading it may take the whole line, which
  // the heading gives it under the folder's name in a narrow rail; over a diff it keeps to
  // 60% of the dialog.
  const picker = (width: string) => (
    <select
      aria-label={t('changes.scope')}
      value={scope}
      onChange={(event) => {
        setScope(event.target.value)
        reading.close()
      }}
      className={`h-7 ${width} min-w-0 shrink rounded-ctl border border-ctl-border bg-surface px-1.5 text-caption text-text focus-ring`}
    >
      {scopes.map((option) => (
        <option
          key={option.value}
          value={option.value}
          disabled={option.disabled}
        >
          {option.label}
        </option>
      ))}
    </select>
  )
  // With one scope left there is nothing to choose: its name, not a picker.
  const scopeControl = (width: string) =>
    scopes.length === 1 ? (
      <p className="min-w-0 shrink truncate text-caption text-text-3">
        {scopes[0].label}
      </p>
    ) : (
      picker(width)
    )
  const editor =
    open !== null && run.workspace_path ? (
      <OpenInEditor root={run.workspace_path} file={open} line={firstChange} />
    ) : null
  // What the open file says before its lines, under its row and in the large view alike.
  const unread = file.isPending ? (
    <p className="text-caption text-muted-foreground">{t('changes.loading')}</p>
  ) : file.isError ? (
    <p className="text-caption text-danger">{t('changes.error')}</p>
  ) : file.data.binary || head.data?.binary ? (
    <p className="text-caption text-muted-foreground">
      {tip
        ? t('branchChanges.binary')
        : t('changes.binary', { size: formatBytes(file.data.size) })}
    </p>
  ) : null
  // A file with nothing to compare it with (no commit holds it, or a text was cut) is its
  // text as it stands, and why when the comparison failed.
  const plain = file.data ? (
    <>
      <Well
        data-testid="changes-file"
        label={t('git.hunks', { path: open })}
        className={reading.large ? 'max-h-96' : 'max-h-80'}
      >
        {file.data.text}
      </Well>
      {(baseline ? head.isError : headUnavailable(head.error)) ? (
        <p role="status" className="text-caption text-danger">
          {t('changes.error')}
        </p>
      ) : null}
    </>
  ) : null
  const cut =
    file.data?.truncated || head.data?.truncated ? (
      <p className="text-caption text-muted-foreground">
        {t('changes.fileTruncated')}
      </p>
    ) : null

  return (
    <section
      data-testid="session-changes"
      aria-labelledby={`${hunksId}-title`}
      className="flex min-w-0 flex-col gap-2"
    >
      {/* ONE LINE OF HEADING while both fit: the folder the session changed, and the
          comparison it is read in; what it means is the comparison's own words. A narrow
          rail puts the comparison under the folder, whole, rather than cut both. */}
      <div
        data-testid="changes-heading"
        className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5"
      >
        <div className="flex min-w-0 flex-auto items-center gap-2">
          <FileDiff aria-hidden className="size-4 shrink-0 text-text-3" />
          <h3
            id={`${hunksId}-title`}
            title={title}
            className="min-w-0 truncate text-caption font-medium text-text"
          >
            {title}
          </h3>
        </div>
        {reading.large ? null : scopeControl('max-w-full')}
      </div>
      {notRepository ? (
        <p role="status" className="text-caption text-muted-foreground">
          {t('git.noRepository')} {t('changes.stillListed')}
        </p>
      ) : null}
      {checkpoints.isError ? (
        <p role="status" className="text-caption text-danger">
          {t('changes.error')}
        </p>
      ) : null}
      {scope === 'branch' ? (
        <SessionBranchChanges key={run.run_ref} run={run} />
      ) : (
        <>
          {open !== null && reading.large ? (
            <DiffDialog title={open} onClose={reading.shrink}>
              {scopeControl('max-w-[60%]')}
              <FilePicker files={files} value={open} onValue={reading.pick} />
              <div className="flex flex-wrap items-center justify-between gap-x-2">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={reading.close}
                  offlineOk
                >
                  <ArrowLeft className="size-3.5" />
                  {t('changes.back')}
                </Button>
                {editor}
              </div>
              <PathText value={open} wrap />
              {gitFile && run.workspace_path && !notRepository ? (
                <>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="self-start"
                    aria-expanded={hunksOpen}
                    aria-controls={hunksOpen ? hunksId : undefined}
                    onClick={() => setHunksOf(hunksOpen ? null : open)}
                  >
                    {hunksOpen ? (
                      <ChevronDown className="size-3.5" aria-hidden="true" />
                    ) : (
                      <ChevronRight className="size-3.5" aria-hidden="true" />
                    )}
                    {t('git.stageByHunk')}
                  </Button>
                  {hunksOpen ? (
                    <GitHunks
                      id={hunksId}
                      run={run}
                      path={open}
                      sides={['unstaged', 'staged']}
                    />
                  ) : null}
                </>
              ) : null}
              {unread ??
                (file.data && committed !== undefined ? (
                  <>
                    <label className="flex items-center gap-2 text-caption">
                      <Checkbox
                        checked={reviewed}
                        onCheckedChange={(checked) =>
                          setReviewed(checked === true)
                        }
                      />
                      {t('shared:diff.reviewed')}
                    </label>
                    <CodeDiff
                      original={committed}
                      modified={file.data.text}
                      language="text"
                      originalLabel={baseline ? t('changes.before') : 'HEAD'}
                      modifiedLabel={t('changes.after')}
                      height="55vh"
                      onLineClick={(side, line) =>
                        setPlace({ side, line: String(line) })
                      }
                    />
                    <LineCommentForm
                      key={`${scope}:${open}`}
                      run={run}
                      path={open}
                      original={committed}
                      modified={file.data.text}
                      place={place}
                      onPlace={setPlace}
                      comparison={{
                        original: baseline
                          ? `${t('checkpoints.turn', { n: baseline.seq })} · ${t('changes.before')}`
                          : 'HEAD',
                        modified:
                          tip && scope !== 'session'
                            ? `${t('checkpoints.turn', { n: tip.seq })} · ${t('changes.after')}`
                            : t('shared:diff.working'),
                      }}
                    />
                  </>
                ) : (
                  plain
                ))}
              {unread ? null : cut}
            </DiffDialog>
          ) : null}
          {changes.isPending ||
          checkpoints.isPending ||
          (scope === 'working' && git.isPending) ? (
            <p className="text-caption text-muted-foreground">
              {t('changes.loading')}
            </p>
          ) : changes.isError || (scope === 'working' && git.isError) ? (
            <p className="text-caption text-danger">{t('changes.error')}</p>
          ) : !data?.folder ? (
            <p className="text-caption text-muted-foreground">
              {t('changes.none')}
            </p>
          ) : turn?.files_unreadable ? (
            <p
              role="status"
              data-testid="turn-unreadable"
              className="text-caption text-muted-foreground"
            >
              {turnFilesNote(turn, t)}
            </p>
          ) : files.length === 0 ? (
            <p className="text-caption text-muted-foreground">
              {t('changes.empty')}
            </p>
          ) : (
            <ChangedFileList
              files={files}
              hidden={reading.large}
              testId="changes-list"
              onOpen={canReadFiles ? reading.toggle : undefined}
              open={reading.inPlace}
              detail={
                <FileInPlace
                  reviewed={
                    unread === null && committed !== undefined
                      ? reviewed
                      : undefined
                  }
                  onReviewed={setReviewed}
                  editor={editor}
                  onEnlarge={() => open !== null && reading.enlarge(open)}
                >
                  {unread ??
                    (open !== null && file.data && committed !== undefined ? (
                      <FileLines
                        label={t('git.hunks', { path: open })}
                        original={committed}
                        modified={file.data.text}
                        onEnlarge={() => reading.enlarge(open)}
                      />
                    ) : (
                      plain
                    ))}
                  {unread ? null : cut}
                </FileInPlace>
              }
              trailing={(f) => (
                <>
                  <ReviewedMark
                    id={`${run.run_ref}:${scope}:${f.path}`}
                    revision={revision(f.path)}
                  />
                  {f.modified_at ? (
                    <RelTimeLabel
                      ts={f.modified_at}
                      className="shrink-0 text-caption text-text-2"
                    />
                  ) : null}
                </>
              )}
              foot={
                (turn?.truncated ??
                (turns.length ? checkpoints.data?.truncated : data?.truncated))
                  ? t('changes.truncated', { count: files.length })
                  : null
              }
            />
          )}
          {canReadFiles &&
          data?.folder &&
          !changes.isPending &&
          !checkpoints.isPending &&
          !changes.isError &&
          !(scope === 'working' && (git.isPending || git.isError)) ? (
            <ViewDiffButton
              files={files}
              onOpen={(first) => reading.enlarge(open ?? first)}
            />
          ) : null}
        </>
      )}
      {/* What each turn changed, under the files: the way back, once the work is read. */}
      {!reading.large && scope === 'session' ? (
        <TurnCheckpoints run={run} />
      ) : null}
    </section>
  )
}

/** A text as its length and a 32-bit FNV-1a digest of its UTF-16 units: the revision of a
 *  file the folder read gives no write time for ( S2). Empty for no text.*/
function textRevision(text: string | undefined): string {
  if (text === undefined) return ''
  let h = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return `${text.length}.${(h >>> 0).toString(16)}`
}
