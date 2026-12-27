// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useEffect, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { EmptyState } from '@/components/ui/empty-state'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useAuth } from '@/lib/auth/context'
import { useWorkspaceStore } from '@/stores/workspace'

/** The most rows one page of the list holds (`maxLimit`, sqlstore/generic.go). */
const WORKSPACE_PAGE = 1000

/**
 * The state of a page that works in one workspace while the scope says «all». With one
 * workspace there is nothing to ask: «all» and it are the same work, so it is taken and the
 * page opens. A member who belongs to one is in it already. Only a choice between several is
 * put to the person, here, where they are told it is needed; the switcher keeps its own rule.
 */
export function WorkspaceRequiredState({
  icon,
  title,
  description,
}: {
  icon?: ReactNode
  title: ReactNode
  description: NonNullable<ReactNode>
}) {
  const { t } = useTranslation('shared')
  const { activeTenant, can, confinedWorkspace } = useAuth()
  const setActiveWorkspace = useWorkspaceStore((s) => s.setActiveWorkspace)
  // The list is read by who may read the organization (the route's permission): asked for
  // anyone else it is a refusal in their browser and nothing on the screen.
  const mayList = !!activeTenant && !confinedWorkspace && can('tenant:read')
  const { data, isLoading } = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant, { limit: WORKSPACE_PAGE }),
    queryFn: () => consoleApi.listWorkspaces({ limit: WORKSPACE_PAGE }),
    enabled: mayList,
    staleTime: 60_000,
  })
  const workspaces = (data?.items ?? []).filter((w) => w.status === 'active')
  const only =
    workspaces.length === 1 && !data?.has_more ? workspaces[0] : undefined
  const takenId = confinedWorkspace || only?.id
  const takenName = only?.name

  useEffect(() => {
    if (takenId) setActiveWorkspace(takenId, takenName)
  }, [takenId, takenName, setActiveWorkspace])

  if (takenId || isLoading) return <Skeleton className="h-40 w-full" />

  // Nothing to offer is not a reason to invent a control: the sentence stands on its own.
  const action =
    workspaces.length > 0 ? (
      <Select
        onValueChange={(id) => {
          const w = workspaces.find((x) => x.id === id)
          if (w) setActiveWorkspace(w.id, w.name)
        }}
      >
        <SelectTrigger
          className="w-56"
          aria-label={t('workspaceRequired.choose')}
        >
          <SelectValue placeholder={t('workspaceRequired.choose')} />
        </SelectTrigger>
        <SelectContent>
          {workspaces.map((w) => (
            <SelectItem key={w.id} value={w.id}>
              {w.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    ) : null

  return (
    <EmptyState
      icon={icon}
      title={title}
      description={description}
      action={action}
    />
  )
}
