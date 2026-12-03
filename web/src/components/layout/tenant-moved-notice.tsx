// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A WRITE REFUSED BECAUSE THE PERSON SWITCHED TENANT IS NEVER SILENT.
//
// The client refuses a write asked in one tenant once the session has left it
// (lib/api/tenant-stamp.ts). The view that asked for it is usually gone by then (a switch unmounts
// the signed-in shell), so nothing of its own would say anything. This host sits beside the
// toaster, outside the shell, and says it for every refusal: which organization the action was
// for, which one the person is in now, and that nothing was sent.
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from '@/components/ui/toaster'
import { onTenantMoved } from '@/lib/api/tenant-stamp'
import { useAuth } from '@/lib/auth/context'
import { grantName, shortId, useOrgs } from './tenant-label'

export function TenantMovedNotice() {
  const { t } = useTranslation('errors')
  const { grants } = useAuth()
  const orgs = useOrgs()
  const named = orgs.data?.items
  useEffect(() => {
    const nameOf = (tenant: string | null): string =>
      tenant === null
        ? t('tenantMovedNone')
        : (named?.find((o) => o.tenant_id === tenant)?.name ??
          grantName(grants, tenant) ??
          shortId(tenant))
    return onTenantMoved((refused) =>
      // One notice per pair: several writes of one switch are one thing to say.
      toast.warning(
        t('tenantMoved', {
          asked: nameOf(refused.askedIn),
          current: nameOf(refused.current),
        }),
        { id: `tenant-moved:${refused.askedIn}:${refused.current}` },
      ),
    )
  }, [t, grants, named])
  return null
}
