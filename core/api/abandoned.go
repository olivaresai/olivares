// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
)

// The transport's half of the rule in core/auth/abandoned.go.
//
// Every site that cannot complete a decision still answers closed: 401, the route's
// refusal, a concealing 404, 409 setup_required, 503. When the site filed that decision as
// not made because its caller went away (auth.DecisionNotMade), that answer reports a
// refusal or an outage that happened to nobody. Here, where the answer leaves, it becomes what did happen: 408
// request_abandoned (grpc.go answers Canceled the same way). The caller is gone and reads
// neither; the access log, the request metrics and the availability figures do.
//
// It replaces only an answer given while the request's LATEST decision stands undecided
// (auth.DecisionAbandoned). A refusal an engine reached, before or after the caller left,
// is answered and recorded as the refusal it is; so is every answer of a request whose
// decisions all completed. A 5xx other than 503 is a fault of the server's and stays one.

// errServerShutdown is the cause every request context ends with at Shutdown
// (NewHTTPServer): the server's end of a request, which is not its caller's.
var errServerShutdown = errors.New("api: the server is shutting down")

// abandonedSentence is the whole message of every REST 408 request_abandoned. The error
// under it is the server's (a store statement, an ended transaction, a joined fault) and is
// never sent to the client, whose caller is gone in any case.
const abandonedSentence = "request abandoned"

// abandonedRequests marks each request's own context for the rule and answers 408 for a
// closed answer to a decision the caller did not wait for. It sits inside accessLog, so
// the line and the metrics carry the 408.
func (s *Server) abandonedRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(auth.WithRequest(r.Context()))
		defer auth.EndRequest(r.Context()) // answered: no caller to leave from here on
		next.ServeHTTP(&abandonedAnswer{ResponseWriter: w, ctx: r.Context()}, r)
	})
}

type abandonedAnswer struct {
	http.ResponseWriter
	ctx      context.Context
	replaced bool
}

func (a *abandonedAnswer) WriteHeader(code int) {
	closed := code == http.StatusServiceUnavailable ||
		(code >= http.StatusBadRequest && code < http.StatusInternalServerError && code != http.StatusRequestTimeout)
	if !closed || !auth.DecisionAbandoned(a.ctx) {
		a.ResponseWriter.WriteHeader(code)
		return
	}
	a.replaced = true
	h := a.Header()
	for _, name := range []string{"Retry-After", "WWW-Authenticate", "Content-Length"} {
		h.Del(name) // they describe the answer this one replaces
	}
	writeJSON(a.ResponseWriter, http.StatusRequestTimeout, ErrorBody("request_abandoned", abandonedSentence))
}

// Write drops the body of the answer WriteHeader replaced.
func (a *abandonedAnswer) Write(p []byte) (int, error) {
	if a.replaced {
		return len(p), nil
	}
	return a.ResponseWriter.Write(p)
}

// Unwrap keeps the base writer's Flush, deadlines and Hijack reachable (statusRecorder).
func (a *abandonedAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// RequestContext is the context of the request w answers, for an error writer that is handed
// the writer and the error alone: the shared mapping asks it whether the caller left, and
// names the request in the log (StoreErrorBodyForRequest). It is the context the engine
// marked, found under every writer a module laid over it that has Unwrap, as
// http.ResponseController finds the connection. A writer that answers no request of this
// server (a background sweep's, a test's recorder) gives context.Background().
//
// A function that holds the request passes r.Context().
func RequestContext(w http.ResponseWriter) context.Context {
	for {
		if a, ok := w.(*abandonedAnswer); ok {
			return a.ctx
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return context.Background()
		}
		w = u.Unwrap()
	}
}
