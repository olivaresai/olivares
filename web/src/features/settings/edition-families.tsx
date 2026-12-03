// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { consoleApi, consoleKeys } from '@/features/console/api'

/** The four business capability families, in the canon's order (`fusedCanonAddonIDs` in
 * cmd/olivares/cmd_license.go, generated from commercial/pack-composition.json). */
const FAMILIES = [
  'regulated',
  'ai-runtime-security',
  'compliance-packs',
  'identity-scale',
] as const

/** Settings › Edition on a Community build: «what the license activates», the four families
 * with a state each. A Community build has no activation read (GET /v1/console/activation
 * answers 501 there), so the state is read from the license itself: `addons` names the
 * families the verified license holds as add-on grants. The build stays Community whatever the
 * license says, so a held family says where it runs. Same read and key as the license panel. */
export function EditionFamilies() {
  const { t } = useTranslation('settings')
  const license = useQuery({
    queryKey: consoleKeys.license(),
    queryFn: () => consoleApi.getLicense(),
  })
  if (!license.isSuccess) return null
  const tier = license.data.licensed_edition ?? license.data.plan
  if (tier !== 'business' && tier !== 'enterprise') return null
  const held = new Set(license.data.addons ?? [])
  return (
    <section
      aria-labelledby="edition-families"
      className="mt-4 flex flex-col gap-2"
    >
      <h2 id="edition-families" className="text-body font-medium text-text">
        {t('edition.familiesTitle')}
      </h2>
      <p className="text-caption text-text-2">{t('edition.familiesNote')}</p>
      <BoxedList role="list" aria-labelledby="edition-families">
        {FAMILIES.map((id) => {
          const has = held.has(id)
          return (
            <BoxedListRow
              key={id}
              role="listitem"
              className="flex-wrap justify-between"
            >
              <span className="text-body text-text">
                {t(`edition.families.${id}`)}
              </span>
              <Badge
                variant={has ? 'success' : 'neutral'}
                className="max-w-full whitespace-normal text-left"
              >
                {t(has ? 'edition.familyIn' : 'edition.familyNotIn')}
              </Badge>
            </BoxedListRow>
          )
        })}
      </BoxedList>
    </section>
  )
}
