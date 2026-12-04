// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins every vault
// DTO to the generated OpenAPI contract (openapi.gen.ts), so a field the engine renames
// or drops fails `pnpm --dir web run typecheck` instead of drifting silently.
import type { components, paths } from '@/lib/api/openapi.gen'
import { vaultApi, type PasswordOptions, type VaultCode } from './api'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

type Ok<Op extends { responses: { 200: { content: object } } }> =
  Op['responses'][200]['content'] extends { 'application/json': infer B }
    ? B
    : never

export type VaultCodeIsGenerated = Assert<
  Equal<VaultCode, components['schemas']['VaultCode']>
>
export type VaultCodeFields = Assert<
  Equal<keyof VaultCode, 'code' | 'digits' | 'period' | 'seconds_left'>
>
export type VaultCodeRouteMatch = Assert<
  Equal<VaultCode, Ok<paths['/v1/console/secrets/totp']['post']>>
>
export type PasswordOptionsIsGenerated = Assert<
  Equal<PasswordOptions, components['schemas']['PasswordOptions']>
>
export type PasswordOptionsFields = Assert<
  Equal<
    keyof PasswordOptions,
    'digits' | 'length' | 'lower' | 'symbols' | 'upper'
  >
>
export type RevealedSecretRouteMatch = Assert<
  Equal<
    Awaited<ReturnType<typeof vaultApi.reveal>>,
    Ok<paths['/v1/console/secrets/reveal']['post']>
  >
>
export type GeneratedPasswordRouteMatch = Assert<
  Equal<
    Awaited<ReturnType<typeof vaultApi.generate>>,
    Ok<paths['/v1/console/secrets/generate']['post']>
  >
>
