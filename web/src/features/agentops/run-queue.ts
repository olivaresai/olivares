// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE MESSAGES A PERSON LINES UP WHILE THE TOOL WORKS.
//
// The queue is the engine's: saved per session on the server, so it survives a reload and
// shows on every device. This file reads it, writes it, and answers the one question the
// composer asks on Enter: queue behind the running turn, or send now. It adds no state of
// its own and no steer of its own; the engine says whether the session's tool takes a
// message into a running turn (`can_steer`).
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from '@/components/ui/toaster'
import { copyText } from '@/components/ui/use-copy'
import { useAuth } from '@/lib/auth/context'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { launchFailureMessage } from '@/lib/api/sessions/launch-readiness'
import { launchedByAnother } from './run-state-word'
import type {
  QueuedMessageDTO,
  RunDTO,
  RunQueueDTO,
} from '@/lib/api/sessions/types'

/** How often a visible queue is read again: it empties by itself when the turn ends. */
const QUEUE_REFRESH_MS = 2000

/** How Enter treats a message: lined up behind the running turn, or sent now. */
export type SendMode = 'queue' | 'send'

/**
 * Queue while a turn runs or while others already wait (a message sent past them would
 * overtake them); send otherwise. `steer` is the person's other choice (Ctrl+Enter):
 * send into the running turn, when the tool takes one. An engine without a queue gives
 * no answer here, and the message is sent as it always was.
 */
export function sendMode(
  queue: RunQueueDTO | undefined,
  steer: boolean,
): SendMode {
  if (!queue) return 'send'
  if (queue.items.length === 0 && queue.hold !== 'turn') return 'send'
  return steer && queue.can_steer ? 'send' : 'queue'
}

/** The session's queue; read while the session can take a message, and again every
 * couple of seconds while something waits in it or a turn runs (the field says what
 * Enter does from this answer). The queue holds what its person typed: a session another
 * person launched keeps it theirs (the engine answers 404, readsContent), so it is not read. */
export function useRunQueue(
  run: Pick<RunDTO, 'run_ref' | 'state'> & Partial<Pick<RunDTO, 'acts_for'>>,
  enabled: boolean,
) {
  const { activeTenant, principal } = useAuth()
  return useQuery({
    queryKey: agentOpsKeys.runQueue(activeTenant, run.run_ref),
    queryFn: ({ signal }) => agentOpsApi.queue(run.run_ref, { signal }),
    enabled:
      enabled && !!activeTenant && !launchedByAnother(run, principal?.user_id),
    refetchInterval: (query) =>
      query.state.data?.items.length || run.state === 'running'
        ? QUEUE_REFRESH_MS
        : false,
    retry: false,
  })
}

/** The tenant a queue write was asked in, carried in its variables so a write
 * paused offline and resumed after a tenant switch still lands there. */
type FromTenant = { tenant: string | null }

/** The writes on one session's queue; each leaves the cache as the engine
 * answers, under the tenant the write was asked in. */
export function useQueueActions(run: Pick<RunDTO, 'run_ref'>) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const key = (tenant: string | null) =>
    agentOpsKeys.runQueue(tenant, run.run_ref)
  const refresh = (_: unknown, { tenant }: FromTenant) =>
    qc.invalidateQueries({ queryKey: key(tenant) })
  const keep = (state: RunQueueDTO, { tenant }: FromTenant) =>
    qc.setQueryData(key(tenant), state)
  const onError = (error: unknown, vars: FromTenant) => {
    toast.error(launchFailureMessage(error, t('nav:launcher.queue.failed')))
    void refresh(undefined, vars)
  }
  return {
    edit: useMutation({
      mutationFn: (
        p: { id: string; text: string; attachments?: string[] } & FromTenant,
      ) =>
        agentOpsApi.queueEdit(
          run.run_ref,
          p.id,
          p.text,
          p.attachments !== undefined
            ? { tenant: p.tenant, attachments: p.attachments }
            : { tenant: p.tenant },
        ),
      onSuccess: refresh,
      onError,
    }),
    order: useMutation({
      mutationFn: (p: { ids: string[] } & FromTenant) =>
        agentOpsApi.queueOrder(run.run_ref, p.ids, { tenant: p.tenant }),
      onSuccess: keep,
      onError,
    }),
    remove: useMutation({
      mutationFn: (p: { id: string } & FromTenant) =>
        agentOpsApi.queueRemove(run.run_ref, p.id, { tenant: p.tenant }),
      onSuccess: keep,
      onError,
    }),
    send: useMutation({
      mutationFn: (p: { id: string; interrupt?: boolean } & FromTenant) =>
        agentOpsApi.queueSteer(
          run.run_ref,
          p.id,
          p.interrupt
            ? { tenant: p.tenant, interrupt: true }
            : { tenant: p.tenant },
        ),
      onSuccess: refresh,
      onError,
    }),
  }
}

/** Queue a message after the others. `onQueued` runs once the engine has it, which is
 * when the composer lets go of the text and any queued attachments. */
export function useQueueTurn(
  run: Pick<RunDTO, 'run_ref'>,
  onQueued: (text: string, attachments?: string[]) => void,
) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  return useMutation({
    // `tenant` is the one the message was typed in (see FromTenant).
    mutationFn: ({
      text,
      attachments,
      tenant,
    }: { text: string; attachments?: string[] } & FromTenant) =>
      agentOpsApi.queueAdd(
        run.run_ref,
        text,
        attachments?.length ? { tenant, attachments } : { tenant },
      ),
    onSuccess: (_item, { text, attachments, tenant }) => {
      onQueued(text, attachments)
      void qc.invalidateQueries({
        queryKey: agentOpsKeys.runQueue(tenant, run.run_ref),
      })
    },
    onError: (error: unknown) =>
      toast.error(launchFailureMessage(error, t('nav:launcher.queue.failed'))),
  })
}

/**
 * Say what a release threw away. Releasing a session drops its queue; the messages are
 * shown here, and one action copies them, so nothing the person typed goes unseen.
 */
export function useDiscardedQueueNotice() {
  const { t } = useTranslation()
  return (items: QueuedMessageDTO[] | undefined) => {
    if (!items?.length) return
    const text = items.map((item) => item.text).join('\n\n')
    toast.warning(t('nav:launcher.queue.discarded'), {
      description: text,
      duration: Infinity,
      action: {
        label: t('nav:launcher.queue.copy'),
        onClick: () => void copyText(text),
      },
    })
  }
}
