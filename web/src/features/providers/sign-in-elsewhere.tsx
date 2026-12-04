// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import './i18n'

/** Where a tool signs in with the person's own vendor subscription instead of an API key:
 * AI tools. One sentence and its link, inline, for a header's description or a form's line. */
export function SignInElsewhere() {
  const { t } = useTranslation('providers')
  return (
    <>
      {t('signInElsewhere.text')}{' '}
      <Link
        to={'/agent-tools' as never}
        className="text-text underline underline-offset-2"
      >
        {t('signInElsewhere.link')}
      </Link>
    </>
  )
}
