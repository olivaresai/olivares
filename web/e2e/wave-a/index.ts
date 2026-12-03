// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The console screens of Olivares AI 0.10, wave A: one file per issue, each exporting its screens, and
// this list of all of them, which console-review-captures.spec.ts runs after the 0.7 review set. A brief
// adds its file and one import and one spread here; it changes nothing else of the kit.
//
// A wave A screen has `id: 'A<issue>-<nn>'`, `sizes: 'WXMN'` (1440x900 light and dark, 390x844 light and
// dark) and `tag: '@wave-a-<issue>'`. The command that takes the pictures, the binary it needs and the
// estate they show are in README.md beside this file.
import type { Screen } from '../review-kit'
import { SCREENS_4936 } from './4936'
import { SCREENS_4938 } from './4938'
import { SCREENS_4946 } from './4946'

export const WAVE_A: Screen[] = [
  ...SCREENS_4936,
  ...SCREENS_4938,
  ...SCREENS_4946,
]
