// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins every server-trust
// DTO to the generated OpenAPI contract (openapi.gen.ts), so a field the engine renames
// or drops fails `pnpm --dir web run typecheck` instead of drifting silently.
import type { components, paths } from '@/lib/api/openapi.gen'
import type { ServerACME, ServerACMEInput } from './server-acme-settings'
import type { ServerAddress, ServerCAReplaced } from './server-address-settings'
import type {
  ServerCertificate,
  ServerCertificateUpload,
} from './server-certificate-settings'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

type Ok<Op extends { responses: { 200: { content: object } } }> =
  Op['responses'][200]['content'] extends { 'application/json': infer B }
    ? B
    : never

export type ServerCertificateIsGenerated = Assert<
  Equal<ServerCertificate, components['schemas']['ServerCertificate']>
>
export type ServerCertificateFields = Assert<
  Equal<
    keyof ServerCertificate,
    | 'address'
    | 'admin_step_up'
    | 'covers_address'
    | 'dns_names'
    | 'expires_soon'
    | 'fingerprint_sha256'
    | 'ip_addresses'
    | 'issuer'
    | 'not_after'
    | 'not_before'
    | 'source'
    | 'subject'
    | 'uploadable'
  >
>
export type ServerCertificateGetRoute = Assert<
  Equal<ServerCertificate, Ok<paths['/v1/server/certificate']['get']>>
>
export type ServerCertificatePutRoute = Assert<
  Equal<ServerCertificate, Ok<paths['/v1/server/certificate']['put']>>
>
export type ServerCertificateDeleteRoute = Assert<
  Equal<ServerCertificate, Ok<paths['/v1/server/certificate']['delete']>>
>
export type ServerCertificateUploadIsGenerated = Assert<
  Equal<
    ServerCertificateUpload,
    components['schemas']['ServerCertificateUpload']
  >
>
export type ServerCertificateUploadFields = Assert<
  Equal<keyof ServerCertificateUpload, 'certificate_pem' | 'private_key_pem'>
>
export type ServerAddressIsGenerated = Assert<
  Equal<ServerAddress, components['schemas']['ServerAddress']>
>
export type ServerCAReplacedIsGenerated = Assert<
  Equal<ServerCAReplaced, components['schemas']['ServerCAReplaced']>
>
export type ServerCAReplacedFields = Assert<
  Equal<keyof ServerCAReplaced, 'restarting'>
>
export type ServerCAReplacedRoute = Assert<
  Equal<ServerCAReplaced, Ok<paths['/v1/server/ca/replace']['post']>>
>
export type ServerACMEIsGenerated = Assert<
  Equal<ServerACME, components['schemas']['ServerACME']>
>
export type ServerACMEInputIsGenerated = Assert<
  Equal<ServerACMEInput, components['schemas']['ServerACMEInput']>
>
