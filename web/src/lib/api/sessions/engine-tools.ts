// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The tools this engine knows, as its own driver table says (GET /v1/m/sessions/tools,
// core/driverfacts; read by engineToolsQuery in ./api). The console names, offers and binds tools from that answer and keeps
// no list of its own, so a new tool row needs no console change. The shell reads it once
// (AppLayout) and paints without waiting for it: until it is here a tool is named by its key
// and none is listed, and ./engine-tools-coming says so. A failed read is said in the status
// bar, with Retry.

import type { paths } from '@/lib/api/openapi.gen'

/**
 * A row of the engine's answer, as the generated contract types it: `key`; `name`, the
 * tool's own product name (never translated); `name_stem`, the word an account of the tool
 * is named from (`gemini` for Gemini CLI); `vendor`, in the provider kind's word where it has
 * one; `monogram` and `color` (#RRGGBB), its one mark; `session`, whether a session can run on
 * it; `not_offered`, why this release offers the tool no more (absent: it offers it);
 * `sign_in`, how the engine runs its own login (absent: it runs none); `bindings`, the
 * provider kinds it runs on with the endpoint rule for each;
 * `refused_services`, the presets it cannot be bound to though their kind is a binding;
 * `assigned_skill_kinds`, the kinds of catalog member a session of it receives when they
 * are assigned to it; `supported_from` / `supported_below`, the range of its releases this release supports;
 * `compatibility` (supported or unsupported) with `compatibility_version`, the release a new
 * session runs, and `compatibility_note`, the engine's English sentence when it is outside.
 */
export type EngineTool =
  paths['/v1/m/sessions/tools']['get']['responses'][200]['content']['application/json']['tools'][number]

/** A provider kind a tool runs on, with the endpoint rule the engine applies to it. */
export type ToolBinding = EngineTool['bindings'][number]

/** A driver key the engine lists as a session tool. */
export type SessionTool = string

let known: readonly EngineTool[] = []

/** Takes the engine's answer: the shell's read, or a test's fixture. */
export function setEngineTools(tools: readonly EngineTool[]): void {
  known = tools
}

/** A row of the engine's answer, as this table takes it. */
export const isEngineTool = (row: unknown): row is EngineTool => {
  const tool = row as EngineTool | null
  return (
    typeof tool?.key === 'string' &&
    typeof tool.name === 'string' &&
    typeof tool.name_stem === 'string' &&
    typeof tool.vendor === 'string' &&
    typeof tool.monogram === 'string' &&
    typeof tool.color === 'string' &&
    typeof tool.session === 'boolean' &&
    Array.isArray(tool.bindings) &&
    tool.bindings.every(
      (b) => typeof b?.kind === 'string' && typeof b.egress === 'string',
    )
  )
}

export function engineTool(driver: string): EngineTool | undefined {
  return known.find((tool) => tool.key === driver)
}

/** Whether the engine runs the tool's own login (its `sign_in`: paste-code, device-code or
 * link). False for a listed tool without one: its /provider-accounts/{ref}/sign-in routes
 * refuse it (400). Undefined when the engine does not list the tool (for example a tool
 * withdrawn from a Business member), so the caller lets the engine judge the sign-in read. */
export function toolSignsIn(driver: string): boolean | undefined {
  const row = engineTool(driver)
  return row ? !!row.sign_in : undefined
}

/** Whether this release offers the tool: its `not_offered` (why it offers it no more) is
 * absent. A tool it offers no more is offered to install, to sign in to or to start on
 * nowhere; an install a server already has stays listed with its own box. */
export function toolOffered(driver: string): boolean {
  return !engineTool(driver)?.not_offered
}

/** The tools a session can start on, in the engine's order. */
export function sessionTools(): SessionTool[] {
  return known.filter((tool) => tool.session).map((tool) => tool.key)
}

/** The kinds of catalog member (`skill`, `agent`, `command`, `rule`) a session of the
 * driver receives when they are assigned to it, as the engine's delivery rule says; the
 * engine refuses a pin of any other kind on a profile of the driver. Undefined when the
 * engine does not list the driver or says nothing about it: the engine judges the pin. */
export function assignedSkillKinds(
  driver: string,
): EngineTool['assigned_skill_kinds'] | undefined {
  const row: Partial<EngineTool> | undefined = engineTool(driver)
  return row?.assigned_skill_kinds
}

/** A driver's product name; a driver the engine does not list is named by itself. */
export function toolName(driver: string): string {
  return engineTool(driver)?.name ?? driver
}

/** The color of the vendor whose provider kind this is (a tool's `vendor`): a record
 * of that kind wears it. A kind no tool's vendor names (openai_compatible) has none. */
export function vendorColor(kind: string): string | undefined {
  return known.find((tool) => tool.vendor === kind)?.color
}
