// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package activation is the client of the license service's activation routes
// (`/connect/v2/activate`, `/connect/v2/refresh`, `/connect/v2/deactivate`): one key in, one signed license
// out. The license it returns is the existing signed format (core/license), verified on this server
// with the key the build embeds, so nothing the service says is trusted until it verifies.
//
// Only an explicit answer of the service stops paid work: a 403 with the service's JSON body. A
// network failure, a timeout, a 5xx, a proxy's or a firewall's page (HTML, an empty body) is
// "unreachable", and a server keeps the license it holds.
package activation

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultBaseURL is the production license service.
const DefaultBaseURL = "https://licenses.olivares.ai"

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
	case u.Scheme == "http" && isLoopback(u.Hostname()):
	default:
		return "", fmt.Errorf("%s=%q must be an https address", EnvBaseURL, raw)
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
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
)

// Refused is the service's explicit refusal on refresh (403 with a reason): paid work stops.
type Refused struct{ Reason, Message string }

func (r *Refused) Error() string {
	if r.Message != "" {
		return "the license service refused: " + r.Reason + ": " + r.Message
	}
	return "the license service refused: " + r.Reason
}

// ServiceError carries the service's own message with one of the sentinel errors above.
type ServiceError struct {
	Kind    error
	Status  int
	Code    string
	Message string
	Cause   error // for ErrUnreachable: what failed
}

func (e *ServiceError) Error() string {
	switch {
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

// Client talks to one license service.
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
}

// NewClient is a client of base with a 30-second timeout per request.
func NewClient(base, version string) *Client {
	return &Client{BaseURL: base, HTTP: &http.Client{Timeout: 30 * time.Second}, UserAgent: "olivares/" + version}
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
	Error   string `json:"error"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

const maxAnswer = 1 << 20

func (c *Client) post(ctx context.Context, path string, body, out any) error {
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
		hc = http.DefaultClient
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
	switch {
	case resp.StatusCode == http.StatusForbidden && path == "/connect/v2/refresh":
		return &Refused{Reason: code, Message: eb.Message}
	case resp.StatusCode == http.StatusForbidden:
		return &ServiceError{Kind: ErrInvalidKey, Status: resp.StatusCode, Code: code, Message: eb.Message}
	case resp.StatusCode == http.StatusConflict:
		return &ServiceError{Kind: ErrActivationLimit, Status: resp.StatusCode, Code: code, Message: eb.Message}
	case resp.StatusCode == http.StatusTooManyRequests && code == "transfer_limit":
		return &ServiceError{Kind: ErrTransferLimit, Status: resp.StatusCode, Code: code, Message: eb.Message}
	}
	return &ServiceError{Kind: ErrUnreachable, Status: resp.StatusCode, Code: code, Message: eb.Message}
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
