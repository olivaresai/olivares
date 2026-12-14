// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SIGN IN FIRST: what a person meets when the session they start has no signed-in account of
// their own to run on (the engine's 409 `sign_in_required`; B1 §2.6): one sentence and one
// button, to Your accounts on Home, where the account is made and signed in. A person who may
// not set accounts up (`orAsk`: a member) is also told the other way, an administrator who
// gives them a provider.
import { useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import './i18n'

export function SignInFirst({
  onGo,
  orAsk = false,
}: {
  onGo?: () => void
  orAsk?: boolean
}) {
  const { t } = useTranslation('home')
  const navigate = useNavigate()
  return (
    <div role="alert" className="text-body text-text">
      <p>{t('accounts.signInFirst')}</p>
      {orAsk ? <p>{t('accounts.signInFirstOrAsk')}</p> : null}
      <Button
        type="button"
        variant="secondary"
        size="sm"
        className="mt-2"
        onClick={() => {
          onGo?.()
          void navigate({ to: '/' })
        }}
      >
        {t('accounts.signInFirstGo')}
      </Button>
    </div>
  )
}
