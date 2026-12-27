// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ENGINE CANNOT BE REACHED, in the shell: one line at the top of the sheet, the
// page below it as it was loaded, and the actions that change something off, each with the
// reason as a tooltip. The state is the one the status bar already says (engine-status.tsx):
// the browser's own offline signal first, then the engine's server information. An engine that
// answers over a damaged database gets the same line, saying what to do; nothing is turned off.
import { useId, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  OfflineActionsContext,
  useOfflineActions,
} from '@/components/ui/offline-actions'
import { cn } from '@/lib/utils'
import { useEngineState } from './engine-status'

/** Provides the off state to every Button below it. Mounted once, by the shell. */
export function EngineOfflineProvider({ children }: { children: ReactNode }) {
  const { t } = useTranslation('nav')
  const { state } = useEngineState()
  const lineId = useId()
  const value = useMemo(
    () =>
      state === 'offline' || state === 'unreachable'
        ? { reason: t(`shell.engine.actionOff.${state}`), lineId }
        : null,
    [state, t, lineId],
  )
  return (
    <OfflineActionsContext.Provider value={value}>
      {children}
    </OfflineActionsContext.Provider>
  )
}

/** The one line, first in the sheet. Nothing while the engine answers and its database is sound. */
export function EngineOfflineLine() {
  const { t } = useTranslation('nav')
  const offline = useOfflineActions()
  const { state } = useEngineState()
  const damaged = state === 'damaged'
  if (
    !damaged &&
    (!offline || (state !== 'offline' && state !== 'unreachable'))
  )
    return null
  return (
    <p
      id={offline?.lineId}
      role="status"
      data-slot="engine-offline-line"
      data-engine-state={state}
      className={cn(
        'm-0 shrink-0 px-4 py-2 text-caption text-text',
        damaged ? 'bg-bad-soft' : 'bg-warn-soft',
      )}
    >
      {t(`shell.engine.line.${state}`)}
    </p>
  )
}
