// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Governed Git publication (modules/gitpublish, CONTRACT-J10-S3). The shapes mirror the
// module's DTOs in routes.go field for field. Three records of one intent are kept apart on
// the wire and here: what was REQUESTED, what the host was last OBSERVED to hold, and
// whether the host ACKNOWLEDGED our request. None of them implies the others.
import type { ApprovalDTO } from '@/features/governance/types'
import type { paths } from '@/lib/api/openapi.gen'

/** GET /targets, GET /targets/{id}. The binding ids are present only for a caller who
 * holds target administration on the target; the list never carries them. */
export interface PublicationTarget {
  id: string
  workspace_id: string
  /** Read-only host kind resolved from the approved credential binding. Absent when
   * the binding cannot be resolved, or an older engine supplies no host metadata. */
  host?: 'github' | 'gitlab' | 'gitea' | 'forgejo' | 'git'
  credential_binding_id?: string
  repository_binding_id?: string
  /** Read-only name of the approved repository: owner/name on a forge, or the path of a
   * plain Git remote. Absent when the binding is no longer approved, or an older engine
   * does not name it. */
  repository?: string
  push_prefix: string
  merge_bases: string[]
  version: number
  /** The workspace_ref of the registered folder whose own remote this target is: its
   * registrar sets the remote on the folder, and no administrator writes the target. */
  folder_ref?: string
}

/** GET /bindings?workspace_id=: a credential binding approved for the workspace (a roster
 * row an administrator approved, by its name and host kind), with the repository bindings
 * a target may pair with it. The ids are what a target create takes; no secret, endpoint or
 * path is ever on the wire. */
export type ApprovedBindingsResponse =
  paths['/v1/m/gitpublish/bindings']['get']['responses'][200]['content']['application/json']
export type ApprovedBinding = ApprovedBindingsResponse['items'][number]

/** One open pull request of a target's repository, as GET /targets/{id}/pull-requests
 * reads it from the host now, whoever opened it. `url` is its page on the host, built by
 * the engine from the approved binding. */
export interface HostPullRequest {
  number: number
  title: string
  state: 'open' | 'draft'
  url?: string
  head_ref: string
  base_ref: string
  /** When the host last updated it; absent when the host does not say. */
  updated_at?: string
}

/** GET /targets/{id}/pull-requests: newest update first; has_more says the host has more
 * open pull requests than the engine read. A host failure is a refusal, never an empty
 * list. */
export interface HostPullRequestList {
  items: HostPullRequest[]
  has_more: boolean
}

/** POST /targets. The engine decodes strictly: any other field is field_not_accepted. */
export interface CreateTargetInput {
  workspace_id: string
  credential_binding_id: string
  repository_binding_id: string
  push_prefix: string
  merge_bases: string[]
}

/** PUT /targets/{id}. workspace_id is refused; an empty binding id keeps the current one. */
export interface UpdateTargetInput {
  expected_version: number
  credential_binding_id: string
  repository_binding_id: string
  push_prefix: string
  merge_bases: string[]
}

export type PublicationEffect = 'push' | 'pull_request' | 'merge'

/** Every effect an intent can record. The console launches only PublicationEffect; an
 * issue comment is written by API callers and shows here as an intent to follow up. */
export type IntentEffect = PublicationEffect | 'issue_comment'

/** Intent states (§3.14). `dispatching` is also the ANSWER a replay gets when it does not
 * own the dispatch. */
export type IntentState =
  | 'dispatching'
  | 'applied'
  | 'adopted'
  | 'rejected'
  | 'not_dispatched'
  | 'uncertain'
  | 'abandoned'

/** Whether OUR request caused the effect, or an existing matching effect was adopted. */
export type ReceiptKind = 'caused' | 'existing_effect' | 'none'

export interface IntentRequested {
  ref?: string
  expected_old?: string
  commit?: string
  tree?: string
  head_ref?: string
  base?: string
  number?: number
  expected_head?: string
  method?: string
  title?: string
}

export interface IntentObserved {
  present: boolean
  sha?: string
  head_sha?: string
  number?: number
  merged: boolean
  merge_commit_sha?: string
  merge_tree?: string
  /** A pull request's page on the host, when the repository's address is known. */
  url?: string
  source?: string
  at?: string
}

export interface IntentAcknowledged {
  acknowledged: boolean
  status?: number
  request_id?: string
  at?: string
}

/** One publication effect and its receipt. `answer` is present only when this call's
 * answer differs from the stored state. */
export interface PublicationIntent {
  id: string
  target_id: string
  target_version: number
  effect: IntentEffect
  operation_id: string
  attempt: number
  state: IntentState
  answer?: IntentState
  reason?: string
  receipt: ReceiptKind
  requested: IntentRequested
  observed: IntentObserved
  /** Only for an applied pull request: whether its head matches the requested commit. */
  content_match?: boolean
  acknowledged: IntentAcknowledged
  authorized_by?: string
  dispatch_deadline?: string
  release_failure?: string
  /** The run of the session this publication came from. An engine that does not send it
   * names the session only for an approved proposal, below. */
  session_run?: string
  /** The session's approved request this intent carries out, and that approval. */
  proposal?: { session_run: string; approval_id: string }
}

/** An approval a publication waits on, as the approvals list returns it. `consumed` is the
 * engine's: set once the approval's one use was spent, whether or not anything went out. */
export type HeldApproval = ApprovalDTO & { consumed?: boolean }

/** One appended host read, dispatcher outcome or refusal. */
export interface PublicationObservation {
  attempt: number
  source: string
  result: string
  host_object?: string
  status?: number
  request_id?: string
  at: string
}

export interface PushInput {
  operation_id: string
  ref: string
  expected_old: string
  commit: string
  tree: string
  acknowledge_intent: string
  /** A session run (its UUID, never a path) in the target's workspace whose folder holds
   * `commit`: the engine fetches the commit from it into the managed repository first. */
  session_run?: string
}

export interface PullRequestInput {
  operation_id: string
  head_ref: string
  base: string
  commit: string
  title: string
  body: string
  draft: boolean
  acknowledge_intent: string
}

/** POST /targets/{id}/merges. expected_result_tree and expected_base exist on the wire but
 * are unsupported_requirement, so the console never sends them. */
export interface MergeInput {
  operation_id: string
  number: number
  expected_head: string
  method: 'merge' | 'squash' | 'rebase'
  acknowledge_intent: string
}

/** The module's list envelope: `{ items }`, with no cursor. */
export interface ItemsResponse<T> {
  items: T[]
}

/** One ship: commit the session's folder, push it, open the pull request. */
export interface ShipInput {
  operation_id: string
  session_run: string
  message: string
  title: string
  body: string
  base?: string
  draft: boolean
}

/** How far a ship got: `awaiting_approval` stops before the push, `incomplete` after a push
 * that did not apply or a pull request that was not opened. */
export interface ShipResult {
  state: 'shipped' | 'awaiting_approval' | 'incomplete'
  branch?: string
  commit?: string
  committed: boolean
  approval_id?: string
  /** Where the ship gives what looks like a credential, when it waits because of it; the
   * commit when it is an earlier one, which the push sends too. */
  secret_path?: string
  secret_commit?: string
  push?: PublicationIntent
  pull_request?: PublicationIntent
  pull_request_url?: string
  pull_request_error?: string
}
