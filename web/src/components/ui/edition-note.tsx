// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A CAPABILITY THIS EDITION DOES NOT HOLD: one calm line in place of what was refused, never
// an error, a dead page or a toast. The engine refuses with 403 edition_required and, older,
// 501 business_required, 403 addon_requires_license and the other codes that send a person
// to an edition; each names the edition that holds the capability (`error.edition`), and
// edition_required its stable key (`error.capability`), which the console translates and
// never prints. The line shows the first time a person meets that refusal (the same memory
// as a dismissed notice); afterwards only the quiet edition tag says it.
import { useContext, useEffect, useState } from 'react'
import { QueryClientContext } from '@tanstack/react-query'
import { Trans, useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'
import { textLink } from '@/components/ui/button'
import { Tag } from '@/components/ui/tag'
import { ApiError, isPaidEdition, type PaidEdition } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import { commercialBuild } from '@/lib/edition'
import { noticeSeen, rememberNotice } from '@/lib/notify'
import { cn } from '@/lib/utils'

export { isPaidEdition, type PaidEdition }
export type Edition = 'community' | PaidEdition

/** The editions by their whole names: names, never translated, never shortened. */
export const EDITION_NAMES: Readonly<Record<Edition, string>> = {
  community: 'Olivares AI Community',
  engineer: 'Olivares AI Engineer',
  business: 'Olivares AI Business',
  enterprise: 'Olivares AI Enterprise',
}

export const PRICING_URL = 'https://olivares.ai/pricing'
const EDITION_SETTINGS = '/settings?section=edition'

export interface EditionRefusal {
  /** The edition that holds the capability; absent when the answer names none. */
  edition?: PaidEdition
  /** The capability's stable key, for its words and its memory; never printed. */
  capability?: string
  /** The engine's own sentence: shown only when no edition is named. */
  message: string
  /** 403 license_not_activated: the license is valid, and this server holds no activation of
   * it. Nothing is bought: it is activated. */
  notActivated?: boolean
  /** The command the engine names to activate it (`action`), shown as the engine sent it. */
  activationCommand?: string
}

/**
 * The edition refusal an answer carries, or null for any other answer (the decision is
 * ApiError.isEditionRefusal, the same one that keeps isForbidden for the role). A
 * 501 business_required that names no edition means Olivares AI Business, as it always has;
 * an add-on refusal that names none names none. Where the answer carries no capability,
 * `refusedKey` stands for it: the key of exactly what the caller asked for (approvalTiers),
 * never a page's or a module's, which is wider than what one answer refuses.
 */
export function editionRefusal(
  error: unknown,
  refusedKey?: string,
): EditionRefusal | null {
  if (!(error instanceof ApiError) || !error.isEditionRefusal) return null
  const named = error.detailString('edition')
  return {
    edition: isPaidEdition(named)
      ? named
      : error.code === 'business_required'
        ? 'business'
        : undefined,
    capability: error.detailString('capability') ?? refusedKey,
    message: error.message,
    ...(error.code === 'license_not_activated'
      ? {
          notActivated: true,
          activationCommand: error.detailString('action'),
        }
      : {}),
  }
}

/** The console's own words for a capability key: its note words, else the module's name. */
export function useCapabilityName(key?: string): string | undefined {
  const { t, i18n } = useTranslation(['common', 'settings'])
  if (!key) return undefined
  const own = `common:edition.capabilities.${key}`
  const moduleName = `settings:modules.names.${key}`
  if (i18n.exists(own)) return t(own)
  if (i18n.exists(moduleName)) return t(moduleName)
  return undefined
}

/** The capabilities whose name is plural in every language that changes the verb with it. */
const SEVERAL =
  'skills eventing agent-groups usage access-requests channels routine-policies shared-vaults capabilities claude-agents consoleviews models reporting sessions documents ocr'
/** The ones whose name is plural only in some: «Alertas» for Alerting, «Kosten» for Cost.
 * A language that is not here keeps one form of the sentence (ja, ko, zh). */
const SEVERAL_IN: Readonly<Record<string, string>> = {
  en: 'evals',
  de: 'evals notify session-templates finops',
  es: 'evals notify session-templates',
  fr: 'evals notify session-templates knowledge',
  it: 'evals notify session-templates finops',
  pt: 'evals notify session-templates',
  ru: 'evals notify session-templates knowledge connections',
  uk: 'notify session-templates connections',
}

/** Whether a capability's name takes the plural verb in this language: «Skills are part of». */
export function namesSeveral(
  key: string | undefined,
  language: string,
): boolean {
  const here = SEVERAL_IN[language]
  return !!key && !!here && `${SEVERAL} ${here}`.split(' ').includes(key)
}

/** The quiet tag a refused control carries once its line has been read. */
export function EditionTag({
  edition,
  className,
}: {
  edition: PaidEdition
  className?: string
}) {
  const { t } = useTranslation('common')
  const name =
    edition === 'enterprise'
      ? t('edition.note.contractName')
      : EDITION_NAMES[edition]
  return (
    <Tag className={className}>
      <span aria-hidden="true">{name}</span>
      <span className="sr-only">
        {t('edition.note.tag', { edition: name })}
      </span>
    </Tag>
  )
}

/** The paid edition this server's license holds now, from the server-info the shell already
 * read: a line on the page asks the engine nothing. A build that is not the licensed one, a
 * license that ended and an answer not read yet hold none. */
function useHeldPaidEdition(): PaidEdition | undefined {
  const info = useContext(QueryClientContext)?.getQueryData<{
    edition?: string
    licensed_edition?: string
  }>(queryKeys.serverInfo)
  return commercialBuild(info) && isPaidEdition(info.licensed_edition)
    ? info.licensed_edition
    : undefined
}

/**
 * The line itself: the capability, the edition's whole name, then the way on. Whoever can
 * add a license (the mount decides, by the license tab's own gate) reads its two ways on,
 * Settings > Edition and olivares.ai/pricing, as links where the place can hold them (a
 * toast closes by itself, so there they are plain words); anyone else reads «Ask an
 * administrator.», with no link to a place they cannot use. Where a paid license is held
 * already, adding one is not the way on: the line says which edition the server has and
 * where the editions are compared. An answer that names no edition keeps the engine's
 * sentence.
 */
export function EditionLine({
  refusal,
  canAddLicense,
  capabilityLabel,
  links = false,
}: {
  refusal: EditionRefusal
  canAddLicense: boolean
  capabilityLabel?: string
  links?: boolean
}) {
  const { t, i18n } = useTranslation('common')
  const placedName = useCapabilityName(refusal.capability)
  const held = useHeldPaidEdition()
  const capability = capabilityLabel ?? placedName
  const several = namesSeveral(
    refusal.capability,
    i18n.resolvedLanguage ?? i18n.language,
  )
  const { edition } = refusal
  // The license is held and not activated here: the way on is the engine's command, run by
  // whoever can manage the license, never a purchase.
  if (refusal.notActivated) {
    if (!canAddLicense) return <>{t('edition.note.notActivatedAsk')}</>
    return (
      <>
        {t('edition.note.notActivated')}
        {refusal.activationCommand ? (
          <code className="my-1 block break-all font-mono text-caption">
            {refusal.activationCommand}
          </code>
        ) : null}
      </>
    )
  }
  if (!edition) return <>{refusal.message}</>
  const contracted = edition === 'enterprise'
  const destination = contracted
    ? 'enterprise@olivares.ai'
    : 'olivares.ai/pricing'
  const values = {
    capability,
    edition: contracted
      ? t('edition.note.contractName')
      : EDITION_NAMES[edition],
    destination,
  }
  const destinationWord = links ? (
    <a
      key="1"
      href={contracted ? 'mailto:enterprise@olivares.ai' : PRICING_URL}
      target="_blank"
      rel="noopener noreferrer"
      className={textLink}
    />
  ) : (
    <span key="1" />
  )
  if (!canAddLicense)
    return (
      <>
        {!capability
          ? t('edition.note.lineUnnamedAsk', values)
          : several
            ? t('edition.note.lineAskSeveral', values)
            : t('edition.note.lineAsk', values)}
      </>
    )
  // The ways on are words of the sentence: inline, kept whole, wrapping with the line.
  if (held && held !== edition)
    return (
      <Trans
        t={t}
        i18nKey={
          capability ? 'edition.note.lineHeld' : 'edition.note.lineUnnamedHeld'
        }
        values={{ ...values, held: EDITION_NAMES[held] }}
        components={[<span key="0" />, destinationWord]}
      />
    )
  return (
    <Trans
      t={t}
      i18nKey={
        !capability
          ? 'edition.note.lineUnnamed'
          : several
            ? 'edition.note.lineSeveral'
            : 'edition.note.line'
      }
      values={values}
      components={[
        links ? (
          <AppLink key="0" href={EDITION_SETTINGS} className={textLink} />
        ) : (
          <span key="0" />
        ),
        destinationWord,
      ]}
    />
  )
}

export interface EditionNoteProps {
  /** Localized capability name for an edition without a public route key. */
  capabilityLabel?: string
  refusal: EditionRefusal
  /** Whether this person can add a license in Settings > Edition: decided where the line
   * is mounted, by the license tab's own gate, so this shared component reads no feature. */
  canAddLicense: boolean
  /** What is already stored stays readable and exportable below the edition. */
  readsBelow?: boolean
  /** The note stands in for a whole page (the route gate's): its whole line on every
   * visit, since a tag alone reads as an empty page. Without it, a note beside a control
   * or a refused read is told once and then only tagged. */
  whole?: boolean
  className?: string
}

export function EditionNote({
  refusal,
  canAddLicense,
  capabilityLabel,
  readsBelow = false,
  whole = false,
  className,
}: EditionNoteProps) {
  const { t } = useTranslation('common')
  const { edition } = refusal
  // One entry per capability with the person's dismissed notices, signed with its edition:
  // no secret, no words of the person, and told again if the capability moves. A refusal
  // that names no capability is told each time: it cannot speak for another.
  // A license not activated here is a state to act on, said whole on every visit.
  const told =
    !refusal.notActivated &&
    edition &&
    refusal.capability &&
    `edition-note:${refusal.capability}`
  const [seen] = useState(() => !!told && noticeSeen(told, edition))
  useEffect(() => {
    if (told && !seen) rememberNotice(told, edition)
  }, [told, edition, seen])
  if (seen && edition && !whole)
    return <EditionTag edition={edition} className={className} />
  return (
    <div
      role="status"
      data-slot="edition-note"
      className={cn(
        'flex flex-col gap-1 py-3 text-body text-text-2',
        className,
      )}
    >
      <p>
        <EditionLine
          refusal={refusal}
          canAddLicense={canAddLicense}
          capabilityLabel={capabilityLabel}
          links
        />
      </p>
      {readsBelow ? <p>{t('edition.note.readsBelow')}</p> : null}
    </div>
  )
}
