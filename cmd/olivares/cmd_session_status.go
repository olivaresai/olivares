// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

const sessionStatusMCPTool = "olivares_set_status"

type sessionAgentStatusReporter interface {
	SetRunAgentStatus(ctx context.Context, tenant model.TenantID, session auth.Principal, statusLine, phase string) (sessions.RunAgentStatus, error)
}

func (e *engine) SetRunAgentStatus(ctx context.Context, tenant model.TenantID, session auth.Principal, statusLine, phase string) (sessions.RunAgentStatus, error) {
	if e == nil || e.sessionsMod == nil {
		return sessions.RunAgentStatus{}, errors.New("session runtime unavailable")
	}
	return e.sessionsMod.SetRunAgentStatus(ctx, tenant, session, statusLine, phase)
}

type sessionAgentStatusArgs struct {
	StatusLine string `json:"status_line"`
	Phase      string `json:"phase,omitempty"`
}

func (h *sessionMCPHandler) resolveStatusReporter() sessionAgentStatusReporter {
	if h == nil {
		return nil
	}
	if r, ok := h.configurer.(sessionAgentStatusReporter); ok && r != nil {
		return r
	}
	return nil
}

func (h *sessionMCPHandler) agentStatusTools(p auth.Principal) []mcpc.Tool {
	return agentStatusToolsWithReporter(h, p, h.resolveStatusReporter())
}

func agentStatusToolsWithReporter(h *sessionMCPHandler, p auth.Principal, reporter sessionAgentStatusReporter) []mcpc.Tool {
	if h == nil || !h.issuedSessionOnly || p.SessionRunRef == "" || reporter == nil {
		return nil
	}
	desc := "Report a concise one-line status (<= 80 characters, plain text) and optional one-word phase (<= 24 letters, digits, '-' or '_') for this session's current work. Rate-limited to one update every 2 seconds and cleared automatically when the turn ends."
	return []mcpc.Tool{
		sessionTool(sessionStatusMCPTool, desc, sessionAgentStatusArgs{}, []string{"status_line"}, false),
	}
}

func (h *sessionMCPHandler) callAgentStatusTool(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, id json.RawMessage, name string, arguments json.RawMessage) bool {
	return callAgentStatusToolWithReporter(w, r, h, h.resolveStatusReporter(), p, tenant, id, name, arguments)
}

func callAgentStatusToolWithReporter(
	w http.ResponseWriter,
	r *http.Request,
	h *sessionMCPHandler,
	reporter sessionAgentStatusReporter,
	p auth.Principal,
	tenant model.TenantID,
	id json.RawMessage,
	name string,
	arguments json.RawMessage,
) bool {
	if name != sessionStatusMCPTool {
		return false
	}
	if h == nil || !h.issuedSessionOnly || p.SessionRunRef == "" || reporter == nil {
		return false
	}
	var args sessionAgentStatusArgs
	if len(bytes.TrimSpace(arguments)) == 0 {
		arguments = []byte(`{}`)
	}
	if err := strictSessionJSON(bytes.NewReader(arguments), &args); err != nil {
		sessionRPCError(w, id, -32602, "Provide status_line (<= 80 characters) and optional phase (one word <= 24 characters)")
		return true
	}
	res, err := reporter.SetRunAgentStatus(r.Context(), tenant, p, args.StatusLine, args.Phase)
	if err != nil {
		code, msg := sessions.AgentStatusCode(err)
		headers := make(http.Header)
		if code == http.StatusTooManyRequests {
			headers.Set("Retry-After", "2")
		}
		raw, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"code":    statusErrCode(code),
				"message": msg,
			},
		})
		sessionToolResult(w, id, code, raw, headers)
		return true
	}
	raw, _ := json.Marshal(res)
	sessionToolResult(w, id, http.StatusOK, raw, nil)
	return true
}

func statusErrCode(httpStatus int) string {
	switch httpStatus {
	case http.StatusBadRequest:
		return "invalid_argument"
	case http.StatusUnauthorized:
		return "unauthenticated"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusTooManyRequests:
		return "rate_limited"
	default:
		return "internal_error"
	}
}

// newSessionStatusCmd builds `olivares session status "<one line>" [--phase <word>]`,
// which speaks to /session/mcp using strictly the running session's own issued bearer
// provisioned in OLIVARES_HOOK_PEP_TOKEN and OLIVARES_HOOK_PEP_URL.
func newSessionStatusCmd() *cobra.Command {
	cfg := &agentClientConfig{}
	var (
		phase    string
		endpoint string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "status <line>",
		Short:       "Report a one-line status and optional phase from inside this session",
		Long: "status updates this running session's own one-line activity status (at most 80 characters)\n" +
			"and optional one-word phase (at most 24 letters, digits, '-' or '_').\n\n" +
			"It authenticates strictly with this session's own session-scoped bearer credential\n" +
			"from OLIVARES_HOOK_PEP_TOKEN against /session/mcp derived from OLIVARES_HOOK_PEP_URL,\n" +
			"enforces a maximum of one update every 2 seconds, and clears automatically when the\n" +
			"current turn ends.",
		Example: "  olivares session status \"running integration tests\" --phase testing\n" +
			"  olivares session status \"inspecting schema migrations\" --phase reading",
		Args: func(_ *cobra.Command, args []string) error {
			switch len(args) {
			case 0:
				return exitcode.New(exitcode.Usage, errors.New("provide a one-line status string (at most 80 characters)"))
			case 1:
				return nil
			default:
				return exitcode.New(exitcode.Usage, errors.New("session status updates only the current session; pass a single quoted status line"))
			}
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			cleanLine, cleanPhase, err := sessions.NormalizeAgentStatus(args[0], phase)
			if err != nil {
				return exitcode.New(exitcode.Usage, err)
			}
			if err := cfg.load(); err != nil {
				return err
			}
			bearer, err := resolveOwnSessionBearer(cfg)
			if err != nil {
				return err
			}
			mcpURL, err := resolveOwnSessionMCPURL(cfg, endpoint)
			if err != nil {
				return err
			}
			client, err := ownSessionTransport(cfg, mcpURL, bearer)
			if err != nil {
				return err
			}
			res, err := invokeOwnSessionStatusMCP(cmd.Context(), client, mcpURL, bearer, cleanLine, cleanPhase)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(res)
			}
			if res.Phase != "" {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", res.Phase, res.StatusLine)
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), res.StatusLine)
			return err
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&phase, "phase", "", "optional single-word phase (<= 24 letters, digits, '-' or '_')")
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "explicit /session/mcp URL (default derived from $OLIVARES_HOOK_PEP_URL)")
	return cmd
}

// ownSessionTransport is the client for the session's own address. The server a person signed in
// to, and the certificate settings saved with that sign-in, are not this address's: a session
// needs none, and only the settings named on the command line apply.
func ownSessionTransport(cfg *agentClientConfig, mcpURL, bearer string) (*http.Client, error) {
	resolved := cliResolvedConfig{Server: mcpURL, Token: bearer}
	if cfg.changed("ca-cert") {
		resolved.CACert = cfg.caCert
	}
	if cfg.changed("pin-sha256") {
		resolved.PinSHA256 = cfg.pins
	}
	client, _, err := cliTransport(cliTransportOptions{Resolved: resolved, Insecure: cfg.insecure, Timeout: cfg.timeout})
	return client, err
}

func resolveOwnSessionBearer(cfg *agentClientConfig) (string, error) {
	if tok := strings.TrimSpace(envconfig.Get(envHookPEPToken)); tok != "" {
		return tok, nil
	}
	if cfgPath := strings.TrimSpace(envconfig.Get("OLIVARES_HOOK_PEP_CONFIG")); cfgPath != "" {
		if raw, err := os.ReadFile(cfgPath); err == nil {
			var parsed struct {
				Token string `json:"token"`
			}
			if json.Unmarshal(raw, &parsed) == nil && strings.TrimSpace(parsed.Token) != "" {
				return strings.TrimSpace(parsed.Token), nil
			}
		}
	}
	if cfg != nil && cfg.changed("token-file") && strings.TrimSpace(cfg.token) != "" {
		return strings.TrimSpace(cfg.token), nil
	}
	return "", exitcode.New(exitcode.Auth, errors.New("session status requires this session's own bearer credential (OLIVARES_HOOK_PEP_TOKEN)"))
}

func resolveOwnSessionMCPURL(cfg *agentClientConfig, explicitEndpoint string) (string, error) {
	if ep := strings.TrimSpace(explicitEndpoint); ep != "" {
		u, err := url.Parse(ep)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return "", exitcode.New(exitcode.Usage, fmt.Errorf("invalid --endpoint %q", ep))
		}
		return ep, nil
	}
	if cfg != nil && cfg.changed("server") && strings.TrimSpace(cfg.server) != "" {
		if derived, ok := deriveSessionMCPURL(cfg.server); ok {
			return derived, nil
		}
	}
	if raw := strings.TrimSpace(envconfig.Get(envHookPEPURL)); raw != "" {
		if derived, ok := deriveSessionMCPURL(raw); ok {
			return derived, nil
		}
	}
	if cfgPath := strings.TrimSpace(envconfig.Get("OLIVARES_HOOK_PEP_CONFIG")); cfgPath != "" {
		if raw, err := os.ReadFile(cfgPath); err == nil {
			var parsed struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(raw, &parsed) == nil && strings.TrimSpace(parsed.URL) != "" {
				if derived, ok := deriveSessionMCPURL(parsed.URL); ok {
					return derived, nil
				}
			}
		}
	}
	return "", exitcode.New(exitcode.Usage, errors.New("session MCP server URL not configured; run inside a managed Olivares session (OLIVARES_HOOK_PEP_URL) or pass --endpoint"))
}

func deriveSessionMCPURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return "", false
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "/session/mcp", "", "", ""
	return u.String(), true
}

func invokeOwnSessionStatusMCP(ctx context.Context, client *http.Client, mcpURL, bearer, statusLine, phase string) (sessions.RunAgentStatus, error) {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": sessionStatusMCPTool,
			"arguments": sessionAgentStatusArgs{
				StatusLine: statusLine,
				Phase:      phase,
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return sessions.RunAgentStatus{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, bytes.NewReader(body))
	if err != nil {
		return sessions.RunAgentStatus{}, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", sessionMCPRevision)

	resp, err := client.Do(req)
	if err != nil {
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Auth, errors.New("this session's bearer credential was rejected or expired"))
	case http.StatusForbidden:
		msg := strings.TrimSpace(string(raw))
		if msg == "" {
			msg = "only a running session's own credential may report its status"
		}
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Auth, errors.New(msg))
	default:
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, fmt.Errorf("session MCP returned HTTP %d", resp.StatusCode))
	}

	var rpc struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				HTTPStatus int             `json:"http_status"`
				Body       json.RawMessage `json:"body"`
			} `json:"structuredContent"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, fmt.Errorf("decode session MCP response: %w", err))
	}
	if rpc.Error != nil {
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Usage, errors.New(rpc.Error.Message))
	}
	status := rpc.Result.StructuredContent.HTTPStatus
	if rpc.Result.IsError || status >= 400 {
		msg := extractToolErrorMessage(rpc.Result.StructuredContent.Body)
		switch status {
		case http.StatusBadRequest:
			return sessions.RunAgentStatus{}, exitcode.New(exitcode.Usage, errors.New(msg))
		case http.StatusUnauthorized, http.StatusForbidden:
			return sessions.RunAgentStatus{}, exitcode.New(exitcode.Auth, errors.New(msg))
		case http.StatusTooManyRequests:
			return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, errors.New(msg))
		default:
			return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, errors.New(msg))
		}
	}
	var out sessions.RunAgentStatus
	if err := json.Unmarshal(rpc.Result.StructuredContent.Body, &out); err != nil {
		return sessions.RunAgentStatus{}, exitcode.New(exitcode.Server, fmt.Errorf("decode session status: %w", err))
	}
	return out, nil
}

func extractToolErrorMessage(raw json.RawMessage) string {
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &env) == nil {
		if env.Error.Message != "" {
			return env.Error.Message
		}
		if env.Message != "" {
			return env.Message
		}
	}
	if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
		return trimmed
	}
	return "session status update failed"
}
