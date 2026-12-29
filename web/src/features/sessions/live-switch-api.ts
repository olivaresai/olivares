// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// CHANGING THE MODEL, THE EFFORT OR THE ACCOUNT OF A SESSION THAT ALREADY RUNS: the one call
// that asks the engine what a change would do (`dry_run`) and the same one that does it. The
// engine decides how: in the running tool, by starting the tool again on the same
// conversation, or in a new session that goes on from a summary.
import {
  http,
  type RequestOptions,
  type TenantRequestOptions,
} from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
import type { ProfileModelDTO, RunDTO } from '@/lib/api/sessions/types'

/** `refusal_reason` is why the engine would not do it, in its own words; `refusal_code` names
 * the reason. */
type SwitchAnswer =
  paths['/v1/m/sessions/runs/{ref}/switch']['post']['responses'][200]['content']['application/json']

/** Asks what the change does (`dry_run`) or makes it. It carries only what changes: what is
 * left out stays as the session has it. */
export const switchRun = (
  runRef: string,
  body: {
    provider_profile_ref?: string
    model?: string
    effort?: string
    /** The summary a new session starts from, as the person read it. */
    summary?: string
    work_lease_fence?: number
    dry_run?: boolean
  },
  request: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
) =>
  http.post<SwitchAnswer>(
    `/v1/m/sessions/runs/${encodeURIComponent(runRef)}/switch`,
    body,
    request,
  )

/**
 * What a choice in the model's panel changes of the session, or null when the engine cannot
 * be asked for it: nothing changes, the run is not at rest or at work, or the choice is "the
 * tool's default", which a running session cannot be told and no list names.
 */
export function switchChoice(
  run: RunDTO,
  choice: { profile?: string; model: string; effort: string },
  known: {
    /** The model the session has, by its own record or its tool's. */
    model: string
    /** What the chosen account's catalog starts on with this choice. */
    start: ProfileModelDTO | undefined
    defaultEffort: string | undefined
  },
): Pick<
  Parameters<typeof switchRun>[1],
  'provider_profile_ref' | 'model' | 'effort'
> | null {
  if (
    !run.provider_profile_ref ||
    !['running', 'idle', 'stopped', 'failed'].includes(run.state)
  )
    return null
  if (choice.profile && choice.profile !== run.provider_profile_ref)
    return {
      provider_profile_ref: choice.profile,
      ...(choice.model ? { model: choice.model } : {}),
      ...(choice.effort ? { effort: choice.effort } : {}),
    }
  const model =
    choice.model || known.start?.launch_model || known.start?.id || ''
  const effort =
    choice.effort || (run.effort ? (known.defaultEffort ?? '') : '')
  // The catalog lists a model by its short name; the session records the id it launched on.
  const sameModel =
    choice.model === known.model ||
    model === known.model ||
    (!!known.model && known.start?.launch_model === known.model)
  const changed = {
    ...(sameModel ? {} : { model }),
    ...(effort && effort !== (run.effort ?? '') ? { effort } : {}),
  }
  // A default no list names cannot be asked for, and neither can a change that is none.
  return (!sameModel && !model) || Object.keys(changed).length === 0
    ? null
    : changed
}
