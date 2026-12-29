// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { InvariantError } from '@/lib/api/invariant-error'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Fingerprint, ShieldAlert } from 'lucide-react'
import { useState, type ReactNode, useId, useRef, useLayoutEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { PanelSlot } from '@/components/ui/trust-chrome'
import { queryKeys } from '@/lib/api'
import { authApi } from '@/lib/api/endpoints'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { cn } from '@/lib/utils'
import {
  stepUpPrincipal,
  useStepUpOwner,
  useStepUpStore,
  type StepUpAct,
  type StepUpAttempt,
  type StepUpOwner,
} from '@/stores/step-up'
import {
  identityApi,
  identityKeys,
  isContractPending,
  isNoWebAuthnCredential,
  isRelyingPartyUnusable,
  totpApi,
} from './api'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import {
  useOfferedPanels,
  type AdditionalStepUpCeremony,
} from '@/features/panels'
import { IdentitySeamNotice } from './components'
import {
  addressCannotBeRelyingParty,
  PasskeyAddressNotice,
} from './passkey-address'
import {
  canEnrollPasskey,
  enrollPasskey,
  passkeyNeedsPassword,
  RegistrationOutcomeUnknown,
} from './enroll-passkey'
import {
  decodeRequestOptions,
  encodeAssertion,
  isWebAuthnSupported,
} from './webauthn'
// Foreign lazy chunks use this gate, so it owns registration of its namespace.
import './i18n'
import { defaultPasskeyName } from './passkey-name'
import { TOTPSetup } from './totp-setup'

export const AAL = { PASSWORD: 1, MFA: 2, HARDWARE: 3 } as const
export function useAssurance(): { aal: number; amr: string[] } {
  const { principal } = useAuth()
  return {
    aal: typeof principal?.aal === 'number' ? principal.aal : AAL.PASSWORD,
    amr: principal?.amr ?? [],
  }
}

/** Whether this session may perform an action behind the administrative
 * step-up. The engine says so in whoami (`step_up_satisfied`), computed by the
 * same predicate its gates use; an older engine that does not say falls back to
 * the hardware ceremony it always demanded. */
export function useStepUpSatisfied(): boolean {
  const { principal } = useAuth()
  const { aal } = useAssurance()
  return typeof principal?.step_up_satisfied === 'boolean'
    ? principal.step_up_satisfied
    : aal >= AAL.HARDWARE
}

interface GateProps {
  minAal: number
  /** The act the gate confirms, named in the step-up's words. */
  action: StepUpAct | (string & {})
  children: ReactNode
  allowEnrollment?: boolean
}
export function RequireAssurance(props: GateProps) {
  const { principal } = useAuth()
  const revision = useStepUpStore((s) => s.contextRevision)
  return (
    <AssuranceGate
      key={`${revision}:${stepUpPrincipal(principal)}`}
      {...props}
    />
  )
}
/**
 * A dialog an administrative step-up guards. Below the deployment's extra check the dialog
 * still opens, named as its action, and asks for the step-up inside itself; once the step-up
 * holds, the same place shows the dialog it guards (its confirmation), so the action goes on
 * from where the person chose it. Closing it closes the action, as the confirmation's Cancel does.
 *
 * Never RequireAssurance around a dialog: the gate draws its panel IN PLACE OF its children, so
 * around a dialog the dialog never opens and the panel lands wherever the dialog's element sits
 * in the page (assurance-dialog.census.test.ts).
 */
export function RequireAssuranceDialog({
  title,
  onOpenChange,
  ...gate
}: GateProps & { title: ReactNode; onOpenChange: (open: boolean) => void }) {
  const { principal } = useAuth()
  const revision = useStepUpStore((s) => s.contextRevision)
  return (
    <AssuranceGate
      key={`${revision}:${stepUpPrincipal(principal)}`}
      {...gate}
      frame={(panel) => (
        <Dialog open onOpenChange={onOpenChange}>
          <DialogContent
            trust
            className="max-w-md"
            aria-describedby={undefined}
          >
            <DialogHeader>
              <DialogTitle>{title}</DialogTitle>
            </DialogHeader>
            {panel}
          </DialogContent>
        </Dialog>
      )}
    />
  )
}
function AssuranceGate({
  minAal,
  action,
  children,
  allowEnrollment = true,
  frame,
}: GateProps & { frame?: (panel: ReactNode) => ReactNode }) {
  const { aal } = useAssurance()
  const stepUpSatisfied = useStepUpSatisfied()
  // Proof belongs to one challenge episode. A new low-AAL observation retires
  // the previous proof, even when identity and credential generation are unchanged.
  // A hardware floor is the administrative step-up: the deployment's policy
  // decides it, exactly as the engine's gates do.
  const sufficient = minAal >= AAL.HARDWARE ? stepUpSatisfied : aal >= minAal
  const [wasSufficient, setWasSufficient] = useState(sufficient)
  const [episode, setEpisode] = useState({ verified: sufficient })
  if (sufficient !== wasSufficient) {
    setWasSufficient(sufficient)
    if (!sufficient) setEpisode({ verified: false })
  }
  if (sufficient && episode.verified) return <>{children}</>
  const panel = (
    <StepUpPanel
      minAal={minAal}
      currentAal={aal}
      action={action}
      allowEnrollment={allowEnrollment}
      onElevated={() =>
        setEpisode((current) =>
          current === episode ? { verified: true } : current,
        )
      }
    />
  )
  return frame ? <>{frame(panel)}</> : panel
}

interface PanelProps {
  minAal: number
  currentAal: number
  action: StepUpAct | (string & {})
  className?: string
  allowEnrollment?: boolean
  onElevated?: () => void
  onUnenrolled?: () => void
  isCurrentRequest?: () => boolean
  /** The factor the engine's refusal asks this person for, whatever the deployment's extra
   * check is and even in a session that already used one. 'totp' is the authenticator code:
   * a passkey meets it too, and is offered beside it where this address can use one.
   * 'passkey' is the ceremony, never a code. */
  factor?: 'totp' | 'passkey'
}
export function StepUpPanel(props: PanelProps) {
  const { t } = useTranslation('identity')
  const { principal } = useAuth()
  const revision = useStepUpStore((s) => s.contextRevision)
  const [passkey, setPasskey] = useState(false)
  if (props.factor === 'totp') {
    const key = `${revision}:${stepUpPrincipal(principal)}`
    return (
      <div className={cn('flex flex-col items-start gap-3', props.className)}>
        {passkey ? (
          <CeremonyPanel key={key} {...props} className="w-full" />
        ) : (
          <CodeStepUpPanel
            key={key}
            action={props.action}
            className="w-full"
            onElevated={props.onElevated}
            isCurrentRequest={props.isCurrentRequest}
          />
        )}
        {!addressCannotBeRelyingParty() && (
          <Button
            type="button"
            variant="link"
            onClick={() => setPasskey((shown) => !shown)}
          >
            {t(passkey ? 'assurance.code.title' : 'assurance.authenticate')}
          </Button>
        )}
      </div>
    )
  }
  // Under the authenticator-code policy the remedy is the code, taken here, not a
  // passkey ceremony: the act then goes on in this session. Only to a session that
  // has neither: one signed in with its code that is still asked is asked for a
  // passkey (choosing Passkey as the extra check proves one here first), and one
  // that used a passkey renews it with the passkey.
  const methods = principal?.amr ?? []
  if (
    props.factor !== 'passkey' &&
    principal?.admin_step_up === 'totp' &&
    props.minAal >= AAL.HARDWARE &&
    !methods.includes('totp') &&
    !methods.includes('webauthn')
  )
    return (
      <CodeStepUpPanel
        key={`${revision}:${stepUpPrincipal(principal)}`}
        action={props.action}
        className={props.className}
        onElevated={props.onElevated}
        isCurrentRequest={props.isCurrentRequest}
      />
    )
  return (
    <CeremonyPanel
      key={`${revision}:${stepUpPrincipal(principal)}`}
      {...props}
    />
  )
}

/** The words of the act a step-up confirms; a word a console built on this one names
 * that this one does not know reads as «This action». */
function useActName(action: string): string {
  const { t } = useTranslation('identity')
  return t(`identity:assurance.actions.${action}`, {
    defaultValue: t('identity:assurance.actions.generic'),
  })
}

/** The step-up remedy when the deployment asks for an authenticator code and this session
 * has not used one: the code is taken HERE, where the act asked, and the act goes on in
 * this session. A person whose account has no authenticator yet sets it up right here;
 * its verified code steps this session up (the engine records it on the session). */
function CodeStepUpPanel({
  action,
  className,
  onElevated,
  isCurrentRequest,
}: {
  action: string
  className?: string
  onElevated?: () => void
  isCurrentRequest?: () => boolean
}) {
  const { t } = useTranslation(['identity', 'common'])
  const queryClient = useQueryClient()
  const { principal, activeTenant } = useAuth()
  const act = useActName(action)
  const codeId = useId()
  const passwordId = useId()
  const [password, setPassword] = useState('')
  // The setup of a first factor counts for this session once it proved the password.
  const [passwordProven, setPasswordProven] = useState(false)
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const status = useQuery({
    queryKey: [...identityKeys.totp(activeTenant ?? null), 'step-up'],
    queryFn: () => totpApi.status(),
    staleTime: 0,
  })
  const who = stepUpPrincipal(principal)

  // The act goes on only once the engine says this same person's session now meets the
  // extra check: the answer is the engine's, never this panel's assumption.
  async function verify() {
    await queryClient.cancelQueries({ queryKey: queryKeys.whoami, exact: true })
    const current = await authApi.whoami()
    if (
      !who ||
      stepUpPrincipal(current) !== who ||
      current?.step_up_satisfied !== true
    ) {
      setError(t('identity:assurance.code.failed'))
      return
    }
    queryClient.setQueryData(queryKeys.whoami, current)
    if (isCurrentRequest && !isCurrentRequest()) return
    onElevated?.()
  }

  // The password first: a factor set up after this session signed in meets the extra
  // check for it only with the password proven (the engine's rule), so holding a
  // session is never enough.
  async function confirmPassword(): Promise<boolean> {
    try {
      await totpApi.confirmPassword({ password })
      setPassword('')
      setPasswordProven(true)
      return true
    } catch (err) {
      setError(
        err instanceof ApiError && err.isLockedOut
          ? t('identity:assurance.code.locked')
          : err instanceof ApiError && err.status === 400
            ? t('identity:assurance.passwordWrong')
            : t('identity:assurance.code.failed'),
      )
      return false
    }
  }

  const passwordField = (
    <Field label={t('identity:assurance.passwordLabel')} htmlFor={passwordId}>
      <Input
        id={passwordId}
        type="password"
        autoComplete="current-password"
        value={password}
        onChange={(e) => setPassword(e.target.value)}
        className="w-64"
      />
    </Field>
  )

  async function submit() {
    setBusy(true)
    setError(null)
    try {
      if (!(await confirmPassword())) return
      await totpApi.stepUp({ code: code.trim() })
      setCode('')
      await verify()
    } catch (err) {
      setError(
        err instanceof ApiError && err.code === 'totp_code_refused'
          ? t('identity:assurance.code.wrong')
          : err instanceof ApiError && err.isLockedOut
            ? t('identity:assurance.code.locked')
            : t('identity:assurance.code.failed'),
      )
    } finally {
      setBusy(false)
    }
  }

  const enrolled = status.data?.enrolled === true
  return (
    <Card
      data-trust-chrome=""
      tone="warn"
      className={cn('text-foreground', className)}
    >
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <ShieldAlert className="size-4 text-warning" />
          {enrolled || status.isPending
            ? t('identity:assurance.code.title')
            : t('identity:assurance.code.setupTitle')}
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {status.isPending ? (
          <Skeleton className="h-16 w-full" />
        ) : enrolled ? (
          <>
            <p className="text-body text-muted-foreground">
              {t('identity:assurance.code.body', { action: act })}
            </p>
            <form
              className="flex flex-col gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                void submit()
              }}
            >
              {passwordField}
              <Field
                label={t('identity:assurance.code.label')}
                htmlFor={codeId}
              >
                <Input
                  id={codeId}
                  autoComplete="one-time-code"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  className="w-64"
                />
              </Field>
              <Button
                type="submit"
                variant="primary"
                className="self-start"
                disabled={busy || !password || code.trim().length < 6}
              >
                {busy
                  ? t('common:privileged.working')
                  : t('identity:assurance.code.confirm')}
              </Button>
            </form>
          </>
        ) : (
          <>
            <p className="text-body text-muted-foreground">
              {t('identity:assurance.code.setupBody', { action: act })}
            </p>
            {passwordProven ? (
              <TOTPSetup
                idPrefix={`step-up-${codeId}`}
                startLabel={t('identity:assurance.code.setupStart')}
                doneLabel={t('identity:assurance.code.continue')}
                onActivated={() =>
                  void queryClient.invalidateQueries({
                    queryKey: identityKeys.totp(null),
                  })
                }
                onDone={() => void verify()}
              />
            ) : (
              <form
                className="flex flex-col gap-2"
                onSubmit={(e) => {
                  e.preventDefault()
                  setBusy(true)
                  setError(null)
                  void confirmPassword().finally(() => setBusy(false))
                }}
              >
                <p className="text-body text-muted-foreground">
                  {t('identity:assurance.code.setupPassword')}
                </p>
                {passwordField}
                <Button
                  type="submit"
                  variant="primary"
                  className="self-start"
                  disabled={busy || !password}
                >
                  {busy
                    ? t('common:privileged.working')
                    : t('identity:assurance.passwordConfirm')}
                </Button>
              </form>
            )}
          </>
        )}
        {error ? (
          <p className="text-body text-danger" role="alert">
            {error}
          </p>
        ) : null}
      </CardContent>
    </Card>
  )
}

type Status =
  | 'idle'
  | 'authenticating'
  | 'registering'
  | 'checking'
  | 'unenrolled'
  | 'registered'
  | 'registrationUnknown'
  | 'authenticationUnknown'
  | 'unreadDecision'
  | 'needsAuthentication'
  | 'pending'
  | 'unsupported'
  | 'failed'
  | 'relyingPartyUnusable'
  | 'sessionExpired'
  | 'verificationFailed'
  | 'cancelled'
  | 'needsPassword'
  | 'passwordConfirmed'
  | 'passwordWrong'

function CeremonyPanel({
  minAal,
  currentAal,
  action,
  className,
  allowEnrollment = false,
  onElevated,
  onUnenrolled,
  isCurrentRequest,
}: PanelProps) {
  const { t } = useTranslation(['identity', 'common'])
  const queryClient = useQueryClient()
  const captureOwner = useStepUpOwner()
  // A first passkey signs in on its own: a session that used no factor registers it
  // with the password proven, typed beside its name.
  const { principal: signedIn } = useAuth()
  const registerNeedsPassword = passkeyNeedsPassword(signedIn?.amr)
  const [status, setStatus] = useState<Status>('idle')
  const [unreadMessage, setUnreadMessage] = useState<string | null>(null)
  const [enrollmentAvailable, setEnrollmentAvailable] = useState(false)
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [proving, setProving] = useState(false)
  const passwordId = useId()
  const authenticateButton = useRef<HTMLButtonElement>(null)
  // THE NOTICE'S OWN POLICY, APPLIED TO THE ACTION IT EXPLAINS. The notice below
  // has always said "passkeys are not available at this address" while the
  // button above it still offered to start one: at http://127.0.0.1:18761 the
  // operator was handed a correct explanation and a contradictory action on one
  // card, and the click it invited is refused by the BROWSER — nothing on the
  // wire, nothing in any log, and a panel reporting a failure that reads like
  // their own doing. Asking the address module — rather than deciding here what
  // a usable address is — keeps ONE policy behind the sentence and the button,
  // and that policy is the host classification the engine's verifier mirrors.
  const addressUnusable = addressCannotBeRelyingParty()
  const addressNoticeId = useId()
  const focusOwner = useRef<StepUpOwner | null>(null)
  useLayoutEffect(() => {
    if (
      ['registered', 'registrationUnknown', 'needsAuthentication'].includes(
        status,
      ) &&
      focusOwner.current?.current() &&
      (!isCurrentRequest || isCurrentRequest())
    ) {
      authenticateButton.current?.focus()
    }
  }, [status, isCurrentRequest])
  const busy =
    status === 'authenticating' ||
    status === 'registering' ||
    status === 'checking'
  const terminal = status === 'sessionExpired'
  const additionalMethods = useOfferedPanels(
    PANEL_EXTENSIONS.identityStepUpMethods ?? [],
  )

  async function verify(owner: StepUpOwner, attempt: StepUpAttempt) {
    // Cancel earlier readers; never join a cached/prior in-flight query as evidence.
    await queryClient.cancelQueries({ queryKey: queryKeys.whoami, exact: true })
    attempt.dispatchGuard()
    const principal = await authApi.whoami(attempt)
    attempt.dispatchGuard()
    if (
      !owner.principal ||
      stepUpPrincipal(principal) !== owner.principal ||
      !Number.isFinite(principal?.aal) ||
      (principal.aal ?? 1) < minAal
    ) {
      setStatus('verificationFailed')
      return
    }
    // A reader might have started during the direct request. Cancel it before publication.
    await queryClient.cancelQueries({ queryKey: queryKeys.whoami, exact: true })
    attempt.dispatchGuard()
    queryClient.setQueryData(queryKeys.whoami, principal)
    attempt.dispatchGuard()
    setStatus('idle')
    onElevated?.()
  }

  function fail(
    err: unknown,
    attempt: StepUpAttempt,
    finalPost: boolean,
    registering: boolean,
  ) {
    if (!attempt.current()) return
    if (err instanceof ApiError && err.isUnauthenticated) {
      setStatus('sessionExpired')
    } else if (isRelyingPartyUnusable(err)) {
      // BEFORE the generic branches, and before the finish-leg "unknown" branch
      // that a 503 would otherwise fall into. This is a deployment state, not an
      // outcome of the ceremony: no attempt at this address can succeed, so
      // "did not complete" and "check the session" are both the wrong advice.
      setStatus('relyingPartyUnusable')
    } else if (registering && err instanceof ApiError && err.status === 400) {
      // The password typed beside the new passkey's name was not the account's.
      setStatus('passwordWrong')
    } else if (
      err instanceof ApiError &&
      err.code === 'password_confirmation_required'
    ) {
      // The passkey was set up after this session signed in: it counts once the
      // session proves the password (the engine's rule).
      setStatus('needsPassword')
    } else if (isNoWebAuthnCredential(err)) {
      // The host decides what this means for the pending act: Add connector's Save drops its
      // retry for good (including after any later additional-method success); every other
      // act keeps it, so it goes on once the passkey registered here is used.
      onUnenrolled?.()
      setEnrollmentAvailable(true)
      setStatus('unenrolled')
    } else if (registering && err instanceof ApiError && err.isStepUpRequired) {
      // Another first registration may have won. This is not permission to enroll again.
      setEnrollmentAvailable(false)
      setStatus('needsAuthentication')
    } else if (err instanceof RegistrationOutcomeUnknown) {
      setEnrollmentAvailable(false)
      setStatus('registrationUnknown')
    } else if (isContractPending(err)) {
      setStatus('pending')
    } else if (err instanceof ApiError && err.isUnreadDecision) {
      setUnreadMessage(err.message || null)
      setStatus('unreadDecision')
    } else if (finalPost && !(err instanceof ApiError && err.status < 500)) {
      setStatus('authenticationUnknown')
    } else if (
      err instanceof DOMException &&
      (err.name === 'NotAllowedError' || err.name === 'AbortError')
    )
      setStatus('cancelled')
    else setStatus('failed')
  }

  async function run(
    method: 'webauthn' | 'register' | 'check' | AdditionalStepUpCeremony,
  ) {
    if (busy || terminal) return
    // The withdrawn action, guarded at the callback and not only at the control:
    // an activation that arrives anyway — programmatically, from a control an
    // assistive technology can still reach, or from a handler captured before
    // the address was read — must not open a ceremony the browser will refuse.
    // Re-read rather than close over the render's value, so this answers for the
    // address the console is on NOW. It withdraws nothing else: additional methods, the session
    // check and every gate below are untouched, and the engine still verifies
    // the origin, the relying party and the step-up on whatever does reach it.
    if (
      (method === 'webauthn' || method === 'register') &&
      addressCannotBeRelyingParty()
    )
      return
    if (method === 'webauthn' && !isWebAuthnSupported()) {
      setStatus('unsupported')
      return
    }
    if (
      method === 'register' &&
      (!enrollmentAvailable || !allowEnrollment || !canEnrollPasskey())
    )
      return
    const owner = captureOwner()
    focusOwner.current = owner
    const attempt = owner.begin(isCurrentRequest)
    let finalPost = false
    let verifying = false
    setUnreadMessage(null)
    setStatus(
      method === 'register'
        ? 'registering'
        : method === 'check'
          ? 'checking'
          : 'authenticating',
    )
    try {
      attempt.dispatchGuard()
      if (method === 'register') {
        await enrollPasskey(
          name.trim() || defaultPasskeyName(t),
          attempt,
          registerNeedsPassword ? password : undefined,
        )
        setPassword('')
        attempt.dispatchGuard()
        setEnrollmentAvailable(false)
        setStatus('registered')
        return
      }
      if (method === 'webauthn') {
        const options = await identityApi.webauthnAuthOptions(attempt)
        attempt.dispatchGuard()
        const credential = (await navigator.credentials.get({
          publicKey: decodeRequestOptions(options.publicKey),
          signal: attempt.signal,
        })) as PublicKeyCredential | null
        attempt.dispatchGuard()
        if (!credential)
          throw new DOMException('Authentication dismissed', 'NotAllowedError')
        const assertion = encodeAssertion(credential)
        finalPost = true
        const result = await identityApi.webauthnAuthenticate(
          assertion,
          attempt,
        )
        attempt.dispatchGuard()
        if (result?.ok !== true)
          throw new InvariantError('authentication_result_unknown')
      } else if (typeof method === 'function') {
        finalPost = true
        const result = await method(attempt)
        attempt.dispatchGuard()
        if (result?.ok !== true)
          throw new InvariantError('authentication_result_unknown')
      }
      finalPost = false
      verifying = true
      await verify(owner, attempt)
      attempt.dispatchGuard()
    } catch (err) {
      if (
        verifying &&
        attempt.current() &&
        !(err instanceof ApiError && err.isUnauthenticated)
      )
        setStatus('verificationFailed')
      else fail(err, attempt, finalPost, method === 'register')
    } finally {
      attempt.retire()
    }
  }

  return (
    <Card
      data-trust-chrome=""
      tone="warn"
      className={cn('text-foreground', className)}
      aria-busy={busy}
    >
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <ShieldAlert className="size-4 text-warning" aria-hidden />
          {t('assurance.stepUpTitle')}
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <p className="text-body text-muted-foreground">
          {t('assurance.stepUpBody', {
            action: t(`assurance.actions.${action}`, {
              defaultValue: t('assurance.actions.generic'),
            }),
            required: aalLabel(minAal, t),
            current: aalLabel(currentAal, t),
          })}
        </p>
        {/* Mounted unconditionally and renders nothing at an address where a
         *  passkey ceremony can run. It sits ABOVE the buttons because the
         *  refusals it names happen in the BROWSER — the request never leaves,
         *  so pressing the button produces a failure with no server-side
         *  explanation anywhere. It changes no gate: the AAL3 rule, the
         *  enrolment ownership and every button below are untouched. */}
        <PasskeyAddressNotice id={addressNoticeId} />
        <div>
          {/* aria-disabled, not `disabled`: the control keeps its place in the
           *  tab order so the explanation it points at is announced to whoever
           *  arrives at it, instead of the action disappearing silently from
           *  under a screen reader. `run` refuses the activation. */}
          <Button
            type="button"
            ref={authenticateButton}
            onClick={() => void run('webauthn')}
            disabled={busy || terminal}
            aria-disabled={addressUnusable || undefined}
            aria-describedby={addressUnusable ? addressNoticeId : undefined}
            className={cn(addressUnusable && 'opacity-50')}
          >
            <Fingerprint className="size-4" aria-hidden />
            {status === 'authenticating'
              ? t('assurance.authenticating')
              : t('assurance.authenticate')}
          </Button>
        </div>
        {additionalMethods.map(({ id, Component }) => (
          <PanelSlot key={id}>
            <Component disabled={busy || terminal} run={run} />
          </PanelSlot>
        ))}
        {allowEnrollment && enrollmentAvailable && (
          <div className="flex flex-col gap-3 rounded-md border p-3">
            <p className="text-body text-muted-foreground">
              {t('assurance.enrollHint')}
            </p>
            {canEnrollPasskey() ? (
              <>
                <label className="flex flex-col gap-1.5 text-body font-medium">
                  {t('assurance.passkeyName')}
                  <Input
                    value={name}
                    onChange={(event) => setName(event.target.value)}
                    placeholder={defaultPasskeyName(t)}
                    disabled={busy || terminal}
                  />
                </label>
                {registerNeedsPassword && (
                  <label className="flex flex-col gap-1.5 text-body font-medium">
                    {t('assurance.passwordLabel')}
                    <Input
                      type="password"
                      autoComplete="current-password"
                      value={password}
                      onChange={(event) => setPassword(event.target.value)}
                      disabled={busy || terminal}
                    />
                  </label>
                )}
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void run('register')}
                  disabled={
                    busy || terminal || (registerNeedsPassword && !password)
                  }
                  aria-disabled={addressUnusable || undefined}
                  aria-describedby={
                    addressUnusable ? addressNoticeId : undefined
                  }
                  className={cn(addressUnusable && 'opacity-50')}
                >
                  {status === 'registering'
                    ? t('login.passkeys.registering')
                    : t('login.passkeys.register')}
                </Button>
              </>
            ) : (
              <p role="alert" className="text-body text-warning">
                {t('assurance.enrollUnsupported')}
              </p>
            )}
          </div>
        )}
        {status === 'needsPassword' && (
          <form
            className="flex flex-col gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              setProving(true)
              void totpApi
                .confirmPassword({ password })
                .then(() => {
                  setPassword('')
                  setStatus('passwordConfirmed')
                  authenticateButton.current?.focus()
                })
                .catch((err: unknown) =>
                  setStatus(
                    err instanceof ApiError && err.status === 400
                      ? 'needsPassword'
                      : 'failed',
                  ),
                )
                .finally(() => setProving(false))
            }}
          >
            <Field label={t('assurance.passwordLabel')} htmlFor={passwordId}>
              <Input
                id={passwordId}
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="w-64"
              />
            </Field>
            <Button
              type="submit"
              variant="primary"
              className="self-start"
              disabled={proving || !password}
            >
              {t('assurance.passwordConfirm')}
            </Button>
          </form>
        )}
        {status === 'pending' && (
          <IdentitySeamNotice what={t('assurance.seamWhat')} />
        )}
        {status !== 'idle' && status !== 'pending' && !busy && (
          <p
            role={status === 'registered' ? 'status' : 'alert'}
            className="text-body text-muted-foreground"
          >
            {status === 'unreadDecision'
              ? unreadMessage || t('assurance.failed')
              : t(
                  `assurance.${status === 'unenrolled' && allowEnrollment ? 'unenrolledInline' : status}`,
                )}
          </p>
        )}
        {(status === 'authenticationUnknown' ||
          status === 'verificationFailed') && (
          <Button
            type="button"
            variant="outline"
            onClick={() => void run('check')}
          >
            {t('assurance.checkSession')}
          </Button>
        )}
        {allowEnrollment && (
          <p className="text-caption text-muted-foreground">
            {t('assurance.cancelHint')}
          </p>
        )}
      </CardContent>
    </Card>
  )
}

export function aalLabel(
  level: number,
  t: (k: string, o?: Record<string, unknown>) => string,
): string {
  if (level >= AAL.HARDWARE) return t('assurance.aal.aal3')
  if (level >= AAL.MFA) return t('assurance.aal.aal2')
  return t('assurance.aal.aal1')
}
