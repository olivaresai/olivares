// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// The approval budget (B1 6.7, row 26; budget row 4): a session's request for approval
// reaches the page open on that session, and the home page that shows every session, with
// a median of at most one second and never more than two, alone and with twenty sessions
// at work. Each session's tool is the fake tool, and every one of them keeps reporting what
// it does all along, so the home page's stream is busy while the requests begin and end.
const (
	approvalMedianBudget = time.Second
	approvalMaxBudget    = 2 * time.Second
)

func approvalBudgetForBuild() (toolInterval, medianBudget, maxBudget time.Duration) {
	if raceDetectorEnabled {
		// Under -race on 2-vCPU runners, race instrumentation slows pure-Go SQLite
		// down ~25x (prepareSchema: ~0.8 s vs ~17-21 s), so 20 sessions ticking every
		// 50 ms saturate the single SQLite connection and starve GOMAXPROCS=2. Pacing
		// the background tool stream and scaling the wall-clock ceiling keeps all 20
		// concurrent sessions, streams, and 240 approval frames exercised under -race.
		return 250 * time.Millisecond, 5 * time.Second, 10 * time.Second
	}
	return 50 * time.Millisecond, approvalMedianBudget, approvalMaxBudget
}

// arrivalLog keeps every frame one page's stream delivered, stamped when it arrived.
type arrivalLog struct {
	mu  sync.Mutex
	got []streamArrival
}

func (l *arrivalLog) drain(ch <-chan streamArrival) {
	for a := range ch {
		l.mu.Lock()
		l.got = append(l.got, a)
		l.mu.Unlock()
		if a.err != nil {
			return
		}
	}
}

// after is how long after since the first frame of run arrived, or false at the bound
// (or immediately if the stream ended with an error before delivering the frame).
func (l *arrivalLog) after(run string, since time.Time, bound time.Duration) (time.Duration, error, bool) {
	deadline := since.Add(bound)
	for {
		l.mu.Lock()
		var streamErr error
		for _, a := range l.got {
			if a.err != nil {
				streamErr = a.err
				continue
			}
			if a.dto.RunRef == run && !a.at.Before(since) {
				l.mu.Unlock()
				return a.at.Sub(since), nil, true
			}
		}
		l.mu.Unlock()
		if streamErr != nil {
			return 0, streamErr, false
		}
		if time.Now().After(deadline) {
			return 0, nil, false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// openHomeStream opens the stream of every session, the one the home page listens to.
func openHomeStream(t *testing.T, h *harness, admin string, tenant model.TenantID) <-chan streamArrival {
	t.Helper()
	ts := httptest.NewServer(h.srv.Handler())
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/sessions/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	out := make(chan streamArrival, 16)
	go readStreamArrivals(ctx, streamConnected(t, res), out)
	return out
}

// launchOwnSession starts a session on profile whose tool reports a conversation of its own
// (sid), as twenty different sessions do, and waits for the run's live row. Sessions that
// all report one conversation would share one live row.
func launchOwnSession(t *testing.T, h *harness, fr *fakeRunner, admin string, tenant model.TenantID, profile, sid string) string {
	t.Helper()
	fr.mu.Lock()
	fr.initSID = sid
	fr.mu.Unlock()
	r := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": profile}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("launch = %d %s", r.code, r.raw)
	}
	run, _ := r.body["run_ref"].(string)
	waitFor(t, "live_ref on "+run, func() bool {
		g := h.do("GET", "/v1/m/sessions/runs/"+run, admin, tenantHdr(tenant))
		v, _ := g.body["live_ref"].(string)
		return v != "" && g.body["claude_session_id"] == sid
	})
	return run
}

func TestApprovalFramesReachTheirPagesWithinBudgetAloneAndWithTwentySessions(t *testing.T) {
	for _, sessions := range []int{1, 20} {
		t.Run(fmt.Sprintf("%d sessions", sessions), func(t *testing.T) {
			fr := &fakeRunner{initSID: dupID}
			clk := &testClock{now: baseTime}
			h, admin, tenant, profile, _ := profiledHTTP(t, fr, clk)
			runs := make([]string, sessions)
			principals := make([]auth.Principal, sessions)
			pages := make([]*arrivalLog, sessions)
			for i := range runs {
				runs[i] = launchOwnSession(t, h, fr, admin, tenant, profile, fmt.Sprintf("sess-%02d", i))
			}
			for i, run := range runs {
				principals[i] = currentSessionPrincipal(t, h, admin, tenant, run)
				pages[i] = &arrivalLog{}
				go pages[i].drain(openRunStream(t, h, admin, tenant, run))
			}
			home := &arrivalLog{}
			go home.drain(openHomeStream(t, h, admin, tenant))

			// Every tool reports what it does, all along, on the home page's stream.
			toolInterval, medianBudget, maxBudget := approvalBudgetForBuild()
			ctx, stopTools := context.WithCancel(context.Background())
			var tools sync.WaitGroup
			for i := range runs {
				tools.Add(1)
				go func(i int) {
					defer tools.Done()
					tick := time.NewTicker(toolInterval)
					defer tick.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-tick.C:
							_ = h.m.onEdge(ctx, tenant.String(), sessEdge(fmt.Sprintf("tool-%02d", i), "file", "/work/file", sdkmodel.ModeRead, "Read", time.Now()))
						}
					}
				}(i)
			}
			defer func() {
				stopTools()
				tools.Wait()
			}()

			var took []time.Duration
			measure := func(what string, act func(i int)) {
				t.Helper()
				began := make([]time.Time, sessions)
				var all sync.WaitGroup
				for i := range runs {
					all.Add(1)
					go func(i int) {
						defer all.Done()
						began[i] = time.Now()
						act(i)
					}(i)
				}
				all.Wait()
				for i, run := range runs {
					for page, log := range map[string]*arrivalLog{"its session's page": pages[i], "the home page": home} {
						d, streamErr, ok := log.after(run, began[i], maxBudget+time.Second)
						if !ok {
							if streamErr != nil {
								t.Fatalf("%s: %s stream ended before showing session %d of %d: %v", what, page, i+1, sessions, streamErr)
							}
							t.Fatalf("%s: %s never showed session %d of %d within %s (elapsed %s)", what, page, i+1, sessions, maxBudget+time.Second, time.Since(began[i]))
						}
						took = append(took, d)
					}
				}
			}
			for round := range 3 {
				ends := make([]func(), sessions)
				measure(fmt.Sprintf("round %d, the request began", round+1), func(i int) {
					end, err := h.m.BeginApprovalWait(context.Background(), principals[i], model.NewID().String(), clk.get().Add(time.Minute))
					if err != nil {
						t.Errorf("session %d: %v", i+1, err)
						return
					}
					ends[i] = end
				})
				measure(fmt.Sprintf("round %d, the request was decided", round+1), func(i int) {
					if ends[i] != nil {
						ends[i]()
					}
				})
			}
			slices.Sort(took)
			median, worst := took[len(took)/2], took[len(took)-1]
			t.Logf("%d sessions: %d approval frames, median %s, max %s (budget: median %s, max %s)", sessions, len(took), median, worst, medianBudget, maxBudget)
			if median > medianBudget || worst > maxBudget {
				t.Fatalf("%d sessions: approval frames took median %s and max %s, want at most %s and %s", sessions, median, worst, medianBudget, maxBudget)
			}
		})
	}
}
