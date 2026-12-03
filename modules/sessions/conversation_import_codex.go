// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The Codex half of the conversation import (conversation_import.go). Codex keeps one
// rollout per conversation under an internal design note (not shipped)<timestamp>-<thread>.jsonl
// in its home (CODEX_HOME). Its first record names the thread and the folder it ran
// in; the first thing the person asked is its title, as for Claude Code. Nothing is
// launched and nothing in the home is written.

// readCodexRolloutCandidate reads a rollout's head: the thread its first record names,
// the folder, and the person's first message. ok is false for a rollout that names no
// thread or folder, and for a subagent's, which is somebody else's conversation.
func readCodexRolloutCandidate(ctx context.Context, r io.Reader, ref string, modified time.Time) (c conversationCandidate, ok bool, err error) {
	reader := bufio.NewReader(io.LimitReader(r, importRolloutHead))
	line, err := readBoundedLine(reader, importRolloutHead)
	if err != nil && !errors.Is(err, io.EOF) {
		return c, false, nil // a head past the bound names nothing it can be read by
	}
	var first struct {
		Type    string `json:"type"`
		Payload struct {
			ID     string          `json:"id"`
			Cwd    string          `json:"cwd"`
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &first) != nil || first.Type != "session_meta" ||
		!claudeSessionIDPattern.MatchString(first.Payload.ID) || !filepath.IsAbs(first.Payload.Cwd) {
		return c, false, nil
	}
	var source map[string]json.RawMessage
	if json.Unmarshal(first.Payload.Source, &source) == nil {
		if _, child := source["subagent"]; child {
			return c, false, nil
		}
	}
	c = conversationCandidate{ProfileRef: ref, ID: first.Payload.ID, Folder: filepath.Clean(first.Payload.Cwd), Modified: modified}
	for err == nil && c.Title == "" {
		if cerr := ctx.Err(); cerr != nil {
			return c, false, cerr
		}
		line, err = readBoundedLine(reader, importRolloutHead)
		var rec struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"payload"`
		}
		if len(line) > 0 && json.Unmarshal(line, &rec) == nil && rec.Type == "event_msg" && rec.Payload.Type == "user_message" {
			c.Title = clipBytes(strings.SplitN(strings.TrimSpace(rec.Payload.Message), "\n", 2)[0], messageFirstLineMax)
		}
	}
	// A record past the bound ends the search for a title; the conversation is still offered.
	if c.Title == "" {
		c.Title = c.ID
	}
	return c, true, nil
}

// codexRolloutName reports a rollout file named for thread id.
func codexRolloutName(name, id string) bool {
	return strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl") &&
		(strings.HasSuffix(name, "-"+id+".jsonl") || strings.Contains(name, "-"+id+"_"))
}

// listCodexConversations offers the newest rollouts under sessions/ (at most
// importMaxRollouts), each one take accepts. A directory that is a link is not
// followed and a file that is not a regular one is not opened.
func listCodexConversations(ctx context.Context, home *os.Root, ref string, take func(id string) (bool, error)) ([]conversationCandidate, error) {
	sessions, err := openRealDir(home, "sessions")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer sessions.Close()
	var rollouts []string
	err = fs.WalkDir(sessions.FS(), ".", func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			return nil // a directory that cannot be listed adds nothing
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), ".jsonl") {
			rollouts = append(rollouts, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The path carries the date, so the newest sort first.
	sort.Sort(sort.Reverse(sort.StringSlice(rollouts)))
	if len(rollouts) > importMaxRollouts {
		rollouts = rollouts[:importMaxRollouts]
	}
	var out []conversationCandidate
	for _, p := range rollouts {
		c, ok, err := readCodexRolloutFile(ctx, sessions, p, ref)
		if err != nil {
			return out, err
		}
		if !ok || !codexRolloutName(p[strings.LastIndex(p, "/")+1:], c.ID) {
			continue
		}
		offered, err := take(c.ID)
		if err != nil {
			return out, err
		}
		if offered {
			out = append(out, c)
		}
	}
	return out, nil
}

// readCodexRolloutFile reads one rollout's head; a file that changed into something
// other than a regular file is skipped.
func readCodexRolloutFile(ctx context.Context, dir *os.Root, name, ref string) (conversationCandidate, bool, error) {
	f, err := dir.Open(name)
	if err != nil {
		return conversationCandidate{}, false, nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return conversationCandidate{}, false, nil
	}
	return readCodexRolloutCandidate(ctx, f, ref, info.ModTime())
}

// readCodexConversationCandidate finds the rollout of thread id in a Codex home, as a
// session's activity finds it (findCodexActivityTranscript), and reads its head. A
// rollout that is not there, or that names another thread, is errClaudeTranscriptMissing.
func readCodexConversationCandidate(ctx context.Context, home *os.Root, ref, id string) (conversationCandidate, error) {
	var found claudeTranscript
	visited := 0
	for _, name := range []string{"sessions", "archived_sessions"} {
		dir, err := openRealDir(home, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = findCodexActivityTranscript(ctx, dir, id, 0, name == "sessions", &visited, &found)
			dir.Close()
		}
		if err != nil {
			if found.f != nil {
				found.Close()
			}
			return conversationCandidate{}, err
		}
	}
	if found.f == nil {
		return conversationCandidate{}, errClaudeTranscriptMissing
	}
	defer found.Close()
	c, ok, err := readCodexRolloutCandidate(ctx, found.f, ref, found.info.ModTime())
	if err != nil {
		return conversationCandidate{}, err
	}
	if !ok || c.ID != id {
		return conversationCandidate{}, errClaudeTranscriptMissing
	}
	return c, nil
}

// importConversationDriver is the tool whose server login holds conversation id, for
// an import that names no profile: Codex when its server login holds a rollout of that
// thread, otherwise Claude Code, the default tool. Only paths and the rollout's head
// are read.
func importConversationDriver(ctx context.Context, home, id string) string {
	if home == "" || !claudeSessionIDPattern.MatchString(id) {
		return providerDriverClaude
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return providerDriverClaude
	}
	defer root.Close()
	if _, err := readCodexConversationCandidate(ctx, root, "", id); err == nil {
		return providerDriverCodex
	}
	return providerDriverClaude
}
