// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A MERGE, REBASE OR CHERRY-PICK PAUSED ON CONFLICTS, in the session's Git panel: the files
// in conflict, each opened with its base, ours and theirs and resolved by a side, per
// conflict or by hand, or by the session's tool when the person asks it; a file the
// folder already holds resolved is reviewed as a diff first. Then the operation
// continues or is aborted. The engine reads the paused state from Git and writes
// nothing until the person acts (modules/sessions/run_git.go).
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { CodeDiff } from '@/components/ui/code-diff'
import { CodeEditor } from '@/components/ui/code-editor'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DiffDialog } from '@/components/ui/diff-dialog'
import { useKeptOffer } from '@/components/ui/kept-offer'
import { PathText } from '@/components/ui/path-text'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type {
  RunDTO,
  RunGitAction,
  RunGitRequest,
  RunGitStatusDTO,
} from '@/lib/api/sessions/types'
import { currentControlFence } from '@/features/agentops/work-fence'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { useKeptForm } from '@/lib/kept-text'
import { useStepUpOwner, type StepUpAttempt } from '@/stores/step-up'
import { isLiveRun } from './provenance'
import './i18n'

/** A status pair Git gives a file in conflict. */
export const unmergedFile = (f: { index: string; worktree: string }) =>
  ['DD', 'AU', 'UD', 'UA', 'DU', 'AA', 'UU'].includes(f.index + f.worktree)

/** The work-tree text of a file in conflict, cut at Git's markers. */
export type ConflictRegion =
  | { kind: 'text'; text: string }
  | {
      kind: 'conflict'
      raw: string
      ours: string
      base?: string
      theirs: string
    }
type Conflict = Extract<ConflictRegion, { kind: 'conflict' }>
export type ConflictChoice = 'ours' | 'theirs' | 'both' | 'base'

const OPEN = /^<{7}(?: |\r?\n|$)/
const BASE = /^\|{7}(?: |\r?\n|$)/
const SPLIT = /^={7}(?:\r?\n|$)/
const CLOSE = /^>{7}(?: |\r?\n|$)/
/** A line that still opens or closes a conflict. */
const MARKER = /^(?:<{7}|>{7})(?: |$)/m

export function parseConflicts(text: string): ConflictRegion[] {
  const lines = text.match(/[^\n]*\n|[^\n]+$/g) ?? []
  const regions: ConflictRegion[] = []
  let plain = ''
  for (let i = 0; i < lines.length; i++) {
    if (OPEN.test(lines[i]!)) {
      let part: 'ours' | 'base' | 'theirs' = 'ours'
      const sides = {
        ours: '',
        base: undefined as string | undefined,
        theirs: '',
      }
      let end = -1
      for (let j = i + 1; j < lines.length && end < 0; j++) {
        const line = lines[j]!
        if (part === 'ours' && BASE.test(line)) {
          part = 'base'
          sides.base = ''
        } else if (part !== 'theirs' && SPLIT.test(line)) part = 'theirs'
        else if (part === 'theirs' && CLOSE.test(line)) end = j
        else if (part === 'base') sides.base += line
        else sides[part] += line
      }
      if (end >= 0) {
        if (plain) regions.push({ kind: 'text', text: plain })
        plain = ''
        regions.push({
          kind: 'conflict',
          raw: lines.slice(i, end + 1).join(''),
          ...sides,
        })
        i = end
        continue
      }
    }
    plain += lines[i]
  }
  if (plain) regions.push({ kind: 'text', text: plain })
  return regions
}

/** The text with each chosen conflict replaced; an unchosen one keeps its markers. */
export function composeResolution(
  regions: ConflictRegion[],
  choices: Record<number, ConflictChoice>,
): string {
  let n = -1
  return regions
    .map((region) => {
      if (region.kind === 'text') return region.text
      const choice = choices[++n]
      if (choice === 'ours') return region.ours
      if (choice === 'theirs') return region.theirs
      if (choice === 'both') return region.ours + region.theirs
      if (choice === 'base') return region.base ?? ''
      return region.raw
    })
    .join('')
}

/** The paused operation of the session's folder, its files in conflict and its
 * Continue and Abort. Shown only while the status names an operation. */
export function GitConflicts({
  run,
  status,
}: {
  run: RunDTO
  status: RunGitStatusDTO & { operation: { kind: string } }
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const client = useQueryClient()
  const captureOwner = useStepUpOwner()
  const id = useId()
  const [open, setOpen] = useState<string | null>(null)
  const kept = useKeptForm(`conflict:${run.run_ref}:${open ?? ''}`)
  const [confirming, setConfirming] = useState(false)
  const [asked, setAsked] = useState(false)
  const gitKey = agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref)
  const mutation = useMutation({
    mutationKey: [...gitKey, 'conflict'],
    // The tenant travels with the request it was chosen in, never from this render.
    mutationFn: async ({
      action,
      body,
      tenant,
      attempt,
    }: {
      action: RunGitAction
      body: RunGitRequest
      tenant: string | null
      attempt: StepUpAttempt
    }) => {
      attempt.dispatchGuard()
      if (!can('sessions:git:write') || !status.writable)
        throw new Error(t('git.readOnly'))
      if (action === 'resolve-with-agent' && !can('sessions:run:write'))
        throw new Error(t('git.conflicts.agentNoPermission'))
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
    onSuccess: async (_answer, { action, tenant, attempt }) => {
      if (!attempt.current()) return
      if (action === 'resolve') {
        kept.forget()
        setOpen(null)
      }
      if (action === 'resolve-with-agent') setAsked(true)
      await Promise.all([
        client.invalidateQueries({
          queryKey: agentOpsKeys.runGit(tenant, boundary.epoch, run.run_ref),
        }),
        client.invalidateQueries({
          queryKey: agentOpsKeys.runChanges(tenant, run.run_ref),
        }),
        client.invalidateQueries({
          queryKey: agentOpsKeys.runWorktreeDiff(tenant, run.run_ref),
        }),
      ])
    },
  })
  // The engine's own refusals, said in the person's language.
  const refusal = (error: Error, action?: RunGitAction) => {
    const code = error instanceof ApiError ? error.code : undefined
    if (code === 'runs_programs') return t('git.conflicts.runsPrograms')
    if (code === 'no_conflict')
      return action === 'resolve-with-agent'
        ? t('git.conflicts.noConflicts')
        : t('git.conflicts.noConflict')
    if (code === 'nothing_paused') return t('git.conflicts.nothingPaused')
    return error.message
  }
  const write = (action: RunGitAction, body: RunGitRequest) =>
    mutation.mutate({
      action,
      body,
      tenant: activeTenant,
      attempt: captureOwner().begin(),
    })
  const writable = can('sessions:git:write') && status.writable
  const files = status.files.filter(unmergedFile)
  const kind = status.operation.kind
  const words =
    kind === 'rebase'
      ? {
          paused: t('git.conflicts.pausedRebase'),
          continue: t('git.conflicts.continueRebase'),
          abort: t('git.conflicts.abortRebase'),
          confirm: t('git.conflicts.abortRebaseTitle'),
        }
      : kind === 'cherry-pick'
        ? {
            paused: t('git.conflicts.pausedCherryPick'),
            continue: t('git.conflicts.continueCherryPick'),
            abort: t('git.conflicts.abortCherryPick'),
            confirm: t('git.conflicts.abortCherryPickTitle'),
          }
        : {
            paused: t('git.conflicts.pausedMerge'),
            continue: t('git.conflicts.continueMerge'),
            abort: t('git.conflicts.abortMerge'),
            confirm: t('git.conflicts.abortMergeTitle'),
          }
  const blocked = !writable || mutation.isPending || files.length > 0
  // The agent is asked through a turn of the session: it must be running.
  const agentWhy = !can('sessions:run:write')
    ? t('git.conflicts.agentNoPermission')
    : !isLiveRun(run)
      ? t('git.conflicts.agentNotLive')
      : null
  const agentBlocked = agentWhy !== null || !writable || mutation.isPending
  return (
    <section
      aria-labelledby={`${id}-title`}
      className="flex min-w-0 flex-col gap-2 rounded-md border border-border p-2"
    >
      <h4 id={`${id}-title`} className="text-caption font-medium">
        {words.paused}
      </h4>
      {files.length ? (
        <BoxedList
          role="list"
          aria-label={t('git.conflicts.list')}
          className="max-h-60 overflow-y-auto"
        >
          {files.map((file) => (
            <BoxedListRow key={file.path} role="listitem">
              <PathText value={file.path} copy={false} className="flex-1" />
              <Button
                variant="secondary"
                size="sm"
                aria-label={t('git.conflicts.resolveFile', {
                  path: file.path,
                })}
                onClick={() => setOpen(file.path)}
              >
                {t('git.conflicts.resolve')}
              </Button>
            </BoxedListRow>
          ))}
        </BoxedList>
      ) : (
        <p className="text-caption text-muted-foreground">
          {t('git.conflicts.allResolved')}
        </p>
      )}
      {files.length ? (
        <div className="flex min-w-0 flex-col gap-1">
          <Button
            size="sm"
            variant="secondary"
            className="self-start"
            aria-disabled={agentBlocked}
            aria-describedby={agentWhy ? `${id}-agent` : undefined}
            onClick={() => {
              if (!agentBlocked) write('resolve-with-agent', {})
            }}
          >
            {t('git.conflicts.agent')}
          </Button>
          {agentWhy ? (
            <p
              id={`${id}-agent`}
              className="text-caption text-muted-foreground"
            >
              {agentWhy}
            </p>
          ) : null}
          {asked ? (
            <p role="status" className="text-caption text-muted-foreground">
              {t('git.conflicts.agentSent')}
            </p>
          ) : null}
        </div>
      ) : null}
      {mutation.isError ? (
        <p role="alert" className="text-caption text-danger">
          {refusal(mutation.error, mutation.variables?.action)}
        </p>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <Button
          size="sm"
          aria-disabled={blocked}
          aria-describedby={files.length ? `${id}-first` : undefined}
          onClick={() => {
            if (!blocked) write('continue', {})
          }}
        >
          {words.continue}
        </Button>
        <Button
          size="sm"
          variant="ghost"
          disabled={!writable || mutation.isPending}
          onClick={() => setConfirming(true)}
        >
          {words.abort}
        </Button>
      </div>
      {files.length ? (
        <p id={`${id}-first`} className="text-caption text-muted-foreground">
          {t('git.conflicts.resolveFirst')}
        </p>
      ) : null}
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={words.confirm}
        description={t('git.conflicts.abortLoses')}
        confirmLabel={t('git.conflicts.abortYes')}
        cancelLabel={t('git.conflicts.abortNo')}
        tone="danger"
        pending={mutation.isPending}
        onConfirm={() => {
          setConfirming(false)
          write('abort', {})
        }}
      />
      {open !== null ? (
        <ConflictDialog
          run={run}
          path={open}
          writable={writable && !mutation.isPending}
          error={
            mutation.isError && mutation.variables?.action === 'resolve'
              ? refusal(mutation.error)
              : null
          }
          onResolve={(body) => write('resolve', { path: open, ...body })}
          onClose={() => setOpen(null)}
        />
      ) : null}
    </section>
  )
}

/** One file in conflict: its three sides, a choice per conflict, the result to edit,
 * and a side to take whole. A file the folder holds resolved is first shown as a diff
 * against ours or theirs. */
function ConflictDialog({
  run,
  path,
  writable,
  error,
  onResolve,
  onClose,
}: {
  run: RunDTO
  path: string
  writable: boolean
  error: string | null
  onResolve: (body: Pick<RunGitRequest, 'side' | 'content'>) => void
  onClose: () => void
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const id = useId()
  const read = useQuery({
    queryKey: [
      ...agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref),
      'hunks',
      path,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.gitHunks(run.run_ref, path, { signal }),
    retry: false,
  })
  const conflict = read.data?.conflict
  const regions = useMemo(
    () => parseConflicts(conflict?.working ?? ''),
    [conflict?.working],
  )
  const [choices, setChoices] = useState<Record<number, ConflictChoice>>({})
  const [edited, setEdited] = useState<string | null>(null)
  const kept = useKeptForm(`conflict:${run.run_ref}:${path}`)
  const [against, setAgainst] = useState<'ours' | 'theirs'>('ours')
  const sideLabel = {
    ours: t('git.conflicts.ours'),
    theirs: t('git.conflicts.theirs'),
  }
  // The folder's text with no conflict left (the session's tool, or a person, resolved
  // it there): reviewed as a diff before it is marked resolved.
  const settled =
    conflict?.text && conflict.working != null && !MARKER.test(conflict.working)
      ? conflict.working
      : null
  const result = edited ?? conflict?.working ?? ''
  const markers = MARKER.test(result)
  const { typed, offer } = useKeptOffer(kept.field('result'), result, setEdited)
  const choose = (n: number, choice: ConflictChoice) => {
    const next = { ...choices, [n]: choice }
    setChoices(next)
    setEdited(composeResolution(regions, next))
  }
  const sides = [
    ['base', t('git.conflicts.base'), conflict?.base],
    ['ours', t('git.conflicts.ours'), conflict?.ours],
    ['theirs', t('git.conflicts.theirs'), conflict?.theirs],
  ] as const
  const conflicts = regions.filter((r): r is Conflict => r.kind === 'conflict')
  const options = (region: Conflict): [ConflictChoice, string][] => [
    ['ours', t('git.conflicts.chooseOurs')],
    ['theirs', t('git.conflicts.chooseTheirs')],
    ['both', t('git.conflicts.chooseBoth')],
    ...(region.base !== undefined
      ? [['base', t('git.conflicts.chooseBase')] as [ConflictChoice, string]]
      : []),
  ]
  const blocked = !writable || markers
  return (
    <DiffDialog title={path} onClose={onClose}>
      <div className="flex min-h-0 min-w-0 flex-col gap-3 overflow-y-auto">
        {read.isPending ? (
          <p role="status" className="text-caption text-muted-foreground">
            {t('git.conflicts.loading')}
          </p>
        ) : read.isError ? (
          <p role="alert" className="text-caption text-danger">
            {read.error.message}
          </p>
        ) : null}
        {error ? (
          <p role="alert" className="text-caption text-danger">
            {error}
          </p>
        ) : null}
        {conflict && !conflict.text ? (
          <p className="text-caption text-muted-foreground">
            {t('git.conflicts.notText')}
          </p>
        ) : null}
        {conflict?.text ? (
          <>
            <div className="grid min-w-0 gap-2 md:grid-cols-3">
              {sides.map(([key, label, text]) => (
                <section
                  key={key}
                  aria-labelledby={`${id}-${key}`}
                  className="flex min-w-0 flex-col gap-1"
                >
                  <h5 id={`${id}-${key}`} className="text-caption font-medium">
                    {label}
                  </h5>
                  {text == null ? (
                    <p className="text-caption text-muted-foreground">
                      {t('git.conflicts.sideAbsent')}
                    </p>
                  ) : (
                    <pre className="max-h-48 overflow-auto rounded-md border border-border bg-muted p-2 font-mono text-caption">
                      {text}
                    </pre>
                  )}
                </section>
              ))}
            </div>
            {settled !== null ? (
              <section
                aria-labelledby={`${id}-review`}
                className="flex min-w-0 flex-col gap-1"
              >
                <h5 id={`${id}-review`} className="text-caption font-medium">
                  {t('git.conflicts.review')}
                </h5>
                <fieldset className="flex flex-wrap gap-x-4 gap-y-1">
                  <legend className="text-caption">
                    {t('git.conflicts.compareWith')}
                  </legend>
                  {(['ours', 'theirs'] as const).map((side) => (
                    <label
                      key={side}
                      className="flex items-center gap-1.5 text-caption"
                    >
                      <input
                        type="radio"
                        name={`${id}-against`}
                        checked={against === side}
                        onChange={() => setAgainst(side)}
                      />
                      {sideLabel[side]}
                    </label>
                  ))}
                </fieldset>
                <CodeDiff
                  key={against}
                  original={conflict?.[against] ?? ''}
                  modified={settled}
                  language="text"
                  originalLabel={sideLabel[against]}
                  modifiedLabel={t('git.conflicts.inFolder')}
                  height="40vh"
                />
              </section>
            ) : null}
            {conflicts.map((region, n) => (
              <fieldset
                key={n}
                className="flex min-w-0 flex-col gap-1 rounded-md border border-border p-2"
              >
                <legend className="px-1 text-caption font-medium">
                  {t('git.conflicts.region', { n: n + 1 })}
                </legend>
                <div className="flex flex-wrap gap-x-4 gap-y-1">
                  {options(region).map(([choice, label]) => (
                    <label
                      key={choice}
                      className="flex items-center gap-1.5 text-caption"
                    >
                      <input
                        type="radio"
                        name={`${id}-region-${n}`}
                        checked={choices[n] === choice}
                        onChange={() => choose(n, choice)}
                      />
                      {label}
                    </label>
                  ))}
                </div>
              </fieldset>
            ))}
            <div className="flex min-w-0 flex-col gap-1">
              <h5 className="text-caption font-medium">
                {t('git.conflicts.result')}
              </h5>
              {offer}
              <CodeEditor
                value={result}
                language="text"
                ariaLabel={t('git.conflicts.result')}
                describedById={`${id}-markers`}
                onChange={(text) => {
                  typed(text)
                  setEdited(text)
                }}
              />
              <p
                id={`${id}-markers`}
                className="text-caption text-muted-foreground"
              >
                {markers ? t('git.conflicts.markersLeft') : null}
              </p>
            </div>
            <Button
              size="sm"
              className="self-start"
              aria-disabled={blocked}
              onClick={() => {
                if (!blocked) onResolve({ content: result })
              }}
            >
              {t('git.conflicts.markResolved')}
            </Button>
          </>
        ) : null}
        {conflict ? (
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant="secondary"
              disabled={!writable}
              onClick={() => onResolve({ side: 'ours' })}
            >
              {t('git.conflicts.takeOurs')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={!writable}
              onClick={() => onResolve({ side: 'theirs' })}
            >
              {t('git.conflicts.takeTheirs')}
            </Button>
          </div>
        ) : null}
      </div>
    </DiffDialog>
  )
}
