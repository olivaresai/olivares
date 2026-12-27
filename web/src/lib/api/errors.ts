// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { TFunction } from 'i18next'
import type { ApiErrorCode, ErrorEnvelope } from './types'

const PAID_EDITIONS = ['engineer', 'business', 'enterprise'] as const
export type PaidEdition = (typeof PAID_EDITIONS)[number]

export function isPaidEdition(value: unknown): value is PaidEdition {
  return (PAID_EDITIONS as readonly unknown[]).includes(value)
}

/** The codes that send a person to an edition, from an engine that names none yet. */
const EDITION_REFUSALS = [
  'edition_required',
  'business_required',
  'addon_requires_license',
  // A valid license that is not activated on this server:
  // the edition's own answer, not the person's role, read as its own line (edition-note.tsx).
  'license_not_activated',
]

/** The codes of a refusal by the caller's role or permission: the engine's own (core/api
 * errors.go `forbidden`). Every other 403 carries its own reason (role_ceiling, a folder the
 * engine cannot write, a confinement, an approval) and is said in its own words. */
const ROLE_REFUSALS: ReadonlySet<string> = new Set(['forbidden'])

/** The remedies of a `forbidden` that the reverse proxy in front of the server caused
 * (core/api/origin_refusal.go): the server refused before it read who asks. */
const PROXY_REMEDIES = ['proxy_address_missing', 'proxy_not_trusted']

/**
 * ApiError is a typed failure from the engine's REST API. It carries the HTTP
 * status, the stable non-leaking error code (core/api/errors.go), the human
 * message and the X-Request-ID (for support/correlation). The UI maps these to
 * consistent UX: 401 → re-login, 403 → a clear "not authorized" state (never a
 * generic red toast), an edition refusal → the edition line, 409 setup_required
 * → the setup flow, etc.
 */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId?: string
  /** Extra structured fields the handler attached to the error envelope beyond
   * code/message (e.g. the workflow graph validator's `step_ref`, which anchors
   * a validation failure to one node of the DAG). Never re-parse the human
   * message to recover machine-readable context: a message is prose and may be
   * reworded or translated, while these fields are the contract. */
  readonly details: Readonly<Record<string, unknown>>
  /** The parsed response body, whatever shape it had. Most failures carry the
   * error envelope (already projected into code/message/details), but some
   * endpoints answer a non-2xx with a DOMAIN document instead — a governed
   * actuation denied by its approval gate replies with the gate's own result
   * (status, approval_ref, detail) under 403/409/503. Without the raw body a
   * caller could only see "some request failed" and would report a human's
   * REJECTION as the operator lacking permission. */
  readonly body: unknown
  /** Retry-After from the failing response, when the host sent one. */
  readonly retryAfter?: string

  constructor(
    status: number,
    code: string,
    message: string,
    requestId?: string,
    details: Record<string, unknown> = {},
    body?: unknown,
    retryAfter?: string,
  ) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
    this.details = details
    this.body = body
    this.retryAfter = retryAfter
  }

  /** The refusal a console without a capability's code gives itself: the answer the engine
   * gives above the edition (403 edition_required), naming the edition and the capability,
   * so the page says it through the edition line like any other edition refusal. */
  static editionRequired(edition: PaidEdition, capability: string): ApiError {
    return new ApiError(403, 'edition_required', '', undefined, {
      edition,
      capability,
    })
  }

  /** detailString reads one structured detail as a non-empty string, or
   * undefined when it is absent or not a string. */
  detailString(key: string): string | undefined {
    const v = this.details[key]
    return typeof v === 'string' && v !== '' ? v : undefined
  }

  get isUnauthenticated(): boolean {
    return this.status === 401
  }
  /** The product's edition answers, not the person's role: any answer that names a
   * paid edition, and the refusal codes of an engine that names none yet (403
   * edition_required or addon_requires_license, 501 business_required). Its words are
   * the edition line, never a permission. */
  get isEditionRefusal(): boolean {
    return (
      isPaidEdition(this.detailString('edition')) ||
      EDITION_REFUSALS.includes(this.code)
    )
  }
  /** Host SELinux policy refused access to a folder on disk: neither a role refusal
   * nor an edition refusal. The operator needs the labeling command, never "not authorized". */
  get isSELinuxFolderRefusal(): boolean {
    return this.code === 'folder_selinux_denied'
  }
  /** A refusal by ROLE: a 403 that is not an edition refusal or host SELinux folder refusal.
   * Step-up and tenant admission are 403 too; they keep their own branches, read first. */
  get isForbidden(): boolean {
    return (
      this.status === 403 &&
      !this.isEditionRefusal &&
      !this.isSELinuxFolderRefusal
    )
  }
  /** A refusal BY ROLE, told by its code: the only 403 the console
   * may say as «your role can't perform this action». A module's 403 that gives no reason of its
   * own (module_error «forbidden») counts as one. Any other 403 (role_ceiling, folder_not_writable,
   * workspace_confined, an approval's answer) carries the engine's reason, which is said as it is. */
  get isRoleRefusal(): boolean {
    if (this.status !== 403 || this.isEditionRefusal || this.isProxyRefusal)
      return false
    if (ROLE_REFUSALS.has(this.code)) return true
    return (
      this.code === 'module_error' &&
      (this.message.trim() === '' || this.message.trim() === 'forbidden')
    )
  }
  /** The server could not confirm that the request comes from its own console, because of the
   * reverse proxy in front of it: neither the role, nor a password, nor a token is the cause.
   * Read it before `isForbidden`, which it satisfies too. */
  get isProxyRefusal(): boolean {
    return PROXY_REMEDIES.includes(this.detailString('remedy_key') ?? '')
  }
  /** Every role or edition 403 alike: what `isForbidden` answered before an edition
   * refusal had its own words. Excludes host SELinux folder refusals, which are
   * per-folder labeling guidance rather than role or edition boundaries. */
  get isForbiddenOrEdition(): boolean {
    return this.status === 403 && !this.isSELinuxFolderRefusal
  }
  get isNotFound(): boolean {
    return this.status === 404
  }
  get isLockedOut(): boolean {
    return this.status === 429
  }
  get isSetupRequired(): boolean {
    return this.code === 'setup_required'
  }
  /** The action was refused for ASSURANCE, not for role: the operator may do
   * this, but the session must be elevated by a phishing-resistant ceremony
   * first (403 step_up_required — core/api/errors.go:224). Branch on THIS before
   * `isForbidden`, which a step-up satisfies too (a 403 that is no edition refusal):
   * reporting a step-up as "not authorized" tells the operator to go ask for a role
   * they already hold. The remedy is the step-up ceremony, never a generic toast. */
  get isStepUpRequired(): boolean {
    return this.code === 'step_up_required'
  }
  /** The server could not read, just now, what decides the action (503): nothing was done and
   * the same request may be sent again. Its own message says so; it is no missing setup. */
  get isUnreadDecision(): boolean {
    return (
      this.code === 'rights_data_unavailable' ||
      this.code === 'policy_unavailable'
    )
  }
  get isServerError(): boolean {
    return this.status >= 500
  }
}

/** NetworkError is a transport-level failure (the request never reached/returned
 * from the engine) — distinct from an ApiError, which is a structured response. */
export class NetworkError extends Error {
  readonly cause?: unknown
  constructor(message: string, cause?: unknown) {
    super(message)
    this.name = 'NetworkError'
    this.cause = cause
  }
}

/** Is this failure the open-core BOUNDARY, and not a breakdown?
 *
 *  It is detected by STATUS, never by matching the message: 501 is the engine saying «this capability
 *  lives in an add-on that is not linked» (`modules/compliance/nis2incident.go:121-126`,
 *  `modules/reporting/enterprise.go:104` and its siblings). The message is prose and gets rewritten;
 *  the status is the contract. **A console that paints this red teaches operators to
 *  distrust real errors.**
 *
 *  ⛔ IT LIVED INSIDE `features/compliance/api.ts` and is lifted here because `reporting` needs the
 *  SAME rule: its three enterprise reports answer 501 with the engine unwired
 *  (`enterprise.go:104-106`). Copying it would have meant duplicating a SEMANTIC rule, which is how
 *  drift happens — the day one of the two learns another status, the other does not. Compliance
 *  re-exports it, so no importer changes. */
export function isOpenCoreSeam(error: unknown): boolean {
  return error instanceof ApiError && error.status === 501
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError
}

/** Structured details attached to a 403/424 `folder_selinux_denied` response. */
export interface SELinuxFolderRefusal {
  folder?: string
  selinuxType?: string
  requiredType?: string
  command?: string
  action: 'add' | 'open'
  message: string
  requestId?: string
}

/** Extracts structured SELinux folder-label refusal details from an ApiError,
 * or null when the failure is not a `folder_selinux_denied` refusal. */
export function selinuxFolderRefusal(
  error: unknown,
): SELinuxFolderRefusal | null {
  if (!(error instanceof ApiError) || !error.isSELinuxFolderRefusal) {
    return null
  }
  const rawAction = error.detailString('action')
  return {
    folder: error.detailString('folder'),
    selinuxType: error.detailString('selinux_type'),
    requiredType: error.detailString('required_type'),
    command: error.detailString('command'),
    action: rawAction === 'open' ? 'open' : 'add',
    message: error.message,
    requestId: error.requestId,
  }
}

/** Formats the localized explanation for an SELinux folder-label refusal. */
export function formatSELinuxFolderDescription(
  refusal: SELinuxFolderRefusal,
  t: TFunction,
): string {
  if (refusal.folder && refusal.selinuxType && refusal.requiredType) {
    // The engine gives no command for a folder of another service: labeling it would take it away.
    const key = !refusal.command
      ? 'errors:selinuxFolder.descriptionTaken'
      : refusal.action === 'open'
        ? 'errors:selinuxFolder.descriptionOpen'
        : 'errors:selinuxFolder.descriptionAdd'
    return t(key, {
      folder: refusal.folder,
      selinuxType: refusal.selinuxType,
      requiredType: refusal.requiredType,
    })
  }
  return refusal.message || t('errors:selinuxFolder.descriptionGeneric')
}

/** The source kinds a source binding's refusal (403 `source_binding_refused`) names. */
const REFUSED_SOURCE_KINDS = ['model', 'provider', 'mcp', 'profile', 'tool']

/** The sentence of a source binding's refusal in the reader's language. It names the
 * source the person asked for (`error.source_type`, `error.source_ref`) and nothing of
 * the bindings; undefined for any other failure. */
export function sourceRefusalText(
  err: unknown,
  t: TFunction,
): string | undefined {
  if (!(err instanceof ApiError) || err.code !== 'source_binding_refused') {
    return undefined
  }
  const ref = err.detailString('source_ref')
  if (!ref) return undefined
  const type = err.detailString('source_type') ?? ''
  const kind = REFUSED_SOURCE_KINDS.includes(type) ? type : 'other'
  return (
    t(`errors:sourceBindingRefused.${kind}`, {
      ref,
      defaultValue: err.message,
    }) || undefined
  )
}

export function isApiErrorCode(e: unknown, code: ApiErrorCode): boolean {
  return isApiError(e) && e.code === code
}

/** The engine could not look: typed unknown, not an unexpected 5xx.
 *  Bound to the `evidence_unavailable` code. A 503 without that code stays a
 *  generic server error — status alone does not mean unknown. */
export function isEvidenceUnavailable(error: unknown): error is ApiError {
  return isApiError(error) && error.code === 'evidence_unavailable'
}

/** The read reached a module this installation does not run (ARCH C1): 404 with the
 *  `module_not_enabled` code (core/api/server.go moduleNotEnabledHandler). Not a failure:
 *  the panel says the module is off, never "Retry". */
export function isModuleNotEnabled(error: unknown): error is ApiError {
  return isApiError(error) && error.code === 'module_not_enabled'
}

/** parseErrorEnvelope extracts {code,message} plus any EXTRA structured fields
 * the handler attached, tolerating a malformed/empty body (some 5xx may not
 * carry the envelope). The extras ride to ApiError.details so callers read a
 * machine-readable anchor rather than re-parsing the message. */
export function parseErrorEnvelope(
  body: unknown,
  fallbackMessage: string,
): { code: string; message: string; details: Record<string, unknown> } {
  const env = body as Partial<ErrorEnvelope> | null
  if (
    env &&
    typeof env === 'object' &&
    env.error &&
    typeof env.error === 'object'
  ) {
    const { code: _code, message: _message, ...details } = env.error
    return {
      code: env.error.code || 'internal',
      message: env.error.message || fallbackMessage,
      details,
    }
  }
  return { code: 'internal', message: fallbackMessage, details: {} }
}

/** A read the engine refused for a moment, not for good: 503 with Retry-After (a session's
 * start keeps the tool's home busy, the server is busy starting sessions). The console waits
 * and asks again (busyRetry in query.ts); it never shows such an answer as a failure. */
export function isBusyRefusal(error: unknown): error is ApiError {
  return (
    error instanceof ApiError &&
    error.status === 503 &&
    Number(error.retryAfter) > 0
  )
}
