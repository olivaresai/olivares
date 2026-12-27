// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSourcesFile(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sources.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_SOURCES_CONFIG", path)
}

// A settings file is written by hand. true and 50 without quotes are what a person
// writes, and they must not stop the engine from starting.
func TestSourcesConfigReadsUnquotedSettings(t *testing.T) {
	writeSourcesFile(t, `{
	  "sources": [{"name":"a","kind":"bedrock","tenant":"t","config":{
	    "region":"eu-west-1","enable_cost":true,"detail":false,"max_events":10000,"ratio":1.5,"empty":null}}],
	  "identity": [{"name":"b","kind":"ldap","tenant":"t","config":{"start_tls":true,"page_size":500}}],
	  "documents": [{"name":"c","kind":"filesystem","config":{"max_files":20}}]
	}`)
	cfg, err := loadSourcesConfig(quietLog())
	if err != nil {
		t.Fatalf("the engine would refuse to start: %v", err)
	}
	for _, tc := range []struct{ got, want map[string]string }{
		{cfg.Sources[0].Config, map[string]string{"region": "eu-west-1", "enable_cost": "true", "detail": "false", "max_events": "10000", "ratio": "1.5", "empty": ""}},
		{cfg.Identity[0].Config, map[string]string{"start_tls": "true", "page_size": "500"}},
		{cfg.Documents[0].Config, map[string]string{"max_files": "20"}},
	} {
		if !maps.Equal(tc.got, tc.want) {
			t.Errorf("settings = %v, want %v", tc.got, tc.want)
		}
	}
}

// A list has no single meaning as text, so it is refused by its name. The value may
// be a secret and is not repeated.
func TestSourcesConfigNamesTheSettingItRefuses(t *testing.T) {
	for _, value := range []string{`["do-not-repeat"]`, `{"k":"do-not-repeat"}`} {
		writeSourcesFile(t, `{"identity":[{"name":"b","kind":"ldap","tenant":"t","config":{"privileged_group_dns":`+value+`}}]}`)
		_, err := loadSourcesConfig(quietLog())
		if err == nil {
			t.Fatalf("%s was accepted", value)
		}
		if !strings.Contains(err.Error(), `"privileged_group_dns"`) {
			t.Errorf("the refusal does not name the setting: %v", err)
		}
		if strings.Contains(err.Error(), "do-not-repeat") {
			t.Errorf("the refusal repeats the value: %v", err)
		}
	}
}
