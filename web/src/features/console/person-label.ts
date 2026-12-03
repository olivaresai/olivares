// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/** A person as a grant names one: «name · address», or the address alone when the name is
 * absent or is the address. The folders' and the secrets' grants, and a secret's last use,
 * read the same words. */
export function personLabel(m: {
  email: string
  display_name?: string
}): string {
  return m.display_name && m.display_name !== m.email
    ? `${m.display_name} · ${m.email}`
    : m.email
}
