// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

// managedSessionLimit bounds the upstream sessions one managed server keeps in memory. An entry is a few
// words and the client's own initialize (maxKeptInitialize): the bound is a memory fence far above
// the 600 clients the product shows, not a client limit. At the limit the principal idle longest is
// dropped (a scan of the table) and re-initializes on its next call.
const managedSessionLimit = 4096

// managedMCPSession is one principal's upstream session. mu guards it and is held across that principal's
// upstream calls; the gateway of the configuration file (filesession.go) holds it only to read or change
// the session. lastUse is guarded by the forwarder's table lock.
type managedMCPSession struct {
	mu          sync.Mutex
	id, version string
	requests    int64 // requests numbered in the upstream session (nextID)
	lastUse     uint64
	opened      bool            // the server answered an initialize of this client
	initialize  json.RawMessage // that initialize, to open a lost session as the client had
	used        time.Time       // when its last request started
}

// firstSessionRequestID is above the numbers MCP clients count their own requests from: a cancellation
// that names a client's own request never hits another call of the upstream session.
const firstSessionRequestID = 1 << 30

// nextID numbers a request. A server routes its answers by id, so inside an upstream session no id comes
// twice: the late answer of an abandoned call must not end the next one. Outside a session each request
// stands alone and carries 1.
func (s *managedMCPSession) nextID() int64 {
	if s == nil || s.id == "" {
		return 1
	}
	s.requests++
	return firstSessionRequestID + s.requests
}

var errManagedInitializeRequired = errors.New("mcp gateway: initialize required for this client")

// EnableManagedForwarding makes f a store-owned forwarder: each client must initialize
// its own upstream MCP session, which f keeps, replays on every later call and opens again
// when the server lost it.
func EnableManagedForwarding(f *UpstreamForwarder) {
	f.managed = true
	f.sessions = map[string]*managedMCPSession{}
}

// managedSession returns the session of the request's principal, creating it for an initialize
// (dropping the least recently used when the table is full). Any other method needs an existing one,
// except in the gateway of the configuration file, whose clients need not initialize.
// An evicted principal whose call is still in flight finishes on its dropped session and initializes
// again on its next call. ponytail: eviction is by last request start, so it needs 4096 other
// principals to initialize inside one upstream round trip; upgrade when an operator sees it.
func (f *UpstreamForwarder) managedSession(req mcpc.UpstreamRequest) (*managedMCPSession, error) {
	key := managedMCPSessionKey(req)
	f.mu.Lock()
	defer f.mu.Unlock()
	session := f.sessions[key]
	if session == nil {
		if f.managed && req.Method != "initialize" {
			return nil, errManagedInitializeRequired
		}
		if len(f.sessions) >= managedSessionLimit {
			f.dropLeastRecentlyUsed()
		}
		session = &managedMCPSession{}
		if f.sessions == nil {
			f.sessions = map[string]*managedMCPSession{}
		}
		f.sessions[key] = session
	}
	f.tick++
	session.lastUse = f.tick
	return session, nil
}

func (f *UpstreamForwarder) dropLeastRecentlyUsed() {
	var oldest string
	var oldestUse uint64
	for key, session := range f.sessions {
		if oldest == "" || session.lastUse < oldestUse {
			oldest, oldestUse = key, session.lastUse
		}
	}
	delete(f.sessions, oldest)
}

// The RS has one explicit issuer/resource. Client, subject and granted scopes
// namespace its upstream handshake; a foreign principal cannot reuse it.
func managedMCPSessionKey(req mcpc.UpstreamRequest) string {
	scopes := append([]string(nil), req.Scopes...)
	sort.Strings(scopes)
	raw, _ := json.Marshal([]any{req.Subject, req.ClientID, scopes})
	return string(raw)
}

func validManagedMCPSessionID(id string) bool {
	return len(id) <= 256 && !strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r > 0x7e })
}

// readMCPResponse reads the answer to request id: a JSON body as it came or, in an event stream, the message
// that answers it. Each observed response still passes strict JSON-RPC correlation before it can
// settle completed. serve takes what the server sends before that; without it a request of the server ends
// the read, unanswered.
func readMCPResponse(resp *http.Response, id int64, serve func(serverMessage) error) ([]byte, error) {
	reader := io.LimitReader(resp.Body, mcpForwardMaxResponse+1)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw, err := io.ReadAll(reader)
		if errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
			return nil, err
		}
		if err != nil {
			return nil, fmt.Errorf("mcp gateway: unreadable response: %w", err)
		}
		if len(raw) > mcpForwardMaxResponse {
			return nil, errors.New("mcp gateway: response exceeds bounded size")
		}
		return raw, nil
	}
	scan := bufio.NewScanner(reader)
	scan.Buffer(make([]byte, 0, 64<<10), mcpForwardMaxResponse)
	var data strings.Builder
	total := 0
	flush := func() ([]byte, error) {
		if data.Len() == 0 {
			return nil, nil
		}
		raw := []byte(data.String())
		data.Reset()
		var message serverMessage
		if json.Unmarshal(raw, &message) != nil {
			return nil, errors.New("mcp gateway: invalid SSE message")
		}
		if serve != nil && message.Method != "" {
			return nil, serve(message)
		}
		if len(message.ID) == 0 && strings.HasPrefix(message.Method, "notifications/") {
			return nil, nil
		}
		if _, _, err := mcpc.ParseStrictJSONRPCResponse(raw, id); err != nil {
			return nil, errors.New("mcp gateway: uncorrelated or unsupported SSE message")
		}
		return raw, nil
	}
	for scan.Scan() {
		line := scan.Text()
		total += len(line) + 1
		if total > mcpForwardMaxResponse {
			return nil, errors.New("mcp gateway: response exceeds bounded size")
		}
		if line == "" {
			if raw, err := flush(); raw != nil || err != nil {
				return raw, err
			}
		}
		if strings.HasPrefix(line, "data:") {
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if errors.Is(scan.Err(), mcpc.ErrUpstreamCredentialDisclosure) {
		return nil, scan.Err()
	}
	if scan.Err() != nil {
		return nil, fmt.Errorf("mcp gateway: unreadable SSE response: %w", scan.Err())
	}
	if raw, err := flush(); raw != nil || err != nil {
		return raw, err
	}
	return nil, errors.New("mcp gateway: no correlated SSE response")
}
