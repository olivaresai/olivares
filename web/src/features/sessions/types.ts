// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DTOs for the live-operation view (module II) — a 1:1 mirror of
// modules/sessions/dto.go. A session is a unit of agent work; the module reconstructs
// its live state from the ingest stream and the web RENDERS it (ARCHITECTURE.md) — it never
// computes cost, tokens, or the derived `cc_state`. Minimal-data (docs/SECURITY-HARDENING.md): only
// references, classifications and counters cross the wire — never SQL, payloads,
// secrets or PII. `goal`/`summary` are optional and frequently ABSENT (carries no
// objective channel yet); when missing the view shows an honest placeholder, never a
// fabricated goal.
import type { paths } from '@/lib/api/openapi.gen'

/**
 * The session control-plane state, DERIVED by the backend at read time. Never
 * fabricate or infer it on the client — it is the engine's signal:
 *  - `active`           working now (events within cadence)
 *  - `idle`            quiet but within tolerance
 *  - `ended`           finished/closed
 *  - `silent_evasion`  gone silent INSIDE its expected cadence — a possible-evasion
 *                      signal worth the operator's eye (docs/SECURITY-HARDENING.md), not a UI error.
 */
export type CcState = LiveDTO['cc_state']

/**
 * Which CHANNEL a live row was folded from — computed by the server, never from a
 * payload label (modules/sessions/live_scope.go):
 *  - `legacy`   no stamped source registration (a legacy connector, a pushed
 *               collector observation, an old event). Never assigned a profile.
 *  - `observed` a registered source dedicated to a provider profile by an active
 *               binding at the exact applied revision.
 *  - `source`   a registered source with no verifiable profile: known channel,
 *               unattributed instance.
 *  - `managed`  the plane's own bridge, for a run it launched — the ONLY
 *               attribution that carries `canonical_sid` and `run_ref`.
 */
export type Attribution = LiveDTO['attribution']

/** One live session snapshot (GET /live, /live/{ref}, and the /stream frames). */
export type LiveDTO =
  paths['/v1/m/sessions/live/by-id/{live_ref}']['get']['responses'][200]['content']['application/json']

/** The answer of POST and DELETE /live/by-id/{live_ref}/pin: the signed-in person's pin
 * state on an observed session. */
export type LivePinDTO =
  paths['/v1/m/sessions/live/by-id/{live_ref}/pin']['post']['responses'][200]['content']['application/json']

/** One reconstructible timeline entry (GET /live/by-id/{live_ref}/timeline, or the
 * LEGACY GET /live/{ref}/timeline), chronological. */
export type TimelineDTO = TimelinePage['items'][number]
type TimelinePage =
  paths['/v1/m/sessions/live/by-id/{live_ref}/timeline']['get']['responses'][200]['content']['application/json']
