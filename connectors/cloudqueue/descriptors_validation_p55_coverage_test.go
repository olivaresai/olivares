// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudqueue

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorsAndConfigFieldsP55(t *testing.T) {
	sd := sourceDescriptor()
	if sd.Name != SourceName || sd.Type != sdk.TypeSource || sd.Version != version || sd.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected sourceDescriptor: %+v", sd)
	}
	od := outputDescriptor()
	if od.Name != OutputName || od.Type != sdk.TypeOutput || od.Version != version || od.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected outputDescriptor: %+v", od)
	}
	if len(od.ConfigFields) != len(sd.ConfigFields)+2 {
		t.Fatalf("output ConfigFields len = %d, want %d", len(od.ConfigFields), len(sd.ConfigFields)+2)
	}

	secrets := map[string]bool{}
	for _, f := range configFields() {
		if f.Secret {
			secrets[f.Key] = true
		}
	}
	for _, wantSecret := range []string{cfgAccessKeyID, cfgSecretAccessKey, cfgSessionToken, cfgAccessToken} {
		if !secrets[wantSecret] {
			t.Errorf("expected config field %q to be marked Secret", wantSecret)
		}
	}

	hasTarget := false
	for _, f := range od.ConfigFields {
		if f.Key == cfgEgressTarget && f.Required {
			hasTarget = true
		}
	}
	if !hasTarget {
		t.Fatal("expected outputDescriptor to declare required egress_target field")
	}
}

func TestConfigOriginRefAndFirstNonEmptyP55(t *testing.T) {
	cases := []struct {
		cfg  config
		want string
	}{
		{config{provider: providerAWS, accountID: "123456789012"}, "123456789012"},
		{config{provider: providerAWS}, "aws"},
		{config{provider: providerGCP, project: "my-gcp-proj"}, "my-gcp-proj"},
		{config{provider: providerGCP}, "gcp"},
	}
	for _, tc := range cases {
		if got := tc.cfg.originRef(); got != tc.want {
			t.Errorf("originRef(%+v) = %q, want %q", tc.cfg, got, tc.want)
		}
	}

	if got := firstNonEmpty("", "", "third", "fourth"); got != "third" {
		t.Fatalf("firstNonEmpty() = %q, want third", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty(empty) = %q, want empty", got)
	}
}

func TestValidateSourceAndValidateOutputP55(t *testing.T) {
	// AWS with all discovery flags disabled is a valid no-op without credentials.
	if err := (config{provider: providerAWS}).validateSource(); err != nil {
		t.Fatalf("all-disabled AWS validateSource() error = %v", err)
	}
	// AWS with SQS enabled but missing credentials fails.
	if err := (config{provider: providerAWS, enableSQS: true}).validateSource(); err == nil {
		t.Fatal("expected error for AWS source missing credentials")
	}
	// AWS with credentials succeeds.
	awsCreds := awssig.Creds{AKID: "ak", Secret: "sk"}
	if err := (config{provider: providerAWS, enableSNS: true, creds: awsCreds}).validateSource(); err != nil {
		t.Fatalf("valid AWS validateSource() error = %v", err)
	}

	// GCP source validation.
	if err := (config{provider: providerGCP, accessToken: "tok"}).validateSource(); err == nil {
		t.Fatal("expected error for GCP source missing project")
	}
	if err := (config{provider: providerGCP, project: "p1"}).validateSource(); err == nil {
		t.Fatal("expected error for GCP source missing access_token")
	}
	if err := (config{provider: providerGCP, project: "p1", accessToken: "tok"}).validateSource(); err != nil {
		t.Fatalf("valid GCP validateSource() error = %v", err)
	}

	// Output validation.
	if err := (config{provider: providerAWS, creds: awsCreds}).validateOutput(); err == nil {
		t.Fatal("expected error for output missing egress_target")
	}
	if err := (config{provider: providerAWS, egressTarget: "arn:aws:sns:us-east-1:1:t"}).validateOutput(); err == nil {
		t.Fatal("expected error for AWS output missing credentials")
	}
	if err := (config{provider: providerAWS, egressTarget: "arn:aws:sns:us-east-1:1:t", creds: awsCreds}).validateOutput(); err != nil {
		t.Fatalf("valid AWS validateOutput() error = %v", err)
	}
	if err := (config{provider: providerGCP, egressTarget: "topic-a", accessToken: "tok"}).validateOutput(); err == nil {
		t.Fatal("expected error for GCP output missing project")
	}
	if err := (config{provider: providerGCP, egressTarget: "topic-a", project: "p1"}).validateOutput(); err == nil {
		t.Fatal("expected error for GCP output missing access_token")
	}
	if err := (config{provider: providerGCP, egressTarget: "topic-a", project: "p1", accessToken: "tok"}).validateOutput(); err != nil {
		t.Fatalf("valid GCP validateOutput() error = %v", err)
	}
}

func TestDecodeJSONAndPubSubURLP55(t *testing.T) {
	var parsed struct {
		Name string `json:"name"`
	}
	if err := decodeJSON([]byte(`{"name":"projects/p/topics/t"}`), &parsed); err != nil {
		t.Fatalf("decodeJSON valid error = %v", err)
	}
	if parsed.Name != "projects/p/topics/t" {
		t.Fatalf("parsed.Name = %q", parsed.Name)
	}
	if err := decodeJSON([]byte(`{invalid`), &parsed); err == nil {
		t.Fatal("expected decodeJSON error on malformed JSON")
	}

	src := &Source{cfg: config{pubsubEndpoint: "https://pubsub.googleapis.com///"}}
	if got := src.pubsubURL("/v1/projects/p/topics", ""); got != "https://pubsub.googleapis.com/v1/projects/p/topics" {
		t.Fatalf("pubsubURL without token = %q", got)
	}
	gotWithToken := src.pubsubURL("/v1/projects/p/topics", "tok123")
	if !strings.HasSuffix(gotWithToken, "/v1/projects/p/topics?pageToken=tok123") {
		t.Fatalf("pubsubURL with token = %q", gotWithToken)
	}
}
