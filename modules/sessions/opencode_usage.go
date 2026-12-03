// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// OpenCode 1.19.6 puts only the final assistant step's tokens in ACP
// PromptResponse.usage, omitting earlier tool-call steps (finish: "tool-calls")
// and any assistant step completed during a turn that was cut before
// PromptResponse. Meanwhile OpenCode writes every assistant step's token counts
// into XDG_DATA_HOME/opencode/opencode.db (table message, plus child sessions in
// table session).
//
// openCodeSession reads those assistant token counts per conversation (numbers
// only, never message text or tool arguments) through os.OpenRoot into a private
// scratch directory under the engine's own data directory — never TMPDIR and
// never handing SQLite a path inside a child-writable folder — bounded by
// maxOpenCodeUsageDBBytes and skipped whenever the files' sizes and modification
// times have not changed since the previous read.

// maxOpenCodeUsageDBBytes bounds the total bytes copied across opencode.db and
// its -wal / -journal companions on a turn. Above this ceiling (or if a file
// grows past it during the copy), the engine skips the copy without reading a
// truncated prefix and falls back to ACP PromptResponse.usage.
const maxOpenCodeUsageDBBytes int64 = 32 << 20

type openCodeDBStamp struct {
	mainSize, walSize, journalSize       int64
	mainModNano, walModNano, jrnlModNano int64
	mainHead                             [32]byte
	walHead                              [64]byte
	hasWAL, hasJournal                   bool
}

type stdoutUsageEnricher interface {
	enrichStdoutUsage(line []byte) []byte
}

func (m *Module) openCodeScratchDir() string {
	if m == nil || m.rt == nil {
		return ""
	}
	if d := strings.TrimSpace(m.rt.credentialDataDir); d != "" {
		return filepath.Join(d, "tmp")
	}
	if len(m.rt.confineProtect) > 0 && strings.TrimSpace(m.rt.confineProtect[0]) != "" {
		return filepath.Join(m.rt.confineProtect[0], "tmp")
	}
	return ""
}

func openCodeDataHome(spec LaunchSpec, profile *ProviderHomeSnapshot) string {
	for _, ev := range spec.Env {
		if ev.Name == envXDGDataHome && strings.TrimSpace(ev.Value) != "" {
			return strings.TrimSpace(ev.Value)
		}
	}
	if profile != nil && strings.TrimSpace(profile.UserHome) != "" {
		return filepath.Join(strings.TrimSpace(profile.UserHome), ".local", "share")
	}
	return ""
}

func openBoundedToolFile(root *os.Root, name string, maxBytes int64) (*os.File, os.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, serr := f.Stat()
	if serr != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, errors.New("opencode database file is not a regular file")
	}
	if size := info.Size(); size < 0 || size > maxBytes {
		_ = f.Close()
		return nil, nil, errors.New("opencode database file exceeds size limit")
	}
	return f, info, nil
}

func copyBoundedToolFile(f *os.File, remaining int64, dst string) (int64, error) {
	if remaining < 0 {
		return 0, errors.New("opencode database copy budget exhausted")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	written, err := io.Copy(out, io.LimitReader(f, remaining+1))
	if err != nil {
		_ = out.Close()
		return 0, err
	}
	if cerr := out.Close(); cerr != nil {
		return 0, cerr
	}
	if written > remaining {
		// The session grew the file past the budget while it was being read;
		// refuse rather than handing SQLite a truncated prefix.
		return 0, errors.New("opencode database grew past size limit during copy")
	}
	return written, nil
}

func readOpenCodeDBUsage(
	scratchRoot string,
	toolHomes []string,
	dataHome, sessionID string,
	prevStamp *openCodeDBStamp,
	prevTotal modelUsage,
) (modelUsage, openCodeDBStamp, bool) {
	scratchRoot = strings.TrimSpace(scratchRoot)
	dataHome = strings.TrimSpace(dataHome)
	sessionID = strings.TrimSpace(sessionID)
	if scratchRoot == "" || dataHome == "" || sessionID == "" {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	homes := toolHomes
	if len(homes) == 0 {
		homes = []string{dataHome}
	}
	root, err := openToolDir(homes, filepath.Join(dataHome, "opencode"))
	if err != nil {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	defer func() { _ = root.Close() }()

	const dbRel = "opencode.db"
	mainFile, mainInfo, err := openBoundedToolFile(root, dbRel, maxOpenCodeUsageDBBytes)
	if err != nil {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	defer func() { _ = mainFile.Close() }()

	stamp := openCodeDBStamp{
		mainSize:    mainInfo.Size(),
		mainModNano: mainInfo.ModTime().UnixNano(),
	}
	_, _ = mainFile.ReadAt(stamp.mainHead[:], 0)
	budget := maxOpenCodeUsageDBBytes - mainInfo.Size()

	var walFile, jrnlFile *os.File
	if wf, winfo, werr := openBoundedToolFile(root, dbRel+"-wal", budget); werr == nil {
		walFile = wf
		defer func() { _ = walFile.Close() }()
		stamp.hasWAL = true
		stamp.walSize = winfo.Size()
		stamp.walModNano = winfo.ModTime().UnixNano()
		_, _ = walFile.ReadAt(stamp.walHead[:], 0)
		budget -= winfo.Size()
	} else if !errors.Is(werr, fs.ErrNotExist) {
		return modelUsage{}, openCodeDBStamp{}, false
	}

	if jf, jinfo, jerr := openBoundedToolFile(root, dbRel+"-journal", budget); jerr == nil {
		jrnlFile = jf
		defer func() { _ = jrnlFile.Close() }()
		stamp.hasJournal = true
		stamp.journalSize = jinfo.Size()
		stamp.jrnlModNano = jinfo.ModTime().UnixNano()
	} else if !errors.Is(jerr, fs.ErrNotExist) {
		return modelUsage{}, openCodeDBStamp{}, false
	}

	if prevStamp != nil && *prevStamp == stamp {
		return prevTotal, stamp, true
	}

	if err := os.MkdirAll(scratchRoot, 0o700); err != nil {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	privateDir, err := os.MkdirTemp(scratchRoot, "opencode-usage-")
	if err != nil {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	defer func() { _ = os.RemoveAll(privateDir) }()

	privateDB := filepath.Join(privateDir, dbRel)
	remaining := maxOpenCodeUsageDBBytes
	n, err := copyBoundedToolFile(mainFile, remaining, privateDB)
	if err != nil {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	remaining -= n
	if walFile != nil {
		n, err = copyBoundedToolFile(walFile, remaining, privateDB+"-wal")
		if err != nil {
			return modelUsage{}, openCodeDBStamp{}, false
		}
		remaining -= n
	}
	if jrnlFile != nil {
		if _, err = copyBoundedToolFile(jrnlFile, remaining, privateDB+"-journal"); err != nil {
			return modelUsage{}, openCodeDBStamp{}, false
		}
	}

	dsn := "file:" + (&url.URL{Path: privateDB}).EscapedPath() + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	defer func() { _ = db.Close() }()

	rows, err := db.Query(
		`SELECT data FROM message WHERE session_id = ? OR session_id IN (SELECT id FROM session WHERE parent_id = ?)`,
		sessionID, sessionID,
	)
	if err != nil {
		rows, err = db.Query(`SELECT data FROM message WHERE session_id = ?`, sessionID)
		if err != nil {
			return modelUsage{}, openCodeDBStamp{}, false
		}
	}
	defer func() { _ = rows.Close() }()

	var total modelUsage
	assistants := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var msg struct {
			Role   string `json:"role"`
			Tokens *struct {
				Total     int64 `json:"total"`
				Input     int64 `json:"input"`
				Output    int64 `json:"output"`
				Reasoning int64 `json:"reasoning"`
				Cache     struct {
					Read  int64 `json:"read"`
					Write int64 `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
		}
		if json.Unmarshal([]byte(raw), &msg) != nil || msg.Role != "assistant" || msg.Tokens == nil {
			continue
		}
		step := acpUsage{
			TotalTokens:       msg.Tokens.Total,
			InputTokens:       msg.Tokens.Input,
			OutputTokens:      msg.Tokens.Output,
			ThoughtTokens:     msg.Tokens.Reasoning,
			CachedReadTokens:  msg.Tokens.Cache.Read,
			CachedWriteTokens: msg.Tokens.Cache.Write,
		}.tokens()
		total.InputTokens += step.InputTokens
		total.OutputTokens += step.OutputTokens
		total.CacheReadTokens += step.CacheReadTokens
		total.CacheCreationTokens += step.CacheCreationTokens
		assistants++
	}
	if rows.Err() != nil || assistants == 0 {
		return modelUsage{}, openCodeDBStamp{}, false
	}
	return total, stamp, true
}

func minModelUsageByTotalInput(dbTotal, priorCredited modelUsage) modelUsage {
	// priorCredited may come either from detailed per-model credited counters or
	// from legacy aggregate input_tokens / output_tokens columns (where input_tokens
	// holds uncached + cacheRead + cacheCreation). Cap the baseline so previously
	// credited turns are not billed again while any step persisted in opencode.db
	// during an earlier cut turn remains above the baseline and gets credited.
	priorTotalIn := priorCredited.totalInputTokens()
	dbTotalIn := dbTotal.totalInputTokens()
	var base modelUsage
	base.OutputTokens = min(dbTotal.OutputTokens, priorCredited.OutputTokens)
	if priorTotalIn >= dbTotalIn {
		base.InputTokens = dbTotal.InputTokens
		base.CacheReadTokens = dbTotal.CacheReadTokens
		base.CacheCreationTokens = dbTotal.CacheCreationTokens
		return base
	}
	// Part of dbTotalIn is uncredited (for example a cut step written before a crash).
	// Attribute already-credited input across cacheRead, cacheCreation, then uncached input
	// up to priorTotalIn so dbTotal - base preserves the exact uncredited remainder.
	rem := priorTotalIn
	take := min(dbTotal.CacheReadTokens, rem)
	base.CacheReadTokens = take
	rem -= take
	take = min(dbTotal.CacheCreationTokens, rem)
	base.CacheCreationTokens = take
	rem -= take
	base.InputTokens = min(dbTotal.InputTokens, rem)
	return base
}

func (s *openCodeSession) seedDBUsageBaseline(sessionID string) {
	s.mu.Lock()
	scratchDir := s.cfg.ScratchDir
	toolHomes := s.cfg.ToolHomes
	dataHome := s.cfg.DataHome
	prior := s.cfg.PriorCredited
	s.mu.Unlock()

	dbTotal, stamp, ok := readOpenCodeDBUsage(scratchDir, toolHomes, dataHome, sessionID, nil, modelUsage{})
	if !ok {
		return
	}
	s.mu.Lock()
	s.dbUsagePrev = minModelUsageByTotalInput(dbTotal, prior)
	s.dbLastTotal = dbTotal
	s.dbLastStamp = stamp
	s.hasDBStamp = true
	s.mu.Unlock()
}

func (s *openCodeSession) enrichStdoutUsage(line []byte) []byte {
	if !bytes.Contains(line, []byte(`"stopReason"`)) {
		return line
	}
	s.mu.Lock()
	promptID := s.promptID
	sessionID := s.sessionID
	scratchDir := s.cfg.ScratchDir
	dataHome := s.cfg.DataHome
	toolHomes := s.cfg.ToolHomes
	var prevStampPtr *openCodeDBStamp
	if s.hasDBStamp {
		st := s.dbLastStamp
		prevStampPtr = &st
	}
	prevTotal := s.dbLastTotal
	s.mu.Unlock()
	if promptID == "" || sessionID == "" || dataHome == "" || scratchDir == "" {
		return line
	}

	var env map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimSpace(line), &env) != nil {
		return line
	}
	idRaw, hasID := env["id"]
	resRaw, hasRes := env["result"]
	if !hasID || !hasRes || string(bytes.TrimSpace(idRaw)) != promptID {
		return line
	}
	var resMap map[string]json.RawMessage
	if json.Unmarshal(resRaw, &resMap) != nil {
		return line
	}
	if _, hasStop := resMap["stopReason"]; !hasStop {
		return line
	}

	var acpStep modelUsage
	if rawUsage, ok := resMap["usage"]; ok {
		var u acpUsage
		if json.Unmarshal(rawUsage, &u) == nil {
			acpStep = u.tokens()
		}
	}

	dbTotal, stamp, ok := readOpenCodeDBUsage(scratchDir, toolHomes, dataHome, sessionID, prevStampPtr, prevTotal)
	if !ok {
		if !acpStep.empty() {
			s.mu.Lock()
			s.dbUsagePrev.InputTokens += acpStep.InputTokens
			s.dbUsagePrev.OutputTokens += acpStep.OutputTokens
			s.dbUsagePrev.CacheReadTokens += acpStep.CacheReadTokens
			s.dbUsagePrev.CacheCreationTokens += acpStep.CacheCreationTokens
			s.mu.Unlock()
		}
		return line
	}

	s.mu.Lock()
	prev := s.dbUsagePrev
	delta := modelUsage{
		InputTokens:         max(0, dbTotal.InputTokens-prev.InputTokens),
		OutputTokens:        max(0, dbTotal.OutputTokens-prev.OutputTokens),
		CacheReadTokens:     max(0, dbTotal.CacheReadTokens-prev.CacheReadTokens),
		CacheCreationTokens: max(0, dbTotal.CacheCreationTokens-prev.CacheCreationTokens),
	}
	combined := modelUsage{
		InputTokens:         max(delta.InputTokens, acpStep.InputTokens),
		OutputTokens:        max(delta.OutputTokens, acpStep.OutputTokens),
		CacheReadTokens:     max(delta.CacheReadTokens, acpStep.CacheReadTokens),
		CacheCreationTokens: max(delta.CacheCreationTokens, acpStep.CacheCreationTokens),
	}
	s.dbUsagePrev = modelUsage{
		InputTokens:         max(prev.InputTokens+combined.InputTokens, dbTotal.InputTokens),
		OutputTokens:        max(prev.OutputTokens+combined.OutputTokens, dbTotal.OutputTokens),
		CacheReadTokens:     max(prev.CacheReadTokens+combined.CacheReadTokens, dbTotal.CacheReadTokens),
		CacheCreationTokens: max(prev.CacheCreationTokens+combined.CacheCreationTokens, dbTotal.CacheCreationTokens),
	}
	s.dbLastTotal = dbTotal
	s.dbLastStamp = stamp
	s.hasDBStamp = true
	s.mu.Unlock()

	if combined.empty() {
		return line
	}

	totalIn := combined.InputTokens + combined.CacheReadTokens + combined.CacheCreationTokens
	usageObj := map[string]int64{
		"inputTokens":       totalIn,
		"outputTokens":      combined.OutputTokens,
		"cachedReadTokens":  combined.CacheReadTokens,
		"cachedWriteTokens": combined.CacheCreationTokens,
		"totalTokens":       totalIn + combined.OutputTokens,
	}
	usageBytes, err := json.Marshal(usageObj)
	if err != nil {
		return line
	}
	resMap["usage"] = usageBytes
	newRes, err := json.Marshal(resMap)
	if err != nil {
		return line
	}
	env["result"] = newRes
	out, err := json.Marshal(env)
	if err != nil {
		return line
	}
	return out
}
