// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import "strings"

// giteaTargetKind serves the gitea and forgejo kinds: Forgejo keeps Gitea's API
// for every call the adapter makes. A row names its server in api_base (there is
// no public default) and its owner, a user or an organization, in owner.
type giteaTargetKind struct{}
type giteaTargetBinding struct{ apiTargetBinding }

func (giteaTargetKind) bind(cfg map[string]string) (TargetRow, error) {
	b := giteaTargetBinding{apiTargetBinding: apiTarget(cfg, "")}
	b.webBase = b.base
	return targetRow(cfg, cfg["owner"], b), nil
}
func (giteaTargetKind) capabilities() TargetCapabilities {
	return TargetCapabilities{Effects: []Effect{EffectPush, EffectPullRequest, EffectMerge, EffectIssueComment, EffectObserve}, MergeMethods: []string{"merge", "squash", "rebase"}, CIPaths: []string{".gitea/workflows", ".forgejo/workflows"}}
}

// diffSource: no observer reads a Gitea or Forgejo server's diffs yet.
func (giteaTargetKind) diffSource() DiffSource { return nil }
func (b giteaTargetBinding) open(repo TargetRepository, credential Secret, deps HostDependencies) (Host, error) {
	host, _, _ := strings.Cut(repo.ID, "/")
	return NewGitea(GiteaConfig{APIBase: b.base, AllowedHosts: []string{host}, Owner: repo.Owner, Repo: repo.Name, Token: credential}, deps.HTTP)
}

// GiteaFamily reports whether kind is served by the Gitea adapter.
func GiteaFamily(kind string) bool { return kind == "gitea" || kind == "forgejo" }
