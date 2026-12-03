// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PROVIDER A SESSION RUNS ON, as its own account's read says it: the engine names
// it on the account (modules/sessions/account_provider.go). An account bound to a registered
// provider says that record's kind and the name it was registered under («Z.ai GLM coding
// plan»); one bound to none says the kind of the service its tool signs in at. The console
// computes nothing from the tool: what the account does not say is not said.
import type { TFunction } from 'i18next'
import type { ProviderProfileDTO } from '@/lib/api/sessions/types'

/** The facts of an account (a profile) that say its provider. */
export type ProviderFacts = Pick<
  ProviderProfileDTO,
  'provider_kind' | 'provider_name'
>

/** The provider an account says: its kind, and the registered provider's own name. */
export type ProviderSaid = { kind: string | null; name: string | null }

/** What the account says of its provider, or null when it says nothing. */
export function providerOf(
  account: ProviderFacts | null | undefined,
): ProviderSaid | null {
  const kind = account?.provider_kind || null
  const name = account?.provider_name?.trim() || null
  return kind || name ? { kind, name } : null
}

/** The provider kind an account signs in at, or null when the account does not say it. */
export function providerKindOf(
  account: ProviderFacts | null | undefined,
): string | null {
  return account?.provider_kind || null
}

/** The provider in words: a registered provider's own name, else the kind's name; empty
 *  for nothing said and for a vendor that is no provider. */
export function providerName(
  t: TFunction,
  said: string | ProviderSaid | null | undefined,
): string {
  if (!said) return ''
  if (typeof said !== 'string') return said.name || providerName(t, said.kind)
  return t(`agentops:providerName.${said}`, { defaultValue: '' })
}
