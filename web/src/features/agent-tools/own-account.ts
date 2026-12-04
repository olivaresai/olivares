// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person's own accounts: another profile of theirs is made here (ownProfileApi), and
// whether an account is the signed-in person's own login: its owner reads and signs it in on
// its own routes, as Home's Your accounts does. The engine decides who may; this only picks
// the route that answers that person.
import { http } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
import type {
  CreateAccountRequest,
  ProviderAccountDTO,
} from '@/lib/api/sessions/types'
import type { AccountCreateScope } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'

/** The new profile the engine made, owned by the caller. */
type OwnProfileMade =
  paths['/v1/m/sessions/provider-accounts/mine']['post']['responses'][201]['content']['application/json']

/** A person's own profiles (EDITIONS P2, every edition). */
export const ownProfileApi = {
  /** Another profile of the caller's own of one tool, with a home of its own. The same
   * body and key answer the same profile. */
  create: (body: CreateAccountRequest, scope: AccountCreateScope) =>
    http.post<OwnProfileMade>(
      '/v1/m/sessions/provider-accounts/mine',
      { ...body, new_profile: true },
      { tenant: scope.tenant, dispatchGuard: scope.dispatchGuard },
    ),
}

export function useOwnAccount(
  account: ProviderAccountDTO | undefined,
): boolean {
  const { principal } = useAuth()
  return !!account?.owner_id && account.owner_id === principal?.user_id
}
