// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCoverage_RuntimeDescriptorFields(t *testing.T) {
	d := descriptor()
	if d.Name != Name || d.Version != version || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor header: %+v", d)
	}
	var foundToken, foundDocker bool
	for _, f := range d.ConfigFields {
		if f.Key == cfgK8sToken {
			foundToken = true
			if !f.Secret {
				t.Errorf("%s must be marked Secret", cfgK8sToken)
			}
		}
		if f.Key == cfgEnableDocker {
			foundDocker = true
			if f.Default != "false" {
				t.Errorf("%s default = %q, want false", cfgEnableDocker, f.Default)
			}
		}
	}
	if !foundToken || !foundDocker {
		t.Fatalf("expected %s and %s in descriptor fields", cfgK8sToken, cfgEnableDocker)
	}
}

func TestCoverage_RuntimeLoadConfigDefaultsAndOverrides(t *testing.T) {
	def := loadConfig(sdk.Config{})
	if !def.enableLinux {
		t.Error("enableLinux should default to true")
	}
	if def.enableDocker {
		t.Error("enableDocker should default to false")
	}
	if !def.enableK8s {
		t.Error("enableK8s should default to true")
	}
	if def.procRoot != defaultProcRoot || def.dockerSocket != defaultDockerSocket {
		t.Errorf("unexpected default paths: proc=%q docker=%q", def.procRoot, def.dockerSocket)
	}
	if def.k8sTokenFile != defaultK8sTokenFile || def.k8sCAFile != defaultK8sCAFile {
		t.Errorf("unexpected default k8s paths: token=%q ca=%q", def.k8sTokenFile, def.k8sCAFile)
	}
	if def.host == "" {
		t.Error("host should fall back to hostname or localhost")
	}
	if def.timeout != defaultTimeout {
		t.Errorf("timeout = %v, want %v", def.timeout, defaultTimeout)
	}
	if len(def.aiPatterns) == 0 {
		t.Error("default aiPatterns must be non-empty")
	}

	custom := loadConfig(sinkConfig(map[string]string{
		cfgEnableLinux:           "false",
		cfgProcRoot:              " /custom/proc ",
		cfgHost:                  "node-01",
		cfgAIPatterns:            " Claude , , OLLAMA , vLLM ",
		cfgEnableDocker:          "true",
		cfgDockerSocket:          " /run/docker.sock ",
		cfgEnableK8s:             "false",
		cfgK8sAPIServer:          " https://k8s.local:6443 ",
		cfgK8sToken:              "tok-sample",
		cfgK8sTokenFile:          "/tmp/tok",
		cfgK8sCAFile:             "/tmp/ca.crt",
		cfgK8sNamespaces:         " Prod , Staging , ",
		cfgK8sInsecureSkipVerify: "true",
		cfgTimeout:               "-5s",
	}))
	if custom.enableLinux || !custom.enableDocker || custom.enableK8s {
		t.Errorf("unexpected enable flags: linux=%v docker=%v k8s=%v", custom.enableLinux, custom.enableDocker, custom.enableK8s)
	}
	if custom.procRoot != "/custom/proc" || custom.host != "node-01" || custom.dockerSocket != "/run/docker.sock" {
		t.Errorf("unexpected trimmed values: %+v", custom)
	}
	if custom.k8sAPIServer != "https://k8s.local:6443" || !custom.k8sInsecureSkipVerify {
		t.Errorf("unexpected k8s settings: %+v", custom)
	}
	if custom.timeout != defaultTimeout {
		t.Errorf("non-positive timeout should clamp to default, got %v", custom.timeout)
	}
	if len(custom.aiPatterns) != 3 || custom.aiPatterns[0] != "claude" || custom.aiPatterns[1] != "ollama" || custom.aiPatterns[2] != "vllm" {
		t.Errorf("aiPatterns = %v", custom.aiPatterns)
	}
	if len(custom.k8sNamespaces) != 2 || custom.k8sNamespaces[0] != "prod" || custom.k8sNamespaces[1] != "staging" {
		t.Errorf("k8sNamespaces = %v", custom.k8sNamespaces)
	}
}

func TestCoverage_RuntimeValueOrAndSplitCSV(t *testing.T) {
	if got := valueOr("  ", "fallback"); got != "fallback" {
		t.Errorf("valueOr blank = %q, want fallback", got)
	}
	if got := valueOr("  val  ", "fallback"); got != "val" {
		t.Errorf("valueOr trimmed = %q, want val", got)
	}
	if got := splitCSV(" , , "); len(got) != 0 {
		t.Errorf("splitCSV empty = %v, want empty", got)
	}
	got := splitCSV("Alpha, BETA ,gamma")
	if len(got) != 3 || got[0] != "alpha" || got[1] != "beta" || got[2] != "gamma" {
		t.Errorf("splitCSV = %v", got)
	}
}

func TestCoverage_RuntimeEdgeBuildersAndHealthFinding(t *testing.T) {
	at := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	edges := []struct {
		name     string
		edge     model.EdgeObservation
		origKind string
		origRef  string
		resKind  string
		resRef   string
		toolRef  string
	}{
		{"hostProcess", hostProcessEdge("h1", "pid:42", "claude", at), originHost, "h1", resProcess, "pid:42", "claude"},
		{"containerProcess", containerProcessEdge("cid1", "pid:42", at), originContainer, "cid1", resProcess, "pid:42", ""},
		{"dockerContainer", dockerContainerEdge("dh1", "c1", "ollama/ollama:latest", at), originDockerHost, "dh1", resContainer, "c1", "ollama/ollama:latest"},
		{"containerImage", containerImageEdge("c1", "ollama/ollama:latest", at), originContainer, "c1", resContainerImg, "ollama/ollama:latest", ""},
		{"k8sNode", k8sNodeEdge("cluster-a", "node-1", at), originK8sCluster, "cluster-a", resK8sNode, "node-1", ""},
		{"k8sPod", k8sPodEdge("node-1", "ns/pod-1", "vllm:v1", at), originK8sNode, "node-1", resK8sPod, "ns/pod-1", "vllm:v1"},
		{"k8sDeployment", k8sDeploymentEdge("ns", "ns/dep-1", at), originK8sNamespace, "ns", resK8sDeployment, "ns/dep-1", ""},
		{"k8sPodImage", k8sPodImageEdge("ns/pod-1", "vllm:v1", at), originK8sPod, "ns/pod-1", resContainerImg, "vllm:v1", ""},
	}
	for _, tc := range edges {
		e := tc.edge
		if e.OriginKind != tc.origKind || e.OriginRef != tc.origRef || e.ResourceKind != tc.resKind || e.ResourceRef != tc.resRef || e.ToolRef != tc.toolRef {
			t.Errorf("%s: unexpected edge %+v", tc.name, e)
		}
		if e.Mode != model.ModeUnknown || e.Source != signalRuntime || e.Confidence != model.ConfidenceAttributed || !e.ObservedAt.Equal(at) {
			t.Errorf("%s: unexpected provenance %+v", tc.name, e)
		}
	}

	rawErr := errors.New("dial tcp: secret-bearer-token-12345 refused")
	f := healthFinding(originDockerHost, "h1", "docker unavailable", rawErr, at)
	if f.Kind != "health" || f.Severity != model.SeverityMedium || f.SubjectKind != originDockerHost || f.SubjectRef != "h1" {
		t.Errorf("unexpected healthFinding: %+v", f)
	}
	if f.DetailHash != redact.Hash(rawErr.Error()) {
		t.Errorf("DetailHash = %q, want %q", f.DetailHash, redact.Hash(rawErr.Error()))
	}
	if strings.Contains(f.DetailHash, "secret-bearer-token-12345") || strings.Contains(f.Title, "secret-bearer-token-12345") {
		t.Error("healthFinding must not embed raw error text")
	}
	if !f.OccurredAt.Equal(at) {
		t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, at)
	}
}
