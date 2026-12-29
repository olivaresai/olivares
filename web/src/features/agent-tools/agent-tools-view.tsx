// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  useIsFetching,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { ChevronDown, Plus } from 'lucide-react'
import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Card, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  ACP_REGISTRY_SESSION_TOOLS,
  firstHourKeys,
  isAccountSignInStatusKey,
  launchRank,
} from '@/features/first-hour/api'
import { useTenantStore } from '@/stores/tenant'
import { useReadyTools } from '@/features/first-hour/first-hour'
import { useToolsReadiness } from '@/features/first-hour/setup-progress'
import {
  ModelServers,
  notInstalled,
  PROGRAMS,
  useModelServers,
} from './model-servers'
import { OllamaService } from './ollama-service'
import '@/features/first-hour/i18n'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { PageHeader } from '@/components/ui/page-header'
import { StateBlock } from '@/components/ui/state-block'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useProviderBoundary } from '@/features/providers/auth-boundary'
import { agentOpsKeys, engineToolsQuery } from '@/lib/api/sessions/api'
import { ApiError } from '@/lib/api/errors'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import {
  InstallToolContext,
  type InstallToolAction,
} from '@/features/agentops/install-tool'
import {
  agentToolsApi,
  agentToolsKeys,
  type InstallRequest,
  type ProviderSnapshot,
  type ToolJob,
  type ToolPlan,
} from './api'
import { YourAccounts } from '@/features/home/your-accounts'
import { MyVendorKeys } from '@/features/providers/my-vendor-keys'
import { AccountsAndKeys } from './accounts-and-keys'
import { defaultVersion, InstallDetails } from './install-details'
import { InstalledHere } from './installed-here'
import { ProfileRowView, useAccountRow, useDefaultRow } from './profile-row'
import { ProfileSheet } from './profile-sheet'
import { ProfileSignInDialog } from './profile-sign-in'
import { ToolBox } from './tool-box'
import { JobVersions, ToolUpdateDialog } from './tool-update'
import { toolUpdatesApi } from './tool-updates-api'
import { useProfileEnabled } from './use-profile-enabled'
import { needsDefaultRow, useProfileList } from './use-profiles'
import {
  engineTool,
  type EngineTool,
  toolName as nameOf,
  toolOffered,
} from '@/lib/api/sessions/engine-tools'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { toolFacts } from './inventory'
import './i18n'

// The dialog loads once someone asks for it, so its form stays out of the page's first load.
const AddProfile = lazy(() =>
  import('./add-profile-dialog').then((module) => ({
    default: module.AddProfileDialog,
  })),
)

/** A person adds a profile of their own to a tool in every edition. */
const ADD_PROFILE = 'sessions:own-account:write'
/** The readiness code of a tool this server has not installed. */
const TOOL_NOT_INSTALLED = 'tool_not_installed'

/** A service the engine runs for sessions, not a tool with logins: it has no profiles. */
const SERVICE_DRIVERS: readonly string[] = ['ollama']
/** Whether sessions run on the tool, as the engine's own table says: only then does it have
 * profiles, a sign-in and folder pins. A tool installed before its sessions exist (an ACP
 * Registry agent such as Antigravity) has none, and nothing about them is asked for it. */
const hasSessions = (driver: string) =>
  engineTool(driver)?.session ?? !SERVICE_DRIVERS.includes(driver)
const message = (err: unknown) =>
  err instanceof Error ? err.message : undefined

export function AgentToolsView() {
  const boundary = useProviderBoundary()
  return <Tools key={boundary.key} epoch={boundary.epoch} />
}

function Tools({ epoch }: { epoch: number }) {
  const { t } = useTranslation('agentTools')
  const { isSuperadmin, activeTenant, can } = useAuth()
  const qc = useQueryClient()
  // The page's verb: a new profile for one of the installed tools.
  const [addingTo, setAddingTo] = useState<string | null>(null)
  const tenant = useTenantStore((s) => s.activeTenant)
  const scope = [...agentToolsKeys.all, epoch]
  const inventory = useQuery({
    queryKey: agentToolsKeys.inventory(tenant, epoch),
    queryFn: ({ signal }) => agentToolsApi.inventory(signal),
    enabled: isSuperadmin,
  })
  // Whether the release a new session of each tool runs is one this release supports: the
  // engine's tool table, the shell's own read, asked again when an install ends.
  const engineTools = useQuery(engineToolsQuery(activeTenant))
  const toolsComing = useEngineToolsComing()
  const pins = useQuery({
    queryKey: [...scope, 'pins', tenant],
    queryFn: ({ signal }) => agentToolsApi.pins(tenant!, signal),
    enabled: isSuperadmin && !!tenant,
  })
  // Native provider probes share the host CPU with status and readiness. Let
  // the essential reads finish before starting these optional details.
  const readyTools = useReadyTools(isSuperadmin && inventory.isSuccess)
  const servers = useModelServers(isSuperadmin && !inventory.isPending)
  const profiles = useProfileList(isSuperadmin)
  const memberTools = useToolsReadiness(!isSuperadmin && can(ADD_PROFILE))
  const criticalQueries = { queryKey: firstHourKeys.all(tenant) }
  const profileQueries = {
    queryKey: agentOpsKeys.boundaryScope(activeTenant, epoch),
    predicate: (query: { queryKey: readonly unknown[] }) =>
      isAccountSignInStatusKey(query.queryKey),
  }
  const criticalReads = useIsFetching(criticalQueries)
  const profileReads = useIsFetching(profileQueries)
  // A completed list can mount a new native query on the next render. Keep
  // those profiles pending until their shared status query has answered.
  const nativeProfilesReady =
    !activeTenant ||
    (profiles.data?.accounts ?? [])
      .filter(
        (account) =>
          account.auth_source !== 'managed_injection' &&
          // A person's own login is read on its own routes, or not at all: never here.
          !account.owner_id &&
          hasSessions(account.driver) &&
          inventory.data?.inventory.installed.some(
            (row) => row.driver === account.driver && row.state === 'installed',
          ),
      )
      .every((account) => {
        const status = qc.getQueryState([
          ...agentOpsKeys.boundaryScope(activeTenant, epoch),
          'account-sign-in',
          account.account_ref,
        ])?.status
        return status === 'success' || status === 'error'
      })
  const providers = useQuery({
    queryKey: [...scope, 'providers', tenant],
    queryFn: ({ signal }) => agentToolsApi.providers(tenant, signal, true),
    enabled: (query) =>
      isSuperadmin &&
      // Once answered, stay enabled: the snapshots can add tool rows with new
      // status reads, and those must not trigger another provider fetch.
      (query.state.status !== 'pending' ||
        inventory.isError ||
        (inventory.isSuccess &&
          !readyTools.isLoading &&
          !profiles.isLoading &&
          criticalReads === 0 &&
          profileReads === 0 &&
          nativeProfilesReady)),
    refetchInterval: (query) => (query.state.data?.refreshing ? 1000 : false),
  })
  const [approval, setApproval] = useState<{
    plan: ToolPlan
    request: InstallRequest
  } | null>(null)
  const [fromURL, setFromURL] = useState('')
  const [fromVersion, setFromVersion] = useState('')
  const [startedJobID, setJobID] = useState<string | null>(null)
  const preview = useMutation({
    mutationFn: ({
      driver,
      version,
      from,
    }: {
      driver: string
      version: string
      from?: string
    }) =>
      from
        ? agentToolsApi.plan(driver, version, undefined, undefined, from)
        : agentToolsApi.plan(driver, version),
    onSuccess: (plan) =>
      setApproval({
        plan,
        request: { plan_digest: plan.digest, request_id: crypto.randomUUID() },
      }),
  })
  // Who installed the tool decides how it is updated, and is asked when a person presses
  // Update: this server's own install is reviewed as any other, and a tool npm, Homebrew or
  // its vendor put there is updated by that installer (ToolUpdateDialog).
  const [updating, setUpdating] = useState<Awaited<
    ReturnType<typeof toolUpdatesApi.owner>
  > | null>(null)
  const lookUp = useMutation({
    mutationFn: ({ driver }: { driver: string; version: string }) =>
      toolUpdatesApi.owner(driver),
    onSuccess: (update, { driver, version }) => {
      if (update.update_with !== 'install') return setUpdating(update)
      setUpdating(null)
      review(driver, version)
    },
  })
  const install = usePrivilegedMutation<InstallRequest, ToolJob>({
    mutationFn: (body, authority) => agentToolsApi.install(body, authority),
    stepUpAction: 'agentTools',
    successMessage: t('started'),
    onDone: (job) => {
      setJobID(job.id)
      setApproval(null)
    },
  })
  // The job this page started, else the latest one the engine reports: derived, not
  // copied into state by an effect (react-hooks/set-state-in-effect).
  const jobID = startedJobID ?? inventory.data?.jobs?.[0]?.id ?? null
  const jobKey = (id: string | null) => ['agent-tools', epoch, 'job', id]
  const job = useQuery({
    queryKey: jobKey(jobID),
    queryFn: ({ signal }) => agentToolsApi.job(jobID!, signal),
    enabled: isSuperadmin && !!jobID,
    refetchInterval: (query) =>
      query.state.data?.state === 'running' ? 1000 : false,
  })
  useEffect(() => {
    if (job.data && job.data.state !== 'running') {
      void qc.invalidateQueries({
        queryKey: agentToolsKeys.inventory(tenant, epoch),
      })
      // The profile rows read the tool's own status and what it runs on: a finished
      // install changes both (acceptance: "Not installed" stayed next to "Installed" until a
      // reload).
      void qc.invalidateQueries({ queryKey: firstHourKeys.all(tenant) })
      void qc.invalidateQueries({ queryKey: [...scope, 'providers', tenant] })
      void qc.invalidateQueries({ queryKey: [...scope, 'pins', tenant] })
      void qc.invalidateQueries({
        queryKey: agentOpsKeys.accounts(activeTenant, epoch),
      })
      void qc.invalidateQueries({
        queryKey: agentOpsKeys.boundaryScope(activeTenant, epoch),
        predicate: (query) => isAccountSignInStatusKey(query.queryKey),
      })
      void qc.invalidateQueries({
        queryKey: engineToolsQuery(activeTenant).queryKey,
      })
    }
  }, [job.data?.id, job.data?.state, qc, epoch, tenant, activeTenant])
  useEffect(
    () => () => {
      void qc.cancelQueries({ queryKey: scope })
      qc.removeQueries({ queryKey: scope })
    },
    [epoch, qc],
  )
  const busy = install.isPending || job.data?.state === 'running'
  const installReason = install.isPending
    ? t('starting')
    : t(job.data?.kind === 'update' ? 'update.state.running' : 'state.running')
  // Without the inventory nothing can be reviewed or installed: said, not hidden.
  const inventoryAvailable = !!inventory.data && !inventory.isError
  const reviewDisabledReason = inventory.isPending
    ? t('installed.reading')
    : !inventoryAvailable
      ? t('providers.state.error')
      : inventory.data?.read_only
        ? t('readOnly')
        : busy
          ? installReason
          : preview.isPending
            ? t('planning')
            : lookUp.isPending
              ? t('update.checking')
              : undefined
  const sourceDisabledReason =
    reviewDisabledReason ?? (!tenant ? t('from.tenant') : undefined)
  const review = (driver: string, version: string) => {
    setApproval(null)
    install.reset()
    preview.mutate({ driver, version })
  }
  const update = (driver: string, version: string) => {
    setApproval(null)
    install.reset()
    preview.reset()
    lookUp.mutate({ driver, version })
  }
  // An account row that says its tool is not installed (Your accounts, the accounts list)
  // offers the same review the Install menu starts, to the deployment administrator alone
  // (the install side is theirs). An installed tool's own box has its install menu.
  const installTool: InstallToolAction | null =
    isSuperadmin && inventoryAvailable
      ? {
          review: (driver) => review(driver, defaultVersion(driver)),
          disabledReason: reviewDisabledReason,
        }
      : null
  // The review opens above the rows that may have asked for it (Your accounts is at the
  // page's end): it is brought into view once, when it appears.
  const showApproval = useCallback((section: HTMLElement | null) => {
    section?.scrollIntoView?.({ block: 'nearest' })
  }, [])
  const snaps = providers.data?.providers ?? []
  const facts = toolFacts(inventory.data, snaps)
  // A cold background read omits unchecked tools: absence is not an answer yet. Nor is a
  // tool offered before the engine's tool table says that this release still offers it.
  const pinnedDrivers = new Set(pins.data?.pins.map((p) => p.driver))
  const missing = facts.filter(
    (f) =>
      !f.installed &&
      !toolsComing &&
      toolOffered(f.driver) &&
      !pinnedDrivers.has(f.driver) &&
      (f.snapshots.length > 0 ||
        (providers.isSuccess && !providers.data.refreshing)),
  )
  // A model server that is not installed is named with the tools, not a card of its own.
  const absentServers = (servers.data?.servers ?? []).filter(notInstalled)
  const absentPrograms = absentServers.map((s) => PROGRAMS[s.kind] ?? s.kind)
  // The tools a profile can be added to: installed, not a service, and only for whoever
  // may add one of their own (each tool's own "+ Add profile" row asks the same), to a tool
  // sessions run on. The inventory is the deployment administrator's read; anyone else adds to
  // the tools the engine says they may start (the readiness answer), unless one is not installed.
  const profileTools = !can(ADD_PROFILE)
    ? []
    : isSuperadmin
      ? facts
          .filter((f) => f.installed && hasSessions(f.driver))
          .map((f) => f.driver)
      : (memberTools.data?.tools ?? [])
          .filter(
            (tool) =>
              tool.code !== TOOL_NOT_INSTALLED && hasSessions(tool.driver),
          )
          .map((tool) => tool.driver)
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <PageHeader
        title={t('title')}
        titleHidden
        description={t(isSuperadmin ? 'description' : 'descriptionMember')}
        actions={
          isSuperadmin ? (
            <Button
              variant="outline"
              onClick={() => {
                void inventory.refetch()
                void providers.refetch()
                // The profile rows read each login from the tool itself.
                void qc.invalidateQueries({
                  queryKey: firstHourKeys.all(tenant),
                })
                void qc.invalidateQueries({
                  queryKey: agentOpsKeys.accounts(activeTenant, epoch),
                })
                void qc.invalidateQueries({
                  queryKey: agentOpsKeys.boundaryScope(activeTenant, epoch),
                  predicate: (query) =>
                    isAccountSignInStatusKey(query.queryKey),
                })
              }}
              disabled={inventory.isFetching}
            >
              {t('refresh')}
            </Button>
          ) : undefined
        }
        primaryAction={
          profileTools.length === 1 ? (
            <Button
              variant="primary"
              onClick={() => setAddingTo(profileTools[0]!)}
            >
              <Plus aria-hidden />
              {t('profiles.add')}
            </Button>
          ) : profileTools.length > 1 ? (
            // Several tools: the verb asks which one first.
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="primary">
                  <Plus aria-hidden />
                  {t('profiles.add')}
                  <ChevronDown aria-hidden />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {profileTools.map((driver) => (
                  <DropdownMenuItem
                    key={driver}
                    onSelect={() => setAddingTo(driver)}
                  >
                    {nameOf(driver)}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          ) : undefined
        }
      />
      {/* THE INSTALL SIDE is the deployment administrator's: the inventory, versions and
          login probes are deployment-wide reads. Everyone else signs in through the
          accounts below (the keys are Providers). */}
      {isSuperadmin ? (
        <>
          {/* ONE LIST PER INSTALLED TOOL, ONE ROW PER PROFILE. A profile is a way a tool signs
          in (its own account, or an API key); the install, its version form, Detect and
          its log are behind the tool's menu. A tool that is not installed is one line. */}
          {inventory.isPending ? (
            <div data-testid="agent-tools-loading" className="min-h-[22rem]">
              <StateBlock state="loading" rows={5} />
            </div>
          ) : (
            <>
              {inventory.isError && (
                <QueryErrorState
                  error={inventory.error}
                  subject={t('title')}
                  description={message(inventory.error)}
                  retry={() => void inventory.refetch()}
                />
              )}
              {inventory.data?.read_only && (
                <p role="status" className="text-caption text-text-2">
                  {t('readOnly')}
                </p>
              )}
              {providers.isError && (
                <QueryErrorState
                  error={providers.error}
                  subject={t('title')}
                  description={message(providers.error)}
                  retry={() => void providers.refetch()}
                />
              )}
              <ProfilesNotice profiles={profiles} />
              {/* Installing and signing in the tools is every edition's: the page says nothing
                  of a license. Making an account nobody owns (shared providers, Engineer) is
                  named inside the Accounts part, where its control would be. */}
              {pins.isError && (
                <QueryErrorState
                  error={pins.error}
                  subject={t('versions.title')}
                  retry={() => void pins.refetch()}
                />
              )}
              {/* One list in the launch order; an ACP Registry tool says so on its own row. */}
              {facts
                .filter((f) => f.installed || pinnedDrivers.has(f.driver))
                .sort((a, b) => launchRank(a.driver) - launchRank(b.driver))
                .map((f) => (
                  <InstalledTool
                    key={f.driver}
                    epoch={epoch}
                    driver={f.driver}
                    accounts={[
                      ...(profiles.data?.accounts ?? []),
                      ...(profiles.data?.disabled ?? []),
                    ].filter((a) => a.driver === f.driver)}
                    taken={profiles.data?.taken}
                    named={profiles.data?.named ?? false}
                    version={f.version}
                    updateTo={f.updateTo}
                    newestKnown={f.newestKnown}
                    installs={f.installs}
                    snapshots={f.snapshots}
                    verification={
                      inventory.data?.verification_levels?.[f.driver]
                    }
                    disabledReason={reviewDisabledReason}
                    onReview={review}
                    onUpdate={update}
                    job={job.data?.driver === f.driver ? job.data : undefined}
                    engineTool={engineTools.data?.find(
                      (tool) => tool.key === f.driver,
                    )}
                  />
                ))}
              <ModelServers />
              {missing.length + absentServers.length > 0 && (
                <div
                  data-testid="not-installed"
                  className="flex flex-wrap items-center justify-between gap-3 px-1"
                >
                  <div className="flex min-w-0 flex-col">
                    <p className="text-caption text-text-2">
                      {t('missing', {
                        tools: [
                          ...missing.map((f) => nameOf(f.driver)),
                          ...absentServers.map((server) => server.name),
                        ].join(' · '),
                      })}
                    </p>
                    {/* The engine finds a model server on its PATH: the line says
                        which program, as its card used to. */}
                    {absentServers.length > 0 ? (
                      <p className="text-caption text-text-2">
                        {t('modelServers.lookedFor', {
                          program: absentPrograms.join(', '),
                        })}
                      </p>
                    ) : null}
                  </div>
                  {/* A tool to install, or no menu: a model server is not installed from here. */}
                  {inventoryAvailable && missing.length > 0 ? (
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="secondary" size="sm">
                          {t('installMenu')}
                          <ChevronDown aria-hidden />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        {missing
                          .filter(
                            (f) => !ACP_REGISTRY_SESSION_TOOLS.has(f.driver),
                          )
                          .map((f) => (
                            <DropdownMenuItem
                              key={f.driver}
                              disabled={!!reviewDisabledReason}
                              title={reviewDisabledReason}
                              onSelect={() =>
                                review(f.driver, defaultVersion(f.driver))
                              }
                            >
                              {t('installTool', { name: nameOf(f.driver) })}
                            </DropdownMenuItem>
                          ))}
                        {missing.some((f) =>
                          ACP_REGISTRY_SESSION_TOOLS.has(f.driver),
                        ) ? (
                          <>
                            {missing.some(
                              (f) => !ACP_REGISTRY_SESSION_TOOLS.has(f.driver),
                            ) ? (
                              <DropdownMenuSeparator />
                            ) : null}
                            <DropdownMenuLabel>
                              {t('acpRegistry')}
                            </DropdownMenuLabel>
                            {missing
                              .filter((f) =>
                                ACP_REGISTRY_SESSION_TOOLS.has(f.driver),
                              )
                              .map((f) => (
                                <DropdownMenuItem
                                  key={f.driver}
                                  disabled={!!reviewDisabledReason}
                                  title={reviewDisabledReason}
                                  onSelect={() =>
                                    review(f.driver, defaultVersion(f.driver))
                                  }
                                >
                                  {t('installTool', { name: nameOf(f.driver) })}
                                </DropdownMenuItem>
                              ))}
                          </>
                        ) : null}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  ) : null}
                </div>
              )}
              {!!inventory.data?.inventory.leftovers.length && (
                <p role="status" className="text-caption text-text-2">
                  {t('leftovers', {
                    count: inventory.data?.inventory.leftovers.length ?? 0,
                  })}
                </p>
              )}
              {/* After the tools: what a new session receives from them. */}
              {inventory.data ? (
                <InstalledHere
                  scope={scope}
                  inventory={inventory.data}
                  facts={facts}
                />
              ) : null}
            </>
          )}
          <Card>
            <details className="px-4 py-3">
              <summary className="cursor-pointer rounded-ctl text-body font-medium outline-none focus-ring">
                {t('from.title')}
              </summary>
              <form
                className="mt-3 flex flex-col gap-3"
                onSubmit={(event) => {
                  event.preventDefault()
                  setApproval(null)
                  install.reset()
                  preview.mutate({
                    driver: '',
                    version: fromVersion.trim(),
                    from: fromURL.trim(),
                  })
                }}
              >
                <p className="text-caption text-text-2">{t('from.hint')}</p>
                <div className="space-y-1">
                  <Label htmlFor="tool-source-url">{t('from.source')}</Label>
                  <Input
                    id="tool-source-url"
                    type="url"
                    pattern="https://.*"
                    required
                    value={fromURL}
                    onChange={(event) => setFromURL(event.target.value)}
                    disabled={!!sourceDisabledReason}
                  />
                </div>
                <div className="space-y-1">
                  <Label htmlFor="tool-source-version">
                    {t('from.version')}
                  </Label>
                  <Input
                    id="tool-source-version"
                    required
                    value={fromVersion}
                    onChange={(event) => setFromVersion(event.target.value)}
                    disabled={!!sourceDisabledReason}
                  />
                </div>
                <Button
                  type="submit"
                  className="self-start"
                  disabled={!!sourceDisabledReason}
                  aria-describedby={
                    sourceDisabledReason ? 'tool-source-reason' : undefined
                  }
                >
                  {t('from.review')}
                </Button>
                {sourceDisabledReason && (
                  <p
                    id="tool-source-reason"
                    className="text-caption text-text-2"
                  >
                    {sourceDisabledReason}
                  </p>
                )}
              </form>
            </details>
          </Card>
          {lookUp.isPending && !updating ? (
            <p role="status">{t('update.checking')}</p>
          ) : null}
          {lookUp.isError && !updating ? (
            <QueryErrorState
              error={lookUp.error}
              description={message(lookUp.error)}
              retry={() => {
                if (lookUp.variables) lookUp.mutate(lookUp.variables)
              }}
            />
          ) : null}
          {updating ? (
            <ToolUpdateDialog
              update={updating}
              name={nameOf(updating.driver)}
              job={job.data}
              checking={lookUp.isPending}
              checkFailed={message(lookUp.error)}
              onCheck={() => {
                if (lookUp.variables) lookUp.mutate(lookUp.variables)
              }}
              onStarted={(started) => {
                // Read as running from here on, so its progress is asked for even if the
                // first read of it fails.
                qc.setQueryData(jobKey(started.id), started)
                setJobID(started.id)
              }}
              onClose={() => {
                setUpdating(null)
                lookUp.reset()
              }}
            />
          ) : null}
          {preview.isPending && <p role="status">{t('planning')}</p>}
          {preview.isError && (
            <QueryErrorState
              error={preview.error}
              description={
                preview.error instanceof ApiError &&
                preview.error.code === 'version_unsupported' &&
                preview.variables
                  ? t('versionUnsupported', {
                      name: nameOf(preview.variables.driver),
                      version: preview.variables.version,
                    })
                  : message(preview.error)
              }
              // acceptance: a release lookup can fail for a while (GitHub's limit for this network);
              // Retry plans the same tool and version again.
              retry={() => {
                if (preview.variables) preview.mutate(preview.variables)
              }}
            />
          )}
          {approval && (
            <section ref={showApproval} aria-labelledby="tool-approval">
              <Card>
                <div className="flex min-w-0 flex-col gap-3 px-4 py-3">
                  <CardTitle id="tool-approval">{t('approval')}</CardTitle>
                  <p>
                    {nameOf(approval.plan.driver)} ·{' '}
                    <strong>{approval.plan.version}</strong>
                  </p>
                  {approval.plan.document?.newest_unsupported && (
                    <p role="note" className="text-body">
                      {t('newestUnsupported', {
                        name: nameOf(approval.plan.driver),
                        newest: approval.plan.document.newest_unsupported,
                        version: approval.plan.version,
                      })}
                    </p>
                  )}
                  <p className="text-caption text-text-2">
                    {t(`verification.${approval.plan.verification}`, {
                      defaultValue: approval.plan.verification,
                    })}
                  </p>
                  <p className="break-all font-mono text-mono-s text-text-2">
                    {approval.plan.executable}
                  </p>
                  <p className="text-caption text-text-2">{t('installHint')}</p>
                  {install.isError && (
                    <QueryErrorState
                      error={install.error}
                      description={message(install.error)}
                    />
                  )}
                  <div className="flex flex-wrap gap-2">
                    <Button
                      onClick={() => install.mutate(approval.request)}
                      disabled={!!busy}
                    >
                      {install.isPending ? t('starting') : t('install')}
                    </Button>
                    <Button
                      variant="ghost"
                      disabled={install.isPending}
                      onClick={() => setApproval(null)}
                      offlineOk
                    >
                      {t('cancel')}
                    </Button>
                  </div>
                </div>
              </Card>
            </section>
          )}
          {job.isError && (
            <QueryErrorState
              error={job.error}
              description={message(job.error)}
              retry={() => void job.refetch()}
            />
          )}
          {job.data && (
            <section
              aria-labelledby="tool-job"
              className="flex min-w-0 flex-col gap-1"
            >
              <h2 id="tool-job" className="sr-only">
                {t(job.data.kind === 'update' ? 'update.job' : 'job')}
              </h2>
              {/* One line: the log of the install is in the tool's details sheet. */}
              <p
                aria-live="polite"
                role="status"
                className="text-caption text-text-2"
              >
                {job.data.kind === 'update' ? (
                  <>
                    {t(`update.state.${job.data.state}`)} ·{' '}
                    {nameOf(job.data.driver)}
                    <JobVersions job={job.data} />
                  </>
                ) : (
                  <>
                    {t(`state.${job.data.state}`)} · {nameOf(job.data.driver)}{' '}
                    {job.data.version}
                  </>
                )}
              </p>
              {job.data.error && (
                <p role="alert" className="break-words text-body text-danger">
                  {job.data.error}
                </p>
              )}
              {job.data.audit_error && (
                <p role="alert" className="text-body text-danger">
                  {job.data.audit_error}
                </p>
              )}
            </section>
          )}
        </>
      ) : null}
      {/* Its name and its way in start from what the engine's tool table says of the tool. */}
      {addingTo && !toolsComing ? (
        <Suspense fallback={null}>
          <AddProfile
            driver={addingTo}
            toolName={nameOf(addingTo)}
            taken={profiles.data?.taken ?? new Set()}
            onOpenChange={(open) => {
              if (!open) setAddingTo(null)
            }}
          />
        </Suspense>
      ) : null}
      {/* Each person signs in their own account of each tool here, in every edition
         : nobody else's sessions use it. */}
      <InstallToolContext.Provider value={installTool}>
        {can('sessions:own-account:write') && can('sessions:account:read') ? (
          <YourAccounts />
        ) : null}
        {/* Their own vendor keys have a tab on Providers; who cannot open it finds them here. */}
        {can('sessions:provider:read') ? null : <MyVendorKeys />}
        <AccountsAndKeys folded={isSuperadmin} />
      </InstallToolContext.Provider>
    </div>
  )
}

/** The profiles are read once for every tool: when that read failed, or stopped at its
 * bound, one quiet line says so (the rows below are then not the whole story). */
function ProfilesNotice({
  profiles,
}: {
  profiles: ReturnType<typeof useProfileList>
}) {
  const { t } = useTranslation('agentTools')
  if (!profiles.isError && !profiles.data?.truncated) return null
  return (
    <p
      role="status"
      className="flex flex-wrap items-center gap-x-2 text-caption text-text-2"
    >
      {profiles.isError ? t('profiles.readFailed') : t('profiles.truncated')}
      {profiles.isError ? (
        <Button
          variant="link"
          onClick={() => void profiles.refetch()}
          offlineOk
        >
          {t('profiles.retry')}
        </Button>
      ) : null}
    </p>
  )
}

/** One installed tool: its boxed list. A service (Ollama) has no profiles, only its panel. */
function InstalledTool({
  epoch,
  driver,
  accounts,
  taken,
  named,
  version,
  updateTo,
  newestKnown,
  installs,
  snapshots,
  verification,
  disabledReason,
  onReview,
  onUpdate,
  job,
  engineTool,
}: {
  epoch: number
  driver: string
  accounts: ProviderAccountDTO[]
  taken?: ReadonlySet<string>
  named: boolean
  version?: string
  updateTo?: string
  newestKnown?: boolean
  installs: { version: string; state: string; reason?: string }[]
  snapshots: ProviderSnapshot[]
  verification?: string
  disabledReason?: string
  onReview: (driver: string, version: string) => void
  /** Asks who installed the tool, then updates it that way. */
  onUpdate: (driver: string, version: string) => void
  job?: ToolJob
  /** The engine's row of this tool, with the compatibility of the release a session runs. */
  engineTool?: EngineTool
}) {
  const { t } = useTranslation('agentTools')
  const name = nameOf(driver)
  const [details, setDetails] = useState(false)
  const [adding, setAdding] = useState(false)
  const { can } = useAuth()
  const service = SERVICE_DRIVERS.includes(driver)
  const sessions = hasSessions(driver)
  return (
    <>
      <ToolBox
        driver={driver}
        name={name}
        version={version}
        updateTo={updateTo}
        onUpdateTo={updateTo ? () => onUpdate(driver, updateTo) : undefined}
        onUpdate={
          newestKnown
            ? undefined
            : () => onUpdate(driver, defaultVersion(driver))
        }
        source={
          ACP_REGISTRY_SESSION_TOOLS.has(driver) ? t('acpRegistry') : undefined
        }
        updateDisabled={!!disabledReason}
        updateDisabledReason={disabledReason}
        onDetails={() => setDetails(true)}
        onAdd={
          !sessions || !can(ADD_PROFILE) ? undefined : () => setAdding(true)
        }
      >
        {engineTool ? <CompatibilityAdvisory tool={engineTool} /> : null}
        {snapshots.some((snap) => snap.stale || snap.error) ? (
          // An item of the tool's list, the warning announced from inside it: a list holds
          // only items, and a role on the item would replace its own.
          <li className="break-words px-4 py-2 text-caption text-warning">
            <div role="status">
              {t(
                snapshots.some((snap) => snap.stale)
                  ? 'providers.staleBadge'
                  : 'providers.state.error',
              )}
              {snapshots
                .filter((snap) => snap.error)
                .map((snap) => (
                  <p key={snap.instance}>{snap.error}</p>
                ))}
            </div>
          </li>
        ) : null}
        {service ? (
          <li className="p-4">
            <OllamaService />
          </li>
        ) : sessions ? (
          <ProfileRows
            driver={driver}
            name={name}
            accounts={accounts}
            named={named}
          />
        ) : null}
      </ToolBox>
      {adding && (
        <Suspense fallback={null}>
          <AddProfile
            driver={driver}
            toolName={name}
            taken={taken ?? new Set()}
            onOpenChange={setAdding}
          />
        </Suspense>
      )}
      <InstallDetails
        epoch={epoch}
        workspacePins={sessions}
        driver={driver}
        name={name}
        open={details}
        onOpenChange={setDetails}
        installs={installs}
        verification={verification}
        disabledReason={disabledReason}
        onPreview={(v) => onReview(driver, v)}
        installedOutside={
          installs.length === 0 && snapshots.some((s) => s.installed)
        }
        logins={snapshots}
        job={job}
      />
    </>
  )
}

/** The release a new session of the tool runs is outside the range this release supports:
 * said in the row, in the reader's language, naming that release and the range. It informs
 * only: a session still starts on it. Where the engine names no range or release, its own
 * sentence is told as it wrote it. A supported release says nothing. */
function CompatibilityAdvisory({ tool }: { tool: EngineTool }) {
  const { t } = useTranslation('agentTools')
  if (tool.compatibility !== 'unsupported') return null
  const sentence =
    tool.compatibility_version && tool.supported_from && tool.supported_below
      ? t('compatibility.unsupported', {
          name: tool.name,
          version: tool.compatibility_version,
          from: tool.supported_from,
          below: tool.supported_below,
        })
      : tool.compatibility_note
  if (!sentence) return null
  return (
    // An item of the tool's list, the advisory announced from inside it: a list holds only
    // items, and a role on the item would replace its own.
    <li
      data-testid={`compatibility-${tool.key}`}
      className="break-words px-4 py-2 text-caption text-warning"
    >
      <div role="status">{sentence}</div>
    </li>
  )
}

/** The default login (the profile without an account name), then every named profile. */
function ProfileRows({
  driver,
  name,
  accounts,
  named,
}: {
  driver: string
  name: string
  accounts: ProviderAccountDTO[]
  named: boolean
}) {
  // An engine without names adopted the default login as a named profile: it is then
  // listed once, as that profile.
  return (
    <>
      {needsDefaultRow(accounts, named) ? (
        <DefaultRow driver={driver} toolName={name} />
      ) : null}
      {accounts.map((account) => (
        <AccountRow
          key={account.account_ref}
          account={account}
          toolName={name}
        />
      ))}
    </>
  )
}

function DefaultRow({
  driver,
  toolName,
}: {
  driver: string
  toolName: string
}) {
  const { t } = useTranslation('agentTools')
  const { model, noSignIn } = useDefaultRow(driver)
  const activeTenant = useTenantStore((s) => s.activeTenant)
  const [sheet, setSheet] = useState(false)
  const [signIn, setSignIn] = useState(false)
  if (noSignIn) return null
  return (
    <>
      <ProfileRowView
        model={model}
        onOpen={() => setSheet(true)}
        onSignIn={() => setSignIn(true)}
      />
      {/* The server's own login is not how people sign in: each signs in their own
          account (Your accounts), and one subscription is never shared. */}
      <li data-note className="px-4 pb-3 text-caption text-text-2">
        {t('profiles.defaultHint')}
      </li>
      {sheet && (
        <ProfileSheet
          toolName={toolName}
          model={model}
          onOpenChange={setSheet}
          onSignIn={() => setSignIn(true)}
        />
      )}
      {signIn && (
        <ProfileSignInDialog
          driver={driver}
          name={toolName}
          tenant={activeTenant}
          onOpenChange={setSignIn}
        />
      )}
    </>
  )
}

function AccountRow({
  account,
  toolName,
}: {
  account: ProviderAccountDTO
  toolName: string
}) {
  const model = useAccountRow(account)
  const enabled = useProfileEnabled(account)
  const { activeTenant } = useAuth()
  const [sheet, setSheet] = useState(false)
  const [signIn, setSignIn] = useState(false)
  return (
    <>
      <ProfileRowView
        model={model}
        enabled={enabled}
        onOpen={() => setSheet(true)}
        onSignIn={() => setSignIn(true)}
      />
      {sheet && (
        <ProfileSheet
          toolName={toolName}
          model={model}
          account={account}
          onOpenChange={setSheet}
          onSignIn={() => setSignIn(true)}
        />
      )}
      {signIn && (
        <ProfileSignInDialog
          driver={account.driver}
          name={account.name}
          account={account}
          tenant={activeTenant}
          onOpenChange={setSignIn}
        />
      )}
    </>
  )
}
