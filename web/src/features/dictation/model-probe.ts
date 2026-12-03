// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// Same-origin availability check for the optional higher-accuracy local whisper-base bundle.

import { fetchVoiceAsset } from './voice-asset'

export const WHISPER_BASE_CONFIG_URL = '/assets/voice/whisper-base/config.json'

let cachedProbe: Promise<boolean> | null = null

/** Probes whether `/assets/voice/whisper-base/config.json` is served as JSON from this node. */
export function checkWhisperBaseAvailable(): Promise<boolean> {
  if (typeof fetch !== 'function') return Promise.resolve(false)
  cachedProbe ??= fetchVoiceAsset(WHISPER_BASE_CONFIG_URL, { method: 'HEAD' })
    .then((res) => {
      if (!res.ok) return false
      const ct = res.headers.get('content-type') ?? ''
      return ct.includes('json') || ct === ''
    })
    .catch(() => false)
  return cachedProbe
}

export function resetWhisperBaseProbe(): void {
  cachedProbe = null
}
