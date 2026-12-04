// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// The dictation feature's one read of its own same-origin files under /assets/voice/: the
// in-browser speech runtime the worker caches, and the availability check of an optional model
// bundle. Neither reads an API answer.

/** Fetches one dictation file, with the arguments given and nothing added. */
export function fetchVoiceAsset(
  ...request: [url: string, init?: RequestInit]
): Promise<Response> {
  return fetch(...request)
}
