// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AuthShell } from '@/components/layout/auth-shell'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { CopyStatus } from '@/components/ui/copy-button'
import { useCopy } from '@/components/ui/use-copy'
import { Field } from '@/components/ui/field'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { KvList, KvRow } from '@/components/ui/kv'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { StateBlock } from '@/components/ui/state-block'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import '@/features/server-trust/i18n'

// How many one-sentence steps each system has (serverTrust:trust.steps.<system>.s1…).
const STEPS = {
  windows: 4,
  macos: 4,
  linux: 3,
  firefox: 5,
  android: 4,
  ios: 4,
} as const
type System = keyof typeof STEPS
const SYSTEMS = Object.keys(STEPS) as System[]
// The systems whose steps have a command a technician types.
const COMMANDS: readonly System[] = ['windows', 'macos', 'linux']
// The step after which the system itself shows the certificate's fingerprint, so the
// comparison with the one the server printed sits where the person sees it. Linux shows none.
// Android shows it only once the certificate is installed, under Trusted credentials.
// Windows shows the SHA-1 fingerprint alone; Android's step also says to remove a
// certificate that differs. Firefox's import dialog shows no fingerprint: its View button
// opens the certificate's page, which does.
const CHECK_KEY: Partial<Record<System, string>> = {
  windows: 'trust.checkSha1',
  android: 'trust.checkAndroid',
}
const CHECK_AFTER: Partial<Record<System, number>> = {
  windows: 1,
  macos: 2,
  firefox: 4,
  ios: 1,
  android: 4,
}

function thisSystem(): System {
  const ua = navigator.userAgent
  // iPadOS 13 and later reports itself as a Mac; only a Mac has no touch screen.
  if (/iPhone|iPad|iPod/.test(ua)) return 'ios'
  if (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1) return 'ios'
  if (/Android/.test(ua)) return 'android'
  // Firefox keeps its own list of authorities on the computer.
  if (/Firefox\//.test(ua)) return 'firefox'
  if (/Windows/.test(ua)) return 'windows'
  if (/Macintosh/.test(ua)) return 'macos'
  return 'linux'
}

/** /trust: install the server's own authority once, after comparing its fingerprint. */
export function TrustPage() {
  const { t } = useTranslation('serverTrust')
  const info = useServerInfo()
  const [system, setSystem] = useState<System>(thisSystem)
  const sha256 = info.data?.ca_fingerprint_sha256
  const sha1 = info.data?.ca_fingerprint_sha1
  const limitedTo = info.data?.ca_limited_to
  const steps = Array.from({ length: STEPS[system] }, (_, i) =>
    t(`trust.steps.${system}.s${i + 1}`),
  )
  const checkAt = CHECK_AFTER[system]
  if (checkAt !== undefined)
    steps.splice(checkAt, 0, t(CHECK_KEY[system] ?? 'trust.check'))
  return (
    <AuthShell>
      <Card>
        <div className="flex flex-col gap-4 p-6">
          <div className="flex flex-col gap-1">
            <h1 className="font-display text-title text-foreground">
              {t(info.isSuccess && !sha256 ? 'trust.noneTitle' : 'trust.title')}
            </h1>
            {info.isSuccess ? (
              <>
                <p className="text-body text-muted-foreground">
                  {t(
                    sha256
                      ? 'trust.expected'
                      : window.location.protocol === 'http:'
                        ? 'trust.noneHttp'
                        : 'trust.noneBody',
                  )}
                </p>
                {sha256 ? (
                  <p className="text-body text-muted-foreground">
                    {t('trust.what')}
                  </p>
                ) : null}
              </>
            ) : null}
          </div>
          {info.isPending ? (
            <StateBlock state="loading" rows={3} />
          ) : info.isError ? (
            <QueryErrorState
              error={info.error}
              retry={() => void info.refetch()}
            />
          ) : sha256 ? (
            <>
              <div className="flex flex-col gap-1.5">
                <p className="text-body text-muted-foreground">
                  {t('trust.compare')}
                </p>
                <KvList>
                  <Fingerprint label="SHA-256" value={sha256} />
                  {sha1 ? <Fingerprint label="SHA-1" value={sha1} /> : null}
                </KvList>
                <p className="text-body">
                  {limitedTo
                    ? t('trust.limited', {
                        names: limitedTo.length
                          ? limitedTo.join(', ')
                          : 'localhost',
                      })
                    : t('trust.unlimited')}
                </p>
              </div>
              <Button asChild variant="primary" size="lg" className="w-full">
                <a href="/v1/server/ca.crt" download="olivares-ca.crt">
                  {t('trust.download')}
                </a>
              </Button>
              <Field label={t('trust.system')} htmlFor="trust-system">
                <Select
                  value={system}
                  onValueChange={(next) => setSystem(next as System)}
                >
                  <SelectTrigger id="trust-system">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {SYSTEMS.map((id) => (
                      <SelectItem key={id} value={id}>
                        {t(`trust.systems.${id}`)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <ol
                aria-label={t('trust.stepsLabel')}
                className="flex list-decimal flex-col gap-1.5 pl-5 text-body"
              >
                {steps.map((step, i) => (
                  <li key={`${system}-${i}`}>{step}</li>
                ))}
              </ol>
              <p className="text-body">{t('trust.reload')}</p>
              <details className="text-body">
                <summary className="inline-flex min-h-11 cursor-pointer items-center text-muted-foreground">
                  {t('trust.itTitle')}
                </summary>
                <div className="mt-2 flex flex-col gap-1.5">
                  {COMMANDS.includes(system) ? (
                    <p>{withInlineCommands(t(`trust.it.${system}`))}</p>
                  ) : null}
                  <p>{t('trust.itCompany')}</p>
                </div>
              </details>
            </>
          ) : null}
          <AppLink
            href="/login"
            className="inline-flex min-h-11 items-center underline underline-offset-2"
          >
            {t('trust.signIn')}
          </AppLink>
        </div>
      </Card>
    </AuthShell>
  )
}

function Fingerprint({ label, value }: { label: string; value: string }) {
  const { t } = useTranslation('serverTrust')
  const { state, copy } = useCopy()
  return (
    <KvRow label={label} mono align="start">
      <span className="inline-flex flex-wrap items-center gap-2">
        <span>{value}</span>
        <Button
          type="button"
          variant="secondary"
          size="lg"
          aria-label={t('trust.copy', { name: label })}
          onClick={() => void copy(value)}
        >
          {t('common:actions.copy')}
        </Button>
        <CopyStatus
          state={state}
          copied={t('trust.copied')}
          failed={t('trust.copyFailed')}
          showFailure
          live
        />
      </span>
    </KvRow>
  )
}
