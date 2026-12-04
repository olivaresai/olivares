// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pricing

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// startProbeEnv makes TestStartBuildsNoPricingDataset print whether the dataset was
// already built when the process reached its first test, before anything asked for a price.
const startProbeEnv = "OLIVARES_TEST_PRICING_START_PROBE"

// Every process of the engine binary starts this package, the session helpers that never
// price anything among them: the dataset is built when a price is first asked for, not at start.
func TestStartBuildsNoPricingDataset(t *testing.T) {
	if os.Getenv(startProbeEnv) == "1" {
		if datasetBuilt.Load() {
			os.Stdout.WriteString("dataset-built-at-start\n")
		} else {
			os.Stdout.WriteString("dataset-not-built-at-start\n")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartBuildsNoPricingDataset$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), startProbeEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe process: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "dataset-not-built-at-start") {
		t.Fatalf("the pricing dataset was built before any price was asked for:\n%s", out)
	}
	if _, ok := For("anthropic", "claude-opus-4-8"); !ok {
		t.Fatal("the first price asked for does not build the dataset")
	}
	if !datasetBuilt.Load() {
		t.Fatal("a price was answered without the dataset")
	}
}
