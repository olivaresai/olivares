// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// THE COMPOSER'S MICROPHONE. Press to dictate, press again (or Esc) to stop; the words land
// in the field for the person to read and send. Recognition runs in this browser, so the
// voice reaches nobody, the session's provider included. A browser that cannot record, or
// that has blocked the microphone, shows no button at all.
import { ChevronDown, LoaderCircle, Mic, Square } from 'lucide-react'
import { useEffect, useId, useRef, useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { toast } from '@/components/ui/toaster'
import { chordMatches, parseChord } from '@/lib/keybindings/model'
import { cn } from '@/lib/utils'
import { canCapture, startCapture, type Capture } from './capture'
import { languageName, namedLanguages } from './languages'
import { checkWhisperBaseAvailable } from './model-probe'
import { loadRecognizer, transcribe } from './recognizer'
import {
  dictationLanguage,
  holdKeyChord,
  useDictationSettings,
  type DictationEngine,
} from './settings'
import {
  startBrowserSpeech,
  supportsBrowserSpeech,
  type BrowserSpeechSession,
} from './web-speech'
import './i18n'

type Phase =
  'idle' | 'loading' | 'listening' | 'transcribing' | 'error' | 'blocked'

/** What the live region says in each phase; the outcomes are toasts, which speak too. */
const SPOKEN: Partial<Record<Phase, string>> = {
  loading: 'loading',
  listening: 'listening',
  transcribing: 'transcribing',
}

function formatElapsed(seconds: number): string {
  const mins = Math.floor(seconds / 60)
  const secs = seconds % 60
  return `${mins}:${secs < 10 ? '0' : ''}${secs}`
}

const WAVE_WEIGHTS = [0.45, 0.95, 0.7, 0.55] as const

export function DictateButton({
  disabled = false,
  field,
  onText,
}: {
  disabled?: boolean
  /** The field the words go to; it takes the focus back when dictation ends or hides. */
  field?: RefObject<HTMLTextAreaElement | null>
  onText: (text: string) => void
}) {
  const { t, i18n } = useTranslation('dictation')
  // The person's choices (Voice › Dictation or composer popover): microphone visibility,
  // spoken language, hold-to-talk chord, and recognition engine.
  const {
    enabled,
    language: chosen,
    holdKeys,
    engine,
    setLanguage,
    setEngine,
  } = useDictationSettings()
  const [phase, setPhase] = useState<Phase>(() =>
    canCapture() || supportsBrowserSpeech() ? 'idle' : 'blocked',
  )
  const [level, setLevel] = useState(0)
  const [elapsedSec, setElapsedSec] = useState(0)
  const [interim, setInterim] = useState('')
  const [optionsOpen, setOptionsOpen] = useState(false)
  const [baseAvailable, setBaseAvailable] = useState<boolean | null>(null)
  const langSelectId = useId()

  const capture = useRef<Capture | null>(null)
  const speech = useRef<BrowserSpeechSession | null>(null)
  const activeEngine = useRef<DictationEngine>('whisper-tiny')
  const mounted = useRef(true)
  const button = useRef<HTMLButtonElement>(null)
  // A take started by holding the keys: 'held' while they are down, 'released' once let
  // go before the microphone was open (it stops as soon as it opens).
  const hold = useRef<'none' | 'held' | 'released'>('none')

  // Probe local whisper-base bundle only when the person opens dictation options.
  useEffect(() => {
    if (!optionsOpen || baseAvailable !== null) return
    let active = true
    void checkWhisperBaseAvailable().then((ok) => {
      if (active) setBaseAvailable(ok)
    })
    return () => {
      active = false
    }
  }, [optionsOpen, baseAvailable])

  // Elapsed take clock while listening.
  useEffect(() => {
    if (phase !== 'listening') return
    const startedAt = Date.now()
    const timer = setInterval(() => {
      setElapsedSec(Math.floor((Date.now() - startedAt) / 1000))
    }, 500)
    return () => clearInterval(timer)
  }, [phase])

  // A microphone the browser has already blocked hides the button, and comes back with it.
  useEffect(() => {
    let status: PermissionStatus | null = null
    let live = true
    navigator.permissions?.query({ name: 'microphone' as PermissionName }).then(
      (answer) => {
        if (!live) return
        status = answer
        const apply = () => {
          if (
            answer.state === 'denied' &&
            field?.current &&
            button.current === document.activeElement
          )
            field.current.focus()
          setPhase((now) =>
            answer.state === 'denied'
              ? 'blocked'
              : now === 'blocked' && (canCapture() || supportsBrowserSpeech())
                ? 'idle'
                : now,
          )
        }
        apply()
        answer.onchange = apply
      },
      // Some browsers cannot be asked about the microphone; the first press asks instead.
      () => undefined,
    )
    return () => {
      live = false
      if (status) status.onchange = null
    }
  }, [field])

  // Leaving the composer drops the take and frees the microphone, even mid-press.
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      capture.current?.cancel()
      capture.current = null
      speech.current?.cancel()
      speech.current = null
    }
  }, [])

  function fail(error: unknown) {
    setInterim('')
    setPhase('error')
    toast.error(t('failed'), {
      description: error instanceof Error ? error.message : String(error),
    })
  }

  // The model loads first (for local Whisper), then the browser opens the microphone:
  // it is never live while the button still says it is loading.
  async function start() {
    const language = dictationLanguage(chosen, i18n.resolvedLanguage ?? 'en')
    const chosenEngine: DictationEngine =
      engine === 'browser' && supportsBrowserSpeech()
        ? 'browser'
        : engine === 'whisper-base'
          ? 'whisper-base'
          : 'whisper-tiny'
    activeEngine.current = chosenEngine
    setInterim('')
    setElapsedSec(0)
    setLevel(0)

    if (chosenEngine === 'browser') {
      try {
        const session = startBrowserSpeech(language, {
          onInterim: (text) => {
            if (mounted.current) setInterim(text)
          },
          onInterrupt: (error) => {
            if (speech.current !== session) return
            if (!error) return void stopRef.current()
            speech.current = null
            if (
              error instanceof DOMException &&
              error.name === 'NotAllowedError'
            ) {
              setPhase('idle')
              toast.error(t('blocked'))
              return
            }
            fail(error)
          },
        })
        if (!mounted.current) return session.cancel()
        speech.current = session
        setPhase('listening')
        if (hold.current === 'released') void stopRef.current()
      } catch (error) {
        hold.current = 'none'
        if (!mounted.current) return
        if (error instanceof DOMException && error.name === 'NotAllowedError') {
          setPhase('idle')
          toast.error(t('blocked'))
          return
        }
        fail(error)
      }
      return
    }

    setPhase('loading')
    let take: Capture
    try {
      if (chosenEngine === 'whisper-base') await loadRecognizer('whisper-base')
      else await loadRecognizer()
      if (!mounted.current) return
      take = await startCapture(
        (error) => {
          // The browser ended this take: a failure is said, an ended microphone is heard out.
          if (capture.current !== take) return
          if (!error) return void stopRef.current()
          capture.current = null
          fail(error)
        },
        (nextLevel) => {
          if (mounted.current) setLevel(nextLevel)
        },
      )
    } catch (error) {
      hold.current = 'none'
      if (!mounted.current) return
      // A refused or dismissed prompt: the button stays, and hides once the browser
      // records the microphone as blocked (the permission watch above).
      if (error instanceof DOMException && error.name === 'NotAllowedError') {
        setPhase('idle')
        toast.error(t('blocked'))
        return
      }
      return fail(error)
    }
    if (!mounted.current) return take.cancel()
    capture.current = take
    setPhase('listening')
    if (hold.current === 'released') void stopRef.current()
  }

  async function stop() {
    hold.current = 'none'
    const activeSpeech = speech.current
    if (activeSpeech) {
      speech.current = null
      setPhase('transcribing')
      try {
        const text = (await activeSpeech.stop()).trim()
        if (!mounted.current) return
        setInterim('')
        setPhase('idle')
        field?.current?.focus()
        if (text) onText(text)
        else toast.info(t('nothing'))
      } catch (error) {
        if (mounted.current) fail(error)
      }
      return
    }

    const take = capture.current
    capture.current = null
    if (!take) return
    setPhase('transcribing')
    try {
      // The language the person chose, or the console's, which Whisper supports too.
      const language = dictationLanguage(chosen, i18n.resolvedLanguage ?? 'en')
      const audio = await take.stop()
      if (!mounted.current) return
      const text = (
        activeEngine.current === 'whisper-base'
          ? await transcribe(audio, language, 'whisper-base')
          : await transcribe(audio, language)
      ).trim()
      if (!mounted.current) return
      setPhase('idle')
      field?.current?.focus()
      if (text) onText(text)
      else toast.info(t('nothing'))
    } catch (error) {
      if (mounted.current) fail(error)
    }
  }

  // Esc stops a take from anywhere on the page, the field included, unless a control
  // already used it (a menu closing, an input method cancelling a composition).
  const stopRef = useRef(stop)
  useEffect(() => {
    stopRef.current = stop
  })
  useEffect(() => {
    if (phase !== 'listening') return
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing)
        return
      event.preventDefault()
      void stopRef.current()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [phase])

  // Holding the person's keys talks while they are down: from the message field, or from
  // nowhere in particular; never from another field, a terminal or a dialog's control.
  const startRef = useRef(start)
  useEffect(() => {
    startRef.current = start
  })
  const live = phase === 'idle' || phase === 'listening' || phase === 'loading'
  useEffect(() => {
    const chord = holdKeyChord(holdKeys)
    if (!enabled || disabled || !chord || !live) return
    const mine = (target: EventTarget | null) =>
      target === field?.current ||
      target === document.body ||
      target === button.current
    const onDown = (event: KeyboardEvent) => {
      if (!chordMatches(chord, event) || !mine(event.target)) return
      event.preventDefault()
      if (event.repeat || hold.current === 'held') return
      hold.current = 'held'
      if (!capture.current && !speech.current) void startRef.current()
    }
    const released = parseChord(holdKeys)
    const onUp = (event: KeyboardEvent) => {
      if (hold.current !== 'held' || !released) return
      const key = event.key === ' ' ? ' ' : event.key.toLowerCase()
      const part =
        key === released.key.toLowerCase() ||
        (released.mod && (event.key === 'Control' || event.key === 'Meta')) ||
        (released.shift && event.key === 'Shift') ||
        (released.alt && event.key === 'Alt')
      if (!part) return
      hold.current = 'released'
      if (capture.current || speech.current) void stopRef.current()
    }
    document.addEventListener('keydown', onDown)
    document.addEventListener('keyup', onUp)
    return () => {
      document.removeEventListener('keydown', onDown)
      document.removeEventListener('keyup', onUp)
    }
  }, [enabled, disabled, holdKeys, live, field])

  if (phase === 'blocked' || !enabled) return null

  const listening = phase === 'listening'
  const busy = phase === 'loading' || phase === 'transcribing'
  const spoken = SPOKEN[phase]
  const browserSpeechSupported = supportsBrowserSpeech()
  const consoleLanguage = i18n.resolvedLanguage ?? 'en'
  const languages = namedLanguages()

  return (
    <span className="inline-flex items-center">
      <Button
        ref={button}
        type="button"
        variant={listening ? 'secondary' : 'ghost'}
        // Flat like the composer's pickers, of the shared small size.
        size="sm"
        className={cn(listening && 'gap-1.5 text-danger')}
        aria-label={t('dictate')}
        aria-pressed={listening}
        aria-busy={busy}
        title={
          disabled && !listening
            ? t('unavailable')
            : phase === 'error'
              ? t('failed')
              : spoken
                ? t(spoken)
                : engine === 'browser' && browserSpeechSupported
                  ? t('hintBrowser')
                  : t('hint')
        }
        disabled={disabled && !listening}
        onClick={() => {
          if (listening) void stop()
          else if (!busy) void start()
        }}
        data-testid="composer-dictate"
        offlineOk
      >
        {busy ? (
          <LoaderCircle className="animate-spin motion-reduce:animate-none" />
        ) : listening ? (
          <>
            <Square className="size-3.5 fill-current" aria-hidden />
            <span
              aria-hidden
              data-testid="dictation-waveform"
              className="inline-flex h-3.5 items-center gap-0.5"
            >
              {WAVE_WEIGHTS.map((weight, idx) => {
                const pct = Math.round(
                  25 + Math.min(1, Math.max(0.15, level) * weight) * 75,
                )
                return (
                  <span
                    key={idx}
                    className="w-0.5 rounded-full bg-current transition-[height] duration-75 motion-reduce:transition-none"
                    style={{ height: `${pct}%` }}
                  />
                )
              })}
            </span>
            <span
              data-testid="dictation-timer"
              className="text-caption tabular-nums"
            >
              {formatElapsed(elapsedSec)}
            </span>
          </>
        ) : (
          <Mic />
        )}
      </Button>
      {listening && interim ? (
        <span
          data-testid="dictation-interim"
          className="ml-1.5 max-w-44 truncate text-caption text-text-2"
        >
          {interim}
        </span>
      ) : null}
      {!listening && !busy ? (
        <Popover open={optionsOpen} onOpenChange={setOptionsOpen}>
          <PopoverTrigger asChild>
            <button
              type="button"
              className="-ml-1 inline-flex h-7 w-5 shrink-0 items-center justify-center rounded-ctl text-text-3 transition-colors outline-none hover:bg-hover hover:text-text focus-ring disabled:pointer-events-none disabled:opacity-45"
              aria-label={t('options')}
              title={t('options')}
              disabled={disabled}
              data-testid="dictation-options-trigger"
            >
              <ChevronDown aria-hidden className="size-3" />
            </button>
          </PopoverTrigger>
          <PopoverContent
            side="top"
            align="start"
            className="w-72 max-w-[calc(100vw-2rem)]"
          >
            <div className="flex flex-col gap-3">
              <div className="flex flex-col gap-1.5">
                <p className="text-overline font-medium text-text-2">
                  {t('settings.engine')}
                </p>
                <div
                  role="radiogroup"
                  aria-label={t('settings.engine')}
                  className="flex flex-col gap-1"
                >
                  {(
                    [
                      {
                        id: 'whisper-tiny' as const,
                        label: t('settings.engineTiny'),
                        desc: t('settings.engineTinyHint'),
                        disabled: false,
                      },
                      {
                        id: 'whisper-base' as const,
                        label: t('settings.engineBase'),
                        desc:
                          baseAvailable === false
                            ? t('settings.engineBaseMissing')
                            : t('settings.engineBaseHint'),
                        disabled: baseAvailable === false,
                      },
                      ...(browserSpeechSupported
                        ? [
                            {
                              id: 'browser' as const,
                              label: t('settings.engineBrowser'),
                              desc: t('settings.engineBrowserHint'),
                              disabled: false,
                            },
                          ]
                        : []),
                    ] as const
                  ).map((opt) => {
                    const selected = engine === opt.id
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        disabled={opt.disabled}
                        onClick={() => setEngine(opt.id)}
                        className={cn(
                          'flex flex-col rounded-md border px-2.5 py-1.5 text-left transition-colors outline-none focus-ring',
                          selected
                            ? 'border-line-strong bg-surface text-text'
                            : 'border-transparent hover:bg-hover text-text-2',
                          opt.disabled && 'cursor-not-allowed opacity-55',
                        )}
                      >
                        <span className="text-caption font-medium text-text">
                          {opt.label}
                        </span>
                        <span className="text-overline font-normal text-text-3">
                          {opt.desc}
                        </span>
                      </button>
                    )
                  })}
                </div>
              </div>
              <div className="flex flex-col gap-1 border-t border-line pt-2.5">
                <label
                  htmlFor={langSelectId}
                  className="text-overline font-medium text-text-2"
                >
                  {t('settings.language')}
                </label>
                <select
                  id={langSelectId}
                  value={chosen}
                  onChange={(e) => setLanguage(e.target.value)}
                  className="h-8 w-full rounded-md border border-ctl-border bg-raised px-2 text-caption text-text outline-none focus-ring"
                >
                  <option value="">
                    {t('settings.sameAsConsole', {
                      language: languageName(consoleLanguage),
                    })}
                  </option>
                  {languages.map((l) => (
                    <option key={l.code} value={l.code}>
                      {l.name}
                    </option>
                  ))}
                </select>
              </div>
            </div>
          </PopoverContent>
        </Popover>
      ) : null}
      <span role="status" className="sr-only">
        {spoken ? t(spoken) : ''}
      </span>
    </span>
  )
}
