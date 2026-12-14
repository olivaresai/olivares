// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activationtest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const predecessorKey = "OLV-PREDECESSOR-KEY"

type standIn struct {
	t   *testing.T
	svc *Service
	url string
	fp  string
}

func newStandIn(t *testing.T, keeps bool) *standIn {
	t.Helper()
	svc := New(map[string]string{predecessorKey: "business"})
	svc.KeepsPredecessor = keeps
	srv := httptest.NewServer(svc)
	t.Cleanup(srv.Close)
	return &standIn{t: t, svc: svc, url: srv.URL, fp: strings.Repeat("a", 64)}
}

func (s *standIn) post(path string, body map[string]any) (int, map[string]any) {
	s.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(s.url+path, "application/json", bytes.NewReader(b))
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// activate returns the instance and the refresh token of a 200.
func (s *standIn) activate() (string, string) {
	s.t.Helper()
	code, out := s.post("/connect/v2/activate", map[string]any{"key": predecessorKey, "fingerprint": s.fp, "hostname": "srv-a"})
	if code != http.StatusOK {
		s.t.Fatalf("activate = %d %v", code, out)
	}
	return out["instance_id"].(string), out["refresh_token"].(string)
}

func (s *standIn) refresh(instance, token string) (int, map[string]any) {
	s.t.Helper()
	return s.post("/connect/v2/refresh", map[string]any{"instance_id": instance, "refresh_token": token, "fingerprint": s.fp})
}

func (s *standIn) wantRefresh(instance, token string, want int, what string) {
	s.t.Helper()
	code, out := s.refresh(instance, token)
	if code != want {
		s.t.Fatalf("%s: refresh = %d %v, want %d", what, code, out, want)
	}
	if code == http.StatusOK {
		if _, rotated := out["refresh_token"]; rotated {
			s.t.Fatalf("%s: a refresh answer carries a refresh_token: %v", what, out)
		}
	}
}

// TestKeepsPredecessorFollowsTheServiceContract: the stand-in's mode answers the rows the service is tested with
// (the successor wins).
func TestKeepsPredecessorFollowsTheServiceContract(t *testing.T) {
	t.Run("the predecessor renews and moves nothing; the successor's first use retires it", func(t *testing.T) {
		s := newStandIn(t, true)
		id, t1 := s.activate()
		_, t2 := s.activate()
		s.wantRefresh(id, t1, http.StatusOK, "the predecessor")
		s.wantRefresh(id, t1, http.StatusOK, "the predecessor again")
		s.wantRefresh(id, t2, http.StatusOK, "the successor, still current")
		if code, out := s.refresh(id, t1); code != http.StatusForbidden || out["error"] != "invalid_credential" {
			t.Fatalf("the retired predecessor = %d %v, want 403 invalid_credential", code, out)
		}
		if n := s.svc.RetiredUses(id); n != 1 {
			t.Fatalf("retired uses = %d, want 1", n)
		}
		s.wantRefresh(id, t2, http.StatusOK, "the successor again")
	})
	t.Run("the successor first retires the predecessor", func(t *testing.T) {
		s := newStandIn(t, true)
		id, t1 := s.activate()
		_, t2 := s.activate()
		s.wantRefresh(id, t2, http.StatusOK, "the successor")
		s.wantRefresh(id, t1, http.StatusForbidden, "the retired predecessor")
		s.wantRefresh(id, t2, http.StatusOK, "the successor again")
	})
	t.Run("three activations with no renewal between keep the last predecessor", func(t *testing.T) {
		s := newStandIn(t, true)
		id, t1 := s.activate()
		_, t2 := s.activate()
		_, t3 := s.activate()
		s.wantRefresh(id, t2, http.StatusOK, "the kept predecessor")
		s.wantRefresh(id, t1, http.StatusForbidden, "the dropped predecessor")
		s.wantRefresh(id, t3, http.StatusOK, "the successor")
		s.wantRefresh(id, t2, http.StatusForbidden, "the predecessor the successor retired")
		s.wantRefresh(id, t3, http.StatusOK, "the successor again")
	})
	t.Run("a predecessor that renewed since the rotation is the one the next rotation keeps", func(t *testing.T) {
		s := newStandIn(t, true)
		id, t1 := s.activate()
		_, t2 := s.activate()
		s.wantRefresh(id, t1, http.StatusOK, "the predecessor renews")
		_, t3 := s.activate()
		s.wantRefresh(id, t1, http.StatusOK, "the kept predecessor")
		s.wantRefresh(id, t2, http.StatusForbidden, "the unused successor, retired")
		s.wantRefresh(id, t3, http.StatusOK, "the successor")
		s.wantRefresh(id, t1, http.StatusForbidden, "the predecessor the successor retired")
	})
	t.Run("a copy holding the older token is refused after the real server's first renewal", func(t *testing.T) {
		s := newStandIn(t, true)
		id, copyToken := s.activate()
		_, real := s.activate()
		s.wantRefresh(id, copyToken, http.StatusOK, "the copy first")
		s.wantRefresh(id, real, http.StatusOK, "the real server")
		s.wantRefresh(id, copyToken, http.StatusForbidden, "the copy after")
		s.wantRefresh(id, real, http.StatusOK, "the real server keeps renewing")
	})
	t.Run("a refused renewal moves nothing", func(t *testing.T) {
		s := newStandIn(t, true)
		id, t1 := s.activate()
		_, t2 := s.activate()
		s.svc.Set(func(s *Service) { s.Refuse = "license_inactive" })
		for _, tok := range []string{t1, t2} {
			if code, _ := s.refresh(id, tok); code != http.StatusForbidden {
				t.Fatalf("refused renewal = %d", code)
			}
		}
		s.svc.Set(func(s *Service) { s.Refuse = "" })
		_, t3 := s.activate()
		s.wantRefresh(id, t2, http.StatusOK, "T2 kept: the refused T1 did not count as a renewal")
		s.wantRefresh(id, t1, http.StatusForbidden, "T1 dropped by the rotation")
		s.wantRefresh(id, t3, http.StatusOK, "the successor")
	})
	t.Run("two activations at once: either answer renews, the later successor's first use retires the other", func(t *testing.T) {
		for kept := 0; kept < 2; kept++ {
			s := newStandIn(t, true)
			id, _ := s.activate()
			var wg sync.WaitGroup
			tokens := make([]string, 2)
			for i := range tokens {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					code, out := s.post("/connect/v2/activate", map[string]any{"key": predecessorKey, "fingerprint": s.fp})
					if code == http.StatusOK {
						tokens[i], _ = out["refresh_token"].(string)
					}
				}(i)
			}
			wg.Wait()
			if tokens[0] == "" || tokens[1] == "" {
				t.Fatalf("both activations answer 200: %q", tokens)
			}
			s.svc.mu.Lock()
			later := s.svc.instances[id].refreshToken
			s.svc.mu.Unlock()
			earlier := tokens[0]
			if earlier == later {
				earlier = tokens[1]
			}
			stored := []string{earlier, later}[kept]
			s.wantRefresh(id, stored, http.StatusOK, "the answer the server stored")
			s.wantRefresh(id, stored, http.StatusOK, "the answer the server stored, again")
			s.wantRefresh(id, later, http.StatusOK, "the later successor")
			s.wantRefresh(id, earlier, http.StatusForbidden, "the earlier one, retired by it")
		}
	})
}

// TestDefaultModeIsTheServiceDeployedToday: without the mode, an activation retires the token it replaces.
func TestDefaultModeIsTheServiceDeployedToday(t *testing.T) {
	s := newStandIn(t, false)
	if New(nil).KeepsPredecessor {
		t.Fatal("KeepsPredecessor is on by default before the service keeps predecessors in production")
	}
	id, t1 := s.activate()
	_, t2 := s.activate()
	s.wantRefresh(id, t1, http.StatusForbidden, "the replaced token, today")
	if code, _ := s.refresh(id, t2); code != http.StatusOK {
		t.Fatalf("the current token = %d, want 200", code)
	}
}
