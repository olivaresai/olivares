// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// BackupsView — the top-level DR management view, superadmin-only. Two tabs:
// "Backups" (list + create + restore) and "Schedule" (automated cadence config). The
// permission gate lives at the route level; this view assumes the caller is authorized.
import { useQuery } from '@tanstack/react-query'
import { DatabaseBackup, Plus, Upload } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useTabParam } from '@/lib/hooks/use-tab-param'
import { Button } from '@/components/ui/button'
import { PageHeader } from '@/components/ui/page-header'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { drApi, drKeys } from './api'
import { BackupList } from './backup-list'
import {
  BackupSchedule,
  BackupProtectionStatus,
  BackupScheduleSummary,
} from './backup-schedule'
import { BackupTriggerDialog } from './backup-trigger-dialog'
import { PendingRestores } from './pending-restores'
import { RestoreDialog } from './restore-dialog'
import './i18n'

const BACKUP_TABS = ['backups', 'schedule'] as const

export function BackupsView() {
  const { t } = useTranslation('backups')
  const [tab, setTab] = useTabParam(BACKUP_TABS)
  const [triggerOpen, setTriggerOpen] = useState(false)
  const [restoreOpen, setRestoreOpen] = useState(false)
  const createButton = useRef<HTMLButtonElement>(null)
  const restoreButton = useRef<HTMLButtonElement>(null)

  const backupsQ = useQuery({
    queryKey: drKeys.backups(),
    queryFn: () => drApi.listBackups(),
  })
  // The schedule names the copy its last restore test checked.
  const scheduleQ = useQuery({
    queryKey: drKeys.schedule(),
    queryFn: () => drApi.getSchedule(),
  })

  return (
    <div className="flex flex-col gap-5 pb-10">
      <PageHeader
        title={t('title')}
        description={t('description')}
        icon={DatabaseBackup}
        actions={
          <Button
            ref={restoreButton}
            variant="secondary"
            onClick={() => setRestoreOpen(true)}
          >
            <Upload className="size-4" />
            {t('actions.restore')}
          </Button>
        }
        primaryAction={
          <Button
            ref={createButton}
            variant="primary"
            onClick={() => setTriggerOpen(true)}
          >
            <Plus className="size-4" />
            {t('actions.createBackup')}
          </Button>
        }
      />

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="backups">{t('tabs.backups')}</TabsTrigger>
          <TabsTrigger value="schedule">{t('tabs.schedule')}</TabsTrigger>
        </TabsList>

        <TabsContent value="backups">
          <BackupProtectionStatus backups={backupsQ.data?.items ?? []} />
          <PendingRestores />
          <BackupList
            data={backupsQ.data?.items ?? []}
            isLoading={backupsQ.isLoading}
            error={backupsQ.error}
            onRetry={() => backupsQ.refetch()}
            checked={scheduleQ.data}
          />
          <BackupScheduleSummary />
        </TabsContent>

        <TabsContent value="schedule">
          <BackupSchedule />
        </TabsContent>
      </Tabs>

      <BackupTriggerDialog
        open={triggerOpen}
        onOpenChange={setTriggerOpen}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          createButton.current?.focus()
        }}
      />

      <RestoreDialog
        open={restoreOpen}
        onOpenChange={setRestoreOpen}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          restoreButton.current?.focus()
        }}
      />
    </div>
  )
}

export default BackupsView
