// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kafka

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/kafkawire"
	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigAndWireConfigCoverage(t *testing.T) {
	tests := []struct {
		name        string
		settings    map[string]string
		wantErr     bool
		wantCluster string
		wantGroup   string
		wantSource  string
		wantSASL    string
		wantRegURL  string
	}{
		{
			name:     "missing brokers fails",
			settings: map[string]string{"brokers": " , "},
			wantErr:  true,
		},
		{
			name: "unsupported sasl fails",
			settings: map[string]string{
				"brokers":        "b1:9092",
				"sasl_mechanism": "oauthbearer",
			},
			wantErr: true,
		},
		{
			name: "defaults and sasl normalization",
			settings: map[string]string{
				"brokers":             "b1:9092, b2:9092",
				"sasl_mechanism":      " SCRAM-SHA-256 ",
				"schema_registry_url": "https://sr.example.test///",
			},
			wantCluster: "b1:9092",
			wantGroup:   "olivares-observer",
			wantSource:  "/olivares/olivares",
			wantSASL:    "scram-sha-256",
			wantRegURL:  "https://sr.example.test",
		},
		{
			name: "explicit overrides",
			settings: map[string]string{
				"brokers":        "b1:9092",
				"cluster_ref":    "prod-kafka",
				"group":          "audit-group",
				"egress_source":  "/custom/source",
				"sasl_mechanism": "PLAIN",
				"topics":         "events, alerts",
			},
			wantCluster: "prod-kafka",
			wantGroup:   "audit-group",
			wantSource:  "/custom/source",
			wantSASL:    "plain",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr {
				if err == nil {
					t.Fatal("loadConfig() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig() unexpected error: %v", err)
			}
			if got.clusterRef != tc.wantCluster || got.group != tc.wantGroup || got.egressSource != tc.wantSource {
				t.Errorf("config = (cluster=%q, group=%q, source=%q), want (%q, %q, %q)",
					got.clusterRef, got.group, got.egressSource, tc.wantCluster, tc.wantGroup, tc.wantSource)
			}
			if got.saslMech != tc.wantSASL {
				t.Errorf("saslMech = %q, want %q", got.saslMech, tc.wantSASL)
			}
			if tc.wantRegURL != "" && got.registryURL != tc.wantRegURL {
				t.Errorf("registryURL = %q, want %q", got.registryURL, tc.wantRegURL)
			}

			wc := got.wireConfig()
			if wc.ClusterRef != got.clusterRef || wc.Group != got.group || wc.SASLMech != got.saslMech {
				t.Errorf("wireConfig() mismatch: %+v", wc)
			}
		})
	}
}

func TestHelpersBasicAuthHashErrAndSplitCSVCoverage(t *testing.T) {
	t.Run("basicAuth", func(t *testing.T) {
		if fn := basicAuth("", "secret"); fn != nil {
			t.Errorf("basicAuth with empty user should return nil")
		}
		fn := basicAuth("alice", "s3cr3t")
		if fn == nil {
			t.Fatal("basicAuth with user should return non-nil decorator")
		}
		req, err := http.NewRequest(http.MethodGet, "https://sr.example.test/subjects", nil)
		if err != nil {
			t.Fatal(err)
		}
		fn(req)
		wantHeader := "Basic YWxpY2U6czNjcjN0"
		if got := req.Header.Get("Authorization"); got != wantHeader {
			t.Errorf("Authorization = %q, want %q", got, wantHeader)
		}
	})

	t.Run("hashErr", func(t *testing.T) {
		if got := hashErr(nil); got != redact.Hash("") {
			t.Errorf("hashErr(nil) = %q, want %q", got, redact.Hash(""))
		}
		e1 := errors.New("dial tcp 10.0.0.1:9092: refused")
		e2 := errors.New("dial tcp 10.0.0.2:9092: refused")
		if hashErr(e1) != redact.Hash(e1.Error()) {
			t.Errorf("hashErr(e1) did not match redact.Hash")
		}
		if hashErr(e1) == hashErr(e2) {
			t.Errorf("distinct errors produced identical hashes")
		}
	})

	t.Run("splitCSV", func(t *testing.T) {
		if got := splitCSV("   "); got != nil {
			t.Errorf("splitCSV(blank) = %v, want nil", got)
		}
		got := splitCSV(" t1 , , t2 ")
		if !reflect.DeepEqual(got, []string{"t1", "t2"}) {
			t.Errorf("splitCSV = %v, want [t1 t2]", got)
		}
	})
}

func TestObserveTopologyAndHelpersCoverage(t *testing.T) {
	at := time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC)
	obs := &observer{clusterRef: "fallback-cluster"}

	topo := kafkawire.Topology{
		Topics: []string{"orders"},
		Groups: []kafkawire.GroupInfo{
			{Group: "billing-svc", Topics: []string{"orders"}},
		},
	}
	edges := obs.observeTopology(topo, at)
	if len(edges) != 3 {
		t.Fatalf("observeTopology() emitted %d edges, want 3", len(edges))
	}
	if edges[0].OriginRef != "fallback-cluster" || edges[0].ResourceRef != "orders" || edges[0].Mode != model.ModeUnknown {
		t.Errorf("edge[0] = %+v, want cluster->orders ModeUnknown", edges[0])
	}
	if edges[1].OriginRef != "fallback-cluster" || edges[1].ResourceRef != "billing-svc" || edges[1].Mode != model.ModeUnknown {
		t.Errorf("edge[1] = %+v, want cluster->group ModeUnknown", edges[1])
	}
	if edges[2].OriginRef != "billing-svc" || edges[2].ResourceRef != "orders" || edges[2].Mode != model.ModeRead {
		t.Errorf("edge[2] = %+v, want group->orders ModeRead", edges[2])
	}

	t.Run("looksStructuredCE", func(t *testing.T) {
		tests := []struct {
			name string
			rec  kafkawire.Record
			want bool
		}{
			{
				name: "content-type cloudevents",
				rec:  kafkawire.Record{Headers: map[string][]byte{"content-type": []byte("application/cloudevents+json")}},
				want: true,
			},
			{
				name: "json body with specversion",
				rec:  kafkawire.Record{Value: []byte(` {"specversion":"1.0","id":"1"} `)},
				want: true,
			},
			{
				name: "plain json without specversion",
				rec:  kafkawire.Record{Value: []byte(`{"hello":"world"}`)},
				want: false,
			},
			{
				name: "non-json payload",
				rec:  kafkawire.Record{Value: []byte("plain text")},
				want: false,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := looksStructuredCE(tc.rec); got != tc.want {
					t.Errorf("looksStructuredCE() = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("headersToStrings", func(t *testing.T) {
		got := headersToStrings(map[string][]byte{"ce_id": []byte("42"), "k": []byte("v")})
		want := map[string]string{"ce_id": "42", "k": "v"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("headersToStrings() = %v, want %v", got, want)
		}
	})

	t.Run("descriptorFields marks brokers required and secrets secret", func(t *testing.T) {
		fields := descriptorFields()
		foundBrokers := false
		secretKeys := map[string]bool{}
		for _, f := range fields {
			if f.Key == "brokers" && f.Required {
				foundBrokers = true
			}
			if f.Secret {
				secretKeys[f.Key] = true
			}
		}
		if !foundBrokers {
			t.Errorf("expected brokers field to be Required")
		}
		if !secretKeys["sasl_password"] || !secretKeys["schema_registry_password"] {
			t.Errorf("expected sasl_password and schema_registry_password to be Secret, got %v", secretKeys)
		}
	})
}
