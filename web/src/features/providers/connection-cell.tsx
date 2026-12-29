// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { formatDateTime } from '@/lib/format'
import {
  hasNoModel,
  probeDetail,
  probeHintKey,
  silentAtLoopback,
} from './probe'
import type { ProbeState, ProviderRecordDTO } from './types'
import './i18n'

/** What the last connection test of a key found, in words. */
export function ConnectionCell({ record }: { record: ProviderRecordDTO }) {
  const { t, i18n } = useTranslation('providers')
  const state: ProbeState = record.probe_state ?? ''
  const noModel = hasNoModel(record)
  const label = noModel
    ? t('probe.local.noModel')
    : state === 'ok'
      ? t('probe.ok')
      : state === 'refused'
        ? t('probe.refused')
        : state === 'unreachable'
          ? t('probe.unreachable')
          : t('probe.never')
  const hint = t(probeHintKey(record))
  const cause = probeDetail(record)
  // `refused` is a WARNING and not an error: the call worked, the provider
  // answered, and the answer was no. `unreachable` is neutral for the same
  // reason in reverse — it is not a verdict about the credential at all.
  const variant =
    noModel || state === 'refused'
      ? 'warning'
      : state === 'ok'
        ? 'success'
        : 'outline'
  return (
    <div className="flex flex-col items-start gap-0.5 text-caption text-text-2">
      <Badge variant={variant} title={hint}>
        {label}
      </Badge>
      {state === 'ok' && record.models?.length ? (
        <span>
          {t('probe.models', { count: record.models.length })}
          {record.probe_latency_ms
            ? ` · ${t('probe.latency', { ms: record.probe_latency_ms })}`
            : ''}
        </span>
      ) : null}
      {noModel || silentAtLoopback(record) ? (
        <span className="break-words">{hint}</span>
      ) : null}
      {cause ? (
        <span className="break-words">
          {t('probe.cause', { detail: cause })}
        </span>
      ) : null}
      {record.probed_at ? (
        <span>
          {t('probe.at', {
            when: formatDateTime(record.probed_at, i18n.language),
          })}
        </span>
      ) : null}
    </div>
  )
}
