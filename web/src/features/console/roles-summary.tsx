// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ROLES, IN A LINE EACH, beside the people of the organization: what a role can do, so a
// person choosing one reads what it gives before giving it. The five built-in roles, the
// highest first. It says what a role does and never how many people hold it.
import { useTranslation } from 'react-i18next'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { EditionTag } from '@/components/ui/edition-note'
import { useGivenRoles } from './roles-given'

const SUMMARIZED_ROLES = [
  'owner',
  'admin',
  'editor',
  'member',
  'viewer',
] as const

export function RolesSummary() {
  const { t } = useTranslation('console')
  const gives = useGivenRoles()
  return (
    <Card data-testid="roles-summary">
      <CardHeader>
        <div className="min-w-0">
          <CardTitle>{t('members.rolesSummary.title')}</CardTitle>
          <CardDescription>{t('members.rolesSummary.caption')}</CardDescription>
        </div>
      </CardHeader>
      <CardContent>
        <dl
          aria-label={t('members.rolesSummary.title')}
          className="flex flex-col gap-2.5"
        >
          {SUMMARIZED_ROLES.map((role) => (
            <div key={role}>
              <dt className="flex flex-wrap items-center gap-1.5 text-body font-medium text-text">
                {t(`members.roles.${role}`)}
                {role === 'member' && !gives('member') && (
                  <EditionTag edition="business" />
                )}
              </dt>
              <dd className="text-caption text-text-2">
                {t(`members.rolesSummary.sentences.${role}`)}
              </dd>
            </div>
          ))}
        </dl>
      </CardContent>
    </Card>
  )
}
