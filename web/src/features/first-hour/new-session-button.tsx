// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// NEW SESSION, DRAWN ONE WAY wherever a page offers it: the page's one orange action, except
// while a request the person can approve is on the page. That request's Approve is then the
// orange one, and this is a plain tile (`useDecisionOnPage`).
import { Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNewSession } from '@/components/layout/new-session'
import { Button, type ButtonProps } from '@/components/ui/button'
import { useDecisionOnPage } from '@/components/ui/page-actions'
import '@/features/sessions/i18n'

/** The shell's own New session (the start composer on Sessions), unless the page hands its own
 * `onClick`. Drawn only for whoever may start a session: the caller asks. */
export function NewSessionButton(
  props: Pick<ButtonProps, 'onClick' | 'size'> & { 'data-testid'?: string },
) {
  const { t } = useTranslation('sessions')
  const newSession = useNewSession()
  const decision = useDecisionOnPage()
  return (
    <Button
      variant={decision ? 'secondary' : 'primary'}
      data-verb=""
      onClick={newSession}
      {...props}
    >
      <Plus aria-hidden />
      {t('launch')}
    </Button>
  )
}
