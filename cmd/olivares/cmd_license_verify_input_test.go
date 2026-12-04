// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

func TestLicenseVerifyCredentialInputs(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"valid", "expired", "tampered"} {
		t.Run(state, func(t *testing.T) {
			expires := time.Now().UTC().Add(24 * time.Hour)
			if state == "expired" {
				expires = time.Now().UTC().Add(-90 * 24 * time.Hour)
			}
			blob, err := license.Sign(license.Claims{Licensee: "Acme", HolderID: "org-acme", Serial: "input-test", Profile: "online", MaxUsers: 10, IssuedAt: time.Now().UTC().Add(-365 * 24 * time.Hour), ExpiresAt: expires}, priv)
			if err != nil {
				t.Fatal(err)
			}
			if state == "tampered" {
				parts := strings.Split(blob, ".")
				sig, err := base64.RawURLEncoding.DecodeString(parts[1])
				if err != nil {
					t.Fatal(err)
				}
				sig[0] ^= 1
				blob = parts[0] + "." + base64.RawURLEncoding.EncodeToString(sig)
			}
			path := filepath.Join(t.TempDir(), "license")
			if err := os.WriteFile(path, []byte(blob+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			run := func(args []string, stdin string) (string, string) {
				cmd := licenseVerifyCmd()
				var out bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				cmd.SetIn(strings.NewReader(stdin))
				cmd.SetArgs(append(args, "--pubkey", base64.StdEncoding.EncodeToString(pub)))
				err := cmd.Execute()
				return out.String(), fmt.Sprint(err)
			}
			want, wantErr := run([]string{blob}, "")
			if state == "tampered" {
				if wantErr == "<nil>" {
					t.Fatal("tampered credential was accepted")
				}
			} else {
				if wantErr != "<nil>" {
					t.Fatal(wantErr)
				}
				var verdict map[string]any
				if err := json.Unmarshal([]byte(want), &verdict); err != nil {
					t.Fatal(err)
				}
				if verdict["status"] != state {
					t.Fatalf("argument verdict = %v, want %s", verdict["status"], state)
				}
			}
			for _, input := range []struct {
				name  string
				args  []string
				stdin string
			}{
				{"stdin", []string{"-"}, blob + "\n"}, {"file", []string{"--file", path}, ""},
				{"file-stdin", []string{"--file", "-"}, blob + "\n"},
			} {
				t.Run(input.name, func(t *testing.T) {
					got, gotErr := run(input.args, input.stdin)
					if got != want || gotErr != wantErr {
						t.Fatalf("verdict differs from argument form: error=%s, expected=%s", gotErr, wantErr)
					}
				})
			}
		})
	}
}

func TestLicenseVerifyRejectsMixedInputsWithoutEcho(t *testing.T) {
	const credential = "credential-must-not-be-echoed"
	cmd := licenseVerifyCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--file", "unused", credential})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("file and argument inputs were accepted together")
	}
	if strings.Contains(out.String()+err.Error(), credential) {
		t.Fatal("mixed-input error echoed the credential")
	}
}
