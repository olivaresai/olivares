// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'

// Area 4949, V12: from 961 to 1180 px the split views stack, the side panel closes (it is a layer over
// the work, closed until a person opens it) and a four-column grid is two columns. jsdom has no layout;
// the bands are held where they are written: the sources.
const sources = import.meta.glob<string>(
  [
    '../../features/**/*.tsx',
    '../../components/**/*.tsx',
    '../../app/**/*.tsx',
    '../../dev/**/*.tsx',
    '!../../**/*.test.tsx',
  ],
  { eager: true, query: '?raw', import: 'default' },
)
const source = (suffix: string) =>
  Object.entries(sources).find(([file]) => file.endsWith(suffix))?.[1] ?? ''

describe('the 961 to 1180 px band (V12)', () => {
  it('stacks the split of the workspace browser and the workspace files up to 1180 px', () => {
    for (const file of [
      '/agentops/workspace-browser.tsx',
      '/workspace-dashboard/workspace-files.tsx',
    ]) {
      const text = source(file)
      expect(text, file).toMatch(/min-\[1181px\]:/)
      expect(text, file).not.toMatch(
        /min-\[(9\d\d|10\d\d|11[0-7]\d)px\]:flex-row/,
      )
    }
  })

  it('closes the side panel into a layer over the work below 1181 px', () => {
    const text = source('/side-panel.tsx')
    expect(text).toMatch(/const OVERLAY_BELOW = 1181\b/)
    expect(text).not.toMatch(/max-\[1099px\]/)
    expect(text).toMatch(/max-\[1180px\]:absolute/)
  })

  it('makes a four-column grid two columns until 1181 px', () => {
    const fourUp = Object.entries(sources).flatMap(([file, text]) =>
      Array.from(text.matchAll(/(\S*)grid-cols-4\b/g))
        .filter(([, prefix]) => prefix !== 'min-[1181px]:')
        .map(([token]) => `${file.replace(/^(\.\.\/)+/, '')}: ${token}`),
    )
    expect(fourUp).toEqual([])
  })
})
