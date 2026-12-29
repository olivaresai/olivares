// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DTOs for the backup / restore / DR subsystem — mirror the Go DTOs in
// modules/dr/*.go 1:1 (snake_case JSON tags). Superadmin-only; the web is a thin
// client (ARCHITECTURE.md SS8): it renders the engine's state and dispatches privileged,
// audited operations — it never derives DR state on its own.

// --- backup list + detail -----------------------------------------------------

/** One row in GET /v1/console/dr/backups. */
export interface BackupListItem {
  id: string
  filename: string
  size_bytes: number
  created_at: string
  engine: string
  tenant_count: number
  notes: string
  /** How long the backup took to prepare; absent for an older bundle. */
  duration_ms?: number
  /** The administrator whose delete the dual-control gate holds for a second account. */
  delete_requested_by?: string
}

/** One tenant chain tip from core/dr.Manifest.Tenants. */
export interface ManifestTenant {
  tenant: string
  system?: boolean
  head_seq: number
  head_hash: string
  checkpoints: number
  verified_at_backup: boolean
  verify_reason?: string
}

/** One sealed key reference from core/dr.Manifest.Keys (never key material). */
export interface ManifestKey {
  file: string
  name: string
  role: string
  pub_sha256?: string
}

/** The manifest embedded in a backup bundle — surfaces in backup detail and
 *  after a restore upload so the operator can review what is inside. */
export interface Manifest {
  engine: string
  created_at: string
  tenants: ManifestTenant[]
  keys: ManifestKey[]
  /** Directories the bundle leaves out, with the real path and the reason.
   *  Absent in bundles taken before the list existed. */
  not_included?: ManifestNotIncluded[]
  /** The license of the server the backup was made on, sealed (core/dr.LicenseCustody).
   *  Absent in bundles made before 1.0.2 and on servers without a license. */
  license?: {
    /** True when the server was licensed by an activation key, false for a license file. */
    activation?: boolean
    files?: ManifestKey[]
  }
}

/** licenseFilesSaid names the bundle's license files as the restore says them: the files of the
 *  connection to the license service (connect/…) as one folder (cmd/olivares licenseNamesSaid). */
export function licenseFilesSaid(license: Manifest['license']): string {
  const names = (license?.files ?? []).map((f) => f.name)
  const connect = names.filter((n) => n.startsWith('connect/')).length
  const out = names.filter((n) => !n.startsWith('connect/'))
  if (connect > 0) out.push(`connect/ (${connect})`)
  return out.join(', ')
}

/** licenseActivateCommand is the one command that activates the bundle's license on a server it
 *  was restored on without it (cmd/olivares licenseActivateCommand). */
export function licenseActivateCommand(license: Manifest['license']): string {
  const carriesFile = (license?.files ?? []).some(
    (f) => f.name === 'license.key',
  )
  return carriesFile && !license?.activation
    ? 'sudo olivares license install <your license file>'
    : 'sudo olivares activate --transfer'
}

/** One entry of core/dr.Manifest.NotIncluded. */
export interface ManifestNotIncluded {
  kind: string
  name: string
  path: string
  reason: string
}

/** GET /v1/console/dr/backups/{id} — full detail with the decoded manifest. */
export interface BackupDetail {
  id: string
  filename: string
  size_bytes: number
  manifest: Manifest
}

// --- jobs (backup + restore) --------------------------------------------------

export type DRJobKind = 'backup' | 'restore' | (string & {})
export type DRJobStatus = 'running' | 'completed' | 'failed' | (string & {})

/** One job row from GET /v1/console/dr/jobs and the SSE job stream. */
export interface DRJob {
  id: string
  kind: DRJobKind
  status: DRJobStatus
  phase: string
  /** 0–100 integer percentage. */
  progress: number
  error?: string
  /** Machine-readable reason when status is `failed` (e.g. `unknown_content`). */
  failure_reason?: string
  /** Engine custody and preservation receipt; contains no key material. */
  notes?: string
  /** Paths of the data directory that no version of the server declares and the bundle does not carry. */
  unknown_content?: string[]
  created_at: string
  finished_at?: string
}

// --- restore ------------------------------------------------------------------

/** POST /v1/console/dr/restore/upload response after the raw bundle is received. */
export interface RestoreUploadResponse {
  upload_id: string
  manifest: Manifest
  filename: string
}

// --- schedule -----------------------------------------------------------------

/** GET/PUT /v1/console/dr/schedule — automated backup cadence + DR policy. */
export interface DRSchedule {
  /** The backup disk the scheduled backups write to: an ext4 filesystem prepared and
   *  mounted in Cockpit's Storage page at /mnt/olivares-backups/<filesystem UUID>.
   *  Absent or empty is the engine's own backup directory. */
  local_target?: string
  verify_cron?: string
  rpo_hours?: number
  /** The restore time the operator commits to; the scheduled restore test is measured against it. */
  rto_minutes?: number
  offsite?: DROffsite
  last_backup?: string
  /** Next scheduled backup, calculated by the engine's scheduler. */
  next_run?: string
  backup_age_seconds?: number
  rpo_exceeded?: boolean
  /** The last completed restore test took longer than `rto_minutes`. */
  rto_exceeded?: boolean
  target_free_bytes?: number
  last_run?: string
  last_run_status?: string
  last_run_error?: string
  /** Machine-readable reason when `last_run_status` is `failed`: `unknown_content` or `interrupted`. */
  last_run_failure_reason?: string
  /** The paths of the data directory the last scheduled backup's bundle does not carry. */
  last_run_unknown_content?: string[]
  /** The offsite bucket's S3 Object Lock as the last scheduled copy read it.
   *  Only `compliance` keeps the engine's copies from a stolen server credential. */
  offsite_lock?: 'compliance' | 'governance' | 'no_default' | 'none' | 'unknown'
  last_verify?: string
  last_verify_status?: string
  last_verify_error?: string
  /** Machine-readable reason when `last_verify_status` is `failed`: `unknown_content` or `interrupted`. */
  last_verify_failure_reason?: string
  /** The paths of the data directory the bundle the last restore test checked does not carry. */
  last_verify_unknown_content?: string[]
  /** The copy (file name) the last restore test checked. */
  last_verify_bundle?: string
  /** How long the last completed restore test took, in milliseconds. */
  last_verify_rto_ms?: number
  enabled: boolean
  cron: string
  retain_days: number
  /** When true, a CONSOLE restore must be approved by a second, distinct
   *  administrator (dual-control). Default false so a solo operator can
   *  still restore.
   *
   *  Two limits the copy has to state, because both were measured:
   *  it covers restores driven from THIS console and not `olivares dr restore`
   *  on the host, which replaces an occupied estate outside this gate and records
   *  a declared operator instead; PostgreSQL console restores always require a
   *  second account and accept only a separate empty target; and this field is the gate's EFFECTIVE state, which is not always
   *  what was last PUT — see dual_control_disarm_effective_at. */
  require_dual_control_restore?: boolean
  /** Set while a requested DISARM of the gate has not yet taken effect (RFC3339).
   *  Arming is immediate; disarming waits, so the gate cannot be removed in the
   *  same sitting as the restore it guards. Until this instant the gate STILL
   *  holds and require_dual_control_restore stays true; re-arming cancels it. */
  dual_control_disarm_effective_at?: string
  /** The stable user who REQUESTED the disarm, present until someone re-arms —
   *  including after the disarm has taken effect and this field is the only trace
   *  of it left.
   *
   *  A delay on its own is a one-party control with patience, so the disarm never
   *  takes effect FOR THIS ACCOUNT: once the cool-down passes the gate reads off and
   *  any OTHER administrator restores unencumbered, while their own restore is
   *  still held for a second approver. So `require_dual_control_restore: false`
   *  together with this field set is not a contradiction — it is the gate being off
   *  for the estate and on for one account.
   *
   *  NOT YET SURFACED in this console: the operator learns it from their restore
   *  coming back `awaiting_approval`, not from the schedule screen. */
  dual_control_disarm_requested_by?: string
}

export interface DROffsite {
  endpoint?: string
  bucket: string
  region?: string
  prefix?: string
  credential_ref: string
  gfs: {
    daily: number
    weekly: number
    monthly: number
    yearly: number
    keep_last: number
  }
}

/** One restore awaiting a second approver (GET /v1/console/dr/restore/pending). */
export interface PendingRestore {
  postgres?: PostgresRestoreTarget
  request_id: string
  upload_id: string
  /** The requester's CREDENTIAL actor string ("user:<id>" or "token:<id>"). */
  initiator: string
  /** The stable user ACCOUNT behind that credential — what the distinct-approver rule
   *  compares. Absent only on a request registered before the server
   *  recorded it. */
  initiator_user?: string
  created_at: string
}

// --- request / response envelopes ---------------------------------------------

export interface CreateBackupRequest {
  notes: string
  passphrase: string
}

export interface CreateBackupResponse {
  job_id: string
}

export interface PostgresRestoreTarget {
  dsn_ref: string
  owner_dsn_ref?: string
  admin_dsn_ref: string
  scratch_dsn_ref: string
}

export interface ApplyRestoreRequest {
  postgres?: PostgresRestoreTarget
  passphrase: string
}

/** Apply outcome: a job id (single-actor) OR an awaiting-approval request id
 *  (dual-control). Exactly one branch is populated. */
export interface ApplyRestoreResponse {
  job_id?: string
  awaiting_approval?: boolean
  request_id?: string
  initiator?: string
}

/** A delete held by the dual-control gate (202): the same shape as a held restore. */
export type DeleteBackupResponse = ApplyRestoreResponse

/** Second-approver confirmation under dual-control. */
export interface ApproveRestoreRequest {
  request_id: string
  passphrase: string
}
