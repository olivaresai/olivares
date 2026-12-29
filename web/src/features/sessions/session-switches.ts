// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHERE A SESSION CHANGED ITS EFFORT OR ITS ACCOUNT, as a line of its conversation. A change
// of model is told by the tool's own next record (`conversation-frames.ts`); no tool records
// its effort or its account, so these come from the session's ledger.
import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { profileLabel, type RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { formatShortDateTime } from '@/lib/format'
import type { ConversationItem } from './conversation-frames'
import '@/features/agentops/i18n'

/** The ledger's words for a change that was made (runtime_switch.go switchDetail). One whose
 * outcome the engine does not know is written otherwise, and is no line. */
const SWITCHED =
  /^switched \([a-z_]+\): profile (\S*)->(\S*), model .*, effort (\S*)->(\S*)$/

const LEDGER_PAGE = { limit: 200 }

/** The lines of the changes, each with when it was made; empty while the ledger is unread,
 * refused, or another person's. */
export function useSwitchLines(
  run: RunDTO,
  enabled: boolean,
): readonly ConversationItem[] {
  const { t } = useTranslation(['sessions', 'agentops'])
  const { activeTenant, can, principal } = useAuth()
  const boundary = useAuthBoundary()
  const ledger = useQuery({
    queryKey: agentOpsKeys.runEvents(activeTenant, run.run_ref, LEDGER_PAGE),
    queryFn: () => agentOpsApi.runEvents(run.run_ref, LEDGER_PAGE),
    enabled: enabled && !launchedByAnother(run, principal?.user_id),
    retry: false,
  }).data
  const changes = useMemo(
    () =>
      (ledger?.items ?? []).flatMap((event) => {
        const said =
          event.event === 'switched' ? SWITCHED.exec(event.detail ?? '') : null
        if (!said) return []
        const [, fromAccount, toAccount, fromEffort, toEffort] = said
        return [{ event, fromAccount, toAccount, fromEffort, toEffort }]
      }),
    [ledger],
  )
  const moved = changes.some((c) => c.fromAccount !== c.toAccount)
  const accounts = useQuery({
    queryKey: agentOpsKeys.profiles(activeTenant, boundary.epoch, {
      limit: 200,
    }),
    queryFn: ({ signal }) =>
      agentOpsApi.listProfiles({ limit: 200 }, { signal }),
    enabled: moved && can('sessions:profile:read'),
  }).data
  return useMemo(() => {
    const account = (ref = '') => {
      const known = accounts?.items.find((p) => p.profile_ref === ref)
      return known && profileLabel(known)
    }
    const effort = (value = '') =>
      value
        ? t(`agentops:effort.${value}`, { defaultValue: value })
        : t('agentops:create.effortDefault')
    return changes.flatMap(({ event, ...c }): ConversationItem[] => {
      const words: string[] = []
      if (c.fromAccount !== c.toAccount) {
        const from = account(c.fromAccount)
        const to = account(c.toAccount)
        words.push(
          from && to
            ? t('conversation.accountChanged', { from, to })
            : t('conversation.accountChangedUnnamed'),
        )
      }
      if (c.fromEffort !== c.toEffort)
        words.push(
          t('conversation.effortChanged', {
            from: effort(c.fromEffort),
            to: effort(c.toEffort),
          }),
        )
      if (words.length === 0) return []
      return [
        {
          kind: 'system',
          id: `switched-${event.seq}`,
          systemKind: 'switched',
          summary: [formatShortDateTime(event.at), ...words].join(' · '),
          at: event.at,
          raw: [],
        },
      ]
    })
  }, [changes, accounts, t])
}

/** The conversation with each change where it happened: before the first thing said after
 * it, and at the end when nothing was. */
export function withSwitchLines(
  items: ConversationItem[],
  lines: readonly ConversationItem[],
): ConversationItem[] {
  // A stored conversation may carry no times: where a change goes in it is unknown.
  if (lines.length === 0 || !items.some((item) => item.at)) return items
  const out = [...items]
  for (const line of lines) {
    const made = Date.parse(line.at ?? '')
    const next = out.findIndex(
      (item) => item.at !== undefined && Date.parse(item.at) > made,
    )
    // What is on screen starts after the change: an earlier page, still unread, holds it.
    if (next === 0) continue
    out.splice(next < 0 ? out.length : next, 0, line)
  }
  return out
}
