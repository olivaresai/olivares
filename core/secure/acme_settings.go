// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-acme/lego/v4/challenge"

	"github.com/olivaresai/olivares/core/model"
)

// ACMESettings is what an administrator saved for the server to obtain and renew its own
// certificate by ACME DNS-01 (PUT /v1/server/acme), kept beside the TLS files (0600).
// The credential reference selects a record in the engine's sealed secret store.
type ACMESettings struct {
	// Directory is the ACME directory URL; empty is LetsEncryptDirectory.
	Directory string `json:"directory,omitempty"`
	// Email is the ACME account's contact address.
	Email string `json:"email"`
	// Provider names the company's DNS provider (ACMEProviders).
	Provider string `json:"provider"`
	// Namespace identifies the local certificate directory's records in the shared store.
	// An empty value is an installation using the original global Cloudflare token.
	Namespace model.ID `json:"credential_namespace,omitempty"`
	// Generation binds a sealed map to this specific settings write.
	Generation     model.ID `json:"credential_generation,omitempty"`
	CredentialSlot int      `json:"credential_slot,omitempty"`
}

// ACMETokenSecret names the original shared Cloudflare credential for existing installations.
const ACMETokenSecret = model.ACMETokenSecret

// ACMECredentialNamespace reads the local certificate directory's opaque identifier.
// On first save it links a complete new marker into place without replacing another
// writer's marker. This file contains only a random ID, never a credential.
func ACMECredentialNamespace(dir string, create bool) (model.ID, error) {
	path := filepath.Join(dir, "acme-credential-namespace")
	read := func() (model.ID, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		id, err := model.ParseID(strings.TrimSpace(string(b)))
		if err != nil || id.IsZero() {
			return "", errors.New("invalid ACME credential namespace")
		}
		return id, nil
	}
	id, err := read()
	if !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	if !create {
		return "", nil
	}
	if err := EnsureDir(dir); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".acme-namespace-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	id = model.NewID()
	if _, err = f.WriteString(id.String()); err == nil {
		err = syncFile(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	if err := os.Link(f.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	// The name too: what is stored under this namespace is lost with it.
	if err := syncDir(dir); err != nil {
		return "", err
	}
	return read()
}

// ACMEProviders lists the names used by existing clients.
func ACMEProviders() []string {
	catalog := ACMEProviderCatalog()
	names := make([]string, len(catalog))
	for i, p := range catalog {
		names[i] = p.Name
	}
	return names
}

// ACMEDNSProvider accepts the token-only settings of an existing installation.
func ACMEDNSProvider(name, token string) (challenge.Provider, error) {
	return BuildACMEDNSProvider(name, map[string]string{"CF_DNS_API_TOKEN": token})
}

// Check refuses settings the server could not use: an unknown provider, a contact that is not an
// address, a directory that is not an https URL. The message is for the administrator.
func (s ACMESettings) Check() error {
	if problem := s.Problem(); problem != "" {
		return errors.New(problem)
	}
	return nil
}

// Problem is the one sentence that says what is wrong with the settings, or "" when nothing is:
// a sentence chosen here, never the text of another error, so an API can answer it as it is.
func (s ACMESettings) Problem() string {
	if unavailable, ok := acmeUnavailableProvider(s.Provider); ok {
		return s.Provider + " is not available: " + unavailable.Detail
	}
	if _, _, ok := acmeFields(s.Provider); !ok {
		return "provider must be one of: " + strings.Join(ACMEProviders(), ", ")
	}
	if a, err := mail.ParseAddress(s.Email); err != nil || a.Address != s.Email {
		return "email must be one address, the ACME account's contact"
	}
	if s.Directory != "" {
		if u, err := url.Parse(s.Directory); err != nil || u.Scheme != "https" || u.Host == "" {
			return "directory must be the https URL of an ACME directory"
		}
	}
	return ""
}

// ReadACMESettings reads the saved settings; found is false when none were saved.
func ReadACMESettings(path string) (ACMESettings, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ACMESettings{}, false, nil
	}
	if err != nil {
		return ACMESettings{}, false, err
	}
	var s ACMESettings
	if err := json.Unmarshal(raw, &s); err != nil {
		return ACMESettings{}, false, fmt.Errorf("secure: ACME settings %s: %w", path, err)
	}
	if s.Namespace != "" || s.Generation != "" || s.CredentialSlot != 0 {
		for _, id := range []model.ID{s.Namespace, s.Generation} {
			if parsed, err := model.ParseID(id.String()); err != nil || parsed.IsZero() || parsed != id {
				return ACMESettings{}, false, errors.New("invalid ACME credential reference")
			}
		}
		if s.CredentialSlot != 0 && s.CredentialSlot != 1 {
			return ACMESettings{}, false, errors.New("invalid ACME credential slot")
		}
	}
	return s, true, nil
}

// WriteACMESettings saves the settings (0600, atomic).
func WriteACMESettings(path string, s ACMESettings) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeSecret(path, raw)
}

// RemoveACMESettings forgets the settings; none saved is not an error.
func RemoveACMESettings(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
