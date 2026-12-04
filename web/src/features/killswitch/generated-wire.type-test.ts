// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins every kill-switch
// DTO to the generated OpenAPI contract (openapi.gen.ts), so a field the engine
// renames, moves, or drops fails `pnpm --dir web run typecheck` instead of drifting silently.
import type { paths } from '@/lib/api/openapi.gen'
import type {
  EngageKillSwitchRequest,
  EvidencePack,
  KillSwitchDTO,
  KillSwitchListResponse,
  KillSwitchStateDTO,
  ReenableKillSwitchRequest,
  ReenablePendingDTO,
  ReviewKillSwitchRequest,
} from './types'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

type KillSwitchList = paths['/v1/m/governance/killswitch']
type KillSwitchState = paths['/v1/m/governance/killswitch/state']
type KillSwitchItem = paths['/v1/m/governance/killswitch/{id}']
type KillSwitchReenable = paths['/v1/m/governance/killswitch/{id}/reenable']
type KillSwitchReview = paths['/v1/m/governance/killswitch/{id}/review']
type KillSwitchEvidence = paths['/v1/m/governance/killswitch/{id}/evidence']

export type KillSwitchListIsGenerated = Assert<
  Equal<
    KillSwitchListResponse,
    KillSwitchList['get']['responses'][200]['content']['application/json']
  >
>
export type KillSwitchIsGenerated = Assert<
  Equal<
    KillSwitchDTO,
    KillSwitchItem['get']['responses'][200]['content']['application/json']
  >
>
export type KillSwitchStateIsGenerated = Assert<
  Equal<
    KillSwitchStateDTO,
    KillSwitchState['get']['responses'][200]['content']['application/json']
  >
>
export type EngageRequestIsGenerated = Assert<
  Equal<
    EngageKillSwitchRequest,
    KillSwitchList['post']['requestBody']['content']['application/json']
  >
>
export type ReenableRequestIsGenerated = Assert<
  Equal<
    ReenableKillSwitchRequest,
    NonNullable<
      KillSwitchReenable['post']['requestBody']['content']['application/json']
    >
  >
>
export type ReenablePendingIsGenerated = Assert<
  Equal<
    ReenablePendingDTO,
    KillSwitchReenable['post']['responses'][202]['content']['application/json']
  >
>
export type ReviewRequestIsGenerated = Assert<
  Equal<
    ReviewKillSwitchRequest,
    KillSwitchReview['post']['requestBody']['content']['application/json']
  >
>
export type EvidencePackIsGenerated = Assert<
  Equal<
    EvidencePack,
    KillSwitchEvidence['get']['responses'][200]['content']['application/json']
  >
>
