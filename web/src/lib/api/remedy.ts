// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { TFunction } from 'i18next'
import { ApiError } from './errors'

/**
 * What to do next about a refusal, in the reader's language. The engine serves one remedy per
 * error code with a stable key (`error.remedy_key`) beside its English text (`error.remedy`);
 * the console says the key's own translation (errors.json, `remedy`), and the engine's text for
 * a key this console does not know. Undefined when the answer carries no remedy.
 */
export function remedyText(err: unknown, t: TFunction): string | undefined {
  if (!(err instanceof ApiError)) return undefined
  const english = err.detailString('remedy')
  const key = err.detailString('remedy_key')
  if (!key) return english
  return t(`errors:remedy.${key}`, { defaultValue: english ?? '' }) || undefined
}

/**
 * What a role refusal (403 role_ceiling) refused, in the reader's language: a role given above
 * the caller's own, an act on a person or on a group whose role is above theirs, or one that
 * takes an owner because the organization's directory gives the person their role. The engine
 * tells them apart by the remedy it serves (`error.remedy_key`); the code is the same.
 */
export function roleCeilingText(err: ApiError, t: TFunction): string {
  switch (err.detailString('remedy_key')) {
    case 'role_ceiling_person_above':
      return t('errors:roleCeiling.personAbove')
    case 'role_ceiling_group_above':
      return t('errors:roleCeiling.groupAbove')
    case 'role_ceiling_directory':
      return t('errors:roleCeiling.directory')
    default:
      return t('errors:roleCeiling.grant')
  }
}

/**
 * What refused a request because of the reverse proxy in front of the server, and what that
 * proxy needs, in the reader's language. Undefined for any other failure, which keeps the
 * page's own words.
 */
export function proxyRefusalText(
  err: unknown,
  t: TFunction,
): string | undefined {
  if (!(err instanceof ApiError) || !err.isProxyRefusal) return undefined
  return `${t('errors:proxyRefused')} ${remedyText(err, t)}`
}
