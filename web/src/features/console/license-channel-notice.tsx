// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { currentLanguage } from '@/lib/i18n'
import type { LicenseStatusDTO } from './api'

type ChannelFacts = Pick<LicenseStatusDTO, 'entitled_channel'>

/**
 * An Olivares AI Server whose entitled package channel cannot be read or renewed (`entitled_channel`). The package
 * manager skips such a channel, so the operating system's updates go on and it says no more than «Ignoring
 * repositories»; this is where the server says since when, and the one command to run on it. The command is derived
 * server-side from the channel's action class; the guidance sentence is localized from `channel.action` (falling back
 * to `channel.then` only for an older server without `action`), and `channel.reason` stays as diagnostic detail.
 * Nothing renders while the channel is read.
 */
export function LicenseChannelNotice({ license }: { license: ChannelFacts }) {
  const { t } = useTranslation('console')
  const channel = license.entitled_channel
  if (!channel) return null
  const since = channel.since ? new Date(channel.since) : null
  const when =
    since && !Number.isNaN(since.getTime())
      ? since.toLocaleString(currentLanguage(), {
          dateStyle: 'medium',
          timeStyle: 'short',
        })
      : null
  const guidance = channel.action
    ? t(`license.channel.actions.${channel.action}`, {
        defaultValue: channel.then ?? '',
      })
    : (channel.then ?? '')
  return (
    <div
      role="status"
      className="flex items-start gap-2 rounded-tile border border-warning/40 bg-warning/5 px-4 py-3 text-body text-warning"
      data-slot="license-channel"
      data-state={channel.state}
    >
      <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
      <div className="min-w-0 flex-1">
        <p className="font-medium">
          {t(`license.channel.states.${channel.state}`, {
            defaultValue: channel.state,
          })}
        </p>
        {when && (
          <p className="text-caption">
            {t('license.channel.since', { date: when })}
          </p>
        )}
        <p>{t('license.channel.effect')}</p>
        <p className="mt-1">{t('license.channel.run')}</p>
        <code className="my-1 block break-all font-mono text-caption">
          {channel.command}
        </code>
        {guidance && <p className="text-caption">{guidance}</p>}
        {channel.reason && (
          <p className="text-caption">
            {t('license.channel.reason', { reason: channel.reason })}
          </p>
        )}
      </div>
    </div>
  )
}
