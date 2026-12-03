// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// The languages the speech model transcribes: Whisper's own codes, in the order of its
// tokenizer (openai/whisper, tokenizer.py). The person picks one by its name in their own
// language (Intl.DisplayNames), so no list of names is kept here.
import { currentLocale } from '@/lib/i18n'

export const WHISPER_LANGUAGES: readonly string[] = [
  'en',
  'zh',
  'de',
  'es',
  'ru',
  'ko',
  'fr',
  'ja',
  'pt',
  'tr',
  'pl',
  'ca',
  'nl',
  'ar',
  'sv',
  'it',
  'id',
  'hi',
  'fi',
  'vi',
  'he',
  'uk',
  'el',
  'ms',
  'cs',
  'ro',
  'da',
  'hu',
  'ta',
  'no',
  'th',
  'ur',
  'hr',
  'bg',
  'lt',
  'la',
  'mi',
  'ml',
  'cy',
  'sk',
  'te',
  'fa',
  'lv',
  'bn',
  'sr',
  'az',
  'sl',
  'kn',
  'et',
  'mk',
  'br',
  'eu',
  'is',
  'hy',
  'ne',
  'mn',
  'bs',
  'kk',
  'sq',
  'sw',
  'gl',
  'mr',
  'pa',
  'si',
  'km',
  'sn',
  'yo',
  'so',
  'af',
  'oc',
  'ka',
  'be',
  'tg',
  'sd',
  'gu',
  'am',
  'yi',
  'lo',
  'uz',
  'fo',
  'ht',
  'ps',
  'tk',
  'nn',
  'mt',
  'sa',
  'lb',
  'my',
  'bo',
  'tl',
  'mg',
  'as',
  'tt',
  'haw',
  'ln',
  'ha',
  'ba',
  'jw',
  'su',
]

/** Whisper writes Javanese `jw`; the language's own code, which Intl names, is `jv`. */
const DISPLAY_CODE: Readonly<Record<string, string>> = { jw: 'jv' }

/** A language's name in the console's language, or its code where the browser has none. */
export function languageName(code: string): string {
  try {
    return (
      new Intl.DisplayNames(currentLocale(), { type: 'language' }).of(
        DISPLAY_CODE[code] ?? code,
      ) ?? code
    )
  } catch {
    return code
  }
}

/** Every language with its name, in the reader's alphabetical order. */
export function namedLanguages(): { code: string; name: string }[] {
  return WHISPER_LANGUAGES.map((code) => ({
    code,
    name: languageName(code),
  })).sort((a, b) => a.name.localeCompare(b.name, currentLocale()))
}
