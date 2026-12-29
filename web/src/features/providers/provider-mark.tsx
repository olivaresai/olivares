// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { MonoMark } from '@/components/ui/mono-mark'
import { vendorColor } from '@/lib/api/sessions/engine-tools'
import type { ProviderRecordDTO } from './types'

const SERVICE_VENDOR_MARKS: Readonly<Record<string, string>> = {
  deepseek: 'deepseek',
  'deepseek-anthropic': 'deepseek',
  zai: 'zai',
  'zai-anthropic': 'zai',
  'kimi-code': 'moonshot',
  moonshot: 'moonshot',
  'moonshot-anthropic': 'moonshot',
  mistral: 'mistral',
  'opencode-zen': 'opencode',
  'opencode-go': 'opencode',
  vllm: 'vllm',
  lmstudio: 'lmstudio',
}

/** A key's mark: the mark of the vendor whose preset or kind it is, else the initials of its
 * name on that vendor's color; a kind with no vendor tool keeps the neutral square. A vendor
 * of the engine's catalog brings its own letters and color, for one with no mark here. */
export function ProviderMark({
  record,
  catalog,
  size = 'base',
}: {
  record: Pick<ProviderRecordDTO, 'display_name' | 'service'> & { kind: string }
  catalog?: { monogram: string; color: string }
  size?: 'base' | 'lg'
}) {
  const vendor =
    (record.service ? SERVICE_VENDOR_MARKS[record.service] : undefined) ??
    // The kind says which API the service speaks, not whose it is.
    (record.service && catalog ? undefined : record.kind)
  return (
    <MonoMark
      name={record.display_name || record.kind}
      letters={catalog?.monogram}
      vendor={vendor}
      color={(vendor ? vendorColor(vendor) : undefined) ?? catalog?.color}
      size={size}
      data-testid="provider-mark"
    />
  )
}
