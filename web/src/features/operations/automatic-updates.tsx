// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Whether this server installs Olivares AI releases by itself, as the engine read it on the
// host (the same answer as `olivares doctor`). No is the administrator's choice and unknown is
// not a fault: neither is drawn as a warning, and the server never runs the command.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { CodeLine } from '@/components/ui/code-line'
import { StatusDot } from '@/components/ui/status-chip'
import {
  consoleApi,
  consoleKeys,
  type AutomaticUpdatesDTO,
} from '@/features/console/api'
import { formatDateTime } from '@/lib/format'
import './i18n'

export function AutomaticUpdates({ value }: { value: AutomaticUpdatesDTO }) {
  const { t } = useTranslation('operations')
  return (
    <div data-slot="automatic-updates" className="flex min-w-0 flex-col gap-2">
      <p className="flex items-start gap-2 text-body">
        <StatusDot
          tone={value.answer === 'yes' ? 'ok' : 'neutral'}
          className="mt-1.5"
        />
        <span className="min-w-0">
          {t(`automaticUpdates.answer.${value.answer}`)}
        </span>
      </p>
      {/* The engine's own sentence, in English in every language of the console. */}
      <p lang="en" className="text-caption break-words text-text-2">
        {value.reason}
      </p>
      {value.next_run ? (
        <p className="text-caption text-text-2">
          {t('automaticUpdates.nextRun', {
            time: formatDateTime(value.next_run),
          })}
        </p>
      ) : null}
      {value.command ? (
        <CodeLine
          command={value.command}
          label={t('automaticUpdates.command')}
        />
      ) : null}
    </div>
  )
}

/** The answer as a card of its own; nothing where the engine does not give one. */
export function AutomaticUpdatesCard() {
  const { t } = useTranslation('operations')
  const value = useQuery({
    queryKey: consoleKeys.healthSummary(),
    queryFn: () => consoleApi.healthSummary(),
  }).data?.automatic_updates
  if (!value) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('automaticUpdates.title')}</CardTitle>
      </CardHeader>
      <CardContent>
        <AutomaticUpdates value={value} />
      </CardContent>
    </Card>
  )
}
