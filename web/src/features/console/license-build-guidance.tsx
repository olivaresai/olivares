// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { isPaidEdition } from '@/components/ui/edition-note'
import { EditionSwitch } from '@/features/settings/edition-switch'
import { useEditionSummary } from '@/features/settings/edition-summary'
import type { LicenseStatusDTO } from './api'

export function LicenseBuildGuidance({
  license,
}: {
  license: LicenseStatusDTO
}) {
  const { t } = useTranslation('console')
  const summary = useEditionSummary()
  // The edition the license is for: the engine's own reading (`licensed_edition`) decides. An
  // engine that does not send it leaves the credential's product profile, separate from the
  // build edition and the legacy support relationship; a flat license has only a free-form
  // plan. Anything that names no paid edition is named generically rather than guessed.
  const profile = (license.support_profile || license.plan)
    ?.trim()
    .toLowerCase()
  const held = isPaidEdition(license.licensed_edition)
    ? license.licensed_edition
    : isPaidEdition(profile)
      ? profile
      : undefined
  // The label names the edition and any additional contractual scope.
  const edition = held
    ? t(`license.editions.${held}`)
    : t('license.licensedBuild')
  // Quote the capabilities of the installed license. An enterprise credential adds the
  // contractual scope below the Olivares AI Business list. An unnamed license shows the
  // Olivares AI Business list; an engine that knows Engineer names an Engineer license, so
  // it never lands there.
  const adds = held === 'engineer' ? summary.engineer : summary.business
  return (
    <section
      className="flex min-w-0 flex-col gap-2 text-body text-muted-foreground"
      aria-labelledby="license-build-guidance"
    >
      <h3 id="license-build-guidance" className="text-body text-foreground">
        {t('license.buildMismatch', { edition })}
      </h3>
      {/* A key activation whose switch has not completed: its state, above, holds the one next step. The
          installation's own route (a license file, `license connect`, a download token) is not this server's. */}
      {license.key_activation?.state === 'unfinished' ? null : (
        <>
          <EditionSwitch />
          <a
            className="w-fit rounded-sm text-foreground underline underline-offset-4 outline-none focus-ring"
            href="https://docs.olivares.ai/how-to/install-a-license/#3--community--business-in-place"
          >
            {t('license.switchDocs')}
          </a>
        </>
      )}
      <p>{t('license.editionAdds', { edition })}</p>
      <ul className="list-disc space-y-1 pl-5">
        {adds.map(({ text, lang }) => (
          <li key={text} lang={lang}>
            {text}
          </li>
        ))}
      </ul>
      {held === 'enterprise' &&
        summary.enterprise.map(({ text, lang }) => (
          <p key={text} lang={lang}>
            {text}
          </p>
        ))}
    </section>
  )
}
