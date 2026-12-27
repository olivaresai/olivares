// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/airgap"
)

// A DNS provider whose library opens its own connections is built in air-gap mode only when the
// address it connects to is inside the fence. A public service is never inside it.
func TestAirgapHoldsForADNSProviderThatDialsByItself(t *testing.T) {
	t.Setenv(airgap.EnvAirgap, "1")
	t.Setenv(airgap.EnvAirgapAllowCIDRs, "10.1.0.0/16")
	with := func(name, address string) map[string]string {
		values := map[string]string{}
		fields, alternatives, _ := acmeFields(name)
		for _, f := range fields {
			if !f.Optional || len(alternatives) > 0 && slices.Contains(alternatives[0], f.Name) {
				values[f.Name] = "x"
			}
		}
		if field := acmeOwnConnections[name]; field != "" {
			values[field] = address
		}
		return values
	}
	for name := range acmeOwnConnections {
		if _, err := BuildACMEDNSProvider(name, with(name, "192.0.2.10")); !errors.Is(err, ErrACMEAirgap) {
			t.Errorf("%s outside: %v, want ErrACMEAirgap", name, err)
		}
	}
	for _, tc := range []struct{ name, address string }{
		{"rfc2136", "10.1.2.3"}, {"rfc2136", "[::1]:53"}, {"infoblox", "10.1.2.4"},
	} {
		if _, err := BuildACMEDNSProvider(tc.name, with(tc.name, tc.address)); err != nil {
			t.Errorf("%s at %s: %v", tc.name, tc.address, err)
		}
	}
}

// A provider that gives its library no HTTP client leaves the connections to the library. Each one
// is in acmeOwnConnections, or here because its library sends through Go's default transport, where
// the air-gap fence is. A new one is looked at before it is offered.
func TestEveryDNSProviderLibraryIsPlacedForAirgapMode(t *testing.T) {
	onDefaultTransport := []string{
		"auroradns", "designate", "dnsimple", "edgedns", "edgeone", "ibmcloud", "iij", "iijdpf", "inwx", "jdcloud",
		"linode", "liquidweb", "metaname", "tencentcloud", "ucloud", "ultradns", "vkcloud",
	}
	dir := filepath.Join(legoModuleDir(t), "providers", "dns")
	registry, err := os.ReadFile(filepath.Join(dir, "zz_gen_dns_providers.go"))
	if err != nil {
		t.Fatal(err)
	}
	library := regexp.MustCompile(`(?m)^\s+(?:\w+ )?"((?:github\.com|gopkg\.in|google\.golang\.org|cloud\.google\.com)/[^"]+)"$`)
	helpers := regexp.MustCompile(`^github\.com/(?:go-acme/lego|google|cenkalti/backoff|go-viper/mapstructure|go-jose|pquerna/otp)/`)
	var found []string
	for _, entry := range regexp.MustCompile(`case ((?:"[a-z0-9.-]+",?\s*)+):\s+return (\w+)\.NewDNSProvider\(\)`).FindAllStringSubmatch(string(registry), -1) {
		var source strings.Builder
		if err := filepath.WalkDir(filepath.Join(dir, entry[2]), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			raw, err := os.ReadFile(path)
			source.Write(raw)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		outside := slices.ContainsFunc(library.FindAllStringSubmatch(source.String(), -1), func(m []string) bool { return !helpers.MatchString(m[1]) })
		if !outside || strings.Contains(source.String(), "HTTPClient") {
			continue
		}
		for _, name := range regexp.MustCompile(`[a-z0-9.-]+`).FindAllString(entry[1], -1) {
			if _, _, offered := acmeFields(name); !offered {
				continue
			}
			found = append(found, name)
			if _, own := acmeOwnConnections[name]; !own && !slices.Contains(onDefaultTransport, name) {
				t.Errorf("%s: who opens this provider's connections is not known; read its library", name)
			}
		}
	}
	for _, name := range onDefaultTransport {
		if !slices.Contains(found, name) {
			t.Errorf("%s is listed here and gives its library no reason to be", name)
		}
	}
}
