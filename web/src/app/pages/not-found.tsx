// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Link, useLocation } from '@tanstack/react-router'
import { Compass, Package } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { viewById, viewLabel } from '@/features/navigation/model'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import {
  BUSINESS_URL,
  editionPageInfo,
  isBusinessOnlyPath,
} from '@/features/business-build'
import { EditionRefusalNote } from '@/components/layout/query-error-state'
import {
  EDITION_NAMES,
  EditionNote,
  useCapabilityName,
  type PaidEdition,
} from '@/components/ui/edition-note'

function GoToNow() {
  const { t } = useTranslation('errors')
  return (
    <Button asChild variant="primary" size="sm">
      <Link to={viewById('home')!.path}>{t('boundary.goToNow')}</Link>
    </Button>
  )
}

/**
 * A bookmark of a page this edition does not include (route-census.json `business_paths`):
 * calm, never a failure. It names Business once, says the person's data and pages stay the
 * same, and its one act opens Settings > Edition («View editions»), with a quiet link to
 * Business beside it. No button offers the Business action, so nothing in Community starts
 * what only Business performs.
 */
function BusinessNotice() {
  const { t } = useTranslation('errors')
  return (
    <>
      <h1 className="sr-only">{t('businessOnly.heading')}</h1>
      <EmptyState
        icon={<Package />}
        title={t('businessOnly.heading')}
        description={t('businessOnly.description')}
        action={
          <Button asChild variant="secondary">
            <Link to="/settings" search={{ section: 'edition' } as never}>
              {t('businessOnly.editions')}
            </Link>
          </Button>
        }
        secondaryAction={
          <a
            href={BUSINESS_URL}
            target="_blank"
            rel="noopener noreferrer"
            className="text-body font-medium text-muted-foreground hover:text-foreground hover:underline"
          >
            {t('businessOnly.link')}
          </a>
        }
      />
    </>
  )
}

/**
 * A bookmark of a page of a console folder placed above Community (route-census.json
 * `edition_paths`) where this console does not mount it: the page's heading names the
 * view or edition, and the edition line shows once per capability before settling to
 * the quiet edition tag.
 */
function EditionPageNotice({
  edition,
  capability,
  viewId,
  embedded,
}: {
  edition: PaidEdition
  capability: string
  viewId?: string
  embedded: boolean
}) {
  const { t, i18n } = useTranslation(['common', 'nav', 'settings'])
  const capabilityName = useCapabilityName(capability)
  const navLabel =
    viewId && i18n.exists(`nav:items.${viewId}`)
      ? viewLabel(t, viewId)
      : undefined
  const heading =
    navLabel ??
    capabilityName ??
    t('common:edition.note.tag', { edition: EDITION_NAMES[edition] })
  const refusal = { edition, capability, message: '' }
  return (
    <div className="flex max-w-xl flex-col gap-3">
      <h1 className="text-title font-display text-text">{heading}</h1>
      {/* In the shell the line knows who may add a license; a visitor with no shell is
          signed out, and is asked to ask an administrator. */}
      {embedded ? (
        <EditionRefusalNote refusal={refusal} />
      ) : (
        <EditionNote refusal={refusal} canAddLicense={false} />
      )}
    </div>
  )
}

/**
 * The application's 404 and the Business notice: a calm, navigable dead end. `embedded`
 * draws it in the shell's content area (the sidebar and top bar stay, as for a view that
 * crashed); otherwise it is the whole page, for a visitor with no shell.
 */
function NotFound({ embedded }: { embedded: boolean }) {
  const { t } = useTranslation('errors')
  const pathname = useLocation({ select: (l) => l.pathname })
  const editionPage = editionPageInfo(pathname)
  const Container = embedded ? 'div' : 'main'
  return (
    <Container
      className={
        embedded
          ? 'flex min-h-[40vh] items-center justify-center p-6'
          : 'flex min-h-svh items-center justify-center bg-background p-6'
      }
    >
      {isBusinessOnlyPath(pathname) ? (
        <BusinessNotice />
      ) : editionPage ? (
        <EditionPageNotice
          edition={editionPage.edition}
          capability={editionPage.capability}
          viewId={editionPage.viewId}
          embedded={embedded}
        />
      ) : (
        <>
          <h1 className="sr-only">{t('notFound.title')}</h1>
          <EmptyState
            icon={<Compass />}
            title={t('notFound.title')}
            description={t('notFound.description')}
            action={<GoToNow />}
          />
        </>
      )}
    </Container>
  )
}

/** The router's notFoundComponent: the whole page. */
export function NotFoundPage() {
  return <NotFound embedded={false} />
}

/** The same notice in the shell's content area (routes.tsx, the signed-in catch-all). */
export function NotFoundInShell() {
  return <NotFound embedded />
}
