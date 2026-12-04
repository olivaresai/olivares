// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Honest-by-design inline notices. These encode the product's truth-telling rules so
// every view applies them the same way: a `truncated` aggregate is flagged as
// partial (never a fake exact total); a privileged read says it is self-audited; a
// coverage caveat / not-yet-wired seam is shown, not hidden; a compliance disclaimer
// is always rendered. They are quiet by default: a caption in the place they qualify, not a
// boxed strip above the work: a notice is a toast with one action or an inline state.
import type { ReactNode } from 'react'
import { Info, Plug, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'
import { disclaimerKey } from './disclaimers'
// The `intel` namespace travels with the modules that translate: these are deep-
// imported across features (`@/features/_intel/notices`), where the barrel — and so
// the registration — is never in the chunk.
import './i18n'

type Tone = 'info' | 'warning' | 'neutral'

// The tone is the icon's color; a warning also colors its words, because without a box
// that is all that tells it from a plain note.
const TONE_STYLES: Record<Tone, string> = {
  info: 'text-info',
  warning: 'text-warning',
  neutral: 'text-muted-foreground',
}

/** The generic inline caption every specific notice composes: no box, no fill. */
export function IntelNotice({
  tone = 'neutral',
  icon,
  children,
  className,
}: {
  tone?: Tone
  icon?: ReactNode
  children: ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        'flex items-start gap-2 text-caption leading-relaxed',
        className,
      )}
    >
      {/* Notice icons are decorative — the text body conveys the message — so hide them
          from the a11y tree to avoid a redundant screen-reader announcement (WCAG 1.1.1). */}
      {icon ? (
        <span
          className={cn('mt-px [&_svg]:size-3.5', TONE_STYLES[tone])}
          aria-hidden
        >
          {icon}
        </span>
      ) : null}
      <div
        className={cn(
          'min-w-0',
          tone === 'warning' ? TONE_STYLES.warning : 'text-foreground',
        )}
      >
        {children}
      </div>
    </div>
  )
}

/**
 * The truncated LIST notice — the sibling of `TruncatedNotice`, and not the same: that one speaks of an
 * AGGREGATE that reached the scan cap; this one, of a LIST of rows that the engine returned
 * incomplete (`has_more`).
 *
 * ⛔ THE RULE LIVES HERE, IN A SINGLE PLACE, and that is the reason the component exists. The
 * condition is `has_more && !error`, and both halves cost:
 *
 *   · without `has_more` the notice always shows and declares a truncation that does not exist;
 *   · without `!error` it stays floating over a screen that now only shows the failure — react-query
 *     KEEPS the last good data while flagging the error, so the case is not theoretical: it is an
 *     old, truncated list under a notice that seems to describe what is being seen.
 *
 * I have twelve copies of this condition written by hand in four features and **each one needs its
 * own witness**; writing it a thirteenth time guarantees that one will age differently. The twelve
 * previous ones are unified here as soon as the stack lands.
 *
 * `label` is composed by the caller because the figure that must come out is the LOADED one —`items.length`—, not
 * the ceiling that was requested: interpolating the constant turns the notice into an invented measure.
 */
/**
 * ⛔ THE TRUNCATION RULE, IN A SINGLE PLACE. `has_more === true && !error`.
 *
 * It lives here, and not inside the component, because there are TWO consumers and writing it twice is
 * how they age differently: the notice decides whether to render, and the screen decides whether its figure can
 * keep being called «total». The Codex cross-check pointed it out (F-01, 2026-08-23) when it found a
 * card that rendered «there are more» and underneath «1000 total» — the truncation declared and the figure
 * contradicting it, in the same place.
 *
 * `=== true` and not a truthy: the cast is a TypeScript assertion, not a runtime check, so a
 * `has_more: "false"` from the transport would count as true for being a non-empty
 * string. The earlier external cross-check pointed it out.
 */
export function listaRecortada(query: {
  data?: unknown
  error?: unknown
}): boolean {
  const sobre = query.data as { has_more?: unknown } | undefined
  return sobre?.has_more === true && !query.error
}

export function ListTruncationBadge({
  query,
  label,
  hint,
  className,
  filas,
}: {
  /** The react-query result as is. `data` is `unknown` on purpose: some client routes
   *  are typed that way —residency per workspace, for example— and a narrower type would force
   *  casting in the caller, which is exactly where I do not want decisions. */
  query: { data?: unknown; error?: unknown }
  label: string
  hint?: ReactNode
  className?: string
  /** ⛔ LOADED ROWS, OPTIONAL ON PURPOSE. With `{items: [], has_more: true}` the notice
   *  rendered ON TOP of the empty state: «No active members» and «Loaded 0 rows; there are more» at the
   *  same time, which is a message that contradicts itself. The cross-check measured it (F-04).
   *
   *  It goes as an optional prop and NOT as a change to `listaRecortada` because this component has
   *  102 callers in `web/src` and not all of them pass an envelope with `items`: requiring it inside would turn off
   *  other people's notices SILENTLY, which is worse than the defect it fixes. Whoever can say how many
   *  rows there are, says it; whoever cannot behaves as always. */
  filas?: number
}) {
  if (!listaRecortada(query)) return null
  if (filas !== undefined && filas <= 0) return null
  return (
    <div className={cn('px-3 pt-3', className)}>
      {/* A fact about the list in ONE muted line, never a warning chip and never a banner
          ( V4): a rich hint follows the count on that line, after a middle dot; a
          plain one is its title. */}
      <div
        data-slot="list-truncation"
        title={typeof hint === 'string' ? hint : undefined}
        className="text-caption text-text-3"
      >
        {label}
        {hint != null && typeof hint !== 'string' ? (
          <>
            {' · '}
            <span>{hint}</span>
          </>
        ) : null}
      </div>
    </div>
  )
}

/** Shown when an aggregate hit the scan ceiling (`truncated: true`). */
export function TruncatedNotice({ className }: { className?: string }) {
  const { t } = useTranslation('intel')
  return (
    <IntelNotice tone="warning" icon={<TriangleAlert />} className={className}>
      <span className="font-medium text-warning">{t('notices.truncated')}</span>{' '}
      <span className="text-muted-foreground">
        {t('notices.truncatedHint')}
      </span>
    </IntelNotice>
  )
}

/** A free-text caveat (orchestration coverage, declared-pricing, honest gaps). */
export function CaveatNotice({
  children,
  tone = 'neutral',
  className,
}: {
  children: ReactNode
  tone?: Tone
  className?: string
}) {
  return (
    <IntelNotice tone={tone} icon={<Info />} className={className}>
      <span className="text-muted-foreground">{children}</span>
    </IntelNotice>
  )
}

/** A compliance / forecast disclaimer — always rendered, muted, never hidden.
 *
 *: it is also TRANSLATED, when we recognise it. The text arrives from the
 *  engine (`response.disclaimer`) and the engine speaks only English, so before this
 *  the one sentence whose whole job is to say "this is NOT a certification" reached a
 *  Spanish reader in English — and the reader who most needs that sentence is exactly
 *  the one who does not read English.
 *
 *  Recognition is EXACT (see disclaimers.ts) and the fallback is the engine's own
 *  words, so an unknown or composed disclaimer is passed through untouched rather
 *  than half-translated. The canonical English stays reachable on the element, so the
 *  authoritative wording is never destroyed by the courtesy translation. */
export function DisclaimerNote({
  text,
  className,
}: {
  text?: string
  className?: string
}) {
  const { t } = useTranslation('intel')
  if (!text) return null
  const key = disclaimerKey(text)
  // defaultValue is the engine's text: a missing catalog entry degrades to what the
  // server said, never to a raw `disclaimers.*` key.
  const shown = key ? t(`disclaimers.${key}`, { defaultValue: text }) : text
  const translated = key !== null && shown !== text
  // NO lang attribute. The first version tagged everything unrecognised as lang="en",
  // which was wrong about this component: several views already pass it text that
  // came out of t(...) — observability, executive, erasure, finops — so Spanish,
  // German and Japanese copy was being announced as English by screen readers. We
  // cannot know the language of an arbitrary string, and guessing it is worse than
  // saying nothing. Found by the sol-max contrast.
  return (
    <p
      className={cn(
        'text-caption leading-relaxed text-muted-foreground',
        className,
      )}
      title={translated ? text : undefined}
    >
      {shown}
    </p>
  )
}

/** A neutral "not wired yet" marker for an honest seam (a dependency not connected
 *  whose default is safe) — never dressed up as working. */
export function SeamBadge({ label }: { label?: string }) {
  const { t } = useTranslation('intel')
  return (
    <Badge variant="outline" className="gap-1">
      <Plug className="size-3" />
      {label ?? t('notices.seam')}
    </Badge>
  )
}
