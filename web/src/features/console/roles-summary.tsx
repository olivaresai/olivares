// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ROLES, IN A SENTENCE EACH, under the people of the organization (CONCEPT §4.15): what a role
// can do, so a person choosing one reads what it gives before giving it. The five built-in roles,
// the highest first. It says what a role does and never how many people hold it: no text counts people.
import { useTranslation } from 'react-i18next'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'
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
    <section data-testid="roles-summary" className="flex flex-col gap-2 pt-2">
      <div>
        <h2 className="text-body font-semibold text-foreground">
          {t('members.rolesSummary.title')}
        </h2>
        <p className="max-w-2xl text-body text-muted-foreground">
          {t('members.rolesSummary.caption')}
        </p>
      </div>
      <div className="overflow-hidden rounded-lg border border-border">
        <XScroll accessibleLabel={t('members.rolesSummary.title')}>
          <StaticTable aria-label={t('members.rolesSummary.title')}>
            <thead>
              <tr>
                <th>{t('members.rolesSummary.role')}</th>
                <th>{t('members.rolesSummary.can')}</th>
              </tr>
            </thead>
            <tbody>
              {SUMMARIZED_ROLES.map((role) => (
                <tr key={role}>
                  <th scope="row" className="font-medium text-foreground">
                    <span className="inline-flex flex-wrap items-center gap-1.5">
                      {t(`members.roles.${role}`)}
                      {role === 'member' && !gives('member') && (
                        <EditionTag edition="business" />
                      )}
                    </span>
                  </th>
                  <td className="text-muted-foreground">
                    {t(`members.rolesSummary.sentences.${role}`)}
                  </td>
                </tr>
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      </div>
    </section>
  )
}
