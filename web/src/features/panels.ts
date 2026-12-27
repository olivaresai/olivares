// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ComponentType, ReactNode } from 'react'
import type {
  RBACCatalogDTO,
  CustomRoleDTO,
  PermGroupDTO,
  GroupDTO,
  RosterMemberDTO,
} from './console/api'
import type {
  PdpPolicyTest,
  PdpPublishResult,
  PdpRollbackResult,
} from './shared/pdp-authoring'
import type { StepUpAttempt } from '@/stores/step-up'
import type { PaidEdition } from '@/components/ui/edition-note'
import { useAuth } from '@/lib/auth/context'
import { useOpensAtEdition } from './console/commercial-edition'
import { PANEL_EXTENSIONS } from './extensions'
import type { FeatureCapability, FeatureView } from './registry'
import type { CapabilityAccess } from '@/lib/auth/capabilities'
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'

/** Optional edition authority for a shared room. Default builds keep their reflection. */
export interface ConsoleAccessExtension {
  readonly capability: FeatureCapability
  readonly continuity: FeatureView['continuity']
  readonly useOperation: (
    operation: string,
    permission: string,
  ) => {
    current: boolean
    workspace: string | null
    access: CapabilityAccess | null
  }
  readonly usePreflight: (
    operation: string,
    workspace?: string | null,
  ) => (
    authority: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => Promise<Pick<RequestOptions, 'signal' | 'dispatchGuard'>>
}

/**
 * A panel that a build-time extension adds inside a public page: a tab or a card. The
 * default console carries none (`PANEL_EXTENSIONS` in ./extensions); a paid build's
 * extensions module supplies them. The panel makes its own reads and RBAC checks;
 * `permission` and `minEdition` only decide whether the page offers it, as they do for a
 * page (`FeatureView`).
 */
export interface PanelExtension {
  readonly id: string
  readonly permission?: string
  /** The lowest edition that holds the panel: below it the page offers it only while it
   * holds something stored (`PanelExtensions.useStoredPanels`). */
  readonly minEdition?: PaidEdition
  /** A panel of a page that itself opens below its edition for what it stored: it opens
   * with that page (`FeatureView.readsBelow`). */
  readonly readsBelow?: boolean
  readonly Component: ComponentType
}

/** A panel shown as a tab: it names itself, evaluated on render for the current language. */
export interface TabExtension extends PanelExtension {
  readonly label: () => string
  /** The technical term the plain label stands for, shown after it (a tab named by its job). */
  readonly term?: string
}

/**
 * One more way to sign a profile in, offered under "Other ways" in AI tools (Add profile
 * and a profile's Sign in). The default console offers none besides the terminal command.
 */
export interface ProfileSignInExtension {
  readonly id: string
  readonly permission?: string
  readonly Component: ComponentType<{
    /** The tool's driver key. */
    driver: string
    /** The profile's reference; absent for the organization's default login. */
    accountRef?: string
    /** The profile's name; absent for the organization's default login, which has none. */
    accountName?: string
  }>
}

/** An identity section placed beside the local sign-in sections. */
export interface IdentityTabExtension extends TabExtension {
  readonly group: string
}

/**
 * One more act on a person, in their People row's menu right after End sign-ins: a paid build
 * adds it (`PANEL_EXTENSIONS.memberActions`). The menu shows `label` and names the item
 * `labelFor(email)`; choosing it mounts `Dialog` for that person, which makes its own reads,
 * calls and checks and calls `onClose` when it is done. Never offered on the caller's own row.
 */
export interface MemberActionExtension {
  readonly id: string
  readonly permission?: string
  /** The lowest edition that holds the act, as for a panel. */
  readonly minEdition?: PaidEdition
  readonly label: () => string
  readonly labelFor: (email: string) => string
  readonly Dialog: ComponentType<{
    member: RosterMemberDTO
    onClose: () => void
  }>
}

/** The places in public pages that accept extension panels, in page order. */
export type AdditionalStepUpCeremony = (
  attempt: StepUpAttempt,
) => Promise<{ ok: boolean; aal?: number }>
export interface StepUpMethodProps {
  readonly disabled: boolean
  readonly run: (ceremony: AdditionalStepUpCeremony) => Promise<void>
}
export interface StepUpMethodExtension {
  readonly id: string
  readonly permission?: string
  /** The lowest edition that holds the method, as for a panel. */
  readonly minEdition?: PaidEdition
  readonly Component: ComponentType<StepUpMethodProps>
}

/**
 * What a session panel is told about the session on screen, and nothing more: the
 * reference to read it by, the folder it works in, the tool and the state. A panel makes
 * its own reads.
 */
export interface SessionPanelSession {
  /** The session's own reference (its run's, else its observed row's). */
  readonly ref: string
  readonly workspaceRef?: string
  /** The tool's driver name ("claude", "codex"). */
  readonly tool?: string
  /** The session's state word key as the engine reports it. */
  readonly state?: string
}

/** The ids of the side pane's own tabs: a registered panel cannot take one. */
export const RESERVED_SESSION_PANEL_IDS = [
  'agents',
  'context',
  'activity',
  'changes',
  'files',
  'preview',
  'terminal',
] as const

/**
 * A panel of the session thread's side pane, after Context, Changes, Files and Preview. The public
 * console carries none; a paid build registers its own (`PANEL_EXTENSIONS.sessionPanels`).
 * `labelKey` is the tab's name as an i18n key (`namespace:path`) and `icon` its glyph. The
 * panel is a COMPONENT, mounted and unmounted as its tab is chosen, so it may use hooks;
 * `permission`, when set, must be held for the tab to show.
 */
export interface SessionPanelExtension {
  readonly id: string
  readonly labelKey: string
  readonly icon: ComponentType<{ className?: string }>
  readonly permission?: string
  readonly Component: ComponentType<{ session: SessionPanelSession }>
}

export interface AuthorizationForms {
  readonly AccessReviewExport?: ComponentType
  readonly GrantForm: ComponentType<{
    catalog?: RBACCatalogDTO
    roles: CustomRoleDTO[]
    workspaces: { slug: string; name: string }[]
    agentGroups: { slug: string; name: string }[]
    department?: { id: string; slug: string; name: string }
    onClose: () => void
  }>
  readonly RoleForm: ComponentType<{
    catalog?: RBACCatalogDTO
    groups: PermGroupDTO[]
    existing?: CustomRoleDTO
    onClose: () => void
  }>
  readonly GroupForm: ComponentType<{
    catalog?: RBACCatalogDTO
    existing?: PermGroupDTO
    onClose: () => void
  }>
  /** The edition's ready-made roles, drawn on the roles page after the custom roles. */
  readonly RolePresets?: ComponentType<{ canAdmin: boolean }>
}
/** The edition's Cedar authoring. Each write takes the tenant captured when it was
 * confirmed and must send it, so one paused offline and resumed after a tenant switch
 * lands in the tenant that asked. */
export interface CedarPolicyAuthoring {
  readonly publish: (
    source: string,
    note: string | undefined,
    tests: readonly PdpPolicyTest[] | undefined,
    request: TenantRequestOptions,
  ) => Promise<PdpPublishResult>
  readonly rollback: (
    revision: number,
    request: TenantRequestOptions,
  ) => Promise<PdpRollbackResult>
}

/** The places in public pages that accept extension panels, in page order. */
export interface DashboardCostPanels {
  readonly permitted: boolean
  readonly loading: boolean
  /** Unread since Now dropped its report button; kept because the edition
   * overlay sets it, and removing it there and here is one change. */
  readonly hasActivity: boolean
  readonly headline: ReactNode
  /** Unread since Estate's home dropped its cost tile and the floor note under it
   * the day's cost is a clause of the summary sentence now. Kept because the
   * edition overlay sets both, and removing them there and here is one change. */
  readonly homeTile: ReactNode
  readonly sections: ReactNode
  /** Unread since, with `homeTile` above.*/
  readonly floor: ReactNode
}

/** The red-team half of the executive dashboard (the Business build's `useDashboardRedteam`).
 * The rows it reads are the red team's and the security module's, which this file does not
 * name: the dashboard that mounts them types them (executive/dashboard-panels.ts). */
export interface DashboardRedteamPanels {
  readonly permitted: boolean
  readonly query: import('@tanstack/react-query').UseQueryResult<
    import('@/lib/api/types').ListResponse<unknown>
  >
  readonly deriveRisk: (
    findings?: import('@/lib/api/types').ListResponse<never>,
  ) => unknown
  readonly description: string
  readonly panel: ReactNode
}

export interface AccessRequestActionProps {
  /** The source type a refusal named (a sourcescope binding's type). */
  readonly sourceType: string
  readonly sourceRef: string
  readonly workspaceRef: string
}

export interface StoredMcp {
  readonly Tab: ComponentType<{ titled?: boolean }>
  readonly Installed: ComponentType<{ scope: readonly unknown[] }>
  readEstate: (options: {
    signal: AbortSignal
    tenant: string | null
  }) => Promise<import('./estate/types').EstateNode[]>
  readSecretUsage: (options: {
    signal: AbortSignal
    tenant: string | null
  }) => Promise<import('./console/secret-references').SecretUsage>
}

export interface PanelExtensions {
  readonly storedMcp?: StoredMcp
  readonly activationConfigurationForm?: ComponentType<{
    addon: import('./console/api').ActivationAddonDTO
    onClose: () => void
    onApplied: (status: import('./console/api').ActivationStatusDTO) => void
  }>
  /** Edition setup steps beside the shared first-hour checklist. */
  readonly onboardingCards?: readonly PanelExtension[]
  readonly effectiveRightsExtra?: ComponentType<{
    subjectId: string
    subjectKind: 'user' | 'token'
  }>
  /** Read-only engine restriction for launch pickers. Absent preserves all choices. */
  readonly usePermissionRestriction?: (
    enabled: boolean,
  ) => import('./agentops/permission-restriction').PermissionRestriction
  readonly consoleAccess?: ConsoleAccessExtension
  readonly identityTabs: readonly IdentityTabExtension[]
  readonly executiveRiskCards: readonly PanelExtension[]
  /** Edition-owned estate selection and organization provisioning. */
  readonly tenantGate?: ComponentType<{ children: ReactNode }>
  /** Optional estate inventory; Community labels use only the caller's grants. */
  readonly useOrganizationInventory?: () => {
    data?: import('@/lib/api/types').ListResponse<
      import('@/lib/api/types').OrgDTO
    >
    error: Error | null
  }
  /** The edition supplies operations export; stored choices remain portable. */
  readonly operationsExportAvailable?: true
  /** Optional action beside the local trace detail. */
  readonly traceExportAction?: ComponentType<{ traceId: string }>
  readonly authorizationForms?: AuthorizationForms
  readonly accessRequestAction?: ComponentType<AccessRequestActionProps>
  readonly cedarPolicyAuthoring?: CedarPolicyAuthoring
  readonly identityLoginCards?: readonly PanelExtension[]
  readonly identityStepUpMethods?: readonly StepUpMethodExtension[]
  /** Status bar: items after the agent stops, each shown only with its permission. */
  readonly statusBarItems?: readonly PanelExtension[]
  /** Session thread: panels in the side pane, after Context, Changes, Files and Preview. */
  readonly sessionPanels?: readonly SessionPanelExtension[]
  /** Governance: edition-provided tabs after agent risk. */
  readonly governanceTabs?: readonly TabExtension[]
  /**
   * Which of the panels `closed` here (their edition is not held) are offered all the same,
   * because what the organization stored there still holds: it stays readable, and can be
   * turned off or removed. The panel itself offers nothing else below its edition. The
   * default console has none.
   */
  readonly useStoredPanels?: (closed: readonly string[]) => readonly string[]
  /** Governance: the ids of tabs offered below their edition, because what the organization
   * stored there still holds and can be turned off. The default console has none. */
  readonly useStoredGovernanceTabs?: () => readonly string[]
  readonly useDashboardRedteam?: () => DashboardRedteamPanels
  /** `models` is the model catalog page the dashboard read (typed by executive/dashboard-panels.ts). */
  readonly useDashboardCost?: (
    params: { since: string },
    models?: import('@/lib/api/types').ListResponse<never>,
  ) => DashboardCostPanels
  /** Capabilities: tabs after Tools. */
  readonly capabilitiesTabs: readonly TabExtension[]
  /** Sandbox: tabs before the runs, the first of them selected (Engineer: the sandboxes). */
  readonly sandboxTabs?: readonly TabExtension[]
  /** Compliance: tabs after the stored-records tabs. */
  readonly complianceView?: ComponentType
  readonly complianceTabs: readonly TabExtension[]
  /** Reporting: cards below the report catalog. */
  readonly reportingCards: readonly PanelExtension[]
  /** Console › License: cards below the license. */
  readonly licenseCards: readonly PanelExtension[]
  /** Console › Scopes: cards below the workspaces. */
  readonly scopesCards: readonly PanelExtension[]
  /** Kill switch: sections below the stops (the guardian rules in a licensed build). */
  readonly killswitchPanels?: readonly PanelExtension[]
  /** Console › People: more ways to add people, beside Onboard user. */
  readonly peopleActions?: readonly PanelExtension[]
  /** Console › People: acts on one person, in their row's menu after End sign-ins. */
  readonly memberActions?: readonly MemberActionExtension[]
  /**
   * Console › Roles › Groups: actions after Map role on a group row the console may change,
   * given that group and every listed group. The default console has none.
   */
  readonly groupParentActions?: ComponentType<{
    group: GroupDTO
    groups: readonly GroupDTO[]
  }>
  /**
   * Console › SSO: a tab that replaces the single-provider SSO tab for a superadmin. It
   * may reuse `SSOOverview` from console/sso-tab and `SSOForm` from console/sso-form.
   */
  readonly ssoTab?: ComponentType
  /** AI tools › sign in a profile: further ways beside the terminal command. */
  readonly profileSignInWays?: readonly ProfileSignInExtension[]
  /**
   * Usage › Timeline past `FLEET_SESSIONS` live sessions: drawn instead of the swimlanes, with
   * their props. The default console keeps the swimlanes at any count.
   */
  readonly estateFleet?: ComponentType<import('./home/swimlane').SwimlaneProps>
  /** Work › an item's overview: what its attached sessions cost, summed (Business, U4b).
   * The default console has none: Engineer shows the item's sessions and their tokens. */
  readonly workItemCost?: ComponentType<{ tenant: string; itemId: string }>
  /** Work › the items table: a column with what each listed item's sessions cost, summed
   * (Business, U4b). The hook answers null where the column is not drawn (below Business,
   * or to a person who may not read spend), and the cells of one page read their costs in
   * one request. The default console has none: Engineer counts the sessions, not money. */
  readonly useWorkItemCostColumn?: () => WorkItemCostColumn | null
}

/** A column of the Work table that an edition adds: its heading, one cell per listed item,
 * and the state of the read under the table (a failed read, once, with its Retry). Each is
 * given every item of the page, so they share one read. */
export interface WorkItemCostColumn {
  readonly header: string
  readonly Cell: ComponentType<{
    tenant: string
    itemId: string
    pageIds: readonly string[]
  }>
  readonly Status: ComponentType<{ tenant: string; pageIds: readonly string[] }>
}

const NOTHING_STORED: readonly string[] = []
const useNothingStored = () => NOTHING_STORED

/** The panels of one place that the signed-in user is offered: those whose permission
 * they hold, at an edition the licence holds (useOpensAtEdition, the rule a page follows),
 * and below it those that still hold something stored (`useStoredPanels`). */
export function useOfferedPanels<
  P extends {
    readonly id: string
    readonly permission?: string
    readonly minEdition?: PaidEdition
    readonly readsBelow?: boolean
  },
>(panels: readonly P[]): readonly P[] {
  const { can } = useAuth()
  const opens = useOpensAtEdition()
  // Resolve at render: a paid build's panels import this module while extensions compose.
  const useStoredPanels = PANEL_EXTENSIONS.useStoredPanels ?? useNothingStored
  const permitted = panels.filter(
    (p) => p.permission === undefined || can(p.permission),
  )
  const stored = useStoredPanels(
    permitted.filter((p) => !opens(p)).map((p) => p.id),
  )
  return permitted.filter((p) => opens(p) || stored.includes(p.id))
}

/** A column a licensed build adds to Models › Available (extensions.ts MODEL_FOR_EXTENSION):
 *  its header and one cell per model. It lives here, beside the panel types, because the
 *  licensed overlay replaces extensions.ts and imports the types it fills from this file.
 *  Every licensed build carries the extension: the Cell decides for itself what to show
 *  when the licence is below the edition the column belongs to. */
export interface ModelForExtension {
  readonly label: () => string
  readonly Cell: ComponentType<{ model: string }>
}
