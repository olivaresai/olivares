// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/modules/sessions"
)

const deepseekFixtureKey = "deepseek-fixture-key-only-0001"

func TestDeepSeekProbeValidatesDiscoveryWithoutChangingLegacyURLs(t *testing.T) {
	for _, tc := range []struct {
		body    string
		status  int
		wantErr bool
	}{
		{`{"data":[{"id":"deepseek-flash"}]}`, 200, false},
		{`{"data":[]}`, 200, false},
		{`{"choices":[]}`, 200, true},
		{`invalid`, 200, true},
		{`{}`, 404, true},
		{`{}`, 302, true},
	} {
		p := providerProbe{client: &http.Client{Transport: diagRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || r.URL.String() != modelprovider.DeepSeekModelsURL {
				t.Fatal("probe operation drift")
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
		})}}
		_, err := p.ProbeService(t.Context(), sessions.ProviderProbeRequest{Kind: "openai_compatible", BaseURL: modelprovider.DeepSeekBaseURL, APIKey: deepseekFixtureKey}, "deepseek")
		if (err != nil) != tc.wantErr {
			t.Fatalf("probe status %d: %v", tc.status, err)
		}
	}
	// An untagged compatible provider keeps its registered base path.
	legacy, err := modelsURL("openai_compatible", modelprovider.DeepSeekBaseURL)
	if err != nil || legacy != "https://api.deepseek.com/models" {
		t.Fatal("untagged compatible endpoint changed")
	}
}
