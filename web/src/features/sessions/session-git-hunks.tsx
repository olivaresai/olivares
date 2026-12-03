// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE FILE'S CHANGES, ONE AT A TIME: the staged and unstaged hunks of a
// file of the session's folder, each with Stage or Unstage. The engine lists them and
// applies the one named (modules/sessions/run_git.go); the console never sends a patch.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Minus, Plus } from 'lucide-react'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { RunDTO } from '@/lib/api/sessions/types'
import { currentControlFence } from '@/features/agentops/work-fence'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { useStepUpOwner, type StepUpAttempt } from '@/stores/step-up'
import './i18n'

export type HunkSide = 'staged' | 'unstaged'

/** The engine's 409 for a hunk that is not in the file's diff any more. */
const hunkChanged = (error: unknown) =>
  error instanceof ApiError && error.code === 'hunk_changed'

/** The hunks of one file, on the sides asked for, each with its action. A file without
 * hunks (new, deleted, binary or untracked) is said to be staged whole. */
export function GitHunks({
  run,
  path,
  sides,
  id,
}: {
  run: RunDTO
  path: string
  sides: HunkSide[]
  id?: string
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const client = useQueryClient()
  const captureOwner = useStepUpOwner()
  const headingId = useId()
  const gitKey = agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref)
  const hunks = useQuery({
    // The key names its tenant itself (tenant-scoped-keys.test.ts), not through a spread base.
    queryKey: [
      ...agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref),
      'hunks',
      path,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.gitHunks(run.run_ref, path, { signal }),
    retry: false,
  })
  const mutation = useMutation({
    mutationKey: [...gitKey, 'hunk'],
    // The tenant travels with the request it was chosen in, never from this render.
    mutationFn: async ({
      side,
      hunk,
      tenant,
      attempt,
    }: {
      side: HunkSide
      hunk: string
      tenant: string | null
      attempt: StepUpAttempt
    }) => {
      attempt.dispatchGuard()
      if (!can('sessions:git:write') || hunks.data?.writable !== true)
        throw new Error(t('git.readOnly'))
      const request = {
        tenant,
        signal: attempt.signal,
        dispatchGuard: attempt.dispatchGuard,
        sessionEffects: attempt.sessionEffects,
      }
      const fence = await currentControlFence(run, request)
      attempt.dispatchGuard()
      const body = { hunk: { path, id: hunk } }
      return agentOpsApi.gitAction(
        run.run_ref,
        side === 'unstaged' ? 'stage' : 'unstage',
        fence === undefined ? body : { ...body, work_lease_fence: fence },
        request,
      )
    },
    // A staged hunk changes the file's status and its changes; a stale one is read again.
    onSettled: async (_answer, error, { tenant, attempt }) => {
      if (!attempt.current() || (error && !hunkChanged(error))) return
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
  const writable = can('sessions:git:write') && hunks.data?.writable === true
  if (hunks.isPending)
    return (
      <p id={id} role="status" className="text-caption text-muted-foreground">
        {t('git.hunksLoading')}
      </p>
    )
  if (hunks.isError)
    return (
      <p id={id} role="alert" className="text-caption text-danger">
        {hunks.error.message}
      </p>
    )
  const lists = sides.map(
    (side) => [side, hunks.data.hunks?.[side] ?? []] as const,
  )
  if (lists.every(([, list]) => !list.length))
    return (
      <p id={id} className="text-caption text-muted-foreground">
        {t('git.wholeFile')}
      </p>
    )
  return (
    <div
      id={id}
      role="group"
      aria-label={t('git.hunks', { path })}
      className="flex min-w-0 flex-col gap-2"
    >
      {mutation.isError ? (
        <p role="alert" className="text-caption text-danger">
          {hunkChanged(mutation.error)
            ? t('git.hunkChanged')
            : mutation.error.message}
        </p>
      ) : null}
      {lists.map(([side, list]) =>
        list.length ? (
          <section
            key={side}
            aria-labelledby={`${headingId}-${side}`}
            className="flex min-w-0 flex-col gap-1"
          >
            <h5
              id={`${headingId}-${side}`}
              className="text-caption font-medium"
            >
              {side === 'staged' ? t('git.staged') : t('git.unstaged')}
            </h5>
            <ol className="flex min-w-0 flex-col gap-1">
              {list.map((hunk, index) => (
                <li
                  key={hunk.id}
                  className="min-w-0 rounded-md border border-border"
                >
                  <div className="flex flex-wrap items-center justify-between gap-x-2 px-2 py-1">
                    <code className="min-w-0 truncate font-mono text-caption text-muted-foreground">
                      {hunk.header}
                    </code>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={!writable || mutation.isPending}
                      aria-label={
                        side === 'unstaged'
                          ? t('git.stageHunk', { n: index + 1, path })
                          : t('git.unstageHunk', { n: index + 1, path })
                      }
                      onClick={() =>
                        mutation.mutate({
                          side,
                          hunk: hunk.id,
                          tenant: activeTenant,
                          attempt: captureOwner().begin(),
                        })
                      }
                    >
                      {side === 'unstaged' ? (
                        <Plus aria-hidden="true" />
                      ) : (
                        <Minus aria-hidden="true" />
                      )}
                      {side === 'unstaged'
                        ? t('git.stageHunkShort')
                        : t('git.unstageHunkShort')}
                    </Button>
                  </div>
                  <pre className="max-h-60 overflow-auto border-t border-border bg-muted p-2 font-mono text-caption">
                    {hunk.lines.map((line, n) => (
                      <span
                        key={n}
                        className={
                          line.startsWith('+')
                            ? 'block text-success'
                            : line.startsWith('-')
                              ? 'block text-danger'
                              : 'block'
                        }
                      >
                        {line}
                      </span>
                    ))}
                  </pre>
                </li>
              ))}
            </ol>
          </section>
        ) : null,
      )}
      {hunks.data.hunks?.truncated ? (
        <p className="text-caption text-muted-foreground">
          {t('git.hunksTruncated')}
        </p>
      ) : null}
    </div>
  )
}
