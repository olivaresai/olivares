// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/airgap"
)

// With the product's Ollama stopped, an OpenCode session started and its turn
// failed with OpenCode's raw connection errors; nothing said Ollama was stopped. The
// launch now looks at the local endpoint once and, when it does not answer, is refused
// with one sentence that names the provider and how to start it.
func TestALaunchOnAStoppedLocalModelSaysSo(t *testing.T) {
	m, _, tenant, _, probe := providerHarness(t)
	ctx := context.Background()
	// A port nothing listens on: the connection is refused, as with a stopped Ollama.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + l.Addr().String()
	_ = l.Close()
	probe.result = ProviderProbeResult{Models: []string{"qwen2.5:0.5b"}, Detail: "1 models listed"}
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOllama, DisplayName: "Ollama on this server", BaseURL: endpoint})
	if _, err := m.TestProviderRecord(ctx, tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.mintFromProviderRecord(ctx, tenant, providerDriverOpenCode, rec.Ref); err != nil {
		t.Fatalf("a running local model = %v, want a launch", err)
	}
	probe.mu.Lock()
	probe.err = errors.New("dial tcp 127.0.0.1:11434: connect: connection refused")
	probe.mu.Unlock()
	_, _, err = m.mintFromProviderRecord(ctx, tenant, providerDriverOpenCode, rec.Ref)
	want := `the local model provider "Ollama on this server" does not answer at ` + endpoint + `: start it (olivares tool start ollama, or AI tools › Ollama › Start), then start the session again`
	if statusOf(err) != http.StatusConflict || err.Error() != want {
		t.Fatalf("a stopped local model = %v, want 409 %q", err, want)
	}
	if strings.Contains(err.Error(), "connection refused") {
		t.Fatal("the tool's raw connection error reached the sentence")
	}
	t.Setenv(airgap.EnvAirgap, "1") // this machine is inside the fence
	if _, _, err := m.mintFromProviderRecord(ctx, tenant, providerDriverOpenCode, rec.Ref); statusOf(err) != http.StatusConflict || err.Error() != want {
		t.Fatalf("a stopped local model in air-gap mode = %v, want the same sentence", err)
	}
}

// In air-gap mode a launch on a model server outside the list connects to nothing and names the
// setting that allows it: the session's proxy would refuse every call to that server.
func TestALaunchOnALocalModelOutsideTheAirgapListNamesTheSetting(t *testing.T) {
	m, _, tenant, _, probe := providerHarness(t)
	ctx := context.Background()
	const base = "http://10.255.255.1:11434"
	probe.result = ProviderProbeResult{Models: []string{"qwen3:8b"}, Detail: "1 models listed"}
	ollama := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOllama, DisplayName: "GPU", BaseURL: base})
	server := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "vLLM", BaseURL: base + "/v1"})
	for _, rec := range []ProviderRecord{ollama, server} {
		if _, err := m.TestProviderRecord(ctx, tenant, rec.Ref); err != nil {
			t.Fatal(err)
		}
	}
	probe.mu.Lock()
	probe.err = airgap.ErrAirgapEgressBlocked // what the server's own look at the endpoint gets
	probe.mu.Unlock()
	t.Setenv(airgap.EnvAirgap, "1")
	t.Setenv(airgap.EnvAirgapAllowCIDRs, "10.99.0.0/24")

	for ref, who := range map[string]string{
		ollama.Ref: `the local model provider "GPU" is at ` + base,
		server.Ref: `the local model server "vLLM" is at ` + base + "/v1",
	} {
		blocked := airgap.TotalEgressBlocked()
		_, _, err := m.mintFromProviderRecord(ctx, tenant, providerDriverOpenCode, ref)
		want := who + ", an address that air-gap mode does not allow: add its IP address to OLIVARES_AIRGAP_ALLOW_CIDRS and restart the server, then start the session again"
		if statusOf(err) != http.StatusConflict || err.Error() != want {
			t.Errorf("launch = %v, want 409 %q", err, want)
		}
		if n := airgap.TotalEgressBlocked() - blocked; n != 1 {
			t.Errorf("%s: the fence refused %d connections, want 1", who, n)
		}
	}
}
