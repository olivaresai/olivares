// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE KILL SWITCH, ON EVERY PAGE (console remake 26.10, CONCEPT-IA row "Kill switch"): while
// a stop is engaged, the status bar carries one status pill that opens the kill switch: in
// danger for an estate stop, which stops everything, and quiet for agent stops, which hold a
// few named agents back and break nothing else (the pre-RC4 gallery: «6 agents stopped» in
// warning on every page read as an alarm with no reason given). Its title says what the stop
// means. Nothing shows when no stop is active.
// It lives IN the status bar, not as a strip above the work: an emergency state
// must not move every page down.
//
// The read is the kill switch's own live posture under its own cache key, so this pill and
// the kill switch page share one answer; it is made for every principal who may read the
// stop, and the pill opens the kill switch page only for whom that page opens. The words are
// the kill switch banner's, carried in the shell's `nav` namespace so the shell does not
// load the whole kill switch dictionary.
import { Link } from '@tanstack/react-router'
import { OctagonAlert, OctagonX } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'
import { cn } from '@/lib/utils'
import { useKillSwitchState } from './use-killswitch-state'

export function KillSwitchStatus() {
  const { t } = useTranslation('nav')
  const { posture } = useKillSwitchState()
  const { navigable } = useViewAccess()
  if (!posture || (!posture.estate && posture.agentStops === 0)) return null
  const { estate, agentStops } = posture
  const Icon = estate ? OctagonX : OctagonAlert
  const page = viewById('killswitch')
  const pill = {
    'data-testid': 'killswitch-status',
    title: estate
      ? `${t('shell.killswitch.estateStopped')}: ${t('shell.killswitch.estateBody')}`
      : `${t('shell.killswitch.agentStops', { count: agentStops })}. ${t('shell.killswitch.agentStopsBody')}`,
    'data-tone': estate ? 'danger' : 'neutral',
    className: cn(
      'inline-flex h-5 shrink-0 items-center gap-1.5 rounded-full px-2 text-metadata leading-4 font-semibold whitespace-nowrap outline-none focus-ring',
      estate
        ? 'bg-danger-soft text-danger hover:bg-danger-soft/80'
        : 'bg-muted text-text-2 hover:bg-muted/80',
    ),
    children: (
      <>
        <Icon aria-hidden className="size-3 shrink-0" />
        <span>
          {estate
            ? t('shell.killswitch.estateStopped')
            : t('shell.killswitch.agentStops', { count: agentStops })}
        </span>
      </>
    ),
  }
  // A live region around the link, not on it: `status` is not a role a link may take
  // (axe aria-allowed-role), and a stop that starts or ends is announced either way.
  return (
    <span role="status" className="inline-flex shrink-0">
      {page && navigable(page) ? (
        <Link to={'/killswitch' as never} {...pill} />
      ) : (
        <span {...pill} />
      )}
    </span>
  )
}
