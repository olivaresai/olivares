// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// Explicit opt-in browser Web Speech API wrapper (SpeechRecognition / webkitSpeechRecognition)
// for fast Spanish, English, and multilingual dictation when the browser supports it.

import { InvariantError } from '@/lib/api/invariant-error'

interface SpeechRecognitionAlternativeLike {
  readonly transcript: string
}

interface SpeechRecognitionResultLike {
  readonly isFinal: boolean
  readonly length: number
  [index: number]: SpeechRecognitionAlternativeLike | undefined
}

interface SpeechRecognitionEventLike extends Event {
  readonly resultIndex: number
  readonly results: {
    readonly length: number
    [index: number]: SpeechRecognitionResultLike | undefined
  }
}

interface SpeechRecognitionErrorEventLike extends Event {
  readonly error: string
  readonly message?: string
}

interface SpeechRecognitionLike {
  lang: string
  continuous: boolean
  interimResults: boolean
  onresult: ((event: SpeechRecognitionEventLike) => void) | null
  onerror: ((event: SpeechRecognitionErrorEventLike) => void) | null
  onend: (() => void) | null
  start: () => void
  stop: () => void
  abort: () => void
}

type SpeechRecognitionCtor = new () => SpeechRecognitionLike

declare global {
  interface Window {
    SpeechRecognition?: SpeechRecognitionCtor
    webkitSpeechRecognition?: SpeechRecognitionCtor
  }
}

function speechCtor(): SpeechRecognitionCtor | null {
  if (typeof window === 'undefined') return null
  const ctor = window.SpeechRecognition ?? window.webkitSpeechRecognition
  return typeof ctor === 'function' ? ctor : null
}

/** Whether this browser exposes the Web Speech API SpeechRecognition engine. */
export function supportsBrowserSpeech(): boolean {
  return speechCtor() !== null
}

const BCP47: Record<string, string> = {
  es: 'es-ES',
  en: 'en-US',
  ca: 'ca-ES',
  de: 'de-DE',
  fr: 'fr-FR',
  it: 'it-IT',
  ja: 'ja-JP',
  ko: 'ko-KR',
  pt: 'pt-PT',
  ru: 'ru-RU',
  uk: 'uk-UA',
  zh: 'zh-CN',
}

export function browserSpeechLocale(language: string): string {
  const norm = language.trim().toLowerCase()
  return BCP47[norm] ?? (norm || 'en-US')
}

export interface BrowserSpeechSession {
  stop: () => Promise<string>
  cancel: () => void
}

/** Starts an opt-in browser SpeechRecognition take, emitting live interim updates. */
export function startBrowserSpeech(
  language: string,
  callbacks: {
    onInterim?: (text: string) => void
    onInterrupt?: (error?: Error) => void
  } = {},
): BrowserSpeechSession {
  const Ctor = speechCtor()
  if (!Ctor) {
    throw new InvariantError('browser_speech_unavailable')
  }
  const recognition = new Ctor()
  recognition.lang = browserSpeechLocale(language)
  recognition.continuous = true
  recognition.interimResults = true

  let finalized = ''
  let latestInterim = ''
  let ended = false
  let stopping = false
  let pendingResolve: ((text: string) => void) | null = null
  let stopTimer: ReturnType<typeof setTimeout> | null = null

  const clearStopTimer = () => {
    if (stopTimer !== null) {
      clearTimeout(stopTimer)
      stopTimer = null
    }
  }

  const combined = () =>
    [finalized.trim(), latestInterim.trim()].filter(Boolean).join(' ').trim()

  recognition.onresult = (event) => {
    let interim = ''
    for (let i = event.resultIndex; i < event.results.length; i++) {
      const result = event.results[i]
      const text = result?.[0]?.transcript ?? ''
      if (!text) continue
      if (result?.isFinal) {
        finalized = finalized
          ? `${finalized.trimEnd()} ${text.trim()}`
          : text.trim()
      } else {
        interim = interim ? `${interim} ${text.trim()}` : text.trim()
      }
    }
    latestInterim = interim
    callbacks.onInterim?.(combined())
  }

  recognition.onerror = (event) => {
    if (ended) return
    // Normal stop/abort can emit 'aborted' or 'no-speech'; handle cleanly.
    if (
      stopping &&
      (event.error === 'aborted' || event.error === 'no-speech')
    ) {
      return
    }
    if (event.error === 'no-speech') {
      return
    }
    ended = true
    clearStopTimer()
    const err =
      event.error === 'not-allowed' || event.error === 'service-not-allowed'
        ? new DOMException(
            event.message || 'Microphone permission denied',
            'NotAllowedError',
          )
        : new Error(event.message || event.error || 'browser speech failed')
    if (pendingResolve) {
      const resolve = pendingResolve
      pendingResolve = null
      resolve(combined())
      return
    }
    callbacks.onInterrupt?.(err)
  }

  recognition.onend = () => {
    if (ended) return
    ended = true
    clearStopTimer()
    if (pendingResolve) {
      const resolve = pendingResolve
      pendingResolve = null
      resolve(combined())
      return
    }
    if (!stopping) {
      callbacks.onInterrupt?.()
    }
  }

  recognition.start()

  return {
    stop: () =>
      new Promise<string>((resolve) => {
        if (ended) return resolve(combined())
        stopping = true
        clearStopTimer()
        pendingResolve = resolve
        stopTimer = setTimeout(() => {
          stopTimer = null
          if (!ended) {
            ended = true
            try {
              recognition.abort()
            } catch {
              // already stopped
            }
          }
          if (pendingResolve) {
            const finish = pendingResolve
            pendingResolve = null
            finish(combined())
          }
        }, 2_000)
        try {
          recognition.stop()
        } catch {
          clearStopTimer()
          ended = true
          pendingResolve = null
          resolve(combined())
        }
      }),
    cancel: () => {
      clearStopTimer()
      ended = true
      stopping = true
      if (pendingResolve) {
        const finish = pendingResolve
        pendingResolve = null
        finish(combined())
      }
      recognition.onresult = null
      recognition.onerror = null
      recognition.onend = null
      try {
        recognition.abort()
      } catch {
        // already stopped
      }
    },
  }
}
