// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// A PERSON'S DICTATION CHOICES (Voice › Dictation): whether the composer shows the
// microphone, the language they speak, and the keys they hold to talk. They are the
// person's own and follow them to every browser, as their other console preferences do
// (the server keeps them under `olivares.dictation`, never the audio or the words).
import { create } from 'zustand'
import { createJSONStorage, persist } from 'zustand/middleware'
import { parseChord } from '@/lib/keybindings/model'
import { preferenceStorage } from '@/lib/preference-storage'
import { WHISPER_LANGUAGES } from './languages'

export type DictationEngine = 'whisper-tiny' | 'whisper-base' | 'browser'

export const DICTATION_ENGINES: readonly DictationEngine[] = [
  'whisper-tiny',
  'whisper-base',
  'browser',
]

export interface DictationSettings {
  /** The composer shows the microphone beside Send. */
  enabled: boolean
  /** The language spoken, as Whisper names it; '' is the console's own language. */
  language: string
  /** The keys held to talk (`Mod+Shift+Space`); '' when the person chose none. */
  holdKeys: string
  /** Speech recognition engine: local whisper-tiny (default), local whisper-base, or opt-in browser Web Speech API. */
  engine: DictationEngine
  setEnabled: (enabled: boolean) => void
  setLanguage: (language: string) => void
  setHoldKeys: (keys: string) => void
  setEngine: (engine: DictationEngine) => void
}

export const DICTATION_DEFAULTS = {
  enabled: true,
  language: '',
  holdKeys: '',
  engine: 'whisper-tiny' as DictationEngine,
}

export const useDictationSettings = create<DictationSettings>()(
  persist(
    (set) => ({
      ...DICTATION_DEFAULTS,
      setEnabled: (enabled) => set({ enabled }),
      setLanguage: (language) =>
        set({ language: WHISPER_LANGUAGES.includes(language) ? language : '' }),
      setHoldKeys: (holdKeys) =>
        set({ holdKeys: holdKeyChord(holdKeys) ? holdKeys : '' }),
      setEngine: (engine) =>
        set({
          engine: DICTATION_ENGINES.includes(engine) ? engine : 'whisper-tiny',
        }),
    }),
    {
      name: 'olivares.dictation',
      storage: createJSONStorage(() => preferenceStorage),
      // A stored blob is untrusted: anything but a known value is the default.
      merge: (persisted, current) => {
        const saved = (persisted ?? {}) as Partial<DictationSettings>
        return {
          ...current,
          enabled: saved.enabled !== false,
          language:
            typeof saved.language === 'string' &&
            WHISPER_LANGUAGES.includes(saved.language)
              ? saved.language
              : '',
          holdKeys:
            typeof saved.holdKeys === 'string' && holdKeyChord(saved.holdKeys)
              ? saved.holdKeys
              : '',
          engine:
            typeof saved.engine === 'string' &&
            DICTATION_ENGINES.includes(saved.engine as DictationEngine)
              ? (saved.engine as DictationEngine)
              : 'whisper-tiny',
        }
      },
    },
  ),
)

/** The language a take is transcribed in: the chosen one, or the console's. */
export function dictationLanguage(chosen: string, consoleLanguage: string) {
  return chosen || consoleLanguage || 'en'
}

/** The chord of a hold-to-talk choice, or null. A hold key needs a modifier (or is a
 * function key), so holding it never types into the field. */
export function holdKeyChord(keys: string) {
  const chord = parseChord(keys)
  if (!chord) return null
  if (chord.mod || chord.alt) return chord
  return /^F([1-9]|1[0-9]|2[0-4])$/.test(chord.key) ? chord : null
}

const MODIFIER_KEYS = new Set(['Control', 'Meta', 'Shift', 'Alt', 'AltGraph'])

/** The chord a key press names, in the keybindings' spelling (`Mod+Shift+Space`), or null
 * while only modifiers are down. */
export function chordOfEvent(event: {
  key: string
  ctrlKey: boolean
  metaKey: boolean
  shiftKey: boolean
  altKey: boolean
}): string | null {
  if (MODIFIER_KEYS.has(event.key)) return null
  const key =
    event.key === ' '
      ? 'Space'
      : event.key.length === 1
        ? event.key.toLowerCase()
        : event.key
  return [
    event.ctrlKey || event.metaKey ? 'Mod' : '',
    event.shiftKey ? 'Shift' : '',
    event.altKey ? 'Alt' : '',
    key,
  ]
    .filter(Boolean)
    .join('+')
}
