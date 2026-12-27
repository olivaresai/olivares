// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The dual-control re-enable (POST /killswitch/{id}/reenable). NEVER unilateral:
// the first POST opens the approval (security.killswitch.reenable — CRITICAL,
// two distinct humans, anti-self-approval, the deployment's administrative step-up per
// decision) and answers 202 with the pending envelope; the two decisions happen in the
// approvals view (/permissions); re-POSTing reports progress and the call that finds the
// approval satisfied flips the stop (200). This dialog drives that loop: request → show
// the approval id + progress + the link where the humans decide → check again → done
// ("post-review due"). 409s (dual_control_required, prior unreviewed incident) surface
// with the engine's message — they are the design, not failures.
import { Link } from '@tanstack/react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/components/ui/toaster'
import { StatusBadge } from '@/components/data/badges'
import { ApiError } from '@/lib/api/errors'
import {
  reportEditionRefusal,
  useFailedActionReporter,
} from '@/lib/hooks/use-privileged-mutation'
import { useAuth } from '@/lib/auth/context'
import { useKeptForm } from '@/lib/kept-text'
import { killswitchApi, killswitchKeys } from './api'
import './i18n'
import { isReenablePending } from './types'
import type { KillSwitchDTO, ReenablePendingDTO } from './types'

export interface ReenableDialogProps {
  stop: KillSwitchDTO
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function ReenableDialog({
  stop,
  open,
  onOpenChange,
}: ReenableDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent trust className="max-w-lg">
        {open && (
          <ReenableBody stop={stop} onClose={() => onOpenChange(false)} />
        )}
      </DialogContent>
    </Dialog>
  )
}

function ReenableBody({
  stop,
  onClose,
}: {
  stop: KillSwitchDTO
  onClose: () => void
}) {
  const { t } = useTranslation(['killswitch', 'common', 'errors'])
  const kept = useKeptForm(`reenable:${stop.id}`)
  const report = useFailedActionReporter('guardian')
  const { activeTenant, principal } = useAuth()
  const queryClient = useQueryClient()

  const [reason, setReason] = useState('')
  // The 202 envelope of the LAST POST — while set, the dialog shows the
  // dual-control progress instead of the request form.
  const [pending, setPending] = useState<ReenablePendingDTO | null>(null)

  // The tenant travels with the variables, captured at the click: a request paused
  // offline, or retried after a step-up, still lands in the tenant it was asked in,
  // and refreshes that tenant's stops.
  const reenable = useMutation({
    mutationFn: ({ tenant }: { tenant: string | null }) =>
      killswitchApi.reenable(
        stop.id,
        reason.trim() ? { reason: reason.trim() } : {},
        { tenant },
      ),
    onSuccess: async (res, { tenant }) => {
      kept.forget()
      await queryClient.invalidateQueries({
        queryKey: killswitchKeys.all(tenant),
      })
      if (isReenablePending(res)) {
        setPending(res)
        return
      }
      toast.success(t('reenable.done'), {
        description: t('reenable.reviewDue'),
      })
      onClose()
    },
    onError: (err, vars) => {
      // ⛔ ASSURANCE BEFORE ROLE. `isForbidden` is ONLY the status (lib/api/errors.ts:59)
      // and a `step_up_required` satisfies it too, so reading it first accused the
      // operator of lacking a permission they DO have, right in the dialog that re-enables a
      // kill-switch. Here the role branch is NOT delegated as in its two siblings: this one carries
      // `description: err.message`, which is the engine's message explaining the way out, and
      // `report` only puts the bare warning. Losing that text would swap an exact message
      // for a generic one, which is the other way of lying to the operator.
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(err, () => reenable.mutate(vars))
        return
      }
      if (reportEditionRefusal(err)) return
      if (err instanceof ApiError && err.isRoleRefusal) {
        toast.warning(t('common:privileged.notAuthorizedToast'), {
          description: err.message,
        })
        return
      }
      if (err instanceof ApiError && err.status === 409) {
        // dual_control_required / prior unreviewed incident / no longer active:
        // the engine's message explains the path out — relay it calmly.
        toast.warning(
          err.code === 'dual_control_required'
            ? t('reenable.dualControl')
            : t('reenable.blocked'),
          { description: err.message },
        )
        return
      }
      const description =
        err instanceof Error && err.message ? err.message : undefined
      toast.error(
        t('errors:generic'),
        description ? { description } : undefined,
      )
    },
  })

  // An approval may already be bound to the stop from an earlier request (this
  // session or another operator's) — say so, and let the POST report its state.
  const existingApproval = pending?.approval.id ?? stop.reenable_approval

  return (
    <>
      <DialogHeader>
        <DialogTitle>{t('reenable.title')}</DialogTitle>
        <DialogDescription>
          {t('reenable.body', {
            stepUp: t(
              `reenable.stepUp.${principal?.admin_step_up ?? 'unknown'}`,
            ),
          })}
        </DialogDescription>
      </DialogHeader>

      {pending ? (
        <div className="flex flex-col gap-3">
          <p className="text-body font-medium">{t('reenable.pendingTitle')}</p>
          <p className="text-caption text-muted-foreground">
            {t('reenable.pendingBody')}
          </p>
          <div className="flex flex-wrap items-center gap-2 text-body">
            <span className="text-muted-foreground">
              {t('reenable.approvalId')}
            </span>
            <span className="font-mono text-caption">
              {pending.approval.id}
            </span>
            <StatusBadge status={pending.approval.status} />
            <Badge variant="info">
              {t('reenable.progress', {
                approved: pending.approval.approve_count,
                required: pending.approval.required_approvals,
              })}
            </Badge>
          </div>
          <Link
            to={'/permissions' as never}
            className="text-body text-foreground underline underline-offset-4"
          >
            {t('reenable.goToApprovals')}
          </Link>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {existingApproval && (
            <p className="text-caption text-muted-foreground">
              {t('reenable.existingApproval', { id: existingApproval })}
            </p>
          )}
          <Field
            label={t('reenable.reason')}
            htmlFor="ks-reenable-reason"
            description={t('reenable.reasonHint')}
          >
            <Textarea
              kept={kept.field('reason')}
              id="ks-reenable-reason"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              rows={2}
            />
          </Field>
        </div>
      )}

      <DialogFooter>
        <Button
          variant="secondary"
          onClick={onClose}
          disabled={reenable.isPending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        <Button
          variant="primary"
          onClick={() => reenable.mutate({ tenant: activeTenant })}
          disabled={reenable.isPending}
        >
          {reenable.isPending && <Spinner size="sm" aria-hidden />}
          {pending || existingApproval
            ? t('reenable.check')
            : t('reenable.request')}
        </Button>
      </DialogFooter>
    </>
  )
}
