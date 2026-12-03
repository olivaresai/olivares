// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The vault rides the organization's secrets routes in their tenant scope: list, put and
// delete are the secret store's own (consoleApi), and three verbs are the vault's:
// reveal an item to its owner, the current authenticator code, and a generated password.
// Every one of them asks the deployment's step-up; none is cached.
import { consoleApi } from '@/features/console/api'
import { http, type RequestOptions } from '@/lib/api/client'
import type { components, paths } from '@/lib/api/openapi.gen'
import { serializeItem, type VaultItem } from './model'

const BASE = '/v1/console/secrets'
const TENANT_SCOPE = { scope: 'tenant' } as const

export type VaultCode = components['schemas']['VaultCode']
export type PasswordOptions = components['schemas']['PasswordOptions']

type RevealedSecret =
  paths['/v1/console/secrets/reveal']['post']['responses'][200]['content']['application/json']
type GeneratedPassword =
  paths['/v1/console/secrets/generate']['post']['responses'][200]['content']['application/json']

export const DEFAULT_PASSWORD_OPTIONS: PasswordOptions = {
  length: 20,
  lower: true,
  upper: true,
  digits: true,
  symbols: true,
}

export const vaultApi = {
  list: (opts?: Omit<RequestOptions, 'method' | 'body' | 'query'>) =>
    consoleApi.listSecrets('tenant', opts),
  // A write carries the tenant its caller captured: consoleApi requires it.
  put: (
    name: string,
    item: VaultItem,
    description: string,
    opts: Parameters<typeof consoleApi.putSecret>[2],
  ) =>
    consoleApi.putSecret(
      { name, value: serializeItem(item), description },
      'tenant',
      opts,
    ),
  remove: (name: string, opts: Parameters<typeof consoleApi.deleteSecret>[2]) =>
    consoleApi.deleteSecret(name, 'tenant', opts),
  reveal: (
    name: string,
    opts?: Omit<RequestOptions, 'method' | 'body' | 'query'>,
  ) =>
    http.post<RevealedSecret>(
      `${BASE}/reveal`,
      { name },
      { ...opts, query: TENANT_SCOPE },
    ),
  code: (
    name: string,
    opts?: Omit<RequestOptions, 'method' | 'body' | 'query'>,
  ) =>
    http.post<VaultCode>(
      `${BASE}/totp`,
      { name },
      { ...opts, query: TENANT_SCOPE },
    ),
  generate: (
    options: PasswordOptions,
    opts?: Omit<RequestOptions, 'method' | 'body' | 'query'>,
  ) =>
    http.post<GeneratedPassword>(`${BASE}/generate`, options, {
      ...opts,
      query: TENANT_SCOPE,
    }),
}

/** Tenant-scoped query key (query.ts contract: tenant id and epoch in every key). */
export const vaultKeys = {
  list: (tenant: string | null, epoch: number) =>
    ['vault', tenant, epoch, 'list'] as const,
}
