// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// longTempDir sets TMPDIR to a directory whose folder check socket path is over the limit for
// a unix socket (108 bytes with its NUL), as a runner's work directory or a customer's TMPDIR
// can be, and returns it.
func longTempDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.Repeat("a-long-temporary-directory-", 4))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if n := len(filepath.Join(dir, "olivares-folders-0000000000", "check.sock")); n <= unixsock.PathMax {
		t.Fatalf("the socket path would be %d bytes, within the limit: the test would prove nothing", n)
	}
	t.Setenv("TMPDIR", dir)
	return dir
}

// A socket path over the unix-socket limit does not stop a container session: the engine
// binds the folder check's socket, and the check in the container dials it, through the
// directory's /proc/self/fd entry. The check runs, reports, and the tool runs. Before, the
// bind failed with «bind: invalid argument» and no container session started.
func TestTheFolderCheckRunsUnderATempDirLongerThanASocketPath(t *testing.T) {
	longTempDir(t)
	folder := t.TempDir()
	said, exit, verdict := folderCheckOnHost(t, []heldMount{heldAt(t, folder, folder)}, "/bin/sh", "-c", "echo the-tool-ran")
	if verdict != nil || !strings.Contains(said, "the-tool-ran") || exit != 0 {
		t.Fatalf("verdict = %v, said %q, exit %d; want the check to report and the tool to run", verdict, said, exit)
	}
}

// Where no shorter path to the socket exists (no /proc), a socket path over the limit is
// refused before anything starts, and the refusal says why and what to do: never a bare
// «bind: invalid argument».
func TestAFolderCheckSocketPathOverTheLimitWithoutProcIsRefusedByName(t *testing.T) {
	longTempDir(t)
	restore := unixsock.ProcFDRoute
	unixsock.ProcFDRoute = func() bool { return false }
	t.Cleanup(func() { unixsock.ProcFDRoute = restore })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _, _, release, err := prepareContainerFolders(ctx, nil, []string{"/bin/true"})
	if err == nil {
		release()
		t.Fatal("prepareContainerFolders succeeded with a socket path over the limit and no /proc route")
	}
	var tooLong *unixsock.TooLong
	if !errors.As(err, &tooLong) {
		t.Fatalf("err = %v, want the socket path named as over the limit", err)
	}
	answer := containerFolderAnswer(err, "podman")
	text := answer.Error()
	for _, want := range []string{"The session was not started", strconv.Itoa(tooLong.N) + " bytes", "107-byte limit", "TMPDIR"} {
		if !strings.Contains(text, want) {
			t.Errorf("answer = %q, want it to say %q", text, want)
		}
	}
	if strings.Contains(text, "invalid argument") {
		t.Errorf("answer = %q: the kernel's error alone, not the reason", text)
	}
	var re *runErr
	if !errors.As(answer, &re) || re.status != 422 {
		t.Errorf("answer = %#v, want a 422 refusal", answer)
	}
	// Nothing was left behind: the private directory went with the refusal.
	entries, _ := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "olivares-folders-*"))
	if len(entries) != 0 {
		t.Errorf("the refused check left %v behind", entries)
	}
}
