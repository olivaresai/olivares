// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Providers: the API keys sessions run with, and the governed references to keys held at
// the provider beside them; in a tab of their own, the keys that are the person's. One page
// per concept: the tools and their profiles are AI tools. Its route reads under the key tier.
import { useQuery } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { PageHeader } from '@/components/ui/page-header'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useAuth } from '@/lib/auth/context'
import { useTabParam } from '@/lib/hooks/use-tab-param'
import { providerKeys, providersApi } from './api'
import { useProviderBoundary } from './auth-boundary'
import { ProviderKeyReferences } from './key-references'
import { MyVendorKeys, useKeepsOwnKeys } from './my-vendor-keys'
import { ApiKeys } from './providers-view'
import { SignInElsewhere } from './sign-in-elsewhere'

export function ProvidersPage() {
  const boundary = useProviderBoundary()
  return <Providers key={boundary.key} epoch={boundary.epoch} />
}

function Providers({ epoch }: { epoch: number }) {
  const { t } = useTranslation('providers')
  const { can, activeTenant } = useAuth()
  // The page's verb, for whoever may read and add keys: one without the read would get
  // a button to a list they cannot see.
  const [adding, setAdding] = useState(false)
  const canAdd = can('sessions:provider:read') && can('sessions:provider:write')
  // The list's own read (one cache entry with the list's): while it holds no key, its empty
  // state carries the verb as the screen's one primary, and this copy steps back ( V1).
  const list = useQuery({
    queryKey: providerKeys.list(activeTenant, epoch),
    queryFn: ({ signal }) => providersApi.list(undefined, { signal }),
    enabled: canAdd,
  })
  const empty = list.isSuccess && list.data.items.length === 0
  // Their tier is the models module's own: off, they are not offered.
  const keyReferences = can('models:keys:read')
  const keepsOwnKeys = useKeepsOwnKeys()
  const [tab, setTab] = useTabParam(keepsOwnKeys ? ['keys', 'mine'] : ['keys'])
  const keys = (
    <div className="flex min-w-0 flex-col gap-6">
      <ApiKeys adding={adding} onAddingChange={setAdding} />
      {keyReferences ? <ProviderKeyReferences /> : null}
    </div>
  )
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <PageHeader
        title={t('title')}
        description={<SignInElsewhere />}
        primaryAction={
          // Its form is the list's: beside the person's own keys each vendor has its own.
          canAdd && tab === 'keys' ? (
            <Button
              variant={empty ? 'secondary' : 'primary'}
              onClick={() => setAdding(true)}
            >
              <Plus aria-hidden />
              {t('section.add')}
            </Button>
          ) : undefined
        }
      />
      {keepsOwnKeys ? (
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList aria-label={t('title')}>
            <TabsTrigger value="keys">{t('section.title')}</TabsTrigger>
            <TabsTrigger value="mine">{t('mine.title')}</TabsTrigger>
          </TabsList>
          <TabsContent value="keys">{keys}</TabsContent>
          <TabsContent value="mine">
            <MyVendorKeys />
          </TabsContent>
        </Tabs>
      ) : (
        keys
      )}
    </div>
  )
}
