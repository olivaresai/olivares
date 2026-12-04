// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { startBrowserSpeech } from './web-speech'

let instance: FakeSpeechRecognition

class FakeSpeechRecognition {
  lang = ''
  continuous = false
  interimResults = false
  onresult: ((event: unknown) => void) | null = null
  onerror: ((event: unknown) => void) | null = null
  onend: (() => void) | null = null
  start = vi.fn()
  stop = vi.fn()
  abort = vi.fn()

  constructor() {
    // eslint-disable-next-line @typescript-eslint/no-this-alias -- test controls the instance created by startBrowserSpeech
    instance = this
  }
}

describe('startBrowserSpeech', () => {
  beforeEach(() => {
    vi.stubGlobal('SpeechRecognition', FakeSpeechRecognition)
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('resolves a pending stop() when cancel() is called before onend', async () => {
    const session = startBrowserSpeech('es')
    instance.onresult?.({
      resultIndex: 0,
      results: {
        length: 1,
        0: { isFinal: false, length: 1, 0: { transcript: 'hola equipo' } },
      },
    })
    const stopped = session.stop()
    session.cancel()
    await expect(stopped).resolves.toBe('hola equipo')
    expect(instance.abort).toHaveBeenCalledOnce()
  })

  it('resolves stop() after the 2s fallback timeout when SpeechRecognition.stop() never fires onend', async () => {
    vi.useFakeTimers()
    const session = startBrowserSpeech('en')
    instance.onresult?.({
      resultIndex: 0,
      results: {
        length: 1,
        0: { isFinal: true, length: 1, 0: { transcript: 'ship release' } },
      },
    })
    const stopped = session.stop()
    expect(instance.stop).toHaveBeenCalledOnce()
    await vi.advanceTimersByTimeAsync(2_000)
    await expect(stopped).resolves.toBe('ship release')
    expect(instance.abort).toHaveBeenCalledOnce()
  })
})
