// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A CHANGED FILE UNDER ITS ROW: the lines it changed, read where the list is, with the mark
// of a file already reviewed, the way to the person's editor and the way to the large view,
// which compares side by side, takes a comment on a line and stages one change at a time.
import { Maximize2 } from 'lucide-react'
import { useMemo, type MouseEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { formatInt } from '@/lib/format'
import { DiffLines } from './diff-lines'
import { fileDiff } from './file-diff'
import './i18n'

/** The lines drawn under a row; a longer diff says how many it has and opens large. */
const LINES_IN_PLACE = 200

/** The row keeps the focus while the large view is open, so closing it comes back to the
 * file: the button that opened it can be under another row by then. */
const fromTheRow = (enlarge: () => void) => (e: MouseEvent<HTMLElement>) => {
  e.currentTarget
    .closest('[role="listitem"]')
    ?.querySelector<HTMLElement>('button')
    ?.focus()
  enlarge()
}

/** The lines one file changed between two texts, numbered, in a well named by `label`. */
export function FileLines({
  label,
  original,
  modified,
  onEnlarge,
}: {
  label: string
  original: string
  modified: string
  onEnlarge: () => void
}) {
  const { t } = useTranslation('sessions')
  const diff = useMemo(() => fileDiff(original, modified), [original, modified])
  const total = diff.lines.length
  if (!total)
    return (
      <p className="text-caption text-muted-foreground">{t('changes.same')}</p>
    )
  return (
    <>
      <DiffLines
        whole
        data-testid="changes-file"
        label={label}
        className="max-h-80"
        diff={
          total > LINES_IN_PLACE
            ? { ...diff, lines: diff.lines.slice(0, LINES_IN_PLACE) }
            : diff
        }
      />
      {total > LINES_IN_PLACE ? (
        <Button
          variant="ghost"
          size="sm"
          className="self-start"
          onClick={fromTheRow(onEnlarge)}
        >
          {t('conversation.call.showAll', {
            count: total,
            lines: formatInt(total),
          })}
        </Button>
      ) : null}
    </>
  )
}

/** The file under its row: what `children` says of it, then what a person does with it. */
export function FileInPlace({
  reviewed,
  onReviewed,
  editor,
  onEnlarge,
  children,
}: {
  /** Undefined where there is no comparison to have reviewed. */
  reviewed?: boolean
  onReviewed: (reviewed: boolean) => void
  /** The link that opens the file in the person's editor. */
  editor?: ReactNode
  onEnlarge: () => void
  children: ReactNode
}) {
  const { t } = useTranslation('shared')
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      {children}
      <div className="flex min-w-0 flex-wrap items-center gap-x-1">
        {reviewed === undefined ? null : (
          <label className="flex items-center gap-2 text-caption">
            <Checkbox
              checked={reviewed}
              onCheckedChange={(checked) => onReviewed(checked === true)}
            />
            {t('diff.reviewed')}
          </label>
        )}
        <span className="flex-1" />
        {editor}
        <Button
          variant="ghost"
          size="sm"
          onClick={fromTheRow(onEnlarge)}
          offlineOk
        >
          <Maximize2 aria-hidden="true" />
          {t('diff.maximize')}
        </Button>
      </div>
    </div>
  )
}
