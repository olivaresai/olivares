// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The Connections place in administration (journey 9, Business steps 1, 2 and 9). Where the
// edition slot holds the Business surface and the installation's license covers Olivares AI
// Business, it mounts that surface; below Olivares AI Business, by the licensed edition or in a
// Community build without the slot, the place is one calm line naming Olivares AI Business and
// makes no request. Anyone other than a system administrator reads that the setting is for the
// whole installation.
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { SystemAdminOnly } from '@/components/layout/system-admin-only'
import { EditionNote } from '@/components/ui/edition-note'
import { StateBlock } from '@/components/ui/state-block'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { commercialEdition, editionCovers } from './commercial-edition'
import './i18n'

const Connections = EDITION_SLOTS.Connections

export function ConnectionsTab() {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant, isSuperadmin } = useAuth()
  const info = useServerInfo()

  if (!isSuperadmin) {
    return (
      <div className="pt-4">
        <SystemAdminOnly />
      </div>
    )
  }

  const held =
    info.data === undefined
      ? undefined
      : editionCovers(commercialEdition(info.data), 'business')

  const header = (
    <div>
      <h2 className="text-heading text-foreground">
        {t('console:connections.title')}
      </h2>
      <p className="max-w-2xl text-body text-muted-foreground">
        {t('console:connections.caption')}
      </p>
    </div>
  )

  if (!Connections || held === false) {
    return (
      <div className="flex flex-col gap-4 pt-4">
        {header}
        <EditionNote
          refusal={{
            edition: 'business',
            capability: 'connections',
            message: t('common:edition.capabilities.connections'),
          }}
          canAddLicense={isSuperadmin}
          whole
        />
      </div>
    )
  }

  if (held === undefined && info.isError) {
    return (
      <div className="flex flex-col gap-4 pt-4">
        {header}
        <QueryErrorState error={info.error} retry={() => void info.refetch()} />
      </div>
    )
  }

  if (held === undefined) {
    return (
      <div className="flex flex-col gap-4 pt-4">
        {header}
        <StateBlock state="loading" />
      </div>
    )
  }

  // Whatever was open belonged to the organization before: another one mounts afresh.
  return <Connections key={activeTenant ?? ''} />
}
