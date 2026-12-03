// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import type { Page } from '@playwright/test'

/**
 * The terminal oracle of a posture export, extracted from the `posture-export` scene of
 * `docs-captures.spec.ts` so it can be tested. A single helper shared by scene and bench.
 *
 * The three endings are NOT interchangeable: success lets the run continue, failure raises an error that
 * names it, and the absence of a terminal raises another. None of them is "take the photo anyway".
 *
 * Limit: it is the WAIT oracle of a capture. It does not test the product's export —not its API, nor
 * the downloaded file, nor data minimization—; it only tells those three endings apart.
 */

/** The two terminals, read from the current EN translation and not copied by hand. */
export type ExportMessages = { readonly done: string; readonly failed: string }

function messagesEN(): ExportMessages {
  const path = fileURLToPath(
    new URL('../src/features/posture-export/i18n/en.json', import.meta.url),
  )
  const json = JSON.parse(readFileSync(path, 'utf8')) as {
    export?: { done?: unknown; failed?: unknown }
  }
  const done = json.export?.done
  const failed = json.export?.failed
  if (
    typeof done !== 'string' ||
    typeof failed !== 'string' ||
    !done ||
    !failed
  )
    throw new Error(
      `posture-export: ${path} does not carry \`export.done\` and \`export.failed\` as strings; ` +
        'without the two product literals this oracle cannot tell success from failure.',
    )
  // If one terminal contained the other, a text probe would confuse them. Checking it here
  // says so at startup and not in the photo.
  if (done.includes(failed) || failed.includes(done))
    throw new Error(
      `posture-export: the two EN terminals cannot be told apart by text ` +
        `(«${done}» / «${failed}»): one contains the other.`,
    )
  return { done, failed }
}

export const exportMessages = messagesEN

/** Default timeout: the same one the capture scene used before this helper was extracted. */
export const TERMINAL_TIMEOUT_MS = 15_000

/**
 * Waits for the export to reach a TERMINAL state and only returns if it was a SUCCESS.
 *
 * @throws if the failure terminal appears, or if neither of the two appears within `timeoutMs`.
 */
export async function esperarExportacionDePostura(
  page: Page,
  options: { timeoutMs?: number } = {},
): Promise<void> {
  const timeoutMs = options.timeoutMs ?? TERMINAL_TIMEOUT_MS
  const { done, failed } = exportMessages()
  const success = page.getByText(done, { exact: true })
  const failure = page.getByText(failed, { exact: true })

  try {
    // `or` waits for both at once: whichever appears first decides, without exhausting the
    // success timeout before looking at the failure.
    await success
      .or(failure)
      .first()
      .waitFor({ state: 'visible', timeout: timeoutMs })
  } catch {
    throw new Error(
      `posture-export: within ${timeoutMs} ms the export reached NO terminal state ` +
        `(neither «${done}» nor «${failed}»). An intermediate state is not captured: a photo taken ` +
        'here would show the half-exported screen as if it were the result.',
    )
  }

  if (await failure.first().isVisible()) {
    // The product puts the error message in the toast description (`posture-export-view.tsx`,
    // `onError`); if it is there, it travels in the error instead of being rebuilt from a trace.
    const card = page
      .locator('[data-sonner-toast]')
      .filter({ hasText: failed })
      .first()
    const desc = card.locator('[data-description]')
    const detail =
      (await desc.count()) > 0 ? (await desc.first().innerText()).trim() : ''
    throw new Error(
      `posture-export: the export FAILED («${failed}»)${detail ? ` — ${detail}` : ''}. ` +
        'A failure is NOT photographed as a success: the scene documents a successful export.',
    )
  }

  if (!(await success.first().isVisible()))
    throw new Error(
      `posture-export: a terminal was observed that is neither «${done}» nor «${failed}» visible at ` +
        'check time. The capture does not continue without the success in view.',
    )
}
