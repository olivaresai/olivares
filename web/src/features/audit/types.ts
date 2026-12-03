// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// View-local types for the Audit / Evidence Explorer. The wire shapes
// (AuditEventDTO, AuditVerifyResponse, AuditPubkeyResponse) live in lib/api/types
// because the ledger is a CORE surface (/v1/audit), not a /v1/m module; this file
// only adds the small UI vocabulary the view owns.
import type { AuditExportQuery } from '@/lib/api/download'
import type { paths } from '@/lib/api/openapi.gen'

/** The formats of GET /v1/audit/export (core/audit PullFormats()): the SIEM formats
 * (cef, leef, syslog, otlp, otlp_envelope, otlp_log_record, ocsf), then the two file
 * formats of the pull export alone, csv (a spreadsheet, one row per event) and json
 * (NDJSON, the ledger record with its integrity fields). */
export type ExportFormat = NonNullable<AuditExportOptions['format']>

/** The SIEM formats of the engine's registry (core/audit Formats()), which the case
 * export and every push destination share: the export's formats but the two file
 * formats. cef/leef/syslog are line text; otlp (a postable export request), its exact
 * alias otlp_envelope, the bare otlp_log_record projection and ocsf are NDJSON
 * object-per-line. Keep the engine's order. */
export const SIEM_FORMATS: readonly ExportFormat[] = [
  'cef',
  'leef',
  'syslog',
  'otlp',
  'otlp_envelope',
  'otlp_log_record',
  'ocsf',
] as const

/** Every format of the export, as the export-format test pins it against the contract. */
export const EXPORT_FORMATS: readonly ExportFormat[] = [
  ...SIEM_FORMATS,
  'csv',
  'json',
] as const

/** Server-side audit filters of the tenant ledger list (GET /v1/audit): empty values are
 * omitted before reaching it. */
export type AuditFilters = NonNullable<
  paths['/v1/audit']['get']['parameters']['query']
>

/** What the streamed tenant-ledger export accepts: its format, its range and the same
 * filters as the list. */
export type AuditExportOptions = AuditExportQuery
