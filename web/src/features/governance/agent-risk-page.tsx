// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A page of its own (row 2): Rules keeps one job per page, so this section left the
// Permissions page. Its old link, /permissions?tab=agent-risk, lands here.
import { ShieldQuestionMark } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { PageHeader } from '@/components/ui/page-header'
import { RecordingNoticeSlot } from '@/features/recording-notice-slot'
import { AgentRiskView } from './agent-risk-view'
import './i18n'

export default function AgentRiskPage() {
  const { t } = useTranslation('governance')
  return (
    <div className="flex flex-col gap-5 pb-10">
      <PageHeader
        title={t('tabs.agentRisk')}
        description={t('pages.agentRisk')}
        icon={ShieldQuestionMark}
      />
      <RecordingNoticeSlot namespace="governance" />
      <AgentRiskView />
    </div>
  )
}
