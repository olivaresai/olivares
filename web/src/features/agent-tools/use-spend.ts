// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useUsagePath } from '../sessions/session-meter'
import { EDITION_SLOTS } from '../edition-slots'
export { SPEND_DAYS, spendOf, spendSince, type Spend } from './spend'

const unavailable = {
  money: false,
  failed: false,
  own: true,
  of: () => undefined,
}
const noSpend = () => unavailable
const noUsagePath = () => null

export function useSpend(by: 'account' | 'key') {
  const useEditionSpend = EDITION_SLOTS.useSpend ?? noSpend
  const usePath = EDITION_SLOTS.useSpend ? useUsagePath : noUsagePath
  return useEditionSpend(by, usePath() !== null)
}
