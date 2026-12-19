// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, describe, expect, it } from 'vitest'
import i18n from 'i18next'
import { act, renderIntel, screen } from '@/test/intel'
import '@/features/_intel'
import { DisclaimerNote } from '@/features/_intel'
import { KNOWN_DISCLAIMERS, disclaimerKey } from './disclaimers'
import en from './i18n/en.json'
import es from './i18n/es.json'
import de from './i18n/de.json'
import fr from './i18n/fr.json'
import italian from './i18n/it.json'
import ja from './i18n/ja.json'
import ko from './i18n/ko.json'
import ru from './i18n/ru.json'
import zh from './i18n/zh.json'
import uk from './i18n/uk.json'
import pt from './i18n/pt.json'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

// THE DEFECT. The Compliance console renders `response.disclaimer` — the
// engine's own words — verbatim. The engine speaks only English, so the sentence
// whose entire job is to say "this is NOT a certification and NOT legal advice"
// arrived, in English, underneath Spanish copy. The reader who most needs that
// sentence is precisely the one who does not read English.

/**
 * ⛔ NO «(docs/SECURITY-HARDENING.md)», and the absence is deliberate. `9f6eb1dd6` —«internal doc refs out of audit
 *    deliverables»— removed that reference from the SEVEN translations because a pointer to
 *    internal documentation does not travel in material the customer sees. The witness kept the
 *    old string, so `main` carried three red cases: the canonical English, the Spanish and the
 *    exact-acknowledgment one. Here the witness is just aligned with a decision ALREADY made — the
 *    text that rules is the i18n one, and `grep 'docs/SECURITY-HARDENING.md' i18n/*.json` returns nothing.
 *
 *    If someone adds it back here, this file will go red again against the translations: it is
 *    this change's mutant and does not need writing separately.
 */
const REPORT_DISCLAIMER =
  'Technical control-status mapping derived from observed platform evidence. NOT a certification and NOT legal advice.'

const AIMS_PACK_DISCLAIMER =
  "Draft ISO/IEC 42001:2023 certification-readiness pack based on Olivares AI's current assessment and operator-supplied context. All artifacts are drafts; a competent person must review them before submission to a certification body, auditor or buyer. This pack provides neither certification nor conformity assurance nor legal advice. Certification requires an accredited body (ISO/IEC 42006:2025). Control status reflects current tenant evidence; gaps remain unsatisfied."

// prettier-ignore
const portugueseNegativeClause = 'não fornece certificação, garantia de conformidade nem aconselhamento jurídico' // language-data: Portuguese disclaimer assertion
// prettier-ignore
const portugueseNegatedCertification = 'NÃO é uma certificação e NÃO é aconselhamento jurídico' // language-data: Portuguese disclaimer assertion
// prettier-ignore
const spanishNegativeClause = 'ni certificación ni garantía de conformidad ni asesoramiento jurídico' // language-data: Spanish disclaimer assertion
// prettier-ignore
const frenchNegativeClause = 'ni certification, ni assurance de conformité, ni conseil juridique' // language-data: French disclaimer assertion
// prettier-ignore
const frenchGapClause = 'lacunes restent non comblées' // language-data: French disclaimer assertion
// prettier-ignore
const italianNegativeClause = 'né una certificazione, né una garanzia di conformità, né una consulenza legale' // language-data: Italian disclaimer assertion
// prettier-ignore
const italianGapClause = 'lacune restano non soddisfatte' // language-data: Italian disclaimer assertion

const AIMS_LOCALES: [
  string,
  { disclaimers: Record<string, string> },
  RegExp[],
][] = [
  [
    'en',
    en,
    [
      /neither certification nor conformity assurance nor legal advice/,
      /gaps remain unsatisfied/,
    ],
  ],
  [
    'es',
    es,
    [new RegExp(spanishNegativeClause), /brechas siguen sin resolverse/],
  ],
  [
    'de',
    de,
    [
      /weder eine Zertifizierung noch eine Konformitätszusicherung noch Rechtsberatung/,
      /Lücken bleiben unerfüllt/,
    ],
  ],
  ['fr', fr, [new RegExp(frenchNegativeClause), new RegExp(frenchGapClause)]],
  [
    'it',
    italian,
    [new RegExp(italianNegativeClause), new RegExp(italianGapClause)],
  ],
  [
    'ja',
    ja,
    [
      /認証、適合性の保証、法的助言のいずれも提供しません/,
      /不備は未充足のまま/,
    ],
  ],
  [
    'ru',
    ru,
    [
      /не предоставляет ни сертификации, ни заверения о соответствии, ни юридической консультации/,
      /пробелы остаются неустранёнными/,
    ],
  ],
  ['zh', zh, [/不提供认证、符合性保证或法律建议/, /缺口仍未满足/]],
  [
    'ko',
    ko,
    [
      /인증, 적합성 보증 또는 법률 자문을 제공하지 않습니다/,
      /공백은 충족되지 않은 상태/,
    ],
  ],
  [
    'uk',
    uk,
    [
      /не надає ні сертифікації, ні гарантії відповідності, ні юридичної консультації/,
      /прогалини залишаються невиконаними/,
    ],
  ],
  [
    'pt',
    pt,
    [new RegExp(portugueseNegativeClause), /lacunas continuam por satisfazer/],
  ],
]

afterEach(async () => {
  await i18n.changeLanguage('en')
})

describe('DisclaimerNote — the engine speaks English; the reader may not', () => {
  it('renders the ENGINE text unchanged in English', () => {
    renderIntel(<DisclaimerNote text={REPORT_DISCLAIMER} />)
    expect(screen.getByText(REPORT_DISCLAIMER)).toBeInTheDocument()
  })

  it('renders the SPANISH text for the same engine sentence', async () => {
    await act(async () => {
      await i18n.changeLanguage('es')
    })
    renderIntel(<DisclaimerNote text={REPORT_DISCLAIMER} />)

    const spanish = es.disclaimers.report
    expect(screen.getByText(spanish)).toBeInTheDocument()
    // And the English must be GONE from the rendered output — a translation that
    // leaves the original beside it has not solved anything.
    expect(screen.queryByText(REPORT_DISCLAIMER)).not.toBeInTheDocument()
  })

  it('keeps the canonical English reachable rather than destroying it', async () => {
    await act(async () => {
      await i18n.changeLanguage('es')
    })
    renderIntel(<DisclaimerNote text={REPORT_DISCLAIMER} />)
    // The authoritative legal wording is the engine's. The courtesy translation is
    // what the reader sees; the original stays on the element.
    expect(screen.getByTitle(REPORT_DISCLAIMER)).toBeInTheDocument()
  })

  it('passes an UNKNOWN disclaimer through untouched, in any language', async () => {
    // The rule that keeps the console from inventing legal text: anything the engine
    // sends that we do not recognise byte-for-byte renders exactly as sent.
    const unknown =
      'Provisional NIS 2 Directive significant-incident classification; not legal advice.'
    await act(async () => {
      await i18n.changeLanguage('es')
    })
    renderIntel(<DisclaimerNote text={unknown} />)
    expect(screen.getByText(unknown)).toBeInTheDocument()
  })

  it('does not half-translate a COMPOSED disclaimer', async () => {
    // The OSCAL export appends its own sentence to the report disclaimer. Matching a
    // prefix would produce one Spanish sentence followed by an English one; exact
    // matching leaves the whole thing in English, which is honest.
    const composed = `${REPORT_DISCLAIMER} OSCAL v1.2.2 export; satisfied is asserted ONLY for controls with live operational evidence.`
    await act(async () => {
      await i18n.changeLanguage('es')
    })
    renderIntel(<DisclaimerNote text={composed} />)
    expect(screen.getByText(composed)).toBeInTheDocument()
  })

  it('renders nothing at all for an absent disclaimer', () => {
    const { container } = renderIntel(<DisclaimerNote text={undefined} />)
    expect(container.querySelector('p')).toBeNull()
  })
})

describe('the canonical map', () => {
  it('recognises the engine sentence exactly, and only exactly', () => {
    expect(disclaimerKey(REPORT_DISCLAIMER)).toBe('report')
    // Trailing/leading whitespace is not a difference in meaning.
    expect(disclaimerKey(`  ${REPORT_DISCLAIMER}  `)).toBe('report')
    // A changed word is a different sentence and must NOT be silently translated.
    expect(
      disclaimerKey(
        REPORT_DISCLAIMER.replace('NOT a certification', 'a certification'),
      ),
    ).toBeNull()
    expect(disclaimerKey(undefined)).toBeNull()
    expect(disclaimerKey('')).toBeNull()
  })

  it.each([
    ['es', es, /\bno\b[^.]*\bcertificaci/i],
    ['de', de, /\bkeine\b[^.]*\bzertifizierung/i],
    ['fr', fr, /\bpas\b[^.]*\bcertification/i],
    ['it', italian, /\bnon\b[^.]*\bcertificazione/i],
    // NOT \b for Cyrillic: JavaScript word boundaries are defined on [A-Za-z0-9_],
    // so \bне never matches. A regex that cannot match is a check that measures
    // nothing — it failed loudly here, which is the right failure mode.
    ['ru', ru, /(?:^|[\s.])не[^.]*сертификаци/iu],
    ['ja', ja, /認証ではなく|認証では ?ありません/],
    ['zh', zh, /不是认证|并非认证/],
    ['ko', ko, /인증이 아니며[^.]*법률 자문도 아닙니다/],
    ['uk', uk, /НЕ сертифікація і НЕ юридична консультація/],
    ['pt', pt, new RegExp(portugueseNegatedCertification)],
  ])(
    'the %s translation NEGATES the certification claim, in that order',
    (_loc, catalog, negatedCertification) => {
      // WHY THE SHAPE OF THIS ASSERTION MATTERS. The first version checked three
      // things separately — that the text contained "NO", contained "certificaci",
      // and mentioned legal advice — and the sol-max contrast broke it in one line:
      // language-data-begin: a Spanish sentence quoted as the counterexample the assertion was built against
      // "ES una certificación; NO es asesoramiento jurídico" satisfies all three
      // language-data-end
      // while asserting the exact opposite of the product's position. Three true
      // facts about a sentence are not the sentence's meaning.
      //
      // So the negation and the noun are matched TOGETHER, in order, within the same
      // clause. Measured a cheaper translation route inverting deny-closed
      // behaviour on five pages of governed-data documentation; this sentence is the
      // same class of risk, and it is the one sentence whose whole content is a NOT.
      const text = catalog.disclaimers.report
      expect(text).toMatch(negatedCertification)
      expect(text).not.toBe(KNOWN_DISCLAIMERS[REPORT_DISCLAIMER])
      // And it must not merely PREFIX the English, which the gate would otherwise
      // accept as a translation.
      expect(text).not.toContain(REPORT_DISCLAIMER)
    },
  )
})

describe('the ISO 42001 draft pack disclaimer', () => {
  it('recognises only the exact engine wording, allowing surrounding whitespace', () => {
    expect(disclaimerKey(AIMS_PACK_DISCLAIMER)).toBe('aimsPack')
    expect(disclaimerKey(`  ${AIMS_PACK_DISCLAIMER}  `)).toBe('aimsPack')
    expect(
      disclaimerKey(
        AIMS_PACK_DISCLAIMER.replace('neither certification', 'certification'),
      ),
    ).toBeNull()
    expect(
      disclaimerKey(`${AIMS_PACK_DISCLAIMER} Additional notice.`),
    ).toBeNull()
  })

  it.each(AIMS_LOCALES)(
    'renders the complete %s notice with the original English accessible',
    async (locale, catalog, negativeClauses) => {
      const text = catalog.disclaimers.aimsPack
      expect(text).toBeTruthy()
      for (const clause of negativeClauses) expect(text).toMatch(clause)
      expect(text).toContain('ISO/IEC 42001:2023')
      expect(text).toContain('ISO/IEC 42006:2025')
      if (locale === 'en') expect(text).toBe(AIMS_PACK_DISCLAIMER)
      else expect(text).not.toContain(AIMS_PACK_DISCLAIMER)

      await act(async () => {
        await i18n.changeLanguage(locale)
      })
      renderIntel(<DisclaimerNote text={AIMS_PACK_DISCLAIMER} />)
      expect(screen.getByText(text)).toBeInTheDocument()
      if (locale !== 'en') {
        expect(screen.queryByText(AIMS_PACK_DISCLAIMER)).not.toBeInTheDocument()
        expect(screen.getByTitle(AIMS_PACK_DISCLAIMER)).toBeInTheDocument()
      }
    },
  )
})

// The GDPR, EU AI Act and DORA evidence exports carry their own engine disclaimers
// (modules/compliance/gdpr.go, euaiact.go, dora_concentration.go). Each renders in the
// reader's language, keeps the regulation it cites and the field names the export prints,
// and keeps the engine's English on the element.
const EVIDENCE_EXPORTS: [key: string, keeps: string[]][] = [
  ['doraConcentration', ['2022/2554', 'DORA', 'MCP']],
  ['euAiActLiteracy', ['2024/1689', '2026/1744']],
  ['euAiActDeployer', ['2024/1689', '2026/1744', 'operator_input_required']],
  ['gdprRopa', ['2016/679', 'operator_input_required']],
  ['gdprDpia', ['2016/679', 'operator_input_required']],
  ['gdprDsar', ['2016/679', 'redaction_report']],
]
const ALL_LOCALES = AIMS_LOCALES.map(
  ([locale, catalog]) => [locale, catalog] as const,
)

// The console names the server rather than a control plane (console-wording.test.ts);
// KNOWN_DISCLAIMERS keeps the engine's exact wording so it matches and stays on `title`.
const expectedConsoleEnglish = (engineText: string) =>
  engineText.replace(/\bcontrol[ -]plane\b/g, 'server')

describe('the evidence-export disclaimers', () => {
  it.each(EVIDENCE_EXPORTS)(
    '%s is recognised from the exact engine wording only',
    (key) => {
      const english = Object.keys(KNOWN_DISCLAIMERS).find(
        (text) => KNOWN_DISCLAIMERS[text] === key,
      )
      expect(english).toBeDefined()
      expect(en.disclaimers[key as keyof typeof en.disclaimers]).toBe(
        expectedConsoleEnglish(english!),
      )
      expect(disclaimerKey(`  ${english}  `)).toBe(key)
      expect(disclaimerKey(`${english} Additional notice.`)).toBeNull()
    },
  )

  it.each(
    EVIDENCE_EXPORTS.flatMap(([key, keeps]) =>
      ALL_LOCALES.map(
        ([locale, catalog]) => [key, locale, catalog, keeps] as const,
      ),
    ),
  )('%s renders in %s', async (key, locale, catalog, keeps) => {
    const english = Object.keys(KNOWN_DISCLAIMERS).find(
      (text) => KNOWN_DISCLAIMERS[text] === key,
    )!
    const text = catalog.disclaimers[key]
    expect(text).toBeTruthy()
    for (const kept of keeps) expect(text).toContain(kept)
    if (locale === 'en') expect(text).toBe(expectedConsoleEnglish(english))
    else expect(text).not.toContain(english)

    await act(async () => {
      await i18n.changeLanguage(locale)
    })
    renderIntel(<DisclaimerNote text={english} />)
    expect(screen.getByText(text)).toBeInTheDocument()
    if (text !== english) expect(screen.getByTitle(english)).toBeInTheDocument()
  })
})
