// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { useEditionBadge } from './use-edition-badge'

export function EditionBadge({
  compact = false,
  text = false,
}: {
  compact?: boolean
  /** Text, not an image: inside a menu, which owns only items, groups and separators, the
   * badge is read as its words (the edition's full name), not as an image. */
  text?: boolean
}) {
  const { t } = useTranslation('settings')
  const { edition, shown } = useEditionBadge()
  if (!edition || !shown) return null
  const name = t(`edition.badge.${edition}`)
  const fullName = t('edition.badge.accessibleName', { edition: name })
  const word = compact ? t(`edition.badge.${edition}Short`) : name
  return (
    <Badge
      variant="neutral"
      data-trust-chrome=""
      {...(text ? {} : { role: 'img', 'aria-label': fullName })}
      className="h-auto min-h-[22px] max-w-full min-w-0 bg-muted/50 whitespace-normal text-foreground"
    >
      {text ? (
        <>
          <span aria-hidden="true">{word}</span>
          <span className="sr-only">{fullName}</span>
        </>
      ) : (
        word
      )}
    </Badge>
  )
}
