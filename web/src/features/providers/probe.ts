// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ProviderRecordDTO } from './types'

/** An Ollama that answers with no model downloaded: no session can start on it yet. */
export function hasNoModel(record: ProviderRecordDTO) {
  return (
    record.kind === 'ollama' &&
    record.probe_state === 'ok' &&
    !record.models?.length
  )
}

/** An Ollama that did not answer at this server's own loopback. In a container that is the
 * container itself, so the hint says which address to give instead. */
export function silentAtLoopback(record: ProviderRecordDTO) {
  if (record.kind !== 'ollama' || record.probe_state !== 'unreachable')
    return false
  return /^https?:\/\/(localhost|127\.[\d.]+|\[::1\])(:|\/|$)/i.test(
    record.base_url ?? '',
  )
}

/** The sentence that says what the last connection test means. */
export function probeHintKey(record: ProviderRecordDTO) {
  if (hasNoModel(record)) return 'probe.local.noModelHint'
  if (silentAtLoopback(record)) return 'probe.local.unreachableLoopbackHint'
  const state = ['ok', 'refused', 'unreachable'].includes(
    record.probe_state ?? '',
  )
    ? record.probe_state
    : 'never'
  return `probe.${record.kind === 'ollama' ? 'local.' : ''}${state}Hint`
}

/** Why the last test did not get an accepted answer: the engine's one bounded sentence
 * about that probe (a refused connection, a timeout, a host's policy), never a value. */
export function probeDetail(record: ProviderRecordDTO) {
  const failed = !!record.probe_state && record.probe_state !== 'ok'
  return failed ? record.probe_detail || undefined : undefined
}
