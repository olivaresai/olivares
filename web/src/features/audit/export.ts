// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Ledger export — the shared client's raw download + browser save. GET /v1/audit/export
// streams the EXACT engine bytes (cef|leef|syslog|csv text, or
// otlp|otlp_envelope|otlp_log_record|ocsf|json NDJSON) carrying
// the chain-integrity fields and a completion terminator, so an external WORM/SIEM
// holds an independently verifiable copy. A 403/404/5xx surfaces as a typed ApiError,
// never written as a corrupt file.
// It reimplements no server logic: the engine produces every byte; the web only saves
// what it received (ARCHITECTURE.md, docs/SECURITY-HARDENING.md).
import { fetchAuditLedgerExport } from '@/lib/api/download'
import type { AuditExportOptions, ExportFormat } from './types'

export { downloadBlob } from '@/lib/api/download'

/** NDJSON formats stream one JSON object per line; the line formats are text. */
function isNdjson(format: ExportFormat): boolean {
  return (
    format === 'otlp' ||
    format === 'otlp_envelope' ||
    format === 'otlp_log_record' ||
    format === 'ocsf' ||
    format === 'json'
  )
}

/** Suggested filename for a saved export (extension reflects the projection). */
export function exportFilename(format: ExportFormat): string {
  const extension = isNdjson(format)
    ? 'ndjson'
    : format === 'csv'
      ? 'csv'
      : 'log'
  return `olivares-audit-${format}.${extension}`
}

/** Fetch the tenant ledger export as a Blob of the engine's verbatim bytes. */
export async function fetchAuditExport(
  format: ExportFormat,
  options: AuditExportOptions = {},
): Promise<Blob> {
  return fetchAuditLedgerExport(
    { ...options, format, from: options.from ?? 1 },
    isNdjson(format) ? 'application/x-ndjson' : 'text/plain',
  )
}
