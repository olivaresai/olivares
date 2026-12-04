// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
)

// The previous handler body is the one every fence installed before this build carries:
// byte for byte the body the release before it rendered (sha256 measured there), and it
// differs from the current body only in the end leg's function predicate.
func TestGuardEventFencePreviousBodyIsThePublishedOne(t *testing.T) {
	const publishedSHA256 = "06d6b2ce3052ed53a6da86685b45c8dab52f75f8d0cb2d9137b3692cdbaf3e34"
	sum := sha256.Sum256([]byte(dialect.GuardEventFencePreviousHandlerBody))
	if got := hex.EncodeToString(sum[:]); got != publishedSHA256 {
		t.Fatalf("the previous fence body hashes to %s, the published one to %s", got, publishedSHA256)
	}
	previous := strings.Split(dialect.GuardEventFencePreviousHandlerBody, "\n")
	current := strings.Split(dialect.GuardEventFenceHandlerBody, "\n")
	if len(previous) != len(current) {
		t.Fatalf("the bodies have %d and %d lines", len(previous), len(current))
	}
	var differ []string
	for i := range previous {
		if previous[i] != current[i] {
			differ = append(differ, current[i])
		}
	}
	if len(differ) != 1 || !strings.Contains(differ[0], "'"+dialect.BlockMutationFn+"'") ||
		!strings.Contains(differ[0], "'"+dialect.RecordingFrameGuardFn+"'") {
		t.Fatalf("the current body must differ from the previous one only by watching both guard functions; differing lines: %q", differ)
	}
}

// The previous fence is an installed fence of an older version, not drift; anything else in
// the handler is still divergent.
func TestGuardEventFencePreviousVersionIsInstalled(t *testing.T) {
	current := judgeGuardEventFence(installedEventFenceObservation())
	if current.Verdict != guardEventFenceInstalled || current.Previous {
		t.Fatalf("current fence = %s previous=%t", current.Verdict, current.Previous)
	}
	obs := installedEventFenceObservation()
	obs.Handler.Src = dialect.GuardEventFencePreviousHandlerBody
	previous := judgeGuardEventFence(obs)
	if previous.Verdict != guardEventFenceInstalled || !previous.Previous || len(previous.Reasons) != 0 {
		t.Fatalf("previous fence = %s previous=%t reasons=%v", previous.Verdict, previous.Previous, previous.Reasons)
	}
	obs.Handler.Src = strings.Replace(dialect.GuardEventFencePreviousHandlerBody, "'D', 'R'", "'D'", 1)
	if rewritten := judgeGuardEventFence(obs); rewritten.Verdict != guardEventFenceDivergent || rewritten.Previous {
		t.Fatalf("a rewritten previous fence = %s previous=%t", rewritten.Verdict, rewritten.Previous)
	}
	obs = installedEventFenceObservation()
	obs.Handler.Src = dialect.GuardEventFencePreviousHandlerBody
	obs.AppMayRewrite = true
	if open := judgeGuardEventFence(obs); open.Verdict != guardEventFenceDivergent {
		t.Fatalf("a previous fence the application can rewrite = %s", open.Verdict)
	}
}

// The step the refusal and the boot line name is the one the deployment contract documents,
// and the document carries exactly the statements this build renders.
func TestGuardEventFenceInstallStepIsDocumented(t *testing.T) {
	if !strings.Contains(recordingPurgeFenceStep, "docs/DEPLOYMENT-CONTRACT-RESERVED-NAMES.md") {
		t.Fatalf("the step does not name the document: %s", recordingPurgeFenceStep)
	}
	doc, err := os.ReadFile("../../../../docs/DEPLOYMENT-CONTRACT-RESERVED-NAMES.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(doc, []byte("Installing or updating the fence")) {
		t.Fatal("the document has no «Installing or updating the fence» section")
	}
	for _, stmt := range dialect.GuardEventFenceStmts() {
		if !bytes.Contains(doc, []byte(stmt+";")) {
			t.Fatalf("the document does not carry the statement %.80q", stmt)
		}
	}
}

// The boot names the step once when the previous fence is installed.
func TestGuardEventFencePreviousVersionIsLoggedOnceWithTheStep(t *testing.T) {
	var buf bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prior) })
	logGuardEventFenceStatus(guardEventFenceStatus{Verdict: guardEventFenceInstalled, Previous: true}, "verify")
	out := buf.String()
	if strings.Count(out, "PREVIOUS version") != 1 || !strings.Contains(out, recordingPurgeFenceStep) {
		t.Fatalf("boot line = %q", out)
	}
}
