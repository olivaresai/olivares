// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from './button'
import { Notice } from './notice'

/** Somebody else saved what the person is changing (useHeldVersion). Beside it the form's own
 * Save reads «Save mine over it» (`newerVersion.saveOver`), so neither version goes unsaid. */
export function NewerVersionNotice({ onLoad }: { onLoad: () => void }) {
  const { t } = useTranslation('common')
  return (
    <Notice
      tone="warn"
      role="alert"
      icon={<TriangleAlert />}
      action={
        <Button type="button" variant="secondary" size="sm" onClick={onLoad}>
          {t('newerVersion.load')}
        </Button>
      }
    >
      {t('newerVersion.saved')}
    </Notice>
  )
}
