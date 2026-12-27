// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/olivaresai/olivares/sdk/netbind"
)

const (
	// EnvAirgap enables fail-closed zero-egress air-gap mode when set to a truthy boolean (e.g. "1" or "true").
	EnvAirgap = netbind.EnvAirgap
	// EnvAirgapAllowCIDRs lists comma- or whitespace-separated CIDR prefixes or IPs
	// permitted for local/LAN infrastructure (e.g., local inference endpoints, LDAP/OIDC IdPs)
	// while air-gap mode is active. Loopback is always permitted.
	EnvAirgapAllowCIDRs = netbind.EnvAirgapAllowCIDRs
	// EnvToolMirrorDir points to the verified local AI tool mirror directory.
	EnvToolMirrorDir = "OLIVARES_TOOL_MIRROR_DIR"
	// EnvTPMNvIndex configures the TPM 2.0 NV monotonic counter index for hardware-anchored offline leases.
	EnvTPMNvIndex = "OLIVARES_AIRGAP_TPM_NV_INDEX"
)

var activeFlag atomic.Bool

// SetActive records whether air-gap mode has been explicitly activated for the
// current process (from OLIVARES_AIRGAP=1 or server configuration).
func SetActive(on bool) {
	activeFlag.Store(on)
	if !on {
		activeGuard.Store(nil)
	}
}

// Active reports whether air-gap mode was activated via SetActive or OLIVARES_AIRGAP.
func Active() bool {
	return activeFlag.Load() || Enabled()
}

// Enabled reports whether OLIVARES_AIRGAP is set to a truthy boolean in the process environment.
func Enabled() bool {
	return EnabledFrom(os.Getenv)
}

// EnabledFrom reports whether EnvAirgap is set to a truthy boolean in getenv.
func EnabledFrom(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	raw := strings.TrimSpace(getenv(EnvAirgap))
	if raw == "" {
		return false
	}
	on, err := strconv.ParseBool(raw)
	return err == nil && on
}

// AllowCIDRsFrom parses EnvAirgapAllowCIDRs from getenv.
func AllowCIDRsFrom(getenv func(string) string) ([]netip.Prefix, error) {
	if getenv == nil {
		return nil, nil
	}
	return ParseAllowCIDRs(getenv(EnvAirgapAllowCIDRs))
}

// ParseAllowCIDRs parses a comma- or whitespace-separated list of CIDR prefixes
// or single IP addresses (normalized to /32 or /128).
func ParseAllowCIDRs(raw string) ([]netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
	})
	out := make([]netip.Prefix, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.ContainsRune(p, '/') {
			pfx, err := netip.ParsePrefix(p)
			if err != nil {
				return nil, fmt.Errorf("airgap: invalid CIDR %q in %s: %w", p, EnvAirgapAllowCIDRs, err)
			}
			out = append(out, pfx.Masked())
			continue
		}
		addr, err := netip.ParseAddr(p)
		if err != nil {
			return nil, fmt.Errorf("airgap: invalid IP/CIDR %q in %s: %w", p, EnvAirgapAllowCIDRs, err)
		}
		addr = addr.Unmap()
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out, nil
}
