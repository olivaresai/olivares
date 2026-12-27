// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ApiError } from '@/lib/api/errors'

/** What the console says about it in English (errors.json `proxyRefused`). */
export const PROXY_REFUSED =
  'The server refused this because of the reverse proxy in front of it.'

/** The engine's answer to its own page when the request came through a reverse proxy the server
 * does not trust (core/api/origin_refusal.go): the role refusal's status and
 * code, told apart by its remedy. */
export function proxyRefusal(
  message = 'This request came through a reverse proxy that this server does not trust.',
): ApiError {
  return new ApiError(403, 'forbidden', message, undefined, {
    remedy:
      "Add the reverse proxy's network to OLIVARES_LOGIN_TRUSTED_PROXIES (or --login-trusted-proxies) where this server is started, then restart it. The server's log names the proxy's address.",
    remedy_key: 'proxy_not_trusted',
  })
}
