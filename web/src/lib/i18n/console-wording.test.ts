// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it } from 'vitest'
import head from '../../../index.html?raw'
import worker from '../../../public/sw.js?raw'
import push from '@/features/settings/web-push.ts?raw'

const files = import.meta.glob(
  ['@/features/**/i18n/*.json', '@/lib/i18n/locales/**/*.json'],
  { eager: true, import: 'default' },
) as Record<string, unknown>

// prettier-ignore
const planePattern = 'control[ -]plane|plan de contrôle|plano de controlo|Steuerungsebene|控制平面|コントロールプレーン|컨트롤 플레인|площин(?:[аиу]|ою) керування|плоскость управления|уровня управления|управляющую плоскость|Kontrollebene|plano de control|제어 플레인' // language-data: translated server terminology
const plane = new RegExp(planePattern, 'i')

function strings(value: unknown): string[] {
  if (typeof value === 'string') return [value]
  if (value && typeof value === 'object')
    return Object.values(value).flatMap(strings)
  return []
}

it('names the server in every locale, never a control plane', () => {
  const failures = Object.entries(files).flatMap(([file, value]) =>
    strings(value)
      .filter((text) => plane.test(text))
      .map((text) => `${file}: ${text}`),
  )
  expect(failures).toEqual([])
})

it('identifies the installed product before JavaScript loads', () => {
  expect(head).toContain('<title>Olivares AI</title>')
  expect(head).not.toMatch(
    /og:url|Grok|olivares\.ai|Ground truth|Self-hosted governance|og-image\.png|summary_large_image/,
  )
})

it('uses the full product name for fallback push notifications', () => {
  expect(worker).toContain("app: 'Olivares AI'")
  expect(push).toContain("app: 'Olivares AI'")
})

// Technical terms retain their precise meaning: compliance framework controls,
// two-person (dual-control) approval, Anthropic remote-control, and control characters.
// prettier-ignore
const technicalPattern = 'access control|dual[ -]control|remote[ -]control|control characters?|control or hidden characters|security control|control dual|doble control|control remoto|control de seguridad|car[aá]cter(?:es)? de control|puntos? de control|control de admisión|control de contenido' // language-data: translated technical terms
const technical = new RegExp(technicalPattern, 'gi')
const frameworkTerms = new Set([
  'attestation.artifacts.columns.control',
  'compliance.description',
  'compliance.hipaa.noControls',
  'compliance.framework.selectHint',
  'compliance.posture.description',
  'compliance.posture.controlsDescription',
  'compliance.posture.noCapabilities',
  'compliance.gaps.emptyHint',
  'compliance.evidence.description',
  'compliance.evidence.emptyHint',
  'compliance.evidence.dialog.description',
  'compliance.export.oscalHint',
  'compliance.export.oscalSectionDescription',
  'compliance.capabilities.description',
  '_intel.disclaimers.aimsPack',
  '_intel.disclaimers.report',
  'executive.pillars.compliance',
  'executive.compliance.description',
  'executive.compliance.coverage',
])

function entries(value: unknown, path: string): [string, string][] {
  if (typeof value === 'string') return [[path, value]]
  if (value && typeof value === 'object')
    return Object.entries(value).flatMap(([key, child]) =>
      entries(child, `${path}.${key}`),
    )
  return []
}

it('uses control only for an explicit technical term in every locale file', () => {
  const failures = Object.entries(files).flatMap(([file, value]) => {
    const namespace =
      /features\/([^/]+)\/i18n/.exec(file)?.[1] ??
      /\/([^/]+)\.json$/.exec(file)![1]
    return entries(value, namespace)
      .filter(
        ([key, text]) =>
          !frameworkTerms.has(key) &&
          /\bcontrol\b/i.test(text.replace(technical, '')),
      )
      .map(([key, text]) => `${file} ${key}: ${text}`)
  })
  expect(failures).toEqual([])
})

it('names session details, graph navigation and peer settings directly', () => {
  const generic = /full controls|graph controls|peer controls/i
  const failures = Object.entries(files).flatMap(([file, value]) =>
    strings(value)
      .filter((text) => generic.test(text))
      .map((text) => `${file}: ${text}`),
  )
  expect(failures).toEqual([])
})

// Session text names the server, never "the plane" (the control plane, shortened).
// prettier-ignore
const planeWord = /\b(?:the|this) plane\b|(?:die|diese) Ebene|(?:el|este) plano|ce plan\b|le plan a\b|questo piano|il piano ha\b|plano registou|(?:この)?プレーン|(?:이 )?플레인|本平面|(?:эта |ця )?(?:плоскост|площин)/i // language-data: translated plane words

it('names the server, not a plane, in session text of every locale', () => {
  const failures = Object.entries(files)
    .filter(([file]) => file.includes('/features/sessions/i18n/'))
    .flatMap(([file, value]) =>
      entries(value, 'sessions')
        .filter(([, text]) => planeWord.test(text))
        .map(([key, text]) => `${file} ${key}: ${text}`),
    )
  expect(failures).toEqual([])
})

// The Administration search alias names an administration console, never a
// control console, in all 11 locales.
// prettier-ignore
const controlWords = /control|contrôle|controllo|controlo|Steuerung|統制|컨트롤|控制|управлен|керуван/i // language-data: translated control words
const navFiles = Object.entries(files).filter(([file]) =>
  /\/locales\/[a-z]+\/nav\.json$/.test(file),
)

it('covers the navigation file of every locale', () => {
  expect(navFiles).toHaveLength(11)
})

it('names the Administration console without the control word in every locale', () => {
  const failures = navFiles
    .map(([file, value]) => ({
      file,
      alias: (value as { aliases: { console: string } }).aliases.console,
    }))
    .filter(({ alias }) => controlWords.test(alias))
    .map(({ file, alias }) => `${file}: ${alias}`)
  expect(failures).toEqual([])
})

// The license notices and the edition lines say what stays and what a license adds, never
// a control, in all 11 locales («security controls remain available» reached the expired
// banner as a plural the singular rule above does not see). The Chinese word for the console
// begins with the two characters of control, so the pattern lets it through.
// prettier-ignore
const noticeControlWords = /control|contrôle|kontroll|controlo|制御|統制|コントロール|컨트롤|제어|控制(?!台)|контрол/i // language-data: translated control words
const notices = Object.entries(files).flatMap(([file, value]) => {
  if (/\/features\/console\/i18n\/[a-z]+\.json$/.test(file))
    return entries((value as { license: unknown }).license, `${file} license`)
  if (/\/locales\/[a-z]+\/common\.json$/.test(file))
    return entries((value as { edition: unknown }).edition, `${file} edition`)
  return []
})

it('reads the license and edition copy of every locale', () => {
  expect(new Set(notices.map(([key]) => key.split(' ')[0])).size).toBe(22)
})

it('names no control in the license notices and edition lines of any locale', () => {
  const failures = notices
    .filter(([, text]) => noticeControlWords.test(text))
    .map(([key, text]) => `${key}: ${text}`)
  expect(failures).toEqual([])
})
