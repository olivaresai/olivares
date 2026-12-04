// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/pricing"
)

// startProbeEnv makes TestStartOfTheCatalogBuildsNoPriceDataset print whether this package's
// start built the shared price dataset, before anything asked for a price.
const startProbeEnv = "OLIVARES_TEST_CLAUDE_CATALOG_START_PROBE"

// The engine binary links this package into every process it starts, the session helpers that
// never price anything among them: its family table reads the shared dataset when a price is
// first looked up, not at package init.
func TestStartOfTheCatalogBuildsNoPriceDataset(t *testing.T) {
	if os.Getenv(startProbeEnv) == "1" {
		if pricing.DatasetBuilt() {
			os.Stdout.WriteString("dataset-built-at-start\n")
		} else {
			os.Stdout.WriteString("dataset-not-built-at-start\n")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartOfTheCatalogBuildsNoPriceDataset$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), startProbeEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe process: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "dataset-not-built-at-start") {
		t.Fatalf("this package's start built the price dataset:\n%s", out)
	}
	if p, _, _, ok := pricingFor("claude-sonnet-5"); !ok || p.InputPerMTokUSD <= 0 {
		t.Fatalf("claude-sonnet-5 priced %+v ok=%v after the lazy table, want its dataset price", p, ok)
	}
}
