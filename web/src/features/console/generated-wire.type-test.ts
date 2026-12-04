// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Compile-only: `tsc -b` runs this file and nothing executes it. It pins the console
// types that ARE the generated contract (openapi.gen.ts) to their routes, so a field
// the engine renames or drops fails `pnpm --dir web run typecheck` here, and the calls
// that answer them read the generated body itself.
import type { components, paths } from '@/lib/api/openapi.gen'
import type {
  ActivationFamilyDTO,
  ActivationPlanDTO,
  ActivationPresetDTO,
  ActivationStatusDTO,
  AgentGroupDTO,
  AgentGroupMemberDTO,
  BusBridgeDTO,
  BusSnapshotDTO,
  consoleApi,
  EffectiveConfigDTO,
  HealthSummaryDTO,
  KeyCustodyDTO,
  LicenseStatusDTO,
  SecretsListDTO,
  SetupStatusDTO,
  SourceApplyResult,
  SourceReloadReport,
  UpdateStatusDTO,
  WorkspaceDTO,
} from './api'
import type { MCPGatewaySnapshot } from './mcp-gateway-api'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

type Schema = components['schemas']
type Answer<F extends (...args: never[]) => Promise<unknown>> = Awaited<
  ReturnType<F>
>
type Body<Op, Status extends number> = Op extends {
  responses: Record<Status, { content: { 'application/json': infer B } }>
}
  ? B
  : never

type UpdateCheck = paths['/v1/console/update-check']['post']

export type UpdateStatusIsGenerated = Assert<
  Equal<UpdateStatusDTO, Schema['UpdateStatus']>
>
export type UpdateCheckReadsTheBody = Assert<
  Equal<Answer<typeof consoleApi.updateCheck>, Body<UpdateCheck, 200>>
>
export type AgentGroupMemberIsGenerated = Assert<
  Equal<AgentGroupMemberDTO, Schema['AgentGroupMember']>
>
// The member PUT's answer is not pinned to its route here: the Community contract on
// this base withholds the agent-group writes (`put?: never`); publishes them again.
export type BusBridgeIsGenerated = Assert<
  Equal<BusBridgeDTO, Schema['BusBridge']>
>
export type ActivationPresetIsGenerated = Assert<
  Equal<ActivationPresetDTO, Schema['ActivationStatus']['presets'][number]>
>
export type ActivationFamilyIsGenerated = Assert<
  Equal<
    ActivationFamilyDTO,
    NonNullable<Schema['ActivationStatus']['families']>[number]
  >
>

// ── THE ADMINISTRATION READS ─────────────────────────────────────────────────
// Typed from the contract since the engine publishes them as its handlers write them
// (core/api/openapi_console_reads_test.go): each is its generated body, field for field.

export type HealthIsGenerated = Assert<
  Equal<HealthSummaryDTO, Schema['HealthSummary']>
>
export type WorkspaceIsGenerated = Assert<
  Equal<WorkspaceDTO, Schema['Workspace']>
>
export type SecretsIsGenerated = Assert<
  Equal<SecretsListDTO, Schema['SecretsList']>
>
export type ApplyIsGenerated = Assert<
  Equal<SourceApplyResult, Schema['ConnectorApplyResult']>
>
export type ReloadIsGenerated = Assert<
  Equal<SourceReloadReport, Schema['SourceReloadReport']>
>
export type LicenseIsGenerated = Assert<
  Equal<LicenseStatusDTO, Schema['LicenseStatus']>
>
export type GroupIsGenerated = Assert<
  Equal<AgentGroupDTO, Schema['AgentGroup']>
>
export type KeysIsGenerated = Assert<Equal<KeyCustodyDTO, Schema['KeyCustody']>>
export type BusIsGenerated = Assert<
  Equal<BusSnapshotDTO, Schema['BusSnapshot']>
>
export type ConfigIsGenerated = Assert<
  Equal<EffectiveConfigDTO, Schema['EffectiveConfigResponse']>
>
export type StatusIsGenerated = Assert<
  Equal<ActivationStatusDTO, Schema['ActivationStatus']>
>
export type PlanIsGenerated = Assert<
  Equal<ActivationPlanDTO, Schema['ActivationPlan']>
>
export type SetupIsGenerated = Assert<
  Equal<SetupStatusDTO, Schema['SetupStatus']>
>
export type GatewayIsGenerated = Assert<
  Equal<MCPGatewaySnapshot, Schema['MCPGatewaySnapshot']>
>
// A list the console pages through is the route's generated page.
export type TokensReadThePage = Assert<
  Equal<
    Answer<typeof consoleApi.listTokens>,
    Body<paths['/v1/tokens']['get'], 200>
  >
>
