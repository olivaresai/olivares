// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

// dockerSpecHashLabel records a non-sensitive fingerprint of the desired spec
// (image + command + env REFERENCES, never values) on the container, so Plan/Observe
// detect a command/env change — not only an image change — and stay truly idempotent.
const dockerSpecHashLabel = "olivares.ai/spec-hash"

// dockerTenantLabel records the tenant the container belongs to.
const dockerTenantLabel = "olivares.ai/tenant"

// dockerLabel reads one of the two labels above. Versions before 1.0.6 wrote the same
// label under another olivares.* domain: it is read, never written, so the container
// stays the deployment's and its next replacement gets the current label.
func dockerLabel(labels map[string]string, current string) string {
	if v := labels[current]; v != "" {
		return v
	}
	_, want, _ := strings.Cut(current, "/")
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		domain, name, _ := strings.Cut(key, "/")
		if name == want && strings.HasPrefix(domain, "olivares.") && labels[key] != "" {
			return labels[key]
		}
	}
	return ""
}

// errDockerOwnership is returned for a container of another organization.
var errDockerOwnership = fmt.Errorf("%w: the container belongs to another organization, so it is left as it is; use another subject reference", ErrNotOwned)

// errDockerForeign is returned for a container that does not say Olivares AI created it.
var errDockerForeign = fmt.Errorf("%w: this container is not marked as created by Olivares AI", ErrNotOwned)

// dockerSpecHash is a short, non-sensitive fingerprint of the apply spec. It hashes
// the image, command, and the SORTED env-reference locators (never a secret value).
func dockerSpecHash(s dockerApply) string {
	refs := make([]string, 0, len(s.envRefs))
	for _, e := range s.envRefs {
		refs = append(refs, strings.TrimSpace(e.Name)+"="+strings.TrimSpace(e.SecretRef))
	}
	sort.Strings(refs)
	sum := sha256.Sum256([]byte(s.image + "\x00" + s.command + "\x00" + strings.Join(refs, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

// DockerBackend is the imperative backend for the Docker Engine API. Unlike the
// declarative TofuBackend (which shells out to a binary against remote state), this
// backend speaks the Docker daemon's HTTP API directly over its unix socket and
// reconciles a single named container toward Desired.
//
// LEAST PRIVILEGE / CREDENTIALS (docs/SECURITY-HARDENING.md,§4). For the v1 LOCAL unix-socket
// transport the boundary IS the socket permission: membership of the docker group
// (an explicit, audited operator grant) is what lets this process talk to the
// daemon. There is NO bearer token to inject into a unix-socket transport, so the
// minted Credential's MATERIAL is deliberately NOT placed on the wire — the socket
// grant is the privilege. The Credential is still REQUIRED and still gates actuation:
// the Executor mints it deny-closed (no source => no action) and rejects an expired
// one before this backend is ever called. For a REMOTE TCP+TLS daemon (RemoteBaseURL
// set) the minted cred IS used as the API bearer via apiRequest.bearer, and the
// server is pinned with a CA bundle (tlsBearerClient). The v1 focus is the socket.
//
// MINIMAL DATA (docs/SECURITY-HARDENING.md). Every Diff/Result/RealState carries only a kind
// ("container"), the non-sensitive container name as the ref, and a short detail
// (the image, which is non-sensitive). Environment values are passed to the daemon
// ONLY by reference (NAME=<secret-ref>) — the cleartext value is never resolved,
// never placed in the created-container body's cleartext, never logged, and never
// returned in any struct. The reference is what the runtime's own secret mechanism
// (an env file / a swarm secret / a sidecar) later resolves.
type DockerBackend struct {
	cfg    DockerConfig
	client *http.Client
	// baseURL is the placeholder host the unix transport ignores ("http://docker"),
	// or the remote daemon's scheme+host when RemoteBaseURL is configured.
	baseURL string
	// bearerFn yields the per-call API bearer. For the unix socket it returns "" (the
	// socket grant is the boundary); for a remote TLS daemon it returns cred.Token.
	bearerFn func(cred Credential) string
}

// DockerConfig configures the Docker backend (operator-provisioned, no secrets).
type DockerConfig struct {
	// Tenant scopes product-managed workloads by name and ownership label. Empty
	// preserves the existing explicitly provisioned operator backend's naming; one such
	// backend serves every tenant, so ownership then follows each request's Desired.Tenant.
	Tenant string
	// DisableKeepAlives prevents temporary request-owned clients retaining sockets.
	DisableKeepAlives bool
	// SocketPath is the Docker daemon unix socket (default "/var/run/docker.sock").
	// Ignored when RemoteBaseURL is set.
	SocketPath string
	// RemoteBaseURL, when set, points the backend at a REMOTE TCP+TLS daemon
	// (e.g. "https://docker.host:2376"); the minted credential is then used as the
	// API bearer and the server is pinned with RemoteCAPEM. Empty => local socket.
	RemoteBaseURL string
	// RemoteCAPEM pins the remote daemon's TLS server certificate (PEM). Required
	// for a remote daemon unless RemoteInsecure is explicitly set.
	RemoteCAPEM []byte
	// RemoteInsecure disables TLS verification for the remote daemon. Explicit
	// operator opt-in only; never the default.
	RemoteInsecure bool
	// Timeout bounds a single daemon API call (default 30s).
	Timeout time.Duration
}

// NewDockerBackend builds the imperative Docker backend. For the local socket it
// wires a unix-socket HTTP client (the placeholder base URL "http://docker"); for a
// remote daemon it wires a TLS bearer client pinned with the configured CA. A
// remote-config error is deferred to first use so the constructor stays total
// (mirroring how the composition root wires backends without I/O).
func NewDockerBackend(cfg DockerConfig) *DockerBackend {
	if cfg.SocketPath == "" {
		cfg.SocketPath = "/var/run/docker.sock"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	b := &DockerBackend{cfg: cfg}
	if cfg.RemoteBaseURL != "" {
		b.baseURL = strings.TrimRight(cfg.RemoteBaseURL, "/")
		// On a remote daemon the minted, short-lived credential is the API bearer.
		b.bearerFn = func(cred Credential) string { return cred.Token }
		if cl, err := tlsBearerClient(cfg.RemoteCAPEM, cfg.RemoteInsecure, cfg.Timeout); err == nil {
			b.client = cl
		}
		// A nil client (bad CA) surfaces as errDockerNoClient at first use, not panic.
	} else {
		b.baseURL = dockerSocketBaseURL
		// LOCAL socket: the socket permission is the privilege boundary; no token on
		// the wire. The cred is still required/validated by the Executor.
		b.bearerFn = func(Credential) string { return "" }
		b.client = unixHTTPClient(cfg.SocketPath, cfg.Timeout)
		b.client.Transport.(*http.Transport).DisableKeepAlives = cfg.DisableKeepAlives
	}
	return b
}

// dockerSocketBaseURL is the placeholder host for the unix-socket transport; the
// socket carries the connection, the host is ignored (httpclient.go).
const dockerSocketBaseURL = "http://docker"

// dockerKind is the resource class and runtime selector for this backend.
const dockerKind = "docker"

// errDockerNoClient is returned when the remote TLS client could not be built (a bad
// CA bundle); it fails closed rather than acting against an unverified daemon.
var errDockerNoClient = errors.New("executor: docker remote client is not configured (invalid CA bundle?)")

// errDockerName is returned when a Desired has no container name (SubjectRef); the
// backend will not act on an anonymous container.
var errDockerName = errors.New("executor: docker backend requires a container name (Desired.SubjectRef)")

// Kind returns the runtime selector.
func (b *DockerBackend) Kind() string { return dockerKind }

// TestConnection checks the existing daemon transport without reading workloads
// or mutating infrastructure. Daemon response bodies never become diagnostics.
func (b *DockerBackend) TestConnection(ctx context.Context) error {
	if b.client == nil {
		return errDockerNoClient
	}
	code, body, err := doAPI(ctx, b.client, apiRequest{method: http.MethodGet, baseURL: b.baseURL, path: "/_ping"}, 16)
	if err != nil {
		return err
	}
	if code != http.StatusOK || strings.TrimSpace(string(body)) != "OK" {
		return fmt.Errorf("executor: Docker connection test failed (HTTP %d)", code)
	}
	return nil
}

// dockerName derives the managed container name from Desired.SubjectRef.
func (b *DockerBackend) dockerName(d Desired) (string, error) {
	name := strings.TrimSpace(d.SubjectRef)
	if name == "" {
		return "", errDockerName
	}
	if b.cfg.Tenant != "" {
		if d.Tenant != b.cfg.Tenant {
			return "", errDockerOwnership
		}
		digest := sha256.Sum256([]byte(name))
		return b.tenantNamePrefix() + hex.EncodeToString(digest[:16]), nil
	}
	return name, nil
}

func (b *DockerBackend) tenantNamePrefix() string {
	digest := sha256.Sum256([]byte(b.cfg.Tenant))
	return "olivares-" + hex.EncodeToString(digest[:16]) + "-"
}

// dockerContainer is the minimal subset of the daemon's container record this
// backend needs: identity and image (for the drift compare). No env/secret material
// is read or retained.
type dockerContainer struct {
	id       string
	image    string
	state    string
	specHash string // the spec-hash label ("" when Olivares AI did not create the container)
	found    bool
}

// dockerUnmarked refuses a container without one of the labels every container of this
// backend gets, and says what to do about it.
func dockerUnmarked(name, label string) error {
	return fmt.Errorf("%w: %q has no %s label (Olivares AI did not create it), so it is left as it is; remove it on the Docker host yourself and apply again, or use another subject reference", errDockerForeign, name, label)
}

// dockerOwned decides whether spec's organization may plan, change, read or retire a container:
// checkOwner's rule, in the words of a Docker host, where nobody can add the missing label. A
// backend bound to one tenant always wrote it. The operator's shared backend did not before
// 1.0.6, so there a container without it is accepted for a definition that was applied before;
// dockerMayChange still protects one that Olivares AI did not create.
func (b *DockerBackend) dockerOwned(name string, labels map[string]string, spec dockerApply) error {
	tenant := spec.tenant
	if b.cfg.Tenant != "" {
		tenant = b.cfg.Tenant
	}
	switch label := dockerLabel(labels, dockerTenantLabel); {
	case label != "" && label != tenant:
		return errDockerOwnership
	case label != "":
		return nil
	case b.cfg.Tenant != "":
		return dockerUnmarked(name, dockerTenantLabel)
	case spec.appliedBefore:
		return nil
	case dockerLabel(labels, dockerSpecHashLabel) == "":
		return dockerUnmarked(name, dockerSpecHashLabel)
	default:
		return fmt.Errorf("%w: container %q is from before 1.0.6 and does not say for which organization it was created, so it is left as it is; remove it on the Docker host yourself and apply again, or use another subject reference", ErrNotOwned, name)
	}
}

// dockerMayChange refuses to start, replace or remove a container that is not marked as
// ours. The name is the operator's own text, so a container of theirs can carry it.
func dockerMayChange(name string, c dockerContainer) error {
	if c.specHash == "" {
		return dockerUnmarked(name, dockerSpecHashLabel)
	}
	return nil
}

// Plan computes the forward diff for the managed container. READ-ONLY: it lists the
// daemon's containers and compares the named one against Desired.
//
//   - absent          => create (additive)
//   - present, image differs => replace (Destructive: stop+remove+recreate)
//   - present, image matches, not running => update (start it; nothing is removed)
//   - present, image matches, other compute than declared => update (in place)
//   - present, image matches, running => empty Diff (idempotent noop)
//
// A replace or an update of a container Olivares AI did not create is refused.
func (b *DockerBackend) Plan(ctx context.Context, d Desired, cred Credential) (Plan, error) {
	name, err := b.dockerName(d)
	if err != nil {
		return Plan{}, err
	}
	cur, err := b.dockerFind(ctx, name, dockerApplyFor(d), cred)
	if err != nil {
		return Plan{}, err
	}
	item := ChangeItem{Kind: dockerKind, Ref: name, Detail: d.Image}
	note := dockerLeavesOut(d)
	// In sync iff the image matches AND the recorded spec-hash matches. A command/env
	// change moves the spec-hash and is correctly detected as drift.
	spec := dockerApplyFor(d)
	inSync := dockerSpecMatches(cur.image, cur.specHash, spec)
	compute := false // whether the container that stays needs other compute settings
	if cur.found && inSync {
		if compute, err = b.dockerComputeDiffers(ctx, cur, spec.compute, cred); err != nil {
			return Plan{}, err
		}
	}
	if cur.found && (!inSync || !dockerRunning(cur.state) || compute) {
		if err := dockerMayChange(name, cur); err != nil {
			return Plan{}, err
		}
	}
	switch {
	case !cur.found:
		item.Action = "create"
		diff := NewDiff([]ChangeItem{item}, nil, nil, true,
			"reverse by retiring (stop+remove) the created container",
			fmt.Sprintf("create container %q%s", name, note))
		return Plan{Runtime: dockerKind, Intent: IntentApply, Diff: diff, Handle: name, payload: spec}, nil

	case inSync && !dockerRunning(cur.state):
		// The right container, but it is not running: a deployment is up only when its
		// container is. Starting it removes nothing.
		item.Action, item.Detail = "update", dockerStoppedDetail(cur.state)
		diff := NewDiff(nil, []ChangeItem{item}, nil, false,
			"stop the container on the Docker host to undo the start",
			fmt.Sprintf("start container %q (it is %s)%s", name, cur.state, note))
		return Plan{Runtime: dockerKind, Intent: IntentApply, Diff: diff, Handle: name, payload: spec}, nil

	case compute:
		item.Action, item.Detail = "update", spec.compute.String()
		diff := NewDiff(nil, []ChangeItem{item}, nil, false,
			"apply the compute of the prior revision to undo it",
			fmt.Sprintf("set %s on container %q, which keeps running%s", spec.compute, name, note))
		return Plan{Runtime: dockerKind, Intent: IntentApply, Diff: diff, Handle: name, payload: spec}, nil

	case inSync:
		// Already in desired state — idempotent noop.
		return Plan{Runtime: dockerKind, Intent: IntentApply,
			Diff: NewDiff(nil, nil, nil, true, "", fmt.Sprintf("container %q already at desired spec%s", name, note))}, nil

	default:
		// Image drift => replace (stop+remove old, create+start new). Destructive.
		item.Action, item.Destructive = "replace", true
		diff := NewDiff(nil, []ChangeItem{item}, nil, false,
			"replace is not auto-reversible without the prior revision (deploy module revision history)",
			fmt.Sprintf("replace container %q (image or command/env change)%s", name, note))
		return Plan{Runtime: dockerKind, Intent: IntentApply, Diff: diff, Handle: name, payload: spec}, nil
	}
}

// DestroyPlan computes the teardown diff: if the container exists, one delete item
// (always Destructive); if absent, an empty Diff (idempotent — nothing to retire).
func (b *DockerBackend) DestroyPlan(ctx context.Context, d Desired, cred Credential) (Plan, error) {
	name, err := b.dockerName(d)
	if err != nil {
		return Plan{}, err
	}
	cur, err := b.dockerFind(ctx, name, dockerApplyFor(d), cred)
	if err != nil {
		return Plan{}, err
	}
	if !cur.found {
		return Plan{Runtime: dockerKind, Intent: IntentDestroy,
			Diff: NewDiff(nil, nil, nil, true, "", fmt.Sprintf("container %q already absent", name))}, nil
	}
	if err := dockerMayChange(name, cur); err != nil {
		return Plan{}, err
	}
	item := ChangeItem{Action: "delete", Kind: dockerKind, Ref: name, Detail: cur.image, Destructive: true}
	diff := NewDiff(nil, nil, []ChangeItem{item}, false,
		"teardown is not auto-reversible (re-apply the desired spec to recreate)",
		fmt.Sprintf("delete container %q", name))
	return Plan{Runtime: dockerKind, Intent: IntentDestroy, Diff: diff, Handle: name, payload: dockerApplyFor(d)}, nil
}

// Apply executes a SAVED plan (forward or destroy). It re-resolves the container by
// name at apply time (the daemon is the source of truth; the saved Diff says WHAT to
// do, the live lookup says against WHICH id) and is idempotent at every branch.
//
// The Desired image/command/env-references needed to (re)create a container are NOT
// carried in the neutral Plan (minimal data). Apply therefore reconstructs the
// create body from the Diff's single change item: the item's Ref is the name and its
// Detail is the image — both non-sensitive. Env references are re-resolved by the
// caller's seam at create time only when present; this backend never holds secrets.
func (b *DockerBackend) Apply(ctx context.Context, p Plan, cred Credential) (Result, error) {
	if p.Diff.Empty() {
		// An empty plan changes nothing (idempotent).
		return Result{Detail: "no changes to apply"}, nil
	}
	if p.Intent == IntentDestroy {
		return b.applyDestroy(ctx, p, cred)
	}
	return b.applyForward(ctx, p, cred)
}

// applyForward creates or replaces the managed container.
func (b *DockerBackend) applyForward(ctx context.Context, p Plan, cred Credential) (Result, error) {
	name := p.Handle
	if name == "" {
		return Result{}, errDockerName
	}
	item, ok := dockerSoleItem(p.Diff)
	if !ok {
		return Result{}, errors.New("executor: docker apply expects exactly one container change")
	}
	spec := dockerSpecFrom(p, item)
	cur, err := b.dockerFindOwn(ctx, name, p, cred)
	if err != nil {
		return Result{}, err
	}
	switch item.Action {
	case "create":
		if cur.found {
			// Raced: a container appeared at this name AFTER Plan classified an additive
			// "create". If it matches the desired spec this is an idempotent noop.
			if dockerSpecMatches(cur.image, cur.specHash, spec) {
				if err := b.dockerEnsureRunning(ctx, name, cur, cred); err != nil {
					return Result{}, err
				}
				return Result{Applied: p.Diff.Items(), Detail: "container already present at desired image"}, nil
			}
			// Otherwise a stop+remove here would be a DESTRUCTIVE change the blast-radius
			// gate NEVER saw (it gated a "create"). Refuse (fail-closed) and force a fresh
			// plan/gate cycle, which will classify this as a gated "replace" (TOCTOU guard).
			return Result{}, errors.New("executor: docker create conflict — a different container now exists at this name; re-plan so the blast-radius gate sees the replace")
		}
		if err := b.dockerCreateStart(ctx, name, spec, cred); err != nil {
			return Result{}, err
		}
		return Result{Applied: p.Diff.Items(), Detail: p.Diff.Summary}, nil

	case "replace":
		// A "replace" was already classified Destructive and passed the blast-radius
		// gate, so the stop+remove below is authorized.
		if cur.found {
			if dockerSpecMatches(cur.image, cur.specHash, spec) {
				// Drift resolved itself before apply — idempotent noop.
				if err := b.dockerEnsureRunning(ctx, name, cur, cred); err != nil {
					return Result{}, err
				}
				return Result{Applied: p.Diff.Items(), Detail: "container already at desired image"}, nil
			}
			// Nothing pulls an image here, so look before removing: without the new image
			// the create fails, and the workload that was running would already be gone.
			if err := b.dockerImagePresent(ctx, spec.image, cred); err != nil {
				return Result{}, err
			}
			if err := b.dockerStopRemove(ctx, cur, cred); err != nil {
				return Result{}, err
			}
		}
		if err := b.dockerCreateStart(ctx, name, spec, cred); err != nil {
			return Result{}, err
		}
		return Result{Applied: p.Diff.Items(), Detail: p.Diff.Summary}, nil

	case "update":
		// Start the container that is already there, or give it its compute. Anything else at
		// this name by now needs a fresh plan, which the blast-radius gate can judge.
		if !cur.found || !dockerSpecMatches(cur.image, cur.specHash, spec) {
			return Result{}, errors.New("executor: docker start conflict — the container changed since the plan; plan again")
		}
		if err := b.dockerSetCompute(ctx, cur, spec.compute, cred); err != nil {
			return Result{}, err
		}
		if err := b.dockerEnsureRunning(ctx, name, cur, cred); err != nil {
			return Result{}, err
		}
		return Result{Applied: p.Diff.Items(), Detail: p.Diff.Summary}, nil

	default:
		return Result{}, fmt.Errorf("executor: docker apply: unsupported forward action %q", item.Action)
	}
}

// applyDestroy stops and force-removes the managed container; absence is success.
func (b *DockerBackend) applyDestroy(ctx context.Context, p Plan, cred Credential) (Result, error) {
	name := p.Handle
	if name == "" {
		return Result{}, errDockerName
	}
	cur, err := b.dockerFindOwn(ctx, name, p, cred)
	if err != nil {
		return Result{}, err
	}
	if !cur.found {
		// Already gone — idempotent teardown.
		return Result{Applied: p.Diff.Items(), Detail: "container already absent"}, nil
	}
	if err := b.dockerStopRemove(ctx, cur, cred); err != nil {
		return Result{}, err
	}
	return Result{Applied: p.Diff.Items(), Detail: p.Diff.Summary}, nil
}

// Rollback reverses a prior apply. A create rolls back by stop+remove of the created
// container (reversible). A replace/destroy is NOT auto-reversible without the prior
// image revision, which is owned by the deploy module's revision history — the honest
// limitation is reported rather than faking a recovery.
func (b *DockerBackend) Rollback(ctx context.Context, p Plan, cred Credential) (Result, error) {
	if p.Intent == IntentDestroy {
		return Result{}, errors.New("executor: docker destroy is not auto-reversible (re-apply the desired spec to recreate)")
	}
	item, ok := dockerSoleItem(p.Diff)
	if !ok || item.Action != "create" {
		return Result{}, errors.New("executor: docker rollback supports only reversing a create (replace needs the prior image revision)")
	}
	name := p.Handle
	if name == "" {
		return Result{}, errDockerName
	}
	cur, err := b.dockerFindOwn(ctx, name, p, cred)
	if err != nil {
		return Result{}, err
	}
	if !cur.found {
		return Result{Detail: "nothing to roll back (container already absent)"}, nil
	}
	if err := b.dockerStopRemove(ctx, cur, cred); err != nil {
		return Result{}, err
	}
	return Result{Applied: []ChangeItem{{Action: "delete", Kind: dockerKind, Ref: name, Destructive: true}},
		Detail: fmt.Sprintf("rolled back: removed created container %q", name)}, nil
}

// Observe reads the REAL state of the managed container and the desired-vs-real
// drift. It NEVER mutates. A daemon that cannot be reached yields Observable:false (an
// honest gap, never a faked in-sync). A missing container is Observable:true,
// Exists:false with a create-drift item.
func (b *DockerBackend) Observe(ctx context.Context, d Desired, cred Credential) (RealState, error) {
	name, err := b.dockerName(d)
	if err != nil {
		return RealState{}, err
	}
	if b.client == nil {
		return RealState{Observable: false, Detail: "docker client not configured"}, nil
	}
	status, body, err := b.dockerCall(ctx, http.MethodGet, "/containers/"+name+"/json", cred, nil)
	if err != nil {
		// Transport failure (daemon down / socket gone): an honest gap.
		return RealState{Observable: false, Detail: "docker daemon unreachable"}, nil
	}
	switch {
	case status == http.StatusNotFound:
		return RealState{
			Exists: false, Observable: true, InSync: false,
			Drift:  []ChangeItem{{Action: "create", Kind: dockerKind, Ref: name, Detail: d.Image}},
			Detail: fmt.Sprintf("container %q does not exist", name),
		}, nil
	case !ok2xx(status):
		return RealState{Observable: false, Detail: fmt.Sprintf("docker inspect returned status %d", status)}, nil
	}
	var insp struct {
		Config struct {
			Image  string            `json:"Image"`
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		HostConfig dockerCompute `json:"HostConfig"`
		State      struct {
			Status string `json:"Status"`
		} `json:"State"`
	}
	if jerr := json.Unmarshal(body, &insp); jerr != nil {
		return RealState{Observable: false, Detail: "docker inspect response malformed"}, nil
	}
	if err := b.dockerOwned(name, insp.Config.Labels, dockerApplyFor(d)); err != nil {
		return RealState{}, err
	}
	if dockerSpecMatches(insp.Config.Image, dockerLabel(insp.Config.Labels, dockerSpecHashLabel), dockerApplyFor(d)) {
		if !dockerRunning(insp.State.Status) {
			return RealState{Exists: true, Observable: true, InSync: false,
				Drift:  []ChangeItem{{Action: "update", Kind: dockerKind, Ref: name, Detail: dockerStoppedDetail(insp.State.Status)}},
				Detail: fmt.Sprintf("container %q is %s, not running", name, insp.State.Status)}, nil
		}
		if want := dockerComputeFor(d); want.differs(insp.HostConfig) {
			return RealState{Exists: true, Observable: true, InSync: false,
				Drift:  []ChangeItem{{Action: "update", Kind: dockerKind, Ref: name, Detail: want.String()}},
				Detail: fmt.Sprintf("container %q has other compute settings than the deployment declares", name)}, nil
		}
		return RealState{Exists: true, Observable: true, InSync: true,
			Detail: fmt.Sprintf("container %q matches desired spec%s", name, dockerLeavesOut(d))}, nil
	}
	return RealState{
		Exists: true, Observable: true, InSync: false,
		Drift:  []ChangeItem{{Action: "replace", Kind: dockerKind, Ref: name, Detail: d.Image, Destructive: true}},
		Detail: fmt.Sprintf("container %q has drifted from desired (image or command/env)", name),
	}, nil
}

// --- daemon API helpers ----------------------------------------------------------

// dockerCall issues one Docker daemon API call via the frozen doAPI primitive,
// bounded by maxDockerBody. The bearer (for a remote daemon) is set in the
// Authorization header only — never a URL or argv; for the local socket it is empty.
func (b *DockerBackend) dockerCall(ctx context.Context, method, path string, cred Credential, body []byte) (int, []byte, error) {
	if b.client == nil {
		return 0, nil, errDockerNoClient
	}
	req := apiRequest{
		method:  method,
		baseURL: b.baseURL,
		path:    path,
		bearer:  b.bearerFn(cred),
		accept:  "application/json",
	}
	if len(body) > 0 {
		req.body = body
		req.contentType = "application/json"
	}
	return doAPI(ctx, b.client, req, maxDockerBody)
}

// dockerFind lists the daemon's containers and returns the named one (if any). It
// uses GET /containers/json?all=1 with a name filter so stopped containers are seen.
// A container that is not spec's organization's is refused.
func (b *DockerBackend) dockerFind(ctx context.Context, name string, spec dockerApply, cred Credential) (dockerContainer, error) {
	if b.cfg.Tenant != "" && !strings.HasPrefix(name, b.tenantNamePrefix()) {
		return dockerContainer{}, errDockerOwnership
	}
	// The filter is a JSON object: {"name":["<name>"]}. The daemon matches the name
	// as a substring/regex, so we still verify an exact "/<name>" below.
	filter := `{"name":["` + name + `"]}`
	path := "/containers/json?all=1&filters=" + dockerQueryEscape(filter)
	status, body, err := b.dockerCall(ctx, http.MethodGet, path, cred, nil)
	if err != nil {
		return dockerContainer{}, fmt.Errorf("executor: docker list failed: %w", err)
	}
	if !ok2xx(status) {
		return dockerContainer{}, fmt.Errorf("executor: docker list returned status %d", status)
	}
	var list []struct {
		ID     string            `json:"Id"`
		Names  []string          `json:"Names"`
		Image  string            `json:"Image"`
		State  string            `json:"State"`
		Labels map[string]string `json:"Labels"`
	}
	if jerr := json.Unmarshal(body, &list); jerr != nil {
		return dockerContainer{}, errors.New("executor: docker list response malformed")
	}
	want := "/" + name
	for _, c := range list {
		for _, n := range c.Names {
			if n == want {
				if err := b.dockerOwned(name, c.Labels, spec); err != nil {
					return dockerContainer{}, err
				}
				return dockerContainer{id: c.ID, image: c.Image, state: c.State, specHash: dockerLabel(c.Labels, dockerSpecHashLabel), found: true}, nil
			}
		}
	}
	return dockerContainer{found: false}, nil
}

// dockerFindOwn is dockerFind for a saved plan about to change the container: whatever
// holds the name by now must still be the tenant's and created by Olivares AI.
func (b *DockerBackend) dockerFindOwn(ctx context.Context, name string, p Plan, cred Credential) (dockerContainer, error) {
	spec, _ := p.payload.(dockerApply)
	cur, err := b.dockerFind(ctx, name, spec, cred)
	if err == nil && cur.found {
		err = dockerMayChange(name, cur)
	}
	return cur, err
}

// dockerComputeDiffers reports whether the container cur misses compute settings of want. It asks
// the daemon only when the deployment declares some.
func (b *DockerBackend) dockerComputeDiffers(ctx context.Context, cur dockerContainer, want dockerCompute, cred Credential) (bool, error) {
	if want == (dockerCompute{}) {
		return false, nil
	}
	status, body, err := b.dockerCall(ctx, http.MethodGet, "/containers/"+cur.id+"/json", cred, nil)
	if err != nil {
		return false, fmt.Errorf("executor: docker inspect failed: %w", err)
	}
	if !ok2xx(status) {
		return false, fmt.Errorf("executor: docker inspect returned status %d%s", status, dockerReason(body))
	}
	var insp struct {
		HostConfig dockerCompute `json:"HostConfig"`
	}
	if json.Unmarshal(body, &insp) != nil {
		return false, errors.New("executor: docker inspect response malformed")
	}
	return want.differs(insp.HostConfig), nil
}

// dockerSetCompute gives the container cur the compute settings of want, without a restart.
func (b *DockerBackend) dockerSetCompute(ctx context.Context, cur dockerContainer, want dockerCompute, cred Credential) error {
	differs, err := b.dockerComputeDiffers(ctx, cur, want, cred)
	if err != nil || !differs {
		return err
	}
	body, err := json.Marshal(want)
	if err != nil {
		return errors.New("executor: docker update body could not be encoded")
	}
	status, answer, err := b.dockerCall(ctx, http.MethodPost, "/containers/"+cur.id+"/update", cred, body)
	if err != nil {
		return fmt.Errorf("executor: docker update failed: %w", err)
	}
	if !ok2xx(status) {
		return fmt.Errorf("executor: docker update returned status %d%s", status, dockerReason(answer))
	}
	return nil
}

// dockerApply is the backend-specific apply data carried on a docker Plan's payload:
// the image, the optional command override, and the env-by-REFERENCE bindings a
// create/replace needs (the neutral Diff carries none of these). It holds references
// only — never a cleartext secret.
type dockerApply struct {
	image   string
	command string
	envRefs []SecretBinding
	// Who the container belongs to, and whether they applied it before (Desired.AppliedBefore).
	// Not part of dockerSpecHash.
	tenant        string
	appliedBefore bool
	// Workspace / hardening: carried by reference/value (non-sensitive host
	// paths only). Not part of dockerSpecHash (mounts are infra, not drift, in v1).
	mounts         []Mount
	readonlyRootfs bool
	tmpfs          []string
	user           string
	workdir        string
	// compute is not part of dockerSpecHash either: a container that has other settings gets
	// them in place (dockerSetCompute) and is not replaced for them.
	compute dockerCompute
}

// dockerApplyFor builds the apply payload from a Desired (references only).
func dockerApplyFor(d Desired) dockerApply {
	return dockerApply{
		image: d.Image, command: d.Command, envRefs: d.EnvRefs, tenant: d.Tenant, appliedBefore: d.AppliedBefore,
		mounts: d.Mounts, readonlyRootfs: d.ReadonlyRootfs, tmpfs: d.TmpfsMounts,
		user: strings.TrimSpace(d.RunAsUser), workdir: strings.TrimSpace(d.WorkingDir),
		compute: dockerComputeFor(d),
	}
}

// dockerCompute is what a deployment's declared compute is on Docker. They are requests, as on
// Kubernetes, whose kubelet makes the same of them: a share of the CPU and of the memory when the
// host has not enough for everybody, and no limit. 0 is not declared.
type dockerCompute struct {
	CPUShares         int64 `json:"CpuShares,omitempty"`
	MemoryReservation int64 `json:"MemoryReservation,omitempty"`
}

// dockerComputeFor reads d's compute requests. dockerLeavesOut names what this does not read.
func dockerComputeFor(d Desired) dockerCompute {
	var c dockerCompute
	for name, quantity := range kubeRequests(d) {
		n, ok := dockerQuantity(quantity)
		if !ok {
			continue
		}
		// The bounds are Docker's own: it refuses a request outside them.
		switch name {
		case "cpu":
			c.CPUShares = int64(min(max(math.Round(n*1024), 2), 262144))
		case "memory":
			c.MemoryReservation = int64(min(max(n, 6<<20), 1<<62))
		}
	}
	return c
}

// dockerQuantity reads a request that asks for something.
func dockerQuantity(s string) (float64, bool) {
	n, ok := kubeQuantity(s)
	return n, ok && n > 0
}

// differs reports whether a container with the settings have misses one that c declares.
func (c dockerCompute) differs(have dockerCompute) bool {
	return c.CPUShares != 0 && c.CPUShares != have.CPUShares ||
		c.MemoryReservation != 0 && c.MemoryReservation != have.MemoryReservation
}

func (c dockerCompute) String() string {
	var parts []string
	if c.CPUShares != 0 {
		parts = append(parts, fmt.Sprintf("%d CPU shares", c.CPUShares))
	}
	if c.MemoryReservation != 0 {
		parts = append(parts, fmt.Sprintf("a memory reservation of %d bytes", c.MemoryReservation))
	}
	return strings.Join(parts, " and ")
}

// dockerLeavesOut says, for whoever approves or checks a deployment, what Docker does not do of
// what it declares: "" when that is nothing.
func dockerLeavesOut(d Desired) string {
	var out []string
	if d.Replicas > 1 {
		out = append(out, fmt.Sprintf("%d replicas", d.Replicas))
	}
	requests := kubeRequests(d)
	for _, name := range slices.Sorted(maps.Keys(requests)) {
		if _, ok := dockerQuantity(requests[name]); !ok || name != "cpu" && name != "memory" {
			out = append(out, name+" "+requests[name])
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "; a deployment on Docker is one container, so this is left out: " + strings.Join(out, ", ")
}

// dockerSpecFrom recovers the create spec from a saved plan's payload, falling back to
// the (image-only) Diff item when no payload is present (e.g. a hand-built plan).
func dockerSpecFrom(p Plan, item ChangeItem) dockerApply {
	if s, ok := p.payload.(dockerApply); ok {
		if s.image == "" {
			s.image = item.Detail
		}
		return s
	}
	return dockerApply{image: item.Detail}
}

// dockerCreateStart creates a container from the apply spec (command + env passed BY
// REFERENCE only) and starts it. The created-container body references secret env by
// the runtime's native mechanism (NAME=<secret-ref>); no cleartext secret is ever
// placed in the body, logged, or returned.
func (b *DockerBackend) dockerCreateStart(ctx context.Context, name string, spec dockerApply, cred Credential) error {
	cb := dockerCreateBody{Image: spec.image, Labels: map[string]string{dockerSpecHashLabel: dockerSpecHash(spec)}}
	if b.cfg.Tenant != "" {
		cb.Labels[dockerTenantLabel] = b.cfg.Tenant
	} else if spec.tenant != "" {
		cb.Labels[dockerTenantLabel] = spec.tenant
	}
	if c := strings.TrimSpace(spec.command); c != "" {
		cb.Cmd = strings.Fields(c) // v1: whitespace-split argv (non-sensitive override)
	}
	for _, er := range spec.envRefs {
		n, ref := strings.TrimSpace(er.Name), strings.TrimSpace(er.SecretRef)
		if n == "" || ref == "" {
			continue
		}
		cb.Env = append(cb.Env, n+"="+ref) // reference only — the workload resolves it; never a value
	}
	applyDockerHardening(&cb, spec) // workspace bind mounts + read-only rootfs + tmpfs + non-root user
	body, err := json.Marshal(cb)
	if err != nil {
		return errors.New("executor: docker create body could not be encoded")
	}
	status, answer, err := b.dockerCall(ctx, http.MethodPost, "/containers/create?name="+dockerQueryEscape(name), cred, body)
	if err != nil {
		return fmt.Errorf("executor: docker create failed: %w", err)
	}
	if !ok2xx(status) {
		return fmt.Errorf("executor: docker create returned status %d%s", status, dockerReason(answer))
	}
	return b.dockerStart(ctx, name, cred)
}

// dockerStart starts a container by name (the daemon accepts the name as the
// id-or-name path segment).
func (b *DockerBackend) dockerStart(ctx context.Context, name string, cred Credential) error {
	sstatus, answer, err := b.dockerCall(ctx, http.MethodPost, "/containers/"+name+"/start", cred, nil)
	if err != nil {
		return fmt.Errorf("executor: docker start failed: %w", err)
	}
	// 204 = started, 304 = already started (idempotent).
	if !ok2xx(sstatus) && sstatus != http.StatusNotModified {
		return fmt.Errorf("executor: docker start returned status %d%s", sstatus, dockerReason(answer))
	}
	return nil
}

// dockerEnsureRunning starts a container that is there but does not run. A paused one
// is resumed: the daemon refuses to start it.
func (b *DockerBackend) dockerEnsureRunning(ctx context.Context, name string, cur dockerContainer, cred Credential) error {
	if dockerRunning(cur.state) {
		return nil
	}
	if cur.state != "paused" {
		return b.dockerStart(ctx, name, cred)
	}
	status, answer, err := b.dockerCall(ctx, http.MethodPost, "/containers/"+name+"/unpause", cred, nil)
	if err != nil {
		return fmt.Errorf("executor: docker unpause failed: %w", err)
	}
	if !ok2xx(status) {
		return fmt.Errorf("executor: docker unpause returned status %d%s", status, dockerReason(answer))
	}
	return nil
}

// dockerImagePresent refuses when the Docker host says it does not hold the image. Only
// that answer refuses: a socket proxy that keeps the image API closed (403) says nothing
// about the image, and the create that follows still has its say.
func (b *DockerBackend) dockerImagePresent(ctx context.Context, image string, cred Credential) error {
	status, _, err := b.dockerCall(ctx, http.MethodGet, "/images/"+strings.TrimSpace(image)+"/json", cred, nil)
	if err != nil {
		return fmt.Errorf("executor: docker image check failed: %w", err)
	}
	if status == http.StatusNotFound {
		return fmt.Errorf("executor: image %q is not on the Docker host; pull it there and apply again (the current container was left as it is)", image)
	}
	return nil
}

// dockerStopRemove stops then force-removes a container by its id. A stop on an
// already-stopped container (304) is fine; the force delete removes a running one too.
func (b *DockerBackend) dockerStopRemove(ctx context.Context, c dockerContainer, cred Credential) error {
	id := c.id
	if id == "" {
		return errors.New("executor: docker stop/remove requires a resolved container id")
	}
	sstatus, _, err := b.dockerCall(ctx, http.MethodPost, "/containers/"+id+"/stop", cred, nil)
	if err != nil {
		return fmt.Errorf("executor: docker stop failed: %w", err)
	}
	// 204 = stopped, 304 = already stopped, 404 = already gone — all acceptable.
	if !ok2xx(sstatus) && sstatus != http.StatusNotModified && sstatus != http.StatusNotFound {
		return fmt.Errorf("executor: docker stop returned status %d", sstatus)
	}
	dstatus, _, err := b.dockerCall(ctx, http.MethodDelete, "/containers/"+id+"?force=1", cred, nil)
	if err != nil {
		return fmt.Errorf("executor: docker remove failed: %w", err)
	}
	// 204 = removed, 404 = already gone (idempotent).
	if !ok2xx(dstatus) && dstatus != http.StatusNotFound {
		return fmt.Errorf("executor: docker remove returned status %d", dstatus)
	}
	return nil
}

// --- pure helpers ----------------------------------------------------------------

// dockerCreateBody is the minimal Docker create payload. Env, when present, is a
// list of NAME=<secret-ref> REFERENCE strings — never resolved cleartext. The v1
// create reconciles image+name; richer fields (Cmd/Env wiring) are added by the seam
// when it builds the Desired, always by reference.
type dockerCreateBody struct {
	Image      string            `json:"Image"`
	Cmd        []string          `json:"Cmd,omitempty"`
	Env        []string          `json:"Env,omitempty"`
	Labels     map[string]string `json:"Labels,omitempty"`
	User       string            `json:"User,omitempty"`       // non-root identity, e.g. "65532:65532"
	WorkingDir string            `json:"WorkingDir,omitempty"` // container working dir
	HostConfig *dockerHostConfig `json:"HostConfig,omitempty"` // bind mounts + read-only rootfs + tmpfs + compute
}

// dockerHostConfig is the subset of the Docker create HostConfig needs for a
// hardened workspace mount: bind mounts, a read-only root filesystem, and writable
// tmpfs scratch, and the declared compute. It is omitted entirely when none is requested, so a
// pre create body is byte-identical.
type dockerHostConfig struct {
	Binds          []string          `json:"Binds,omitempty"`          // "src:dst" or "src:dst:ro"
	ReadonlyRootfs bool              `json:"ReadonlyRootfs,omitempty"` // mount the rest of the box read-only
	Tmpfs          map[string]string `json:"Tmpfs,omitempty"`          // writable scratch, e.g. {"/tmp": ""}
	dockerCompute
}

// applyDockerHardening populates the create body's mount/hardening fields from the
// apply spec. It is a no-op when the spec carries none of them, so existing
// (workspace-less) deployments produce the exact pre body. The bind sources are
// trusted as already-canonicalized/jailed by the caller (modules/sessions) — this
// layer only renders the Docker payload, it never resolves a path.
func applyDockerHardening(cb *dockerCreateBody, spec dockerApply) {
	cb.User = spec.user
	cb.WorkingDir = spec.workdir
	hc := dockerHostConfig{dockerCompute: spec.compute}
	used := spec.compute != dockerCompute{}
	for _, m := range spec.mounts {
		src, dst := strings.TrimSpace(m.Source), strings.TrimSpace(m.Target)
		if src == "" || dst == "" {
			continue
		}
		bind := src + ":" + dst
		if m.ReadOnly {
			bind += ":ro"
		}
		hc.Binds = append(hc.Binds, bind)
		used = true
	}
	if spec.readonlyRootfs {
		hc.ReadonlyRootfs = true
		used = true
	}
	for _, t := range spec.tmpfs {
		if t = strings.TrimSpace(t); t != "" {
			if hc.Tmpfs == nil {
				hc.Tmpfs = map[string]string{}
			}
			hc.Tmpfs[t] = ""
			used = true
		}
	}
	if used {
		cb.HostConfig = &hc
	}
}

// dockerSoleItem returns the single change item of a one-item Diff (create/replace/
// delete), used by Apply to know what to do against the daemon.
func dockerSoleItem(d Diff) (ChangeItem, bool) {
	items := d.Items()
	if len(items) != 1 {
		return ChangeItem{}, false
	}
	return items[0], true
}

// dockerRunning reports whether a daemon state means the workload is up. A daemon that
// gives no state is taken at its word that the container is there.
func dockerRunning(state string) bool {
	return state == "" || state == "running" || state == "restarting"
}

// dockerStoppedDetail is the short description of a container that must be started.
func dockerStoppedDetail(state string) string {
	return fmt.Sprintf("start the container (it is %s)", state)
}

// dockerReason is the daemon's own sentence for a refused create or start (": why"), so
// the person who applies reads «No such image» and not only a number. One line, bounded;
// a body that is not the daemon's {"message": …} adds nothing.
func dockerReason(body []byte) string {
	var answer struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	msg := []rune(strings.Join(strings.Fields(answer.Message), " "))
	if len(msg) == 0 {
		return ""
	}
	if len(msg) > 300 {
		msg = append(msg[:300], '…')
	}
	return ": " + string(msg)
}

// dockerSpecMatches compares the image and the recorded spec-hash. A container without
// the hash says nothing about its command or environment references, so it matches only a
// spec that asks for neither.
func dockerSpecMatches(image, specHash string, spec dockerApply) bool {
	if !dockerImageMatches(image, spec.image) {
		return false
	}
	if specHash == "" {
		return spec.command == "" && len(spec.envRefs) == 0
	}
	return specHash == dockerSpecHash(spec)
}

// dockerImageMatches compares a desired image ref against the daemon's reported
// image. Docker may report a digest or a tag; an empty desired image matches nothing
// meaningful (treated as a mismatch so the operator notices). The compare is exact on
// the normalized tag form, with a tolerant "implicit :latest" normalization.
func dockerImageMatches(actual, desired string) bool {
	if desired == "" {
		return false
	}
	return dockerNormalizeImage(actual) == dockerNormalizeImage(desired)
}

// dockerNormalizeImage normalizes an image ref for comparison: an untagged,
// undigested ref gets an implicit ":latest" (matching Docker's own default) so
// "nginx" and "nginx:latest" compare equal. A digest ref is left untouched.
func dockerNormalizeImage(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.Contains(ref, "@") {
		return ref // digest-pinned — compare verbatim
	}
	// Find the last path segment to look for a tag colon (avoid a registry-port colon).
	lastSlash := strings.LastIndex(ref, "/")
	seg := ref
	if lastSlash >= 0 {
		seg = ref[lastSlash+1:]
	}
	if !strings.Contains(seg, ":") {
		return ref + ":latest"
	}
	return ref
}

// dockerQueryEscape percent-encodes a query-string value (the Docker API filter
// JSON and the container name) using the stdlib net/url for correctness — keeping a
// thin, backend-prefixed wrapper so call sites read clearly.
func dockerQueryEscape(s string) string { return url.QueryEscape(s) }
