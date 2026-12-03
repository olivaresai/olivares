// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { apiFetchRaw } from './client'
import type { paths } from './openapi.gen'

/** The verbatim bytes of a download the engine serves (a report, a run's artifact), with the
 * content type it declared. Bytes, never JSON: nothing casts them to a type. A 4xx/5xx is the
 * client's typed ApiError. */
export async function fetchBytes(
  path: string,
  accept: string,
): Promise<{ blob: Blob; contentType: string }> {
  const res = await apiFetchRaw(path, { headers: { Accept: accept } })
  return {
    blob: await res.blob(),
    contentType: res.headers.get('Content-Type') ?? 'application/octet-stream',
  }
}

/** What GET /v1/audit/export accepts: its format, its range and the ledger filters. */
export type AuditExportQuery = NonNullable<
  paths['/v1/audit/export']['get']['parameters']['query']
>

/**
 * The tenant ledger export (GET /v1/audit/export) as a Blob of the engine's verbatim bytes,
 * through the shared client: the query is the one the contract publishes, so a parameter the
 * engine stops publishing is a compile error at the caller. An empty value is left out: the
 * engine reads an empty filter as cleared. A 403/404/5xx surfaces as a typed ApiError, never
 * as a corrupt file.
 */
export async function fetchAuditLedgerExport(
  query: AuditExportQuery,
  accept: string,
): Promise<Blob> {
  const sent: Record<string, string | number> = {}
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === '') continue
    sent[key] = typeof value === 'number' ? value : String(value)
  }
  const res = await apiFetchRaw('/v1/audit/export', {
    query: sent,
    headers: { Accept: accept },
  })
  return res.blob()
}

/** A support archive as the server sent it, with the name it gave it. */
export interface FetchedSupportBundle {
  blob: Blob
  filename: string
}

/** Fetch the AAL3-gated support archive (POST /v1/console/support-bundle) through the raw
 * download. A 403 keeps the engine's code (step_up_required, core/api/handlers_support_bundle.go),
 * so ApiError.isStepUpRequired holds; the archive is named by the server. */
export async function fetchSupportBundle(): Promise<FetchedSupportBundle> {
  const response = await apiFetchRaw('/v1/console/support-bundle', {
    method: 'POST',
    headers: { Accept: 'application/octet-stream' },
  })
  return {
    blob: await response.blob(),
    filename: serverFilename(
      response.headers,
      `olivares-support-${new Date().toISOString().slice(0, 10)}.tar.gz`,
    ),
  }
}

/** The name the server gives a download (Content-Disposition), else `fallback`: the console
 * never invents a second name for a file the server and the CLI already name. The value is
 * a quoted string or a token (RFC 6266 section 4.1: filename="a b.tar.gz" or
 * filename=a.tar.gz). Built with the RegExp constructor, not a literal: the export
 * scrubber's lexer has no regex concept, and a literal with an odd number of double quotes
 * desynchronizes its string tracking. */
export function serverFilename(headers: Headers, fallback: string): string {
  const disposition = headers.get('Content-Disposition') ?? ''
  const m = new RegExp('filename=(?:"([^"]+)"|([^";\\s]+))', 'i').exec(
    disposition,
  )
  return m?.[1] ?? m?.[2] ?? fallback
}

// WebKit cancels a download revoked before it starts; FileSaver.js waits 40 s.
const REVOKE_DELAY_MS = 40_000

/** Save a Blob as a file through the browser's native download: an anchor with the
 * download attribute, clicked once, its object URL released afterwards. */
export function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), REVOKE_DELAY_MS)
}

/** An object URL for a PDF the console frames in the browser's own viewer (the Files
 * panel). The bytes are typed application/pdf, never as the file says, so a file named
 * .pdf that holds HTML is not read as HTML. The caller frames it and releases it with
 * URL.revokeObjectURL when the frame goes. This file is the one place the console makes an
 * object URL (lib/api/download-guard.test.ts). */
export function pdfObjectURL(bytes: Uint8Array<ArrayBuffer>): string {
  return URL.createObjectURL(new Blob([bytes], { type: 'application/pdf' }))
}
