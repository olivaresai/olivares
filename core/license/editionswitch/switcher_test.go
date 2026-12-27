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
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

func TestSwitchRunsExactPackageManagerCommandsForAPTDNFAndZypper(t *testing.T) {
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
			// Malicious request content must be completely ignored!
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
				Output:    recordedManager(t, manager, "1.0.2", "1.0.2").output,
				WaitReady: func(context.Context, string) error { return nil },
			})
			if err != nil {
				t.Fatalf("Run(%s) failed: %v", manager, err)
			}
			if res.Status.Phase != activation.SwitchPhaseDone || res.Status.Edition != license.EditionBusiness {
				t.Fatalf("unexpected final status: %+v", res.Status)
			}
			// Never invokes sh or passes malicious request content.
			for _, c := range calls {
				if c[0] == "sh" || c[0] == "/bin/sh" || c[0] == "bash" {
					t.Fatalf("invoked a shell %v", c)
				}
				for _, a := range c {
					if strings.Contains(a, "evil") || strings.Contains(a, "rm -rf") {
						t.Fatalf("malicious request text reached argv %v", c)
					}
				}
			}
			if manager == entitledrepo.ManagerAPT {
				// The scoped apt-get update MUST include -o APT::Get::List-Cleanup=0!
				wantUpdate := []string{
					"apt-get", "update",
					"-o", "Dir::Etc::sourcelist=" + entitledrepo.APTSources,
					"-o", "Dir::Etc::sourceparts=-",
					"-o", "APT::Get::List-Cleanup=0",
				}
				if len(calls) < 2 || !reflect.DeepEqual(calls[0], wantUpdate) {
					t.Fatalf("got first call %v want %v", calls, wantUpdate)
				}
				wantInstall := []string{"apt-get", "install", "-y", "-o", "Dpkg::Options::=--force-confold", PaidPackage + "=1.0.2"}
				if !reflect.DeepEqual(calls[1], wantInstall) {
					t.Fatalf("got install call %v want %v", calls[1], wantInstall)
				}
			}
		})
	}
}

func TestSwitchRefusesForgedDataDirTrustAndSymlinks(t *testing.T) {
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
		t.Fatal("forged license accepted")
	}
	if execCalled {
		t.Fatal("package manager executed on untrusted license")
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

func TestSwitchSyncsAndRemovesChannelFilesOnPaidAndCommunity(t *testing.T) {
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

	// 3. Still on Community with leftover channel files + missing/expired license -> cleans leftover channel files!
	_ = os.MkdirAll(filepath.Dir(authPath), 0o755)
	_ = os.WriteFile(authPath, []byte("stale\n"), 0o600)
	resComm, errComm := Run(context.Background(), Config{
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
	if resComm.Status.Phase != activation.SwitchPhaseIdle || resComm.Status.ErrorCode != "" {
		t.Fatalf("a server without a license has no failed switch, got %+v", resComm.Status)
	}
	if st := activation.ReadEditionSwitchStatus(dataDir); st == nil || st.Phase != activation.SwitchPhaseIdle {
		t.Fatalf("the status file says a switch failed: %+v", st)
	}
	if _, err := os.Stat(authPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("leftover channel auth not cleaned on Community, err=%v", err)
	}
}

// The package managers' own answers, recorded on Debian 13 and Ubuntu 24.04 (apt), AlmaLinux 10 (DNF 4.20), Fedora 44
// (DNF 5.4) and openSUSE Leap 16.0 (zypper 1.14) with Olivares AI Community 1.0.2 installed and a channel holding
// olivares-business 1.0.0, 1.0.2 or both.
const (
	aptPolicyOld = "olivares-business:\n  Installed: (none)\n  Candidate: 1.0.0\n  Version table:\n     1.0.0 500\n        500 file:/r/old ./ Packages\n"
	aptPolicyRC  = "olivares-business:\n  Installed: (none)\n  Candidate: 1.0.2~rc.2\n  Version table:\n     1.0.2~rc.2 500\n        500 file:/r/rc ./ Packages\n"
	zypperInfo   = "Refreshing service 'openSUSE'.\nInformation for package olivares-business:\n------------------------------------------\n" +
		"Repository     : olivares-entitled-stable\nName           : olivares-business\nVersion        : %s\nArch           : x86_64\n" +
		"Vendor         : \nInstalled Size : 24 B\nInstalled      : No\nStatus         : not installed\n"
	zypperFound = "Refreshing service 'openSUSE'.\nLoading repository data...\nReading installed packages...\n\n" +
		"S  | Name              | Type    | Version | Arch   | Repository\n" +
		"---+-------------------+---------+---------+--------+-------------------------\n" +
		"   | olivares-business | package | 1.0.2-1 | x86_64 | olivares-entitled-stable\n"
)

func aptPolicy(version string) string {
	return "olivares-business:\n  Installed: (none)\n  Candidate: " + version + "\n  Version table:\n     " + version + " 500\n        500 file:/r/both ./ Packages\n"
}

// exitStatus stands in for *exec.ExitError: a command that ran and exited with this status.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitStatus) ExitCode() int { return int(e) }

type answer struct {
	stdout, stderr string
	err            error
}

// fakeManager answers the switch's package-manager queries from recorded outputs, keyed by the exact argv.
type fakeManager struct {
	t       *testing.T
	answers map[string]answer
}

func (f fakeManager) output(_ context.Context, name string, args ...string) (string, string, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	a, ok := f.answers[key]
	if !ok {
		f.t.Errorf("unexpected package-manager query %q", key)
		return "", "", exitStatus(100)
	}
	return a.stdout, a.stderr, a.err
}

// recordedManager is a package manager on a server running Community `running` whose channel's newest
// olivares-business is `offered` ("" for none), with the answers the real managers gave for the same situation.
func recordedManager(t *testing.T, manager, running, offered string) fakeManager {
	t.Helper()
	a := map[string]answer{}
	// The managers' own version order, as measured: `~` sorts before the release in dpkg and rpm alike.
	older := map[[2]string]bool{{"1.0.0", "1.0.2"}: true, {"1.0.2~rc.2", "1.0.2"}: true, {"1.0.2~rc.1", "1.0.2~rc.2"}: true}
	switch manager {
	case entitledrepo.ManagerAPT:
		a["dpkg-query -W -f=${Version} olivares"] = answer{stdout: running}
		a["apt-cache policy olivares-business"] = answer{}
		if offered != "" {
			a["apt-cache policy olivares-business"] = answer{stdout: aptPolicy(offered)}
			cmp := answer{err: exitStatus(1)}
			if older[[2]string{offered, running}] {
				cmp = answer{}
			}
			a["dpkg --compare-versions "+offered+" lt "+running] = cmp
		}
	case entitledrepo.ManagerDNF, entitledrepo.ManagerZypper:
		a["rpm -q --queryformat "+rpmVersionFormat+" olivares"] = answer{stdout: running}
		atFloor := offered != "" && !older[[2]string{offered, running}]
		if manager == entitledrepo.ManagerDNF {
			newest, floor := "", ""
			if offered != "" {
				// DNF 4 ends the line of a --queryformat that already ends in \n with one more newline.
				newest = offered + "-1\n\n"
			}
			if atFloor {
				floor = offered + "-1\n\n"
			}
			a[dnfNewest] = answer{stdout: newest}
			a[`dnf repoquery -y --quiet --latest-limit=1 --queryformat %{evr}\n --whatprovides olivares-business >= `+running] = answer{stdout: floor}
			break
		}
		a["zypper --non-interactive info olivares-business"] = answer{stdout: "Refreshing service 'openSUSE'.\npackage 'olivares-business' not found.\n"}
		if offered != "" {
			a["zypper --non-interactive info olivares-business"] = answer{stdout: fmt.Sprintf(zypperInfo, offered+"-1")}
		}
		search := answer{stdout: "Refreshing service 'openSUSE'.\nNo matching items found.\n", err: exitStatus(104)}
		if atFloor {
			search = answer{stdout: zypperFound}
		}
		a["zypper --non-interactive search --provides --match-exact olivares-business>="+running] = search
	}
	return fakeManager{t: t, answers: a}
}

// The switch never installs a paid package older than the engine it replaces: it asks the package manager first and
// refuses before any package changes, leaving what the failure paths of the switch leave (channel files written,
// license, credential and refresh state untouched, Community running), and the next run completes the switch once
// the channel offers the matching release.
func TestSwitchNeverInstallsPaidPackageOlderThanEngine(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)

	installs := map[string]func(v, floor string) []string{
		entitledrepo.ManagerAPT: func(v, _ string) []string {
			return []string{"apt-get", "install", "-y", "-o", "Dpkg::Options::=--force-confold", "olivares-business=" + v}
		},
		entitledrepo.ManagerDNF: func(_, floor string) []string {
			return []string{"dnf", "swap", "-y", "olivares", "olivares-business >= " + floor}
		},
		entitledrepo.ManagerZypper: func(_, floor string) []string {
			return []string{"zypper", "--non-interactive", "install", "--force-resolution", "olivares-business>=" + floor}
		},
	}
	cases := []struct {
		name, running, offered string
		wantCode               string // "" when the switch completes
	}{
		{"channel holds only an older release", "1.0.2", "1.0.0", activation.SwitchErrPaidPackageOlder},
		{"channel holds the same release", "1.0.2", "1.0.2", ""},
		{"channel holds a newer release", "1.0.2", "1.0.3", ""},
		{"release candidate is older than its release", "1.0.2", "1.0.2~rc.2", activation.SwitchErrPaidPackageOlder},
		{"release is newer than its candidate", "1.0.2~rc.2", "1.0.2", ""},
		{"later candidate is newer", "1.0.2~rc.1", "1.0.2~rc.2", ""},
		{"channel holds no paid package", "1.0.2", "", activation.SwitchErrPackageSwapFailed},
	}
	for _, manager := range []string{entitledrepo.ManagerAPT, entitledrepo.ManagerDNF, entitledrepo.ManagerZypper} {
		for _, tc := range cases {
			t.Run(manager+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				dataDir := filepath.Join(root, "var/lib/olivares")
				if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
					t.Fatal(err)
				}
				refresh := []byte(`{"schema":"olivares.ai/activation-refresh/v2","state":"active"}` + "\n")
				for name, content := range map[string][]byte{
					"license.key":                    []byte(blob + "\n"),
					activation.ChannelCredentialFile: []byte(tok + "\n"),
					activation.RefreshStateFile:      refresh,
				} {
					if err := os.WriteFile(filepath.Join(dataDir, name), content, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				var calls [][]string
				ready := false
				cfg := Config{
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
					Output:    recordedManager(t, manager, tc.running, tc.offered).output,
					WaitReady: func(context.Context, string) error { ready = true; return nil },
				}
				res, err := Run(context.Background(), cfg)
				want := installs[manager](tc.offered, tc.running)
				installed := false
				for _, c := range calls {
					isInstall := (c[0] == "apt-get" && c[1] == "install") || (c[0] == "dnf" && c[1] == "swap") ||
						(c[0] == "zypper" && slices.Contains(c, "install"))
					if (tc.wantCode != "" && (isInstall || c[0] == "systemctl")) || (isInstall && !reflect.DeepEqual(c, want)) {
						t.Fatalf("unexpected change %v (want only %v, refusal %q)", c, want, tc.wantCode)
					}
					installed = installed || reflect.DeepEqual(c, want)
				}
				if tc.wantCode == "" {
					if err != nil || res.Status.Phase != activation.SwitchPhaseDone || !installed || !ready {
						t.Fatalf("switch did not complete: err=%v status=%+v installed=%v calls=%v", err, res.Status, installed, calls)
					}
					return
				}
				if err == nil || res.Status.Phase != activation.SwitchPhaseFailed || res.Status.ErrorCode != tc.wantCode || ready {
					t.Fatalf("want refusal %q, got err=%v status=%+v ready=%v", tc.wantCode, err, res.Status, ready)
				}
				// What the failure paths of the switch leave: the license, the credential and the refresh state as
				// activate wrote them, and the channel files in place for the retry.
				for name, content := range map[string]string{
					"license.key":                    blob + "\n",
					activation.ChannelCredentialFile: tok + "\n",
					activation.RefreshStateFile:      string(refresh),
				} {
					if got, err := os.ReadFile(filepath.Join(dataDir, name)); err != nil || string(got) != content {
						t.Fatalf("%s changed by the refusal: %v", name, err)
					}
				}
				files, err := entitledrepo.ChannelFilesForOrigin(manager, "https://licenses.olivares.ai", "license", tok, false)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range files {
					if _, err := os.Stat(filepath.Join(root, strings.TrimPrefix(f.Path, "/"))); err != nil {
						t.Fatalf("channel file %s not left for the retry: %v", f.Path, err)
					}
				}
				if tc.wantCode != activation.SwitchErrPaidPackageOlder {
					return
				}
				for _, part := range []string{"olivares-business " + tc.offered, "Olivares AI Community " + tc.running,
					"Nothing was changed", "Olivares AI Business " + tc.running, "sudo olivares activate (it needs no key)", "Settings › Edition"} {
					if !strings.Contains(res.Status.Message, part) {
						t.Fatalf("refusal %q does not say %q", res.Status.Message, part)
					}
				}
				// The retry needs no key again: once the channel offers the matching release, the next run switches.
				calls = nil
				cfg.Output = recordedManager(t, manager, tc.running, tc.running).output
				res, err = Run(context.Background(), cfg)
				if err != nil || res.Status.Phase != activation.SwitchPhaseDone || !ready ||
					!slices.ContainsFunc(calls, func(c []string) bool { return reflect.DeepEqual(c, installs[manager](tc.running, tc.running)) }) {
					t.Fatalf("retry did not complete: err=%v status=%+v calls=%v", err, res.Status, calls)
				}
			})
		}
	}
}

// A query the switch cannot answer refuses before any package changes, with the classification of a failed swap.
func TestSwitchRefusesWhenThePackageManagerCannotAnswer(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionEngineer, "eng", now)
	for _, tc := range []struct {
		manager, failing, stderr, wantCode string
	}{
		{entitledrepo.ManagerAPT, "dpkg-query -W -f=${Version} olivares", "dpkg-query: no packages found matching olivares\n", activation.SwitchErrPackageSwapFailed},
		{entitledrepo.ManagerDNF, dnfNewest,
			"Curl error (6): Could not resolve hostname [Could not resolve host: licenses.olivares.ai]\n", activation.SwitchErrNetworkUnreachable},
		{entitledrepo.ManagerZypper, "zypper --non-interactive search --provides --match-exact olivares-business>=1.0.2",
			"Signature verification failed for file 'repomd.xml'\n", activation.SwitchErrSignatureVerificationFailed},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "var/lib/olivares")
			if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{
				"license.key":                    blob + "\n",
				activation.ChannelCredentialFile: tok + "\n",
				activation.RefreshStateFile:      `{"schema":"olivares.ai/activation-refresh/v2","state":"active"}` + "\n",
			} {
				if err := os.WriteFile(filepath.Join(dataDir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			fake := recordedManager(t, tc.manager, "1.0.2", "1.0.2")
			fake.answers[tc.failing] = answer{stderr: tc.stderr, err: exitStatus(1)}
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
				DetectManager:   func() string { return tc.manager },
				IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
				Exec: func(_ context.Context, name string, args ...string) (string, error) {
					calls = append(calls, append([]string{name}, args...))
					return "", nil
				},
				Output:    fake.output,
				WaitReady: func(context.Context, string) error { t.Fatal("waited for a switch that was refused"); return nil },
			})
			if err == nil || res.Status.ErrorCode != tc.wantCode {
				t.Fatalf("want refusal %q, got err=%v status=%+v", tc.wantCode, err, res.Status)
			}
			for _, c := range calls {
				if slices.Contains(c, "install") || slices.Contains(c, "swap") || c[0] == "systemctl" {
					t.Fatalf("changed a package after a failed query: %v", c)
				}
			}
		})
	}
}

// The reason a switch stopped is the one a person can act on: the package manager busy with another operation, and a
// channel apt could not reach (apt-get update exits 0 and only warns, so the channel then «offers nothing»). The
// stderr lines are the managers' own (LC_ALL=C), as measured; nothing is installed and nothing restarted.
func TestSwitchNamesABusyPackageManagerAndAnUnreachableChannel(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)
	aptUpdate := "apt-get update -o Dir::Etc::sourcelist=" + entitledrepo.APTSources + " -o Dir::Etc::sourceparts=- -o APT::Get::List-Cleanup=0"
	for _, tc := range []struct {
		name, manager string
		exec          map[string]answer // Exec answers by argv; any other Exec succeeds
		output        map[string]answer // overrides of the recorded manager's answers
		offered       string
		wantCode      string
		wantSays      string
	}{
		{
			name: "apt could not reach the channel", manager: entitledrepo.ManagerAPT, offered: "",
			exec:     map[string]answer{aptUpdate: {stderr: aptRefused}},
			wantCode: activation.SwitchErrNetworkUnreachable, wantSays: "Unable to connect to 127.0.0.1:1",
		},
		{
			name: "apt's channel door answered 503", manager: entitledrepo.ManagerAPT, offered: "",
			exec:     map[string]answer{aptUpdate: {stderr: aptDoorDown}},
			wantCode: activation.SwitchErrNetworkUnreachable, wantSays: "503  Service Unavailable",
		},
		{
			name: "apt held by another operation", manager: entitledrepo.ManagerAPT, offered: "1.0.2",
			exec:     map[string]answer{"apt-get install -y -o Dpkg::Options::=--force-confold olivares-business=1.0.2": {stderr: aptLocked, err: exitStatus(100)}},
			wantCode: activation.SwitchErrPackageManagerBusy, wantSays: "Could not get lock /var/lib/dpkg/lock-frontend",
		},
		{
			name: "dnf 4 could not reach the channel", manager: entitledrepo.ManagerDNF, offered: "1.0.2",
			output:   map[string]answer{dnfNewest: {stderr: dnf4Unreachable, err: exitStatus(1)}},
			wantCode: activation.SwitchErrNetworkUnreachable, wantSays: "Cannot download repomd.xml",
		},
		{
			name: "dnf 5 could not reach the channel", manager: entitledrepo.ManagerDNF, offered: "1.0.2",
			output:   map[string]answer{dnfNewest: {stderr: dnf5DoorDown, err: exitStatus(1)}},
			wantCode: activation.SwitchErrNetworkUnreachable, wantSays: "Usable URL not found",
		},
		{
			name: "apt's lists held by another update", manager: entitledrepo.ManagerAPT, offered: "1.0.2",
			exec:     map[string]answer{aptUpdate: {stderr: aptListsLocked, err: exitStatus(100)}},
			wantCode: activation.SwitchErrPackageManagerBusy, wantSays: "Could not get lock /var/lib/apt/lists/lock",
		},
		{
			name: "zypper could not reach the channel", manager: entitledrepo.ManagerZypper, offered: "1.0.2",
			exec: map[string]answer{"zypper --non-interactive --gpg-auto-import-keys refresh " + strings.Join(entitledrepo.RepositoryIDs(), " "): {
				stderr: zypperDoorDown, err: exitStatus(4)}},
			wantCode: activation.SwitchErrNetworkUnreachable, wantSays: "temporarily unaccessible",
		},
		{
			name: "zypper held by another operation", manager: entitledrepo.ManagerZypper, offered: "1.0.2",
			exec: map[string]answer{"zypper --non-interactive --gpg-auto-import-keys refresh " + strings.Join(entitledrepo.RepositoryIDs(), " "): {
				stderr: zypperLocked, err: exitStatus(7)}},
			wantCode: activation.SwitchErrPackageManagerBusy, wantSays: "System management is locked",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "var/lib/olivares")
			if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{
				"license.key":                    blob + "\n",
				activation.ChannelCredentialFile: tok + "\n",
				activation.RefreshStateFile:      `{"schema":"olivares.ai/activation-refresh/v2","state":"active"}` + "\n",
			} {
				if err := os.WriteFile(filepath.Join(dataDir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			fake := recordedManager(t, tc.manager, "1.0.2", tc.offered)
			for k, v := range tc.output {
				fake.answers[k] = v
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
				DetectManager:   func() string { return tc.manager },
				IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
				Exec: func(_ context.Context, name string, args ...string) (string, error) {
					argv := append([]string{name}, args...)
					calls = append(calls, argv)
					if a, ok := tc.exec[strings.Join(argv, " ")]; ok {
						return a.stderr, a.err
					}
					return "", nil
				},
				Output:    fake.output,
				WaitReady: func(context.Context, string) error { t.Fatal("waited for a switch that stopped"); return nil },
			})
			if err == nil || res.Status.Phase != activation.SwitchPhaseFailed || res.Status.ErrorCode != tc.wantCode {
				t.Fatalf("want %q, got err=%v status=%+v", tc.wantCode, err, res.Status)
			}
			if !strings.Contains(res.Status.Message, tc.wantSays) {
				t.Fatalf("status message %q does not carry the package manager's answer %q", res.Status.Message, tc.wantSays)
			}
			for _, c := range calls {
				if c[0] == "systemctl" {
					t.Fatalf("restarted after a stopped switch: %v", c)
				}
			}
		})
	}
}

// dnfNewest is the switch's first dnf query, the newest paid package the entitled repositories offer.
const dnfNewest = `dnf repoquery -y --refresh --quiet --latest-limit=1 --queryformat %{evr}\n ` +
	`--setopt=olivares-entitled-security.skip_if_unavailable=False --setopt=olivares-entitled-stable.skip_if_unavailable=False olivares-business`

// What the package managers said on stderr, LC_ALL=C.UTF-8, run in containers of Debian 13 (apt 3.0), AlmaLinux 9
// (dnf 4.12), Fedora 44 (dnf 5.4, with the switch's skip_if_unavailable=False) and openSUSE Leap 16.0 (zypper 1.14):
// the channel's address refusing connections or its door answering 503, and another operation holding the lock.
const (
	aptRefused = "W: Failed to fetch https://127.0.0.1:1/connect/v2/apt/dists/entitled-security/InRelease  Unable to connect to 127.0.0.1:1:\n" +
		"W: Failed to fetch https://127.0.0.1:1/connect/v2/apt/dists/entitled-stable/InRelease  Unable to connect to 127.0.0.1:1:\n" +
		"W: Some index files failed to download. They have been ignored, or old ones used instead.\n"
	aptDoorDown = "W: Failed to fetch http://127.0.0.1:43563/connect/v2/apt/dists/entitled-security/InRelease  503  Service Unavailable [IP: 127.0.0.1 43563]\n" +
		"W: Failed to fetch http://127.0.0.1:43563/connect/v2/apt/dists/entitled-stable/InRelease  503  Service Unavailable [IP: 127.0.0.1 43563]\n" +
		"W: Some index files failed to download. They have been ignored, or old ones used instead.\n"
	aptLocked = "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 63 (apt-get)\n" +
		"E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend), is another process using it?\n"
	aptListsLocked = "E: Could not get lock /var/lib/apt/lists/lock. It is held by process 7 (perl)\nE: Unable to lock directory /var/lib/apt/lists/\n"
	dnf5DoorDown   = "Failed to download metadata (baseurl: \"http://127.0.0.1:40261/entitled-stable\") for repository \"olivares-entitled-stable\": " +
		"Usable URL not found\n"
	dnf4Unreachable = "Error: Failed to download metadata for repo 'olivares-entitled-stable': Cannot download repomd.xml: " +
		"Cannot download repodata/repomd.xml: All mirrors were tried\n"
	zypperDoorDown = "Repository 'Olivares AI entitled security' is invalid.\n" +
		"[olivares-entitled-security|http://127.0.0.1:43563/connect/v2/dnf/entitled-security] Failed to retrieve new repository metadata.\n" +
		"History:\n - [|] Error trying to read from 'http://127.0.0.1:43563/connect/v2/dnf/entitled-security'\n" +
		" - Location 'http://127.0.0.1:43563/connect/v2/dnf/entitled-security/content' is temporarily unaccessible.\n" +
		"Please check if the URIs defined for this repository are pointing to a valid repository.\n" +
		"Could not refresh the repositories because of errors.\n"
	zypperLocked = "System management is locked by the application with pid 75 (zypper).\nClose this application before trying again.\n"
)

// A switch that stopped leaves one status, also where another program makes the switch (the edition step of Olivares AI
// Server): the code its caller knows, or the one the package manager's words name, and those words without a token. The
// token here holds the word "signature": what a token spells never picks the code.
func TestFailedKeepsTheCallersCodeOrReadsItAndHidesTheToken(t *testing.T) {
	const reason = "password=och2.payload.signature Failed to download metadata for repo 'olivares-entitled-stable'"
	want := activation.EditionSwitchStatus{
		Phase:     activation.SwitchPhaseFailed,
		Edition:   license.EditionEngineer,
		ErrorCode: activation.SwitchErrNetworkUnreachable,
		Message:   "password=[redacted] Failed to download metadata for repo 'olivares-entitled-stable'",
	}
	if got := Failed(license.EditionEngineer, "", reason); got != want {
		t.Errorf("Failed without a code = %+v, want %+v", got, want)
	}
	want.ErrorCode = activation.SwitchErrPaidPackageOlder
	if got := Failed(license.EditionEngineer, activation.SwitchErrPaidPackageOlder, reason); got != want {
		t.Errorf("Failed with a code = %+v, want %+v", got, want)
	}
}

func TestPostgresSnapshotPrecheckRefusesBeforePackageSwap(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)

	setupHost := func(t *testing.T, envContent string, createPGDir, createSavedAdmin bool) (root, dataDir string) {
		t.Helper()
		root = t.TempDir()
		dataDir = filepath.Join(root, "var/lib/olivares")
		if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(blob+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(tok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if envContent != "" {
			envPath := filepath.Join(root, "etc/olivares/olivares.env")
			if err := os.MkdirAll(filepath.Dir(envPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(envPath, []byte(envContent), 0o640); err != nil {
				t.Fatal(err)
			}
		}
		if createPGDir {
			pgDir := filepath.Join(dataDir, "postgres")
			if err := os.MkdirAll(pgDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if createSavedAdmin {
				if err := os.WriteFile(filepath.Join(pgDir, "admin.dsn"), []byte("postgres://admin@127.0.0.1/olivares\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		return root, dataDir
	}

	hasPgDump := func(string) (string, error) { return "/usr/bin/pg_dump", nil }
	noPgDump := func(string) (string, error) { return "", errors.New("not found") }

	for _, manager := range []string{entitledrepo.ManagerAPT, entitledrepo.ManagerDNF, entitledrepo.ManagerZypper} {
		t.Run("missing admin-dsn refuses before swap on "+manager, func(t *testing.T) {
			root, dataDir := setupHost(t, "OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=postgres://app@127.0.0.1/olivares\"\n", false, false)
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
				LookPath:        hasPgDump,
				Exec: func(_ context.Context, name string, args ...string) (string, error) {
					calls = append(calls, append([]string{name}, args...))
					return "", nil
				},
				Output:    recordedManager(t, manager, "1.0.2", "1.0.2").output,
				WaitReady: func(context.Context, string) error { return nil },
			})
			if err == nil {
				t.Fatalf("expected refusal on %s when PostgreSQL lacks --admin-dsn", manager)
			}
			if len(calls) != 0 {
				t.Fatalf("package manager executed before refusal on %s: %v", manager, calls)
			}
			if res.Status.Phase != activation.SwitchPhaseFailed || res.Status.ErrorCode != activation.SwitchErrPackageSwapFailed {
				t.Fatalf("unexpected status on %s: %+v", manager, res.Status)
			}
			for _, want := range []string{"--admin-dsn", "/etc/olivares/olivares.env"} {
				if !strings.Contains(err.Error(), want) || !strings.Contains(res.Status.Message, want) {
					t.Errorf("refusal on %s missing %q: err=%q status=%q", manager, want, err.Error(), res.Status.Message)
				}
			}
			// Status file for the console UI must carry the refusal message.
			st := activation.ReadEditionSwitchStatus(dataDir)
			if st == nil || st.Phase != activation.SwitchPhaseFailed || !strings.Contains(st.Message, "--admin-dsn") {
				t.Fatalf("console status file missing refusal on %s: st=%+v", manager, st)
			}
			// No channel files written before refusal.
			for _, p := range entitledrepo.ChannelPaths(manager) {
				if _, serr := os.Stat(filepath.Join(root, strings.TrimPrefix(p, "/"))); !errors.Is(serr, os.ErrNotExist) {
					t.Errorf("channel file %s written despite pre-check refusal on %s", p, manager)
				}
			}
		})
	}

	cases := []struct {
		name             string
		env              string
		pgDir            bool
		savedAdmin       bool
		paidInstalled    bool
		lookPath         func(string) (string, error)
		wantErr          string
		wantExecNonEmpty bool
	}{
		{
			name:     "missing pg_dump with admin-dsn refuses before swap",
			env:      "OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=file:/etc/olivares/app.dsn --admin-dsn=file:/etc/olivares/admin.dsn\"\n",
			lookPath: noPgDump,
			wantErr:  "pg_dump",
		},
		{
			name:     "quickstart postgres dir without saved admin.dsn refuses",
			pgDir:    true,
			lookPath: hasPgDump,
			wantErr:  "--admin-dsn",
		},
		{
			name:             "quickstart postgres dir with saved admin.dsn and pg_dump proceeds",
			pgDir:            true,
			savedAdmin:       true,
			lookPath:         hasPgDump,
			wantExecNonEmpty: true,
		},
		{
			name:             "postgres with admin-dsn and pg_dump proceeds",
			env:              "OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=file:/etc/olivares/app.dsn --admin-dsn=file:/etc/olivares/admin.dsn\"\n",
			lookPath:         hasPgDump,
			wantExecNonEmpty: true,
		},
		{
			name:             "postgres with allow-privileged-db-role and pg_dump proceeds",
			env:              "OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=file:/etc/olivares/app.dsn --allow-privileged-db-role\"\n",
			lookPath:         hasPgDump,
			wantExecNonEmpty: true,
		},
		{
			name:     "postgres with allow-privileged-db-role but missing pg_dump refuses",
			env:      "OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=file:/etc/olivares/app.dsn --allow-privileged-db-role=true\"\n",
			lookPath: noPgDump,
			wantErr:  "pg_dump",
		},
		{
			name:             "sqlite without pg_dump proceeds",
			env:              "OLIVARES_EXTRA_ARGS=\n",
			lookPath:         noPgDump,
			wantExecNonEmpty: true,
		},
		{
			name:             "already installed paid package skips swap precheck and syncs channel",
			env:              "OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=file:/etc/olivares/app.dsn\"\n",
			paidInstalled:    true,
			lookPath:         noPgDump,
			wantExecNonEmpty: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, dataDir := setupHost(t, tc.env, tc.pgDir, tc.savedAdmin)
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
				DetectManager:   func() string { return entitledrepo.ManagerAPT },
				IsPaidInstalled: func(context.Context, string) (bool, error) { return tc.paidInstalled, nil },
				LookPath:        tc.lookPath,
				Exec: func(_ context.Context, name string, args ...string) (string, error) {
					calls = append(calls, append([]string{name}, args...))
					return "", nil
				},
				Output:    recordedManager(t, entitledrepo.ManagerAPT, "1.0.2", "1.0.2").output,
				WaitReady: func(context.Context, string) error { return nil },
			})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got err=%v, want error containing %q", err, tc.wantErr)
				}
				if len(calls) != 0 {
					t.Fatalf("expected zero package calls on refusal, got %v", calls)
				}
				if res.Status.Phase != activation.SwitchPhaseFailed {
					t.Fatalf("expected failed status, got %+v", res.Status)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Status.Phase != activation.SwitchPhaseDone {
				t.Fatalf("expected done status, got %+v", res.Status)
			}
			if tc.wantExecNonEmpty && len(calls) == 0 {
				t.Fatal("expected package manager calls, got none")
			}
			if !tc.wantExecNonEmpty && len(calls) != 0 {
				t.Fatalf("expected no package manager calls, got %v", calls)
			}
		})
	}
}

// A server with no license file, as after `olivares deactivate`, has no switch to make: the state it
// shows is idle, never a failed switch, and the command's own error stays.
func TestSwitchWithNoLicenseShowsNoFailedSwitch(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "var/lib/olivares")
	if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), Config{
		DataDir:         dataDir,
		RootFS:          root,
		LockPath:        filepath.Join(root, "switch.lock"),
		EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
		ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
		EUID:            func() int { return 0 },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		DetectManager:   func() string { return entitledrepo.ManagerAPT },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
		Exec:            func(context.Context, string, ...string) (string, error) { return "", errors.New("must not run") },
	})
	if err == nil {
		t.Fatal("the command's error is gone")
	}
	on := activation.ReadEditionSwitchStatus(dataDir)
	if res.Status.Phase != activation.SwitchPhaseIdle || on == nil || on.Phase != activation.SwitchPhaseIdle || on.ErrorCode != "" ||
		strings.Contains(on.Message, "license.key") {
		t.Fatalf("status %+v, on disk %+v; want idle", res.Status, on)
	}
}

func TestSwitchReconcilesLicenseChangeArrivingWhileRunning(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	engBlob, engTok := makeValidPair(t, priv, pub, license.EditionEngineer, "eng", now)
	bizBlob, bizTok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)

	t.Run("engineer to business mid-swap reconciles in second pass", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "var/lib/olivares")
		if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(engBlob+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(engTok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		paidInstalled := false
		checkCalls := 0
		res, err := Run(context.Background(), Config{
			DataDir:        dataDir,
			RootFS:         root,
			LockPath:       filepath.Join(root, "switch.lock"),
			EtcTrustPath:   filepath.Join(root, "etc/olivares/license-trust.json"),
			ServiceEnvPath: filepath.Join(root, "etc/olivares/license-service.env"),
			EUID:           func() int { return 0 },
			Now:            func() time.Time { return now.Add(time.Minute) },
			EmbeddedKeys:   func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
			DetectManager:  func() string { return entitledrepo.ManagerAPT },
			IsPaidInstalled: func(context.Context, string) (bool, error) {
				checkCalls++
				return paidInstalled, nil
			},
			Exec: func(_ context.Context, name string, args ...string) (string, error) {
				if name == "apt-get" && len(args) > 0 && args[0] == "install" {
					paidInstalled = true
					// A Business license arrives while the Engineer swap is still running.
					if werr := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(bizBlob+"\n"), 0o600); werr != nil {
						return "", werr
					}
					if werr := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(bizTok+"\n"), 0o600); werr != nil {
						return "", werr
					}
				}
				return "", nil
			},
			Output:    recordedManager(t, entitledrepo.ManagerAPT, "1.0.5", "1.0.6").output,
			WaitReady: func(context.Context, string) error { return nil },
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if checkCalls != 2 {
			t.Fatalf("expected 2 passes, got %d", checkCalls)
		}
		if res.Status.Phase != activation.SwitchPhaseDone || res.Status.Edition != license.EditionBusiness {
			t.Fatalf("expected reconciled business done status, got %+v", res.Status)
		}
		onDisk := activation.ReadEditionSwitchStatus(dataDir)
		if onDisk == nil || onDisk.Phase != activation.SwitchPhaseDone || onDisk.Edition != license.EditionBusiness {
			t.Fatalf("status on disk = %+v, want done/business", onDisk)
		}
		authPath := filepath.Join(root, strings.TrimPrefix(entitledrepo.APTAuth, "/"))
		rawAuth, err := os.ReadFile(authPath)
		if err != nil || !strings.Contains(string(rawAuth), bizTok) {
			t.Fatalf("expected channel auth to hold new business token, got err=%v", err)
		}
	})

	t.Run("license removed mid-swap cleans channel in second pass", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "var/lib/olivares")
		if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(engBlob+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(engTok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		paidInstalled := false
		res, err := Run(context.Background(), Config{
			DataDir:        dataDir,
			RootFS:         root,
			LockPath:       filepath.Join(root, "switch.lock"),
			EtcTrustPath:   filepath.Join(root, "etc/olivares/license-trust.json"),
			ServiceEnvPath: filepath.Join(root, "etc/olivares/license-service.env"),
			EUID:           func() int { return 0 },
			Now:            func() time.Time { return now.Add(time.Minute) },
			EmbeddedKeys:   func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
			DetectManager:  func() string { return entitledrepo.ManagerAPT },
			IsPaidInstalled: func(context.Context, string) (bool, error) {
				return paidInstalled, nil
			},
			Exec: func(_ context.Context, name string, args ...string) (string, error) {
				if name == "apt-get" && len(args) > 0 && args[0] == "install" {
					paidInstalled = true
					_ = os.Remove(filepath.Join(dataDir, "license.key"))
					_ = os.Remove(filepath.Join(dataDir, activation.ChannelCredentialFile))
				}
				return "", nil
			},
			Output:    recordedManager(t, entitledrepo.ManagerAPT, "1.0.5", "1.0.6").output,
			WaitReady: func(context.Context, string) error { return nil },
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if res.Status.Phase != activation.SwitchPhaseIdle {
			t.Fatalf("expected idle after concurrent license removal, got %+v", res.Status)
		}
		authPath := filepath.Join(root, strings.TrimPrefix(entitledrepo.APTAuth, "/"))
		if _, err := os.Stat(authPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected channel auth removed after concurrent uninstall, stat err=%v", err)
		}
	})

	t.Run("continuous churn is bounded by maxSwitchPasses", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "var/lib/olivares")
		if err := os.MkdirAll(filepath.Join(dataDir, "public"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(bizBlob+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(bizTok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		passes := 0
		res, err := Run(context.Background(), Config{
			DataDir:        dataDir,
			RootFS:         root,
			LockPath:       filepath.Join(root, "switch.lock"),
			EtcTrustPath:   filepath.Join(root, "etc/olivares/license-trust.json"),
			ServiceEnvPath: filepath.Join(root, "etc/olivares/license-service.env"),
			EUID:           func() int { return 0 },
			Now:            func() time.Time { return now.Add(time.Minute) },
			EmbeddedKeys:   func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
			DetectManager:  func() string { return entitledrepo.ManagerAPT },
			IsPaidInstalled: func(context.Context, string) (bool, error) {
				passes++
				// Mutate license.changed on every pass (advancing mtime explicitly so coarse-tick
				// filesystems always observe the change) to simulate continuous churn.
				lcPath := filepath.Join(dataDir, "public", activation.LicenseChangedFile)
				mt := now.Add(time.Duration(passes) * time.Second)
				_ = os.WriteFile(lcPath, []byte(mt.Format(time.RFC3339Nano)+"\n"), 0o600)
				_ = os.Chtimes(lcPath, mt, mt)
				return true, nil
			},
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if passes != maxSwitchPasses {
			t.Fatalf("passes = %d, want maxSwitchPasses (%d)", passes, maxSwitchPasses)
		}
		if res.Status.Phase != activation.SwitchPhaseDone {
			t.Fatalf("expected terminal done status at pass cap, got %+v", res.Status)
		}
	})
}
