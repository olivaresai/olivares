// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
)

// A destination that takes a while to answer gets the payload once: giving up early would
// send it again to a destination that already has it.
func TestASlowDestinationGetsThePayloadOnce(t *testing.T) {
	for name, doer := range map[string]Doer{"default client": nil, "given client": &http.Client{}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var received atomic.Int32
				answer := boundedhttptest.Slowly(45*time.Second, 1, 0, "ok")
				boundedhttptest.Serve(t, func(w http.ResponseWriter, r *http.Request) {
					received.Add(1)
					answer(w, r)
				})
				start := time.Now()
				res, err := New(doer, Options{}).Send(context.Background(), Request{URL: "http://hook.example", Body: []byte(`{}`)})
				if took := time.Since(start); err != nil || res.StatusCode != http.StatusOK || received.Load() != 1 || took != 45*time.Second {
					t.Errorf("after %s: status %d, received %d time(s), err %v; want it delivered once after 45s", took, res.StatusCode, received.Load(), err)
				}
			})
		})
	}
}
