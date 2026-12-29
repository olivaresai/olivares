// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The GPUs a profile gives its sessions: `session_devices`, read off the account and written
// with the profile's own PATCH. The engine's checks of it are here too.
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'

/** The most allowances one profile takes, and the most devices of each kind in one. */
export const MAX_DEVICES = 8
export const MAX_DEVICES_EACH = 16

const NAME = /^[a-z0-9][a-z0-9_-]{0,63}$/
/** The accelerators' own nodes: NVIDIA's, the kernel's render and display nodes, AMD's compute
 * node, the kernel's accelerator class and WSL's GPU. Nothing else under /dev is one. */
const NODE =
  /^\/dev\/(nvidia[0-9]{1,3}|nvidiactl|nvidia-modeset|nvidia-uvm|nvidia-uvm-tools|nvidia-caps\/nvidia-cap[0-9]{1,5}|dri\/(card|renderD)[0-9]{1,3}|kfd|accel\/accel[0-9]{1,3}|dxg)$/
/** A Container Device Interface name: vendor/class=device. */
const CDI =
  /^[A-Za-z]([A-Za-z0-9_.-]*[A-Za-z0-9])?\/[A-Za-z]([A-Za-z0-9_.-]*[A-Za-z0-9])?=[A-Za-z0-9]([A-Za-z0-9_.:-]*[A-Za-z0-9])?$/
const MAX_CDI_LENGTH = 253

/** What the profile declares, in the engine's order: `nodes` for a session on this server,
 * `cdi` for a session in a container. */
export function sessionDevices(
  account: ProviderAccountDTO,
): { name: string; nodes: string[]; cdi: string[] }[] {
  return (account.session_devices ?? []).map(
    ({ name, nodes = [], cdi = [] }) => ({ name, nodes, cdi }),
  )
}

const listOf = (text: string) =>
  [...new Set(text.split(/[\s,]+/).filter(Boolean))].sort()

/** The allowances as typed, in the form and order the engine keeps them. */
export function typedDevices(
  rows: { name: string; nodes: string; cdi: string }[],
): ReturnType<typeof sessionDevices> {
  return rows.map((row) => ({
    name: row.name.trim(),
    nodes: listOf(row.nodes),
    cdi: listOf(row.cdi),
  }))
}

/** What the engine would refuse in each allowance, as it checks them. */
export function deviceProblems(devices: ReturnType<typeof sessionDevices>) {
  return devices.map((device, index) => ({
    name: !NAME.test(device.name),
    twice: devices.findIndex((other) => other.name === device.name) !== index,
    node: device.nodes.find((node) => !NODE.test(node)),
    cdi: device.cdi.find(
      (name) => name.length > MAX_CDI_LENGTH || !CDI.test(name),
    ),
    manyNodes: device.nodes.length > MAX_DEVICES_EACH,
    manyCdi: device.cdi.length > MAX_DEVICES_EACH,
    none: device.nodes.length + device.cdi.length === 0,
  }))
}
