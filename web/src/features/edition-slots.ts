// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ListResponse } from '@/lib/api/types'
import type { Edition } from '@/components/ui/edition-note'
import type { Spend } from './agent-tools/spend'
import type { ComponentType, ReactNode, RefObject } from 'react'
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'
import type {
  CreateAccountRequest,
  ProviderAccountDTO,
  WorkspaceDTO as SessionWorkspaceDTO,
} from '@/lib/api/sessions/types'
import type { MCPGatewaySnapshot, MCPServer } from './console/mcp-gateway-api'
import type { ProviderRecordDTO } from './providers/types'
import type { EstateNode, EstatePage } from './estate/types'
import type { SubjectPickerError } from './shared/subject-picker'
import type { SessionSecretDTO } from './governance/types'
import type { ConsoleAccessExtension } from './panels'
import type {
  AgentGroupDTO,
  GroupDTO,
  CustomRoleDTO,
  RBACCatalogDTO,
  WorkspaceDTO,
} from './console/api'

/** One row of a list a slot fill offers a Community page to choose from. */
/** Where an account is created: the tenant submitted under, and the guard that runs
 * immediately before the request leaves. */
export type AccountCreateScope = TenantRequestOptions &
  Pick<RequestOptions, 'dispatchGuard'>

export interface SlotChoice {
  readonly id: string
  readonly name: string
}

/**
 * THE EDITION SLOTS OF THE SHELL.
 *
 * A Community page or shell part that hosts a piece owned by a folder `ci/edition-paths.tsv`
 * places above Community cannot import it: the export withholds the folder, and the exported
 * console would not build (edition-seam.census.test.ts). It names the slot here instead, and
 * the folder fills it from its own `edition-slots.ts`. A tree that holds the folder (this
 * development tree, and the licensed build assembled from it) collects the fill below; the
 * Community console collects none, and each host renders nothing in its place.
 *
 * Views have their own seam (`edition-views.tsx`, registry.tsx); build-time panels inside
 * public pages have another (`PANEL_EXTENSIONS`, ./extensions). A slot is for a part that is
 * neither: it has no route of its own and is no panel the licensed overlay supplies.
 */
/** The figure Overview's Today column draws for the cost against the daily budget (V5):
 * the words are the fill's, so the column lays them out and says nothing of its own. */
export interface DailyBudgetFigure {
  /** What the figure is («Cost vs daily budget»); it names the meter. */
  label: string
  /** The reading in words («$1.20 of $5.00»). */
  value: string
  /** Which budget it is, when it is not the whole account's. */
  caption?: string
  /** Percent of the limit used, 0-100; null where the reading has no exact amount. */
  percent: number | null
  /** Near the limit, by the budget's own thresholds. */
  warn: boolean
  /** Past the limit, as the budget proved it. */
  over: boolean
}

/** The figures a licensed catalog offers one row of the available-model list. */
export interface ModelCatalogFigure {
  provider_ref: string
  context_window: number
  capabilities: readonly string[]
  caps_to_confirm?: boolean
  pricing: {
    input_per_mtok_usd: number
    output_per_mtok_usd: number
  } | null
}

export interface ProvisionedGroupDirectory {
  rows: GroupDTO[]
  canRead: boolean
  canChoose: boolean
  isSuccess: boolean
  isLoading: boolean
  isError: boolean
  error: unknown
  refetch: () => void
}

export interface EditionSlots {
  /** The Engineer figure for the guardrails that block inline on this tenant. */
  readonly postureGuardrails?: ComponentType
  /** R30 policy export computes a fresh projection in Business. */
  readonly AgentCoreExport?: ComponentType
  readonly SharedVaults?: ComponentType
  readonly RequestAccess?: ComponentType<{ feature: string }>
  readonly useProvisionedGroups?: (
    enabled: boolean,
    mode: 'stored' | 'picker',
  ) => ProvisionedGroupDirectory
  /** What a group or a department reaches (M6, Business): the licensed reach panel opens it. */
  readonly OrganizationReach?: ComponentType<{
    subjectKind: 'group' | 'department'
    subjectRef: string
  }>
  readonly useSpend?: (
    by: 'account' | 'key',
    usageVisible: boolean,
  ) => {
    money: boolean
    failed: boolean
    own: boolean
    of: (key: string) => Spend | undefined
  }
  readonly BindDialog?: ComponentType<{
    open: boolean
    onOpenChange: (open: boolean) => void
    agentId?: string
  }>
  readonly approveAccessRequest?: (
    id: string,
    request: TenantRequestOptions,
  ) => Promise<unknown>
  /** The directory a binding names its subjects from, for one scope tree of a binding
   * (agent_group, user_group or role; any other tree reads nothing). */
  readonly useBindingDirectory?: (tree: string) => {
    mayChooseAgents: boolean
    mayChooseGroups: boolean
    agentGroups?: AgentGroupDTO[]
    agentGroupsTruncated: boolean
    groups?: GroupDTO[]
    roles?: CustomRoleDTO[]
    loading: boolean
  }
  /** Model catalog figures (P7, Engineer). Community keeps the tool's model choices
   * without reading the licensed catalog or guessing its context, price or tools. */
  readonly modelCatalog?: {
    readonly useFacts: (
      rows: readonly { model: string; launchModel?: string }[],
    ) => {
      of: (row: {
        model: string
        launchModel?: string
      }) => ModelCatalogFigure | undefined
    }
  }
  /** Model access administration is supplied only by a tree that holds Models. */
  readonly useModelOffer?: (failedMessage: string) => {
    pending: boolean
    set: (model: string, offered: boolean, grantId?: string) => void
  }
  /** Ask Olivares: the panel the shell mounts, and the palette's read of whether an
   * administrator turned it on. The read is the models module's, so the hook does not read
   * it while that module is off. */
  readonly ask?: {
    readonly Panel: ComponentType
    readonly useEnabled: (tenant: string | null) => boolean
  }
  /** Single sign-on's live state and SCIM provisioning (I4, I7, Business): the Identity page
   * shows it under an administrator's Single sign-on, and as its own section to everyone
   * else. A console without it names the edition in that section. */
  readonly IdentityFederation?: ComponentType
  /** The organization's identity provider (I4, Business): the single provider tab under an
   * administrator's Single sign-on. A console without it names the edition there. */
  readonly IdentitySSO?: ComponentType
  /** Tool sign-in (R5, Engineer): the MCP authorization findings of the security module and
   * the audience-bound flow they check, as a section of MCP & skills' Servers tab. A console
   * without it has no such section. */
  readonly IdentityMcpAuth?: ComponentType
  /** Group roles (I9, Business): the provisioned groups, their hierarchy and the role each
   * maps to, under Roles. A console without it names the edition there. */
  readonly GroupHierarchy?: ComponentType<{ canAdmin: boolean }>
  /** Inheritance filters (T9, Business: `scoped-grants`): on a workspace, agent group or
   * folder, rights from above stop reaching one resource class. Under Roles, in the build that
   * carries it, the section lists and removes what is stored and creates under a Business
   * licence; a console without it shows nothing there. */
  readonly InheritanceFilters?: ComponentType<{
    catalog?: RBACCatalogDTO
    workspaces: { slug: string; name: string }[]
    agentGroups: { slug: string; name: string }[]
    canAdmin: boolean
  }>
  /** Model groups and model access (P7, Engineer, reads below): the section of Roles that
   * lists, creates, changes and removes them in the build that carries the models module. A
   * console without it has no such section. */
  readonly ModelGovernanceSection?: ComponentType
  /** Stored agent groups and their workspace inventory (I9, Business). */
  readonly storedAgentGroups?: {
    readonly Section: ComponentType<{ workspaces: WorkspaceDTO[] }>
    readonly DashboardList: ComponentType<{
      workspaceId: string
      tenant: string | null
    }>
    readonly DashboardCount: ComponentType<{ count?: number; capped?: boolean }>
    readonly list: (opts?: {
      workspace_id?: string
      limit?: number
    }) => Promise<ListResponse<AgentGroupDTO>>
  }
  /** Source bindings and workspace connectors (P6, Engineer, reads below): the Bindings and
   * Workspace Connectors tabs of the administration, which list, resolve and remove what is
   * stored in the build carrying the module and open the forms that write it. A console
   * without them names the edition there. */
  readonly SourceScopeTabs?: {
    readonly Bindings: ComponentType
    readonly WorkspaceConnectors: ComponentType
  }
  /** A department reviewer's decision of the sourcescope posture queue (P6, Engineer): whether
   * this person holds it, and in which department. A console without the module's folder
   * holds none. */
  readonly usePostureReview?: () => ReturnType<
    ConsoleAccessExtension['useOperation']
  >
  /** The resource tree of the sourcescope module (P6, Engineer), one node to choose: the
   * anchor of an inheritance filter under Roles. A console without it offers no tree. */
  readonly ResourceTreePicker?: ComponentType<{
    value: string
    onChange: (id: string) => void
    workspaceId?: string
  }>
  /** A new workspace starts from a session template (P6, Engineer): the picker the create
   * form shows, and the binding it makes once the workspace exists. A console without it
   * creates the workspace alone. */
  readonly workspaceTemplate?: {
    readonly Picker: ComponentType<{
      value: WorkspaceTemplateChoice
      onChange: (choice: WorkspaceTemplateChoice) => void
    }>
    readonly assign: (
      workspace: WorkspaceDTO,
      choice: WorkspaceTemplateChoice,
      request: TenantRequestOptions,
    ) => Promise<void>
  }
  /** Connectors (P6): the control on a source's row that compares it with what it binds. */
  readonly SourceCompare?: ComponentType<{
    source: { name: string; kind?: string }
    allowed: boolean
  }>
  /** Composer dictation: microphone button, recognition options, and draft joiner.
   * `minEdition` lets composer dictation ship from Community upward while realtime voice
   * stays Engineer. */
  readonly dictation?: {
    readonly minEdition?: Edition
    readonly DictateButton: ComponentType<{
      disabled?: boolean
      /** The field the words go to; it takes the focus back when dictation ends. */
      field?: RefObject<HTMLTextAreaElement | null>
      onText: (text: string) => void
    }>
    readonly joinDictation: (draft: string, text: string) => string
    /** Voice › Dictation / Settings › Dictation: the person's dictation choices and mic test. */
    readonly DictationSettings: ComponentType<{ heading?: boolean }>
  }
  /** Read aloud (Voice): the speaker control beside Copy on an assistant reply, which
   * speaks the reply's words through an on-device voice. `markdown` is the reply as the
   * tool wrote it, read at the press. */
  readonly ReadAloud?: ComponentType<{ markdown: () => string }>
  readonly StoredSecretGrants?: ComponentType
  readonly SecretGroupGrant?: ComponentType<SecretGrantFormProps>
  /** Secrets that agents use (X4, Engineer): the controls that register a stored secret
   * and grant it (to a person in Engineer; to a group or a department too in Business),
   * under the licensed section that lists stored grants and removes them.
   * Each control reports its end to the section. */
  readonly secretGrants?: {
    readonly Grant: ComponentType<SecretGrantFormProps>
    readonly Register: ComponentType<
      SecretGrantControlProps & { name: string; initialEnv: string }
    >
  }
  /** Shared providers (P5, Engineer): making an account nobody owns for one tool. AI tools'
   * Add profile, which makes the person's own profile in every edition (P2), also offers a
   * shared one where this is filled. */
  readonly sharedProfileCreate?: (
    body: CreateAccountRequest,
    scope: AccountCreateScope,
  ) => Promise<ProviderAccountDTO>
  /** Organization keys (P5, Engineer; assigned in Business, P11/P12): the add-key dialog's
   * choice of a key nobody owns, added for the organization, offered to an administrator of
   * keys. Without it every key a person adds is their own (P1). */
  readonly ProviderOrganizationChoice?: ComponentType<{
    checked: boolean
    onCheckedChange: (checked: boolean) => void
  }>
  /** Organization keys (P5, Engineer): the row action that shares an organization key with
   * everyone on the server, or stops sharing it; null for a row it does not apply to (a
   * person's own key, a key that is not active, a caller who does not administer keys). */
  readonly useProviderShareAction?: () => (
    record: ProviderRecordDTO,
  ) => { key: string; label: string; run: () => void } | null
  /** Shared providers (P5, Engineer): the Create account verb of the provider accounts page,
   * with its dialog. Adopting a profile stays on the page in every edition. */
  readonly ProviderAccountCreate?: ComponentType<{
    onCreated: (account: ProviderAccountDTO) => void
  }>
  /** MCP servers (R14, Engineer): the controls that add, configure, test, switch and share a
   * server, and the sessions' own tools switch. Their state is shared with the tab's list, so
   * the fill is a component that gives its children what the tab places, and loads lazily: a
   * console without it lists the servers, says what each reaches and removes one, and names
   * the edition. */
  readonly mcpGateway?: {
    readonly Controls: ComponentType<{
      input: McpManageInput
      children: (manage: McpManage) => ReactNode
    }>
  }
  /** Provider key references (P7, Engineer, reads below): the control that registers one,
   * beside the list Providers shows in every edition. It owns its button and dialog. */
  readonly KeyReferenceRegister?: ComponentType
  /** Knowledge (R11, Engineer): the knowledge bases a document source of Connectors can
   * sync into, by id and name. The read is the knowledge module's, so the hook does not
   * read it while that module is off or with no tenant. */
  readonly knowledgeBases?: {
    readonly useList: (tenant: string | null) => readonly SlotChoice[]
  }
  /** Session templates (Engineer): the templates a new department's workspace can
   * start from, by id and name, archived ones left out. */
  readonly workspaceTemplates?: {
    readonly useList: (tenant: string | null) => readonly SlotChoice[]
    readonly useDirectory: (tenant: string | null) =>
      | {
          items: SlotChoice[]
          isLoading: boolean
          error: unknown
          hasMore?: boolean
        }
      | undefined
    readonly useLaunch: (input: TemplateLaunchInput) => TemplateLaunchControls
    readonly useStoredName: (id?: string) => {
      data?: { builtin: boolean; name: string }
      isPending: boolean
    }
  }
  /** Operations (V8): the usage of the runs each person may read, which is Models > Usage
   * (P7, Engineer). The page asks it for one range, in days: the last 24 hours, 7 or 30. */
  readonly OperationsUsage?: ComponentType<{ period: 1 | 7 | 30 }>
  /** Operations (V2): the recent health events beside the components of Status, which
   * are the health module's (Engineer). */
  readonly OperationsEvents?: ComponentType
  /** Settings' sign-in methods, including the saved organizational policy in Business. */
  readonly SignInPolicyMethods?: ComponentType<{ children: ReactNode }>
  /** Settings (A9, Reports): the system administrator's switch for signing evidence
   * bundles. Settings offers its section only where the slot is filled. */
  readonly ReportSigning?: ComponentType<{ heading?: boolean }>
  /** Settings: the look of the console for everyone (V16, Engineer; the organization's own
   * brand, V17, Business). `names` are the names of its settings, as i18n keys, by which a
   * search of Settings finds the section. Settings offers it only where the slot is filled. */
  readonly consoleAppearance?: {
    readonly Settings: ComponentType
    readonly names: readonly string[]
  }
  /** First hour: the preview, in the new-session form, of the skills the
   * session will get from its profile and folder, which is the skills catalog's
   * (Engineer). */
  readonly SessionSkillsPreview?: ComponentType<{
    profileRef?: string
    folderRef?: string
  }>
  /** Overview (V5, Business): today's cost against the daily budget. Budgets and their
   * status are FinOps's (Business); the hook reads them only on the licensed build, where the
   * person may and the module runs. It answers null where there is no figure to tell. */
  readonly dailyBudget?: {
    readonly useFigure: () => DailyBudgetFigure | null
  }
  /** The local tool's managed files (R7, Engineer). */
  readonly PermissionsManagedFiles?: ComponentType
  /** Fleet publication and workstation distribution are Business (R24). The surface
   *  is a managed file of the tool (claude-policy/schema PolicySurface, written out here because
   *  this Community file cannot import the Engineer folder; a slot fill typed with a different
   *  set does not compile). */
  readonly ManagedPolicyFleet?: {
    readonly Publish: ComponentType<{
      surface: 'managed-settings' | 'hooks' | 'managed-mcp' | 'sandbox'
      content: string
      invalid: boolean
    }>
    readonly Distribution: ComponentType<{
      surface: 'managed-settings' | 'hooks' | 'managed-mcp' | 'sandbox'
    }>
  }
  /** Custom Cedar and external OPA authoring (R20 and R21, Business). */
  readonly PermissionsCustomPolicies?: ComponentType<{
    active: boolean
    authorableEngine?: boolean
  }>
  /** AI tools (P4, S1): the skills a new session in a workspace would receive, which the
   * installed-here part lists beside the tools. It is Skills (R8, Engineer): the engine's
   * own resolution of workspace and profile together, read for one workspace. */
  readonly SkillsSelection?: {
    /** The query key of one read, so the host's cache and the fill's agree. */
    readonly key: (
      tenant: string | null,
      workspaceId: string,
      profileRef?: string,
    ) => readonly unknown[]
    readonly read: (
      workspaceId: string,
      signal: AbortSignal,
      profileRef?: string,
    ) => Promise<{
      members?: readonly {
        pack_id: string
        pack_revision_id: string
        name: string
      }[]
    }>
  }
  /** Estate (T7): the work items among the estate's families (K2, Engineer): their page, the
   * work part of the inspector (dependency lines, adding and removing a dependency) and its
   * confirming dialog. A console without it lists no work family and the inspector has no
   * work part. */
  readonly EstateWork?: {
    readonly read: (
      query: { limit: number; cursor?: string },
      scope: TenantRequestOptions & { signal: AbortSignal },
    ) => Promise<Omit<EstatePage, 'readAt'>>
    /** A hook: the inspector holds its state for the node it opened. */
    readonly useDetail: (props: {
      tenant: string | null
      lifetime: number
      node: EstateNode
      nodes: EstateNode[]
      canWriteWork: boolean
      isCurrent: () => boolean
      onRefresh: () => void
    }) => {
      dependencies: ReactNode
      panel: ReactNode
      dialog: ReactNode
    }
  }
  /** MCP servers (R14, Engineer): who a managed server reaches, as a line on its row and the
   * choice that changes it. Without it the gateway tab says only what is stored (everyone,
   * or no one yet); the names of chosen targets and the choice belong to the folder. */
  readonly mcpReach?: ComponentType<{
    row: MCPServer
    snapshot: MCPGatewaySnapshot
    queryKey: readonly unknown[]
    disabled: boolean
  }>
  readonly ReachPanel?: ComponentType<{
    subjectKind: 'user' | 'group' | 'department'
    subjectRef: string
  }>
  /** The Business portal labels a folder with the group or department that grants it. */
  readonly FolderThrough?: ComponentType<{
    folder: SessionWorkspaceDTO
    id: string
  }>
  /** Governed connections to databases, machines over SSH, HTTP services and ports (X8,
   * Olivares AI Business): the management controls of Administration > Connections. A console
   * without it, or below Business, names Olivares AI Business in one line. */
  readonly Connections?: ComponentType
  /** The Business families of the Edition and license page: each family turned on
   * or off, the add-ons and their presets. The page (V7) is in every edition. */
  readonly LicenseActivation?: ComponentType
  readonly ProviderScopeBadge?: ComponentType<{
    record: ProviderRecordDTO
  }>
  /** Files (Engineer): granting the folder shown to a person, to read or to
   * work. Files draws nothing where the slot is not filled. */
  readonly FolderGrant?: ComponentType<{ folder: FolderChoice }>
  /** People › Roles (T8, Engineer): the grant form below Olivares AI Business, which grants
   * a folder to a person; from Business up the edition's whole grant form is drawn instead.
   * `folders` are the folders the roles page read. */
  readonly FolderGrantForm?: ComponentType<{
    folders: readonly FolderChoice[]
    /** The page's read of the folders failed: the form says so, with Retry, never an empty
     * picker. */
    foldersFailed?: FoldersFailed
    onClose: () => void
  }>
  /** People › Roles (P5, Engineer): who has the helpdesk, below Olivares AI Business, whose
   * ready-made and custom roles are drawn instead. */
  readonly HelpdeskSection?: ComponentType<{ canAdmin: boolean }>
}

/** A failed read of the folders, as a form that offers them shows it. */
export interface FoldersFailed {
  readonly error: unknown
  readonly retry: () => void
}

/** A folder a grant can name: its resource id (the grant's scope_ref) and its name. */
export interface FolderChoice {
  readonly ref: string
  readonly name: string
}

/** Who a secret that agents use is granted to: a department is a group placed in one. */
export type SecretHolderKind = 'user' | 'group' | 'department'

/** One person, group or department a secret can be granted to: a person is labelled and
 * found by name and address, as the folders' grant finds one. */
export interface SecretHolderChoice {
  id: string
  label: string
  /** Optional secondary detail (for example the department a directory group belongs to). */
  detail?: string
  /** Further terms the picker's filter matches (a person's address and name). */
  keywords?: string[]
}

export interface SecretGrantFormProps extends SecretGrantControlProps {
  secret: SessionSecretDTO
  choices: Record<SecretHolderKind, SecretHolderChoice[]>
  /** Which subject kinds the caller is allowed to choose from. */
  kinds?: readonly SecretHolderKind[]
  /** True while one or more subject sources are still fetching. */
  loading?: boolean
  /** Failed subject source reads, surfaced with Retry inside the picker. */
  errors?: readonly SubjectPickerError[]
}

/** What the MCP servers' tab gives its management controls. */
export interface McpManageInput {
  snapshot: MCPGatewaySnapshot
  /** The tab's own key: a change of tenant or credential retires what is under it. */
  queryKey: readonly unknown[]
  tenant: string
  /** The operator's file owns the settings, or the license does not cover them. */
  locked: boolean
  /** A removal is in flight. */
  busy: boolean
  /** The level of the sections' headings: one under the surface's own. */
  heading: 'h2' | 'h3'
  /** What a failed write says above the list; the empty string clears it. */
  setError: (message: string) => void
  /** Reads the gateway again, as a stale version asks. */
  refresh: () => void
}

/** What the controls give the tab, each to be placed where the control belongs. */
export interface McpManage {
  /** The header's controls: credentials and add. */
  header: ReactNode
  /** The sessions' own tools switch. */
  session: ReactNode
  /** The curated servers not added yet. */
  starters: ReactNode
  /** What opens over the page: the forms and dialogs. */
  dialogs: ReactNode
  /** A write of these controls is in flight. */
  busy: boolean
  /** One server's: the line about enabling it and its actions. Who it reaches, and choosing
   * it, is the `mcpReach` slot's. */
  row: (server: MCPServer) => {
    hint: ReactNode
    actions: ReactNode
  }
}

/** The template a new workspace starts from; an empty `templateId` is none. */
export interface TemplateLaunchInput {
  open: boolean
  tenant: string | null
  selected: string | undefined
  onChange: (id?: string) => void
  transport: string
  permissionMode: string
  effort: string
  model: string
  workspaceRef?: string
}

export interface TemplateLaunchControls {
  fields: ReactNode
  ready: boolean
  refused: boolean
  transport?: string
  permissionMode?: string
  builtinAllowlist: boolean
  builtinEdits: boolean
}

export interface WorkspaceTemplateChoice {
  templateId: string
  mandatory: boolean
}

/** What the session secrets' section gives each of its grant controls. */
export interface SecretGrantControlProps {
  disabled: boolean
  settled: { onSuccess: () => void; onError: (error: unknown) => void }
}

const FILLS = import.meta.glob<EditionSlots>('./*/edition-slots.ts', {
  eager: true,
  import: 'SLOTS',
})

/** What the folders this tree holds put in the slots. */
export const EDITION_SLOTS: EditionSlots = Object.assign(
  {},
  ...Object.values(FILLS),
)
