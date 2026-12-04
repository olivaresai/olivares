// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { Switch } from '@/components/ui/switch'
import { useClientSettings } from './preferences'
import { useSessionEmail } from './session-email'
import { ChangedReset } from './settings-row'

const EVENTS = ['needsYou', 'finished', 'failed'] as const
const CHANNELS = ['console', 'browser', 'email'] as const

/**
 * One row per event, one column per channel. Each cell is the event's own
 * choice for that channel: Console is `inAppEvents`, Browser is
 * `notificationEvents`, Email is `emailEvents` (off until chosen; the engine
 * mails the person's own account address). Email switches act only when the
 * server has its mail settings, and the line under the table says which.
 * The table fills its container (fixed columns, the event name wraps) so it
 * reads at 390 px without a sideways scroll.
 */
export function NotificationEventSettings() {
  const { t } = useTranslation('settings')
  const events = useClientSettings((s) => s.notificationEvents)
  const save = useClientSettings((s) => s.setNotificationEvents)
  const inApp = useClientSettings((s) => s.inAppEvents)
  const saveInApp = useClientSettings((s) => s.setInAppEvents)
  const mail = useClientSettings((s) => s.emailEvents)
  const saveMail = useClientSettings((s) => s.setEmailEvents)
  const email = useSessionEmail()
  const mailable = email.state === 'ready' && email.address !== ''
  const choice = { console: inApp, browser: events, email: mail }
  const saveChoice = { console: saveInApp, browser: save, email: saveMail }
  const emailNote =
    email.state === 'ready'
      ? email.address
        ? t('notificationEvents.emailTo', { address: email.address })
        : t('notificationEvents.emailNoAddress')
      : email.state === 'unavailable'
        ? t('notificationEvents.emailUnavailable')
        : email.state === 'failed'
          ? t('notificationEvents.emailFailed')
          : ''
  return (
    <div className="overflow-hidden rounded-card bg-surface shadow-[var(--shadow-card)]">
      <table className="w-full table-fixed text-left text-body">
        <caption className="sr-only">{t('notificationEvents.table')}</caption>
        <thead className="border-b border-line text-caption text-text-2">
          <tr>
            <th scope="col" className="px-4 py-2 font-medium">
              {t('notificationEvents.event')}
            </th>
            {CHANNELS.map((channel) => (
              <th
                key={channel}
                scope="col"
                className="w-20 px-1 py-2 text-center font-medium"
              >
                {t(`notificationEvents.${channel}`)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {EVENTS.map((event) => {
            const name = t(`notificationEvents.${event}`)
            return (
              <tr key={event} className="border-t border-line first:border-t-0">
                <th
                  scope="row"
                  className="min-h-[var(--density-row-list)] px-4 py-[9px] align-middle font-medium text-text"
                >
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span className="[overflow-wrap:anywhere]">{name}</span>
                    <ChangedReset
                      show={!events[event] || !inApp[event] || mail[event]}
                      onReset={() => {
                        save({ [event]: true })
                        saveInApp({ [event]: true })
                        saveMail({ [event]: false })
                      }}
                      label={t('newSessions.reset', { name })}
                    />
                  </div>
                </th>
                {CHANNELS.map((channel) => (
                  <td key={channel} className="px-2 py-[9px] text-center">
                    <Switch
                      aria-label={t('notificationEvents.choice', {
                        event: name,
                        channel: t(`notificationEvents.${channel}`),
                      })}
                      checked={choice[channel][event]}
                      disabled={channel === 'email' && !mailable}
                      onCheckedChange={(value) =>
                        saveChoice[channel]({ [event]: value })
                      }
                    />
                  </td>
                ))}
              </tr>
            )
          })}
        </tbody>
      </table>
      {emailNote ? (
        <p className="border-t border-line px-4 py-2 text-caption text-text-2">
          {emailNote}
        </p>
      ) : null}
    </div>
  )
}
