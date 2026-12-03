// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins every settings
// DTO to the generated OpenAPI contract (openapi.gen.ts), so a field the engine renames
// or drops fails `pnpm --dir web run typecheck` instead of drifting silently.
import type { components } from '@/lib/api/openapi.gen'
import type { ExposureStatus } from './console-exposure'
import type { ModuleSelection, ModuleState } from './modules-settings'
import type { EditionSwitchStep, EngineUpdate } from './use-engine-update'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

export type ExposureStatusIsGenerated = Assert<
  Equal<ExposureStatus, components['schemas']['ConsoleExposure']>
>
export type ModuleSelectionIsGenerated = Assert<
  Equal<ModuleSelection, components['schemas']['ModuleSelection']>
>
export type ModuleStateIsGenerated = Assert<
  Equal<
    ModuleState,
    components['schemas']['ModuleSelection']['modules'][number]
  >
>
export type EngineUpdateIsGenerated = Assert<
  Equal<EngineUpdate, components['schemas']['EngineUpdate']>
>
export type EditionSwitchStepIsGenerated = Assert<
  Equal<
    EditionSwitchStep,
    NonNullable<components['schemas']['EngineUpdate']['edition_switch']>
  >
>
