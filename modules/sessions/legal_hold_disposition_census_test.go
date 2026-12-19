// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/internal/censustest"
)

// dispositionClass classifies every destructive call site in modules/sessions so no new
// file removal, home retirement, overwrite or tool-file mask can land without a legal-hold
// decision under store.DispositionBarrier.
type dispositionClass string

const (
	// dispBarrier: the function itself enters underLegalHolds (verified by AST inspection).
	dispBarrier dispositionClass = "barrier"
	// dispUnderCallerBarrier: a helper whose production callers execute inside underLegalHolds.
	dispUnderCallerBarrier dispositionClass = "under-caller-barrier"
	// dispExempt: non-holdable transient, scratch, lock, cache, rollback or move-only path
	// whose bytes cannot be covered by a legal hold (each row states its reason).
	dispExempt dispositionClass = "exempt"
)

type dispositionSite struct {
	class  dispositionClass
	reason string
}

// sessionsDestructiveCallSites classifies every call in modules/sessions to:
// Remove, RemoveAll, maskToolFiles, maskToolFilesOnce, retirePersonHomesInDomain,
// emptyAccountHome, removeAccountHome, removePersonHomes, removeCheckpoints,
// removeRunAttachments, removeOwnRunWorkspaceDir, restoreCheckpoint, makeRoom.
// TestSessionsLegalHoldDispositionCensus fails when any new call site appears without a
// classification, when a barrier-classified function stops calling underLegalHolds, or when
// a stale entry no longer exists.
var sessionsDestructiveCallSites = map[string]dispositionSite{
	// Barrier-guarded destructive operations (each enters underLegalHolds directly).
	"GiveUpRunMask Remove":                       {dispBarrier, "removes pending tool-file manifest under underLegalHolds(tool-files-giveup)"},
	"GiveUpRunMask RemoveAll":                    {dispBarrier, "removes pending mask directory under underLegalHolds(tool-files-giveup)"},
	"SignOutProviderAccount emptyAccountHome":    {dispBarrier, "empties managed provider account home under underLegalHolds(provider-signout)"},
	"cleanupRunWith removeCheckpoints":           {dispBarrier, "removes session checkpoints under underLegalHolds(session-cleanup)"},
	"cleanupRunWith removeOwnRunWorkspaceDir":    {dispBarrier, "removes session-owned workspace dir under underLegalHolds(session-cleanup)"},
	"deleteFile Remove":                          {dispBarrier, "deletes registered folder file under underLegalHolds(folder-delete)"},
	"deleteFile RemoveAll":                       {dispBarrier, "deletes registered folder subtree under underLegalHolds(folder-delete)"},
	"deleteRunLeaving removeCheckpoints":         {dispBarrier, "removes deleted run checkpoints under underLegalHolds(session-rm)"},
	"deleteRunLeaving removeRunAttachments":      {dispBarrier, "removes deleted run attachments under underLegalHolds(session-rm)"},
	"endRemovedPerson removeAccountHome":         {dispBarrier, "removes retired person's managed account home under underLegalHolds(retire-homes)"},
	"endRemovedPerson removePersonHomes":         {dispBarrier, "removes retired person's homes under underLegalHolds(retire-homes)"},
	"forget Remove":                              {dispBarrier, "removes terminal history file under underLegalHolds(terminal-history)"},
	"handleCloseTerminal Remove":                 {dispBarrier, "removes restored terminal history file under underLegalHolds(terminal-history)"},
	"makeAttachmentRoom makeRoom":                {dispBarrier, "evicts oldest session attachments under underLegalHolds(attachment-evict)"},
	"maskLaunchToolFiles Remove":                 {dispBarrier, "removes completed tool-file manifest after barrier-guarded mask"},
	"maskLaunchToolFiles maskToolFiles":          {dispBarrier, "masks tool files in place under underLegalHolds(tool-files-mask)"},
	"maskLeftToolFilesWithBarrier maskToolFiles": {dispBarrier, "masks left tool files under underLegalHolds(tool-files-mask-left) or caller barrier"},
	"maskSharedSignInHomes maskToolFilesOnce":    {dispBarrier, "masks shared provider home tool files under underLegalHolds(tool-files-mask-forwarded)"},
	"removeTerminalHistoryFile Remove":           {dispBarrier, "removes expired/unreadable terminal history under underLegalHolds(terminal-history)"},
	"rewind restoreCheckpoint":                   {dispBarrier, "rewinds folder files to target checkpoint under underLegalHolds(checkpoint-rewind)"},

	// Helpers invoked exclusively under a caller's underLegalHolds barrier (or non-destructive fork).
	"emptyAccountHome RemoveAll":                  {dispUnderCallerBarrier, "only called from SignOutProviderAccount inside underLegalHolds(provider-signout)"},
	"makeRoom Remove":                             {dispUnderCallerBarrier, "only called from makeAttachmentRoom inside underLegalHolds(attachment-evict)"},
	"removeAccountHome RemoveAll":                 {dispUnderCallerBarrier, "only called from endRemovedPerson inside underLegalHolds(retire-homes)"},
	"removeCheckpointPath Remove":                 {dispUnderCallerBarrier, "only called from restoreCheckpoint under rewind barrier or fresh fork worktree"},
	"removeCheckpoints RemoveAll":                 {dispUnderCallerBarrier, "only called from cleanupRunWith and deleteRunLeaving inside underLegalHolds"},
	"removePersonDirsDirect RemoveAll":            {dispUnderCallerBarrier, "SELinux helper invoked only via retirePersonHomesInDomain under retire-homes or session-rm barrier"},
	"removePersonHomes retirePersonHomesInDomain": {dispUnderCallerBarrier, "only called from endRemovedPerson inside underLegalHolds(retire-homes)"},
	"removeRunAttachments RemoveAll":              {dispUnderCallerBarrier, "only called from deleteRunLeaving inside underLegalHolds(session-rm)"},
	"removeRunWorkspaceDir Remove":                {dispUnderCallerBarrier, "only removes run workspace dir from cleanupRunWith inside underLegalHolds(session-cleanup)"},
	"removeRunWorkspaceDir RemoveAll":             {dispUnderCallerBarrier, "only removes run workspace dir from cleanupRunWith inside underLegalHolds(session-cleanup)"},
	"restoreCheckpoint RemoveAll":                 {dispUnderCallerBarrier, "cleans ephemeral restore-* staging dir inside restoreCheckpoint"},
	"retireSessionHome retirePersonHomesInDomain": {dispUnderCallerBarrier, "only called from deleteRunLeaving inside underLegalHolds(session-rm)"},

	// Documented exemptions: transient engine runtime files, scratch copies, atomic temp files,
	// empty-dir pruning, and error rollbacks of files just created in the same operation.
	"ConfigureClaudeHookPEP Remove":                 {dispExempt, "engine-owned per-launch hook settings file; holds no user material"},
	"ConfigureSessionMCP Remove":                    {dispExempt, "engine-owned per-launch MCP settings file; holds no user material"},
	"InstallFromMirror RemoveAll":                   {dispExempt, "cleans ephemeral tool-mirror staging dir on error and replaces engine-managed AI tool binary install dir; holds no user material"},
	"Launch Remove":                                 {dispExempt, "container launch runtime scratch/secret temp file cleanup"},
	"UnprovenToolFiles Remove":                      {dispExempt, "engine-owned unproven-mask index bookkeeping file (no user content)"},
	"applyProfileRegistries Remove":                 {dispExempt, "engine-owned per-launch package registry token file cleanup"},
	"clearUnprovenEntries Remove":                   {dispExempt, "engine-owned unproven-mask index bookkeeping file (no user content)"},
	"convertDocumentMention Remove":                 {dispExempt, "ephemeral conversion scratch file in temp dir"},
	"copyDatabase RemoveAll":                        {dispExempt, "ephemeral backup masker scratch copy dir"},
	"createRunInternal RemoveAll":                   {dispExempt, "rollback of newly created session dir when run creation fails before start"},
	"createWorkspace Remove":                        {dispExempt, "rollback of probe/temp file during workspace registration"},
	"deliverSessionSkills RemoveAll":                {dispExempt, "engine-owned delivered skill copy inside ephemeral launch run dir"},
	"discardEmptyRunWorkspaceDir Remove":            {dispExempt, "removes newly created empty run dir on launch failure before any user write"},
	"endRunAccount Remove":                          {dispExempt, "removes completed tool-files.json metadata manifest after masking succeeded"},
	"enter RemoveAll":                               {dispExempt, "cleans snapshot work-tree scratch mirror inside engine checkpoint cache"},
	"finishPendingRuns RemoveAll":                   {dispExempt, "removes empty run launch dir only after maskLeftToolFiles returns true (complete and not held)"},
	"gitListedFiles RemoveAll":                      {dispExempt, "cleans ephemeral temp dir for workspace search git listing"},
	"handleCreateNetworkFolder Remove":              {dispExempt, "NetfolderHost.Remove rolls back host systemd mount units installed in the same failed create request; deletes no user data"},
	"handleDeleteNetworkFolder Remove":              {dispExempt, "NetfolderHost.Remove unmounts host systemd unit and wipes SMB credentials without deleting remote share data; workspace deregistration goes through deleteWorkspace under legal-hold barrier"},
	"handleRunAttachmentUpload Remove":              {dispExempt, "rollback of just-uploaded attachment when derivative markdown write fails"},
	"installGitGuard RemoveAll":                     {dispExempt, "cleans engine-owned gitguard staging dir"},
	"loadOrCreateHostKey Remove":                    {dispExempt, "rollback of newly created SFTP host key temp file on write error"},
	"maskSQLiteCopy RemoveAll":                      {dispExempt, "cleans ephemeral private SQLite copy created inside maskSQLiteDatabase"},
	"placeCheckpointFile Remove":                    {dispExempt, "removes temp staged file on error during atomic checkpoint file placement"},
	"placeForkCheckpoint restoreCheckpoint":         {dispExempt, "populates a brand-new fork worktree; never modifies the source session or registered folder"},
	"prepareContainerFoldersWithLauncher Remove":    {dispExempt, "cleans ephemeral container folder helper socket/key on launch teardown or failure"},
	"prepareContainerFoldersWithLauncher RemoveAll": {dispExempt, "cleans ephemeral container folder helper runtime dir on launch teardown or failure"},
	"prepareQwenSearch Remove":                      {dispExempt, "cleans ephemeral Qwen search helper temp file"},
	"pruneEmptyParents Remove":                      {dispExempt, "os.Remove on empty parent dirs only after non-destructive moveRetiredHome rename"},
	"pruneExpiredLocked Remove":                     {dispExempt, "in-memory container/list.Remove on activityAuditCache; no filesystem mutation"},
	"pruneTerminalHistoryDisk Remove":               {dispExempt, "host-wide terminal scrollback byte-budget cap in writeTerminalHistory; evicts oldest scrollback cache files and empty tenant dirs"},
	"readOpenCodeDBUsage RemoveAll":                 {dispExempt, "cleans ephemeral private copy of OpenCode SQLite DB used for read-only usage accounting"},
	"record Remove":                                 {dispExempt, "in-memory container/list.Remove on activityAuditCache; no filesystem mutation"},
	"removeCreated Remove":                          {dispExempt, "rollback of newly created Claude state file on launch setup failure"},
	"removeGitReadFile Remove":                      {dispExempt, "engine-owned per-launch git read token file zero-scrub and cleanup"},
	"removeHandoffAttachment Remove":                {dispExempt, "rollback of handoff attachment written by the same failed launch"},
	"removeStaleWriteBacks Remove":                  {dispExempt, "cleans orphaned *.writeback temp files left by crashed SQLite mask write-backs"},
	"replaceToolFile Remove":                        {dispExempt, "cleans temp file on error inside maskToolFiles (caller runs under barrier)"},
	"restoreTerminals Remove":                       {dispExempt, "removes interrupted *.tmp partial flush file only (real histories use removeTerminalHistoryFile under barrier)"},
	"retirePersonsHomes Remove":                     {dispExempt, "os.Remove on empty .persons dir only after moveRetiredHome moved every home intact"},
	"stableStoreCopy Remove":                        {dispExempt, "cleans ephemeral backup masker scratch file"},
	"sweepClaudeStateOrphans Remove":                {dispExempt, "removes orphaned .claude-state-*.tmp staging files left by crashed Claude state writes"},
	"sweepRunRoot RemoveAll":                        {dispExempt, "removes dead engine's run/<ref> launch-token dir only when maskLeftToolFiles returns true (skipped when held)"},
	"sweepStaleGitReadFilesIn Remove":               {dispExempt, "removes stale engine-owned per-launch git read token files and empty run dirs"},
	"withinWindow Remove":                           {dispExempt, "in-memory container/list.Remove on activityAuditCache; no filesystem mutation"},
	"write Remove":                                  {dispExempt, "removes ephemeral file inside checkpoint snapshot scratch tree"},
	"writeAttachment Remove":                        {dispExempt, "rollback of .upload-* temp file on write failure"},
	"writeBackFile Remove":                          {dispExempt, "cleans temp file on error during SQLite mask write-back"},
	"writeBackSQLite Remove":                        {dispExempt, "cleans WAL/SHM temp files during barrier-guarded SQLite mask write-back"},
	"writeCeilingsRecord Remove":                    {dispExempt, "rollback of temp ceilings metadata file on write failure"},
	"writeClaudeStateFile Remove":                   {dispExempt, "rollback of temp Claude launch state file on write failure"},
	"writeFileAtomic Remove":                        {dispExempt, "rollback of atomic temp file on write failure"},
	"writeFileExpected Remove":                      {dispExempt, "ACP rollback of file/dirs newly created in the same failed write (overwrites are guarded by guardOverwrite under barrier)"},
	"writeGitGuard RemoveAll":                       {dispExempt, "cleans engine-owned gitguard staging dir"},
	"writeHandoffAttachment Remove":                 {dispExempt, "rollback of temp handoff attachment file on write failure"},
	"writeRunFile Remove":                           {dispExempt, "rollback of temp per-launch run token file on write failure"},
	"writeShipWindows Remove":                       {dispExempt, "rollback of temp ship-windows metadata file on write failure"},
	"writeTerminalHistory Remove":                   {dispExempt, "rollback of .tmp file on flush failure"},
	"writeTerminalLaunchers Remove":                 {dispExempt, "rollback of temp launcher metadata file on write failure"},
}

// sessionsRequiredBarrierFuncs lists every destructive entry point in modules/sessions that
// must call underLegalHolds directly in its function body, verified statically by AST.
var sessionsRequiredBarrierFuncs = []struct {
	file, fn string
}{
	{"runtime.go", "cleanupRunWith"},
	{"runtime.go", "deleteRunLeaving"},
	{"run_checkpoints.go", "rewind"},
	{"provider_account_owner_removal.go", "endRemovedPerson"},
	{"provider_account_signout.go", "SignOutProviderAccount"},
	{"run_attachment.go", "makeAttachmentRoom"},
	{"terminal_history.go", "forget"},
	{"terminal_history.go", "removeTerminalHistoryFile"},
	{"terminal_api.go", "handleCloseTerminal"},
	{"acp_fs.go", "attachFileScopeHoldGuard"},
	{"sftp_api.go", "handleSFTPConnect"},
	{"sftp.go", "start"},
	{"tool_files_mask.go", "maskLaunchToolFiles"},
	{"tool_files_left.go", "maskLeftToolFilesWithBarrier"},
	{"tool_files_forwarded.go", "maskSharedSignInHomes"},
	{"tool_files_giveup.go", "GiveUpRunMask"},
	{"workspace.go", "writeWorkspaceFile"},
	{"workspace.go", "moveFile"},
	{"workspace.go", "deleteFile"},
	{"workspace.go", "deleteWorkspace"},
}

func TestSessionsLegalHoldDispositionCensus(t *testing.T) {
	actual := censustest.CallSites(t,
		"Remove", "RemoveAll",
		"maskToolFiles", "maskToolFilesOnce",
		"retirePersonHomesInDomain", "emptyAccountHome",
		"removeAccountHome", "removePersonHomes",
		"removeCheckpoints", "removeRunAttachments",
		"removeOwnRunWorkspaceDir", "restoreCheckpoint", "makeRoom",
	)
	classified := make(map[string]bool, len(sessionsDestructiveCallSites))
	for k, site := range sessionsDestructiveCallSites {
		classified[k] = true
		if strings.TrimSpace(site.reason) == "" {
			t.Errorf("%s has no documented disposition reason", k)
		}
	}
	if missing := censustest.Diff(actual, classified); len(missing) != 0 {
		t.Errorf("unclassified destructive call sites in modules/sessions (wire underLegalHolds or classify with reason): %v", missing)
	}
	if stale := censustest.Diff(classified, actual); len(stale) != 0 {
		t.Errorf("stale entries in sessionsDestructiveCallSites (no longer present): %v", stale)
	}

	// Verify by AST that every barrier-classified function and every required entry point
	// actually calls underLegalHolds.
	fset := token.NewFileSet()
	funcsWithBarrier := map[string]bool{}
	fileFuncBarrier := map[string]bool{}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			callsBarrier := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "underLegalHolds" {
					callsBarrier = true
					return false
				}
				return true
			})
			if callsBarrier {
				funcsWithBarrier[fn.Name.Name] = true
				fileFuncBarrier[name+":"+fn.Name.Name] = true
			}
		}
	}
	for k, site := range sessionsDestructiveCallSites {
		if site.class != dispBarrier {
			continue
		}
		fn := strings.Fields(k)[0]
		if !funcsWithBarrier[fn] {
			t.Errorf("%s is classified as barrier, but %s does not call underLegalHolds", k, fn)
		}
	}
	for _, req := range sessionsRequiredBarrierFuncs {
		if !fileFuncBarrier[req.file+":"+req.fn] {
			t.Errorf("%s:%s must call underLegalHolds (store.DispositionBarrier)", req.file, req.fn)
		}
	}
}
