// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE NAVIGATION CATALOG NAMES THE SERVER. Every locale's nav.json is read, so a
// translation cannot keep «control plane» (or its local word) after the English is fixed.
// Community's catalog carries the labels of the Community pages only (the edition seam
// census holds that), so this is the wording check of exactly the text Community ships.
import { describe, expect, it } from 'vitest'

const files = import.meta.glob('@/lib/i18n/locales/*/nav.json', {
  eager: true,
  import: 'default',
}) as Record<string, unknown>

// prettier-ignore
const planePattern = 'control[ -]plane|plan de contrôle|plano de controlo|Steuerungsebene|控制平面|コントロールプレーン|컨트롤 플레인|площин(?:[аиу]|ою) керування|плоскость управления|уровня управления|управляющую плоскость|Kontrollebene|plano de control|제어 플레인' // language-data: translated server terminology
const plane = new RegExp(planePattern, 'i')

function strings(value: unknown): string[] {
  if (typeof value === 'string') return [value]
  if (value && typeof value === 'object')
    return Object.values(value).flatMap(strings)
  return []
}

describe('nav.json', () => {
  it('is read in every locale', () => {
    expect(Object.keys(files).length).toBeGreaterThanOrEqual(11)
  })

  it('names the server in every locale, never a control plane', () => {
    const failures = Object.entries(files).flatMap(([file, value]) =>
      strings(value)
        .filter((text) => plane.test(text))
        .map((text) => `${file}: ${text}`),
    )
    expect(failures).toEqual([])
  })
})
