// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// EVERY TENANT-SCOPED WRITE CARRIES THE TENANT IT WAS ASKED IN, AND IS REFUSED ONCE THE SESSION
// HAS LEFT IT.
//
// A write is asked in the session's tenant of the moment the person acted. For a mutation that
// moment is when TanStack creates it (`mutate()`): the query client stamps the mutation with the
// session's tenant then (`lib/api/query.ts`), and every run of its `mutationFn` (the first, a
// resume after being offline, a retry after a step-up) starts only while the session is still
// there. The client then stamps each write it sends (`lib/api/client.ts`) and refuses it, right
// before every fetch, when the session's tenant is no longer the stamped one.
//
// Which mutation a write belongs to is known while the `mutationFn` runs synchronously: the
// stamp is set around that call. A write sent after an `await` inside a mutation cannot be told
// apart that way; while a mutation started in a tenant the session has left is still running,
// such a write is refused rather than guessed (deny closed). A write that names its tenant
// (`askedIn`) is never ambiguous.

/** The request was asked in a tenant the session has left since; nothing was sent. */
export class TenantMovedError extends DOMException {
  /** The tenant the request was asked in. */
  readonly askedIn: string | null
  /** The session's tenant when it was refused. */
  readonly current: string | null
  constructor(askedIn: string | null, current: string | null) {
    super('The organization changed before the request was sent', 'AbortError')
    this.askedIn = askedIn
    this.current = current
  }
}

const refusals = new Set<(refused: TenantMovedError) => void>()

/**
 * Listens to every refusal: a write refused because the person switched tenant is never silent
 * (components/layout/tenant-moved-notice.tsx tells them). Returns the unsubscribe.
 */
export function onTenantMoved(
  listener: (refused: TenantMovedError) => void,
): () => void {
  refusals.add(listener)
  return () => {
    refusals.delete(listener)
  }
}

/** Refuses a request asked in `askedIn` now that the session is in `current`: says so, throws. */
export function refuseMoved(
  askedIn: string | null,
  current: string | null,
): never {
  const refused = new TenantMovedError(askedIn, current)
  for (const listener of refusals) listener(refused)
  throw refused
}

/** The tenant a piece of work was asked in. */
export interface TenantStamp {
  readonly tenant: string | null
}

/** A write's stamp, with the session's tenant when it entered the client. */
export interface WriteStamp extends TenantStamp {
  readonly session: string | null
}

/** The stamp of the mutation whose `mutationFn` is running synchronously right now. */
let current: TenantStamp | undefined
/** The mutation runs that have started and not settled, by the stamp they were asked in. */
const running = new Map<TenantStamp, number>()

/**
 * Runs one start of a stamped mutation's `mutationFn`: refused (TenantMovedError, nothing run)
 * when the session's tenant `live` is no longer the stamped one; otherwise counted as running
 * until its promise settles, with its stamp current while it runs synchronously.
 */
export function runStamped<T>(
  stamp: TenantStamp,
  live: string | null,
  fn: () => T,
): T {
  if (live !== stamp.tenant) refuseMoved(stamp.tenant, live)
  running.set(stamp, (running.get(stamp) ?? 0) + 1)
  const settle = () => {
    const left = (running.get(stamp) ?? 1) - 1
    if (left > 0) running.set(stamp, left)
    else running.delete(stamp)
  }
  const previous = current
  current = stamp
  let result: T
  try {
    result = fn()
  } catch (err) {
    settle()
    throw err
  } finally {
    current = previous
  }
  if (result instanceof Promise) result.then(settle, settle)
  else settle()
  return result
}

/**
 * The tenant a write entering the client now was asked in: the one it names (`askedIn`, else the
 * `tenant` its caller gave), else the running mutation's, else the session's (`live`). Refuses
 * (TenantMovedError) a write that names none while a mutation asked in another tenant is still
 * running, as it may be that mutation's.
 */
export function stampOfWrite(
  named: string | null | undefined,
  live: string | null,
): WriteStamp {
  if (named !== undefined) return { tenant: named, session: live }
  if (current) return { tenant: current.tenant, session: live }
  for (const stamp of running.keys())
    if (stamp.tenant !== live) refuseMoved(stamp.tenant, live)
  return { tenant: live, session: live }
}

/**
 * Refuses (TenantMovedError) a write about to be sent with `header` unless the header, its stamp
 * and the session's tenant `live` are one tenant. A write that declares it acts in another tenant
 * (`crossTenant`, recorded by the census) must still go to the tenant it names, and only while
 * the session is where it was when the write was asked.
 */
export function assertStamp(
  stamp: WriteStamp,
  header: string | null | undefined,
  live: string | null,
  crossTenant = false,
): void {
  const sendable = crossTenant
    ? header === stamp.tenant && live === stamp.session
    : header === stamp.tenant && stamp.tenant === live
  if (!sendable) refuseMoved(stamp.tenant, live)
}
