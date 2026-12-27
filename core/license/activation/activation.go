// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package activation is the client of the license service's activation routes
// (`/connect/v2/activate`, `/connect/v2/refresh`, `/connect/v2/deactivate`): one key in, one signed license
// out. The license it returns is the existing signed format (core/license), verified on this server
// with the key the build embeds, so nothing the service says is trusted until it verifies.
//
// Only the service's signed final refusal of a renewal stops paid work: a 403 whose JSON body
// carries one of the refusal codes in refreshRefusals together with a valid Ed25519 refusal_proof
// (`orf2.`). A network failure, a timeout, a 5xx, a proxy's or a firewall's page (HTML, an empty
// body) is "unreachable"; any other answer, JSON included (a proxy's JSON, a rate limit, a code
// this version does not know), is "unexpected". In both cases a server keeps the license it holds
// and tries again.
package activation

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/license"
)

// DefaultBaseURL is the production license service.
const DefaultBaseURL = "https://licenses.olivares.ai"

// ErrProductionInTest: a test binary asked the production license service. Nothing was sent.
var ErrProductionInTest = errors.New("a test reached for the production license service (" + DefaultBaseURL +
	"); nothing was sent: give the test its own service, a stand-in such as cmd/olivares/internal/activationtest, with t.Setenv(\"" +
	EnvBaseURL + "\", <its URL>) or the getenv the code under test reads")

// ProductionRefused reports whether a request to base would be refused before any connection:
// base is the production license service and this process is a test binary. A test binary is one
// whose flag set holds -test.v, which only the standard library's testing.Init registers, and no
// package of the olivares binary imports testing (scripts/check-binary-testing-imports.py): in a
// release binary this is always false and the production default is dialed as before.
func ProductionRefused(base string) bool {
	if flag.Lookup("test.v") == nil {
		return false
	}
	u, err := url.Parse(base)
	prod, _ := url.Parse(DefaultBaseURL)
	return err == nil && strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), strings.TrimSuffix(prod.Hostname(), "."))
}

// EnvBaseURL names another license service (a sandbox or a test stand-in). Whatever it names, a
// license still has to verify against this build's key and the package channel's key is the one
// this build embeds, so the variable moves where the client asks, never what it trusts.
const EnvBaseURL = "OLIVARES_LICENSE_SERVICE"

// BaseURL is the service this process talks to: $OLIVARES_LICENSE_SERVICE, else production. It
// must be https, except a loopback http address used by tests.
func BaseURL(getenv func(string) string) (string, error) {
	raw := strings.TrimSpace(getenv(EnvBaseURL))
	if raw == "" {
		return DefaultBaseURL, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%s=%q is not a service address such as %s", EnvBaseURL, raw, DefaultBaseURL)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && license.LoopbackHTTPHost(u.Hostname()):
	default:
		return "", fmt.Errorf("%s=%q must be an https address (plain http is accepted only for a loopback address, 127.0.0.0/8 or ::1, never a name)", EnvBaseURL, raw)
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// PackageCredential is the HTTP Basic credential of the private package channel.
type PackageCredential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Valid reports a credential apt, dnf and zypper can carry: both parts present, no white space or
// control characters (apt's auth.conf and the repo files are line and space separated).
func (c PackageCredential) Valid() bool {
	ok := func(s string) bool {
		if s == "" || len(s) > 8192 {
			return false
		}
		for _, r := range s {
			if r <= ' ' || r == 0x7f || r == '#' {
				return false
			}
		}
		return true
	}
	return ok(c.Username) && ok(c.Password)
}

// ActivateRequest is the body of POST /connect/v2/activate.
type ActivateRequest struct {
	Key         string `json:"key"`
	Fingerprint string `json:"fingerprint"`
	Hostname    string `json:"hostname"`
	Version     string `json:"version"`
	Transfer    bool   `json:"transfer,omitempty"`
}

// Activation is the 200 answer of /connect/v2/activate.
type Activation struct {
	License           string            `json:"license"`
	InstanceID        string            `json:"instance_id"`
	Edition           string            `json:"edition"`
	RefreshAfter      time.Time         `json:"refresh_after"`
	PackageCredential PackageCredential `json:"package_credential"`
	// RefreshToken is the server-scoped token (ort_<64 hex>) accepted ONLY on /connect/v2/refresh.
	RefreshToken string `json:"refresh_token,omitempty"`
	// PaidThrough is the end of the paid term, when the service reports it. The license itself
	// ends with its lease (72 hours), so its own dates are never the term's end. Display only.
	PaidThrough time.Time `json:"paid_through,omitzero"`
}

// RefreshRequest is the body of POST /connect/v2/refresh. Either RefreshToken or Key is supplied.
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token,omitempty"`
	Key          string `json:"key,omitempty"`
	InstanceID   string `json:"instance_id"`
	Fingerprint  string `json:"fingerprint"`
}

// Refreshed is the 200 answer of /connect/v2/refresh. PackageCredential is optional: when the
// service sends none, the channel keeps the credential it has.
type Refreshed struct {
	License           string             `json:"license"`
	RefreshAfter      time.Time          `json:"refresh_after"`
	PackageCredential *PackageCredential `json:"package_credential,omitempty"`
	// PaidThrough is as in Activation.
	PaidThrough time.Time `json:"paid_through,omitzero"`
	// RefreshToken is a rotated refresh token, if the service sends one with a renewal (it does
	// not today): stored before anything else is decided, like an activation's.
	RefreshToken string `json:"refresh_token,omitempty"`
}

// DeactivateRequest is the body of POST /connect/v2/deactivate.
type DeactivateRequest struct {
	Key        string `json:"key"`
	InstanceID string `json:"instance_id"`
}

// The service's answers that are not a license.
var (
	// ErrInvalidKey: 403 invalid_key. The key is not one of ours, or no longer active.
	ErrInvalidKey = errors.New("invalid_key")
	// ErrActivationLimit: 409 activation_limit. The key is active on another server.
	ErrActivationLimit = errors.New("activation_limit")
	// ErrTransferLimit: 429 transfer_limit. Too many transfers in 30 days.
	ErrTransferLimit = errors.New("transfer_limit")
	// ErrUnreachable: no answer of the service (network, timeout, 5xx, a page that is not ours).
	ErrUnreachable = errors.New("unreachable")
	// ErrBadRequest: 400 bad_request. The service judged the request malformed (a key that does
	// not have a key's shape, for example). Nothing changed on the service.
	ErrBadRequest = errors.New("bad_request")
	// ErrUnexpectedAnswer: a JSON answer whose status and code are not one the service gives on
	// that route (a proxy's or a firewall's JSON, a rate limit, a code newer than this version).
	// Nothing is concluded from it.
	ErrUnexpectedAnswer = errors.New("unexpected_answer")
)

// refreshRefusals are the license service's final refusals of /connect/v2/refresh (a 403 whose
// "error" is the code), with what the owner of the server does next. They are the only answers
// that end a key activation on a server: the codes the service's refresh route answers with 403.
var refreshRefusals = map[string]string{
	"invalid_credential":   "The license service no longer recognizes this server's activation. Activate it again with `sudo olivares activate`.",
	"fingerprint_mismatch": "This server is not the machine the license was activated on (its machine id changed). Activate it here with `sudo olivares activate --transfer`.",
	"license_inactive":     "The subscription is no longer active (its term ended, or it was refunded or revoked). Check it in the customer portal, then run `sudo olivares activate`.",
	"instance_deactivated": "This server's activation was released or moved to another server. To use the license here again, run `sudo olivares activate` (with `--transfer` if another server holds it).",
}

// IsFinalRefusal reports whether code is one of the service's final refusals of a renewal.
func IsFinalRefusal(code string) bool {
	_, ok := refreshRefusals[code]
	return ok
}

// RefusalNextStep is what the owner of the server does after the final refusal code: empty for a
// code that is not one.
func RefusalNextStep(code string) string { return refreshRefusals[code] }

// Refused is the service's final refusal of a renewal (403 with one of refreshRefusals): once
// its Ed25519 refusal proof verifies, the key activation ends on this server and paid work stops.
type Refused struct {
	Reason  string
	Message string
	Proof   string
}

func (r *Refused) Error() string {
	if r.Message != "" {
		return "the license service refused the renewal (" + r.Reason + "): " + r.Message
	}
	return "the license service refused the renewal (" + r.Reason + ")"
}

// ActiveServer identifies the server currently holding a license when /connect/v2/activate returns
// 409 activation_limit. Every field is sanitized as untrusted text (control and format characters
// dropped, length bounded).
type ActiveServer struct {
	Name     string
	BoundAt  string
	LastSeen string
}

// ServiceError carries the service's own message with one of the sentinel errors above.
type ServiceError struct {
	Kind         error
	Status       int
	Code         string
	Message      string
	Cause        error         // for ErrUnreachable: what failed
	ActiveServer *ActiveServer // for ErrActivationLimit, when the service named the holder
}

func (e *ServiceError) Error() string {
	switch {
	case e.Kind == ErrUnexpectedAnswer || e.Kind == ErrBadRequest:
		s := fmt.Sprintf("the license service answered %d %s", e.Status, e.Code)
		if e.Message != "" {
			s += ": " + e.Message
		}
		return s
	case e.Message != "":
		return e.Message
	case e.Cause != nil:
		return e.Cause.Error()
	case e.Status != 0:
		return fmt.Sprintf("the license service answered %d %s", e.Status, e.Code)
	}
	return e.Kind.Error()
}

func (e *ServiceError) Unwrap() error { return e.Kind }

// Sent reports whether a request that failed with err may have reached the license service: false
// only when it never left this server (it could not be built, the service's name did not resolve,
// or no connection to the service or to its proxy was made).
func Sent(err error) bool {
	var se *ServiceError
	if !errors.As(err, &se) {
		return false
	}
	if se.Kind != ErrUnreachable || se.Status != 0 || se.Cause == nil {
		return true
	}
	var dns *net.DNSError
	if errors.As(se.Cause, &dns) {
		return false
	}
	var op *net.OpError
	return !errors.As(se.Cause, &op) || (op.Op != "dial" && op.Op != "proxyconnect")
}

// Client talks to one license service.
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
}

const defaultActivationHTTPTimeout = 30 * time.Second

var defaultActivationTransport = airgap.GuardTransport(&http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          10,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: time.Second,
})

func refuseActivationRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

var defaultActivationHTTPClient = newDefaultActivationHTTPClient()

func newDefaultActivationHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       defaultActivationHTTPTimeout,
		Transport:     defaultActivationTransport,
		CheckRedirect: refuseActivationRedirect,
	}
}

// NewClient is a client of base with a 30-second timeout per request.
func NewClient(base, version string) *Client {
	return &Client{BaseURL: base, HTTP: newDefaultActivationHTTPClient(), UserAgent: "olivares/" + version}
}

// Activate asks for the license of key on this server.
func (c *Client) Activate(ctx context.Context, req ActivateRequest) (Activation, error) {
	var a Activation
	if err := c.post(ctx, "/connect/v2/activate", req, &a); err != nil {
		return Activation{}, err
	}
	if a.License == "" || a.InstanceID == "" || !a.PackageCredential.Valid() {
		return Activation{}, &ServiceError{Kind: ErrUnreachable, Cause: errors.New("the license service's answer lacks the license, the instance or the package credential")}
	}
	return a, nil
}

// Refresh asks for a fresh license of an activated instance.
func (c *Client) Refresh(ctx context.Context, req RefreshRequest) (Refreshed, error) {
	var r Refreshed
	if err := c.post(ctx, "/connect/v2/refresh", req, &r); err != nil {
		return Refreshed{}, err
	}
	if r.License == "" || (r.PackageCredential != nil && !r.PackageCredential.Valid()) {
		return Refreshed{}, &ServiceError{Kind: ErrUnreachable, Cause: errors.New("the license service's refresh answer lacks a usable license")}
	}
	return r, nil
}

// Deactivate frees the activation of an instance.
func (c *Client) Deactivate(ctx context.Context, req DeactivateRequest) error {
	return c.post(ctx, "/connect/v2/deactivate", req, nil)
}

// errorBody is the service's JSON error.
type errorBody struct {
	Error                string `json:"error"`
	Reason               string `json:"reason"`
	Message              string `json:"message"`
	RefusalProof         string `json:"refusal_proof"`
	ActiveServer         string `json:"active_server"`
	ActiveServerBoundAt  string `json:"active_server_bound_at"`
	ActiveServerLastSeen string `json:"active_server_last_seen"`
}

const maxAnswer = 1 << 20

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	if ProductionRefused(c.BaseURL) {
		// Said on stderr too, so that a test that swallows the error is still found (go test -v).
		fmt.Fprintln(os.Stderr, "olivares-license-guard: "+ErrProductionInTest.Error())
		return ErrProductionInTest
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	hc := c.HTTP
	if hc == nil {
		hc = defaultActivationHTTPClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return &ServiceError{Kind: ErrUnreachable, Cause: redactKey(err, body)}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return &ServiceError{Kind: ErrUnreachable, Status: resp.StatusCode, Cause: err}
	}
	isJSON := false
	if mt, _, perr := mime.ParseMediaType(resp.Header.Get("Content-Type")); perr == nil && mt == "application/json" {
		isJSON = true
	}
	if resp.StatusCode == http.StatusOK {
		if out == nil {
			return nil
		}
		if !isJSON || json.Unmarshal(data, out) != nil {
			return &ServiceError{Kind: ErrUnreachable, Status: resp.StatusCode, Cause: errors.New("the license service's answer is not its JSON")}
		}
		return nil
	}
	var eb errorBody
	if !isJSON || json.Unmarshal(data, &eb) != nil || (eb.Error == "" && eb.Reason == "") {
		// Not the service speaking: a proxy, a firewall's challenge, an outage page.
		return &ServiceError{Kind: ErrUnreachable, Status: resp.StatusCode, Cause: fmt.Errorf("the license service answered %d without its JSON", resp.StatusCode)}
	}
	code := eb.Error
	if code == "" {
		code = eb.Reason
	}
	code, msg := printable(code, 64), printable(eb.Message, 300)
	status := resp.StatusCode
	known := func(want int, wantCode string) bool {
		return status == want && eb.Error == wantCode
	}
	switch {
	case status >= 500:
		// The service's own "try later" (503 upstream_unavailable) or something in front of it.
		return &ServiceError{Kind: ErrUnreachable, Status: status, Code: code, Message: msg}
	case known(http.StatusBadRequest, "bad_request"):
		return &ServiceError{Kind: ErrBadRequest, Status: status, Code: code, Message: msg}
	case path == "/connect/v2/refresh" && status == http.StatusForbidden && IsFinalRefusal(eb.Error) &&
		(eb.Reason == "" || eb.Reason == eb.Error):
		return &Refused{Reason: eb.Error, Message: msg, Proof: eb.RefusalProof}
	case path != "/connect/v2/refresh" && known(http.StatusForbidden, "invalid_key"):
		return &ServiceError{Kind: ErrInvalidKey, Status: status, Code: code, Message: msg}
	case path == "/connect/v2/activate" && known(http.StatusConflict, "activation_limit"):
		se := &ServiceError{Kind: ErrActivationLimit, Status: status, Code: code, Message: msg}
		name := strings.TrimSpace(printable(eb.ActiveServer, 128))
		boundAt := strings.TrimSpace(printable(eb.ActiveServerBoundAt, 64))
		lastSeen := strings.TrimSpace(printable(eb.ActiveServerLastSeen, 64))
		if name != "" || boundAt != "" || lastSeen != "" {
			se.ActiveServer = &ActiveServer{Name: name, BoundAt: boundAt, LastSeen: lastSeen}
		}
		return se
	case path == "/connect/v2/activate" && known(http.StatusTooManyRequests, "transfer_limit"):
		return &ServiceError{Kind: ErrTransferLimit, Status: status, Code: code, Message: msg}
	}
	return &ServiceError{Kind: ErrUnexpectedAnswer, Status: status, Code: code, Message: msg}
}

// printable is s with control characters dropped and cut to n runes: an answer's text reaches a
// terminal and a log.
func printable(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if n == 0 {
			b.WriteString("…")
			break
		}
		if r < ' ' || r == 0x7f || (r >= 0x80 && r < 0xa0) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
		n--
	}
	return b.String()
}

// redactKey keeps the key out of a transport error (an error can quote a URL, never the body, but
// the rule is cheap to keep: the key is never printed).
func redactKey(err error, body any) error {
	var secrets []string
	switch b := body.(type) {
	case ActivateRequest:
		if b.Key != "" {
			secrets = append(secrets, b.Key)
		}
	case RefreshRequest:
		if b.Key != "" {
			secrets = append(secrets, b.Key)
		}
		if b.RefreshToken != "" {
			secrets = append(secrets, b.RefreshToken)
		}
	case DeactivateRequest:
		if b.Key != "" {
			secrets = append(secrets, b.Key)
		}
	}
	msg := err.Error()
	changed := false
	for _, s := range secrets {
		if strings.Contains(msg, s) {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
			changed = true
		}
	}
	if !changed {
		return err
	}
	return errors.New(msg)
}

// fingerprintApp is this product's application id for the machine id (systemd's
// sd_id128_get_machine_app_specific method: the machine id itself is never sent).
var fingerprintApp = []byte("olivares.ai/activation/v1")

// machineIDFiles are where systemd and D-Bus keep the machine id.
var machineIDFiles = []string{"/etc/machine-id", "/var/lib/dbus/machine-id"}

// SetTestMachineIDFiles replaces machineIDFiles for tests (e.g. simulating a container without
// /etc/machine-id) and returns a restore function. Panics outside a go test binary.
func SetTestMachineIDFiles(paths []string) func() {
	if flag.Lookup("test.v") == nil {
		panic("activation.SetTestMachineIDFiles is test-only")
	}
	prev := machineIDFiles
	machineIDFiles = paths
	return func() { machineIDFiles = prev }
}

// Fingerprint is this server's stable identity for the license service: an HMAC-SHA256 of this
// product's application id keyed by the machine id, so the service never sees the machine id and
// another product cannot correlate it. A host without a machine id (a container) uses fallback, an
// identity the caller keeps in its data directory.
func Fingerprint(fallback func() (string, error)) (string, error) {
	for _, path := range machineIDFiles {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		id := strings.TrimSpace(string(b))
		raw, err := hex.DecodeString(id)
		if err != nil || len(raw) != 16 || id == strings.Repeat("0", 32) {
			continue
		}
		return FingerprintOf(raw), nil
	}
	if fallback == nil {
		return "", errors.New("this server has no machine id (/etc/machine-id): create one with `systemd-machine-id-setup`")
	}
	return fallback()
}

// FingerprintOf is the fingerprint of one 16-byte machine id.
func FingerprintOf(machineID []byte) string {
	m := hmac.New(sha256.New, machineID)
	m.Write(fingerprintApp)
	return hex.EncodeToString(m.Sum(nil))
}

// ServerID names a server on disk and in a backup, from the fingerprint the license service knows
// it by: hashed again under a label of its own, so that neither repeats the fingerprint.
func ServerID(fingerprint string) string {
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("olivares.dr.license-server.v1\x00" + fingerprint))
	return hex.EncodeToString(sum[:])
}

// KeyShape reports whether s looks like a license key worth sending: printable, no spaces, of a
// sane length. It catches a paste of the wrong thing (a license file, a sentence) before any call.
func KeyShape(s string) bool {
	if len(s) < 8 || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}
