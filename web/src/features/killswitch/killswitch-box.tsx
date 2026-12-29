// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE KILL SWITCH IN ONE BOX, for a page that is not its own: its state and the one button,
// with the same single confirmation. One agent, the history and starting again stay on its page.
import { useQuery } from '@tanstack/react-query'
import { OctagonAlert } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'
import { useAuth } from '@/lib/auth/context'
import { killswitchApi, killswitchKeys } from './api'
import { StopAllConfirm } from './engage-card'
import './i18n'
import { StopState } from './stop-state'

// The state must read fresh during an incident: the cadence of the kill switch's own page.
const POLL_MS = 12_000

/** The kill switch's page, where it opens for this person: the box is drawn only there. */
export function useKillSwitchPage() {
  const { activeTenant } = useAuth()
  const { navigable } = useViewAccess()
  const page = viewById('killswitch')
  return activeTenant && page && navigable(page) ? page : undefined
}

export function KillSwitchBox({ href }: { href: string }) {
  const { t } = useTranslation('killswitch')
  const { activeTenant, can } = useAuth()
  const [confirming, setConfirming] = useState(false)
  const state = useQuery({
    queryKey: killswitchKeys.state(activeTenant),
    queryFn: () => killswitchApi.state(),
    refetchInterval: POLL_MS,
  })
  // A failed read closes nothing: an emergency stop never waits on a read.
  const stopped = !state.isError && !!state.data?.estate_stopped
  return (
    <>
      <StopState
        stacked
        query={state}
        actions={
          <>
            {can('governance:killswitch:admin') && !stopped ? (
              <Button variant="destructive" onClick={() => setConfirming(true)}>
                <OctagonAlert aria-hidden />
                {t('engage.stopAll')}
              </Button>
            ) : null}
            <span className="text-caption text-foreground">
              <AppLink href={href} className="underline underline-offset-2">
                {t(stopped ? 'box.startAgain' : 'box.more')}
              </AppLink>
            </span>
          </>
        }
      />
      <StopAllConfirm open={confirming} onOpenChange={setConfirming} />
    </>
  )
}
