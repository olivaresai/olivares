// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryErrorState } from '@/components/layout/query-error-state'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Check,
  Copy,
  Key,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { copySecret } from '@/features/vault/clipboard'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toaster'
import { RelTimeLabel } from '@/features/shared'
import { ListTruncationBadge } from '@/features/_intel'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import {
  useFailedActionReporter,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import {
  consoleApi,
  consoleKeys,
  type IssueTokenInput,
  type IssueTokenResult,
  type RotateTokenResult,
  type TokenDTO,
} from './api'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'

/** The maximum the generic repository accepts (`maxLimit`, sqlstore/generic.go:29). */
const CONSOLE_PAGE = 1000

const ROLES = ['viewer', 'editor', 'admin', 'owner'] as const

export function ApiKeysTab() {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant } = useAuth()
  const [createOpen, setCreateOpen] = useState(false)
  const [revoking, setRevoking] = useState<TokenDTO | null>(null)
  const [rotating, setRotating] = useState<TokenDTO | null>(null)
  const [newToken, setNewToken] = useState<string | null>(null)

  // ⛔ THIS LIST IS OF LIVE CREDENTIALS, and the silent truncation does not hide rows: it hides
  //    TOKENS THAT STILL AUTHENTICATE and that cannot be reached to revoke them from the
  //    UI. `handleListTokens` uses `parseListQuery` and publishes `has_more`; without `limit` the store
  //    paginated at 100 and the screen read «these are our keys».
  const tokenParams = { limit: CONSOLE_PAGE }
  const tokensQuery = useQuery({
    queryKey: consoleKeys.tokens(activeTenant, tokenParams),
    queryFn: () => consoleApi.listTokens(tokenParams),
  })

  const revokeMutation = usePrivilegedMutation<string, void>({
    stepUpAction: 'apiKeys',
    mutationFn: (id) => consoleApi.revokeToken(id),
    invalidateKeys: () => [consoleKeys.tokens(activeTenant)],
    successMessage: t('console:apiKeys.revoked'),
    onDone: () => setRevoking(null),
  })

  const qc = useQueryClient()
  const handleCreated = useCallback(
    (result: IssueTokenResult) => {
      setNewToken(result.token)
      setCreateOpen(false)
      void qc.invalidateQueries({ queryKey: consoleKeys.tokens(activeTenant) })
    },
    [qc, activeTenant],
  )

  const handleRotated = useCallback(
    (result: RotateTokenResult) => {
      setNewToken(result.token)
      setRotating(null)
      void qc.invalidateQueries({ queryKey: consoleKeys.tokens(activeTenant) })
    },
    [qc, activeTenant],
  )

  const report = useFailedActionReporter('apiKeys')
  const rotate = async (id: string) => {
    try {
      handleRotated(await consoleApi.rotateToken(id))
    } catch (err) {
      // The engine asks for the administrative step-up before it gives out a key that
      // administers: offer the ceremony and rotate after it.
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(err, () => void rotate(id))
        return
      }
      toast.error(
        err instanceof Error ? err.message : t('common:errors.generic'),
      )
    }
  }

  const tokens = tokensQuery.data?.items ?? []

  return (
    <div className="flex flex-col gap-4 pt-4">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 className="text-heading text-foreground">
            {t('console:apiKeys.title')}
          </h2>
          <p className="max-w-2xl text-body text-muted-foreground">
            {t('console:apiKeys.caption')}
          </p>
        </div>
        <Button onClick={() => setCreateOpen(true)}>
          <Plus />
          {t('console:apiKeys.create')}
        </Button>
      </div>

      {/* ⛔ A SINGLE NOTICE PER LIST, with the specific text. There were TWO here —this one and an
          inherited `<Badge>` above— that said the same thing in different words, so no
          `findByText` gave them away: the screen showed the truncation twice and the battery came out
          green. Cross-check (F-01), reproduced with `getAllByText(/there are more/i)` = 2.
          The usual label is kept and the common component is gained, which is the one the
          ratchet knows how to audit. */}
      <ListTruncationBadge
        query={tokensQuery}
        label={t('console:apiKeys.truncated', { n: tokens.length })}
        hint={t('console:apiKeys.truncatedHint')}
        className="px-0 pt-0 pb-3"
        filas={tokens.length}
      />
      {tokensQuery.isLoading ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : tokensQuery.isError ? (
        <QueryErrorState
          error={tokensQuery.error}
          retry={() => void tokensQuery.refetch()}
        />
      ) : tokens.length === 0 ? (
        <EmptyState
          title={t('console:apiKeys.none')}
          description={t('console:apiKeys.noneHint')}
          icon={<Key />}
        />
      ) : (
        <XScroll
          className="rounded-lg border border-border"
          accessibleLabel={t('console:apiKeys.title')}
        >
          <StaticTable>
            <thead>
              <tr>
                <th>{t('console:apiKeys.colName')}</th>
                <th>{t('console:apiKeys.colRole')}</th>
                <th>{t('console:apiKeys.colLastUsed')}</th>
                <th>{t('console:apiKeys.colCreated')}</th>
                <th>{t('console:apiKeys.colExpires')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {tokens.map((tok) => (
                <tr key={tok.id} className="align-top">
                  <td>
                    <div className="flex items-center gap-2">
                      <span className="font-mono text-caption text-foreground">
                        {tok.name}
                      </span>
                      {tok.is_superadmin && (
                        <Badge variant="danger">
                          {t('console:apiKeys.superadmin')}
                        </Badge>
                      )}
                    </div>
                  </td>
                  <td className="text-muted-foreground">
                    <Badge variant="outline">
                      {tok.is_superadmin
                        ? t('console:apiKeys.superadmin')
                        : tok.role || '—'}
                    </Badge>
                  </td>
                  <td>
                    <RelTimeLabel ts={tok.last_used_at ?? undefined} />
                  </td>
                  <td>
                    <RelTimeLabel ts={tok.created_at} />
                  </td>
                  <td>
                    {tok.expires_at ? (
                      <RelTimeLabel ts={tok.expires_at} />
                    ) : (
                      <span className="text-caption text-muted-foreground">
                        {t('console:apiKeys.noExpiry')}
                      </span>
                    )}
                  </td>
                  <td className="text-right">
                    <div className="flex justify-end gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => setRotating(tok)}
                      >
                        <RefreshCw />
                        {t('console:apiKeys.rotate')}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => setRevoking(tok)}
                      >
                        <Trash2 />
                        {t('console:apiKeys.revoke')}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="max-w-md">
          {createOpen && (
            <CreateTokenForm
              onCreated={handleCreated}
              onClose={() => setCreateOpen(false)}
            />
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={t('console:apiKeys.revokeTitle')}
        description={t('console:apiKeys.revokeBody', {
          name: revoking?.name ?? '',
        })}
        confirmLabel={t('console:apiKeys.revoke')}
        tone="danger"
        pending={revokeMutation.isPending}
        onConfirm={() => revoking && revokeMutation.mutate(revoking.id)}
      />

      <ConfirmDialog
        open={rotating !== null}
        onOpenChange={(o) => !o && setRotating(null)}
        title={t('console:apiKeys.rotateTitle')}
        description={t('console:apiKeys.rotateBody', {
          name: rotating?.name ?? '',
        })}
        confirmLabel={t('console:apiKeys.rotate')}
        tone="danger"
        pending={false}
        onConfirm={() => rotating && void rotate(rotating.id)}
      />

      {newToken !== null && (
        <TokenRevealDialog token={newToken} onClose={() => setNewToken(null)} />
      )}
    </div>
  )
}

function CreateTokenForm({
  onCreated,
  onClose,
}: {
  onCreated: (result: IssueTokenResult) => void
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant, isSuperadmin } = useAuth()
  const [name, setName] = useState('')
  const [role, setRole] = useState<string>('viewer')
  const [asSuperadmin, setAsSuperadmin] = useState(false)
  const [pending, setPending] = useState(false)
  const report = useFailedActionReporter('apiKeys')

  const valid = name.trim().length > 0

  async function handleCreate() {
    setPending(true)
    try {
      const input: IssueTokenInput = {
        name: name.trim(),
        tenant: asSuperadmin ? '' : (activeTenant ?? ''),
        role: asSuperadmin ? '' : role,
        superadmin: asSuperadmin,
      }
      const result = await consoleApi.issueToken(input)
      onCreated(result)
    } catch (err) {
      // A key that administers asks for the administrative step-up: offer the ceremony
      // and create the key after it.
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(err, () => void handleCreate())
        return
      }
      toast.error(
        err instanceof Error ? err.message : t('common:errors.generic'),
      )
    } finally {
      setPending(false)
    }
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>{t('console:apiKeys.createTitle')}</DialogTitle>
        <DialogDescription>{t('console:apiKeys.createHint')}</DialogDescription>
      </DialogHeader>
      <div className="flex flex-col gap-4">
        <Field
          label={t('console:apiKeys.fieldName')}
          htmlFor="tok-name"
          required
        >
          <Input
            id="tok-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="ci-deploy"
            mono
          />
        </Field>
        {isSuperadmin && (
          <Field
            label={t('console:apiKeys.fieldScope')}
            htmlFor="tok-scope"
            description={t('console:apiKeys.scopeHint')}
          >
            <Select
              value={asSuperadmin ? 'superadmin' : 'tenant'}
              onValueChange={(v) => setAsSuperadmin(v === 'superadmin')}
            >
              <SelectTrigger id="tok-scope">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="tenant">
                  {t('console:apiKeys.scopeTenant')}
                </SelectItem>
                <SelectItem value="superadmin">
                  {t('console:apiKeys.scopeSuperadmin')}
                </SelectItem>
              </SelectContent>
            </Select>
          </Field>
        )}
        {!asSuperadmin && (
          <Field label={t('console:apiKeys.fieldRole')} htmlFor="tok-role">
            <Select value={role} onValueChange={setRole}>
              <SelectTrigger id="tok-role">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {ROLES.map((r) => (
                  <SelectItem key={r} value={r}>
                    {t(`console:apiKeys.roles.${r}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        )}
      </div>
      <DialogFooter>
        <Button variant="secondary" onClick={onClose} offlineOk>
          {t('common:actions.cancel')}
        </Button>
        <Button
          variant="primary"
          onClick={() => void handleCreate()}
          disabled={!valid || pending}
        >
          {pending && <Spinner size="sm" aria-hidden />}
          {t('console:apiKeys.create')}
        </Button>
      </DialogFooter>
    </>
  )
}

/** The one sight of a new token's value; the console never shows it again. */
export function TokenRevealDialog({
  token,
  onClose,
}: {
  token: string | null
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const [copied, setCopied] = useState(false)
  const copyTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(
    () => () => {
      if (copyTimer.current) clearTimeout(copyTimer.current)
    },
    [],
  )

  const handleCopy = useCallback(async () => {
    if (!token) return
    if (!(await copySecret(token))) {
      toast.error(t('common:ui.copy.failed'))
      return
    }
    setCopied(true)
    if (copyTimer.current) clearTimeout(copyTimer.current)
    copyTimer.current = setTimeout(() => setCopied(false), 2000)
  }, [token, t])

  return (
    <Dialog open={token !== null} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('console:apiKeys.revealTitle')}</DialogTitle>
          <DialogDescription>
            {t('console:apiKeys.revealHint')}
          </DialogDescription>
        </DialogHeader>
        <div className="flex items-center gap-2 rounded-tile border border-warning/40 bg-warning/5 p-3">
          <ShieldAlert className="size-4 shrink-0 text-warning" aria-hidden />
          <span className="text-body text-warning">
            {t('console:apiKeys.revealWarning')}
          </span>
        </div>
        <div className="flex items-center gap-2">
          <code className="flex-1 overflow-x-auto rounded-md bg-muted px-3 py-2 font-mono text-caption text-foreground">
            {token}
          </code>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void handleCopy()}
          >
            {copied ? <Check /> : <Copy />}
            {copied ? t('common:actions.copied') : t('common:actions.copy')}
          </Button>
        </div>
        <DialogFooter>
          <Button variant="primary" onClick={onClose} offlineOk>
            {t('common:actions.close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
