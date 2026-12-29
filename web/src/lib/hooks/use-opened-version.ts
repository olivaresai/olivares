// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useCallback, useState } from 'react'

/**
 * The version a form sends with its save: the one its fields were filled from. The page reads
 * its data again behind the open form, and a save that named that newer version would write the
 * older fields over what somebody else saved, without a word. `told` is for the moment the
 * form has shown the conflict: from then on it holds the newest version read, so the next save
 * is the person's decision. `saved` is for a save of its own that leaves the form open: the form
 * holds the version that save made.
 */
export function useOpenedVersion(newest: number): {
  version: number
  told: () => void
  saved: (version: number) => void
} {
  const [version, setVersion] = useState(newest)
  const [takesNewer, setTakesNewer] = useState(false)
  if (takesNewer && newest !== version) {
    setTakesNewer(false)
    setVersion(newest)
  }
  return {
    version,
    told: useCallback(() => setTakesNewer(true), []),
    saved: setVersion,
  }
}
