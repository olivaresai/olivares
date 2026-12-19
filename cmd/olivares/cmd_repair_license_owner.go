// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// newRepairLicenseOwnerCmd builds the hidden `__repair-license-owner` subcommand invoked by
// `olivares.service`'s `ExecStartPre=+` (via `/usr/bin/env <binary> __repair-license-owner --data-dir=<data-dir>`
// so SELinux transitions `init_t` -> `bin_t` -> `unconfined_service_t` and keeps `unconfined_service_t`
// across `execve`, rather than `/bin/sh` -> `shell_exec_t` -> `initrc_t` -> confined `olivares_t`).
//
// It repairs only a fixed list of root-owned product license, state, and lock files inside the
// engine's data directory to the data directory's own non-root account. Every path component is
// opened with O_NOFOLLOW via openat; fstat verifies S_ISREG, uid == 0, and nlink == 1; lock files
// must be 0 bytes and every non-lock file is validated against its exact product schema/format
// strictly on the open descriptor before fchown, fchmod, and fsync run on that same descriptor.
// Unrecognized, malformed, symlinked, or hard-linked files (such as a renamed install-manifest.json)
// are left untouched.
func newRepairLicenseOwnerCmd() *cobra.Command {
	var dataDir string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "__repair-license-owner",
		Hidden:      true,
		Args:        cobra.NoArgs,
		Short:       "internal: repair root-owned license and activation lock files before service start",
		Long: "__repair-license-owner is an internal, hidden command run by olivares.service ExecStartPre=+\n" +
			"as root before the engine starts, NOT a user command. It repairs only a fixed list of validated,\n" +
			"regular, single-link, root-owned license, activation, connect, and lock files in the engine's\n" +
			"data directory to the data directory's own non-root account using fd-safe operations.",
		Example: "  # internal use only — olivares.service ExecStartPre=+ runs this as root\n" +
			"  olivares __repair-license-owner --data-dir /var/lib/olivares",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return repairLicenseOwnership(strings.TrimSpace(dataDir), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "Data directory whose root-owned license and lock files to repair")
	return cmd
}

const (
	connectOfflineLeaseFileName          = "offline-lease.json"
	connectOfflineLeasePendingFileName   = "offline-lease-pending.json"
	connectOfflineCourierCounterFileName = "offline-courier-counter.json"
	offlineLeaseRecordSchema             = "olivares.enterprise.offline-lease.v1"
	offlineLeaseRequestSchema            = "olivares.enterprise.offline-lease-request.v1"
)

// repairLicenseEntry defines one allowed file in the pre-start ownership repair list.
type repairLicenseEntry struct {
	subdir    string
	name      string
	maxBytes  int64
	emptyOnly bool // true for advisory flock sentinels (size must be 0)
	chmod0644 bool // true for activation lock files that must stay 0644
	validate  func(data []byte) bool
}

var repairLicenseEntries = []repairLicenseEntry{
	{
		name:     activation.LicenseFile,
		maxBytes: 64 << 10,
		validate: validateLicenseKeyEnvelope,
	},
	{
		name:     activation.RefreshStateFile,
		maxBytes: 64 << 10,
		validate: func(data []byte) bool { return validateJSONSchema(data, activation.RefreshStateSchema) },
	},
	{
		name:     activation.ChannelCredentialFile,
		maxBytes: 4 << 10,
		validate: validateChannelCredentialToken,
	},
	{
		name:      activation.ActivationLockFile,
		emptyOnly: true,
		chmod0644: true,
	},
	{
		name:      activation.RequestLockFile,
		emptyOnly: true,
		chmod0644: true,
	},
	{
		name:     activation.InstanceFingerprintFile,
		maxBytes: 128,
		validate: validateHexFingerprint,
	},
	{
		name:     licenseTrustFileName,
		maxBytes: license.MaxTrustDocumentBytes,
		validate: func(data []byte) bool {
			_, err := license.DecodeTrustDocument(data)
			return err == nil
		},
	},
	{
		name:     activationManifestFile,
		maxBytes: 64 << 10,
		validate: validateActivationManifestJSON,
	},
	{
		subdir:   activation.PublicSubdir,
		name:     activation.LicenseChangedFile,
		maxBytes: 128,
		validate: validateDoorbellTimestamp,
	},
	{
		subdir:   activation.PublicSubdir,
		name:     activation.EditionSwitchRequestFile,
		maxBytes: 128,
		validate: validateDoorbellTimestamp,
	},
	{
		subdir:   connectDirName,
		name:     connectStateFileName,
		maxBytes: connectStateMaxBytes,
		validate: func(data []byte) bool { return validateJSONSchema(data, connectStateSchema) },
	},
	{
		subdir:   connectDirName,
		name:     connectIdentityFileName,
		maxBytes: 8 << 10,
		validate: func(data []byte) bool { return validateJSONSchema(data, connectIdentitySchema) },
	},
	{
		subdir:   connectDirName,
		name:     connectNextKeyFileName,
		maxBytes: 8 << 10,
		validate: func(data []byte) bool { return validateJSONSchema(data, connectIdentitySchema) },
	},
	{
		subdir:   connectDirName,
		name:     connectTokenFileName,
		maxBytes: 4 << 10,
		validate: validateOpaqueToken,
	},
	{
		subdir:    connectDirName,
		name:      connectLockFileName,
		emptyOnly: true,
	},
	{
		subdir:   connectDirName,
		name:     connectOfflineLeaseFileName,
		maxBytes: 32 << 10,
		validate: validateOfflineLeaseRecordJSON,
	},
	{
		subdir:   connectDirName,
		name:     connectOfflineLeasePendingFileName,
		maxBytes: 32 << 10,
		validate: func(data []byte) bool { return validateJSONSchema(data, offlineLeaseRequestSchema) },
	},
	{
		subdir:   connectDirName,
		name:     connectOfflineCourierCounterFileName,
		maxBytes: 1024,
		validate: validateOfflineCourierCounterJSON,
	},
}

// validateLicenseKeyEnvelope accepts only an Ed25519-signed license envelope
// (`base64url(json-object).base64url(64-byte-sig)`) whose decoded payload is either a
// `olivares.commercial.credential.v3` object or a flat v1/v2 license object (`licensee` +
// `issued_at`, with no unrelated `schema`). Plain JSON files such as `install-manifest.json`
// are always rejected.
func validateLicenseKeyEnvelope(data []byte) bool {
	blob := strings.TrimSpace(string(data))
	if blob == "" {
		return false
	}
	payloadB64, sigB64, ok := strings.Cut(blob, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil || len(payload) < 2 {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil || len(obj) == 0 {
		return false
	}
	if rawSchema, hasSchema := obj["schema"]; hasSchema {
		var schema string
		return json.Unmarshal(rawSchema, &schema) == nil && schema == license.CredentialSchemaV3
	}
	var licensee, issuedAt string
	return json.Unmarshal(obj["licensee"], &licensee) == nil && strings.TrimSpace(licensee) != "" &&
		json.Unmarshal(obj["issued_at"], &issuedAt) == nil && strings.TrimSpace(issuedAt) != ""
}

func validateJSONSchema(data []byte, wantSchema string) bool {
	var header struct {
		Schema string `json:"schema"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return false
	}
	return header.Schema == wantSchema
}

func validateActivationManifestJSON(data []byte) bool {
	var header struct {
		Schema  string `json:"schema"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return false
	}
	return header.Schema == "" && header.Version == activationManifestVersion
}

func validateChannelCredentialToken(data []byte) bool {
	tok := strings.TrimSpace(string(data))
	if tok == "" || len(tok) > 2048 || !strings.HasPrefix(tok, activation.ChannelTokenPrefix) {
		return false
	}
	rest := strings.TrimPrefix(tok, activation.ChannelTokenPrefix)
	payloadB64, sigB64, ok := strings.Cut(rest, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return false
	}
	var claims activation.ChannelTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return false
	}
	return claims.Version == 2 && strings.HasPrefix(claims.Subject, "inst_") && strings.TrimSpace(claims.LicenseID) != ""
}

func validateHexFingerprint(data []byte) bool {
	s := strings.TrimSpace(string(data))
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validateDoorbellTimestamp(data []byte) bool {
	s := strings.TrimSpace(string(data))
	if s == "" {
		return true
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

func validateOpaqueToken(data []byte) bool {
	s := strings.TrimSpace(string(data))
	if len(s) < 16 || len(s) > 4096 {
		return false
	}
	seenPad := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '=' {
			seenPad = true
			continue
		}
		if seenPad {
			return false
		}
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' || c == '~' || c == '+' || c == '/'
		if !ok {
			return false
		}
	}
	return true
}

func validateOfflineLeaseRecordJSON(data []byte) bool {
	var rec struct {
		Lease      string `json:"lease"`
		AnchorType string `json:"anchor_type"`
		Seal       string `json:"seal"`
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return false
	}
	switch rec.AnchorType {
	case "tpm2_nv", "pkcs11_hsm", "courier_counter":
	default:
		return false
	}
	if strings.TrimSpace(rec.Seal) == "" {
		return false
	}
	blob := strings.TrimSpace(rec.Lease)
	payloadB64, sigB64, ok := strings.Cut(blob, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil || len(payload) < 2 {
		return false
	}
	return validateJSONSchema(payload, offlineLeaseRecordSchema)
}

func validateOfflineCourierCounterJSON(data []byte) bool {
	var obj map[string]json.RawMessage
	dec := json.NewDecoder(strings.NewReader(string(data)))
	if err := dec.Decode(&obj); err != nil || len(obj) != 1 {
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return false
	}
	raw, ok := obj["counter"]
	if !ok {
		return false
	}
	var counter uint64
	return json.Unmarshal(raw, &counter) == nil
}

func readBoundedFD(r io.Reader, maxBytes int64) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes {
		return nil, false
	}
	return raw, true
}
