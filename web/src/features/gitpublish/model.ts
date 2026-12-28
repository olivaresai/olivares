// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The decisions the Git publication screens make, kept out of the components so they are
// tested once: what an answer MEANS, which follow-up an intent offers, and which authority
// each action is mounted with.
//
// ⛔ THERE IS NO RETRY HERE, ON PURPOSE. An uncertain remote outcome is not permission to send
//    again (docs-site reference/modules/gitpublish.md): the effect may have landed, and a
//    second dispatch can race it. The follow-ups are reconcile, which reads the host and
//    never dispatches (modules/gitpublish/reconcile.go), and abandon, which records that an
//    administrator takes responsibility and proves nothing about the host.
import type { TFunction } from 'i18next'
import { ApiError, NetworkError } from '@/lib/api/errors'
import type {
  IntentEffect,
  IntentState,
  PublicationIntent,
  PublicationTarget,
} from './types'

/** Only hosts with a change API can open pull requests or merge them: GitHub, GitLab,
 * and a Gitea or Forgejo server (a LAN forge). A plain Git remote and unknown host
 * metadata promise neither action; pushing still uses the existing route. */
export function hasChangeAPI(target: PublicationTarget): boolean {
  return (
    target.host === 'github' ||
    target.host === 'gitlab' ||
    target.host === 'gitea' ||
    target.host === 'forgejo'
  )
}

/** How a person knows a target, wherever one is named: by its repository and push prefix
 * when the engine names the repository, so two targets of one prefix are told apart; else
 * by its push prefix, as each row of the publish block shows it. Never by its id. */
export function targetName(
  target: PublicationTarget,
  t: TFunction<'gitpublish'>,
): string {
  return target.repository
    ? t('gitpublish:session.targetName', {
        repository: target.repository,
        prefix: target.push_prefix,
      })
    : target.push_prefix
}

/** The run of the session a publication came from: the intent's own, else, from an engine
 * that names it only there, the approved proposal's. */
export function sourceSession(intent: PublicationIntent): string | undefined {
  return intent.session_run || intent.proposal?.session_run || undefined
}

/** The target a held push or pull request waits on: the engine stores the target's id
 * with the plan its approval is bound to after the last `#plan=`. */
export function approvalTarget(subject: string): string {
  const plan = subject.lastIndexOf('#plan=')
  return plan < 0 ? subject : subject.slice(0, plan)
}

/** The targets a session's run can be published through, and the one its Git panel pushes
 * to: the engine reads the run in a target's workspace, so only those take it, and the panel
 * serves the first. The session's own folder's remote comes first (a target with
 * `folder_ref`, kept by the folder's registrar); another folder's remote never takes it. The
 * publish block reads the same answer, so the two never disagree on which target the panel
 * serves. */
export function sessionTargets(
  items: readonly PublicationTarget[] = [],
  workspace?: string,
  folder?: string,
): { bound: PublicationTarget[]; served?: PublicationTarget } {
  const own = folder ? items.filter((tg) => tg.folder_ref === folder) : []
  const shared = items.filter(
    (tg) => !tg.folder_ref && tg.workspace_id === workspace,
  )
  const bound = [...own, ...shared]
  return { bound, served: bound[0] }
}

/** The closed refusal vocabulary the module answers with (errors.go, targets.go,
 * publish.go, changes.go, reconcile.go, routes.go `decode`). Each code has copy under `refusals.<code>`.
 * `secret_detected` is a 403 of a push or pull request that would send what looks like a
 * credential: its copy never shows what was found, only where it is (secretWayOut). */
export const REFUSAL_CODES = [
  'approval_denied',
  'approval_unavailable',
  'authority_expired',
  'authority_unavailable',
  'base_not_allowed',
  'binding_not_approved',
  'commit_refused',
  'content_mismatch',
  'default_branch_refused',
  'dispatch_deadline_passed',
  'field_not_accepted',
  'folder_target',
  'forbidden',
  'head_mismatch',
  'host_credential_refused',
  'host_rate_limited',
  'host_unavailable',
  'identity_mismatch',
  'intent_settled',
  'invalid_pull_request_url',
  'invalid_request',
  'link_not_allowed',
  'lookup_incomplete',
  'no_branch',
  'no_commit',
  'not_found',
  'not_mergeable',
  'nothing_to_ship',
  'operation_conflict',
  'policy_unavailable',
  'protected_branch_refused',
  'pull_request_not_found',
  'push_prefix_overlaps_base',
  'ref_not_allowed',
  'repository_config_refused',
  'repository_outside_binding',
  'runtime_credential_refused',
  'scoped_grant_required',
  'secret_detected',
  'secret_scan_unavailable',
  'separation_of_duty',
  'session_required',
  'session_source_refused',
  'session_source_unavailable',
  'stale_lease',
  'step_up_required',
  'subject_mismatch',
  'target_changed',
  'target_in_use',
  'unresolved_intent',
  'unknown_effect',
  'unsupported_requirement',
  'version_conflict',
  'workflow_change_refused',
] as const

export type RefusalCode = (typeof REFUSAL_CODES)[number]

/** The causes a commit_refused names (connectors/gitpublish CommitRefused*). Each has copy
 * under `commitRefused.<reason>`; a commit_refused without one (an older engine) keeps the
 * code's own line. */
export const COMMIT_REFUSED_REASONS = [
  'read_only',
  'still_working',
  'no_identity',
  'message',
  'nested_repository',
  'git',
  'session',
] as const

/** The causes whose words are the engine's (Git's own, or the session's): shown beside the copy. */
const COMMIT_REFUSED_IN_ENGINE_WORDS: ReadonlySet<string> = new Set([
  'nested_repository',
  'git',
  'session',
])

function isCommitRefusedReason(
  reason: unknown,
): reason is (typeof COMMIT_REFUSED_REASONS)[number] {
  return (
    typeof reason === 'string' &&
    (COMMIT_REFUSED_REASONS as readonly string[]).includes(reason)
  )
}

export function isKnownRefusal(code: string): code is RefusalCode {
  return (REFUSAL_CODES as readonly string[]).includes(code)
}

/** The `gitpublish` key of the copy for a refusal or reason code; the caller shows the raw
 * code beside it. An unknown code gets the generic line, never a guessed meaning. */
export function refusalKey(code: string): string {
  return isKnownRefusal(code) ? `refusals.${code}` : 'refusals.unknown'
}

/** Where a publication gives what looks like a credential: the file, and the commit when it
 * is an earlier one, which the push sends too. */
export interface FoundSecret {
  path: string
  commit?: string
}

/** How to publish without that credential. In the commit itself, amend it; an earlier commit
 * is rewritten, because the push sends that one too and a later removal leaves it there. */
export function secretWayOut(
  secret: FoundSecret,
  t: TFunction<'gitpublish'>,
): string {
  return secret.commit
    ? t('gitpublish:secret.rewrite', {
        path: secret.path,
        commit: secret.commit.slice(0, 12),
      })
    : t('gitpublish:secret.amend', { path: secret.path })
}

/** What one answer to a publication request, reconcile or abandon means. */
export type PublicationOutcome =
  /** The intent reached a state that needs nothing more from this request. */
  | { kind: 'settled'; intent: PublicationIntent }
  /** Dispatched, and the host's result is not known. Reconcile, never resend. */
  | { kind: 'uncertain'; intent: PublicationIntent }
  /** The host refused the effect; the 409 body is the intent with its reason. */
  | { kind: 'rejected'; intent: PublicationIntent }
  /** The engine refused before dispatch, with a code and sometimes the intent it names.
   * A commit_refused names its one cause (`reason`, COMMIT_REFUSED_REASONS) and, where the
   * cause is Git's or the session's, the engine's words for it (`detail`). A content_mismatch
   * has one or the other. A secret_detected says where the credential is (`secret`). */
  | {
      kind: 'refused'
      code: string
      status: number
      intentId?: string
      reason?: string
      detail?: string
      secret?: FoundSecret
    }
  /** No answer arrived. The request may have been recorded: look, do not resend. */
  | { kind: 'unknown' }

const UNCERTAIN: readonly IntentState[] = ['uncertain', 'dispatching']

function isIntent(body: unknown): body is PublicationIntent {
  return (
    typeof body === 'object' &&
    body !== null &&
    typeof (body as PublicationIntent).id === 'string' &&
    typeof (body as PublicationIntent).state === 'string'
  )
}

/** The causes of a content_mismatch a person can act on (errors.go `notInFolder`). */
function isNotInFolderReason(reason: unknown): reason is string {
  return reason === 'base_not_in_folder' || reason === 'branch_not_in_folder'
}

/** outcomeOf reads a settled mutation: its data, or the error it failed with. */
export function outcomeOf(
  settled: { data: PublicationIntent } | { error: unknown },
): PublicationOutcome {
  if ('data' in settled) {
    const intent = settled.data
    const answer = intent.answer ?? intent.state
    if (UNCERTAIN.includes(answer)) return { kind: 'uncertain', intent }
    if (answer === 'rejected') return { kind: 'rejected', intent }
    return { kind: 'settled', intent }
  }
  const error = settled.error
  if (error instanceof ApiError) {
    const body = error.body
    if (isIntent(body) && body.state === 'rejected') {
      return { kind: 'rejected', intent: body }
    }
    const flat =
      typeof body === 'object' && body !== null
        ? (body as {
            error?: unknown
            intent_id?: unknown
            reason?: unknown
            path?: unknown
            commit?: unknown
          })
        : {}
    const code = typeof flat.error === 'string' ? flat.error : error.code
    const refused: PublicationOutcome = {
      kind: 'refused',
      code,
      status: error.status,
    }
    if (typeof flat.intent_id === 'string' && flat.intent_id !== '')
      refused.intentId = flat.intent_id
    // Nothing to ship because no change of the folder is this session's: said as that.
    if (code === 'nothing_to_ship' && flat.reason === 'nothing_of_this_session')
      refused.reason = flat.reason
    // The host's branch holds commits the folder lacks: the copy says the way out. Any other
    // cause is said in the engine's words; an older engine sends the code in their place.
    if (code === 'content_mismatch') {
      if (isNotInFolderReason(flat.reason)) refused.reason = flat.reason
      else if (error.message !== code) refused.detail = error.message
    }
    if (code === 'commit_refused' && isCommitRefusedReason(flat.reason)) {
      refused.reason = flat.reason
      if (COMMIT_REFUSED_IN_ENGINE_WORDS.has(flat.reason))
        refused.detail = error.message
    }
    if (code === 'secret_detected' && typeof flat.path === 'string') {
      refused.secret = { path: flat.path }
      if (typeof flat.commit === 'string') refused.secret.commit = flat.commit
    }
    return refused
  }
  if (error instanceof NetworkError) return { kind: 'unknown' }
  // Anything else never reached the engine as far as this console can tell; saying
  // "unknown" is the claim that stays true either way.
  return { kind: 'unknown' }
}

/** The actions an engine route requires, as it mounts them (routes.go APIRoutes and the
 * in-handler admissions). `aal3` is the step-up floor the sealed door enforces. */
export type GovernedAction =
  | IntentEffect
  | 'target'
  | 'reconcile_push'
  | 'reconcile_pull_request'
  | 'reconcile_merge'
  | 'reconcile_issue_comment'
  | 'abandon'

export interface ActionAuthority {
  permission: string
  aal3: boolean
}

const EFFECT_AUTHORITY: Record<IntentEffect, ActionAuthority> = {
  push: { permission: 'gitpublish:push:write', aal3: false },
  pull_request: { permission: 'gitpublish:pull_request:write', aal3: false },
  merge: { permission: 'gitpublish:merge:admin', aal3: true },
  issue_comment: { permission: 'gitpublish:issue_comment:write', aal3: false },
}

const TARGET_ADMIN: ActionAuthority = {
  permission: 'gitpublish:target:admin',
  aal3: true,
}

export function actionAuthority(action: GovernedAction): ActionAuthority {
  switch (action) {
    case 'target':
    case 'abandon':
      return TARGET_ADMIN
    // Reconcile is authorized with the intent's OWN effect permission (admitIntent).
    case 'reconcile_push':
      return { ...EFFECT_AUTHORITY.push, aal3: false }
    case 'reconcile_pull_request':
      return { ...EFFECT_AUTHORITY.pull_request, aal3: false }
    case 'reconcile_merge':
      return { ...EFFECT_AUTHORITY.merge, aal3: false }
    case 'reconcile_issue_comment':
      return { ...EFFECT_AUTHORITY.issue_comment, aal3: false }
    default:
      return EFFECT_AUTHORITY[action]
  }
}

export function reconcileAction(effect: IntentEffect): GovernedAction {
  return `reconcile_${effect}` as GovernedAction
}

/** The follow-ups an intent offers. Reconcile only while uncertain (on any other state the
 * engine answers the stored intent unchanged); abandon while the intent still holds its
 * scope unresolved (Abandon in reconcile.go). No state offers a resend. */
export function intentActions(
  intent: PublicationIntent,
  can: (permission: string) => boolean,
): { reconcile: boolean; abandon: boolean } {
  const reconcile =
    intent.state === 'uncertain' &&
    can(actionAuthority(reconcileAction(intent.effect)).permission)
  const abandon =
    (['uncertain', 'dispatching', 'not_dispatched'] as IntentState[]).includes(
      intent.state,
    ) && can(actionAuthority('abandon').permission)
  return { reconcile, abandon }
}

/** A fresh operation id for one publication decision. The engine replays a repeated
 * operation id with the same request instead of dispatching again (A2 in publish.go), so
 * the id is minted per decision and never per click. Pattern: ^[A-Za-z0-9._:-]{1,128}$. */
export function newOperationId(): string {
  const random =
    typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID()
      : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
  return `console:${random}`
}

/** Badge tone for an intent state. `uncertain` is a warning, never a failure. */
export function stateTone(
  state: IntentState,
): 'success' | 'warning' | 'danger' | 'neutral' {
  switch (state) {
    case 'applied':
    case 'adopted':
      return 'success'
    case 'uncertain':
    case 'dispatching':
      return 'warning'
    case 'rejected':
      return 'danger'
    default:
      return 'neutral'
  }
}

/** Merge bases are entered one per line or comma-separated; empties are dropped. */
export function parseMergeBases(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean)
}

/** A failed request as an outcome, except the step-up demand: the hook runs that ceremony
 * and sends the same request once it succeeds. */
export function failureOf(error: unknown): PublicationOutcome | null {
  if (!error) return null
  if (error instanceof ApiError && error.isStepUpRequired) return null
  return outcomeOf({ error })
}

/** The page of a pull request, only when it is a plain https link: the engine builds it from
 * the repository's approved address, and the console still never renders another scheme,
 * nor shows or opens a link that carries a user name or password. */
export function safePullRequestUrl(url?: string): string | null {
  if (!url) return null
  try {
    const parsed = new URL(url)
    const plain = !parsed.username && !parsed.password
    return parsed.protocol === 'https:' && plain ? parsed.href : null
  } catch {
    return null
  }
}
