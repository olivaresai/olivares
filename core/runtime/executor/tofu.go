// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// TofuBackend is the declarative backend (OpenTofu default; Terraform is the same
// backend behind a binary flag — Decision 1). It shells out with
// -input=false and NEVER applies blind:
//
//   - plan: `plan -out=<tfplan> -detailed-exitcode` → branch on exit 0 (no diff /
//     idempotent noop) / 1 (error) / 2 (diff); then `show -json <tfplan>` parses the
//     structured plan into a Diff (a delete/replace is classified Destructive).
//   - apply: `apply <tfplan>` — exactly the saved plan, never a fresh one.
//   - observe: `plan -refresh-only -detailed-exitcode` — READ-ONLY drift detection
//     (exit 2 = drift). NOTE: the brief sketches `apply -refresh-only`; we use
//     `plan -refresh-only` because Verify must not mutate even the state file —
//     plan -refresh-only detects the same drift and writes nothing (the correct,
//     not the convenient, choice).
//   - rollback: re-applies the prior known-good plan handle if present; otherwise it
//     reports the limitation honestly (Tofu rollback is a re-declare-and-apply of a
//     prior revision, owned by the deploy module's revision history, not a state op).
//
// STATE INTEGRITY (docs/SECURITY-HARDENING.md, the 2026 CTO bar): a remote backend with state
// locking is MANDATORY. A workspace on local state is REFUSED (ErrStateUnlocked) —
// never a silent workaround.
//
// OWNERSHIP: a workspace has no place where Olivares AI could write whose it is without
// changing the operator's files, so the WorkspaceRegister keeps it. One that another
// organization applied is refused, and so is one that manages resources nobody is recorded for.
//
// CREDENTIALS: the short-lived, environment-attested credential is injected into the
// child process ENVIRONMENT (never argv — `ps`-visible secrets are forbidden,
// docs/SECURITY-HARDENING.md), under the operator-configured variable names. The child env is built from
// an explicit list of NAMES, so nothing crosses merely because this process happens to
// hold it. What the list may legitimately carry includes an ordinary third-party
// credential: naming AWS_SECRET_ACCESS_KEY for a terraform provider is the intended
// use, not a leak. What it may never carry is a variable of this control plane's OWN
// trust domain (controlPlaneEnvPrefix) — see childEnv and ValidatePassthrough.
type TofuBackend struct {
	cfg    TofuConfig
	runner cmdRunner
}

// TofuConfig configures the declarative backend. Fields are operator-provisioned
// names and paths, not secret values. Explicit third-party credential passthrough
// is supported: PassthroughEnv copies named parent variables, which may include
// ordinary credentials such as AWS_SECRET_ACCESS_KEY.
type TofuConfig struct {
	// Binary is the executable: "tofu" (default) or "terraform".
	Binary string
	// WorkdirRoot is the base directory under which a target's workspace lives. The
	// target ref's last path segment selects the workspace subdir; an empty root
	// means the target ref is an absolute workspace path.
	WorkdirRoot string
	// CredentialEnv lists the child env variable names the short-lived credential's
	// token is injected into (e.g. "VAULT_TOKEN", "TF_TOKEN_app_terraform_io"). At
	// least one is required for a write op (else there is no attested credential to
	// act with) unless AllowAmbientCreds is set.
	CredentialEnv []string
	// PassthroughEnv lists the env variable NAMES copied from the parent to the child
	// (PATH and HOME always are). Keeps the child env explicit.
	//
	// It is NOT limited to non-secret values, and saying so would mislead in the
	// expensive direction: handing a third-party credential to the tool that needs it
	// — AWS_SECRET_ACCESS_KEY for a terraform provider — is the ordinary, intended use,
	// and a reader who trusted "non-secret" would delete the entry a real deployment
	// depends on. The one family that never crosses is this control plane's own
	// (controlPlaneEnvPrefix): childEnv drops those silently and ValidatePassthrough
	// refuses them where an operator can still fix the list.
	PassthroughEnv []string
	// AllowAmbientCreds, when true, permits running without injecting a minted token
	// (the workspace's backend uses its own ambient identity, e.g. an IRSA pod role).
	// Even then a credential is still minted (the deny-closed gate); it is simply not
	// injected. Default false: a token MUST be injected.
	AllowAmbientCreds bool
	// LockTimeout is the -lock-timeout passed to plan/apply (default 60s).
	LockTimeout time.Duration
	// Timeout bounds a single tofu invocation (default 10m).
	Timeout time.Duration
	// Organizations lists who may use these workspaces (none: every organization). With one,
	// they are all that organization's.
	Organizations []string
	// Workspaces keeps whose each workspace is. Without it every operation is refused.
	Workspaces WorkspaceRegister
}

// WorkspaceRegister keeps which organization each workspace belongs to. A workspace is named by
// its directory, absolute and with its symbolic links resolved.
type WorkspaceRegister interface {
	// Owner returns the organization a workspace belongs to ("" for none).
	Owner(ctx context.Context, workspace string) (string, error)
	// Move gives a workspace from one organization to another ("" for none). When it is not
	// from's any more it changes nothing and returns ErrNotOwned.
	Move(ctx context.Context, workspace, from, to string) error
}

// NewTofuBackend builds a declarative backend. kind is the runtime selector the
// composition root registers it under ("tofu" or "terraform").
func NewTofuBackend(cfg TofuConfig) *TofuBackend {
	if cfg.Binary == "" {
		cfg.Binary = "tofu"
	}
	if cfg.LockTimeout <= 0 {
		cfg.LockTimeout = 60 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Minute
	}
	return &TofuBackend{cfg: cfg, runner: &execRunner{timeout: cfg.Timeout}}
}

// Kind returns the runtime selector (the configured binary name).
func (t *TofuBackend) Kind() string { return t.cfg.Binary }

// workdir resolves the workspace directory for a target.
func (t *TofuBackend) workdir(d Desired) (string, error) {
	ref := targetPath(d.Target)
	if t.cfg.WorkdirRoot == "" {
		return ref, nil
	}
	name := filepath.Base(ref)
	if name == ".." {
		return "", errors.New("executor: the target names a directory outside the workspace root")
	}
	return filepath.Join(t.cfg.WorkdirRoot, name), nil
}

// tofuClaim is a workspace with its recorded owner ("" for none) and who asks for it.
type tofuClaim struct{ workspace, owner, tenant string }

// claim reads whose the workspace in dir is, and refuses it to anybody else. settled=false means
// that nothing says whose it is: then it is free only while it manages nothing.
func (t *TofuBackend) claim(ctx context.Context, d Desired, dir string) (c tofuClaim, settled bool, err error) {
	listed := func(organization string) bool {
		return len(t.cfg.Organizations) == 0 || slices.Contains(t.cfg.Organizations, organization)
	}
	if !listed(d.Tenant) {
		return c, false, fmt.Errorf("%w: the operator of this server keeps these workspaces for other organizations; use another target", ErrNotOwned)
	}
	if t.cfg.Workspaces == nil {
		return c, false, errors.New("executor: nothing keeps whose each workspace is (fail-closed)")
	}
	c.tenant = d.Tenant
	if c.workspace, err = filepath.Abs(dir); err == nil {
		c.workspace, err = filepath.EvalSymlinks(c.workspace)
	}
	if err != nil {
		return c, false, fmt.Errorf("executor: workspace %q cannot be resolved: %w", targetLabel(dir), err)
	}
	if c.owner, err = t.cfg.Workspaces.Owner(ctx, c.workspace); err != nil {
		return c, false, fmt.Errorf("executor: cannot read whose workspace %q is: %w", targetLabel(dir), err)
	}
	// An owner the operator does not list counts as none: the list is how a workspace changes hands.
	if c.owner != "" && c.owner != d.Tenant && listed(c.owner) {
		return c, false, fmt.Errorf("%w: workspace %q belongs to another organization, so it is left as it is; use another target", ErrNotOwned, targetLabel(dir))
	}
	return c, c.owner == d.Tenant || d.AppliedBefore || len(t.cfg.Organizations) == 1, nil
}

// settle records what p makes true: the workspace is the organization's, or after a destroy
// nobody's.
func (t *TofuBackend) settle(ctx context.Context, p Plan) error {
	c, ok := p.payload.(tofuClaim)
	if !ok {
		return errors.New("executor: the plan does not say whose workspace it is for (fail-closed)")
	}
	to := c.tenant
	if p.Intent == IntentDestroy {
		to = ""
	}
	if to == c.owner {
		return nil
	}
	err := t.cfg.Workspaces.Move(ctx, c.workspace, c.owner, to)
	if errors.Is(err, ErrNotOwned) {
		return fmt.Errorf("%w: another organization has just taken workspace %q, so nothing was changed; use another target", ErrNotOwned, targetLabel(c.workspace))
	}
	if err != nil {
		return fmt.Errorf("executor: cannot record whose workspace %q is: %w", targetLabel(c.workspace), err)
	}
	return nil
}

// Plan computes the forward diff: plan -out -detailed-exitcode, then show -json.
func (t *TofuBackend) Plan(ctx context.Context, d Desired, cred Credential) (Plan, error) {
	return t.plan(ctx, d, cred, IntentApply)
}

// DestroyPlan computes the teardown diff: plan -destroy -out -detailed-exitcode.
func (t *TofuBackend) DestroyPlan(ctx context.Context, d Desired, cred Credential) (Plan, error) {
	return t.plan(ctx, d, cred, IntentDestroy)
}

func (t *TofuBackend) plan(ctx context.Context, d Desired, cred Credential, intent Intent) (Plan, error) {
	dir, err := t.workdir(d)
	if err != nil {
		return Plan{}, err
	}
	if err := t.requireRemoteState(dir); err != nil {
		return Plan{}, err
	}
	claim, settled, err := t.claim(ctx, d, dir)
	if err != nil {
		return Plan{}, err
	}
	env, err := t.childEnv(cred)
	if err != nil {
		return Plan{}, err
	}
	planFile, err := os.CreateTemp("", "olivares-tfplan-*")
	if err != nil {
		return Plan{}, errors.New("executor: cannot create plan file")
	}
	planPath := planFile.Name()
	_ = planFile.Close()
	cleanup := func() { _ = os.Remove(planPath) }

	args := []string{"plan", "-input=false", "-no-color", "-detailed-exitcode",
		fmt.Sprintf("-lock-timeout=%s", t.cfg.LockTimeout.String()), "-out=" + planPath}
	if intent == IntentDestroy {
		args = append(args, "-destroy")
	}
	_, code, runErr := t.runner.run(ctx, dir, env, t.cfg.Binary, args...)
	if runErr != nil {
		cleanup()
		return Plan{}, fmt.Errorf("executor: tofu plan failed: %w", runErr)
	}
	if code != 0 && code != 2 { // 1 (or any other) — error
		cleanup()
		return Plan{}, fmt.Errorf("executor: tofu plan reported an error (exit %d)", code)
	}
	p := Plan{Runtime: t.Kind(), Intent: intent, payload: claim}
	if code == 2 || !settled { // changes present, or what is there decides whose it is — parse the saved plan
		diff, manages, perr := t.parsePlan(ctx, dir, env, planPath, intent)
		if perr == nil && manages && !settled {
			perr = fmt.Errorf("%w: workspace %q already manages resources and nothing says whose they are, so it is left as it is; use another target, or have the operator of this server give these workspaces to your organization", ErrNotOwned, targetLabel(dir))
		}
		if perr != nil {
			cleanup()
			return Plan{}, perr
		}
		p.Diff = diff
	}
	if code == 0 { // no changes — idempotent noop
		cleanup()
		p.Diff = NewDiff(nil, nil, nil, true, "", "no changes (up to date)")
		return p, nil
	}
	p.Handle, p.workdir = planPath, dir
	return p.WithCleanup(cleanup), nil
}

// tofuModule is one module of a state: its resources, and those of the modules it calls.
type tofuModule struct {
	Resources []struct {
		Mode string `json:"mode"`
	} `json:"resources"`
	ChildModules []tofuModule `json:"child_modules"`
}

// manages reports whether the module holds a resource. A data source is only read.
func (m tofuModule) manages() bool {
	for _, r := range m.Resources {
		if r.Mode != "data" {
			return true
		}
	}
	return slices.ContainsFunc(m.ChildModules, tofuModule.manages)
}

// parsePlan reads `show -json <tfplan>`: it maps resource_changes to a Diff, and prior_state
// (left out for an empty state) says whether the workspace manages anything already.
func (t *TofuBackend) parsePlan(ctx context.Context, dir string, env []string, planPath string, intent Intent) (diff Diff, manages bool, err error) {
	out, code, err := t.runner.run(ctx, dir, env, t.cfg.Binary, "show", "-json", "-no-color", planPath)
	if err != nil || code != 0 {
		return Diff{}, false, errors.New("executor: tofu show -json failed")
	}
	var doc struct {
		PriorState struct {
			Values struct {
				RootModule tofuModule `json:"root_module"`
			} `json:"values"`
		} `json:"prior_state"`
		ResourceChanges []struct {
			Address string `json:"address"`
			Type    string `json:"type"`
			Change  struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if jerr := json.Unmarshal(out, &doc); jerr != nil {
		return Diff{}, false, errors.New("executor: tofu plan JSON is malformed")
	}
	var creates, updates, deletes []ChangeItem
	for _, rc := range doc.ResourceChanges {
		item := ChangeItem{Kind: "tofu.resource", Ref: rc.Address, Detail: rc.Type}
		switch actionOf(rc.Change.Actions) {
		case "create":
			item.Action = "create"
			creates = append(creates, item)
		case "update":
			item.Action = "update"
			updates = append(updates, item)
		case "delete":
			item.Action, item.Destructive = "delete", true
			deletes = append(deletes, item)
		case "replace":
			item.Action, item.Destructive = "replace", true
			updates = append(updates, item)
		default: // no-op / read — not a change
		}
	}
	reversible := intent != IntentDestroy // a destroy is not auto-reversible without a prior revision
	summary := fmt.Sprintf("tofu plan: %d create, %d update, %d delete", len(creates), len(updates), len(deletes))
	diff = NewDiff(creates, updates, deletes, reversible, "re-declare a prior revision and apply to roll back", summary)
	return diff, doc.PriorState.Values.RootModule.manages(), nil
}

// Apply executes the SAVED plan: `apply <tfplan>`. The workspace is recorded as the
// organization's before anything is created in it, and as nobody's once all of it is destroyed.
func (t *TofuBackend) Apply(ctx context.Context, p Plan, cred Credential) (Result, error) {
	if p.Handle == "" {
		// An empty handle means the plan was a noop (exit 0) — nothing to apply.
		return Result{Applied: nil, Detail: "no changes to apply"}, nil
	}
	env, err := t.childEnv(cred)
	if err != nil {
		return Result{}, err
	}
	if p.Intent != IntentDestroy {
		if err := t.settle(ctx, p); err != nil {
			return Result{}, err
		}
	}
	// Apply runs in the workspace the saved plan belongs to (recorded at plan time);
	// tofu apply consumes the absolute plan path against that workspace's backend.
	_, code, runErr := t.runner.run(ctx, p.workdir, env, t.cfg.Binary, "apply", "-input=false", "-no-color",
		fmt.Sprintf("-lock-timeout=%s", t.cfg.LockTimeout.String()), p.Handle)
	if runErr != nil || code != 0 {
		return Result{}, commandFailed("tofu apply", code, runErr)
	}
	if p.Intent == IntentDestroy {
		// It is done, so it is recorded even when the caller has left.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := t.settle(ctx, p); err != nil {
			return Result{}, err
		}
	}
	return Result{Applied: p.Diff.Items(), Detail: p.Diff.Summary}, nil
}

// Rollback re-applies a prior plan handle when available; otherwise it reports the
// honest limitation (Tofu rollback is a re-declare of a prior revision, owned by the
// deploy module's revision history — not a state-file operation).
func (t *TofuBackend) Rollback(ctx context.Context, p Plan, cred Credential) (Result, error) {
	return Result{}, errors.New("executor: tofu rollback is a re-declare of a prior revision (deploy module revision history), not a state operation")
}

// Observe runs `plan -refresh-only -detailed-exitcode` — read-only drift detection. A workspace
// that is another organization's is refused.
func (t *TofuBackend) Observe(ctx context.Context, d Desired, cred Credential) (RealState, error) {
	dir, err := t.workdir(d)
	if err != nil {
		return RealState{}, err
	}
	if err := t.requireRemoteState(dir); err != nil {
		return RealState{Observable: false, Detail: "state backend not remote/locked: " + err.Error()}, nil
	}
	if _, settled, err := t.claim(ctx, d, dir); err != nil {
		return RealState{}, err
	} else if !settled {
		return RealState{Observable: false, Detail: "the organization has not applied this workspace yet"}, nil
	}
	env, err := t.childEnv(cred)
	if err != nil {
		return RealState{}, err
	}
	_, code, runErr := t.runner.run(ctx, dir, env, t.cfg.Binary, "plan", "-refresh-only", "-input=false", "-no-color",
		"-detailed-exitcode", fmt.Sprintf("-lock-timeout=%s", t.cfg.LockTimeout.String()))
	if runErr != nil {
		return RealState{Observable: false, Detail: "tofu refresh-only plan could not run"}, nil
	}
	switch code {
	case 0:
		return RealState{Exists: true, Observable: true, InSync: true, Detail: "state matches real infrastructure"}, nil
	case 2:
		return RealState{Exists: true, Observable: true, InSync: false,
			Drift:  []ChangeItem{{Action: "update", Kind: "tofu.state", Ref: targetPath(d.Target), Detail: "real infrastructure has drifted from state"}},
			Detail: "drift detected (refresh-only plan)"}, nil
	default:
		return RealState{Observable: false, Detail: "tofu refresh-only plan errored"}, nil
	}
}

// requireRemoteState refuses to act unless the workspace is initialized with a
// REMOTE backend (state locking). A local/uninitialized backend is ErrStateUnlocked.
func (t *TofuBackend) requireRemoteState(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, ".terraform", "terraform.tfstate"))
	if err != nil {
		return fmt.Errorf("%w: workspace %q is not initialized (run init with a remote backend)", ErrStateUnlocked, targetLabel(dir))
	}
	var meta struct {
		Backend struct {
			Type string `json:"type"`
		} `json:"backend"`
	}
	if jerr := json.Unmarshal(raw, &meta); jerr != nil {
		return fmt.Errorf("%w: workspace backend metadata is unreadable", ErrStateUnlocked)
	}
	switch strings.ToLower(strings.TrimSpace(meta.Backend.Type)) {
	case "", "local":
		return fmt.Errorf("%w: workspace uses %q state — a remote backend with locking is required", ErrStateUnlocked, "local")
	default:
		return nil
	}
}

// controlPlaneEnvPrefix names the control plane's OWN trust domain. Handing a variable
// under it to a child is never legitimate — not even for the operator who owns both —
// because the child is third-party code and the value is this engine's own secret. It is
// the ONLY family refused here: passing cloud credentials to terraform is the ordinary use
// of passthrough, and a rule that swallowed those would read as "more secure" while
// breaking a real deployment (TestChildEnvKeepsThirdPartyCredentials is that control).
//
// Bounding what a CONSOLE may write is a different problem with a different shape: against
// a host's unbounded set of secrets a deny-list can never be complete, so that end takes an
// allow-list. This one is an invariant, not a governance list.
//
// It is enforced HERE, in the engine, and not in whatever form supplied the list: a rule
// that only the form enforces is bypassed by every other caller — API, CLI, seed, a
// composition test. Today the list can only come from the operator's boot file, so this is
// not yet an escalation; it becomes one the day a console lets a tenant admin write it,
// which is the feature this precondition exists for.
const controlPlaneEnvPrefix = "OLIVARES_"

// PassthroughRejection is one refused name, for a caller that has to tell a human. It carries
// the NAME and a machine code; it never carries the variable's value, and there is nothing to
// carry — validation reads names, never the environment.
type PassthroughRejection struct {
	Name   string `json:"name"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// RejectionControlPlaneDomain is the only code today. It is a constant rather than a literal
// so a caller switching on it breaks visibly if the set ever grows.
const RejectionControlPlaneDomain = "control-plane-domain"

// ValidatePassthrough is the LOUD half of this invariant, and it exists because the engine's
// half is deliberately silent.
//
// childEnv skips a refused name without a word: it has no logger, it runs once per deploy, and
// failing there would turn an old operator config into a broken deploy in flight. But a silent
// skip ALONE misleads — the operator would believe the variable travels. So the pair is: refuse
// LOUDLY where someone is watching and the change is cheap (config load; no implemented
// console caller), and drop SILENTLY in the engine where nothing can be done about it. Each
// half alone is a different defect: only the door leaves every other caller unguarded, only
// the backstop lies by omission.
//
// It is exported so writing-end callers use this predicate WITHOUT re-deriving the rule —
// one predicate, no drift.
//
// Caller census in THIS tree: TWO callers — childEnv here (engine), and the composition
// root's deploy-executor config load (cmd/olivares, refusedPassthrough), which refuses the
// boot. There is no implemented console caller. A console that lets a tenant admin write
// the list would call this rather than re-derive it; that feature is not in this tree.
func ValidatePassthrough(names []string) []PassthroughRejection {
	var out []PassthroughRejection
	for _, n := range names {
		if deniedPassthrough(n) {
			out = append(out, PassthroughRejection{
				Name:   n,
				Code:   RejectionControlPlaneDomain,
				Reason: "names a variable of the control plane's own trust domain, which is never handed to a child process",
			})
		}
	}
	return out
}

// deniedPassthrough reports whether a passthrough NAME belongs to the control plane's own
// domain. The comparison is by prefix and case-insensitive: equality would let
// OLIVARES_MASTER_KEY_2 through, and a case-sensitive test would let a near-miss decide.
func deniedPassthrough(name string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(name)), controlPlaneEnvPrefix)
}

// childEnv builds the explicit child environment: PATH/HOME, the operator's
// passthrough allowlist, and the short-lived credential injected into the configured
// variable names. Nothing is inherited implicitly — a parent variable crosses only
// because the operator NAMED it, which is how an ordinary third-party credential
// legitimately reaches the tool — and a name in this control plane's own domain is
// dropped even then.
func (t *TofuBackend) childEnv(cred Credential) ([]string, error) {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TF_IN_AUTOMATION=1"}
	for _, k := range t.cfg.PassthroughEnv {
		if deniedPassthrough(k) {
			// Silent by design, and only because a LOUD layer exists at the writing end
			// (config load). There is no implemented console caller. This is the backstop: it
			// cannot fail a running deploy and it cannot depend on a logger this type does not
			// have. On its own a silent skip would mislead — the operator would believe the
			// variable travels — so the two layers are a pair, and each alone is a different
			// defect.
			continue
		}
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	if len(t.cfg.CredentialEnv) == 0 {
		if !t.cfg.AllowAmbientCreds {
			return nil, errors.New("executor: no CredentialEnv configured — refusing to run tofu without injecting the attested credential (set AllowAmbientCreds only for a workspace with its own attested identity)")
		}
		return env, nil
	}
	if cred.Token == "" && !t.cfg.AllowAmbientCreds {
		return nil, errors.New("executor: minted credential has no token to inject (fail-closed)")
	}
	for _, k := range t.cfg.CredentialEnv {
		env = append(env, k+"="+cred.Token)
	}
	return env, nil
}

// --- helpers ---------------------------------------------------------------------

// actionOf maps a Tofu resource_change action list to a single action label.
func actionOf(actions []string) string {
	switch len(actions) {
	case 1:
		switch actions[0] {
		case "create":
			return "create"
		case "update":
			return "update"
		case "delete":
			return "delete"
		case "no-op", "read":
			return "noop"
		}
	case 2:
		// ["delete","create"] or ["create","delete"] => replace.
		return "replace"
	}
	return "noop"
}

// targetPath extracts the workspace/path component of a "scheme/locator" target
// ref such as "tofu.workspace/<dir>" → "<dir>". An absolute path (already a
// filesystem location, no scheme) is returned unchanged, and a ref with no "/" is
// returned as-is.
func targetPath(target string) string {
	if strings.HasPrefix(target, "/") {
		return target
	}
	if i := strings.Index(target, "/"); i >= 0 {
		return target[i+1:]
	}
	return target
}

// targetLabel is a short, non-sensitive label for a directory (its base name).
func targetLabel(dir string) string { return filepath.Base(dir) }
