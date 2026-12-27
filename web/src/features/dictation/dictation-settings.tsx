// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// VOICE › DICTATION: the person's dictation, in one boxed list. The microphone in the
// message box, the speech model (one, in this browser: a fact, not a choice), the
// language they speak, the keys they hold to talk, and a take to try it. Nothing here
// reaches the server but the choices; the audio and its words stay in the browser.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { LoaderCircle, Mic, Square } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { Kbd } from '@/components/ui/kbd'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { formatBytes, formatDuration } from '@/lib/format'
import { chordKeys, modKeyName } from '@/lib/keybindings/model'
import { useKeyName } from '@/lib/keybindings/key-names'
import { cn } from '@/lib/utils'
import { canCapture, startCapture, type Capture } from './capture'
import { languageName, namedLanguages } from './languages'
import { checkWhisperBaseAvailable } from './model-probe'
import { loadRecognizer, transcribe } from './recognizer'
import {
  chordOfEvent,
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
import model from './whisper-model.json'
import './i18n'

/** What the model downloads to this browser once: the files the build serves. */
const MODEL_BYTES = Object.values(model.files).reduce((n, f) => n + f.size, 0)

/** Whisper reads 16 kHz samples, so a take's length is its sample count over 16 000. */
const SAMPLE_RATE = 16_000

function Row({
  title,
  hint,
  control,
  id,
}: {
  title: string
  hint: ReactNode
  control?: ReactNode
  id: string
}) {
  return (
    <BoxedListRow className="flex-wrap justify-between gap-y-2">
      {/* The words keep 12rem before the choice goes below them, and a choice wider than the
          row wraps inside it: on a phone the speech model's last option was cut off. */}
      <div className="min-w-0 flex-[1_1_12rem]">
        <p id={id} className="text-body font-medium">
          {title}
        </p>
        <p id={`${id}-hint`} className="text-caption text-text-2">
          {hint}
        </p>
      </div>
      {control ? <div className="max-w-full shrink-0">{control}</div> : null}
    </BoxedListRow>
  )
}

export function DictationSettings({
  heading = true,
}: {
  heading?: boolean
} = {}) {
  const { t, i18n } = useTranslation('dictation')
  const settings = useDictationSettings()
  const consoleLanguage = i18n.resolvedLanguage ?? 'en'
  const languages = namedLanguages()
  const browserSpeechSupported = supportsBrowserSpeech()
  const [baseAvailable, setBaseAvailable] = useState<boolean | null>(null)
  useEffect(() => {
    let active = true
    void checkWhisperBaseAvailable().then((ok) => {
      if (active) setBaseAvailable(ok)
    })
    return () => {
      active = false
    }
  }, [])
  const modelHint =
    settings.engine === 'browser' && browserSpeechSupported
      ? t('settings.engineBrowserHint')
      : settings.engine === 'whisper-base'
        ? baseAvailable === false
          ? t('settings.engineBaseMissing')
          : t('settings.engineBaseHint')
        : t('settings.modelHint', { size: formatBytes(MODEL_BYTES) })
  const engineOptions: {
    id: DictationEngine
    label: string
    disabled?: boolean
  }[] = [
    { id: 'whisper-tiny', label: t('settings.engineTiny') },
    {
      id: 'whisper-base',
      label: t('settings.engineBase'),
      disabled: baseAvailable === false,
    },
    ...(browserSpeechSupported
      ? [{ id: 'browser' as const, label: t('settings.engineBrowser') }]
      : []),
  ]
  return (
    <div className="flex max-w-[760px] flex-col gap-6">
      <p className="text-body text-text-2">{t('settings.lead')}</p>
      <section
        className="flex flex-col gap-2"
        aria-labelledby={heading ? 'dictation-heading' : undefined}
        aria-label={heading ? undefined : t('settings.heading')}
      >
        {heading ? (
          <h2 id="dictation-heading" className="text-body font-semibold">
            {t('settings.heading')}
          </h2>
        ) : null}
        <BoxedList>
          <Row
            id="dictation-enabled"
            title={t('settings.enabled')}
            hint={t('settings.enabledHint')}
            control={
              <Switch
                aria-labelledby="dictation-enabled"
                aria-describedby="dictation-enabled-hint"
                checked={settings.enabled}
                onCheckedChange={settings.setEnabled}
                offlineOk
              />
            }
          />
          <Row
            id="dictation-model"
            title={t('settings.model')}
            hint={modelHint}
            control={
              <div
                role="radiogroup"
                aria-labelledby="dictation-model"
                className="inline-flex flex-wrap items-center gap-1 rounded-md border border-line bg-surface p-0.5"
              >
                {engineOptions.map((opt) => {
                  const selected = settings.engine === opt.id
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      disabled={opt.disabled}
                      onClick={() => settings.setEngine(opt.id)}
                      className={cn(
                        'rounded-sm px-2.5 py-1 text-caption transition-colors outline-none focus-ring',
                        selected
                          ? 'bg-raised font-medium text-text shadow-2xs'
                          : 'text-text-2 hover:text-text',
                        opt.disabled && 'cursor-not-allowed opacity-50',
                      )}
                    >
                      {opt.label}
                    </button>
                  )
                })}
              </div>
            }
          />
          <Row
            id="dictation-language"
            title={t('settings.language')}
            hint={t('settings.languageHint')}
            control={
              <Select
                value={settings.language || 'console'}
                onValueChange={(v) =>
                  settings.setLanguage(v === 'console' ? '' : v)
                }
              >
                <SelectTrigger
                  className="w-56 max-w-full"
                  aria-labelledby="dictation-language"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="console">
                    {t('settings.sameAsConsole', {
                      language: languageName(consoleLanguage),
                    })}
                  </SelectItem>
                  {languages.map((l) => (
                    <SelectItem key={l.code} value={l.code}>
                      {l.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            }
          />
          <HoldToTalkRow />
        </BoxedList>
      </section>
      <TryIt
        language={dictationLanguage(settings.language, consoleLanguage)}
        engine={settings.engine}
      />
    </div>
  )
}

function HoldToTalkRow() {
  const { t } = useTranslation('dictation')
  const keyName = useKeyName()
  const { holdKeys, setHoldKeys } = useDictationSettings()
  const [recording, setRecording] = useState(false)
  const [invalid, setInvalid] = useState(false)
  const button = useRef<HTMLButtonElement>(null)

  // While recording, the next chord pressed is the choice; Esc leaves it as it was.
  useEffect(() => {
    if (!recording) return
    const onKey = (event: KeyboardEvent) => {
      event.preventDefault()
      event.stopPropagation()
      if (event.key === 'Escape') {
        setRecording(false)
        return
      }
      const keys = chordOfEvent(event)
      if (!keys) return
      if (!holdKeyChord(keys)) {
        setInvalid(true)
        return
      }
      setInvalid(false)
      setHoldKeys(keys)
      setRecording(false)
    }
    document.addEventListener('keydown', onKey, true)
    return () => document.removeEventListener('keydown', onKey, true)
  }, [recording, setHoldKeys])

  const keys = holdKeys ? chordKeys(holdKeys) : []
  return (
    <Row
      id="dictation-hold"
      title={t('settings.hold')}
      hint={
        recording ? (
          <span role="status">
            {invalid
              ? t('settings.holdInvalid', { mod: modKeyName() })
              : t('settings.holdListening')}
          </span>
        ) : holdKeys ? (
          t('settings.holdHint')
        ) : (
          t('settings.holdNone')
        )
      }
      control={
        <div className="flex flex-wrap items-center gap-2">
          {keys.length && !recording ? (
            <span
              className="flex items-center gap-1"
              aria-label={keys.join('+')}
            >
              {keys.map((k, i) => (
                <Kbd key={i}>{keyName(k)}</Kbd>
              ))}
            </span>
          ) : null}
          <Button
            ref={button}
            size="sm"
            variant="secondary"
            aria-pressed={recording}
            onClick={() => {
              setInvalid(false)
              setRecording((r) => !r)
            }}
            offlineOk
          >
            {recording
              ? t('settings.holdCancel')
              : holdKeys
                ? t('settings.holdChange')
                : t('settings.holdChoose')}
          </Button>
          {holdKeys && !recording ? (
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                setHoldKeys('')
                button.current?.focus()
              }}
              offlineOk
            >
              {t('settings.holdRemove')}
            </Button>
          ) : null}
        </div>
      }
    />
  )
}

type TryPhase = 'idle' | 'loading' | 'listening' | 'transcribing'

/** One take, transcribed as the composer would: what it heard, and how long it took. */
function TryIt({
  language,
  engine,
}: {
  language: string
  engine: DictationEngine
}) {
  const { t } = useTranslation('dictation')
  const [phase, setPhase] = useState<TryPhase>('idle')
  const [result, setResult] = useState<{
    text: string
    seconds: number
    tookMs: number
  } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const take = useRef<Capture | null>(null)
  const speech = useRef<BrowserSpeechSession | null>(null)
  const beganListening = useRef(0)
  useEffect(
    () => () => {
      take.current?.cancel()
      speech.current?.cancel()
    },
    [],
  )
  const useBrowser = engine === 'browser' && supportsBrowserSpeech()
  const able = useBrowser ? true : canCapture()

  async function start() {
    setError(null)
    if (useBrowser) {
      try {
        beganListening.current = performance.now()
        speech.current = startBrowserSpeech(language, {
          onInterrupt: (e) => {
            if (e) {
              speech.current = null
              setPhase('idle')
              setError(
                e instanceof DOMException && e.name === 'NotAllowedError'
                  ? t('blocked')
                  : t('failed'),
              )
            }
          },
        })
        setPhase('listening')
      } catch (e) {
        setPhase('idle')
        setError(
          e instanceof DOMException && e.name === 'NotAllowedError'
            ? t('blocked')
            : t('failed'),
        )
      }
      return
    }
    setPhase('loading')
    try {
      if (engine === 'whisper-base') await loadRecognizer('whisper-base')
      else await loadRecognizer()
      take.current = await startCapture((e) => {
        if (e) {
          take.current = null
          setPhase('idle')
          setError(t('failed'))
        }
      })
      setPhase('listening')
    } catch (e) {
      setPhase('idle')
      setError(
        e instanceof DOMException && e.name === 'NotAllowedError'
          ? t('blocked')
          : t('failed'),
      )
    }
  }

  async function stop() {
    const activeSpeech = speech.current
    if (activeSpeech) {
      speech.current = null
      setPhase('transcribing')
      try {
        const began = performance.now()
        const text = (await activeSpeech.stop()).trim()
        const seconds = Math.max(0.1, (began - beganListening.current) / 1000)
        setResult({ text, seconds, tookMs: performance.now() - began })
      } catch {
        setError(t('failed'))
      } finally {
        setPhase('idle')
      }
      return
    }
    const current = take.current
    take.current = null
    if (!current) return
    setPhase('transcribing')
    try {
      const audio = await current.stop()
      const seconds = audio.length / SAMPLE_RATE
      const began = performance.now()
      const text = (
        engine === 'whisper-base'
          ? await transcribe(audio, language, 'whisper-base')
          : await transcribe(audio, language)
      ).trim()
      setResult({ text, seconds, tookMs: performance.now() - began })
    } catch {
      setError(t('failed'))
    } finally {
      setPhase('idle')
    }
  }

  const busy = phase === 'loading' || phase === 'transcribing'
  return (
    <section className="flex flex-col gap-2" aria-labelledby="dictation-try">
      <h2 id="dictation-try" className="text-body font-semibold">
        {t('settings.test')}
      </h2>
      <BoxedList>
        <BoxedListRow className="gap-4">
          <Button
            size="icon"
            variant={phase === 'listening' ? 'secondary' : 'ghost'}
            aria-label={
              phase === 'listening'
                ? t('settings.testStop')
                : t('settings.testStart')
            }
            aria-pressed={phase === 'listening'}
            aria-busy={busy}
            disabled={!able || busy}
            onClick={() => void (phase === 'listening' ? stop() : start())}
            offlineOk
          >
            {busy ? (
              <LoaderCircle className="animate-spin motion-reduce:animate-none" />
            ) : phase === 'listening' ? (
              <Square className="fill-current" />
            ) : (
              <Mic />
            )}
          </Button>
          <div className="min-w-0 flex-1" role="status">
            {!able ? (
              <p className="text-caption text-text-2">
                {t('settings.testUnavailable')}
              </p>
            ) : phase !== 'idle' ? (
              <p className="text-caption text-text-2">{t(phase)}</p>
            ) : error ? (
              <p className="text-caption text-bad">{error}</p>
            ) : result ? (
              <>
                <p className="text-body font-medium break-words">
                  {result.text
                    ? t('settings.testHeard', { text: result.text })
                    : t('nothing')}
                </p>
                <p className="text-caption text-text-2 tabular-nums">
                  {t('settings.testResult', {
                    audio: formatDuration(result.seconds * 1000),
                    took: formatDuration(result.tookMs),
                  })}
                </p>
              </>
            ) : (
              <p className="text-caption text-text-2">
                {t('settings.testHint')}
              </p>
            )}
          </div>
        </BoxedListRow>
      </BoxedList>
    </section>
  )
}
