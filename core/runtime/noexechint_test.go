// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// ⛔ THE HINT IS A CLAIM, NOT AN ORNAMENT: it says «the bit is set, suspect the mount».
// If it were emitted when the bit is NOT set, it would send someone whose
// problem is a chmod to look at the filesystem — and in a CI that is hours. Both directions are measured here.
//
// THE MUTATION: remove the mode condition, or the error-type one. Both come to light.
func TestLaPistaDeNoexecSoloSeEmiteConElBitPuestoYUnEACCES(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	conBit := filepath.Join(dir, "con-bit")
	if err := os.WriteFile(conBit, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	sinBit := filepath.Join(dir, "sin-bit")
	if err := os.WriteFile(sinBit, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// ⛔ EXPLICIT EUID, NOT THE AMBIENT ONE. These assertions describe the UNPRIVILEGED case
	// —the binary has its bit, its directories are traversable by their owner, so what is left
	// is the mount—, and with `noexecHint` reading os.Geteuid() they stopped describing it as soon as the
	// suite ran as root. It happened on 2026-08-19 on build-host, whose service runs with
	// HOME=/root: `t.TempDir()` is 0700, and for root the bit that rules is OTHERS', so the
	// hint named —correctly— the directory instead of the mount, and this test called that a failure.
	//
	// The defect was not in the hint: it was in a test that asserted about a specific machine.
	const sinPrivilegios = 1000

	got := noexecHintFor(conBit, syscall.EACCES, sinPrivilegios)
	if !strings.Contains(got, "noexec") || !strings.Contains(got, dir) {
		t.Fatalf("with the bit set and EACCES the hint must name noexec and the directory; got %q", got)
	}

	if got := noexecHintFor(sinBit, syscall.EACCES, sinPrivilegios); got != "" {
		t.Fatalf("without the exec bit the usual message already points the right way; the hint is superfluous: %q", got)
	}

	if got := noexecHintFor(conBit, errors.New("connection refused"), sinPrivilegios); got != "" {
		t.Fatalf("an error that is not a permissions one does not license talking about the mount: %q", got)
	}

	// And a file that does not exist: nothing is invented.
	if got := noexecHintFor(filepath.Join(dir, "no-existe"), syscall.EACCES, sinPrivilegios); got != "" {
		t.Fatalf("without being able to look at the mode no hint is emitted: %q", got)
	}

	// A wrapped os.ErrPermission also counts: it is the same fact by another route.
	if got := noexecHintFor(conBit, os.ErrPermission, sinPrivilegios); !strings.Contains(got, "noexec") {
		t.Fatalf("os.ErrPermission is the same cause and must give the same hint; got %q", got)
	}
}

func TestFakeExecNoexecNamesMountAndOperatorCures(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := filepath.Join(dir, "connector")
	if err := os.WriteFile(bin, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}

	// A bind-mounted noexec fixture needs root. Inject the exact execve result
	// instead, while retaining a real executable path so the diagnostic can prove
	// that it names the selected mount and does not mistake a missing +x bit.
	fakeExec := func(string) error {
		return &os.PathError{Op: "fork/exec", Path: bin, Err: syscall.EACCES}
	}
	got := noexecHintFor(bin, fakeExec(bin), 1000)
	for _, want := range []string{dir, "noexec", "TMPDIR", "--data-dir", "OLIVARES_DATA_DIR"} {
		if !strings.Contains(got, want) {
			t.Fatalf("noexec diagnostic %q does not contain %q", got, want)
		}
	}
}

func TestENOEXECNamesMountAndOperatorCures(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := filepath.Join(dir, "connector")
	if err := os.WriteFile(bin, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}

	got := noexecHintFor(bin, &os.PathError{Op: "fork/exec", Path: bin, Err: syscall.ENOEXEC}, 1000)
	for _, want := range []string{"ENOEXEC", dir, "mount", "TMPDIR", "--data-dir", "OLIVARES_DATA_DIR"} {
		if !strings.Contains(got, want) {
			t.Fatalf("ENOEXEC diagnostic %q does not contain %q", got, want)
		}
	}
}

// ⛔ AND IT DISTINGUISHES THE SECOND CAUSE, the one that can be fixed. An ancestor directory without the
// SEARCH bit gives the same EACCES as a noexec mount — reproduced on 2026-08-19: with an
// intermediate at `drw-------`, execve answers «permission denied» and rc=126, identical. If the hint
// named only the mount, it would send people to look at `findmnt` when the fix is in the `os.MkdirAll`
// that created that directory.
//
// THE MUTATION: remove the ancestor walk. Then this case says «noexec» and fails.
func TestLaPistaSeparaElDirectorioSinBusquedaDelMontajeNoexec(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	medio := filepath.Join(dir, "medio")
	if err := os.MkdirAll(medio, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(medio, "bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	// With everything traversable, the honest suspicion is the mount. Explicit euid for the same reason as in
	// the test above: as root the deciding bit is OTHERS' and an owner-only 0700 stops being
	// «all traversable», so these two assertions would describe another machine.
	const sinPrivilegios = 1000
	got := noexecHintFor(bin, syscall.EACCES, sinPrivilegios)
	if !strings.Contains(got, "noexec") {
		t.Fatalf("with traversable directories the suspicion is the mount; got %q", got)
	}

	// Removing the search bit from the intermediate, the cause is ANOTHER one and verifiable.
	if err := os.Chmod(medio, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(medio, 0o700) })

	got = noexecHintFor(bin, syscall.EACCES, sinPrivilegios)
	if !strings.Contains(got, "grants no search bit") || !strings.Contains(got, medio) || !strings.Contains(got, "its owner") {
		t.Fatalf("an ancestor without a search bit must be NAMED, not attributed to the mount; got %q", got)
	}
	// ⛔ MENTIONING the mount is not ATTRIBUTING it to it. The message says «just like a noexec mount»
	// as a comparison, and that helps; what it cannot do is SUSPECT the mount when it already has
	// a verified cause. The suspicion phrase is checked, not the word.
	if strings.Contains(got, "probably noexec") {
		t.Fatalf("with a verified cause the mount is not suspected: %q", got)
	}
}

// THE BIT THAT IS CHECKED DEPENDS ON WHO IS GOING TO TRAVERSE, and without the euid seam this
// case could not be tested: the suite does not run as root, so the branch that matters was never
// exercised. It was found by contrasting the instrument, not by a run.
func TestElRecorridoDeAncestrosPreguntaPorElUidQueVaAEjecutar(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "extraidos")
	if err := os.MkdirAll(dir, 0o700); err != nil { // what os.MkdirTemp leaves
		t.Fatalf("mkdir: %v", err)
	}
	bin := filepath.Join(dir, "conector")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o711); err != nil { // binary already fixed
		t.Fatalf("write: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// As ROOT: the child will be ANOTHER uid, and for it a 0700 is not traversable.
	got := noexecHintFor(bin, syscall.EACCES, 0)
	if !strings.Contains(got, dir) {
		t.Fatalf("as root, the hint does not name the 0700 directory that blocks the jailed uid.\n"+
			"hint: %q", got)
	}
	if !strings.Contains(got, "grants no search bit") || !strings.Contains(got, "the dedicated non-root uid") {
		t.Fatalf("as root, the hint does not name the missing search bit.\n"+
			"hint: %q", got)
	}
	if strings.Contains(got, "its directory chain is traversable") {
		t.Fatalf("as root, the hint CLAIMS that the directories are traversable and they are 0700: %q", got)
	}

	// Without privileges: the child inherits the engine's uid, the 0700 IS traversable and this branch
	// must not fire — the direction that does not fire, which is the half that gets forgotten.
	got = noexecHintFor(bin, syscall.EACCES, 1000)
	if strings.Contains(got, "grants no search bit") {
		t.Fatalf("without privileges, an owner-only 0700 does NOT block and the hint must not accuse it: %q", got)
	}
}

func TestNoexecRootBinaryPermissionHintIsEnglish(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o711); err != nil {
		t.Fatal(err)
	}
	// A relative path keeps the constructor's ancestor walk in the owned
	// fixture, so a private TMPDIR cannot mask the binary-permission branch.
	t.Chdir(dir)
	bin := "connector"
	if err := os.WriteFile(bin, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	got := noexecHintFor(bin, syscall.EACCES, 0)
	for _, want := range []string{"the engine runs as ROOT", "DEDICATED non-root uid", "grants no permission to that uid", bin} {
		if !strings.Contains(got, want) {
			t.Fatalf("root binary-permission diagnostic %q does not contain %q", got, want)
		}
	}
}
