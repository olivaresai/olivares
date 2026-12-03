// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SECRETS THAT AGENTS USE, in Administration > Secrets: the env/
// entries of the organization's store, entered once and never shown again, and who each is
// granted to. The same two pieces the session start's «Manage» dialog holds, in the place
// an administrator looks for them. The section says once what such a secret is, in one line
// and three steps (stored, granted, injected); the store and the grants are two cards below
// it, and neither repeats it.
import { ArrowRight, Globe, Lock, UserCheck } from 'lucide-react'
import { Fragment, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { SecretGrants } from '@/features/first-hour/secret-grants'
import { SecretsTab } from './secrets-tab'
import './i18n'

const CARD = 'rounded-card bg-surface px-4 pb-4 shadow-[var(--shadow-card)]'

export function AgentSecretsSection() {
  const { t } = useTranslation('console')
  const steps: { key: string; icon: ReactNode; label: string }[] = [
    { key: 'store', icon: <Lock />, label: t('agentSecrets.flow.store') },
    { key: 'grant', icon: <UserCheck />, label: t('agentSecrets.flow.grant') },
    { key: 'inject', icon: <Globe />, label: t('agentSecrets.flow.inject') },
  ]
  return (
    <section
      aria-labelledby="agent-secrets-title"
      className="flex flex-col gap-4 pb-6"
    >
      <div className="flex flex-col gap-3">
        <div>
          <h2 id="agent-secrets-title" className="text-heading text-foreground">
            {t('agentSecrets.title')}
          </h2>
          <p className="max-w-2xl text-body text-muted-foreground">
            {t('agentSecrets.caption')}
          </p>
        </div>
        <ol
          aria-label={t('agentSecrets.flow.label')}
          className="flex flex-wrap items-center gap-x-2 gap-y-1.5 text-caption text-text-2"
        >
          {steps.map((step, i) => (
            <Fragment key={step.key}>
              {i > 0 ? (
                <ArrowRight
                  aria-hidden
                  className="size-3.5 shrink-0 text-text-3"
                />
              ) : null}
              <li className="flex items-center gap-1.5 rounded-full border border-line px-2.5 py-1">
                <span aria-hidden className="flex [&_svg]:size-3.5">
                  {step.icon}
                </span>
                {step.label}
              </li>
            </Fragment>
          ))}
        </ol>
      </div>
      <div className={CARD}>
        <SecretsTab scope="tenant" namespace="env/" kindSaid />
      </div>
      <div className={CARD}>
        <SecretGrants />
      </div>
    </section>
  )
}
