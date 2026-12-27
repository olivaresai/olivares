// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

const gitpublishTargetsPath = "/v1/m/gitpublish/targets"

// shipReasons are the sentences for the reasons a ship names; any other refusal
// keeps the engine's own words.
var shipReasons = map[string]string{
	"no_branch":               "The session's folder is on no branch (a detached HEAD). Switch it to a branch, then ship again.",
	"no_commit":               "The session's branch has no commit yet. Let the session commit, or change a file, then ship again.",
	"nothing_to_ship":         "The session's commit adds nothing to the branch it would be merged into. There is nothing to ship.",
	"commit_refused":          "The session's folder refused the commit.",
	"binding_not_approved":    "The publication target's credential or repository is no longer approved. Ask an administrator to approve it again in the console under Git publication.",
	"base_not_allowed":        "That base branch is not one of the publication target's merge bases. Pick one with --base.",
	"ref_not_allowed":         "The session's branch cannot be published to that target: it is outside the target's push prefix, or it is a merge base, the default branch or a protected branch.",
	"session_source_refused":  "That session is not in the publication target's workspace.",
	"approval_denied":         "A person did not approve this push, or its approval ended. Ship again to ask for a new review.",
	"approval_unavailable":    "The approval service could not answer. Ship again in a moment.",
	"workflow_change_refused": "The change edits CI configuration, which a push never publishes.",
}

func newSessionShipCmd() *cobra.Command {
	var (
		cfg                                agentClientConfig
		target, message, title, body, base string
		draft                              bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "ship <session>",
		Short:       "Commit a session's work, push it and open a pull request",
		Long: "ship does in one action what you would do by hand when a session has finished its work: it\n" +
			"commits this session's changes as you (the folder's ignore rules apply), pushes that commit to\n" +
			"a branch of the session's publication target, and opens a pull request into the target's merge\n" +
			"base. All of it runs on the engine, with the target's own credential; nothing leaves your\n" +
			"machine and no token is needed here.\n\n" +
			"Only what this session's turns changed is committed. A change in the folder that this session\n" +
			"did not make (another session in the same folder, yours or another person's, a Files write,\n" +
			"or an edit made outside Olivares) stays in the folder, uncommitted, and ship lists it with\n" +
			"why. When another person has a terminal or SFTP connection open in the folder during a turn,\n" +
			"or when the engine cannot tell whether a change is this session's, it is left out and listed\n" +
			"too. An edit made outside Olivares (for example in an external editor or your own terminal)\n" +
			"while a turn runs, or in the brief moment before the turn-end snapshot finishes reading,\n" +
			"counts as that turn's change.\n\n" +
			"The session's workspace needs one publication target (set up in the console under Git\n" +
			"publication); --target names it when there are several. Shipping again after more work pushes\n" +
			"the new commits to the same branch, and the open pull request follows it.\n\n" +
			"When your organization's approval policy asks for a review of a push, ship stops before the\n" +
			"push, prints the approval and exits with code 11. Another person approves it in the console\n" +
			"under Approvals; run the same command again to push. A commit that contains what looks like\n" +
			"a credential waits in the same way, and so does an earlier commit that the remote does not\n" +
			"have yet, because the push sends it too. To ship without an approval, take the credential\n" +
			"out of the commit that ship names (amend it, or rebase when it is an earlier one) and run\n" +
			"the command again.\n\n" +
			"ship refuses, and says why, when the session's folder is on no branch or has no commit, when\n" +
			"the commit adds nothing, or when the target's credential is not approved. Without --title and\n" +
			"--message, the session's name is both. Cleaning up after the merge is session rm, which\n" +
			"removes the worktree once its branch is merged.",
		Example: "  olivares session ship feature --title \"Add the export button\"\n" +
			"  olivares session ship feature --message \"Fix the flaky test\" --draft\n" +
			"  olivares session ship feature --target 0199b0a1-0000-7000-8000-000000000001",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeFirstSession,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			name := sessionLabel(run)
			if title == "" {
				title = firstLine(message)
			}
			if title == "" {
				title = "Work from " + name
			}
			if message == "" {
				message = title
			}
			targetID, err := shipTarget(cmd, &cfg, run, name, target)
			if err != nil {
				return err
			}
			opID, err := shipOperationID()
			if err != nil {
				return err
			}
			// In text mode, read the ship preview first so the operator sees what will be
			// pushed (this ship's commit plus any commits already on the branch not made by
			// this session) before pushing.
			if format, ferr := selectedOutput(cmd); ferr == nil && format == "text" {
				if preview, ok := fetchShipPreview(cmd, &cfg, str(run, "run_ref"), base); ok {
					preview.printBeforePush(cmd.OutOrStdout())
				}
			}
			request := map[string]any{"operation_id": opID, "session_run": str(run, "run_ref"), "message": message, "title": title, "body": body, "draft": draft}
			if base != "" {
				request["base"] = base
			}
			_, raw, err := cfg.do(cmd.Context(), "POST", gitpublishTargetsPath+"/"+url.PathEscape(targetID)+"/ships", request, http.StatusOK, http.StatusAccepted)
			if err != nil {
				return shipRefusal(err)
			}
			var result shipResult
			if err := json.Unmarshal(raw, &result); err != nil {
				return fmt.Errorf("the engine's answer to the ship is unreadable: %w", err)
			}
			if err := renderOut(cmd, func(w io.Writer) error { return result.print(w, name) }, json.RawMessage(raw)); err != nil {
				return err
			}
			switch result.State {
			case "shipped":
				return nil
			case "awaiting_approval":
				return exitcode.New(exitcode.ApprovalRequired, errors.New("waiting for another person to approve the push"))
			}
			return exitcode.New(exitcode.Conflict, errors.New("the ship did not finish"))
		},
	}
	cmd.Flags().StringVar(&target, "target", "", "the publication target id (needed when the session's workspace has several)")
	cmd.Flags().StringVar(&message, "message", "", "the commit message (default: the title)")
	cmd.Flags().StringVar(&title, "title", "", "the pull request title (default: the first line of the message, else \"Work from <session>\")")
	cmd.Flags().StringVar(&body, "body", "", "the pull request description")
	cmd.Flags().StringVar(&base, "base", "", "the branch to merge into (default: the target's first merge base)")
	cmd.Flags().BoolVar(&draft, "draft", false, "open the pull request as a draft")
	cfg.addFlags(cmd)
	return cmd
}

// shipLeftOutItem is one change a ship leaves out of its commit.
type shipLeftOutItem struct {
	Path        string `json:"path"`
	Reason      string `json:"reason"`
	SessionName string `json:"session_name"`
}

// shipResult is the part of the engine's answer the CLI prints.
type shipResult struct {
	State            string            `json:"state"`
	Branch           string            `json:"branch"`
	Commit           string            `json:"commit"`
	Committed        bool              `json:"committed"`
	CommittedPaths   []string          `json:"committed_paths"`
	LeftOut          []shipLeftOutItem `json:"left_out"`
	LeftOutTruncated bool              `json:"left_out_truncated"`
	ApprovalID       string            `json:"approval_id"`
	SecretPath       string            `json:"secret_path"`
	SecretCommit     string            `json:"secret_commit"`
	PullRequestURL   string            `json:"pull_request_url"`
	PullRequestError string            `json:"pull_request_error"`
	Push             *struct {
		State string `json:"state"`
	} `json:"push"`
	PullRequest *struct {
		Observed struct {
			Number int `json:"number"`
		} `json:"observed"`
	} `json:"pull_request"`
}

// shipPreviewData is the ship field of GET /v1/m/sessions/runs/{ref}/git?ship=1.
type shipPreviewData struct {
	Commit    []string          `json:"commit"`
	LeftOut   []shipLeftOutItem `json:"left_out"`
	Truncated bool              `json:"truncated"`
	Push      *struct {
		Ahead        int  `json:"ahead"`
		OtherCommits int  `json:"other_commits"`
		Truncated    bool `json:"truncated"`
		Commits      []struct {
			SHA           string `json:"sha"`
			Subject       string `json:"subject"`
			ByThisSession bool   `json:"by_this_session"`
			Yours         bool   `json:"yours"`
			Author        string `json:"author"`
		} `json:"commits"`
	} `json:"push"`
}

func fetchShipPreview(cmd *cobra.Command, cfg *agentClientConfig, runRef, base string) (shipPreviewData, bool) {
	if runRef == "" {
		return shipPreviewData{}, false
	}
	q := url.Values{"ship": {"1"}}
	if base != "" {
		q.Set("base", base)
	}
	_, raw, err := cfg.do(cmd.Context(), "GET", "/v1/m/sessions/runs/"+url.PathEscape(runRef)+"/git?"+q.Encode(), nil)
	if err != nil {
		return shipPreviewData{}, false
	}
	var env struct {
		Ship *shipPreviewData `json:"ship"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Ship == nil {
		return shipPreviewData{}, false
	}
	return *env.Ship, true
}

func (p shipPreviewData) printBeforePush(w io.Writer) {
	if p.Push == nil && len(p.Commit) == 0 {
		return
	}
	ahead, other := 0, 0
	if p.Push != nil {
		ahead, other = p.Push.Ahead, p.Push.OtherCommits
	}
	switch {
	case len(p.Commit) > 0 && other > 0:
		fmt.Fprintf(w, "Will push: this ship's commit (%d change(s)) plus %d commit(s) already on the branch (%d not made by this session).\n", len(p.Commit), ahead, other)
	case len(p.Commit) > 0 && ahead > 0:
		fmt.Fprintf(w, "Will push: this ship's commit (%d change(s)) plus %d earlier commit(s) from this session.\n", len(p.Commit), ahead)
	case len(p.Commit) > 0:
		fmt.Fprintf(w, "Will push: this ship's commit (%d change(s)).\n", len(p.Commit))
	case ahead > 0:
		fmt.Fprintf(w, "Nothing of this session to commit; branch is ahead by %d commit(s) (%d not made by this session) that will be pushed.\n", ahead, other)
	}
	if p.Push != nil && len(p.Push.Commits) > 0 {
		for _, c := range p.Push.Commits {
			short := termSafe(c.SHA)
			if len(short) > 12 {
				short = short[:12]
			}
			line := fmt.Sprintf("  %s %s", short, termSafe(c.Subject))
			if c.ByThisSession {
				line += " (this session)"
			} else if c.Yours && c.Author != "" {
				line += " (yours: " + termSafe(c.Author) + ")"
			}
			fmt.Fprintln(w, line)
		}
		if p.Push.Truncated {
			fmt.Fprintln(w, "  More commits are already on the branch than this list shows.")
		}
	}
}

// leftOutWords say why a ship left a change of the folder out.
var leftOutWords = map[string]string{
	"outside_session": "changed outside this session",
	"other_session":   "changed outside this session, while another session of this folder was working",
	"other_person":    "another person was working in this folder at that time",
	"unknown":         "changed outside this session, or the engine cannot tell",
}

func formatLeftOutList(w io.Writer, leftOut []shipLeftOutItem, truncated bool) {
	if len(leftOut) > 0 {
		fmt.Fprintf(w, "Left out, uncommitted in the folder (%d):\n", len(leftOut))
		for _, l := range leftOut {
			why := leftOutWords[l.Reason]
			if why == "" {
				why = termSafe(l.Reason)
			}
			if l.SessionName != "" {
				why += " (your session " + termSafe(l.SessionName) + ")"
			}
			fmt.Fprintf(w, "  %s: %s\n", termSafe(l.Path), why)
		}
	}
	if truncated {
		fmt.Fprintln(w, "  The folder holds more changes than these 200; they stay uncommitted too.")
	}
}

// printChanges lists what the ship committed and, apart, what it left in the folder.
func (r shipResult) printChanges(w io.Writer) {
	if len(r.CommittedPaths) > 0 {
		fmt.Fprintf(w, "Committed this session's changes (%d):\n", len(r.CommittedPaths))
		for _, p := range r.CommittedPaths {
			fmt.Fprintf(w, "  %s\n", termSafe(p))
		}
	} else if len(r.LeftOut) > 0 || r.LeftOutTruncated {
		fmt.Fprintln(w, "Nothing this session changed was left to commit.")
	}
	formatLeftOutList(w, r.LeftOut, r.LeftOutTruncated)
}

// committedWord opens the line of a held ship: what the ship did to the folder.
func committedWord(committed bool) string {
	if committed {
		return "Committed"
	}
	return "Nothing new to commit:"
}

func (r shipResult) print(w io.Writer, name string) error {
	defer r.printChanges(w)
	commit := termSafe(r.Commit)
	if len(commit) > 12 {
		commit = commit[:12]
	}
	branch := termSafe(r.Branch)
	switch r.State {
	case "shipped":
		fmt.Fprintf(w, "Shipped %s: %s at %s is pushed.\n", name, branch, commit)
		switch {
		case r.PullRequestURL != "":
			fmt.Fprintf(w, "Pull request: %s\n", termSafe(r.PullRequestURL))
		case r.PullRequest != nil && r.PullRequest.Observed.Number > 0:
			fmt.Fprintf(w, "Pull request #%d opened.\n", r.PullRequest.Observed.Number)
		}
	case "awaiting_approval":
		fmt.Fprintf(w, "%s %s at %s. Another person has to approve the push before it goes out (approval %s).\n", committedWord(r.Committed), branch, commit, termSafe(r.ApprovalID))
		if secret := termSafe(r.SecretCommit); secret != "" {
			secret = secret[:min(len(secret), 12)]
			fmt.Fprintf(w, "Commit %s contains what looks like a credential in %s. To ship without an approval, rewrite that commit without it in the session's folder (git rebase -i %s~1, or git rebase -i --root when it is the first commit) and ship again; removing it in a later commit leaves it in the history. If the remote has that commit already, leave it as it is: bring the branch up to date with the remote and ship again.\n", secret, termSafe(r.SecretPath), secret)
		} else if r.SecretPath != "" {
			fmt.Fprintf(w, "The commit contains what looks like a credential in %s. To ship without an approval, remove it from the file, amend the commit in the session's folder (git commit --amend) and ship again.\n", termSafe(r.SecretPath))
		}
		fmt.Fprintf(w, "They decide in the console under Approvals; then run: olivares session ship %s\n", shellWord(name))
	default:
		if r.Push != nil && r.Push.State != "applied" && r.Push.State != "adopted" {
			fmt.Fprintf(w, "The push of %s did not apply (%s). Check the intent in the console under Git publication, then ship again.\n", branch, termSafe(r.Push.State))
			return nil
		}
		fmt.Fprintf(w, "Pushed %s at %s, but the pull request was not opened", branch, commit)
		if r.PullRequestError != "" {
			fmt.Fprintf(w, " (%s)", termSafe(r.PullRequestError))
		}
		fmt.Fprintf(w, ". Ship again to retry it.\n")
	}
	return nil
}

// shipTarget is the publication target the session ships to: the one named, or
// the only one in the session's workspace.
func shipTarget(cmd *cobra.Command, cfg *agentClientConfig, run map[string]any, name, named string) (string, error) {
	if named != "" {
		return named, nil
	}
	_, raw, err := cfg.do(cmd.Context(), "GET", gitpublishTargetsPath, nil)
	if err != nil {
		return "", err
	}
	var list struct {
		Items []struct {
			ID          string `json:"id"`
			WorkspaceID string `json:"workspace_id"`
			PushPrefix  string `json:"push_prefix"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", fmt.Errorf("the engine's list of publication targets is unreadable: %w", err)
	}
	workspace := str(run, "authz_workspace_id")
	var ids, labels []string
	for _, t := range list.Items {
		if workspace != "" && t.WorkspaceID == workspace {
			ids = append(ids, t.ID)
			labels = append(labels, t.ID+" ("+termSafe(t.PushPrefix)+")")
		}
	}
	switch len(ids) {
	case 0:
		return "", sentence(exitcode.NotFound, "Session %s has no publication target: its workspace has none. Set one up in the console under Git publication, then ship again.", name)
	case 1:
		return ids[0], nil
	}
	return "", sentence(exitcode.Usage, "Session %s can ship to several publication targets: %s. Choose one with --target <id>.", name, strings.Join(labels, ", "))
}

// shipRefusal says why the engine refused a ship, in the CLI's own words when it knows them.
// commitRefusedReasons say the one cause a commit_refused names (its reason); for the
// causes marked true the engine's own words follow, since they are Git's or name a path.
var commitRefusedReasons = map[string]struct {
	text  string
	words bool
}{
	"read_only":         {"The session's folder is read-only, or your access to it is restricted, so the commit cannot be written there.", false},
	"still_working":     {"Work dispatched to this session still holds its folder. Wait for it to finish or stop it, then ship again.", false},
	"no_identity":       {"Your profile has no name and email, which a commit needs. Add them to your profile, then ship again.", false},
	"message":           {"The commit message was refused: it is empty, longer than 8192 bytes, or carries a Signed-off-by, which is kept for the person who submits.", false},
	"nested_repository": {"The session's folder holds a Git repository of its own, which is not published.", true},
	"git":               {"Git refused the commit.", true},
	"session":           {"The session's Git cannot be used now.", true},
}

func shipRefusal(err error) error {
	var refusal *apiRefusal
	if errors.As(err, &refusal) {
		if cause, ok := commitRefusedReasons[refusal.reason]; ok && refusal.code == "commit_refused" {
			if cause.words && refusal.message != "" && refusal.message != refusal.code {
				return sentence(exitcode.From(err), "%s %s", cause.text, refusal.message)
			}
			return sentence(exitcode.From(err), "%s", cause.text)
		}
		if refusal.code == "nothing_to_ship" && refusal.reason == "nothing_of_this_session" {
			var extra struct {
				LeftOut          []shipLeftOutItem `json:"left_out"`
				LeftOutTruncated bool              `json:"left_out_truncated"`
			}
			var b strings.Builder
			b.WriteString("Nothing this session changed is left to commit, and its branch holds nothing new to ship. The folder's other changes were not made by this session and stay uncommitted: commit them from the session that made them, or in the Git pane.")
			if len(refusal.raw) > 0 && json.Unmarshal(refusal.raw, &extra) == nil && (len(extra.LeftOut) > 0 || extra.LeftOutTruncated) {
				b.WriteByte('\n')
				formatLeftOutList(&b, extra.LeftOut, extra.LeftOutTruncated)
			}
			return sentence(exitcode.From(err), "%s", strings.TrimRight(b.String(), "\n"))
		}
		if text, ok := shipReasons[refusal.code]; ok {
			return sentence(exitcode.From(err), "%s", text)
		}
	}
	return err
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

func shipOperationID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "cli-ship-" + hex.EncodeToString(b[:]), nil
}
