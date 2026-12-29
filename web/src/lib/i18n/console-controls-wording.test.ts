// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it } from 'vitest'

const bundleFiles = import.meta.glob(
  [
    '@/features/**/i18n/*.json',
    '@/features/**/i18n/*/nav.json',
    '@/lib/i18n/locales/**/*.json',
  ],
  { eager: true, import: 'default' },
) as Record<string, unknown>

// Technical terms retain their precise meaning: two-person (dual-control) approval,
// Anthropic remote-control, and control characters (including Spanish translations).
// prettier-ignore
const technicalPattern = 'access control|dual[ -]control|remote[ -]control|control characters?|control or hidden characters|control dual|doble control|control remoto|car[aá]cter(?:es)? de control|puntos? de control|control de admisión|control de contenido' // language-data: technical terms exempt from the control/controls check
const technical = new RegExp(technicalPattern, 'gi')

// Compliance framework controls retain their regulatory standard terminology.
// console.license.notice.expired is covered by its own guard in console-wording.test.ts.
const allowedKeys = new Set([
  'attestation.artifacts.columns.control',
  'compliance.description',
  'compliance.framework.selectHint',
  'compliance.status.ofTotal',
  'compliance.posture.description',
  'compliance.posture.controlsTitle',
  'compliance.posture.controlsDescription',
  'compliance.posture.noCapabilities',
  'compliance.gaps.description',
  'compliance.gaps.emptyHint',
  'compliance.evidence.description',
  'compliance.evidence.emptyHint',
  'compliance.evidence.dialog.description',
  'compliance.export.oscalHint',
  'compliance.export.oscalSectionDescription',
  'compliance.capabilities.description',
  'compliance.hipaa.forbiddenHint',
  'compliance.hipaa.controls',
  'compliance.hipaa.noControls',
  'compliance.hipaa.noControlsHint',
  'compliance_nav.descriptions.compliance',
  'compliance_nav.descriptions.postureExport',
  '_intel.disclaimers.aimsPack',
  '_intel.disclaimers.report',
  'executive.pillars.compliance',
  'executive.compliance.description',
  'executive.compliance.coverage',
  'executive.compliance.ofControls',
  'settings.modules.lines.compliance',
  'settings.modules.whenOff.compliance',
  'console.license.notice.expired',
])

function entries(value: unknown, path: string): [string, string][] {
  if (typeof value === 'string') return [[path, value]]
  if (value && typeof value === 'object')
    return Object.entries(value).flatMap(([key, child]) =>
      entries(child, `${path}.${key}`),
    )
  return []
}

function resolveNamespace(file: string): string {
  const navMatch = /features\/([^/]+)\/i18n\/[^/]+\/nav\.json$/.exec(file)
  if (navMatch) return `${navMatch[1]}_nav`
  const featureMatch = /features\/([^/]+)\/i18n\/[^/]+\.json$/.exec(file)
  if (featureMatch) return featureMatch[1]
  return /\/([^/]+)\.json$/.exec(file)![1]
}

it('uses neither control nor controls outside explicit technical and framework terms', () => {
  const failures = Object.entries(bundleFiles).flatMap(([file, value]) => {
    const namespace = resolveNamespace(file)
    return entries(value, namespace)
      .filter(
        ([key, text]) =>
          !allowedKeys.has(key) &&
          /\bcontrols?\b/i.test(text.replace(technical, '')),
      )
      .map(([key, text]) => `${file} ${key}: ${text}`)
  })
  expect(failures).toEqual([])
})

// A page tells a person what they can do, not which route the console calls or which part
// of the product is unfinished.
const developerText =
  /\b(?:GET|POST|PUT|PATCH|DELETE) \/|\b[Ss]eam\b|\bpost-v1\b/

it('names no route of the API and no internal part of the product', () => {
  const failures = Object.entries(bundleFiles).flatMap(([file, value]) =>
    entries(value, resolveNamespace(file))
      .filter(([, text]) => developerText.test(text))
      .map(([key, text]) => `${file} ${key}: ${text}`),
  )
  expect(failures).toEqual([])
})

// Swept namespaces must stay free of localized control/controls jargon across all 11 locales.
const sweptNamespaces = new Set([
  'claude-policy',
  'governance',
  'killswitch',
  'security',
  'settings',
  'inference-proxy',
  'inference-proxy_nav',
])

// Legitimate non-jargon occurrences in the swept namespaces:
// - dual-control terms (governance.breakGlass.*)
// - compliance module descriptions (settings.modules.*.compliance)
// - French/Italian health checks (settings.modules.*.health)
// - French/Portuguese/Russian/Ukrainian audit checkpoints (security.integrity.*)
// - French compile/validation check (claude-policy.pdp.*)
// - Chinese incident status "已控制" (contained)
const sweptLocaleAllowlist = new Set([
  'settings.modules.lines.compliance',
  'settings.modules.whenOff.compliance',
  'settings.modules.lines.health',
  'settings.modules.whenOff.health',
  'security.cases.statusName.contained',
  'claude-policy.pdp.liveHint',
  'claude-policy.pdp.gate.title',
  'claude-policy.pdp.gate.subtitle',
  'claude-policy.pdp.gate.what',
  'claude-policy.pdp.gate.noActiveRevision',
  'claude-policy.pdp.gate.unavailableNoReason',
])

// prettier-ignore
const localizedDualOrCheckpointPattern = 'dual[ -]control|doble control|control dual|double contrôle|contrôle dual|duale Kontrolle|doppio controllo|duplo controlo|двойной контроль|подвійний контроль|二重管理|이중 제어|双人控制|контрольн\\p{L}*\\s+точ\\p{L}*' // language-data: translated dual-control and checkpoint terms
const localizedDualOrCheckpoint = new RegExp(
  localizedDualOrCheckpointPattern,
  'giu',
)

// prettier-ignore
const localizedControlJargonPattern = '\\bcontrol(?:s|os|es)?\\b|contrôles?|Kontrollen?|\\bSteuerung(?:en)?\\b|контрол(?:ь|и|я|ей|ю)|засоб\\p{L}* (?:контрол|керуван)\\p{L}*|елемент\\p{L}* керуван\\p{L}*|(?:セキュリティ|サンドボックス)統制|制御|コントロール|컨트롤|제어|控制(?!台)|管控' // language-data: translated control jargon
const localizedControlJargon = new RegExp(localizedControlJargonPattern, 'iu')

it('keeps swept console namespaces free of localized control jargon across all 11 locales', () => {
  const failures = Object.entries(bundleFiles).flatMap(([file, value]) => {
    const namespace = resolveNamespace(file)
    if (!sweptNamespaces.has(namespace)) return []
    return entries(value, namespace)
      .filter(([key, text]) => {
        if (sweptLocaleAllowlist.has(key)) return false
        if (key.startsWith('security.integrity.')) return false
        if (key.startsWith('governance.breakGlass.')) return false
        return localizedControlJargon.test(
          text.replace(localizedDualOrCheckpoint, ''),
        )
      })
      .map(([key, text]) => `${file} ${key}: ${text}`)
  })
  expect(failures).toEqual([])
})
