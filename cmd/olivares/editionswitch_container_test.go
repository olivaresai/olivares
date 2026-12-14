// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readContainerAs makes containerRef answer ref, read.
func readContainerAs(t *testing.T, ref string, read bool) {
	t.Helper()
	old := containerRef
	t.Cleanup(func() { containerRef = old })
	containerRef = func() (string, bool) { return ref, read }
}

// CONTAINER-NEXT-STEP: the step after `license install` in a container printed `docker compose exec`,
// which exits 1 on a `docker run` container and from the root of the repository clone, where the
// Compose file is deploy/compose/docker-compose.yml. The step names the container with docker exec,
// which runs as written in both, and is the activation itself: the server restarts on its own.
func TestTheContainerStepRunsAsWrittenForDockerRunAndCompose(t *testing.T) {
	readContainerAs(t, "3f2a9c1b7d4e", true)
	note := editionSwitchNote(withEdition(editionSwitchStep(installContainer, false), "engineer"))
	want := []string{
		"This license is for Olivares AI Engineer and this installation runs Olivares AI Community.",
		"Next step: docker exec -it 3f2a9c1b7d4e olivares activate",
		"Enter the activation key from your license email: the server in this container restarts by itself on the licensed build of the same version, " +
			"kept in the data volume across a restart, a recreate and a pull of a newer image.",
	}
	if got := strings.Split(note, "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("note:\n%s\nwant:\n%s", note, strings.Join(want, "\n"))
	}

	// A container whose ID cannot be read is named as both documented ways name it, and the step says so.
	readContainerAs(t, "olivares", false)
	step := editionSwitchStep(installContainer, false)
	if step.Command != "docker exec -it olivares olivares activate" ||
		!strings.HasSuffix(step.Then, " olivares is the container's name in the documented docker run and Compose files; if yours has another, use that name or the ID that docker ps shows.") {
		t.Fatalf("step = %+v", step)
	}
}

// Without a download token the step is the same: the activation key is the only credential.
func TestTheContainerStepNeedsNoDownloadToken(t *testing.T) {
	readContainerAs(t, "3f2a9c1b7d4e", true)
	with, without := editionSwitchStep(installContainer, true), editionSwitchStep(installContainer, false)
	if with != without || with.ConsoleAction || strings.Contains(with.Then, "OLIVARES_UPGRADE_TOKEN") || strings.Contains(with.Then, "license connect") {
		t.Fatalf("step with no token = %+v, without = %+v", with, without)
	}
}

func TestTheContainerIDIsReadFromTheMountTable(t *testing.T) {
	const id = "3f2a9c1b7d4e5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"
	for _, tc := range []struct {
		name, mountinfo, want string
	}{
		{"docker", "590 560 0:52 / / rw,relatime master:1 - overlay overlay rw\n" +
			"612 590 259:2 /var/lib/docker/containers/" + id + "/resolv.conf /etc/resolv.conf rw,relatime - ext4 /dev/nvme0n1p2 rw\n", id},
		{"docker with its own data root", "613 590 259:3 /containers/" + id + "/hostname /etc/hostname rw,relatime - xfs /dev/sdb1 rw\n", id},
		{"rootless podman", "700 690 0:40 /home/u/.local/share/containers/storage/overlay-containers/" + id + "/userdata/hosts /etc/hosts rw - btrfs /dev/sda2 rw\n", id},
		{"a volume that merely carries such a path", "614 590 259:2 /srv/backup/containers/" + id + "/data /var/lib/olivares rw - ext4 /dev/nvme0n1p2 rw\n", ""},
		{"not a container", "22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "mountinfo")
			if err := os.WriteFile(p, []byte(tc.mountinfo), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := containerIDFromMountinfo(p); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if got := containerIDFromMountinfo(filepath.Join(t.TempDir(), "absent")); got != "" {
		t.Fatalf("an unreadable table: got %q", got)
	}
}
