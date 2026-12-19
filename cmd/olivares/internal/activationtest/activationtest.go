// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package activationtest is a stand-in of the license service's activation routes, built to the contract
// `olivares activate` speaks (core/license/activation): POST /connect/v2/activate, /connect/v2/refresh,
// /connect/v2/deactivate, and the package door GET|HEAD /connect/v2/apt/… and /connect/v2/dnf/… behind HTTP Basic
// authentication. It signs credential-v3 licenses (no instance lease) with the key it is given, the development
// key by default, so a development build verifies them. Tests use it in process; a real-use walk runs it as a
// program in front of a local package repository with the channel's layout.
//
// With Upstream set it is a relay instead: the three activation routes go unchanged to a real license service (the
// sandbox) and its answers come back as they are, while the door serves the local repository to the credentials those
// answers carried. A walk then meets the real service's decisions with the packages of the tree under test.
package activationtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// Service is the stand-in. The zero value is not usable: use New.
type Service struct {
	mu sync.Mutex
	// Keys maps each valid key to the edition it pays for (engineer or business).
	Keys map[string]string
	// Signer signs the licenses; Now is the clock; Term is a license's lifetime (35 days; the service
	// signs 72 hours, its lease).
	Signer ed25519.PrivateKey
	Now    func() time.Time
	Term   time.Duration
	// Lease, when set, is the runtime lease of every license it signs, as the license service signs one: each grant
	// ends at min(now + Lease, now + Term), and a refresh signs a new one. The service's lease is 72 hours; a test
	// shortens it to watch a server renew its license before the lease runs out.
	Lease time.Duration
	// RefreshAfter is how long after an activation or a refresh the server is told to refresh: 12 hours, as the
	// service says, or half the Lease when that is sooner.
	RefreshAfter time.Duration
	// PaidThrough, when set, is the end of the paid term the activate and refresh answers report
	// (paid_through), apart from the license's own end.
	PaidThrough time.Time
	// RepoDir, when set, is served at /connect/v2/apt/ and /connect/v2/dnf/ (the doors' layout below it:
	// apt/dists/entitled-{security,stable}/…, apt/pool/…, dnf/entitled-{security,stable}/repodata/…).
	RepoDir string
	// DownloadDir (RepoDir/download when unset) is served at /connect/v2/download/<segment>/<set>/<file> from
	// DownloadDir/<segment>/<set>/<file>, as the service serves enterprise/<segment>/<set>/<file>: the segment is
	// stable (the stable manifest pair) or a release's version (its archives and its own manifest pair). The set
	// a client may read is the one its channel credential names (eng and biz read biz; ent reads ent).
	DownloadDir string
	// Refuse, when set, is the code every refresh is refused with (403, as the service's final
	// refusals: license_inactive, instance_deactivated, invalid_credential, fingerprint_mismatch) and
	// the door closes.
	Refuse string
	// Answers, when it holds a route's path, is what that route answers instead, whatever the request:
	// a proxy's page, a rate limit, a 403 that is not one of the service's refusals.
	Answers map[string]Answer
	// Down makes every route answer 503 with an HTML page, as an outage or a proxy does.
	Down bool
	// Requests records every request body by route, keys redacted, for tests and the walk's log.
	Requests []Request
	// Upstream, when set, is the origin of a real license service the activation routes are relayed to; Client
	// carries them (http.DefaultClient with a 60 s timeout when nil).
	Upstream string
	Client   *http.Client

	instances map[string]*instance // by instance id
	ended     map[string]bool      // instances released or moved away: their refresh is instance_deactivated
	transfers map[string]int       // by key
	relayed   map[string]bool      // door passwords the upstream issued

	// KeepsPredecessor makes activate and refresh follow the service's contract once it keeps the predecessor of a
	// rotated refresh token and the successor wins (predecessor.go). Off by default: the stand-in answers as the
	// service deployed today, which retires the predecessor at the rotation. The default flips here, in New, in the
	// change that follows the license service's production release of that contract.
	KeepsPredecessor bool
}

// Request is one recorded request; a relayed one also records the upstream's status and answer, the license and the
// package credential redacted.
type Request struct {
	Path string         `json:"path"`
	Body map[string]any `json:"body"`
	// Token is TokenTag of the request's refresh token ("" when it carries none): which token a
	// renewal presented, without the token.
	Token  string         `json:"token,omitempty"`
	Status int            `json:"status,omitempty"`
	Answer map[string]any `json:"answer,omitempty"`
}

// Answer is a canned answer of one route.
type Answer struct {
	Status      int
	ContentType string
	Body        string
}

type instance struct {
	id, key, fingerprint, edition, refreshToken, password string
	// predecessor renews beside refreshToken until the successor is first presented; retired is the token that last
	// lost the pair; predecessorRenewed says the predecessor renewed since the last rotation (KeepsPredecessor).
	predecessor, retired string
	predecessorRenewed   bool
	retiredUses          int
}

// New is a stand-in that honors keys and signs with the development key.
func New(keys map[string]string) *Service {
	return &Service{Keys: keys, Signer: license.DevPrivateKey(), Now: time.Now, Term: 35 * 24 * time.Hour,
		instances: map[string]*instance{}, ended: map[string]bool{}, transfers: map[string]int{}, relayed: map[string]bool{}}
}

// ServeHTTP implements http.Handler.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Down {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("<html><body>503 Service Unavailable</body></html>"))
		return
	}
	if a, ok := s.Answers[r.URL.Path]; ok {
		if a.ContentType != "" {
			w.Header().Set("Content-Type", a.ContentType)
		}
		w.WriteHeader(a.Status)
		_, _ = w.Write([]byte(a.Body))
		return
	}
	switch {
	case s.Upstream != "" && r.Method == http.MethodPost && (r.URL.Path == "/connect/v2/activate" ||
		r.URL.Path == "/connect/v2/refresh" || r.URL.Path == "/connect/v2/deactivate"):
		s.relay(w, r)
	case s.KeepsPredecessor && r.Method == http.MethodPost && r.URL.Path == "/connect/v2/activate":
		s.activateKeepingPredecessor(w, r)
	case s.KeepsPredecessor && r.Method == http.MethodPost && r.URL.Path == "/connect/v2/refresh":
		s.refreshKeepingPredecessor(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/connect/v2/activate":
		s.activate(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/connect/v2/refresh":
		s.refresh(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/connect/v2/deactivate":
		s.deactivate(w, r)
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		(strings.HasPrefix(r.URL.Path, "/connect/v2/apt/") ||
			strings.HasPrefix(r.URL.Path, "/connect/v2/dnf/") ||
			strings.HasPrefix(r.URL.Path, "/connect/v2/download/")):
		s.door(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// refuse answers as the service's v2Error does: {"error", ["reason",] "message"}.
func refuse(w http.ResponseWriter, code int, errCode, message string, withReason bool) {
	body := map[string]string{"error": errCode, "message": message}
	if withReason {
		body["reason"] = errCode
	}
	writeJSON(w, code, body)
}

// keyShape is the service's key rule (normalizeKeyInput): 8 to 256 printable ASCII characters.
func keyShape(k string) bool {
	k = strings.TrimSpace(k)
	if len(k) < 8 || len(k) > 256 {
		return false
	}
	for _, r := range k {
		if r < '!' || r > '~' {
			return false
		}
	}
	return true
}

// TokenTag names a refresh token without revealing it: the first 12 hex digits of its SHA-256.
func TokenTag(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:6])
}

func (s *Service) record(path string, body map[string]any) {
	tag := TokenTag(str(body, "refresh_token"))
	red := map[string]any{}
	for k, v := range body {
		switch k {
		case "key":
			v = "[key]"
		case "refresh_token":
			v = "[refresh_token]"
		}
		red[k] = v
	}
	s.Requests = append(s.Requests, Request{Path: path, Body: red, Token: tag})
}

func decode(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	var body map[string]any
	if r.Header.Get("Content-Type") != "application/json" ||
		api.DecodeRequestBody(w, r, &body, api.RequestBodySpec{MaxBytes: 1 << 16, AllowUnknownFields: true}) != nil {
		return nil, false
	}
	return body, true
}

func str(body map[string]any, k string) string { v, _ := body[k].(string); return v }

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Service) activate(w http.ResponseWriter, r *http.Request) {
	body, ok := decode(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	s.record(r.URL.Path, body)
	key, fp := str(body, "key"), str(body, "fingerprint")
	if !keyShape(key) {
		refuse(w, http.StatusBadRequest, "bad_request", "valid activation key is required", false)
		return
	}
	edition, known := s.Keys[key]
	if !known || fp == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid_key", "message": "This license key is not valid."})
		return
	}
	var held *instance
	for _, in := range s.instances {
		if in.key == key {
			held = in
		}
	}
	switch {
	case held != nil && held.fingerprint == fp: // the same server again: the same instance
	case held != nil && body["transfer"] == true:
		if s.transfers[key] >= 3 {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "transfer_limit", "message": "This key was moved 3 times in 30 days."})
			return
		}
		s.transfers[key]++
		delete(s.instances, held.id)
		s.ended[held.id] = true
		held = nil
	case held != nil:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "activation_limit",
			"message": "This key is active on another server. Run `olivares deactivate` there, or `olivares activate <KEY> --transfer` here."})
		return
	}
	if held == nil {
		held = &instance{
			id:           "inst_" + randomHex(12),
			key:          key,
			fingerprint:  fp,
			edition:      edition,
			refreshToken: "ort_" + randomHex(32),
		}
		s.instances[held.id] = held
	}
	held.refreshToken = "ort_" + randomHex(32) // as the service does: an activation rotates the refresh token
	tok, err := s.signChannelToken(held)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "sign_failed"})
		return
	}
	held.password = tok
	lic, err := s.sign(held)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "sign_failed"})
		return
	}
	writeJSON(w, http.StatusOK, s.withPaidThrough(map[string]any{
		"license":            lic,
		"instance_id":        held.id,
		"edition":            held.edition,
		"refresh_token":      held.refreshToken,
		"refresh_after":      s.refreshAfter().Format(time.RFC3339),
		"package_credential": map[string]string{"username": "license", "password": held.password},
	}))
}

func (s *Service) refresh(w http.ResponseWriter, r *http.Request) {
	body, ok := decode(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	s.record(r.URL.Path, body)
	id := str(body, "instance_id")
	fp := str(body, "fingerprint")
	in := s.instances[id]
	rt := str(body, "refresh_token")
	presentedCred := strings.TrimSpace(rt)
	if presentedCred == "" {
		presentedCred = strings.TrimSpace(str(body, "key"))
	}
	authOK := false
	if in != nil {
		if rt != "" {
			authOK = subtle.ConstantTimeCompare([]byte(rt), []byte(in.refreshToken)) == 1
		} else if k := str(body, "key"); k != "" {
			authOK = subtle.ConstantTimeCompare([]byte(k), []byte(in.key)) == 1
		}
	}
	// The service's order: the credential, the fingerprint, the activation's status, the subscription.
	switch {
	case s.Refuse != "":
		s.refuseRefresh(w, id, fp, presentedCred, s.Refuse, "server activation is refused")
		return
	case s.ended[id]:
		s.refuseRefresh(w, id, fp, presentedCred, "instance_deactivated", "server activation is no longer active")
		return
	case !authOK:
		s.refuseRefresh(w, id, fp, presentedCred, "invalid_credential", "activation credential is invalid")
		return
	case in.fingerprint != fp:
		s.refuseRefresh(w, id, fp, presentedCred, "fingerprint_mismatch", "server fingerprint does not match this activation")
		return
	}
	// A refresh keeps the refresh token and sends none back, as the service does: only an activation rotates it.
	tok, err := s.signChannelToken(in)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "sign_failed"})
		return
	}
	in.password = tok
	lic, err := s.sign(in)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "sign_failed"})
		return
	}
	writeJSON(w, http.StatusOK, s.withPaidThrough(map[string]any{
		"license":            lic,
		"refresh_after":      s.refreshAfter().Format(time.RFC3339),
		"package_credential": map[string]string{"username": "license", "password": in.password},
	}))
}

// withPaidThrough adds the paid term's end to an answer when the stand-in reports one.
func (s *Service) withPaidThrough(answer map[string]any) map[string]any {
	if !s.PaidThrough.IsZero() {
		answer["paid_through"] = s.PaidThrough.UTC().Format(time.RFC3339)
	}
	return answer
}

func (s *Service) deactivate(w http.ResponseWriter, r *http.Request) {
	body, ok := decode(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	s.record(r.URL.Path, body)
	key, id := strings.TrimSpace(str(body, "key")), str(body, "instance_id")
	switch {
	case !keyShape(key):
		refuse(w, http.StatusBadRequest, "bad_request", "valid activation key is required", false)
		return
	case !strings.HasPrefix(id, "inst_"):
		refuse(w, http.StatusBadRequest, "bad_request", "valid instance_id is required", false)
		return
	case strings.HasPrefix(key, "ort_"):
		refuse(w, http.StatusForbidden, "invalid_key", "refresh tokens cannot deactivate a server", false)
		return
	case s.Keys[key] == "":
		refuse(w, http.StatusForbidden, "invalid_key", "activation key is invalid or no longer active", false)
		return
	}
	if in := s.instances[id]; in != nil && in.key == key {
		delete(s.instances, in.id)
		s.ended[in.id] = true
	} else if !s.ended[id] {
		refuse(w, http.StatusForbidden, "invalid_key", "instance not found for this activation key", false)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deactivated": true, "instance_id": id})
}

// door serves the channel to a credential of a live instance: as the real license service does, any unexpired
// compact channel token signed by this stand-in whose subject is still an active instance is accepted, so a
// background refresh that rotates the token does not break a package-manager call holding the previous token
// until the edition switcher rewrites the repository file.
func (s *Service) door(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	allowed := ok && user == "license" && s.relayed[pass]
	var holder *instance // the live instance whose credential this is; nil for a relayed one
	if !allowed && ok && user == "license" {
		for _, in := range s.instances {
			if subtle.ConstantTimeCompare([]byte(pass), []byte(in.password)) == 1 {
				allowed, holder = true, in
				break
			}
		}
		if !allowed && len(s.Signer) == ed25519.PrivateKeySize {
			if claims, err := activation.VerifyChannelToken(pass, []ed25519.PublicKey{s.Signer.Public().(ed25519.PublicKey)}, s.Now().UTC()); err == nil {
				if in, active := s.instances[claims.Subject]; active {
					allowed, holder = true, in
				}
			}
		}
	}
	if !allowed || s.Refuse != "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="olivares"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/connect/v2/download/") {
		s.download(w, r, holder)
		return
	}
	if s.RepoDir == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	rel := path.Clean(strings.TrimPrefix(r.URL.Path, "/connect/v2/"))
	if strings.HasPrefix(rel, "..") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	p := filepath.Join(s.RepoDir, filepath.FromSlash(rel))
	if fi, err := os.Stat(p); err != nil || fi.IsDir() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	http.ServeFile(w, r, p)
}

// downloadPath is the service's download route: <stable or X.Y.Z[-pre]>/<set>/<file>.
var downloadPath = regexp.MustCompile(`^(stable|[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)/([a-z][a-z0-9+]{0,60})/([A-Za-z0-9][A-Za-z0-9._-]{0,200})$`)

// download serves DownloadDir/<segment>/<set>/<file> to the holder of a live instance's credential, for the set
// its credential covers, as the service does; a relayed credential (no local instance) reads the license's own set.
func (s *Service) download(w http.ResponseWriter, r *http.Request, holder *instance) {
	dir := s.DownloadDir
	if dir == "" && s.RepoDir != "" {
		dir = filepath.Join(s.RepoDir, "download") // the layout before DownloadDir: RepoDir/download/<segment>/<set>/<file>
	}
	m := downloadPath.FindStringSubmatch(strings.TrimPrefix(r.URL.Path, "/connect/v2/download/"))
	if m == nil || dir == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "object_unknown"})
		return
	}
	segment, set, file := m[1], m[2], m[3]
	if holder != nil {
		held := channelSet(holder.edition)
		covered := set == held || (held == "eng" && set == "biz") || (held == "biz" && set == "eng")
		if !covered {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "set_forbidden"})
			return
		}
	}
	if set == "eng" { // the service serves the Engineer set from the Business publication
		set = "biz"
	}
	p := filepath.Join(dir, segment, set, file)
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "object_unknown"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeFile(w, r, p)
}

// refreshAfter is when a server is told to refresh next: RefreshAfter, else 12 hours or half the Lease.
func (s *Service) refreshAfter() time.Time {
	d := s.RefreshAfter
	if d <= 0 {
		d = 12 * time.Hour
		if s.Lease > 0 && s.Lease/2 < d {
			d = s.Lease / 2
		}
	}
	return s.Now().UTC().Add(d)
}

// channelSet is the set code a channel credential names for an edition.
func channelSet(edition string) string {
	switch strings.ToLower(strings.TrimSpace(edition)) {
	case license.EditionEngineer:
		return "eng"
	case license.EditionEnterprise:
		return "ent"
	}
	return "biz"
}

// relay sends an activation route to the upstream service as the client sent it and returns the answer as it came.
// An upstream it cannot reach answers 502 with a page, as a proxy in front of a dead service does.
func (s *Service) relay(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.record(r.URL.Path, body)
	rec := &s.Requests[len(s.Requests)-1]
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, strings.TrimRight(s.Upstream, "/")+r.URL.Path, bytes.NewReader(raw))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	for _, h := range []string{"Content-Type", "Accept", "User-Agent"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		rec.Answer = map[string]any{"relay_error": err.Error()}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
		return
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rec.Status = resp.StatusCode
	var ans map[string]any
	if json.Unmarshal(out, &ans) == nil {
		red := map[string]any{}
		for k, v := range ans {
			switch k {
			case "license":
				v = fmt.Sprintf("[license, %d bytes]", len(str(ans, k)))
			case "refresh_token":
				v = "[refresh_token]"
			case "package_credential":
				if pc, ok := v.(map[string]any); ok {
					if pass := str(pc, "password"); pass != "" {
						s.relayed[pass] = true
						v = map[string]any{"username": pc["username"], "password": fmt.Sprintf("[%d bytes]", len(pass))}
					}
				}
			}
			red[k] = v
		}
		rec.Answer = red
	} else {
		rec.Answer = map[string]any{"non_json_bytes": len(out), "content_type": resp.Header.Get("Content-Type")}
	}
	for _, h := range []string{"Content-Type", "Retry-After"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(out)
}

// sign issues the credential-v3 license of an instance as the service does: one base grant of the instance's
// edition in its term, ending at the runtime lease (Lease) when one is set, else after Term, with the local clock
// policy and the instance as the deployment; a Business license carries the four family add-ons.
func (s *Service) sign(in *instance) (string, error) {
	pub := s.Signer.Public().(ed25519.PublicKey)
	kid, err := license.KeyID(pub)
	if err != nil {
		return "", err
	}
	now := s.Now().UTC().Truncate(time.Second)
	end := now.Add(s.Term)
	if s.Lease > 0 && now.Add(s.Lease).Before(end) {
		end = now.Add(s.Lease).Truncate(time.Second)
	}
	grant := func(id, product, kind string) map[string]any {
		return map[string]any{"grant_id": "gr_" + id, "order_line_id": "ol_" + id, "product_id": product, "kind": kind,
			"cadence": "month", "paid_through": end.Format(time.RFC3339), "expires_at": end.Format(time.RFC3339),
			"issuance_phase": "term", "guarantee_deadline": nil, "promotion_hold_deadline": nil, "lease_until": nil}
	}
	grants := []any{grant(in.id+"_base", "self_hosted."+in.edition, "base")}
	if in.edition == license.EditionBusiness {
		for _, f := range []string{"regulated", "ai-runtime-security", "compliance-packs", "identity-scale"} {
			grants = append(grants, grant(in.id+"_"+f, "self_hosted.business.addons."+f, "addon"))
		}
	}
	payload, err := json.Marshal(map[string]any{
		"schema": "olivares.commercial.credential.v3", "serial": in.id, "issue_seq": 1, "key_id": kid, "key_epoch": 1,
		"issued_at": now.Format(time.RFC3339), "not_before": now.Format(time.RFC3339), "entity_id": "cus_standin",
		"deployment_id": in.id, "purpose": "production", "licensee": map[string]string{"display_name": "Stand-in customer"},
		"support_profile": in.edition, "clock_policy": "local", "grants": grants,
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(s.Signer, payload)), nil
}

func (s *Service) signChannelToken(in *instance) (string, error) {
	now := s.Now().UTC().Truncate(time.Second)
	set := channelSet(in.edition)
	payload, err := json.Marshal(activation.ChannelTokenClaims{
		Version:   2,
		Subject:   in.id,
		LicenseID: "lic_standin",
		Set:       set,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return activation.ChannelTokenPrefix + enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(s.Signer, payload)), nil
}

func (s *Service) signRefusalToken(instanceID, reason, fingerprint, credential string) (string, error) {
	if len(s.Signer) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("stand-in has no Ed25519 signing key")
	}
	credSum := sha256.Sum256([]byte(credential))
	now := s.Now().UTC().Truncate(time.Second)
	payload, err := json.Marshal(activation.RefusalTokenClaims{
		Version:     2,
		Type:        activation.RefusalTokenType,
		Subject:     instanceID,
		Reason:      reason,
		Fingerprint: fingerprint,
		Credential:  hex.EncodeToString(credSum[:]),
		IssuedAt:    now.Unix(),
		ExpiresAt:   now.Add(activation.RefusalTokenTTL).Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return activation.RefusalTokenPrefix + enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(s.Signer, payload)), nil
}

func (s *Service) refuseRefresh(w http.ResponseWriter, instanceID, fingerprint, credential, errCode, message string) {
	proof, err := s.signRefusalToken(instanceID, errCode, fingerprint, credential)
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "upstream_unavailable", "license signing unavailable", false)
		return
	}
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error":         errCode,
		"reason":        errCode,
		"message":       message,
		"refusal_proof": proof,
	})
}

// HoldKey makes key active on another server, for the «already active elsewhere» case: the server
// that held it until then hears instance_deactivated, as after a transfer.
func (s *Service) HoldKey(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, in := range s.instances {
		if in.key == key {
			delete(s.instances, id)
			s.ended[id] = true
		}
	}
	id := "inst_" + randomHex(12)
	in := &instance{id: id, key: key, fingerprint: strings.Repeat("e", 64), edition: s.Keys[key], refreshToken: "ort_" + randomHex(32)}
	if tok, err := s.signChannelToken(in); err == nil {
		in.password = tok
	}
	s.instances[id] = in
}

// Set changes the stand-in under its lock.
func (s *Service) Set(f func(*Service)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

// String names the stand-in in logs.
func (s *Service) String() string {
	return fmt.Sprintf("license service stand-in (%d keys)", len(s.Keys))
}
