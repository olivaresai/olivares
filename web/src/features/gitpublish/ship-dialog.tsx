// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SHIP A SESSION: commit this session's changes, push the commit and open the pull request, as
// one action. The engine does the three steps as the person who clicks, with the target's own
// credential (modules/gitpublish ship.go); this dialog asks for the pull request's words, says
// what the ship commits and what it leaves in the folder (a change this session did not make
// is never committed: modules/sessions run_ship_own.go), and says how far the ship got.
//
// ⛔ ONE DECISION, ONE OPERATION ID. The id is minted when the dialog opens and again when the
//    words change, so shipping again with the same words replays what already landed and, after
//    a second person approved the push, goes on from there.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { PathText } from '@/components/ui/path-text'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunShipPreviewDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useKeptForm } from '@/lib/kept-text'
import { gitpublishApi, gitpublishKeys } from './api'
import {
  failureOf,
  newOperationId,
  safePullRequestUrl,
  secretWayOut,
} from './model'
import { AuthorityNote, OutcomePanel } from './parts'
import type { PublicationTarget, ShipResult } from './types'
import './i18n'

export function ShipDialog({
  target,
  sessionRun,
  initialTitle,
  onClose,
  onOpenIntent,
}: {
  target: PublicationTarget
  /** The session run whose folder is shipped. */
  sessionRun: string
  /** The title the pull request starts with. */
  initialTitle: string
  onClose: () => void
  onOpenIntent: (id: string) => void
}) {
  const { t } = useTranslation('gitpublish')
  const kept = useKeptForm(`ship:${sessionRun}`)
  const { activeTenant } = useAuth()
  const queryClient = useQueryClient()
  const [title, setTitle] = useState(initialTitle)
  const [message, setMessage] = useState('')
  const [body, setBody] = useState('')
  const [base, setBase] = useState(target.merge_bases[0] ?? '')
  const [draft, setDraft] = useState(false)
  const [operationId, setOperationId] = useState(newOperationId)
  const [result, setResult] = useState<ShipResult | null>(null)
  // What the ship commits, what it leaves in the folder, and what commits on the branch
  // will be pushed, as the engine judges it now.
  const changes = useQuery({
    queryKey: [...agentOpsKeys.runShip(activeTenant, sessionRun), base],
    queryFn: ({ signal }) =>
      agentOpsApi.gitShipPreview(sessionRun, {
        base: base || undefined,
        signal,
      }),
    select: (status) => status.ship,
  })

  const request = usePrivilegedMutation<void, ShipResult>({
    stepUpAction: 'publishing',
    mutationFn: () =>
      gitpublishApi.ship(
        target.id,
        {
          operation_id: operationId,
          session_run: sessionRun,
          // The commit message defaults to the title, as on the command line.
          message: message.trim() === '' ? title : message,
          title,
          body,
          base,
          draft,
        },
        { tenant: activeTenant },
      ),
    // A toast holds a string, so it carries no branch: the dialog beside it names the branch.
    successMessage: (r) =>
      r.state === 'shipped'
        ? t('ship.shippedToast')
        : t(
            r.state === 'awaiting_approval'
              ? 'ship.awaitingTitle'
              : 'ship.incompleteTitle',
          ),
    successIntent: (r) => (r.state === 'shipped' ? 'success' : 'warning'),
    onDone: (r) => {
      if (r.state === 'shipped') kept.forget()
      setResult(r)
      // Read again after the answer is on screen: `invalidateKeys` would hold it back until
      // the engine has read the folder, which takes as long as the folder is big.
      void queryClient.invalidateQueries({
        queryKey: gitpublishKeys.intents(activeTenant, target.id),
      })
      // What it listed is committed now, so it is read as if for the first time.
      void queryClient.resetQueries({
        queryKey: agentOpsKeys.runShip(activeTenant, sessionRun),
      })
    },
    // Refusals are said here with their code; the hook still owns the step-up ceremony.
    onError: () => true,
  })

  // A changed word is a new decision, so it gets a new operation id.
  const edit = (set: () => void) => {
    set()
    setOperationId(newOperationId())
    setResult(null)
    if (request.error) request.reset()
  }

  const failure = failureOf(request.error)
  const valid = title.trim() !== '' && base !== ''
  const done = result?.state === 'shipped'

  return (
    <Dialog open onOpenChange={(open) => (open ? undefined : onClose())}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('ship.title')}</DialogTitle>
          <DialogDescription>
            {t('ship.description', { prefix: target.push_prefix })}
          </DialogDescription>
        </DialogHeader>

        {!done ? (
          <form
            id="gitpublish-ship"
            className="space-y-3"
            onSubmit={(e) => {
              e.preventDefault()
              if (valid && !request.isPending) request.mutate()
            }}
          >
            <Field label={t('fields.title')} required>
              <Input
                value={title}
                maxLength={256}
                onChange={(e) => edit(() => setTitle(e.target.value))}
              />
            </Field>
            <Field label={t('fields.body')}>
              <Textarea
                kept={kept.field('body')}
                value={body}
                maxLength={65536}
                rows={3}
                onChange={(e) => edit(() => setBody(e.target.value))}
              />
            </Field>
            <Field
              label={t('ship.message')}
              description={t('ship.messageHint')}
            >
              <Input
                value={message}
                maxLength={8192}
                onChange={(e) => edit(() => setMessage(e.target.value))}
              />
            </Field>
            {target.merge_bases.length > 1 ? (
              <Field label={t('fields.base')} required>
                <Select
                  value={base}
                  onValueChange={(v) => edit(() => setBase(v))}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {target.merge_bases.map((b) => (
                      <SelectItem key={b} value={b}>
                        {b}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            ) : null}
            <div className="flex items-center gap-2">
              <Checkbox
                id="gitpublish-ship-draft"
                checked={draft}
                onCheckedChange={(c) => edit(() => setDraft(c === true))}
              />
              <Label htmlFor="gitpublish-ship-draft">{t('fields.draft')}</Label>
            </div>
            <ShipChanges
              changes={changes.data}
              loading={changes.isPending}
              unread={changes.isError}
            />
            <AuthorityNote action="push" />
          </form>
        ) : null}

        {result ? (
          <ShipOutcome result={result} onOpenIntent={onOpenIntent} />
        ) : null}
        {failure ? (
          <OutcomePanel
            outcome={failure}
            onOpenIntent={onOpenIntent}
            canReconcile={false}
          />
        ) : null}

        {/* A button's new words are not announced by themselves. */}
        <p aria-live="polite" className="sr-only">
          {request.isPending ? t('ship.shipping') : null}
        </p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} offlineOk>
            {t('actions.close')}
          </Button>
          {!done ? (
            <Button
              type="submit"
              form="gitpublish-ship"
              variant="primary"
              disabled={!valid || request.isPending}
            >
              {request.isPending ? <Spinner size="sm" aria-hidden /> : null}
              {request.isPending
                ? t('ship.shipping')
                : result
                  ? t('ship.again')
                  : t('ship.submit')}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** What the ship commits, and apart what it leaves in the folder and why: only this session's
 * changes are committed. Another person's session is never named; one's own is. */
export function ShipChanges({
  changes,
  loading,
  unread,
}: {
  changes?: RunShipPreviewDTO
  loading: boolean
  unread: boolean
}) {
  const { t } = useTranslation('gitpublish')
  if (unread)
    return (
      <p className="text-caption text-muted-foreground">
        {t('ship.changesUnread')}
      </p>
    )
  if (loading || !changes)
    return (
      <p className="text-caption text-muted-foreground">
        {t('ship.changesLoading')}
      </p>
    )
  const push = changes.push
  const ahead = push?.ahead ?? 0
  const otherCommits = push?.other_commits ?? 0
  return (
    <div className="space-y-2" data-testid="ship-changes">
      <section aria-labelledby="ship-commits" className="space-y-1">
        <h3 id="ship-commits" className="text-caption font-medium text-text">
          {t('ship.commitsTitle')}
        </h3>
        {changes.commit.length > 0 ? (
          <ul className="space-y-0.5 text-caption" data-testid="ship-commits">
            {changes.commit.map((path) => (
              <li key={path}>
                <PathText value={path} copy={false} wrap />
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-caption text-muted-foreground">
            {ahead > 0 ? t('ship.commitsNoneAhead') : t('ship.commitsNone')}
          </p>
        )}
      </section>
      {push && (changes.commit.length > 0 || ahead > 0) ? (
        <section aria-labelledby="ship-push" className="space-y-1">
          <h3 id="ship-push" className="text-caption font-medium text-text">
            {t('ship.pushTitle')}
          </h3>
          <p className="text-caption text-muted-foreground">
            {changes.commit.length > 0
              ? otherCommits > 0
                ? t('ship.pushCommitAndOther', {
                    ahead,
                    other: otherCommits,
                  })
                : ahead > 0
                  ? t('ship.pushCommitAndOwn', { ahead })
                  : t('ship.pushCommitOnly')
              : t('ship.pushAheadOnly', { ahead, other: otherCommits })}
          </p>
          {push.commits && push.commits.length > 0 ? (
            <ul
              className="space-y-0.5 text-caption"
              data-testid="ship-push-commits"
            >
              {push.commits.map((c) => (
                <li key={c.sha} className="flex flex-wrap gap-x-2">
                  <span className="font-mono">{c.sha.slice(0, 12)}</span>
                  <span>{c.subject}</span>
                  {c.by_this_session ? (
                    <span className="text-muted-foreground">
                      ({t('ship.pushCommitThisSession')})
                    </span>
                  ) : c.yours && c.author ? (
                    <span className="text-muted-foreground">
                      ({t('ship.pushCommitYours', { author: c.author })})
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          ) : null}
          {push.truncated ? (
            <p className="text-caption text-muted-foreground">
              {t('ship.pushTruncated')}
            </p>
          ) : null}
        </section>
      ) : null}
      {changes.left_out.length > 0 || changes.truncated ? (
        <section aria-labelledby="ship-left" className="space-y-1">
          <h3 id="ship-left" className="text-caption font-medium text-text">
            {t('ship.leftTitle')}
          </h3>
          {changes.left_out.length > 0 ? (
            <ul className="space-y-0.5 text-caption" data-testid="ship-left">
              {changes.left_out.map((left) => (
                <li key={left.path} className="flex flex-wrap gap-x-2">
                  <PathText value={left.path} copy={false} wrap />
                  <span className="text-muted-foreground">
                    {t(`ship.leftReason.${left.reason}`)}
                    {left.session_name
                      ? ` (${t('ship.leftYourSession', { name: left.session_name })})`
                      : null}
                  </span>
                </li>
              ))}
            </ul>
          ) : null}
          {changes.truncated ? (
            <p className="text-caption text-muted-foreground">
              {t('ship.leftTruncated')}
            </p>
          ) : null}
        </section>
      ) : null}
    </div>
  )
}

/** A push held for another person's approval, said the same way wherever it waits: a ship
 * here, and the Git panel's Push. `children` says what to do next; `action` comes after it:
 * the door to the approval, or how to go on without one. */
export function ShipHeld({
  children,
  action,
}: {
  children: ReactNode
  action?: ReactNode
}) {
  const { t } = useTranslation('gitpublish')
  return (
    <section
      role="status"
      className="space-y-1 rounded-md border border-warning-line bg-warning-soft p-3 text-body"
    >
      <h3 className="font-medium text-warning">{t('ship.awaitingTitle')}</h3>
      <p className="text-foreground">{children}</p>
      {action}
    </section>
  )
}

/** How far the ship got, in the operator's terms. */
function ShipOutcome({
  result,
  onOpenIntent,
}: {
  result: ShipResult
  onOpenIntent: (id: string) => void
}) {
  const { t } = useTranslation('gitpublish')
  const url = safePullRequestUrl(result.pull_request_url)
  const number = result.pull_request?.observed.number
  // The branch is machine text read whole, so it wraps rather than being cut; the sentence
  // already says what it is, so it has no copy action of its own.
  const branch = <PathText value={result.branch ?? ''} copy={false} wrap />
  if (result.state === 'shipped') {
    return (
      <section
        role="status"
        className="space-y-2 rounded-md border border-success-line bg-success-soft p-3 text-body"
      >
        <p className="text-foreground">
          <Trans
            i18nKey="ship.shipped"
            ns="gitpublish"
            components={{ branch }}
          />
        </p>
        {url ? (
          <a
            href={url}
            target="_blank"
            rel="noreferrer noopener"
            className="font-medium underline"
          >
            {number
              ? t('ship.pullRequest', { number })
              : t('ship.pullRequestOpen')}
          </a>
        ) : number ? (
          <p className="text-foreground">{t('ship.pullRequest', { number })}</p>
        ) : null}
      </section>
    )
  }
  if (result.state === 'awaiting_approval') {
    const secret = result.secret_path
      ? { path: result.secret_path, commit: result.secret_commit }
      : undefined
    return (
      <ShipHeld
        action={
          secret ? (
            <p className="break-words text-foreground">
              {t('ship.awaitingSecret')} {secretWayOut(secret, t)}
            </p>
          ) : undefined
        }
      >
        {t('ship.awaitingBody', { id: result.approval_id })}
      </ShipHeld>
    )
  }
  const push = result.push
  const pushState = push?.answer ?? push?.state
  const pushed = pushState === 'applied' || pushState === 'adopted'
  return (
    <section
      role="status"
      className="space-y-2 rounded-md border border-warning-line bg-warning-soft p-3 text-body"
    >
      <h3 className="font-medium text-warning">{t('ship.incompleteTitle')}</h3>
      <p className="text-foreground">
        <Trans
          i18nKey={
            pushed ? 'ship.incompletePullRequest' : 'ship.incompletePush'
          }
          ns="gitpublish"
          values={{
            code: result.pull_request_error ?? '',
            state: t(`states.${pushState ?? 'uncertain'}`),
          }}
          components={{ branch }}
        />
      </p>
      {push && !pushed ? (
        <Button
          size="sm"
          variant="outline"
          onClick={() => onOpenIntent(push.id)}
        >
          {t('intents.open', { id: push.id })}
        </Button>
      ) : null}
    </section>
  )
}
