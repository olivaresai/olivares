// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
)

// hookOriginalPaths is the member this client adds beside tool_input when it resolved a path.
const hookOriginalPaths = "olivares_original_paths"

// canonicalizeHookPayloadPaths rewrites only the copy forwarded to the governed PEP.
// It runs on the agent host, the only side that can resolve that host's symlinks.
type hookPathCalls struct {
	lstat        func(string) (os.FileInfo, error)
	evalSymlinks func(string) (string, error)
}

var hostHookPathCalls = hookPathCalls{lstat: os.Lstat, evalSymlinks: filepath.EvalSymlinks}

func canonicalizeHookPayloadPaths(body []byte) ([]byte, error) {
	return canonicalizeHookPayloadPathsWith(context.Background(), body, hostHookPathCalls)
}

func canonicalizeHookPayloadPathsWith(ctx context.Context, body []byte, calls hookPathCalls) ([]byte, error) {
	// Numbers are kept as written: the copy must hold the input the tool runs with.
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return body, nil
	}
	ti, ok := m["tool_input"].(map[string]any)
	if !ok {
		return body, nil
	}

	written := map[string]string{}
	for _, key := range []string{"file_path", "notebook_path"} {
		s, ok := ti[key].(string)
		if !ok || s == "" {
			continue
		}
		canon, didChange, err := canonicalizeExistingAncestorPathWith(ctx, s, calls)
		if err != nil {
			return nil, err
		}
		if didChange {
			ti[key] = canon
			written[key] = s
		}
	}
	if len(written) == 0 {
		return body, nil
	}
	// The endpoint decides on the resolved path; the call is recognized by the path as the
	// tool wrote it.
	m[hookOriginalPaths] = written

	out, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func canonicalizeExistingAncestorPath(p string) (string, bool, error) {
	return canonicalizeExistingAncestorPathWith(context.Background(), p, hostHookPathCalls)
}

func canonicalizeExistingAncestorPathWith(ctx context.Context, p string, calls hookPathCalls) (string, bool, error) {
	if !filepath.IsAbs(p) {
		return p, false, nil
	}

	clean := filepath.Clean(p)
	ancestor := clean
	for {
		if ctx.Err() != nil {
			return p, false, ctx.Err()
		}
		if _, err := calls.lstat(ancestor); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return p, false, err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return p, false, nil
		}
		ancestor = parent
	}

	if ctx.Err() != nil {
		return p, false, ctx.Err()
	}
	realAnc, err := calls.evalSymlinks(ancestor)
	if ctx.Err() != nil {
		return p, false, ctx.Err()
	}
	if err != nil {
		return p, false, err
	}
	tail, err := filepath.Rel(ancestor, clean)
	if err != nil {
		return p, false, err
	}
	canon := filepath.Join(realAnc, tail)
	if canon == clean {
		return clean, false, nil
	}
	return canon, true, nil
}
