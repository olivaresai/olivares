// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// HOW A WORK COMMAND REFUSES, read from the error: its verdict and its code. Sessions
// (S4, Community) interrupt a run bound to a work item through the lease fence and tell an
// unknown verdict from any other failure by these readers, so they are Community's own; the
// work kernel (Work, K2, Engineer) takes them from here and reads the three verdicts itself.
import { ApiError } from '@/lib/api/errors'
import type { paths } from '@/lib/api/openapi.gen'

/** The refusal a run control answers when the engine could not look (503, modules/sessions
 * openapi.go): the verdict NO_HE_PODIDO_MIRAR, the durable code and the error envelope, which
 * the generic error envelope does not carry. NO_HE_PODIDO_MIRAR is a first-class result —
 * corrupt or unreadable evidence, or an unwired port —, not an empty state and not a success. */
export type WorkErrorBody =
  paths['/v1/m/sessions/runs/{ref}/interrupt']['post']['responses'][503]['content']['application/json']

/** The verdict that says the engine could not look. */
const UNKNOWN: WorkErrorBody['verdict'] = 'NO_HE_PODIDO_MIRAR'

/**
 * NO_HE_PODIDO_MIRAR REACHES THE CONSOLE BY TWO DIFFERENT DOORS, and only one of them
 * looks like an error. This is the single most important fact in this file.
 *
 *  1. As a FAILURE: unknown() builds a 503 whose body is
 *     {verdict, code, error:{...}} (work_api.go writeWorkError). ApiError carries it.
 *  2. As a 200 OK: in validate/plan, when the store cannot be read, the engine wraps
 *     the failure into an Assessment and writes it with http.StatusOK
 *     (work_api.go:199-205). The request SUCCEEDED; the observation did not.
 *
 * A console that branches on the HTTP status alone renders door 2 as a clean result —
 * which is exactly the defect this repository has spent a week closing: a check that
 * says "clean" when it means "I could not look". So every read below returns the
 * verdict alongside the data and the callers render on the VERDICT, never on the
 * absence of a thrown error.
 */
/** True when the engine said it could not look — through EITHER door: the refusal's body, or
 * the verdict of a 200 that carries one. */
export function isUnknownVerdict(x: unknown): boolean {
  const body = x instanceof ApiError ? x.body : x
  return (body as { verdict?: unknown } | null | undefined)?.verdict === UNKNOWN
}

/** The engine's error code, for the operator's report. */
export function workErrorCode(err: unknown): string | null {
  if (!(err instanceof ApiError)) return null
  const body = err.body as { code?: unknown } | undefined
  return typeof body?.code === 'string' ? body.code : (err.code ?? null)
}
