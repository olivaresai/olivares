// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package editionswitch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

func makeValidPair(t *testing.T, priv ed25519.PrivateKey, pub ed25519.PublicKey, edition, set string, now time.Time) (blob, tok string) {
	t.Helper()
	instanceID := "inst_" + strings.Repeat("a", 32)
	exp := now.Add(72 * time.Hour)
	productID := "self_hosted.business"
	if edition == license.EditionEngineer {
		productID = "self_hosted.engineer"
	}
	kid, err := license.KeyID(pub)
	if err != nil {
		t.Fatal(err)
	}
	cred := map[string]any{
		"schema":          "olivares.commercial.credential.v3",
		"serial":          "v2_test_1",
		"issue_seq":       1,
		"key_id":          kid,
		"key_epoch":       1,
		"issued_at":       now.UTC().Format(time.RFC3339),
		"not_before":      now.UTC().Format(time.RFC3339),
		"entity_id":       "cus_test_1",
		"deployment_id":   instanceID,
		"purpose":         "production",
		"licensee":        map[string]string{"display_name": "Test Org"},
		"support_profile": edition,
		"max_users":       0,
		"clock_policy":    "local",
		"grants": []map[string]any{
			{
				"grant_id":                "g_1",
				"order_line_id":           "ol_1",
				"product_id":              productID,
				"kind":                    "base",
				"cadence":                 "month",
				"paid_through":            exp.UTC().Format(time.RFC3339),
				"expires_at":              exp.UTC().Format(time.RFC3339),
				"issuance_phase":          "term",
				"guarantee_deadline":      nil,
				"promotion_hold_deadline": nil,
				"lease_until":             nil,
			},
		},
	}
	payload, err := json.Marshal(cred)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, payload)
	blob = base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)

	chPayload, err := json.Marshal(activation.ChannelTokenClaims{
		Version:   2,
		Subject:   instanceID,
		LicenseID: "lic_1",
		Set:       set,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	chSig := ed25519.Sign(priv, chPayload)
	tok = activation.ChannelTokenPrefix + base64.RawURLEncoding.EncodeToString(chPayload) + "." + base64.RawURLEncoding.EncodeToString(chSig)
	return blob, tok
}

func TestSP1AndSP3AndB5_APTAndDNFAndZypperExactExecve(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)

	for _, manager := range []string{entitledrepo.ManagerAPT, entitledrepo.ManagerDNF, entitledrepo.ManagerZypper} {
		t.Run(manager, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "var/lib/olivares")
			pubDir := filepath.Join(dataDir, "public")
			if err := os.MkdirAll(pubDir, 0o755); err != nil {
				t.Fatal(err)
			}
			// SP-1: malicious request content must be completely ignored!
			if err := os.WriteFile(filepath.Join(pubDir, activation.EditionSwitchRequestFile), []byte("--package evil; rm -rf /\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(blob+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(tok+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			var calls [][]string
			res, err := Run(context.Background(), Config{
				DataDir:         dataDir,
				RootFS:          root,
				LockPath:        filepath.Join(root, "switch.lock"),
				EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
				ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
				EUID:            func() int { return 0 },
				Now:             func() time.Time { return now.Add(time.Minute) },
				EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
				DetectManager:   func() string { return manager },
				IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
				Exec: func(_ context.Context, name string, args ...string) (string, error) {
					calls = append(calls, append([]string{name}, args...))
					return "", nil
				},
				WaitReady: func(context.Context, string) error { return nil },
			})
			if err != nil {
				t.Fatalf("Run(%s) failed: %v", manager, err)
			}
			if res.Status.Phase != activation.SwitchPhaseDone || res.Status.Edition != license.EditionBusiness {
				t.Fatalf("unexpected final status: %+v", res.Status)
			}
			// SP-3: never invokes sh or passes malicious request content.
			for _, c := range calls {
				if c[0] == "sh" || c[0] == "/bin/sh" || c[0] == "bash" {
					t.Fatalf("SP-3 violation: invoked shell %v", c)
				}
				for _, a := range c {
					if strings.Contains(a, "evil") || strings.Contains(a, "rm -rf") {
						t.Fatalf("SP-1 violation: malicious request text reached argv %v", c)
					}
				}
			}
			if manager == entitledrepo.ManagerAPT {
				// B5: scoped apt-get update MUST include -o APT::Get::List-Cleanup=0!
				wantUpdate := []string{
					"apt-get", "update",
					"-o", "Dir::Etc::sourcelist=" + entitledrepo.APTSources,
					"-o", "Dir::Etc::sourceparts=-",
					"-o", "APT::Get::List-Cleanup=0",
				}
				if len(calls) < 2 || !reflect.DeepEqual(calls[0], wantUpdate) {
					t.Fatalf("B5 violation: got first call %v want %v", calls, wantUpdate)
				}
				wantInstall := []string{"apt-get", "install", "-y", "-o", "Dpkg::Options::=--force-confold", PaidPackage}
				if !reflect.DeepEqual(calls[1], wantInstall) {
					t.Fatalf("SP-3 violation: got install call %v want %v", calls[1], wantInstall)
				}
			}
		})
	}
}

func TestSP2_ForgedDataDirTrustAndSymlinkRefused(t *testing.T) {
	realPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	attackerPub, attackerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	forgedBlob, forgedTok := makeValidPair(t, attackerPriv, attackerPub, license.EditionBusiness, "biz", now)

	root := t.TempDir()
	dataDir := filepath.Join(root, "var/lib/olivares")
	if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Attacker places their own trust root inside engine-writable /var/lib/olivares/license-trust.json.
	if err := os.WriteFile(filepath.Join(dataDir, "license-trust.json"), []byte(`{"keys":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(forgedBlob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(forgedTok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	execCalled := false
	res, err := Run(context.Background(), Config{
		DataDir:         dataDir,
		RootFS:          root,
		LockPath:        filepath.Join(root, "switch.lock"),
		EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
		ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
		EUID:            func() int { return 0 },
		Now:             func() time.Time { return now.Add(time.Minute) },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{realPub} },
		DetectManager:   func() string { return entitledrepo.ManagerAPT },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
		Exec: func(context.Context, string, ...string) (string, error) {
			execCalled = true
			return "", nil
		},
	})
	if err == nil {
		t.Fatal("SP-2 violation: forged license accepted")
	}
	if execCalled {
		t.Fatal("SP-2 violation: package manager executed on untrusted license")
	}
	if res.Status.ErrorCode != activation.SwitchErrLicenseUntrusted {
		t.Fatalf("expected error_code %q, got %+v", activation.SwitchErrLicenseUntrusted, res.Status)
	}

	// Symlink refusal (O_NOFOLLOW).
	_ = os.Remove(filepath.Join(dataDir, "license.key"))
	if err := os.Symlink("/etc/hostname", filepath.Join(dataDir, "license.key")); err != nil {
		t.Fatal(err)
	}
	res2, err2 := Run(context.Background(), Config{
		DataDir:         dataDir,
		RootFS:          root,
		LockPath:        filepath.Join(root, "switch.lock"),
		EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
		ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
		EUID:            func() int { return 0 },
		Now:             func() time.Time { return now.Add(time.Minute) },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{realPub} },
		DetectManager:   func() string { return entitledrepo.ManagerAPT },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
	})
	if err2 == nil || res2.Status.ErrorCode != activation.SwitchErrLicenseSymlink {
		t.Fatalf("expected license_symlink refusal, got err=%v status=%+v", err2, res2.Status)
	}
}

func TestS2F1AndBuilderNote3_SyncAndCleanRemovalOnPaidAndCommunity(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionEngineer, "eng", now)

	// 1. Already on olivares-business with valid credentials -> syncs channel files without running apt-get.
	root := t.TempDir()
	dataDir := filepath.Join(root, "var/lib/olivares")
	_ = os.MkdirAll(filepath.Join(dataDir, "public"), 0o755)
	_ = os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(blob+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(tok+"\n"), 0o600)

	execCalled := false
	res, err := Run(context.Background(), Config{
		DataDir:         dataDir,
		RootFS:          root,
		LockPath:        filepath.Join(root, "switch.lock"),
		EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
		ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
		EUID:            func() int { return 0 },
		Now:             func() time.Time { return now.Add(time.Hour) },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		DetectManager:   func() string { return entitledrepo.ManagerAPT },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return true, nil },
		Exec:            func(context.Context, string, ...string) (string, error) { execCalled = true; return "", nil },
	})
	if err != nil || execCalled || res.Status.Phase != activation.SwitchPhaseDone {
		t.Fatalf("expected silent channel sync on already-installed paid package, err=%v exec=%v status=%+v", err, execCalled, res.Status)
	}
	authPath := filepath.Join(root, strings.TrimPrefix(entitledrepo.APTAuth, "/"))
	if _, err := os.Stat(authPath); err != nil {
		t.Fatalf("expected channel auth synced at %s: %v", authPath, err)
	}

	// 2. License removed on olivares-business -> cleans channel files, writes phase=idle, never uninstalls!
	_ = os.Remove(filepath.Join(dataDir, "license.key"))
	resIdle, err := Run(context.Background(), Config{
		DataDir:         dataDir,
		RootFS:          root,
		LockPath:        filepath.Join(root, "switch.lock"),
		EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
		ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
		EUID:            func() int { return 0 },
		Now:             func() time.Time { return now.Add(2 * time.Hour) },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		DetectManager:   func() string { return entitledrepo.ManagerAPT },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return true, nil },
		Exec:            func(context.Context, string, ...string) (string, error) { execCalled = true; return "", nil },
	})
	if err != nil || execCalled || resIdle.Status.Phase != activation.SwitchPhaseIdle {
		t.Fatalf("expected clean idle removal on paid package, err=%v exec=%v status=%+v", err, execCalled, resIdle.Status)
	}
	if _, err := os.Stat(authPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale channel auth removed, stat err=%v", err)
	}

	// 3. Builder Note #3: Still on Community with leftover channel files + missing/expired license -> cleans leftover channel files!
	_ = os.MkdirAll(filepath.Dir(authPath), 0o755)
	_ = os.WriteFile(authPath, []byte("stale\n"), 0o600)
	_, errComm := Run(context.Background(), Config{
		DataDir:         dataDir,
		RootFS:          root,
		LockPath:        filepath.Join(root, "switch.lock"),
		EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
		ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
		EUID:            func() int { return 0 },
		Now:             func() time.Time { return now.Add(2 * time.Hour) },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		DetectManager:   func() string { return entitledrepo.ManagerAPT },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
	})
	if errComm == nil {
		t.Fatal("expected Community without license to return error")
	}
	if _, err := os.Stat(authPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Builder Note #3 violation: leftover channel auth not cleaned on Community, err=%v", err)
	}
}
