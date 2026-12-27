// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-acme/lego/v4/challenge"

	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// acmeRenewEvery is how often the server asks whether its ACME certificate is due (ACMERenewBefore).
const acmeRenewEvery = 24 * time.Hour

// acmeStandbyWait is how long a server that stands by leaves a due certificate to the one that leads.
// Servers that share their data directory share the certificate, and two that renew it at once
// overwrite each other's DNS record. A standby with a data directory of its own renews that much later.
const acmeStandbyWait = 48 * time.Hour

// These messages can reach both the administrative console and the server log.
// Upstream errors can include provider responses and credentials.
type acmeFailure string

const (
	acmeOK                acmeFailure = ""
	acmeReadSettings      acmeFailure = "Could not read the saved ACME settings."
	acmeOpenCredential    acmeFailure = "Could not open the saved DNS provider credential."
	acmeConfigureProvider acmeFailure = "Could not configure the DNS provider. Check its settings."
	acmeAirgap            acmeFailure = "Air-gap mode does not reach this DNS provider: it connects only to this server and to the addresses in " + airgap.EnvAirgapAllowCIDRs + "."
	acmeIssueCertificate  acmeFailure = "Could not obtain or install the certificate. Check the ACME directory, DNS provider settings and server address."
	acmeReloadCertificate acmeFailure = "Could not reload the issued certificate."
)

// acmeIssuer obtains a certificate (secure.ACME); a test gives a double.
type acmeIssuer interface {
	IssueInto(ctx context.Context, certPath, keyPath, host string, now time.Time) error
	RenewInto(ctx context.Context, certPath, keyPath, host string, now time.Time) (bool, error)
}

// serverACME obtains and renews the served certificate by ACME DNS-01 (Settings › Server address ›
// Certificate). The settings are kept beside the TLS files (acme.json, 0600) and the DNS provider's
// credentials in sealed records reserved for this certificate directory. One
// worker obtains a certificate when the settings are saved and asks every day whether it is due.
// The served pair changes only when the authority issued and the checks passed, and the loader
// serves it at the next handshake.
type serverACME struct {
	configMu                                        sync.Mutex
	settingsPath, accountKeyPath, certPath, keyPath string
	host                                            func() string
	secrets                                         *auth.SecretStore
	served                                          func() error // loads the served pair again
	st                                              store.Store
	log                                             *slog.Logger
	issuer                                          func(secure.ACMESettings, challenge.Provider, string) acmeIssuer
	kick                                            chan struct{}

	mu                      sync.Mutex
	lastAttempt, lastIssued time.Time
	lastErr                 string
}

func newServerACME(certPath, keyPath string, host func() string, secrets *auth.SecretStore, served func() error, st store.Store, log *slog.Logger) *serverACME {
	dir := filepath.Dir(certPath)
	return &serverACME{
		settingsPath: filepath.Join(dir, "acme.json"), accountKeyPath: filepath.Join(dir, "acme-account.key"),
		certPath: certPath, keyPath: keyPath, host: host, secrets: secrets, served: served, st: st, log: log,
		issuer: func(s secure.ACMESettings, dns challenge.Provider, accountKey string) acmeIssuer {
			return &secure.ACME{Directory: s.Directory, Email: s.Email, AccountKeyPath: accountKey, DNS: dns}
		},
		kick: make(chan struct{}, 1),
	}
}

// operator is the engine's own principal for its reserved credential records.
func (a *serverACME) operator() (auth.Principal, error) {
	return auth.NewSystemOperator("server/acme", "keep the DNS provider credentials an administrator saved for the server's certificate")
}

// control is what the API routes call.
func (a *serverACME) control() *api.ServerACMEControl {
	return &api.ServerACMEControl{Status: a.status, Save: a.save, SaveFields: a.saveFields, Disable: a.disable, RetireLegacy: a.retireLegacy}
}

func (a *serverACME) status(ctx context.Context) (api.ServerACME, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	s, found, err := secure.ReadACMESettings(a.settingsPath)
	if err != nil {
		return api.ServerACME{}, err
	}
	out := api.ServerACME{Enabled: found, Directory: s.Directory, Email: s.Email, Provider: s.Provider}
	if found {
		if s.Namespace != "" {
			if _, err := a.credentialNamespace(s, false); err != nil {
				return api.ServerACME{}, err
			}
		}
		_, stored, err := a.secrets.Get(ctx, auth.GlobalSecretScope, acmeCredentialName(s.Namespace, s.CredentialSlot))
		if err != nil {
			return api.ServerACME{}, err
		}
		out.TokenStored = stored
	}
	if out.LegacyToken, err = a.legacyToken(ctx); err != nil {
		return api.ServerACME{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.lastAttempt.IsZero() {
		out.LastAttemptAt = a.lastAttempt.UTC().Format(time.RFC3339)
	}
	if !a.lastIssued.IsZero() {
		out.LastIssuedAt = a.lastIssued.UTC().Format(time.RFC3339)
	}
	out.LastError = a.lastErr
	return out, nil
}

type sealedACMEFields struct {
	Provider   string            `json:"provider"`
	Generation model.ID          `json:"generation"`
	Fields     map[string]string `json:"fields"`
}

func acmeCredentialName(namespace model.ID, slot int) string {
	if namespace == "" {
		return secure.ACMETokenSecret
	}
	return model.ACMESecretPrefix + namespace.String() + "/" + strconv.Itoa(slot)
}

// A certificate directory that reads the deployment-wide token says so in a record of its
// own, holding no credential, so that the token's retirement can list the nodes that use it.
const (
	acmeLegacyUseSuffix = "/legacy"
	acmeLegacyUseNote   = "Reads the deployment-wide DNS token for the certificate of "
	// acmeLegacyUseMark is the note's value: no credential, and long enough for the store,
	// which refuses a new value shorter than auth.MinSecretValue bytes.
	acmeLegacyUseMark = "reads-the-deployment-wide-token"
)

func acmeLegacyUseName(namespace model.ID) string {
	return model.ACMESecretPrefix + namespace.String() + acmeLegacyUseSuffix
}

// legacyToken names the deployment-wide token and the nodes known to read it; nil when none
// is stored.
func (a *serverACME) legacyToken(ctx context.Context) (*api.ACMELegacyToken, error) {
	view, stored, err := a.secrets.Get(ctx, auth.GlobalSecretScope, secure.ACMETokenSecret)
	if err != nil || !stored {
		return nil, err
	}
	stamp := view.UpdatedAt
	if stamp.IsZero() {
		stamp = view.CreatedAt
	}
	out := &api.ACMELegacyToken{Name: secure.ACMETokenSecret, StoredAt: stamp.Time().Format(time.RFC3339),
		Nodes: []api.ACMELegacyNode{}, RetireCommand: api.ACMELegacyRetireCommand}
	all, err := a.secrets.List(ctx, auth.GlobalSecretScope)
	if err != nil {
		return nil, err
	}
	for _, v := range all {
		id, ok := strings.CutPrefix(v.Name, model.ACMESecretPrefix)
		if !ok {
			continue
		}
		if id, ok = strings.CutSuffix(id, acmeLegacyUseSuffix); !ok || strings.Contains(id, "/") {
			continue
		}
		out.Nodes = append(out.Nodes, api.ACMELegacyNode{Directory: id,
			Address: strings.TrimPrefix(v.Description, acmeLegacyUseNote), Since: v.CreatedAt.Time().Format(time.RFC3339)})
	}
	return out, nil
}

// noteLegacyUse records once that this certificate directory reads the deployment-wide token.
func (a *serverACME) noteLegacyUse(ctx context.Context, op auth.Principal) error {
	namespace, err := secure.ACMECredentialNamespace(filepath.Dir(a.settingsPath), true)
	if err != nil {
		return err
	}
	name := acmeLegacyUseName(namespace)
	if _, noted, err := a.secrets.Get(ctx, auth.GlobalSecretScope, name); err != nil || noted {
		return err
	}
	_, err = a.secrets.Put(ctx, op, auth.GlobalSecretScope, name, acmeLegacyUseMark, acmeLegacyUseNote+a.host())
	return err
}

// retireLegacy erases the deployment-wide token and every node's note that it reads it. Nodes
// whose settings still select it cannot obtain a certificate until they save their own.
func (a *serverACME) retireLegacy(ctx context.Context, _ auth.Principal) (api.ACMELegacyToken, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	op, err := a.operator()
	if err != nil {
		return api.ACMELegacyToken{}, err
	}
	legacy, err := a.legacyToken(ctx)
	if err != nil {
		return api.ACMELegacyToken{}, err
	}
	if legacy == nil {
		return api.ACMELegacyToken{}, api.ErrACMELegacyTokenAbsent
	}
	if err := a.secrets.Delete(ctx, op, auth.GlobalSecretScope, secure.ACMETokenSecret); err != nil {
		if errors.Is(err, auth.ErrSecretNotFound) {
			return api.ACMELegacyToken{}, api.ErrACMELegacyTokenAbsent
		}
		return api.ACMELegacyToken{}, err
	}
	var errs []error
	for _, n := range legacy.Nodes {
		id, err := model.ParseID(n.Directory)
		if err != nil {
			continue
		}
		errs = append(errs, a.deleteRecord(ctx, op, acmeLegacyUseName(id)))
	}
	return *legacy, errors.Join(errs...)
}

// A restore of acme.json alone must never select or erase another node's records.
func (a *serverACME) credentialNamespace(saved secure.ACMESettings, create bool) (model.ID, error) {
	id, err := secure.ACMECredentialNamespace(filepath.Dir(a.settingsPath), create && saved.Namespace == "")
	if err != nil {
		return "", err
	}
	if saved.Namespace != "" && saved.Namespace != id {
		return "", errors.New("the saved DNS settings do not match this certificate directory; restore its matching ACME credential namespace file")
	}
	return id, nil
}

func (a *serverACME) save(ctx context.Context, actor auth.Principal, s secure.ACMESettings, token string) error {
	var fields map[string]string
	if token != "" {
		fields = map[string]string{"CF_DNS_API_TOKEN": token}
	}
	return a.saveFields(ctx, actor, s, fields)
}

// Stage a complete replacement in the inactive sealed record. The atomic settings
// write is the switch: a crash leaves either the old pair or the new pair usable.
func (a *serverACME) saveFields(ctx context.Context, _ auth.Principal, s secure.ACMESettings, fields map[string]string) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	op, err := a.operator()
	if err != nil {
		return err
	}
	old, found, err := secure.ReadACMESettings(a.settingsPath)
	if err != nil {
		return err
	}
	namespace, err := a.credentialNamespace(old, fields != nil)
	if err != nil {
		return err
	}
	dir := filepath.Dir(a.settingsPath)
	if namespace != "" {
		// Confirm any previous settings rename before overwriting the inactive
		// slot. The same sync makes a newly created directory marker durable.
		if err := syncDir(dir); err != nil {
			return err
		}
	}
	if fields == nil {
		if !found || old.Provider != s.Provider {
			return api.ErrACMETokenRequired
		}
		_, stored, err := a.secrets.Get(ctx, auth.GlobalSecretScope, acmeCredentialName(old.Namespace, old.CredentialSlot))
		if err != nil {
			return err
		}
		if !stored {
			return api.ErrACMETokenRequired
		}
		s.Namespace, s.Generation, s.CredentialSlot = old.Namespace, old.Generation, old.CredentialSlot
	} else {
		if problem := secure.ACMEFieldProblem(s.Provider, fields); problem != "" {
			return errors.New(problem)
		}
		s.Namespace = namespace
		s.Generation = model.NewID()
		if found && old.Namespace == s.Namespace {
			s.CredentialSlot = 1 - old.CredentialSlot
		}
		data, err := json.Marshal(sealedACMEFields{Provider: s.Provider, Generation: s.Generation, Fields: fields})
		if err != nil {
			return errors.New("could not encode the DNS provider fields")
		}
		defer clear(data)
		if _, err := a.secrets.Put(ctx, op, auth.GlobalSecretScope, acmeCredentialName(s.Namespace, s.CredentialSlot), string(data), "Credentials for the server certificate DNS provider"); err != nil {
			return err
		}
	}
	if err := secure.WriteACMESettings(a.settingsPath, s); err != nil {
		// The file writer also verifies the final permissions after renaming.
		// Remove a staged credential only when the settings still select the old one.
		current, exists, readErr := secure.ReadACMESettings(a.settingsPath)
		if fields != nil && readErr == nil && (!exists || current.Generation != s.Generation) {
			return errors.Join(err, a.deleteCredential(ctx, op, s.Namespace, s.CredentialSlot))
		}
		return err
	}
	if err := syncDir(dir); err != nil {
		// Until the settings rename is durable both sealed slots must survive.
		return err
	}
	select {
	case a.kick <- struct{}{}:
	default:
	}
	if fields == nil {
		return nil
	}
	// This node now has credentials of its own and never reads the deployment-wide token again.
	return errors.Join(a.deleteCredential(ctx, op, s.Namespace, 1-s.CredentialSlot),
		a.deleteRecord(ctx, op, acmeLegacyUseName(s.Namespace)))
}

func (a *serverACME) deleteCredential(ctx context.Context, op auth.Principal, namespace model.ID, slot int) error {
	return a.deleteRecord(ctx, op, acmeCredentialName(namespace, slot))
}

func (a *serverACME) deleteRecord(ctx context.Context, op auth.Principal, name string) error {
	err := a.secrets.Delete(ctx, op, auth.GlobalSecretScope, name)
	if errors.Is(err, auth.ErrSecretNotFound) {
		return nil
	}
	return err
}

func (a *serverACME) disable(ctx context.Context, _ auth.Principal) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	op, err := a.operator()
	if err != nil {
		return err
	}
	s, _, err := secure.ReadACMESettings(a.settingsPath)
	if err != nil {
		return err
	}
	namespace, err := a.credentialNamespace(s, false)
	if err != nil {
		return err
	}
	if err := secure.RemoveACMESettings(a.settingsPath); err != nil {
		return err
	}
	if namespace == "" {
		// The deployment-wide token stays: other nodes can still read it. Status names it
		// until an administrator retires it (retireLegacy).
		return nil
	}
	if err := syncDir(filepath.Dir(a.settingsPath)); err != nil {
		return err
	}
	return errors.Join(a.deleteCredential(ctx, op, namespace, 0), a.deleteCredential(ctx, op, namespace, 1),
		a.deleteRecord(ctx, op, acmeLegacyUseName(namespace)))
}

// Read the settings and their selected sealed record as one snapshot. A DNS
// client may contact its provider during construction, after this lock is released.
func (a *serverACME) readProviderFields(ctx context.Context) (secure.ACMESettings, map[string]string, acmeFailure) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	s, found, err := secure.ReadACMESettings(a.settingsPath)
	if err != nil {
		return s, nil, acmeReadSettings
	}
	if !found {
		return s, nil, acmeOK
	}
	if s.Namespace != "" {
		if _, err := a.credentialNamespace(s, false); err != nil {
			return s, nil, acmeOpenCredential
		}
	}
	op, err := a.operator()
	if err != nil {
		return s, nil, acmeOpenCredential
	}
	raw, err := a.secrets.ResolveACMEDNSCredential(ctx, op, acmeCredentialName(s.Namespace, s.CredentialSlot))
	if err != nil {
		return s, nil, acmeOpenCredential
	}
	defer clear(raw)
	if s.Namespace == "" {
		if s.Provider != "cloudflare" {
			return s, nil, acmeConfigureProvider
		}
		if err := a.noteLegacyUse(ctx, op); err != nil {
			// The certificate is still obtained; the token's retirement may not list this node.
			a.log.Warn("could not record that this node reads the deployment-wide DNS token")
		}
		return s, map[string]string{"CF_DNS_API_TOKEN": string(raw)}, acmeOK
	}
	var bundle sealedACMEFields
	if err := json.Unmarshal(raw, &bundle); err != nil || bundle.Provider != s.Provider || bundle.Generation != s.Generation || bundle.Fields == nil {
		return s, nil, acmeOpenCredential
	}
	return s, bundle.Fields, acmeOK
}

func (a *serverACME) loadProvider(ctx context.Context) (secure.ACMESettings, challenge.Provider, acmeFailure) {
	s, fields, problem := a.readProviderFields(ctx)
	if problem != acmeOK || fields == nil {
		return s, nil, problem
	}
	dns, err := secure.BuildACMEDNSProvider(s.Provider, fields)
	if errors.Is(err, secure.ErrACMEAirgap) {
		return s, nil, acmeAirgap
	}
	if err != nil {
		return s, nil, acmeConfigureProvider
	}
	return s, dns, acmeOK
}

// run asks once at start whether the certificate is due, then every acmeRenewEvery, and obtains
// one at once whenever the settings are saved, until ctx ends.
func (a *serverACME) run(ctx context.Context) {
	ticker := time.NewTicker(acmeRenewEvery)
	defer ticker.Stop()
	a.attempt(ctx, false)
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.kick:
			a.attempt(ctx, true)
		case <-ticker.C:
			a.attempt(ctx, false)
		}
	}
}

// attempt obtains (force) or renews when due. Nothing saved is nothing to do.
func (a *serverACME) attempt(ctx context.Context, force bool) {
	s, dns, problem := a.loadProvider(ctx)
	if problem != acmeOK {
		a.record(time.Time{}, problem)
		return
	}
	if dns == nil {
		return
	}
	// A provider built in the DNS-01 helper holds that process until it is closed.
	if c, ok := dns.(io.Closer); ok {
		defer c.Close()
	}
	var err error
	issuer := a.issuer(s, dns, a.accountKeyPath)
	now := time.Now()
	issued := force
	if force {
		err = issuer.IssueInto(ctx, a.certPath, a.keyPath, a.host(), now)
	} else if a.st.Leader().Active() || secure.ACMERenewOverdue(a.certPath, acmeStandbyWait, now) {
		issued, err = issuer.RenewInto(ctx, a.certPath, a.keyPath, a.host(), now)
	}
	if err != nil {
		a.record(time.Time{}, acmeIssueCertificate)
		return
	}
	if issued && a.served != nil && a.served() != nil {
		a.record(time.Time{}, acmeReloadCertificate)
		return
	}
	if !issued {
		a.record(time.Time{}, acmeOK)
		return
	}
	a.record(now, acmeOK)
	a.log.Info("acme: a certificate for the server's address is served", "address", a.host(), "provider", s.Provider)
	if err := a.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "server.certificate.acme_issued", TargetKind: model.Kind("core.server_certificate"),
			Meta: map[string]any{"address": a.host(), "provider": s.Provider, "renewal": !force}})
		return err
	}); err != nil {
		a.log.Error("server.certificate.acme_issued could not be recorded after the certificate was served", "err", err)
	}
}

func (a *serverACME) record(issued time.Time, problem acmeFailure) {
	if problem != acmeOK {
		a.log.Warn("acme: certificate attempt failed", "cause", string(problem))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lastAttempt = time.Now()
	a.lastErr = string(problem)
	if !issued.IsZero() {
		a.lastIssued = issued
	}
}
