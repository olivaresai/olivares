// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Plus, ScrollText, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  editionRefusal,
  type EditionRefusal,
} from '@/components/ui/edition-note'
import { EditionRefusalNote } from '@/components/layout/query-error-state'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import type { ProvisionedGroupDirectory } from '@/features/edition-slots'
import { useProvisionedGroups } from '@/features/shared/use-stored-agent-groups'
import { useAuth } from '@/lib/auth/context'
import { looksLikeCredential } from '@/lib/credentials'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { governanceApi, governanceKeys } from './api'
import { DurationSelect } from './duration-select'
import './i18n'
import { ApprovalRuleCheck, DenyRuleCheck } from './rule-check'
import { ABAC_PRINCIPAL_KINDS, ABAC_VERBS, POLICY_KINDS } from './types'
import { RuleForm } from '@/components/ui/rule-form'
import type {
  AbacRule,
  AbacSpec,
  ApprovalSpec,
  PolicyDTO,
  PolicyInput,
  PolicyKind,
} from './types'

const MAX_APPROVALS = 64

/** A count field holds nothing (the engine default) or a whole number from 0 to max. */
function countInRange(value: string, max: number): boolean {
  const v = value.trim()
  return v === '' || (/^\d+$/.test(v) && Number(v) <= max)
}

interface DraftRule extends AbacRule {
  /** Stable client key so React keys survive reordering/removal. */
  _k: string
}

let ruleKeySeq = 0
function newRule(): DraftRule {
  ruleKeySeq += 1
  return {
    _k: `r${ruleKeySeq}`,
    deny: true,
    permission: '',
    verb: '',
    resource: '',
    principal_kind: '',
  }
}

export interface PolicyEditorDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Existing policy to edit; omit/undefined to create. */
  policy?: PolicyDTO | null
}

/**
 * PolicyEditorDialog is the privileged create/edit form for a governance policy. The
 * form itself is the confirmation surface: it carries the audit-ledger notice and a
 * deliberate submit, then runs the privileged mutation (invalidate → toast → close).
 * It surfaces a TYPED form per kind (abac deny rules vs. approval thresholds). The
 * `kind` is immutable on edit. A policy spec never carries a secret value — the
 * inline-credential guard warns if a rule selector looks like one.
 *
 * The form lives in a child that mounts fresh each time the dialog opens (Radix
 * unmounts closed content), so its initial state is seeded from props with plain
 * useState initializers — no resetting effect.
 */
export function PolicyEditorDialog({
  open,
  onOpenChange,
  policy,
}: PolicyEditorDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
        {open && (
          <GovernancePolicyForm
            policy={policy ?? null}
            onClose={() => onOpenChange(false)}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

function asAbacSpec(spec: unknown): AbacSpec {
  const rules = (spec as AbacSpec | null)?.rules
  return { rules: Array.isArray(rules) ? rules : [] }
}

function GovernancePolicyForm({
  policy,
  onClose,
}: {
  policy: PolicyDTO | null
  onClose: () => void
}) {
  const { t } = useTranslation(['governance', 'common'])
  const { activeTenant } = useAuth()
  const isEdit = !!policy?.id

  const [name, setName] = useState(policy?.name ?? '')
  const [kind, setKind] = useState<PolicyKind>(policy?.kind ?? 'abac')
  const [enabled, setEnabled] = useState(policy?.enabled ?? true)
  // The server refused a risk tier or an approval count other than the action's default: Community keeps that in Business.
  const [refusal, setRefusal] = useState<EditionRefusal | null>(null)
  // Asked for once, the reading follows the form as it changes.
  const [checking, setChecking] = useState(false)

  // ABAC draft rules.
  const [rules, setRules] = useState<DraftRule[]>(() =>
    asAbacSpec(policy?.spec).rules.map((r) => ({
      ...r,
      deny: true,
      _k: `e${ruleKeySeq++}`,
    })),
  )

  // Approval draft, seeded from the stored spec as it is. A count the engine left
  // out stays empty on edit, so saving does not invent one.
  const approvalSeed: ApprovalSpec = isEdit
    ? ((policy?.spec as ApprovalSpec | null) ?? {})
    : {}
  const [requiredApprovals, setRequiredApprovals] = useState(
    String(approvalSeed.required_approvals ?? (isEdit ? '' : 1)),
  )
  const [expiresIn, setExpiresIn] = useState(
    String(approvalSeed.expires_in_seconds ?? 0),
  )
  const [escalateIn, setEscalateIn] = useState(
    String(approvalSeed.escalate_in_seconds ?? 0),
  )
  // Business: the group that is asked once the escalation time has passed.
  const [fallbackGroup, setFallbackGroup] = useState(
    approvalSeed.fallback_group ?? '',
  )
  const groups = useProvisionedGroups(kind === 'approval', 'picker')
  const escalates = Number(escalateIn) > 0
  const [matchAction, setMatchAction] = useState(
    approvalSeed.match?.action ?? '',
  )
  const [matchSubjectKind, setMatchSubjectKind] = useState(
    approvalSeed.match?.subject_kind ?? '',
  )

  const ruleWarn = rules.some(
    (r) => looksLikeCredential(r.permission) || looksLikeCredential(r.resource),
  )
  const rulesValid =
    kind !== 'abac' ||
    (rules.length > 0 &&
      rules.every(
        (r) =>
          (r.permission?.trim() ||
            r.verb?.trim() ||
            r.resource?.trim() ||
            r.principal_kind?.trim() ||
            r.min_aal) &&
          true,
      ))

  const requiredOk = countInRange(requiredApprovals, MAX_APPROVALS)
  const approvalValid = kind !== 'approval' || requiredOk

  const valid =
    name.trim().length > 0 && !ruleWarn && rulesValid && approvalValid

  const mutation = usePrivilegedMutation<
    { input: PolicyInput; tenant: string | null },
    PolicyDTO
  >({
    stepUpAction: 'policies',
    mutationFn: ({ input, tenant }) =>
      isEdit
        ? governanceApi.updatePolicy(policy!.id!, input, { tenant })
        : governanceApi.createPolicy(input, { tenant }),
    invalidateKeys: () => [
      governanceKeys.policies(activeTenant),
      ...(isEdit ? [governanceKeys.policy(activeTenant, policy!.id!)] : []),
    ],
    successMessage: isEdit
      ? t('policyEditor.updated')
      : t('policyEditor.created'),
    onDone: onClose,
    onError: (err) => {
      const edition = editionRefusal(err, 'approvalTiers')
      if (!edition) return false
      setRefusal(edition)
      return true
    },
  })

  // Both branches start from the stored rule or spec and overlay only what this form
  // edits, so a save never drops a field the engine returned. An undefined value is
  // left out of the JSON body, which the engine reads as its default.
  function buildSpec(): AbacSpec | ApprovalSpec {
    if (kind === 'abac') {
      return {
        rules: rules.map(({ _k, ...stored }) => ({
          ...stored,
          deny: true,
          permission: stored.permission?.trim() || undefined,
          verb: stored.verb?.trim() || undefined,
          resource: stored.resource?.trim() || undefined,
          principal_kind: stored.principal_kind?.trim() || undefined,
          min_aal: stored.min_aal || undefined,
        })),
      }
    }
    return {
      ...approvalSeed,
      required_approvals: Number(requiredApprovals) || undefined,
      expires_in_seconds: Number(expiresIn) || undefined,
      escalate_in_seconds: Number(escalateIn) || undefined,
      // A group is asked only after a time: the engine refuses one without it.
      fallback_group: (escalates && fallbackGroup) || undefined,
      match: {
        ...approvalSeed.match,
        action: matchAction.trim() || undefined,
        subject_kind: matchSubjectKind.trim() || undefined,
      },
    }
  }

  function submit() {
    if (!valid) return
    setRefusal(null)
    const payload: PolicyInput = {
      name: name.trim(),
      kind,
      enabled,
      spec: buildSpec(),
    }
    mutation.mutate({ input: payload, tenant: activeTenant })
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {isEdit ? t('policyEditor.editTitle') : t('policyEditor.createTitle')}
        </DialogTitle>
        <DialogDescription>
          {isEdit
            ? t('policyEditor.confirmUpdateBody')
            : t('policyEditor.confirmCreateBody')}
        </DialogDescription>
      </DialogHeader>

      <div className="flex flex-col gap-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={t('policyEditor.name')}
            htmlFor="pol-name"
            description={t('policyEditor.nameHint')}
            required
          >
            <Input
              id="pol-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field
            label={t('policyEditor.kind')}
            htmlFor="pol-kind"
            description={t('policyEditor.kindHint')}
          >
            <Select
              value={kind}
              onValueChange={(v) => setKind(v as PolicyKind)}
              disabled={isEdit}
            >
              <SelectTrigger id="pol-kind">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {(isEdit ? [kind] : POLICY_KINDS).map((k) => (
                  <SelectItem key={k} value={k}>
                    {k === 'abac'
                      ? t('policies.kindAbac')
                      : t('policies.kindApproval')}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </div>

        <div className="flex items-center gap-2">
          <Switch
            id="pol-enabled"
            checked={enabled}
            onCheckedChange={setEnabled}
          />
          <Label htmlFor="pol-enabled">{t('policyEditor.enabled')}</Label>
        </div>

        {kind === 'abac' ? (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <Label>{t('policyEditor.abacRules')}</Label>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setRules((r) => [...r, newRule()])}
              >
                <Plus />
                {t('policyEditor.addRule')}
              </Button>
            </div>
            <p className="text-caption text-muted-foreground">
              {t('policyEditor.abacRulesHint')}
            </p>
            {rules.length === 0 ? (
              <p className="rounded-md border border-dashed border-border px-3 py-2 text-caption text-muted-foreground">
                {t('policyEditor.noRules')}
              </p>
            ) : (
              <div className="flex flex-col gap-3">
                {rules.map((r, i) => {
                  const warn =
                    looksLikeCredential(r.permission) ||
                    looksLikeCredential(r.resource)
                  const id = `pol-rule-${r._k}`
                  const setRule = (patch: Partial<DraftRule>) =>
                    setRules((arr) =>
                      arr.map((x, j) => (j === i ? { ...x, ...patch } : x)),
                    )
                  return (
                    <div
                      key={r._k}
                      className="flex flex-col gap-3 rounded-md border border-border bg-muted/40 p-3"
                    >
                      <div className="flex items-center justify-between">
                        <span className="text-caption font-medium text-danger">
                          {t('policyEditor.denyImplicit')}
                        </span>
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          aria-label={t('policyEditor.removeRule')}
                          onClick={() =>
                            setRules((arr) => arr.filter((_, j) => j !== i))
                          }
                        >
                          <Trash2 />
                        </Button>
                      </div>
                      <Field
                        label={t('policyEditor.rulePermission')}
                        htmlFor={`${id}-permission`}
                      >
                        <Input
                          placeholder={t(
                            'policyEditor.rulePermissionPlaceholder',
                          )}
                          value={r.permission ?? ''}
                          onChange={(e) =>
                            setRule({ permission: e.target.value })
                          }
                          aria-invalid={
                            looksLikeCredential(r.permission) || undefined
                          }
                          mono
                        />
                      </Field>
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        <Field
                          label={t('policyEditor.ruleVerb')}
                          htmlFor={`${id}-verb`}
                        >
                          <Select
                            value={r.verb || '__any__'}
                            onValueChange={(v) =>
                              setRule({ verb: v === '__any__' ? '' : v })
                            }
                          >
                            <SelectTrigger id={`${id}-verb`}>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="__any__">
                                {t('policyEditor.ruleAny')}
                              </SelectItem>
                              {ABAC_VERBS.map((v) => (
                                <SelectItem key={v} value={v}>
                                  {v}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </Field>
                        <Field
                          label={t('policyEditor.ruleResource')}
                          htmlFor={`${id}-resource`}
                        >
                          <Input
                            value={r.resource ?? ''}
                            onChange={(e) =>
                              setRule({ resource: e.target.value })
                            }
                            aria-invalid={
                              looksLikeCredential(r.resource) || undefined
                            }
                            mono
                          />
                        </Field>
                        <Field
                          label={t('policyEditor.rulePrincipalKind')}
                          htmlFor={`${id}-principal`}
                        >
                          <Select
                            value={r.principal_kind || '__any__'}
                            onValueChange={(v) =>
                              setRule({
                                principal_kind: v === '__any__' ? '' : v,
                              })
                            }
                          >
                            <SelectTrigger id={`${id}-principal`}>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="__any__">
                                {t('policyEditor.ruleAny')}
                              </SelectItem>
                              {ABAC_PRINCIPAL_KINDS.map((p) => (
                                <SelectItem key={p} value={p}>
                                  {t(`policyEditor.callers.${p}`, {
                                    defaultValue: p,
                                  })}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </Field>
                        <Field
                          label={t('policyEditor.ruleMinAal')}
                          htmlFor={`${id}-min-aal`}
                        >
                          <Select
                            value={r.min_aal ? String(r.min_aal) : '__none__'}
                            onValueChange={(v) =>
                              setRule({
                                min_aal:
                                  v === '__none__' ? undefined : Number(v),
                              })
                            }
                          >
                            <SelectTrigger id={`${id}-min-aal`}>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="__none__">
                                {t('policyEditor.ruleMinAalNone')}
                              </SelectItem>
                              <SelectItem value="1">
                                {t('policyEditor.aal1')}
                              </SelectItem>
                              <SelectItem value="2">
                                {t('policyEditor.aal2')}
                              </SelectItem>
                              <SelectItem value="3">
                                {t('policyEditor.aal3')}
                              </SelectItem>
                            </SelectContent>
                          </Select>
                        </Field>
                      </div>
                      {warn && (
                        <p role="alert" className="text-caption text-danger">
                          {t('policyEditor.credentialWarning')}
                        </p>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        ) : (
          <RuleForm
            appliesTo={
              <Field
                label={t('policyEditor.matchSubjectKind')}
                htmlFor="pol-match-subject"
                description={t('policyEditor.matchSubjectKindHint')}
              >
                <Input
                  id="pol-match-subject"
                  value={matchSubjectKind}
                  onChange={(e) => setMatchSubjectKind(e.target.value)}
                  mono
                />
              </Field>
            }
            when={
              <Field
                label={t('policyEditor.matchAction')}
                htmlFor="pol-match-action"
                description={t('policyEditor.matchActionHint')}
              >
                <Input
                  id="pol-match-action"
                  value={matchAction}
                  onChange={(e) => setMatchAction(e.target.value)}
                  mono
                />
              </Field>
            }
            then={
              <div className="grid gap-4 sm:grid-cols-3">
                <Field
                  label={t('policyEditor.requiredApprovals')}
                  htmlFor="pol-required"
                  error={
                    !requiredOk &&
                    t('policyEditor.countError', { max: MAX_APPROVALS })
                  }
                  fix={t('common:fix.wholeNumber')}
                  description={t('policyEditor.requiredApprovalsHint')}
                >
                  <Input
                    id="pol-required"
                    inputMode="numeric"
                    value={requiredApprovals}
                    onChange={(e) => setRequiredApprovals(e.target.value)}
                    mono
                  />
                </Field>
                <Field
                  label={t('policyEditor.expiresIn')}
                  htmlFor="pol-expires"
                >
                  <DurationSelect
                    id="pol-expires"
                    value={expiresIn}
                    onChange={setExpiresIn}
                  />
                </Field>
                <Field
                  label={t('policyEditor.escalateIn')}
                  htmlFor="pol-escalate"
                >
                  <DurationSelect
                    id="pol-escalate"
                    value={escalateIn}
                    onChange={setEscalateIn}
                  />
                </Field>
                {escalates && groups.canChoose && (
                  <Field
                    className="sm:col-span-3"
                    label={t('policyEditor.fallbackGroup')}
                    htmlFor="pol-fallback-group"
                    description={t('policyEditor.fallbackGroupHint')}
                  >
                    <GroupSelect
                      id="pol-fallback-group"
                      groups={groups.rows}
                      value={fallbackGroup}
                      onChange={setFallbackGroup}
                    />
                  </Field>
                )}
              </div>
            }
          />
        )}
      </div>

      {checking && valid ? (
        <section
          aria-label={t('ruleCheck.title')}
          data-slot="rule-check"
          className="flex min-w-0 flex-col gap-2 rounded-md bg-muted px-3 py-2.5"
        >
          <h3 className="text-caption font-semibold text-text-2">
            {t('ruleCheck.title')}
          </h3>
          {kind === 'abac' ? (
            <DenyRuleCheck spec={buildSpec() as AbacSpec} />
          ) : (
            <ApprovalRuleCheck spec={buildSpec() as ApprovalSpec} />
          )}
          <p className="text-caption text-text-2">
            {t(
              kind === 'abac' ? 'ruleCheck.noteDeny' : 'ruleCheck.noteApproval',
            )}
          </p>
        </section>
      ) : null}

      {refusal && <EditionRefusalNote refusal={refusal} readsBelow />}

      <p className="flex items-center gap-1.5 text-caption text-muted-foreground">
        <ScrollText className="size-3.5 shrink-0" aria-hidden />
        {t('common:privileged.auditedNotice')}
      </p>

      <DialogFooter>
        <Button
          variant="secondary"
          onClick={onClose}
          disabled={mutation.isPending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        {checking ? null : (
          <Button
            variant="secondary"
            onClick={() => setChecking(true)}
            disabled={!valid || mutation.isPending}
          >
            {t('ruleCheck.run')}
          </Button>
        )}
        <Button
          variant="primary"
          onClick={submit}
          disabled={!valid || mutation.isPending}
        >
          {mutation.isPending && <Spinner size="sm" aria-hidden />}
          {isEdit ? t('policyEditor.save') : t('policyEditor.create')}
        </Button>
      </DialogFooter>
    </>
  )
}

const NO_GROUP = '__none__'

/** One directory group by its name, or none. A stored value that is not in the list, a
 * deleted group or a name two groups share, stays selected as it is written. */
function GroupSelect({
  id,
  groups,
  value,
  onChange,
}: {
  id: string
  groups: ProvisionedGroupDirectory['rows']
  value: string
  onChange: (ref: string) => void
}) {
  const { t } = useTranslation('governance')
  const named = groups.filter(
    (g) => g.display_name.toLowerCase() === value.toLowerCase(),
  )
  const chosen =
    groups.find((g) => g.id === value) ??
    (named.length === 1 ? named[0] : undefined)
  return (
    <Select
      value={chosen?.id ?? (value || NO_GROUP)}
      onValueChange={(v) => onChange(v === NO_GROUP ? '' : v)}
    >
      <SelectTrigger id={id}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={NO_GROUP}>
          {t('policyEditor.fallbackGroupNone')}
        </SelectItem>
        {groups.map((g) => (
          <SelectItem key={g.id} value={g.id}>
            {g.display_name || g.id}
          </SelectItem>
        ))}
        {value && !chosen && <SelectItem value={value}>{value}</SelectItem>}
      </SelectContent>
    </Select>
  )
}
