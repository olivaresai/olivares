// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// useResumeGuard wraps the retry passed to step-up so an unmounted form cannot write.
//
// The Codex `sol max` review of demonstrated why: `useFailedActionReporter` stores
// the retry globally (`lib/hooks/use-privileged-mutation.ts:33-46`), and the host lives
// alongside the whole application (`app/providers.tsx:45-55`). Closing a dialog or
// navigating unmounts the form but leaves the host alive. Completing step-up would then
// call an action the operator abandoned.
//
// This can perform a real write: `useMutation` retains a callback to `observer.mutate`,
// and `MutationObserver.mutate` creates and executes a new Mutation even without listeners.
//
// The host calls `clear()` before retry (`components/layout/step-up-host.tsx:77-84`), so
// step-up closes normally. Prevent the orphaned write and explain why it did not resume,
// because the panel promises that the action resumes.
import { useCallback, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from '@/components/ui/toaster'

/**
 * Returns a wrapper for the retry callback. While the component is still mounted the
 * retry runs as usual; if it no longer is, it executes nothing and says so.
 *
 * ⛔ DECLARED CEILING: this protects the retry's OWNER, not the store. If the operator
 * abandons the action, the global demand stays standing until the ceremony ends or someone
 * closes it — it is not cleared from here because the store does not tell whose each request is
 * (`stores/step-up.ts:48-56`) and deleting it blindly would cancel someone else's ceremony.
 */
export function useResumeGuard() {
  const { t } = useTranslation('common')
  const montado = useRef(true)
  useEffect(() => {
    montado.current = true
    return () => {
      montado.current = false
    }
  }, [])

  return useCallback(
    (reintento: () => void) => () => {
      if (!montado.current) {
        toast.warning(t('common:privileged.stepUp.abandonedToast'))
        return
      }
      reintento()
    },
    [t],
  )
}
