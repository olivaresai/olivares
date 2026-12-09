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
	// Signer signs the licenses; Now is the clock; Term is a license's lifetime (35 days).
	Signer ed25519.PrivateKey
	Now    func() time.Time
	Term   time.Duration
	// RepoDir, when set, is served at /connect/v2/apt/ and /connect/v2/dnf/ (the doors' layout below it:
	// apt/dists/entitled-{security,stable}/…, apt/pool/…, dnf/entitled-{security,stable}/repodata/…).
	RepoDir string
	// Refuse, when set, is the reason every refresh is refused with (403) and the door closes.
	Refuse string
	// Down makes every route answer 503 with an HTML page, as an outage or a proxy does.
	Down bool
	// Requests records every request body by route, keys redacted, for tests and the walk's log.
	Requests []Request
	// Upstream, when set, is the origin of a real license service the activation routes are relayed to; Client
	// carries them (http.DefaultClient with a 60 s timeout when nil).
	Upstream string
	Client   *http.Client

	instances map[string]*instance // by instance id
	transfers map[string]int       // by key
	relayed   map[string]bool      // door passwords the upstream issued
}

// Request is one recorded request; a relayed one also records the upstream's status and answer, the license and the
// package credential redacted.
type Request struct {
	Path   string         `json:"path"`
	Body   map[string]any `json:"body"`
	Status int            `json:"status,omitempty"`
	Answer map[string]any `json:"answer,omitempty"`
}

type instance struct {
	id, key, fingerprint, edition, refreshToken, password string
}

// New is a stand-in that honors keys and signs with the development key.
func New(keys map[string]string) *Service {
	return &Service{Keys: keys, Signer: license.DevPrivateKey(), Now: time.Now, Term: 35 * 24 * time.Hour,
		instances: map[string]*instance{}, transfers: map[string]int{}, relayed: map[string]bool{}}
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
	switch {
	case s.Upstream != "" && r.Method == http.MethodPost && (r.URL.Path == "/connect/v2/activate" ||
		r.URL.Path == "/connect/v2/refresh" || r.URL.Path == "/connect/v2/deactivate"):
		s.relay(w, r)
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

func (s *Service) record(path string, body map[string]any) {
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
	s.Requests = append(s.Requests, Request{Path: path, Body: red})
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
	held.refreshToken = "ort_" + randomHex(32)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"license":            lic,
		"instance_id":        held.id,
		"edition":            held.edition,
		"refresh_token":      held.refreshToken,
		"refresh_after":      s.Now().UTC().Add(12 * time.Hour).Format(time.RFC3339),
		"package_credential": map[string]string{"username": "license", "password": held.password},
	})
}

func (s *Service) refresh(w http.ResponseWriter, r *http.Request) {
	body, ok := decode(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	s.record(r.URL.Path, body)
	in := s.instances[str(body, "instance_id")]
	rt := str(body, "refresh_token")
	authOK := false
	if in != nil && in.fingerprint == str(body, "fingerprint") {
		if rt != "" {
			authOK = subtle.ConstantTimeCompare([]byte(rt), []byte(in.refreshToken)) == 1
		} else if k := str(body, "key"); k != "" {
			authOK = subtle.ConstantTimeCompare([]byte(k), []byte(in.key)) == 1
		}
	}
	switch {
	case s.Refuse != "":
		writeJSON(w, http.StatusForbidden, map[string]string{"reason": s.Refuse, "message": "The subscription is not active."})
		return
	case !authOK:
		writeJSON(w, http.StatusForbidden, map[string]string{"reason": "not_activated", "message": "This instance is not active."})
		return
	}
	in.refreshToken = "ort_" + randomHex(32)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"license":            lic,
		"refresh_token":      in.refreshToken,
		"refresh_after":      s.Now().UTC().Add(12 * time.Hour).Format(time.RFC3339),
		"package_credential": map[string]string{"username": "license", "password": in.password},
	})
}

func (s *Service) deactivate(w http.ResponseWriter, r *http.Request) {
	body, ok := decode(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	s.record(r.URL.Path, body)
	if in := s.instances[str(body, "instance_id")]; in != nil && in.key == str(body, "key") {
		delete(s.instances, in.id)
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// door serves the channel to a credential of a live instance.
func (s *Service) door(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	allowed := ok && user == "license" && s.relayed[pass]
	for _, in := range s.instances {
		if ok && user == "license" && subtle.ConstantTimeCompare([]byte(pass), []byte(in.password)) == 1 {
			allowed = true
		}
	}
	if !allowed || s.Refuse != "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="olivares"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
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

// sign issues the credential-v3 license of an instance: one base grant of the instance's edition, in its term,
// without an instance lease, for Term; a Business license carries the four family add-ons.
func (s *Service) sign(in *instance) (string, error) {
	pub := s.Signer.Public().(ed25519.PublicKey)
	kid, err := license.KeyID(pub)
	if err != nil {
		return "", err
	}
	now := s.Now().UTC().Truncate(time.Second)
	end := now.Add(s.Term)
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
		"support_profile": in.edition, "grants": grants,
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(s.Signer, payload)), nil
}

func (s *Service) signChannelToken(in *instance) (string, error) {
	now := s.Now().UTC().Truncate(time.Second)
	set := "biz"
	switch strings.ToLower(strings.TrimSpace(in.edition)) {
	case license.EditionEngineer:
		set = "eng"
	case license.EditionEnterprise:
		set = "ent"
	}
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

// HoldKey makes key active on another server, for the «already active elsewhere» case.
func (s *Service) HoldKey(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
