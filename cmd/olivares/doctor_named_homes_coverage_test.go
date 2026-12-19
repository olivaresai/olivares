// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestDoctorSELinuxNamedHomesCoverage(t *testing.T) {
	origHook := doctorNamedHomes
	t.Cleanup(func() { doctorNamedHomes = origHook })

	tenantID := model.NewTenantID()
	enforcingRead := func(path string) ([]byte, error) {
		if path == selinuxEnforcePath {
			return []byte("1\n"), nil
		}
		return nil, fs.ErrNotExist
	}
	permissiveRead := func(path string) ([]byte, error) {
		if path == selinuxEnforcePath {
			return []byte("0\n"), nil
		}
		return nil, fs.ErrNotExist
	}
	missingRead := func(string) ([]byte, error) {
		return nil, fs.ErrNotExist
	}
	policyInstalledStat := func(path string) (fs.FileInfo, error) {
		for _, candidate := range selinuxPolicyPackages {
			if path == candidate {
				return nil, nil
			}
		}
		return nil, fs.ErrNotExist
	}
	policyMissingStat := func(string) (fs.FileInfo, error) {
		return nil, fs.ErrNotExist
	}

	makeStoreDir := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, coreStoreFile), []byte("sqlite"), 0o600); err != nil {
			t.Fatalf("write store placeholder: %v", err)
		}
		return dir
	}

	cases := []struct {
		name          string
		deps          doctorDeps
		setupDir      func(t *testing.T) string
		homesFn       func(context.Context, string) ([]sessions.NamedHomeLabel, error)
		wantStatus    string
		wantDetailSub string
		wantRemedySub string
	}{
		{
			name:          "missing deps returns unknown",
			deps:          doctorDeps{},
			setupDir:      func(t *testing.T) string { return t.TempDir() },
			wantStatus:    "unknown",
			wantDetailSub: "cannot read the host's SELinux state",
			wantRemedySub: "olivares doctor as root",
		},
		{
			name:          "empty dataDir returns unknown",
			deps:          doctorDeps{readFile: enforcingRead, stat: policyInstalledStat},
			setupDir:      func(t *testing.T) string { return "" },
			wantStatus:    "unknown",
			wantDetailSub: "cannot read the host's SELinux state",
		},
		{
			name:          "SELinux off returns not_applicable",
			deps:          doctorDeps{readFile: missingRead, stat: policyInstalledStat},
			setupDir:      makeStoreDir,
			wantStatus:    "not_applicable",
			wantDetailSub: "SELinux is off",
		},
		{
			name:          "SELinux permissive returns not_applicable",
			deps:          doctorDeps{readFile: permissiveRead, stat: policyInstalledStat},
			setupDir:      makeStoreDir,
			wantStatus:    "not_applicable",
			wantDetailSub: "SELinux is permissive",
		},
		{
			name:          "policy package missing returns not_applicable",
			deps:          doctorDeps{readFile: enforcingRead, stat: policyMissingStat},
			setupDir:      makeStoreDir,
			wantStatus:    "not_applicable",
			wantDetailSub: "olivares-selinux",
		},
		{
			name:          "no store in dataDir returns not_applicable",
			deps:          doctorDeps{readFile: enforcingRead, stat: policyInstalledStat},
			setupDir:      func(t *testing.T) string { return t.TempDir() },
			wantStatus:    "not_applicable",
			wantDetailSub: "no configured store",
		},
		{
			name:     "refused named homes returns fail with remediation",
			deps:     doctorDeps{readFile: enforcingRead, stat: policyInstalledStat},
			setupDir: makeStoreDir,
			homesFn: func(context.Context, string) ([]sessions.NamedHomeLabel, error) {
				return []sessions.NamedHomeLabel{
					{
						Tenant:  tenantID,
						Profile: "claude-team",
						Home:    "/srv/claude-home",
						Type:    "var_t",
						Command: "sudo semanage fcontext -a -e /home /srv/claude-home",
					},
				}, nil
			},
			wantStatus:    "fail",
			wantDetailSub: "provider profile claude-team",
			wantRemedySub: "semanage fcontext",
		},
		{
			name:     "lookup error returns unknown",
			deps:     doctorDeps{readFile: enforcingRead, stat: policyInstalledStat},
			setupDir: makeStoreDir,
			homesFn: func(context.Context, string) ([]sessions.NamedHomeLabel, error) {
				return nil, errors.New("store locked")
			},
			wantStatus:    "unknown",
			wantDetailSub: "store locked",
			wantRemedySub: "olivares doctor as root",
		},
		{
			name:     "no refused named homes returns pass",
			deps:     doctorDeps{readFile: enforcingRead, stat: policyInstalledStat},
			setupDir: makeStoreDir,
			homesFn: func(context.Context, string) ([]sessions.NamedHomeLabel, error) {
				return nil, nil
			},
			wantStatus:    "pass",
			wantDetailSub: "no provider profile's named HOME",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.homesFn != nil {
				doctorNamedHomes = tc.homesFn
			} else {
				doctorNamedHomes = func(context.Context, string) ([]sessions.NamedHomeLabel, error) {
					t.Fatal("doctorNamedHomes should not be called in this case")
					return nil, nil
				}
			}
			got := doctorSELinuxNamedHomes(context.Background(), tc.deps, tc.setupDir(t))
			if got.Name != "selinux-named-homes" {
				t.Errorf("Name = %q, want selinux-named-homes", got.Name)
			}
			if got.Status != tc.wantStatus {
				t.Errorf("Status = %q, want %q (detail=%q)", got.Status, tc.wantStatus, got.Detail)
			}
			if tc.wantDetailSub != "" && !strings.Contains(got.Detail, tc.wantDetailSub) {
				t.Errorf("Detail %q does not contain %q", got.Detail, tc.wantDetailSub)
			}
			if tc.wantRemedySub != "" && !strings.Contains(got.Remediation, tc.wantRemedySub) {
				t.Errorf("Remediation %q does not contain %q", got.Remediation, tc.wantRemedySub)
			}
		})
	}
}
