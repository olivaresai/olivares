// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
/** Why a sign-in through the organization's identity provider could not start, or came back
 * and was refused: the engine sends the browser back to the sign-in page with one of these
 * (?sso=), never a raw error (core/api handlers_federation.go, core/auth sso_refusal.go). */
export const SSO_REFUSALS = {
  not_configured: 'login.ssoRefused.notConfigured',
  provider_unavailable: 'login.ssoRefused.providerUnavailable',
  idp_certificate: 'login.ssoRefused.idpCertificate',
  denied: 'login.ssoRefused.denied',
  expired: 'login.ssoRefused.expired',
  failed: 'login.ssoRefused.failed',
  no_email: 'login.ssoRefused.noEmail',
  outside_scope: 'login.ssoRefused.outsideScope',
  account_unavailable: 'login.ssoRefused.accountUnavailable',
} as const
export type SsoRefusal = keyof typeof SSO_REFUSALS

export function isSsoRefusal(value: unknown): value is SsoRefusal {
  return typeof value === 'string' && Object.hasOwn(SSO_REFUSALS, value)
}
