// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PULL REQUESTS THE SESSIONS OPENED, for the tag on a Finished today row. It reads
// what the Git panel reads: each publication target's intents, which name the run they came
// from (`session_run`) and the page of the pull request on its host once the host was
// asked. A read the person may not make, or a module that is off, is not made, and a
// session with no such intent carries no tag. Reading starts nothing.
import { useQueries, useQuery } from '@tanstack/react-query'
import { gitpublishApi, gitpublishKeys } from '@/features/gitpublish/api'
import { safePullRequestUrl, sourceSession } from '@/features/gitpublish/model'
import { useAuth } from '@/lib/auth/context'
import { useModuleOn } from '@/stores/modules'

export interface SessionPull {
  number?: number
  url: string
}

/** The targets whose intents are read: the first few, as the Git panel serves one. */
const TARGETS_READ = 5

export function useSessionPulls(
  wanted: boolean,
): ReadonlyMap<string, SessionPull> {
  const { activeTenant, can } = useAuth()
  const moduleOn = useModuleOn('gitpublish')
  const readable = wanted && moduleOn && can('gitpublish:target:read')
  const targets = useQuery({
    queryKey: gitpublishKeys.targets(activeTenant),
    queryFn: () => gitpublishApi.targets(),
    enabled: readable,
  })
  const ids = (targets.data?.items ?? [])
    .slice(0, TARGETS_READ)
    .map((t) => t.id)
  const intents = useQueries({
    queries: ids.map((id) => ({
      queryKey: gitpublishKeys.intents(activeTenant, id),
      queryFn: () => gitpublishApi.intents(id),
      enabled: readable,
    })),
  })
  const pulls = new Map<string, SessionPull>()
  for (const query of intents)
    for (const intent of query.data?.items ?? []) {
      const run = sourceSession(intent)
      const url = safePullRequestUrl(intent.observed?.url)
      const answer = intent.answer ?? intent.state
      if (
        !run ||
        !url ||
        intent.effect !== 'pull_request' ||
        (answer !== 'applied' && answer !== 'adopted') ||
        pulls.has(run)
      )
        continue
      pulls.set(run, { number: intent.observed?.number, url })
    }
  return pulls
}
