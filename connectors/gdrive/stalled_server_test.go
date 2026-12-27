// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gdrive

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp"
	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
	"github.com/olivaresai/olivares/sdk"
)

// A server that accepted the call and never answered kept the sync waiting for good.
func TestASilentServerEndsTheCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boundedhttptest.Serve(t, boundedhttptest.JSON(24*time.Hour, 1, 0))
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode": "live", "api_base": "http://127.0.0.1", "credential_ref": "test-token",
		}}); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err := s.DeltaList(context.Background(), "")
		if took := time.Since(start); err == nil || took != boundedhttp.StallLimit {
			t.Errorf("after %s: %v; want an error after %s", took, err, boundedhttp.StallLimit)
		}
	})
}
