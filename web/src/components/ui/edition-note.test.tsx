// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A CAPABILITY REFUSED BY EDITION: one calm line, once per capability and browser, then
// only the quiet edition tag. The engine refuses in three shapes (403 edition_required,
// 501 business_required, 403 addon_requires_license); each names the edition whole, and
// no code, status or capability key ever reaches what a person reads or hears.
import { cleanup, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { preferenceStorage } from '@/lib/preference-storage'
import {
  createTestQueryClient,
  renderIntel,
  withTestLicense,
} from '@/test/intel'
import de from '@/lib/i18n/locales/de/common.json'
import en from '@/lib/i18n/locales/en/common.json'
import es from '@/lib/i18n/locales/es/common.json'
import settings from '@/lib/i18n/locales/en/settings.json'
import { EditionNote, editionRefusal, namesSeveral } from './edition-note'

const RAW =
  /\b501\b|\b403\b|business_required|edition_required|addon_requires_license|accessmap|claude-policy|inferenceproxy|sourcescope|\bsso\b|mystery-key/

const refused = (
  status: number,
  code: string,
  extra: Record<string, unknown> = {},
  message = `raw: ${status} ${code}`,
) => new ApiError(status, code, message, 'req-1', extra)

/** What a person can meet: the text, and every attribute a browser reads aloud or shows. */
function expectNoRawWords() {
  expect(document.body.textContent ?? '').not.toMatch(RAW)
  for (const el of document.body.querySelectorAll('*'))
    for (const name of ['title', 'aria-label', 'aria-description'])
      expect(el.getAttribute(name) ?? '').not.toMatch(RAW)
}

/** The line as its mount draws it: by default for whoever can add a license. */
function show(
  error: unknown,
  place?: string,
  readsBelow?: boolean,
  canAddLicense = true,
) {
  const refusal = editionRefusal(error, place)
  expect(refusal).not.toBeNull()
  return renderIntel(
    <EditionNote
      refusal={refusal!}
      readsBelow={readsBelow}
      canAddLicense={canAddLicense}
    />,
  )
}

beforeEach(() => {
  localStorage.clear()
  preferenceStorage.attach(null, {})
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('editionRefusal', () => {
  it('reads nothing from any other answer', () => {
    expect(editionRefusal(refused(403, 'forbidden'))).toBeNull()
    expect(editionRefusal(refused(404, 'module_not_enabled'))).toBeNull()
    expect(editionRefusal(new Error('edition_required'))).toBeNull()
    expect(editionRefusal(undefined)).toBeNull()
    expect(editionRefusal(refused(501, 'not_implemented'))).toBeNull()
    expect(
      editionRefusal(refused(403, 'forbidden', { edition: 'community' })),
    ).toBeNull()
  })

  // The engine as written (core/api/errorbody.go errorEdition): every code that sends a
  // person to an edition names it in `edition`; only edition_required names a capability.
  // A caller's key stands for the capability only where it IS what was refused: a page's
  // or a module's key is wider, so the caller passes none and the line names none.
  it('reads the edition any refusal names; the capability from the answer or the refused key', () => {
    const departments = editionRefusal(
      refused(501, 'departments_unavailable', { edition: 'business' }),
    )
    expect(departments?.edition).toBe('business')
    expect(departments?.capability).toBeUndefined()
    expect(
      editionRefusal(
        refused(501, 'organizations_unavailable', { edition: 'enterprise' }),
      ),
    ).toMatchObject({ edition: 'enterprise' })
    expect(
      editionRefusal(
        refused(501, 'business_required', { edition: 'business' }),
        'approvalTiers',
      ),
    ).toMatchObject({ edition: 'business', capability: 'approvalTiers' })
    expect(
      editionRefusal(
        refused(403, 'edition_required', {
          edition: 'engineer',
          capability: 'skills',
        }),
        'approvalTiers',
      ),
    ).toMatchObject({ edition: 'engineer', capability: 'skills' })
  })
})

describe('EditionNote: the three refusal shapes', () => {
  it.each([
    [
      '403 edition_required',
      refused(403, 'edition_required', {
        edition: 'engineer',
        capability: 'accessmap',
      }),
      undefined,
      'Access map is part of Olivares AI Engineer.',
    ],
    [
      '501 business_required, as the engine answers today',
      refused(501, 'business_required'),
      undefined,
      'This is part of Olivares AI Business.',
    ],
    [
      '501 business_required naming its edition, for the refused write',
      refused(501, 'business_required', { edition: 'business' }),
      'approvalTiers',
      "Changing an action's risk tier or approval count is part of Olivares AI Business.",
    ],
    [
      '403 addon_requires_license naming its edition',
      refused(403, 'addon_requires_license', { edition: 'business' }),
      'sso',
      'Single sign-on is part of Olivares AI Business.',
    ],
    [
      '501 departments_unavailable, an older code that names its edition',
      refused(501, 'departments_unavailable', { edition: 'business' }),
      undefined,
      'This is part of Olivares AI Business.',
    ],
  ])('%s: one line naming the edition whole', (_, error, place, lead) => {
    show(error, place)
    const notes = screen.getAllByRole('status')
    expect(notes).toHaveLength(1)
    expect(notes[0]).toHaveTextContent(
      `${lead} Add a license in Settings > Edition, or see olivares.ai/pricing.`,
    )
    expectNoRawWords()
  })

  it('shows the contract contact for a negotiated capability', () => {
    show(
      refused(403, 'edition_required', {
        edition: 'enterprise',
        capability: 'sourcescope',
      }),
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Source scope is part of Olivares AI Enterprise (by contract).',
    )
    expect(
      screen.getByRole('link', { name: 'enterprise@olivares.ai' }),
    ).toHaveAttribute('href', 'mailto:enterprise@olivares.ai')
    expect(
      screen.queryByRole('link', { name: 'olivares.ai/pricing' }),
    ).toBeNull()
  })

  it('an add-on refusal that names no edition keeps the engine sentence, naming none', () => {
    show(
      refused(
        403,
        'addon_requires_license',
        { capability: 'sso' },
        'The identity add-on is not licensed. Reads and exports keep working.',
      ),
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'The identity add-on is not licensed. Reads and exports keep working.',
    )
    expect(screen.queryByText(/Olivares AI/)).toBeNull()
    expectNoRawWords()
  })

  // A newer engine may name an edition this console does not know: it cannot name it whole,
  // so the line is the engine's own sentence, and the raw value is never printed.
  it('an edition the console does not know is never printed raw', () => {
    show(
      refused(
        403,
        'edition_required',
        { edition: 'platinum', capability: 'knowledge' },
        'Knowledge is part of Olivares AI Platinum.',
      ),
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Knowledge is part of Olivares AI Platinum.',
    )
    expect(document.body.textContent).not.toMatch(/\bplatinum\b/)
    expect(screen.queryByText(/Add a license|Ask an administrator/)).toBeNull()
    expectNoRawWords()
    expect(preferenceStorage.getItem('olivares.notices.dismissed')).toBeNull()
  })

  it('a capability the console has no words for is never printed by its key', () => {
    show(
      refused(403, 'edition_required', {
        edition: 'engineer',
        capability: 'mystery-key',
      }),
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'This is part of Olivares AI Engineer.',
    )
    expectNoRawWords()
  })

  it('says what stays where stored data stays readable below the edition', () => {
    show(
      refused(403, 'edition_required', {
        edition: 'engineer',
        capability: 'knowledge',
      }),
      undefined,
      true,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'What is already stored stays readable and exportable.',
    )
  })
})

/** Where the console keeps what a person was already told (lib/notify.ts). */
const DISMISSED = 'olivares.notices.dismissed'

describe('EditionNote: once per capability and person', () => {
  const knowledge = () =>
    refused(403, 'edition_required', {
      edition: 'engineer',
      capability: 'knowledge',
    })

  it('a second visit renders no line, only the quiet edition tag', () => {
    show(knowledge())
    expect(screen.getByRole('status')).toBeInTheDocument()
    cleanup()
    show(knowledge())
    expect(screen.queryByRole('status')).toBeNull()
    expect(screen.queryByText(/is part of|Add a license/)).toBeNull()
    expect(screen.getByText('Olivares AI Engineer')).toBeInTheDocument()
    expect(screen.getByText('Part of Olivares AI Engineer')).toHaveClass(
      'sr-only',
    )
    expectNoRawWords()
  })

  // A note that stands in for what was refused (a page, a read) is never its tag alone: a
  // page that shows only a tag reads as an empty page. The memory is for a note beside a
  // control.
  it('says its whole line on every visit where it stands in for a page', () => {
    const page = () =>
      renderIntel(
        <EditionNote
          refusal={editionRefusal(knowledge())!}
          canAddLicense
          whole
        />,
      )
    page()
    cleanup()
    page()
    expect(screen.getByRole('status')).toHaveTextContent(
      'Knowledge is part of Olivares AI Engineer. Add a license in Settings > Edition, or see olivares.ai/pricing.',
    )
    expectNoRawWords()
  })

  it('remembers each capability apart, and tells again a capability now in another edition', () => {
    show(knowledge())
    cleanup()
    show(
      refused(403, 'edition_required', {
        edition: 'engineer',
        capability: 'skills',
      }),
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Skills are part of Olivares AI Engineer.',
    )
    cleanup()
    show(
      refused(403, 'edition_required', {
        edition: 'business',
        capability: 'knowledge',
      }),
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Knowledge is part of Olivares AI Business.',
    )
  })

  it('a refusal that names no capability is told each time and silences no other', () => {
    const unnamed = () => refused(501, 'business_required')
    show(unnamed())
    cleanup()
    show(unnamed())
    expect(screen.getByRole('status')).toHaveTextContent(
      'This is part of Olivares AI Business.',
    )
    expect(preferenceStorage.getItem(DISMISSED)).toBeNull()
  })

  it('writes the memory once: a second visit writes nothing', () => {
    show(knowledge())
    cleanup()
    const write = vi.spyOn(preferenceStorage, 'setItem')
    show(knowledge())
    expect(screen.queryByRole('status')).toBeNull()
    expect(write).not.toHaveBeenCalled()
  })

  it('is the person’s own memory: another person signed in here is told again', () => {
    show(knowledge())
    cleanup()
    preferenceStorage.attach(null, {}, ['https://one', 'user', 'u-2', 'acme'])
    show(knowledge())
    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  it('keeps no secret and no words of the person: one entry per capability, with the dismissed notices', () => {
    show(knowledge())
    const told = JSON.parse(preferenceStorage.getItem(DISMISSED) ?? '{}')
    expect(told).toStrictEqual({ 'edition-note:knowledge': 'engineer' })
    expect(localStorage.length).toBe(0)
  })

  it('shows the line again when the memory cannot be read, and never fails', () => {
    preferenceStorage.setItem(DISMISSED, '{not json')
    show(knowledge())
    cleanup()
    preferenceStorage.setItem(DISMISSED, '{not json')
    show(knowledge())
    expect(screen.getByRole('status')).toHaveTextContent(
      'Knowledge is part of Olivares AI Engineer.',
    )
  })
})

describe('EditionNote: its two ways on', () => {
  const note = () =>
    show(
      refused(403, 'edition_required', {
        edition: 'business',
        capability: 'sso',
      }),
    )

  it('olivares.ai/pricing opens apart, with nothing of the console', () => {
    note()
    const pricing = screen.getByRole('link', { name: 'olivares.ai/pricing' })
    expect(pricing).toHaveAttribute('href', 'https://olivares.ai/pricing')
    expect(pricing).toHaveAttribute('target', '_blank')
    expect(pricing.getAttribute('rel')?.split(' ')).toEqual(
      expect.arrayContaining(['noopener', 'noreferrer']),
    )
  })

  it('Settings > Edition is a link to that place for whoever can add a license', () => {
    note()
    expect(
      screen.getByRole('link', { name: 'Settings > Edition' }),
    ).toHaveAttribute('href', '/settings?section=edition')
  })

  // On a 390 px phone the two links wrapped as padded boxes of a button's height, leaving
  // «, or see» and «.» apart (a review's browser witness). They are words of the sentence: inline
  // text in the link's look, each kept whole, with no button size. Measured in a browser by
  // e2e-visual/edition-note-wrap.spec.ts.
  it('both ways on are words of the sentence, not button boxes', () => {
    note()
    for (const name of ['Settings > Edition', 'olivares.ai/pricing']) {
      const link = [...screen.getByRole('link', { name }).classList]
      expect(link).toEqual(
        expect.arrayContaining([
          'whitespace-nowrap',
          'text-text',
          'underline',
          'decoration-text/45',
          'hover:decoration-text',
        ]),
      )
      expect(
        link.filter((c) =>
          /^(?:max-md:)?(?:inline-flex|flex|h-|min-h-|p[xy]?-|gap-)/.test(c),
        ),
      ).toEqual([])
    }
  })

  // The mount decides by the license tab's own gate; the line only says what it is told.
  it('whoever cannot add a license is asked to ask an administrator, with no link', () => {
    show(
      refused(403, 'edition_required', {
        edition: 'business',
        capability: 'sso',
      }),
      undefined,
      false,
      false,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Single sign-on is part of Olivares AI Business. Ask an administrator.',
    )
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByText(/Add a license|olivares\.ai\/pricing/)).toBeNull()
    expectNoRawWords()
  })

  it('an unnamed refusal asks the same, naming the edition whole', () => {
    show(refused(501, 'business_required'), undefined, false, false)
    expect(screen.getByRole('status')).toHaveTextContent(
      'This is part of Olivares AI Business. Ask an administrator.',
    )
  })
})

// A valid license that is not activated on this server.
// Its paid routes answer 403 license_not_activated, naming the edition the license holds and
// the command that activates it (`action`). The line said «… is part of Olivares AI Engineer.
// Add a license …» on a server whose installed license IS Engineer: a person was sent to buy
// what they hold. The line says the license is not activated here and shows the engine's
// command, on every visit (it is a state to act on, not a placement to learn once).
// A server that holds a paid license has one to compare with, not one to add.
describe('EditionNote: where a paid license is held already', () => {
  const note = (
    held: 'community' | 'engineer' | 'business',
    capability: string | undefined,
    canAddLicense = true,
  ) => {
    renderIntel(
      <EditionNote
        refusal={{ edition: 'business', capability, message: '' }}
        canAddLicense={canAddLicense}
        whole
      />,
      { queryClient: withTestLicense(createTestQueryClient(), held) },
    )
    const text = screen.getByRole('status').textContent
    const links = screen
      .queryAllByRole('link')
      .map((link) => link.getAttribute('href'))
    cleanup()
    return { text, links }
  }

  it('says the edition the server has and where they are compared', () => {
    expect(note('engineer', 'sso')).toEqual({
      text: 'Single sign-on: part of Olivares AI Business. This server has Olivares AI Engineer. See olivares.ai/pricing.',
      links: ['https://olivares.ai/pricing'],
    })
    expect(note('engineer', undefined).text).toBe(
      'This is part of Olivares AI Business. This server has Olivares AI Engineer. See olivares.ai/pricing.',
    )
  })

  it('keeps «Add a license» where none is in force, and «Ask» for anyone else', () => {
    expect(note('community', 'sso').text).toContain('Add a license')
    expect(note('engineer', 'sso', false).text).toBe(
      'Single sign-on is part of Olivares AI Business. Ask an administrator.',
    )
  })
})

describe('EditionNote: a license that is not activated on this server', () => {
  const ACTION =
    'olivares license connect start --data-dir <data directory> --business-id <id> --holder-id <id> --license-id <id>'
  const notActivated = (extra: Record<string, unknown> = {}) =>
    refused(403, 'license_not_activated', {
      capability: 'observability',
      edition: 'engineer',
      action: ACTION,
      ...extra,
    })

  it('reads the state and the command from the answer', () => {
    const refusal = editionRefusal(notActivated())
    expect(refusal).toMatchObject({
      edition: 'engineer',
      notActivated: true,
      activationCommand: ACTION,
    })
    // An engine that names no edition on this code still sends no one to buy anything.
    expect(
      editionRefusal(refused(403, 'license_not_activated', { action: ACTION })),
    ).toMatchObject({ notActivated: true, activationCommand: ACTION })
  })

  it('says the license is not activated and shows the command, never «Add a license»', () => {
    show(notActivated())
    const note = screen.getByRole('status')
    expect(note.textContent).toContain(
      'This license is valid but not activated on this server.',
    )
    expect(screen.getByText(ACTION).tagName).toBe('CODE')
    expect(note.textContent).not.toMatch(/Add a license|is part of|pricing/)
    expect(note.textContent).not.toMatch(/license_not_activated|\b403\b/)
  })

  it('whoever cannot activate it is asked to ask an administrator, with no command', () => {
    show(notActivated(), undefined, false, false)
    const note = screen.getByRole('status')
    expect(note.textContent).toBe(
      'This license is valid but not activated on this server. Ask an administrator.',
    )
    expect(screen.queryByText(ACTION)).toBeNull()
  })

  it('is said whole on every visit, never folded into the edition tag', () => {
    show(notActivated())
    cleanup()
    show(notActivated())
    expect(screen.getByRole('status').textContent).toContain(
      'not activated on this server',
    )
  })

  it('with no command in the answer it still says the state, with no empty code line', () => {
    show(notActivated({ action: undefined }))
    expect(screen.getByRole('status').textContent).toContain(
      'not activated on this server',
    )
    expect(document.querySelector('code')).toBeNull()
  })
})

// «Usage and limits is part of…»: the verb agrees with the name in each language.
describe('a plural name takes the plural verb', () => {
  it('counts as several exactly the plural names of the English console', () => {
    const names: Record<string, string> = {
      ...settings.modules.names,
      ...en.edition.capabilities,
    }
    const plural = Object.keys(names).filter(
      (key) =>
        !/ (?:a|across|by|of|on|that|to) /.test(names[key]) &&
        /[^s]s(?: \(.*\))?$/.test(names[key]),
    )
    expect(plural).toContain('usage')
    expect(Object.keys(names).filter((key) => namesSeveral(key, 'en'))).toEqual(
      plural,
    )
  })

  it('agrees per language, not per capability', () => {
    // «Alerting is», «Alertas forman»; Japanese has one form.
    expect(namesSeveral('notify', 'en')).toBe(false)
    expect(namesSeveral('notify', 'es')).toBe(true)
    expect(namesSeveral('skills', 'ja')).toBe(false)
    expect(namesSeveral(undefined, 'en')).toBe(false)
    expect(en.edition.note.lineAskSeveral).toContain('are part of')
    expect(de.edition.note.lineAskSeveral).toContain('sind Teil von')
    expect(es.edition.note.lineAskSeveral).toContain('forman parte de')
  })
})
