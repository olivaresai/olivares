// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { AppLink } from '@/components/ui/app-link'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { EstateStatus } from './estate-status'
import { estateOwnerHref } from './owner-links'
import type { EstateNode } from './types'
import { currentLocale } from '@/lib/i18n'

/** Where no fill is held (a console without the Work folder) the inspector has no work
 * part: no dependency lines, no panel, no dialog. */
const useNoWorkDetail = (): {
  dependencies: ReactNode
  panel: ReactNode
  dialog: ReactNode
} => ({ dependencies: null, panel: null, dialog: null })

export function EstateInspector({
  tenant,
  lifetime,
  node,
  nodes,
  sourceReadAt,
  canWriteWork,
  canOpenOwner,
  isCurrent,
  onClose,
  onRefresh,
  onRestoreFocus,
}: {
  tenant: string | null
  lifetime: number
  node: EstateNode
  nodes: EstateNode[]
  sourceReadAt?: string
  canWriteWork: boolean
  canOpenOwner: boolean
  isCurrent: () => boolean
  onClose: () => void
  onRefresh: () => void
  onRestoreFocus: () => void
}) {
  const { t } = useTranslation('estate')
  // The same hook on every render of a build: a slot is filled or not at load.
  const useWorkDetail = EDITION_SLOTS.EstateWork?.useDetail ?? useNoWorkDetail
  const work = useWorkDetail({
    tenant,
    lifetime,
    node,
    nodes,
    canWriteWork,
    isCurrent,
    onRefresh,
  })
  const related = nodes.filter(
    (other) =>
      (other.kind === 'folder' && other.ref === node.folderRef) ||
      (other.kind === 'workspace' && other.ref === node.workspaceId) ||
      (node.kind === 'workspace' && other.workspaceId === node.ref) ||
      (node.kind === 'folder' && other.folderRef === node.ref),
  )

  return (
    <>
      <Sheet
        open
        onOpenChange={(open) => {
          if (!open) onClose()
        }}
      >
        <SheetContent
          className="overflow-y-auto"
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            onRestoreFocus()
          }}
        >
          <SheetHeader>
            <SheetTitle className="break-words">{node.label}</SheetTitle>
            <SheetDescription>
              {t('kinds.' + node.kind)} · {t('configured')}
            </SheetDescription>
          </SheetHeader>
          <dl className="space-y-3 text-body">
            <div>
              <dt className="text-text-3">{t('reference')}</dt>
              <dd className="font-mono break-all">{node.ref}</dd>
            </div>
            <div>
              <dt className="text-text-3">{t('status')}</dt>
              <dd>
                <EstateStatus node={node} />
              </dd>
            </div>
          </dl>
          {sourceReadAt && (
            <p className="text-caption text-text-2">
              {t('readAt', {
                time: new Date(sourceReadAt).toLocaleString(currentLocale()),
              })}
            </p>
          )}
          <h2 className="text-body font-semibold">{t('relationships')}</h2>
          <ul className="space-y-3 text-body">
            {related.map((other) => (
              <li key={other.kind + ':' + other.ref} className="break-words">
                {other.kind === 'folder' || node.kind === 'folder'
                  ? t('folderRelation', {
                      session:
                        node.kind === 'session' ? node.label : other.label,
                      folder: node.kind === 'folder' ? node.label : other.label,
                    })
                  : t('workspaceRelation', {
                      resource:
                        node.kind === 'workspace' ? other.label : node.label,
                      workspace:
                        node.kind === 'workspace' ? node.label : other.label,
                    })}
              </li>
            ))}
            {work.dependencies}
          </ul>
          {node.kind === 'session' && (
            <div className="space-y-2 text-body">
              <p>
                {node.peerMode === 'same-template'
                  ? t('peerRule')
                  : t('peerExplicit')}
              </p>
              <p className="text-text-2">{t('peerHelp')}</p>
            </div>
          )}
          {work.panel}
          {related.length === 0 &&
            node.kind !== 'work' &&
            node.kind !== 'session' && (
              <p className="text-body text-text-2">{t('none')}</p>
            )}
          {canOpenOwner && (
            <Button asChild>
              <AppLink href={estateOwnerHref(node)}>
                {t('openOwner', { resource: t('kinds.' + node.kind) })}
              </AppLink>
            </Button>
          )}
        </SheetContent>
      </Sheet>
      {work.dialog}
    </>
  )
}
