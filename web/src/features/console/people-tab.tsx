// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryErrorState } from '@/components/layout/query-error-state'
import { useQuery } from '@tanstack/react-query'

import { currentLanguage } from '@/lib/i18n'
import {
  Check,
  Copy,
  Link2,
  MoreHorizontal,
  Plus,
  Send,
  ShieldCheck,
  ShieldOff,
  Trash2,
  UserPlus,
  Users,
} from 'lucide-react'
import { useDeferredValue, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { DisabledReason } from '@/components/ui/disabled-reason'
import {
  PagePrimaryAction,
  PageSecondaryActions,
} from '@/components/ui/page-actions'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { ForbiddenState } from '@/components/ui/error-state'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { MonoMark } from '@/components/ui/mono-mark'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Spinner } from '@/components/ui/spinner'
import { StatusChip } from '@/components/ui/status-chip'
import { useCopy } from '@/components/ui/use-copy'
import {
  AAL,
  RequireAssurance,
  RequireAssuranceDialog,
} from '@/features/identity/assurance'
import { ListTruncationBadge } from '@/features/_intel'
import { BUSINESS_BUILD } from '@/features/business-build'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useOfferedPanels, type MemberActionExtension } from '@/features/panels'
import { ApiError } from '@/lib/api/errors'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import {
  PersonAccounts,
  type OwnedAccount,
} from '@/features/home/person-accounts'
import { SecondPersonStopsSessions } from '@/features/posture/host-refusal'
import { isEngineEmail } from '@/lib/email'
import { useAuth } from '@/lib/auth/context'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { roleRank } from '@/lib/auth/rbac'
import { formatDateTime, formatRelativeTime } from '@/lib/format'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { cn } from '@/lib/utils'
import {
  consoleApi,
  consoleKeys,
  isConsentRequired,
  type InviteDTO,
  type InviteHandle,
  type OnboardedUser,
  type OnboardResponse,
  type OnboardResult,
  type RosterMemberDTO,
} from './api'
import { PERSON_ROLES, useGivenRoles, useRoleCeiling } from './roles-given'
import { RolesSummary } from './roles-summary'
import { XScroll } from '@/components/data/scroll-edges'
import { type LeftPerson, MemberToReplaceDialog } from './member-to-replace'
import { MemberPasswordResetDialog } from './member-password-reset'
import { StaticTable } from '@/components/data/static-table'

/** An edition's act on a person, open for the person it was chosen for. */
interface OpenMemberAction {
  action: MemberActionExtension
  member: RosterMemberDTO
}

/** A pending invitation's new link, shown once. */
type NewLink = { email: string; token: string; expiresAt: string }

/** A role change waiting for its confirmation. */
type RoleChange = { member: RosterMemberDTO; role: string }

/** The roles this caller may give a member, or why the role is read only. */
type RoleControl = { choices?: readonly string[]; refusal?: string }

/** The id of a member's role control, where a closed question returns focus. */
const roleControlId = (userId: string) => `member-role-${userId}`

type PeopleTabProps = {
  /** ⌘K "Invite people" (identity-page.tsx): open the onboarding dialog in its invite
   * mode, behind the same step-up as the button, for a principal who may onboard. */
  inviteRequested?: boolean
  onInviteHandled?: () => void
}

export function PeopleTab({
  inviteRequested = false,
  onInviteHandled,
}: PeopleTabProps = {}) {
  const { epoch } = useAuthBoundary()
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant, can, confinedWorkspace, principal } = useAuth()
  const canOnboard = can('membership:write')
  // The engine grants no role above the caller's own (a superadmin's is the highest).
  const roleCeiling = useRoleCeiling()
  const gives = useGivenRoles()
  const ReachPanel = EDITION_SLOTS.ReachPanel
  const license = useServerInfo().data?.licensed_edition
  const canReadReach =
    ReachPanel &&
    (license === 'engineer' ||
      license === 'business' ||
      license === 'enterprise')
  const canReadMembers = !!activeTenant && can('user:read')
  const canManageMembers = can('user:write')
  // B1 §2.6: an administrator of profiles sees, per person and tool, the state of their own
  // account and a Sign out, nothing more. The accounts list already holds them (owner_id).
  const seesAccounts =
    can('sessions:profile:admin') && can('sessions:account:read')
  const accountList = useProfileList(seesAccounts)
  const accountsOf = (user: string): OwnedAccount[] =>
    seesAccounts
      ? [
          ...(accountList.data?.accounts ?? []),
          ...(accountList.data?.disabled ?? []),
        ].filter((a: OwnedAccount) => a.owner_id === user)
      : []
  // The internal-superadmin lifecycle is global and remains superadmin-only.
  const canReadSupers = can('user:read', { tenant: null })
  const canManageSupers = can('user:write', { tenant: null })
  const addActions = useOfferedPanels(PANEL_EXTENSIONS.peopleActions ?? [])
  const memberActions = useOfferedPanels(PANEL_EXTENSIONS.memberActions ?? [])
  const [onboardButtonOpen, setOnboardButtonOpen] = useState(false)
  const onboardOpen = onboardButtonOpen || (inviteRequested && canOnboard)
  const setOnboardOpen = (open: boolean) => {
    setOnboardButtonOpen(open)
    if (!open) onInviteHandled?.()
  }
  const [revoke, setRevoke] = useState<InviteDTO | null>(null)
  const [newLink, setNewLink] = useState<NewLink | null>(null)
  const [toggle, setToggle] = useState<OnboardedUser | null>(null)
  const [memberToggle, setMemberToggle] = useState<RosterMemberDTO | null>(null)
  // What to replace now that a person has left: shown once a removal succeeds and,
  // in Business, from a suspended person's row.
  const [toReplace, setToReplace] = useState<LeftPerson | null>(null)
  const leftPerson = (m: RosterMemberDTO): LeftPerson => ({
    userId: m.user_id,
    label: m.email,
  })
  // The roster as the person narrows it, and the people a bulk action is about.
  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState<
    'all' | 'active' | 'invited' | 'suspended'
  >('all')
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set())
  const [suspendTargets, setSuspendTargets] = useState<
    RosterMemberDTO[] | null
  >(null)

  const invites = useQuery({
    queryKey: consoleKeys.invites(activeTenant),
    queryFn: () => consoleApi.listInvites(),
    enabled: can('membership:read'),
  })

  const members = useQuery({
    queryKey: consoleKeys.memberRoster(
      activeTenant,
      epoch,
      confinedWorkspace ?? null,
    ),
    queryFn: ({ signal }) => consoleApi.memberRoster(activeTenant!, signal),
    enabled: canReadMembers,
  })

  const superadmins = useQuery({
    queryKey: consoleKeys.superadmins(),
    queryFn: () => consoleApi.listSuperadmins(),
    enabled: canReadSupers,
  })

  // Each write below carries the tenant of the click in its variables:
  // TanStack hands a pending mutation the newest options (mutationFn
  // included) on every render, so a tenant read from this render would change
  // under a paused write.
  const revokeMutation = usePrivilegedMutation<
    { id: string; tenant: string | null },
    void
  >({
    stepUpAction: 'managePeople',
    mutationFn: ({ id, tenant }) => consoleApi.revokeInvite(id, { tenant }),
    invalidateKeys: () => [consoleKeys.invites(activeTenant)],
    successMessage: t('console:people.revoked'),
    onDone: () => setRevoke(null),
  })

  // No invitation mailer (server-info): a mailed resend would only answer 409, so the
  // invitation gets a new link shown here once instead.
  const invitesOff = useServerInfo().data?.invite_delivery_unavailable === true
  // A resend gives the invitation a new secret; the old link stops working.
  const resendMutation = usePrivilegedMutation<
    { invite: InviteDTO; tenant: string | null },
    InviteHandle
  >({
    stepUpAction: 'managePeople',
    mutationFn: ({ invite, tenant }) =>
      consoleApi.resendInvite(invite.id, invitesOff ? 'link' : undefined, {
        tenant,
      }),
    invalidateKeys: () => [consoleKeys.invites(activeTenant)],
    successMessage: (data) =>
      data.delivery === 'link'
        ? t('console:people.newLinkTitle')
        : data.delivery === 'sent'
          ? t('console:people.resent')
          : t('console:people.resendFailed'),
    onDone: (data, { invite: inv }) => {
      if (data.delivery === 'link' && data.token)
        setNewLink({
          email: inv.email,
          token: data.token,
          expiresAt: data.expires_at,
        })
    },
  })

  // A tenant can only remove a member. Nothing here re-activates an account:
  // its global status belongs to the deployment.
  const memberToggleMutation = usePrivilegedMutation<
    { member: RosterMemberDTO; tenant: string | null },
    unknown
  >({
    stepUpAction: 'disablePerson',
    mutationFn: ({ member, tenant }) =>
      consoleApi.removeMember(member.user_id, { tenant }),
    invalidateKeys: () => [consoleKeys.members(activeTenant)],
    successMessage: t('console:members.disabled'),
    onDone: (_data, { member }) => {
      setMemberToggle(null)
      setToReplace(leftPerson(member))
    },
  })

  const [roleChange, setRoleChange] = useState<RoleChange | null>(null)
  const roleMutation = usePrivilegedMutation<
    RoleChange & { tenant: string | null },
    unknown
  >({
    stepUpAction: 'changeRole',
    mutationFn: ({ member, role, tenant }) =>
      consoleApi.changeMemberRole(
        {
          user_id: member.user_id,
          tenant: tenant ?? '',
          role,
          ...(member.workspace_ids?.length
            ? { workspace_id: member.workspace_ids[0] }
            : {}),
        },
        { tenant },
      ),
    invalidateKeys: () => [consoleKeys.members(activeTenant)],
    successMessage: (_data, vars) =>
      t('console:members.roleChanged', { email: vars.member.email }),
    onDone: () => setRoleChange(null),
  })

  // Suspending keeps the person: their sessions and tokens stop at once and their role
  // and groups stay (Business). Reactivating restores them as they were.
  const suspendMutation = usePrivilegedMutation<
    { members: RosterMemberDTO[]; suspend: boolean; tenant: string | null },
    unknown
  >({
    stepUpAction: 'suspendPerson',
    mutationFn: async ({ members: targets, suspend, tenant }) => {
      for (const m of targets)
        await consoleApi.setMemberSuspended(m.user_id, suspend, { tenant })
    },
    invalidateKeys: () => [consoleKeys.members(activeTenant)],
    successMessage: (_data, vars) =>
      vars.suspend
        ? t('console:members.suspendedToast', { n: vars.members.length })
        : t('console:members.reactivatedToast', { n: vars.members.length }),
    onDone: () => {
      setSuspendTargets(null)
      setSelected(new Set())
    },
  })

  // the lost-device reset of a member's TOTP factor. The confirm dialog is
  // the guard the row's one-click label alone cannot be.
  const [totpResetTarget, setTotpResetTarget] =
    useState<RosterMemberDTO | null>(null)
  // A member's forgotten password, reset to a temporary one (MemberPasswordResetDialog).
  const [passwordResetTarget, setPasswordResetTarget] =
    useState<RosterMemberDTO | null>(null)
  const [sessionsTarget, setSessionsTarget] = useState<RosterMemberDTO | null>(
    null,
  )
  // The edition's act on a person that is open, with the person it was chosen for.
  const [memberAction, setMemberAction] = useState<OpenMemberAction | null>(
    null,
  )
  const MemberActionDialog = memberAction?.action.Dialog
  // What a member reaches: the panel mounts on the click and keeps that
  // organization.
  const [reachTarget, setReachTarget] = useState<RosterMemberDTO | null>(null)
  // The row whose menu opened the panel: its menu item is gone once the panel is open, so the
  // focus goes back to that row's menu button when the panel closes (WCAG 2.4.3).
  const reachRow = useRef<string | null>(null)
  // What was open or chosen under one authority ends when the authority changes (another
  // person, tenant or workspace, or the loss of the read): none of it was authorized for the
  // next one. A write already sent keeps its own tenant and is not this component's to end.
  const authority = JSON.stringify([
    epoch,
    confinedWorkspace ?? null,
    canReadMembers,
  ])
  const [authorityHeld, setAuthorityHeld] = useState(authority)
  if (authorityHeld !== authority) {
    setAuthorityHeld(authority)
    setOnboardButtonOpen(false)
    setRevoke(null)
    setNewLink(null)
    setToggle(null)
    setMemberToggle(null)
    setToReplace(null)
    setSearch('')
    setStatusFilter('all')
    setSelected(new Set())
    setSuspendTargets(null)
    setRoleChange(null)
    setTotpResetTarget(null)
    setPasswordResetTarget(null)
    setSessionsTarget(null)
    setMemberAction(null)
    setReachTarget(null)
  }
  const memberSessionsMutation = usePrivilegedMutation<
    { member: RosterMemberDTO; tenant: string | null },
    void
  >({
    stepUpAction: 'endSessions',
    mutationFn: ({ member, tenant }, authority) =>
      consoleApi.endMemberSessions(member.user_id, { ...authority, tenant }),
    successMessage: t('console:members.sessionsEnded'),
    onDone: () => setSessionsTarget(null),
  })
  const memberTOTPResetMutation = usePrivilegedMutation<
    { member: RosterMemberDTO; tenant: string | null },
    unknown
  >({
    stepUpAction: 'resetFactor',
    mutationFn: ({ member, tenant }) =>
      consoleApi.resetMemberTOTP(member.user_id, { tenant }),
    invalidateKeys: () => [consoleKeys.members(activeTenant)],
    successMessage: t('console:members.totpResetDone'),
    onDone: () => setTotpResetTarget(null),
  })

  // Flip a superadmin: an active account is disabled, an inactive one re-enabled.
  const toggleMutation = usePrivilegedMutation<OnboardedUser, OnboardedUser>({
    stepUpAction: 'superadmin',
    mutationFn: (u) =>
      consoleApi.setSuperadminActive(u.id, u.status !== 'active'),
    invalidateKeys: () => [consoleKeys.superadmins()],
    successMessage: (data) =>
      data.status === 'active'
        ? t('console:superadmins.enabled')
        : t('console:superadmins.disabled'),
    onDone: () => setToggle(null),
  })

  const items = invites.data?.items ?? []
  const pendingInvites = new Map(
    items.map((invite) => [invite.email.toLowerCase(), invite]),
  )
  // A failed read shows its error, never the list it had before.
  const roster =
    canReadMembers && !members.isError ? (members.data?.items ?? []) : []
  // A member whose invitation is still pending has not signed in yet: the row says
  // Invited, and the count says the same.
  const isInvited = (m: RosterMemberDTO) =>
    !m.sso_only && pendingInvites.has(m.email.toLowerCase())
  const externallyManaged = roster.some((m) => m.sso_only || m.external_id)
  // Directory groups are Business data: a roster without any has no Groups column.
  const showGroups = roster.some((m) => (m.groups?.length ?? 0) > 0)
  // The engine's last-owner question: does another owner who runs the organization
  // remain, active and over the whole organization? An owner confined to a workspace
  // cannot run it.
  const leavesAnOwner = (m: RosterMemberDTO) =>
    m.role !== 'owner' ||
    roster.some(
      (o) =>
        o.user_id !== m.user_id &&
        o.role === 'owner' &&
        o.status === 'active' &&
        !o.workspace_ids?.length,
    )
  const supers = superadmins.data?.items ?? []
  // The engine refuses to disable the last active superadmin (409 last_superadmin).
  const activeSupers = supers.filter((u) => u.status === 'active').length
  // The field answers each key at once; a long roster follows it.
  const needle = useDeferredValue(search).trim().toLowerCase()
  const matches = (email: string, name = '') =>
    needle === '' ||
    email.toLowerCase().includes(needle) ||
    name.toLowerCase().includes(needle)
  const shown = roster
    .filter(
      (m) =>
        (statusFilter === 'all' ||
          (statusFilter === 'invited'
            ? isInvited(m)
            : m.status === statusFilter && !isInvited(m))) &&
        matches(m.email, m.display_name),
    )
    // Who waits comes first, the rest in the engine's order.
    .sort((a, b) => Number(isInvited(b)) - Number(isInvited(a)))
  // An invitation the roster answers is that person's own row; the others have one of theirs.
  const rosterEmails = new Set(
    roster.filter(isInvited).map((m) => m.email.toLowerCase()),
  )
  const waiting = items.filter(
    (invite) =>
      !rosterEmails.has(invite.email.toLowerCase()) &&
      (statusFilter === 'all' || statusFilter === 'invited') &&
      matches(invite.email),
  )
  // Suspend and reactivate are the Business department surface; Community has none.
  const canSuspend = BUSINESS_BUILD && canManageMembers
  const mayBeSuspended = (m: RosterMemberDTO) =>
    m.status === 'active' &&
    m.user_id !== principal?.user_id &&
    leavesAnOwner(m)
  const picked = roster.filter((m) => selected.has(m.user_id))
  const pickedToSuspend = picked.filter(mayBeSuspended)
  const pickedToReactivate = picked.filter((m) => m.status === 'suspended')
  // A role is a control only where its change cannot lock anyone out. Your own role and
  // the last owner who runs the organization are read, with the reason. A member who
  // works within a workspace keeps it: the re-grant names that workspace, since the
  // route sets the role and the confinement together. A caller confined to a workspace
  // may grant only there: no control for them.
  const mayChangeRoles = canOnboard && !!activeTenant && !confinedWorkspace
  const roleControl = (m: RosterMemberDTO): RoleControl => {
    if (!mayChangeRoles || roleRank(m.role) > roleCeiling) return {}
    if (m.user_id === principal?.user_id) {
      return {
        refusal:
          m.role === 'owner'
            ? t('console:members.ownRoleReasonOwner')
            : t('console:members.ownRoleReason'),
      }
    }
    // One membership per organization carries one workspace; a roster listing more
    // cannot say which one a re-grant keeps.
    if ((m.workspace_ids?.length ?? 0) > 1)
      return { refusal: t('console:members.confinedRoleReason') }
    if (!leavesAnOwner(m))
      return { refusal: t('console:members.lastOwnerReason') }
    return {
      choices: PERSON_ROLES.filter(
        (r) => roleRank(r) <= roleCeiling && gives(r),
      ),
    }
  }

  // A pending invitation's two acts, the same on its own row and on its person's.
  const inviteActs = (invite: InviteDTO | undefined) =>
    invite && canOnboard ? (
      <>
        <Button
          variant="ghost"
          size="sm"
          disabled={resendMutation.isPending}
          onClick={() =>
            resendMutation.mutate({ invite, tenant: activeTenant })
          }
        >
          {invitesOff ? <Link2 /> : <Send />}
          {invitesOff
            ? t('console:people.newLink')
            : t('console:people.resend')}
        </Button>
        <Button variant="ghost" size="sm" onClick={() => setRevoke(invite)}>
          <Trash2 />
          {t('console:people.revoke')}
        </Button>
      </>
    ) : null

  return (
    <div className="flex flex-col gap-4 pt-4">
      {/* One header (CONCEPT §2 P2): the page's names People and carries Invite, its primary,
          at the top right; an edition's ways to add people stand beside it. */}
      {addActions.length > 0 ? (
        <PageSecondaryActions>
          {addActions.map(({ id, Component }) => (
            <Component key={id} />
          ))}
        </PageSecondaryActions>
      ) : null}
      {canOnboard && (
        <PagePrimaryAction>
          <Button
            variant="primary"
            size="sm"
            onClick={() => setOnboardOpen(true)}
          >
            <UserPlus />
            {t('console:people.onboard')}
          </Button>
        </PagePrimaryAction>
      )}

      {/* One table for the organization's people, the ones who wait first, with what each
          role can do beside it: a person choosing a role reads it without leaving the row. */}
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_20rem]">
        <Card>
          <CardHeader>
            <div className="min-w-0">
              <CardTitle>{t('console:members.title')}</CardTitle>
              <CardDescription>{t('console:members.caption')}</CardDescription>
            </div>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {items.length > 0 || externallyManaged ? (
              <div className="flex max-w-2xl flex-col gap-1 text-caption text-text-2">
                {items.length > 0 ? (
                  <p>{t('console:people.pendingCaption')}</p>
                ) : null}
                {externallyManaged ? (
                  <p>{t('console:members.externalManagedNotice')}</p>
                ) : null}
              </div>
            ) : null}
            {/* Silence here would read as nobody waiting. */}
            {invites.isError ? (
              <QueryErrorState
                error={invites.error}
                retry={() => void invites.refetch()}
                subject={t('console:people.pendingTitle')}
                size="panel"
              />
            ) : null}
            <ListTruncationBadge
              query={invites}
              label={t('intel:notices.listTruncated', { n: items.length })}
              hint={t('intel:notices.listTruncatedHint')}
              className="px-0 pt-0"
              filas={items.length}
            />
            {canReadMembers && (
              <ListTruncationBadge
                query={members}
                label={t('intel:notices.listTruncated', { n: roster.length })}
                hint={t('intel:notices.listTruncatedHint')}
                className="px-0 pt-0"
                filas={roster.length}
              />
            )}
            {!canReadMembers ? (
              <ForbiddenState
                icon={<ShieldOff />}
                title={t('console:members.readOnlyNotice')}
              />
            ) : members.isLoading ? (
              <div className="flex justify-center py-8">
                <Spinner />
              </div>
            ) : members.isError ? (
              <QueryErrorState
                error={members.error}
                retry={() => void members.refetch()}
              />
            ) : roster.length === 0 && items.length === 0 ? (
              <EmptyState
                icon={<Users />}
                title={t('console:members.none')}
                description={t('console:members.noneHint')}
              />
            ) : (
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  type="search"
                  className="w-64"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder={t('console:members.search')}
                  aria-label={t('console:members.search')}
                />
                <Select
                  value={statusFilter}
                  onValueChange={(v) =>
                    setStatusFilter(v as typeof statusFilter)
                  }
                >
                  <SelectTrigger
                    className="w-44"
                    aria-label={t('console:members.filterLabel')}
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">
                      {t('console:members.filterAll')}
                    </SelectItem>
                    <SelectItem value="active">
                      {t('console:members.statuses.active')}
                    </SelectItem>
                    {items.length > 0 || statusFilter === 'invited' ? (
                      <SelectItem value="invited">
                        {t('console:members.statuses.invited')}
                      </SelectItem>
                    ) : null}
                    {BUSINESS_BUILD ? (
                      <SelectItem value="suspended">
                        {t('console:members.statuses.suspended')}
                      </SelectItem>
                    ) : null}
                  </SelectContent>
                </Select>
                {canSuspend && picked.length > 0 ? (
                  <div
                    className="ml-auto flex flex-wrap items-center gap-2"
                    role="group"
                    aria-label={t('console:members.bulkLabel')}
                  >
                    <span className="text-caption text-muted-foreground">
                      {t('console:members.selected', { n: picked.length })}
                    </span>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={pickedToSuspend.length === 0}
                      onClick={() => setSuspendTargets(pickedToSuspend)}
                    >
                      {t('console:members.suspend')}
                    </Button>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={
                        pickedToReactivate.length === 0 ||
                        suspendMutation.isPending
                      }
                      onClick={() =>
                        suspendMutation.mutate({
                          members: pickedToReactivate,
                          suspend: false,
                          tenant: activeTenant,
                        })
                      }
                    >
                      {t('console:members.reactivate')}
                    </Button>
                  </div>
                ) : null}
              </div>
            )}
            {roster.length === 0 && items.length === 0 ? null : shown.length ===
                0 && waiting.length === 0 ? (
              canReadMembers && members.isSuccess ? (
                <EmptyState
                  icon={<Users />}
                  title={t('console:members.noMatch')}
                  description={t('console:members.noMatchHint')}
                />
              ) : null
            ) : (
              <>
                <XScroll accessibleLabel={t('console:members.title')}>
                  <StaticTable aria-label={t('console:members.title')}>
                    <thead>
                      <tr>
                        {canSuspend ? (
                          <th className="w-10">
                            <input
                              type="checkbox"
                              aria-label={t('console:members.selectAll')}
                              checked={
                                shown.length > 0 &&
                                shown.every((m) => selected.has(m.user_id))
                              }
                              onChange={(e) =>
                                setSelected(
                                  e.target.checked
                                    ? new Set(shown.map((m) => m.user_id))
                                    : new Set(),
                                )
                              }
                            />
                          </th>
                        ) : null}
                        <th>{t('console:members.user')}</th>
                        <th>{t('console:people.role')}</th>
                        <th>{t('console:members.lastActive')}</th>
                        {showGroups ? (
                          <th>{t('console:members.groups')}</th>
                        ) : null}
                        <th className="text-right">
                          {t('console:members.action')}
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {waiting.map((invite) => (
                        <InviteRow
                          key={invite.id}
                          invite={invite}
                          showSelect={canSuspend}
                          showGroups={showGroups}
                          acts={inviteActs(invite)}
                        />
                      ))}
                      {shown.map((member) => (
                        <RosterMemberRow
                          key={member.user_id}
                          member={member}
                          invite={
                            isInvited(member)
                              ? pendingInvites.get(member.email.toLowerCase())
                              : undefined
                          }
                          inviteActs={
                            isInvited(member)
                              ? inviteActs(
                                  pendingInvites.get(
                                    member.email.toLowerCase(),
                                  ),
                                )
                              : null
                          }
                          ownAccounts={accountsOf(member.user_id)}
                          canManage={canManageMembers}
                          showGroups={showGroups}
                          showSelect={canSuspend}
                          selected={selected.has(member.user_id)}
                          onSelect={(on) =>
                            setSelected((prev) => {
                              const next = new Set(prev)
                              if (on) next.add(member.user_id)
                              else next.delete(member.user_id)
                              return next
                            })
                          }
                          onSuspend={
                            canSuspend && mayBeSuspended(member)
                              ? () => setSuspendTargets([member])
                              : undefined
                          }
                          onReactivate={
                            canSuspend && member.status === 'suspended'
                              ? () =>
                                  suspendMutation.mutate({
                                    members: [member],
                                    suspend: false,
                                    tenant: activeTenant,
                                  })
                              : undefined
                          }
                          onToReplace={
                            canSuspend && member.status === 'suspended'
                              ? () => setToReplace(leftPerson(member))
                              : undefined
                          }
                          // Offered only where the engine accepts the removal: not your
                          // own row, not a role above yours, not from a caller confined
                          // to a workspace, and never the last owner who runs the
                          // organization.
                          canRemove={
                            member.user_id !== principal?.user_id &&
                            !confinedWorkspace &&
                            roleRank(member.role) <= roleCeiling &&
                            leavesAnOwner(member)
                          }
                          onToggle={setMemberToggle}
                          onResetTOTP={setTotpResetTarget}
                          // Offered only where the engine accepts the reset: a member
                          // whose credentials this organization holds, not your own row
                          // (Account › Password), not a role above yours, not from a
                          // caller confined to a workspace.
                          canResetPassword={
                            !!member.password_resettable &&
                            member.user_id !== principal?.user_id &&
                            !confinedWorkspace &&
                            roleRank(member.role) <= roleCeiling
                          }
                          onResetPassword={setPasswordResetTarget}
                          canEndSessions={member.user_id !== principal?.user_id}
                          // Your own authenticator is reset in Settings › Sign-in.
                          canResetTOTP={member.user_id !== principal?.user_id}
                          onEndSessions={setSessionsTarget}
                          memberActions={
                            member.user_id !== principal?.user_id
                              ? memberActions
                              : []
                          }
                          onMemberAction={(action) =>
                            setMemberAction({ action, member })
                          }
                          // Your own row keeps offering nothing (as the removal and the
                          // end of sessions).
                          onReach={
                            canReadReach &&
                            canReadMembers &&
                            member.user_id !== principal?.user_id
                              ? () => {
                                  reachRow.current = member.email
                                  setReachTarget(member)
                                }
                              : undefined
                          }
                          roleControl={roleControl(member)}
                          rolePending={roleMutation.isPending}
                          onRoleChange={(role) =>
                            setRoleChange({ member, role })
                          }
                        />
                      ))}
                    </tbody>
                  </StaticTable>
                </XScroll>
                {roster.length > 0 ? (
                  <MembersFoot
                    roster={roster}
                    shown={shown.length}
                    isInvited={isInvited}
                  />
                ) : null}
              </>
            )}
          </CardContent>
        </Card>

        <div className="flex min-w-0 flex-col gap-4">
          {canReadMembers ? <RolesSummary /> : null}
          {canReadSupers && (
            <Card>
              <CardHeader>
                <div className="min-w-0">
                  <CardTitle>{t('console:superadmins.title')}</CardTitle>
                  <CardDescription>
                    {t('console:superadmins.caption')}
                  </CardDescription>
                </div>
              </CardHeader>
              <CardContent>
                <ListTruncationBadge
                  query={superadmins}
                  label={t('intel:notices.listTruncated', { n: supers.length })}
                  hint={t('intel:notices.listTruncatedHint')}
                  className="px-0 pt-0 pb-3"
                  filas={supers.length}
                />
                {superadmins.isLoading ? (
                  <div className="flex justify-center py-8">
                    <Spinner />
                  </div>
                ) : superadmins.isError ? (
                  <QueryErrorState
                    error={superadmins.error}
                    retry={() => void superadmins.refetch()}
                    size="panel"
                  />
                ) : (
                  <ul
                    aria-label={t('console:superadmins.title')}
                    className="flex flex-col divide-y divide-line"
                  >
                    {supers.map((u) => {
                      const active = u.status === 'active'
                      const canToggle =
                        canManageSupers && (!active || activeSupers > 1)
                      return (
                        <li
                          key={u.id}
                          className="flex flex-wrap items-center gap-2 py-2 first:pt-0 last:pb-0"
                        >
                          <span className="min-w-0 flex-1 break-all text-body font-medium text-text">
                            {u.email}
                          </span>
                          {active ? null : (
                            <StatusChip tone="neutral">
                              {t('console:superadmins.inactive')}
                            </StatusChip>
                          )}
                          {canToggle && (
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={() => setToggle(u)}
                            >
                              {active ? <ShieldOff /> : <ShieldCheck />}
                              {active
                                ? t('console:superadmins.disable')
                                : t('console:superadmins.enable')}
                            </Button>
                          )}
                        </li>
                      )
                    })}
                  </ul>
                )}
              </CardContent>
            </Card>
          )}
        </div>
      </div>

      <Sheet open={onboardOpen} onOpenChange={setOnboardOpen}>
        <SheetContent className="max-w-md overflow-y-auto">
          {onboardOpen && (
            <RequireAssurance minAal={AAL.HARDWARE} action="invitePerson">
              <OnboardForm
                roleCeiling={roleCeiling}
                onClose={() => setOnboardOpen(false)}
              />
            </RequireAssurance>
          )}
        </SheetContent>
      </Sheet>

      {suspendTargets ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="suspendPerson"
          onOpenChange={(open) => !open && setSuspendTargets(null)}
          title={t('console:members.suspendTitle')}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setSuspendTargets(null)}
            title={t('console:members.suspendTitle')}
            description={
              suspendTargets.length === 1
                ? t('console:members.suspendBody', {
                    email: suspendTargets[0]?.email,
                  })
                : t('console:members.suspendBodyMany', {
                    n: suspendTargets.length,
                  })
            }
            confirmLabel={t('console:members.suspend')}
            tone="danger"
            pending={suspendMutation.isPending}
            onConfirm={() =>
              suspendMutation.mutate({
                members: suspendTargets,
                suspend: true,
                tenant: activeTenant,
              })
            }
          />
        </RequireAssuranceDialog>
      ) : null}

      {roleChange ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="changeRole"
          onOpenChange={(open) => !open && setRoleChange(null)}
          title={t('console:members.roleChangeTitle', {
            name: roleChange.member.display_name || roleChange.member.email,
            from: t(`console:members.roles.${roleChange.member.role}`),
            to: t(`console:members.roles.${roleChange.role}`),
          })}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setRoleChange(null)}
            title={t('console:members.roleChangeTitle', {
              name: roleChange.member.display_name || roleChange.member.email,
              from: t(`console:members.roles.${roleChange.member.role}`),
              to: t(`console:members.roles.${roleChange.role}`),
            })}
            description={
              roleRank(roleChange.role) > roleRank(roleChange.member.role)
                ? t(`console:members.roleGains.${roleChange.role}`)
                : t(`console:members.roleLoses.${roleChange.role}`)
            }
            confirmLabel={t('console:members.roleChangeConfirm')}
            pending={roleMutation.isPending}
            onConfirm={() =>
              roleMutation.mutate({ ...roleChange, tenant: activeTenant })
            }
            onCloseAutoFocus={(event) => {
              // Back to the row's control that asked.
              event.preventDefault()
              document
                .getElementById(roleControlId(roleChange.member.user_id))
                ?.focus()
            }}
          />
        </RequireAssuranceDialog>
      ) : null}

      {memberToggle ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="disablePerson"
          onOpenChange={(open) => !open && setMemberToggle(null)}
          title={t('console:members.disableTitle')}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setMemberToggle(null)}
            title={t('console:members.disableTitle')}
            description={t('console:members.disableBody', {
              email: memberToggle.email,
            })}
            confirmLabel={t('console:members.disable')}
            tone="danger"
            pending={memberToggleMutation.isPending}
            onConfirm={() =>
              memberToggleMutation.mutate({
                member: memberToggle,
                tenant: activeTenant,
              })
            }
          >
            {memberToggle.sso_only || memberToggle.external_id ? (
              <p>{t('console:members.idpManagedConfirm')}</p>
            ) : null}
          </ConfirmDialog>
        </RequireAssuranceDialog>
      ) : null}

      <MemberToReplaceDialog
        person={toReplace}
        onClose={() => setToReplace(null)}
      />

      {totpResetTarget ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="resetFactor"
          onOpenChange={(open) => !open && setTotpResetTarget(null)}
          title={t('console:members.totpResetTitle')}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setTotpResetTarget(null)}
            title={t('console:members.totpResetTitle')}
            description={t('console:members.totpResetBody', {
              email: totpResetTarget.email,
            })}
            confirmLabel={t('console:members.totpReset')}
            tone="danger"
            pending={memberTOTPResetMutation.isPending}
            onConfirm={() =>
              memberTOTPResetMutation.mutate({
                member: totpResetTarget,
                tenant: activeTenant,
              })
            }
          />
        </RequireAssuranceDialog>
      ) : null}

      {passwordResetTarget ? (
        <MemberPasswordResetDialog
          member={passwordResetTarget}
          tenant={activeTenant}
          onClose={() => setPasswordResetTarget(null)}
        />
      ) : null}

      {sessionsTarget ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="endSessions"
          onOpenChange={(open) => !open && setSessionsTarget(null)}
          title={t('console:members.endSessionsFor', {
            email: sessionsTarget.email,
          })}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setSessionsTarget(null)}
            title={t('console:members.endSessionsFor', {
              email: sessionsTarget.email,
            })}
            description={t('console:members.endSessionsBody', {
              email: sessionsTarget.email,
            })}
            confirmLabel={t('console:members.endSessions')}
            tone="danger"
            pending={memberSessionsMutation.isPending}
            onConfirm={() =>
              memberSessionsMutation.mutate({
                member: sessionsTarget,
                tenant: activeTenant,
              })
            }
          />
        </RequireAssuranceDialog>
      ) : null}

      {memberAction && MemberActionDialog ? (
        <MemberActionDialog
          member={memberAction.member}
          onClose={() => setMemberAction(null)}
        />
      ) : null}

      <Dialog
        open={toggle !== null}
        onOpenChange={(o) => !o && setToggle(null)}
      >
        <DialogContent className="max-w-md">
          {toggle && (
            <RequireAssurance minAal={AAL.HARDWARE} action="superadmin">
              <ToggleSuperadminPanel
                user={toggle}
                pending={toggleMutation.isPending}
                onCancel={() => setToggle(null)}
                onConfirm={() => toggleMutation.mutate(toggle)}
              />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <Dialog
        open={reachTarget !== null}
        onOpenChange={(o) => !o && setReachTarget(null)}
      >
        <DialogContent
          className="max-w-2xl"
          aria-describedby={undefined}
          onCloseAutoFocus={(event) => {
            const email = reachRow.current
            const opener = email
              ? Array.from(
                  document.querySelectorAll<HTMLButtonElement>(
                    'button[aria-label]',
                  ),
                ).find(
                  (b) =>
                    b.getAttribute('aria-label') ===
                    t('console:agents.rowMenu', { name: email }),
                )
              : undefined
            if (!opener?.isConnected) return
            event.preventDefault()
            opener.focus()
          }}
        >
          <DialogTitle className="sr-only">
            {t('console:reach.dialogTitle')}
          </DialogTitle>
          {canReadReach && ReachPanel && reachTarget && (
            <ReachPanel subjectKind="user" subjectRef={reachTarget.user_id} />
          )}
        </DialogContent>
      </Dialog>

      <Sheet
        open={newLink !== null}
        onOpenChange={(o) => !o && setNewLink(null)}
      >
        <SheetContent className="max-w-md overflow-y-auto">
          {newLink && (
            <InviteLinkPanel
              title={t('console:people.newLinkTitle')}
              email={newLink.email}
              token={newLink.token}
              expiresAt={newLink.expiresAt}
              replaced
              onClose={() => setNewLink(null)}
            />
          )}
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={revoke !== null}
        onOpenChange={(o) => !o && setRevoke(null)}
        title={t('console:people.revokeTitle')}
        description={t('console:people.revokeBody', {
          email: revoke?.email ?? '',
        })}
        confirmLabel={t('console:people.revoke')}
        tone="danger"
        pending={revokeMutation.isPending}
        onConfirm={() =>
          revoke &&
          revokeMutation.mutate({ id: revoke.id, tenant: activeTenant })
        }
      />
    </div>
  )
}

/** An invitation the roster does not answer yet: who it is for, the role, until when. */
function InviteRow({
  invite,
  showSelect,
  showGroups,
  acts,
}: {
  invite: InviteDTO
  showSelect: boolean
  showGroups: boolean
  acts: ReactNode
}) {
  const { t } = useTranslation('console')
  return (
    <tr>
      {showSelect ? <td className="w-10" /> : null}
      <td>
        <div className="flex min-w-0 items-center gap-2">
          <MonoMark name={invite.email} />
          <div className="flex min-w-0 flex-col items-start gap-0.5">
            <span className="truncate font-medium text-foreground">
              {invite.email}
            </span>
            <StatusChip tone="warn">{t('members.statuses.invited')}</StatusChip>
          </div>
        </div>
      </td>
      <td>
        <Badge variant="neutral">
          {t(`members.roles.${invite.role}`, invite.role)}
        </Badge>
      </td>
      <td className="text-text-2">
        <InviteUntil invite={invite} />
      </td>
      {showGroups ? <td /> : null}
      <td className="text-right">{acts}</td>
    </tr>
  )
}

/** Until when an invitation's link works. */
function InviteUntil({ invite }: { invite: InviteDTO }) {
  const { t } = useTranslation('console')
  return (
    <span title={formatDateTime(invite.expires_at)}>
      {t('people.until', {
        date: new Date(invite.expires_at).toLocaleDateString(currentLanguage()),
      })}
    </span>
  )
}

function RosterMemberRow({
  member,
  invite,
  inviteActs,
  ownAccounts = [],
  canManage,
  canRemove,
  onToggle,
  onResetTOTP,
  canEndSessions,
  canResetTOTP,
  canResetPassword = false,
  onResetPassword,
  onEndSessions,
  memberActions,
  onMemberAction,
  showGroups,
  showSelect,
  selected,
  onSelect,
  onSuspend,
  onReactivate,
  onToReplace,
  onReach,
  roleControl = {},
  rolePending = false,
  onRoleChange,
}: {
  member: RosterMemberDTO
  /** The invitation a local account has not accepted yet, and what can be done with it. */
  invite?: InviteDTO
  inviteActs?: ReactNode
  /** An administrator of profiles: the person's own accounts, each with its state and Sign out. */
  ownAccounts?: OwnedAccount[]
  canManage: boolean
  /** False wherever the engine would refuse the removal (PeopleTab decides). */
  canRemove: boolean
  onToggle: (member: RosterMemberDTO) => void
  onResetTOTP: (member: RosterMemberDTO) => void
  canEndSessions: boolean
  /** Whether this row may offer the authenticator reset: not on your own row. */
  canResetTOTP: boolean
  /** Whether this row may offer the password reset (PeopleTab decides, as the engine). */
  canResetPassword?: boolean
  onResetPassword?: (member: RosterMemberDTO) => void
  onEndSessions: (member: RosterMemberDTO) => void
  /** The edition's acts on this person, after End sign-ins (none on your own row). */
  memberActions: readonly MemberActionExtension[]
  onMemberAction: (action: MemberActionExtension) => void
  /** Whether the table has a Groups column (directory groups, Business). */
  showGroups: boolean
  /** Business: the row's checkbox for a bulk action. */
  showSelect?: boolean
  selected?: boolean
  onSelect?: (on: boolean) => void
  /** Business: set when the member may be suspended / reactivated. */
  onSuspend?: () => void
  onReactivate?: () => void
  /** Business: what a suspended person could still know, to replace. */
  onToReplace?: () => void
  /** Set when the caller reads people: opens what this member reaches. */
  onReach?: () => void
  /** The roles this caller may give, or why the role is read only. */
  roleControl?: RoleControl
  rolePending?: boolean
  onRoleChange?: (role: string) => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const active = member.status === 'active'
  const canEnd = canManage && active && canEndSessions
  const canReset = canManage && !member.sso_only && canResetTOTP
  const canResetPass = canManage && canResetPassword && !!onResetPassword
  const canDrop = canManage && canRemove
  const hasMenu =
    canEnd ||
    canReset ||
    canResetPass ||
    canDrop ||
    !!onSuspend ||
    !!onReactivate ||
    !!onToReplace ||
    !!onReach ||
    memberActions.length > 0
  const displayName =
    member.display_name && member.display_name !== member.email
      ? member.display_name
      : undefined
  return (
    <tr>
      {showSelect ? (
        <td className="w-10">
          <input
            type="checkbox"
            aria-label={t('console:members.selectRow', { email: member.email })}
            checked={!!selected}
            onChange={(e) => onSelect?.(e.target.checked)}
          />
        </td>
      ) : null}
      <td>
        {/* The person: their mark, then the name over the address (the address alone when
            there is no other name). */}
        <div
          className={cn(
            'flex min-w-0 items-center gap-2',
            // A cell with a button has no padding of its own: under a name and address, the accounts
            // fill the row up to its lines.
            ownAccounts.length > 0 && 'py-2',
          )}
        >
          <MonoMark name={displayName ?? member.email} />
          <div className="flex min-w-0 flex-col items-start">
            {displayName ? (
              <span
                className="truncate font-medium text-foreground"
                title={displayName}
              >
                {displayName}
              </span>
            ) : null}
            <span
              className={
                displayName
                  ? 'truncate text-caption text-muted-foreground'
                  : 'truncate font-medium text-foreground'
              }
            >
              {member.email}
            </span>
            {/* Active is the rest: only another state is said. */}
            {invite && active ? (
              <StatusChip tone="warn">
                {t('console:members.statuses.invited')}
              </StatusChip>
            ) : active ? null : (
              <StatusChip tone={member.status === 'error' ? 'bad' : 'neutral'}>
                {t(`console:members.statuses.${member.status}`, member.status)}
              </StatusChip>
            )}
            <PersonAccounts accounts={ownAccounts} />
          </div>
        </div>
      </td>
      <td>
        {roleControl.choices ? (
          <Select
            value={member.role}
            onValueChange={onRoleChange}
            disabled={rolePending}
          >
            <SelectTrigger
              id={roleControlId(member.user_id)}
              className="w-36"
              aria-label={t('console:members.roleOf', { email: member.email })}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {roleControl.choices.map((role) => (
                <SelectItem key={role} value={role}>
                  {t(`console:members.roles.${role}`, role)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="neutral">
              {t(`console:members.roles.${member.role}`, member.role)}
            </Badge>
            {roleControl.refusal ? (
              <span className="text-caption text-muted-foreground">
                {roleControl.refusal}
              </span>
            ) : null}
          </div>
        )}
      </td>
      {/* What the members read says, never a guess: an engine that reports neither field
          leaves the line out, and a person who never signed in is said so in words. Under it,
          how they sign in and the sign-ins open now. */}
      <td data-testid="member-last-active" className="text-text-2">
        <div className="flex flex-col">
          {invite ? (
            <InviteUntil invite={invite} />
          ) : member.last_active_at ? (
            <span
              className="whitespace-nowrap"
              title={formatDateTime(member.last_active_at)}
            >
              {formatRelativeTime(member.last_active_at)}
            </span>
          ) : member.active_sessions === undefined ? null : (
            <span>{t('console:members.neverActive')}</span>
          )}
          {/* The line breaks between the two, never inside one ("8" / "sign-ins now"). */}
          {invite ? null : (
            <span className="text-caption text-text-3 tabular-nums">
              <span className="whitespace-nowrap">
                {member.sso_only
                  ? t('console:members.ssoOnly')
                  : t('console:members.password')}
                {member.active_sessions ? ' ·' : null}
              </span>
              {member.active_sessions ? (
                <>
                  {' '}
                  <span className="whitespace-nowrap">
                    {t('console:members.signIns', {
                      count: member.active_sessions,
                    })}
                  </span>
                </>
              ) : null}
            </span>
          )}
        </div>
      </td>
      {showGroups ? (
        <td>
          {member.groups?.length ? (
            <div className="flex flex-wrap gap-1">
              {member.groups.map((group) => (
                <Badge key={group} variant="outline">
                  {group}
                </Badge>
              ))}
            </div>
          ) : (
            <span className="text-muted-foreground">
              {t('console:members.noGroups')}
            </span>
          )}
        </td>
      ) : null}
      <td className="text-right">
        {hasMenu || inviteActs ? (
          <div className="flex flex-wrap items-center justify-end gap-2">
            {inviteActs}
            {/* An account the deployment suspended cannot be re-activated by an
                organization; removing it is the one thing this organization can do. */}
            {canDrop && !active ? (
              <span className="text-caption text-muted-foreground">
                {t('console:members.suspendedHint')}
              </span>
            ) : null}
            {/* One menu per row: three text buttons per row pushed the table past
                the edge of its card. */}
            {hasMenu ? (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('console:agents.rowMenu', {
                      name: member.email,
                    })}
                  >
                    <MoreHorizontal />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  {/* Its words name the member, so the item reads the same to every reader. */}
                  {onReach ? (
                    <DropdownMenuItem onSelect={onReach}>
                      {t('console:reach.openFor', { name: member.email })}
                    </DropdownMenuItem>
                  ) : null}
                  {onSuspend ? (
                    <DropdownMenuItem
                      onSelect={onSuspend}
                      aria-label={t('console:members.suspendFor', {
                        email: member.email,
                      })}
                    >
                      {t('console:members.suspend')}
                    </DropdownMenuItem>
                  ) : null}
                  {onReactivate ? (
                    <DropdownMenuItem
                      onSelect={onReactivate}
                      aria-label={t('console:members.reactivateFor', {
                        email: member.email,
                      })}
                    >
                      {t('console:members.reactivate')}
                    </DropdownMenuItem>
                  ) : null}
                  {onToReplace ? (
                    <DropdownMenuItem
                      onSelect={onToReplace}
                      aria-label={t('console:toReplace.openFor', {
                        email: member.email,
                      })}
                    >
                      {t('console:toReplace.open')}
                    </DropdownMenuItem>
                  ) : null}
                  {canEnd ? (
                    <DropdownMenuItem
                      onSelect={() => onEndSessions(member)}
                      aria-label={t('console:members.endSessionsFor', {
                        email: member.email,
                      })}
                    >
                      {t('console:members.endSessions')}
                    </DropdownMenuItem>
                  ) : null}
                  {memberActions.map((action) => (
                    <DropdownMenuItem
                      key={action.id}
                      onSelect={() => onMemberAction(action)}
                      aria-label={action.labelFor(member.email)}
                    >
                      {action.label()}
                    </DropdownMenuItem>
                  ))}
                  {canResetPass ? (
                    <DropdownMenuItem
                      onSelect={() => onResetPassword?.(member)}
                      aria-label={t('console:members.passwordResetLabel', {
                        email: member.email,
                      })}
                    >
                      {t('console:members.passwordReset')}
                    </DropdownMenuItem>
                  ) : null}
                  {canReset ? (
                    <DropdownMenuItem
                      onSelect={() => onResetTOTP(member)}
                      aria-label={t('console:members.totpResetLabel', {
                        email: member.email,
                      })}
                    >
                      {t('console:members.totpReset')}
                    </DropdownMenuItem>
                  ) : null}
                  {/* Removing a member is an action with a confirmation, never a switch. */}
                  {canDrop ? (
                    <DropdownMenuItem
                      variant="destructive"
                      onSelect={() => onToggle(member)}
                      aria-label={t('console:members.toggleDisableLabel', {
                        email: member.email,
                      })}
                    >
                      {t('console:members.disable')}
                    </DropdownMenuItem>
                  ) : null}
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
          </div>
        ) : null}
      </td>
    </tr>
  )
}

function OnboardForm({
  roleCeiling,
  onClose,
}: {
  roleCeiling: number
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant } = useAuth()
  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('')
  const gives = useGivenRoles()
  const roles = PERSON_ROLES.filter(
    (role) => roleRank(role) <= roleCeiling && gives(role),
  )
  const [role, setRole] = useState<string>(
    roles.includes('editor') ? 'editor' : (roles[0] ?? ''),
  )
  // An invitation is the one step: the person chooses their own password.
  const [mode, setMode] = useState<'password' | 'invite'>('invite')
  // No invitation mailer (server-info): the engine would answer a mailed invitation 409,
  // so it hands the invitation's secret to this session once, as a link to send.
  const invitesOff = useServerInfo().data?.invite_delivery_unavailable === true
  const [password, setPassword] = useState('')
  const [invite, setInvite] = useState<OnboardResult['invite'] | null>(null)
  const [consent, setConsent] = useState(false)
  // The engine's own sentence when it refuses the request (ID's account sweep: a malformed
  // address came back "User onboarded."). Shown in the form, not as a generic toast.
  const [refused, setRefused] = useState('')

  // The tenant of the click travels in the variables (see PeopleTab).
  const mutation = usePrivilegedMutation<
    { tenant: string | null },
    OnboardResponse
  >({
    stepUpAction: 'invitePerson',
    mutationFn: ({ tenant }) => {
      setRefused('')
      return consoleApi.onboard(
        {
          email: email.trim(),
          display_name: displayName.trim() || undefined,
          role,
          mode,
          password: mode === 'password' ? password : undefined,
          delivery: mode === 'invite' && invitesOff ? 'link' : undefined,
        },
        { tenant },
      )
    },
    // A 409 too: invite mode the engine cannot mail, when server-info had not said so yet.
    onError: (err) => {
      // A person on the organization's single sign-on takes no password (409
      // sso_account): said here, in the console's words.
      if (err instanceof ApiError && err.code === 'sso_account') {
        setRefused(t('console:members.ssoAccountPassword'))
        return true
      }
      // Nor a person with their own sign-in whose account this organization does not
      // hold (409 account_has_own_credentials): they are invited instead.
      if (
        err instanceof ApiError &&
        err.code === 'account_has_own_credentials'
      ) {
        setRefused(t('console:members.ownCredentialsPassword'))
        return true
      }
      // Nor a member, re-added: onboarding resets no password (409 already_member).
      if (err instanceof ApiError && err.code === 'already_member') {
        setRefused(t('console:members.alreadyMemberPassword'))
        return true
      }
      if (
        !(err instanceof ApiError) ||
        !(err.status === 400 || err.code === 'invite_delivery_unavailable') ||
        !err.message
      )
        return false
      setRefused(err.message)
      return true
    },
    // The roster too: a new account is a member at once, and the Users table showed only
    // the administrator until the page was left (ID's account sweep, P2).
    invalidateKeys: () => [
      consoleKeys.invites(activeTenant),
      consoleKeys.members(activeTenant),
    ],
    successMessage: (data) =>
      isConsentRequired(data)
        ? t('console:onboard.consentRequiredToast')
        : data.invite
          ? t('console:onboard.inviteCreatedTitle')
          : t('console:onboard.created'),
    onDone: (data) => {
      // An existing account is never added here: it joins only by its holder's
      // consent. An invitation is mailed to the invitee, or its link shown here once.
      if (isConsentRequired(data)) setConsent(true)
      else if (data.invite) setInvite(data.invite)
      else onClose()
    },
  })

  // The engine's own rule, the one sign-in uses (lib/email): an address the engine would
  // refuse is not sent ("bad@" passed the old check, which only looked for an @), and an
  // internal-domain address the engine accepts is not refused.
  const emailValid = isEngineEmail(email)
  const valid =
    roles.some((choice) => choice === role) &&
    emailValid &&
    (mode === 'invite' || password.length >= 8)

  if (consent) {
    return (
      <>
        <SheetHeader>
          <SheetTitle>{t('console:onboard.consentRequiredTitle')}</SheetTitle>
          <SheetDescription>
            {t('console:onboard.consentRequiredBody', { email })}
          </SheetDescription>
        </SheetHeader>
        <SheetFooter>
          <Button onClick={onClose} offlineOk>
            {t('console:onboard.done')}
          </Button>
        </SheetFooter>
      </>
    )
  }

  // Without its secret a link would look right and never work: the answer then reads
  // as an invitation that could not be delivered.
  if (invite?.delivery === 'link' && invite.token) {
    return (
      <InviteLinkPanel
        title={t('console:onboard.inviteCreatedTitle')}
        email={email}
        token={invite.token}
        expiresAt={invite.expires_at}
        onClose={onClose}
      />
    )
  }

  if (invite) {
    return (
      <>
        <SheetHeader>
          <SheetTitle>{t('console:onboard.inviteCreatedTitle')}</SheetTitle>
          <SheetDescription>
            {invite.delivery === 'sent'
              ? t('console:onboard.inviteSentBody', { email })
              : t('console:onboard.inviteFailedBody', { email })}
          </SheetDescription>
        </SheetHeader>
        <SheetFooter>
          <Button onClick={onClose} offlineOk>
            {t('console:onboard.done')}
          </Button>
        </SheetFooter>
      </>
    )
  }

  return (
    <>
      <SheetHeader>
        <SheetTitle>{t('console:onboard.title')}</SheetTitle>
        <SheetDescription>{t('console:onboard.body')}</SheetDescription>
      </SheetHeader>

      <div className="flex flex-col gap-4">
        <SecondPersonStopsSessions />
        <Field
          label={t('console:people.email')}
          htmlFor="ob-email"
          description={t('console:onboard.emailHint')}
          error={
            email.trim() && !emailValid
              ? t('common:validation.email')
              : undefined
          }
          fix={t('common:fix.email')}
          required
        >
          <Input
            id="ob-email"
            type="email"
            value={email}
            aria-invalid={!!email.trim() && !emailValid}
            onChange={(e) => setEmail(e.target.value)}
          />
        </Field>
        <Field
          label={t('console:onboard.displayName')}
          htmlFor="ob-name"
          description={t('console:onboard.displayNameHint')}
        >
          <Input
            id="ob-name"
            value={displayName}
            onChange={(e) => setDisplayName(e.target.value)}
          />
        </Field>
        <Field
          label={t('console:people.role')}
          htmlFor="ob-role"
          description={t('console:onboard.roleHint')}
        >
          <Select value={role} onValueChange={setRole}>
            <SelectTrigger id="ob-role">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {roles.map((r) => (
                <SelectItem key={r} value={r}>
                  {t(`console:members.roles.${r}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field
          label={t('console:onboard.mode')}
          htmlFor="ob-mode"
          // Why the invitation is a link: only beside the link. An initial password
          // involves no link to send.
          description={
            invitesOff && mode === 'invite'
              ? t('console:onboard.inviteUnavailable')
              : undefined
          }
        >
          <Select
            value={mode}
            onValueChange={(v) => setMode(v as 'password' | 'invite')}
          >
            <SelectTrigger id="ob-mode">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="invite">
                {invitesOff
                  ? t('console:onboard.modeLink')
                  : t('console:onboard.modeInvite')}
              </SelectItem>
              <SelectItem value="password">
                {t('console:onboard.modePassword')}
              </SelectItem>
            </SelectContent>
          </Select>
        </Field>
        {mode === 'password' && (
          <Field
            label={t('console:onboard.password')}
            htmlFor="ob-pass"
            description={t('console:onboard.passwordHint')}
            required
          >
            <Input
              id="ob-pass"
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
        )}
        {refused ? (
          <p role="alert" className="text-body text-danger">
            {refused}
          </p>
        ) : null}
      </div>

      <SheetFooter className="sm:flex-wrap">
        <Button
          variant="secondary"
          onClick={onClose}
          disabled={mutation.isPending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        <DisabledReason
          disabled={!valid}
          reason={
            !emailValid
              ? t('console:onboard.submitNeedsEmail')
              : mode === 'password' && password.length < 8
                ? t('console:onboard.submitNeedsPassword')
                : t('console:onboard.submitInvite')
          }
          mode="native"
          className="contents [&>[data-slot=disabled-reason-text]]:basis-full [&>[data-slot=disabled-reason-text]]:justify-end"
        >
          <Button
            variant="primary"
            onClick={() => mutation.mutate({ tenant: activeTenant })}
            disabled={mutation.isPending}
          >
            {mutation.isPending ? <Spinner size="sm" aria-hidden /> : <Plus />}
            {mode === 'invite'
              ? t('console:onboard.submitInvite')
              : t('console:onboard.submit')}
          </Button>
        </DisabledReason>
      </SheetFooter>
    </>
  )
}

// InviteLinkPanel shows an invitation's link the one time the engine hands its secret
// to this session. No list or read shows it again: a lost link is replaced by a new
// one from the pending invitation, which voids the old one.
function InviteLinkPanel({
  title,
  email,
  token,
  expiresAt,
  replaced = false,
  onClose,
}: {
  title: string
  email: string
  token: string
  expiresAt: string
  /** A new link for a pending invitation: the one made before stops working. */
  replaced?: boolean
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const { state, copy } = useCopy()
  const fragment = encodeURIComponent(token)
  const link = `${window.location.origin}/accept-invite#token=${fragment}`
  const expires = new Date(expiresAt).toLocaleDateString(currentLanguage())
  return (
    <>
      <SheetHeader>
        <SheetTitle>{title}</SheetTitle>
        <SheetDescription>
          {t('console:onboard.inviteLinkFor', { email })}
          {replaced ? ` ${t('console:people.newLinkNote')}` : null}
        </SheetDescription>
      </SheetHeader>
      <Field
        label={t('console:onboard.inviteLinkLabel')}
        htmlFor="ob-invite-link"
        description={t('console:onboard.inviteLinkBody', { date: expires })}
      >
        <Input
          id="ob-invite-link"
          value={link}
          readOnly
          mono
          onFocus={(e) => e.currentTarget.select()}
        />
      </Field>
      <SheetFooter>
        <Button variant="secondary" onClick={() => void copy(link)}>
          {state === 'copied' ? <Check /> : <Copy />}
          {state === 'copied'
            ? t('common:actions.copied')
            : t('console:onboard.copyLink')}
        </Button>
        <Button variant="primary" onClick={onClose} offlineOk>
          {t('console:onboard.done')}
        </Button>
      </SheetFooter>
    </>
  )
}

// ToggleSuperadminPanel confirms enabling/disabling an internal superadmin, behind
// the AAL3 step-up its caller wraps it in. Disabling is reversible (the backend marks
// the account inactive and revokes its credentials, never deletes it) and deny-closed
// against disabling the last active superadmin — surfaced as a toast if attempted.
function ToggleSuperadminPanel({
  user,
  pending,
  onCancel,
  onConfirm,
}: {
  user: OnboardedUser
  pending: boolean
  onCancel: () => void
  onConfirm: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const active = user.status === 'active'
  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {active
            ? t('console:superadmins.disableTitle')
            : t('console:superadmins.enableTitle')}
        </DialogTitle>
        <DialogDescription>
          {active
            ? t('console:superadmins.disableBody', { email: user.email })
            : t('console:superadmins.enableBody', { email: user.email })}
        </DialogDescription>
      </DialogHeader>
      <DialogFooter>
        <Button
          variant="secondary"
          onClick={onCancel}
          disabled={pending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        <Button
          variant={active ? 'destructive' : 'primary'}
          onClick={onConfirm}
          disabled={pending}
        >
          {pending ? (
            <Spinner size="sm" aria-hidden />
          ) : active ? (
            <ShieldOff />
          ) : (
            <ShieldCheck />
          )}
          {active
            ? t('console:superadmins.disable')
            : t('console:superadmins.enable')}
        </Button>
      </DialogFooter>
    </>
  )
}

/**
 * The members table's foot: how many people the organization has, how many are
 * active and suspended, and how many the search and the state filter show. Counted from the
 * roster the engine answered; a part with nothing in it is left out.
 */
function MembersFoot({
  roster,
  shown,
  isInvited,
}: {
  roster: readonly RosterMemberDTO[]
  shown: number
  isInvited: (m: RosterMemberDTO) => boolean
}) {
  const { t } = useTranslation('console')
  // Counted as each row reads: an active member still invited is Invited, not Active.
  const invited = roster.filter(
    (m) => m.status === 'active' && isInvited(m),
  ).length
  const active = roster.filter(
    (m) => m.status === 'active' && !isInvited(m),
  ).length
  const suspended = roster.filter((m) => m.status === 'suspended').length
  const parts = [
    t('console:members.footTotal', { n: roster.length }),
    active > 0
      ? t('console:members.footState', {
          state: t('console:members.statuses.active'),
          n: active,
        })
      : null,
    invited > 0
      ? t('console:members.footState', {
          state: t('console:members.statuses.invited'),
          n: invited,
        })
      : null,
    suspended > 0
      ? t('console:members.footState', {
          state: t('console:members.statuses.suspended'),
          n: suspended,
        })
      : null,
    shown !== roster.length
      ? t('console:members.footShown', { n: shown })
      : null,
  ].filter(Boolean)
  return (
    <p
      data-testid="members-foot"
      className="px-1 pt-2 text-caption text-text-2 tabular-nums"
    >
      {parts.join(' · ')}
    </p>
  )
}
