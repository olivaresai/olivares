// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE STATUS BAR: one thin row under the work that says how things stand, the
// way the editors people already use do. Left to right: the engine (a dot and a word), the
// sessions open and how many of them need the person, each tool's 5-hour and weekly use as
// the tool reported it (its mark, the figure and a small meter), the agent stops while one is
// active, what Business adds, then Stop all while a session works or waits for a person, and
// for an administrator who can read Settings › About the store and the signature (the mark and
// the edition); a member is shown neither. No version: Settings › About and the account menu
// carry it.
//
// ⛔ STOP ALL IS A SAFETY CONTROL, NOT CHROME. It left the top bar, where it sat on every
//    page whether anything ran or not; it shows here only while a session works or waits
//    for a person, snoozed or archived too (an idle session left open does not keep it on
//    screen), and the person may engage the stop. Its click opens the kill switch's own
//    confirmation, which says how many sessions stop: every one alive, the idle ones too.
//    The palette and the kill switch page keep it within two actions whatever this bar
//    shows.
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { OctagonX } from 'lucide-react'
import {
  type ComponentProps,
  type ComponentType,
  lazy,
  Suspense,
  useEffect,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import {
  USAGE_WINDOWS,
  useBackgroundProviders,
  windowTone,
} from '@/features/agent-tools/use-background-providers'
import { engineToolsQuery } from '@/lib/api/sessions/api'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { ToolMark } from '@/features/agentops/tool-mark'
import { Meter } from '@/components/ui/meter'
import { PanelSlot } from '@/components/ui/trust-chrome'
import type * as EngageCard from '@/features/killswitch/engage-card'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useOfferedPanels } from '@/features/panels'
import { useViewAccess } from '@/features/navigation/authorization'
import {
  commandActionOf,
  useCommandActionAuthority,
} from '@/features/navigation/command-actions'
import { viewById } from '@/features/navigation/model'
import { settingsSections } from '@/features/settings/sections'
import { useAuth } from '@/lib/auth/context'
import { editionName } from '@/lib/edition'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { cn } from '@/lib/utils'
import { BrandMark } from './brand'
import { EngineStatus } from './engine-status'
import { KillSwitchStatus } from './killswitch-status'
import { useKillSwitchState } from './use-killswitch-state'
import { useSessionRail } from './use-session-rail'

/** The status line's step: 12 px, for machine state out of the way, never content. */
const META = 'text-metadata'

const loadConfirm = () => import('@/features/killswitch/engage-card')

type ConfirmProps = ComponentProps<typeof EngageCard.StopAllConfirm>

/** The kill switch's confirmation, loaded once Stop all is offered: the shell does not
 * carry the kill switch's dictionary until a session is open. A chunk that cannot load (a
 * tab left open across an upgrade) opens the kill switch page instead, whose own Stop
 * all is there: an emergency control never does nothing. */
const StopAllConfirm = lazy<ComponentType<ConfirmProps>>(() =>
  loadConfirm().then(
    (m) => ({ default: m.StopAllConfirm }),
    () => ({ default: OpenKillSwitch }),
  ),
)

function OpenKillSwitch() {
  const navigate = useNavigate()
  useEffect(() => {
    void navigate({ to: '/killswitch' as never })
  }, [navigate])
  return null
}

/** Each tool's 5-hour and weekly use, as its default login reported it, else as the
 * first of its logins that reported any (the account quota the session header no longer
 * repeats). A tool that reported nothing shows nothing: unknown is never 0%. */
function ProviderUsage() {
  const { t } = useTranslation('nav')
  const providers = useBackgroundProviders()
  const reported = (providers.data?.providers ?? [])
    .filter((p) => p.state === 'ready')
    .map((p) => ({
      driver: p.driver,
      isDefault: p.default,
      windows: p.limits.flatMap((limit) => {
        const key = USAGE_WINDOWS[limit.label as keyof typeof USAGE_WINDOWS]
        return key ? [{ key, percent: Math.round(limit.percent) }] : []
      }),
    }))
    .filter((login) => login.windows.length > 0)
  const tools = [...new Set(reported.map((login) => login.driver))].map(
    (driver) =>
      reported.find((l) => l.driver === driver && l.isDefault) ??
      reported.find((l) => l.driver === driver)!,
  )
  if (tools.length === 0) return null
  return (
    <>
      {tools.map((tool) => (
        <span
          key={tool.driver}
          role="group"
          aria-label={t('shell.status.usage', { tool: toolName(tool.driver) })}
          title={toolName(tool.driver)}
          className="flex shrink-0 items-center gap-2 tabular-nums max-[760px]:hidden"
        >
          {/* The group's name says the tool; its mark stands for it here. */}
          <ToolMark driver={tool.driver} className="size-3.5 rounded-sm" />
          {tool.windows.map((w) => (
            <span
              key={w.key}
              className={cn('flex items-center gap-1.5', windowTone(w.percent))}
            >
              {w.percent}% {t(`shell.status.${w.key}`)}
              <Meter
                value={w.percent}
                warn={windowTone(w.percent) !== undefined}
                over={w.percent >= 100}
                className="w-6"
              />
            </span>
          ))}
        </span>
      ))}
    </>
  )
}

/** The engine's tool table could not be read (engine-tools.ts): tools are named by their
 * keys and none is offered until it is. Offer recovery without exposing raw diagnostics. */
function ToolsUnreadable() {
  const { t } = useTranslation('nav')
  const { status, activeTenant } = useAuth()
  const tools = useQuery(
    engineToolsQuery(status === 'authenticated' ? activeTenant : null),
  )
  if (!tools.isError) return null
  return (
    <button
      type="button"
      onClick={() => void tools.refetch()}
      className="shrink-0 rounded-ctl text-bad hover:text-text max-[760px]:hidden"
    >
      {t('shell.status.toolsUnreadable')}
    </button>
  )
}

/** Stop all, offered while a session works or waits for a person to whoever may engage the
 * stop; its confirmation counts every session it ends (`running`). */
function StopAll({ active, running }: { active: number; running: number }) {
  const { t } = useTranslation('nav')
  const { listed } = useViewAccess()
  const { authorized } = useCommandActionAuthority()
  const { posture } = useKillSwitchState()
  const [open, setOpen] = useState(false)
  const [asked, setAsked] = useState(false)
  const view = viewById('killswitch')
  const action = commandActionOf('killswitch', 'engage')
  const offered =
    active > 0 &&
    !!view &&
    !!action &&
    listed(view) &&
    authorized(action) &&
    !posture?.estate
  // The confirmation is fetched as soon as it may be asked for, not on the click.
  useEffect(() => {
    if (offered) void loadConfirm().catch(() => undefined)
  }, [offered])
  // A confirmation already open stays open when the last session ends under it.
  if (!offered && !open) return null
  return (
    <>
      {offered ? (
        <button
          type="button"
          aria-haspopup="dialog"
          onClick={() => {
            setAsked(true)
            setOpen(true)
          }}
          className={cn(
            META,
            // Its face is 20 px and what a pointer hits 24, so the 28 px bar has room for its ring.
            "relative inline-flex h-5 shrink-0 items-center gap-1.5 rounded-sm px-1.5 font-medium text-text-2 after:absolute after:inset-x-0 after:-inset-y-0.5 after:content-[''] hover:bg-bad-soft hover:text-bad",
          )}
        >
          <OctagonX aria-hidden className="size-[13px] text-bad" />
          {t('shell.stopAll')}
        </button>
      ) : null}
      {asked ? (
        <Suspense fallback={null}>
          <StopAllConfirm
            open={open}
            onOpenChange={setOpen}
            running={running}
          />
        </Suspense>
      ) : null}
    </>
  )
}

/** The stores an engine runs on (server-info `engine`), by their product names. */
const STORES: Record<string, string> = {
  sqlite: 'SQLite',
  postgres: 'PostgreSQL',
}

/** The store the engine runs on, then the line's signature: the mark and the product with
 * its edition, as Settings names it (server-info `edition`); an engine that names none is
 * signed with the product alone. Only an administrator who can read Settings > About is
 * shown them (StatusBar): a member sees what is live and nothing about the build. */
function Signature() {
  const { t } = useTranslation(['common', 'settings'])
  const info = useServerInfo().data
  const edition = editionName(info?.edition, t, info?.licensed_edition)
  const name = edition ?? t('common:app.name')
  return (
    <>
      {info?.engine ? (
        <span className="shrink-0 max-[760px]:hidden">
          {STORES[info.engine] ?? info.engine}
        </span>
      ) : null}
      <span className="flex shrink-0 items-center gap-1.5 text-text-2 max-[760px]:hidden">
        <BrandMark className="size-[15px] shrink-0 text-text" />
        <span>{name}</span>
      </span>
    </>
  )
}

export function StatusBar() {
  const { t } = useTranslation('nav')
  const { isSuperadmin } = useAuth()
  const { navigable } = useViewAccess()
  const canReadAbout = settingsSections(isSuperadmin, navigable).some(
    (section) => section.id === 'about',
  )
  // Store and edition are build facts, read in Settings > About: an administrator who can
  // read it is shown them here; a member is not.
  const showsBuild = canReadAbout && isSuperadmin
  // The total the list shows; Stop all shows while one works or waits for a person, and
  // counts every session it would end, idle and archived too.
  const { active, running, open, needsYou } = useSessionRail().sessionCounts
  const additions = useOfferedPanels(PANEL_EXTENSIONS.statusBarItems ?? [])
  return (
    <footer
      aria-label={t('shell.status.label')}
      data-slot="status-bar"
      className={cn(
        META,
        // The sheet clips at the bar's foot: 2 px there keep the focus ring of its controls whole.
        'flex h-7 min-h-7 shrink-0 items-center gap-3.5 border-t border-line bg-canvas px-3 pb-0.5 text-text-3 max-[760px]:sr-only max-[760px]:focus-within:not-sr-only print:hidden',
      )}
    >
      {/* At 760 px and narrower the bar is out of sight (CONCEPT §8): the bottom bar is the phone's chrome.
          It stays in the accessibility tree for what a person there must still be told, the engine's state
          and a stopped estate; the controls and the figures leave it (display: none). A keyboard that
          reaches the estate link shows the bar. Stop all stays within two actions there through the
          palette and the kill switch page. */}
      {/* What can give way on a narrow window is on the left; Stop all on the right never does. */}
      <span className="flex min-w-0 flex-1 items-center gap-3.5 overflow-x-clip">
        <EngineStatus
          className={cn(META, 'flex-none gap-[7px] rounded-none p-0')}
        />
        {open ? (
          <span className="flex shrink-0 items-center gap-1.5 tabular-nums max-[760px]:hidden">
            <Link
              to={'/sessions' as never}
              className="rounded-ctl hover:text-text"
            >
              {t('shell.status.running', { count: open })}
            </Link>
            {needsYou ? (
              <>
                <span aria-hidden>·</span>
                <span className="font-medium text-warn">
                  {t('shell.status.needYou', { count: needsYou })}
                </span>
              </>
            ) : null}
          </span>
        ) : null}
        {canReadAbout ? <ToolsUnreadable /> : null}
        <ProviderUsage />
        <KillSwitchStatus />
        {additions.map(({ id, Component }) => (
          <PanelSlot key={id} className="flex items-center max-[760px]:hidden">
            <Component />
          </PanelSlot>
        ))}
      </span>
      <span className="flex shrink-0 items-center gap-3.5 max-[760px]:hidden">
        <StopAll active={active} running={running} />
        {showsBuild ? <Signature /> : null}
      </span>
    </footer>
  )
}
