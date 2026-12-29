// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// COMPACT INLINE CITATION CHIPS: shown in the composer above the input with hover/click
// preview and 1-click removal, and rendered inline inside sent operator messages and queued rows.
import { Quote, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import {
  citationExcerpt,
  parseAssistantCitations,
  type AssistantCitation,
  type DraftCitation,
} from './citations'
import './i18n'

/** Hover/click detail popover showing the full cited excerpt and surrounding context. */
function CitationPreview({ citation }: { citation: AssistantCitation }) {
  const { t } = useTranslation('sessions')
  return (
    <PopoverContent
      side="top"
      align="start"
      className="w-80 max-w-[calc(100vw-2rem)]"
    >
      <p className="mb-1 flex items-center gap-1.5 text-overline font-medium text-text-2">
        <Quote aria-hidden className="size-3 shrink-0" />
        {t('conversation.citation.previewTitle')}
      </p>
      <blockquote className="max-h-48 overflow-auto whitespace-pre-wrap break-words border-l-2 border-line-strong pl-2.5 text-body text-text">
        {citation.prefix ? (
          <span className="text-text-3">…{citation.prefix}</span>
        ) : null}
        <span>{citation.text}</span>
        {citation.suffix ? (
          <span className="text-text-3">{citation.suffix}…</span>
        ) : null}
      </blockquote>
    </PopoverContent>
  )
}

/** Compact inline chip tray inside the composer for structured assistant citations. */
export function ComposerCitationTray({
  citations,
  onRemove,
}: {
  citations: readonly DraftCitation[]
  onRemove: (id: string) => void
}) {
  const { t } = useTranslation('sessions')
  const [openId, setOpenId] = useState<string | null>(null)
  if (citations.length === 0) return null
  return (
    <ul
      aria-label={t('conversation.citation.tray')}
      data-testid="composer-citation-tray"
      className="flex flex-wrap items-center gap-1.5 px-4 pt-3"
    >
      {citations.map((entry, index) => {
        const excerpt = citationExcerpt(entry.citation.text, 48)
        const isOpen = openId === entry.id
        return (
          <li
            key={entry.id}
            data-testid="composer-citation-chip"
            className="inline-flex max-w-full items-center gap-1 rounded-full border border-line bg-surface py-0.5 pr-1 pl-2 text-caption text-text transition-colors hover:border-line-strong"
          >
            <Popover
              open={isOpen}
              onOpenChange={(next) => setOpenId(next ? entry.id : null)}
            >
              <Tooltip open={isOpen ? false : undefined} delayDuration={150}>
                <TooltipTrigger asChild>
                  <PopoverTrigger asChild>
                    <button
                      type="button"
                      aria-label={t('conversation.citation.chipAria', {
                        n: index + 1,
                        excerpt,
                      })}
                      className="inline-flex min-w-0 max-w-60 items-center gap-1 text-left outline-none focus-ring"
                    >
                      <Quote
                        aria-hidden
                        className="size-3 shrink-0 text-text-2"
                      />
                      <span className="truncate">“{excerpt}”</span>
                    </button>
                  </PopoverTrigger>
                </TooltipTrigger>
                <TooltipContent side="top" className="max-w-xs">
                  <span className="line-clamp-3 whitespace-pre-wrap break-words">
                    {entry.citation.text}
                  </span>
                </TooltipContent>
              </Tooltip>
              <CitationPreview citation={entry.citation} />
            </Popover>
            <Tooltip delayDuration={150}>
              <TooltipTrigger asChild>
                <button
                  type="button"
                  aria-label={t('conversation.citation.remove', {
                    n: index + 1,
                  })}
                  onClick={() => onRemove(entry.id)}
                  className="grid size-4 shrink-0 place-items-center rounded-full text-text-2 outline-none hover:bg-hover hover:text-text focus-ring"
                >
                  <X aria-hidden className="size-3" />
                </button>
              </TooltipTrigger>
              <TooltipContent side="top">
                {t('conversation.citation.remove', { n: index + 1 })}
              </TooltipContent>
            </Tooltip>
          </li>
        )
      })}
    </ul>
  )
}

/** Single read-only inline citation chip inside a sent operator message or queued row. */
export function InlineCitationChip({
  citation,
  index,
  compact = false,
}: {
  citation: AssistantCitation
  index: number
  compact?: boolean
}) {
  const { t } = useTranslation('sessions')
  const [open, setOpen] = useState(false)
  const excerpt = citationExcerpt(citation.text, compact ? 40 : 56)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <Tooltip open={open ? false : undefined} delayDuration={150}>
        <TooltipTrigger asChild>
          <PopoverTrigger asChild>
            <button
              type="button"
              data-testid="message-citation-chip"
              aria-label={t('conversation.citation.chipAria', {
                n: index + 1,
                excerpt,
              })}
              onClick={(e) => e.stopPropagation()}
              className={cn(
                'inline-flex max-w-full items-center gap-1 rounded-full border border-line bg-raised px-2 py-0.5 align-baseline text-caption text-text-2 transition-colors outline-none hover:border-line-strong hover:text-text focus-ring',
                compact ? 'max-w-52' : 'max-w-72',
              )}
            >
              <Quote aria-hidden className="size-3 shrink-0" />
              {/* `self-baseline`: the chip stands on the line of its words, not of its icon. */}
              <span className="self-baseline truncate">“{excerpt}”</span>
            </button>
          </PopoverTrigger>
        </TooltipTrigger>
        <TooltipContent side="top" className="max-w-xs">
          <span className="line-clamp-3 whitespace-pre-wrap break-words">
            {citation.text}
          </span>
        </TooltipContent>
      </Tooltip>
      <CitationPreview citation={citation} />
    </Popover>
  )
}

/** Renders an operator or queued message, turning `[assistant-quote-N]` markers into compact chips
 * and stripping the trailing `<assistant_citations>` JSON block. */
export function CitedMessageText({
  text,
  compact = false,
}: {
  text: string
  compact?: boolean
}) {
  const parsed = parseAssistantCitations(text)
  if (!parsed.hasCitations) return <>{text}</>
  const indexOfId = (id: string) => {
    const idx = parsed.citations.findIndex((c) => c.id === id)
    return idx >= 0 ? idx : 0
  }
  const hasBody = parsed.bodySegments.some(
    (s) => s.kind === 'citation' || s.value.trim().length > 0,
  )
  return (
    <span className="inline-flex min-w-0 flex-col gap-1.5">
      {parsed.leadingCitations.length > 0 ? (
        <span
          data-testid="message-citations"
          className="flex flex-wrap items-center gap-1.5"
        >
          {parsed.leadingCitations.map((entry) => (
            <InlineCitationChip
              key={entry.id}
              citation={entry.citation}
              index={indexOfId(entry.id)}
              compact={compact}
            />
          ))}
        </span>
      ) : null}
      {hasBody ? (
        <span className="whitespace-pre-wrap break-words">
          {parsed.bodySegments.map((seg, i) =>
            seg.kind === 'text' ? (
              <span key={i}>{seg.value}</span>
            ) : (
              <span key={i} className="mx-0.5 inline-flex align-baseline">
                <InlineCitationChip
                  citation={seg.citation}
                  index={indexOfId(seg.id)}
                  compact={compact}
                />
              </span>
            ),
          )}
        </span>
      ) : null}
    </span>
  )
}
