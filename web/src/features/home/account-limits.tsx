// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ACCOUNT LIMITS (V6): how much of each login's plan windows is used, one meter per
// window, as the tool itself reported it (the 5-hour and weekly windows the status bar says
// for the default login of each tool). A login that reported no window shows nothing, and
// with none the section is left out: unknown is never 0%. This is the last answer the
// engine holds; reading it asks no tool.
import { useTranslation } from 'react-i18next'
import { BoxedListRow } from '@/components/ui/boxed-list'
import { Meter } from '@/components/ui/meter'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { ToolMark } from '@/features/agentops/tool-mark'
import {
  USAGE_WINDOWS,
  useBackgroundProviders,
  windowTone,
} from '@/features/agent-tools/use-background-providers'
import { cn } from '@/lib/utils'
import { HomeBox, HomeRows } from './home-box'
import './i18n'

export function AccountLimits({ className }: { className?: string }) {
  const { t } = useTranslation(['home', 'nav'])
  const providers = useBackgroundProviders()
  const logins = (providers.data?.providers ?? []).flatMap((p) => {
    const windows = p.limits.flatMap((limit) => {
      const key = USAGE_WINDOWS[limit.label as keyof typeof USAGE_WINDOWS]
      return p.state === 'ready' && key
        ? [{ key, percent: Math.round(limit.percent) }]
        : []
    })
    return windows.length > 0 ? [{ ...p, windows }] : []
  })
  if (logins.length === 0) return null
  return (
    <HomeBox title={t('limits.title')} className={className}>
      <HomeRows>
        {logins.map((login) => {
          const who = login.email || login.instance
          return (
            // Two lines in Overview's narrow column: the tool by its mark and name with the
            // login it is, then its windows. On one line the windows took the row and left
            // the name no width, so two logins read as one bare mark twice.
            <BoxedListRow
              key={`${login.driver}:${login.instance}`}
              data-driver={login.driver}
              className="flex flex-col items-stretch gap-1.5"
            >
              <span
                className="flex min-w-0 items-center gap-2 text-body text-text"
                title={who ? `${toolName(login.driver)} · ${who}` : undefined}
              >
                <ToolMark
                  driver={login.driver}
                  className="size-4 shrink-0 rounded-sm"
                />
                <span className="min-w-0 truncate">
                  {toolName(login.driver)}
                  {who ? <span className="text-text-2"> · {who}</span> : null}
                </span>
              </span>
              <span className="flex flex-wrap items-center gap-x-4 gap-y-1 whitespace-nowrap">
                {login.windows.map((w) => {
                  const window = t(`nav:shell.status.${w.key}`)
                  return (
                    <span
                      key={w.key}
                      className={cn(
                        'flex items-center gap-2 text-caption tabular-nums',
                        windowTone(w.percent) ?? 'text-text-2',
                      )}
                    >
                      {w.percent}% {window}
                      <Meter
                        value={w.percent}
                        warn={windowTone(w.percent) !== undefined}
                        over={w.percent >= 100}
                        label={`${toolName(login.driver)} · ${who} · ${window}`}
                        valueText={`${w.percent}% ${window}`}
                        className="w-16"
                      />
                    </span>
                  )
                })}
              </span>
            </BoxedListRow>
          )
        })}
      </HomeRows>
    </HomeBox>
  )
}
