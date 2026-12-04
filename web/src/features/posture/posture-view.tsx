// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { PageHeader } from '@/components/ui/page-header'
import { useAuth } from '@/lib/auth/context'
import { postureKeys } from './api'
import { PostureCard } from './posture-card'
import './i18n'

/** The Community security page: the posture, under the page's one heading. */
export default function PostureView() {
  const { t } = useTranslation(['posture', 'nav', 'common'])
  const { activeTenant } = useAuth()
  const queryClient = useQueryClient()
  return (
    <div className="mx-auto flex w-full max-w-[880px] flex-col gap-4">
      <PageHeader
        title={t('nav:items.securityPosture')}
        description={t('pageDescription')}
      />
      <div className="flex justify-end">
        <Button
          variant="outline"
          size="sm"
          onClick={() =>
            void queryClient.invalidateQueries({
              queryKey: postureKeys.posture(activeTenant),
            })
          }
        >
          {t('common:actions.refresh')}
        </Button>
      </div>
      <PostureCard />
    </div>
  )
}
