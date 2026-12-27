// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/claude"
	"github.com/olivaresai/olivares/core/model"
)

// TestGuidePoliciesAreTaken judges every policy file that the documentation shows, in every
// language. The server ignores a field that it does not know, so a rule that spells its decision
// in another way denies nothing.
func TestGuidePoliciesAreTaken(t *testing.T) {
	decisions := []string{claude.DecisionAllow, claude.DecisionAsk, claude.DecisionDeny}
	judge := func(text string) error {
		var cfg Config
		d := json.NewDecoder(strings.NewReader(text))
		d.DisallowUnknownFields()
		if err := d.Decode(&cfg); err != nil {
			return err
		}
		for _, tc := range cfg.Tenants {
			if _, err := model.ParseTenantID(tc.Tenant); err != nil && !strings.HasPrefix(tc.Tenant, "<") {
				return err
			}
			if _, err := ResolveTenant("", tc, time.Now(), slog.New(slog.DiscardHandler)); err != nil {
				return err
			}
			for i, rule := range tc.Policy.Rules {
				if !slices.Contains(decisions, rule.Decision) {
					return fmt.Errorf("rule %d decides %q", i, rule.Decision)
				}
			}
		}
		return nil
	}

	for _, refused := range []string{
		`{"tenants": [{"tenant": "<tenant-id>", "policy": {"rules": [{"tool": "Bash", "disposition": "deny"}]}}]}`,
		`{"tenants": [{"tenant": "<tenant-id>", "policy": {"rules": [{"tool": "Bash", "decision": "block"}]}}]}`,
		`{"tenants": [{"tenant": "<tenant-id>", "policy": {"rules": [{"paths": ["src/**"], "decision": "deny"}]}}]}`,
		`{"tenants": [{"tenant": "acme-prod", "policy": {"rules": [{"tool": "Bash", "decision": "deny"}]}}]}`,
	} {
		if judge(refused) == nil {
			t.Errorf("this test takes a policy that does not do what it says: %s", refused)
		}
	}

	block := regexp.MustCompile("(?ms)^[ \t]*```json[^\n]*\n(.*?)^[ \t]*```")
	pages := os.DirFS("../../../docs-site/src/content/docs")
	found := 0
	err := fs.WalkDir(pages, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(path.Ext(name), ".md") {
			return err
		}
		raw, err := fs.ReadFile(pages, name)
		if err != nil {
			return err
		}
		page := string(raw)
		for _, at := range block.FindAllStringSubmatchIndex(page, -1) {
			text := page[at[2]:at[3]]
			if !strings.Contains(text, `"tenants"`) || !strings.Contains(text, `"policy"`) || !strings.Contains(text, `"rules"`) {
				continue
			}
			found++
			if err := judge(text); err != nil {
				t.Errorf("%s:%d: this policy does not do what it says: %v", name, 1+strings.Count(page[:at[0]], "\n"), err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Error("the documentation shows no policy file")
	}
}
