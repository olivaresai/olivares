// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	"os"
	"strings"
	"testing"
)

func TestNetworkDestinationsCoverEveryOfficialTool(t *testing.T) {
	data, err := os.ReadFile("../../docs-site/src/content/docs/reference/network-destinations.md")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, tool := range All() {
		if !tool.Session {
			continue
		}
		methods := []string{"organization-key"}
		if tool.SignIn != "" {
			methods = append(methods, "vendor-login")
			methods = append(methods, tool.LoginMethodIDs()...)
		}
		for _, method := range methods {
			prefix := "| `" + tool.Key + "` | `" + method + "` |"
			found := false
			for _, line := range strings.Split(page, "\n") {
				if !strings.HasPrefix(line, prefix) {
					continue
				}
				cells := strings.Split(line, "|")
				if len(cells) != 8 {
					t.Errorf("malformed destination row: %s", line)
					continue
				}
				source := cells[6]
				if strings.Contains(source, "generated:") || strings.Contains(source, "from the vendor's documentation; not measured by Olivares AI") || strings.TrimSpace(source) == "not known" {
					found = true
				}
			}
			if !found {
				t.Errorf("%s %s has neither a generated row, a cited row nor not known", tool.Key, method)
			}
		}
	}
}
