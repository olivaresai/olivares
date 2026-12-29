// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { LicenseStatusDTO } from './api'

type ActivationFacts = Pick<
  LicenseStatusDTO,
  'activation' | 'activation_command'
>

/**
 * A valid license that opens its edition only on the server it is activated on, read on a server
 * that holds no activation for it (`activation: not_activated`): its paid routes answer
 * license_not_activated until the command the engine names runs here. The command is shown as the
 * engine sent it (the same one `olivares license status` prints); only the words around it are
 * localized. Nothing renders without the state.
 */
export function LicenseActivationNotice({
  license,
}: {
  license: ActivationFacts
}) {
  const { t } = useTranslation('console')
  if (license.activation !== 'not_activated') return null
  return (
    <div
      role="status"
      className="flex items-start gap-2 rounded-tile border border-warning/40 bg-warning/5 px-4 py-3 text-body text-warning"
      data-slot="license-activation"
      data-state={license.activation}
    >
      <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
      <div className="min-w-0 flex-1">
        <p className="font-medium">{t('license.activation.notActivated')}</p>
        {license.activation_command && (
          <code className="my-1 block break-all font-mono text-caption">
            {license.activation_command}
          </code>
        )}
        <p className="text-caption">{t('license.activation.then')}</p>
      </div>
    </div>
  )
}
