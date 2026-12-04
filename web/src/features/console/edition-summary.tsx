// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE EDITION SUMMARY (, B5 step 8; EDITIONS.md rule 2.5). A server whose licence
// lapsed, or holds a lower edition than the modules it runs, deletes nothing: what those
// modules stored stays readable and exportable, and only adding to them stops. The engine
// says which modules run above the running edition (GET /v1/console/edition/summary); this
// is its one summary on the Edition page, by the edition each needs. Nothing is drawn while
// every running module is covered.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { EDITION_NAMES, useCapabilityName } from '@/components/ui/edition-note'
import { consoleApi, consoleKeys, type EditionSummaryDTO } from './api'

type Need = EditionSummaryDTO['needs'][number]

function CapabilityName({
  capability,
}: {
  capability: Need['capabilities'][number]
}) {
  return <>{useCapabilityName(capability.capability) ?? capability.title}</>
}

export function EditionSummary() {
  const { t } = useTranslation('console')
  const summary = useQuery({
    queryKey: consoleKeys.editionSummary(),
    queryFn: () => consoleApi.getEditionSummary(),
  })
  const data = summary.data
  if (!data || data.needs.length === 0) return null
  return (
    <section
      data-slot="edition-summary"
      aria-labelledby="edition-summary-title"
      className="flex flex-col gap-2"
    >
      <h3
        id="edition-summary-title"
        className="text-body font-medium text-text"
      >
        {t('license.summary.title')}
      </h3>
      <p className="text-body text-text-2">
        {t('license.summary.body', { edition: EDITION_NAMES[data.edition] })}
      </p>
      <BoxedList role="list">
        {data.needs.map((need) => (
          <BoxedListRow
            key={need.edition}
            role="listitem"
            className="flex-wrap gap-x-3.5 gap-y-1"
          >
            <span className="shrink-0 text-body font-medium text-text">
              {t('license.summary.needs', {
                edition: EDITION_NAMES[need.edition],
              })}
            </span>
            <span className="min-w-0 text-body text-text-2">
              {need.capabilities.map((c, i) => (
                <span key={c.capability}>
                  {i > 0 ? ', ' : null}
                  <CapabilityName capability={c} />
                </span>
              ))}
            </span>
          </BoxedListRow>
        ))}
      </BoxedList>
    </section>
  )
}
