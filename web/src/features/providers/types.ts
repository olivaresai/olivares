// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { paths } from '@/lib/api/openapi.gen'

/**
 * The provider plane's wire shapes.
 *
 * There is no field here for a credential, and there is no field for the vault
 * locator either. The first omission is obvious. The second is the subtle one: the
 * locator is not secret, but it is the name a caller would need in order to ask the
 * vault for the value, and a browser has no reason to hold it.
 */

/** The provider record as every provider route answers it, without its key (GET, POST, PATCH,
 * test and revoke answer the same record). */
export type ProviderRecordDTO =
  paths['/v1/m/sessions/providers/{ref}']['get']['responses'][200]['content']['application/json']

/** The credential kinds the engine accepts. Closed on the engine, and closed
 * here: a kind decides which environment variables a child process receives, so an
 * open set would be an open injection set. */
export type ProviderKind = ProviderRecordDTO['kind']

/** Disabling is reversible and refuses new launches. Revoking is final for that reference:
 * the record is kept so the sessions it authorised still read truthfully, not so it can
 * come back. */
export type ProviderState = ProviderRecordDTO['state']

/**
 * What the last connection test found, four answers to different questions:
 *  - `''`            nobody has tested it. It is never green for being registered.
 *  - `ok`            the provider answered and accepted the credential.
 *  - `refused`       the provider answered and REJECTED the credential. Replace it.
 *  - `unreachable`   no answer was obtained. This says nothing about the credential,
 *                    and reporting it as a refusal sends an operator to regenerate a
 *                    key that was never the problem.
 */
export type ProbeState = NonNullable<ProviderRecordDTO['probe_state']>

/** A page of provider records (GET /v1/m/sessions/providers). */
export type ProviderPageDTO =
  paths['/v1/m/sessions/providers']['get']['responses'][200]['content']['application/json']

/** One vendor endpoint of the engine's preset table (GET /v1/m/sessions/provider-presets). */
export type ProviderPreset =
  paths['/v1/m/sessions/provider-presets']['get']['responses'][200]['content']['application/json']['items'][number]

/** The credential travels in `api_key` on the way IN and in nothing on the way out. */
export type CreateProviderRequest =
  paths['/v1/m/sessions/providers']['post']['requestBody']['content']['application/json']

/** Rename, re-endpoint, rotate, disable or share. `kind` is absent because changing it
 * would redefine every launch the record's bindings already authorise. */
export type PatchProviderRequest = NonNullable<
  paths['/v1/m/sessions/providers/{ref}']['patch']['requestBody']
>['content']['application/json']

/** The filters and page of GET /v1/m/sessions/providers. */
export type ProviderListParams = NonNullable<
  paths['/v1/m/sessions/providers']['get']['parameters']['query']
>
