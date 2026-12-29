// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

// The doctor line says which container runtime sessions would use, or why none is
// used. It never runs the runtime: finding it is a lookup.
func TestDoctorContainerRuntime(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	have := func(names ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			for _, n := range names {
				if n == name {
					return "/usr/bin/" + name, nil
				}
			}
			return "", errors.New("absent")
		}
	}
	cases := []struct {
		name   string
		env    map[string]string
		have   []string
		image  sessions.RunnerImageState
		askErr error
		status string
		detail string
		fix    string // the remediation must contain it
		notFix string // and must not contain this
	}{
		{"podman found", nil, []string{"podman", "docker"}, sessions.RunnerImageUnknown, nil, "pass", "podman at /usr/bin/podman", "", ""},
		{"docker found", nil, []string{"docker"}, sessions.RunnerImageUnknown, nil, "pass", "docker at /usr/bin/docker", "", ""},
		{"none installed is optional, not a fault", nil, nil, sessions.RunnerImageUnknown, nil, "pass", "isolation=container is not available", "", ""},
		{"turned off", map[string]string{"OLIVARES_SESSION_CONTAINER_RUNTIME": "off"}, []string{"podman"}, sessions.RunnerImageUnknown, nil, "pass", "turned off", "", ""},
		{"a wrong setting is a warning that names it", map[string]string{"OLIVARES_SESSION_CONTAINER_RUNTIME": "lxc"}, []string{"podman"}, sessions.RunnerImageUnknown, nil, "warn", "OLIVARES_SESSION_CONTAINER_RUNTIME", "unset it", ""},
		{"the session image is on the host", nil, []string{"podman"}, sessions.RunnerImagePresent, nil, "pass", "localhost/olivares-session:latest is on this host", "", ""},
		{"a missing default image is a warning with its build command", nil, []string{"podman"}, sessions.RunnerImageMissing, nil, "warn",
			"localhost/olivares-session:latest is not on this host", "podman build -f /usr/share/olivares/session-image/Containerfile -t localhost/olivares-session:latest /usr/share/olivares/session-image", ""},
		{"a missing image of the operator's own is not given the default's recipe", map[string]string{"OLIVARES_SESSION_CONTAINER_IMAGE": "localhost/mine:1"}, []string{"docker"}, sessions.RunnerImageMissing, nil, "warn",
			"localhost/mine:1 is not on this host", "OLIVARES_SESSION_CONTAINER_IMAGE", "session-image"},
		{"docker names its own binary in the build command", nil, []string{"docker"}, sessions.RunnerImageMissing, nil, "warn",
			"localhost/olivares-session:latest is not on this host", "docker build -f /usr/share/olivares/session-image/Containerfile", ""},
		{"a runtime that was asked and failed is a warning with the reason, not a pass", nil, []string{"podman"}, sessions.RunnerImageUnknown, errors.New("podman did not answer within 5s"), "warn",
			"podman did not answer within 5s", "podman images", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := doctorDeps{getenv: env(c.env), lookPath: have(c.have...),
				// The package ships the recipe for every case in this table.
				stat: func(string) (os.FileInfo, error) { return nil, nil },
				containerImage: func(context.Context, sessions.ContainerRuntime) (sessions.RunnerImageState, error) {
					return c.image, c.askErr
				}}
			got := doctorContainerRuntime(context.Background(), deps)
			if got.Name != "container-runtime" || got.Required || got.Status != c.status || !strings.Contains(got.Detail, c.detail) {
				t.Fatalf("got %+v, want %s containing %q, optional", got, c.status, c.detail)
			}
			if (c.fix == "") != (got.Remediation == "") || !strings.Contains(got.Remediation, c.fix) || (c.notFix != "" && strings.Contains(got.Remediation, c.notFix)) {
				t.Fatalf("remediation %q: want it to contain %q and not %q", got.Remediation, c.fix, c.notFix)
			}
		})
	}
}

// A binary or source install has no packaged recipe: doctor names the source command
// instead of a path that does not exist on that host.
func TestDoctorContainerRuntimeNamesTheSourceRecipeWithoutThePackage(t *testing.T) {
	got := doctorContainerRuntime(context.Background(), doctorDeps{
		getenv:   func(string) string { return "" },
		lookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		stat:     func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		containerImage: func(context.Context, sessions.ContainerRuntime) (sessions.RunnerImageState, error) {
			return sessions.RunnerImageMissing, nil
		},
	})
	if got.Status != "warn" || !strings.Contains(got.Remediation, "packaging/container/session/Containerfile") ||
		strings.Contains(got.Remediation, "/usr/share/olivares/session-image") {
		t.Fatalf("remediation = %q, want the source recipe and not the packaged path", got.Remediation)
	}
}

// With nothing wired to ask, doctor still names the runtime and does not claim to know the image.
func TestDoctorContainerRuntimeWithoutAnImageQuery(t *testing.T) {
	got := doctorContainerRuntime(context.Background(), doctorDeps{
		getenv:   func(string) string { return "" },
		lookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
	})
	if got.Status != "pass" || !strings.Contains(got.Detail, "looked up, not started") || got.Remediation != "" {
		t.Fatalf("got %+v", got)
	}
}

// The real wiring: doctor asks the runtime it found, through the same check the engine uses.
func TestDefaultDoctorDepsAskTheRuntimeAboutTheImage(t *testing.T) {
	dir := t.TempDir()
	// A podman that says "absent" the way podman does: exit 1, nothing printed.
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv(sessions.ContainerRuntimeEnv, "")
	t.Setenv(sessions.ContainerImageEnv, "localhost/olivares-session:doctor-wiring")
	got := doctorContainerRuntime(context.Background(), defaultDoctorDeps())
	if got.Status != "warn" || !strings.Contains(got.Detail, "is not on this host") {
		t.Fatalf("got %+v, want a warning that the image is not on this host", got)
	}
}

// Under the packaged systemd unit (NoNewPrivileges=true), doctor's own process has no
// NoNewPrivileges, so CheckImage can report the image present while the service still
// cannot start a container until the account's podman.socket is enabled (issue 420).
func TestDoctorContainerRuntimeChecksPackagedPodmanService(t *testing.T) {
	tmp, err := os.MkdirTemp("", "docpod")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	realSock := filepath.Join(tmp, "podman.sock")
	ln, err := net.Listen("unix", realSock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	sockInfo, err := os.Stat(realSock)
	if err != nil {
		t.Fatal(err)
	}

	dropInDir := filepath.Join(tmp, "dropins")
	if err := os.Mkdir(dropInDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dropInFile := filepath.Join(dropInDir, "10-podman.conf")
	if err := os.WriteFile(dropInFile, []byte("[Service]\nEnvironment=CONTAINER_HOST=unix:///run/user/994/podman/podman.sock\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dropInEntries, err := os.ReadDir(dropInDir)
	if err != nil {
		t.Fatal(err)
	}
	nnpOffDir := filepath.Join(tmp, "nnpoff")
	if err := os.Mkdir(nnpOffDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nnpOffFile := filepath.Join(nnpOffDir, "20-nnp.conf")
	if err := os.WriteFile(nnpOffFile, []byte("[Service]\nNoNewPrivileges=false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nnpOffEntries, err := os.ReadDir(nnpOffDir)
	if err != nil {
		t.Fatal(err)
	}

	packagedUnit := "[Unit]\nDescription=Olivares AI\n[Service]\nUser=olivares\nNoNewPrivileges=true\nExecStart=/usr/bin/olivares serve\n"
	opts := doctorOptions{mode: "system", init: "systemd", unit: "/usr/lib/systemd/system/olivares.service", config: "/etc/olivares/olivares.env", dataDir: filepath.Join(tmp, "data")}

	makeDeps := func(unitText string, socketActive bool, dropInKind string) doctorDeps {
		return doctorDeps{
			getenv: func(string) string { return "" },
			lookPath: func(name string) (string, error) {
				if name == "podman" {
					return "/usr/bin/podman", nil
				}
				return "", errors.New("absent")
			},
			readDir: func(path string) ([]fs.DirEntry, error) {
				if dropInKind == "host" && path == "/etc/systemd/system/olivares.service.d" {
					return dropInEntries, nil
				}
				if dropInKind == "nnp-off" && path == "/run/systemd/system/olivares.service.d" {
					return nnpOffEntries, nil
				}
				return nil, os.ErrNotExist
			},
			readFile: func(path string) ([]byte, error) {
				if path == opts.unit {
					return []byte(unitText), nil
				}
				if dropInKind == "host" && path == "/etc/systemd/system/olivares.service.d/10-podman.conf" {
					return os.ReadFile(dropInFile)
				}
				if dropInKind == "nnp-off" && path == "/run/systemd/system/olivares.service.d/20-nnp.conf" {
					return os.ReadFile(nnpOffFile)
				}
				return nil, os.ErrNotExist
			},
			stat: func(path string) (os.FileInfo, error) {
				if path == "/run/user/994/podman/podman.sock" && socketActive {
					return sockInfo, nil
				}
				return nil, os.ErrNotExist
			},
			containerImage: func(_ context.Context, rt sessions.ContainerRuntime) (sessions.RunnerImageState, error) {
				if rt.ClientDir != filepath.Join(opts.dataDir, "podman-client") {
					t.Errorf("rt.ClientDir = %q, want %q", rt.ClientDir, filepath.Join(opts.dataDir, "podman-client"))
				}
				return sessions.RunnerImagePresent, nil
			},
		}
	}

	t.Run("socket off warns with enable command even when image is present", func(t *testing.T) {
		got := doctorContainerRuntimeForInstall(context.Background(), makeDeps(packagedUnit, false, ""), opts, 994)
		if got.Status != "warn" || !strings.Contains(got.Detail, "NoNewPrivileges=true") ||
			!strings.Contains(got.Remediation, "sudo systemctl --user -M olivares@ enable --now podman.socket") {
			t.Fatalf("got %+v, want warn naming podman.socket enable command", got)
		}
	})

	t.Run("socket active passes and records active podman.socket", func(t *testing.T) {
		got := doctorContainerRuntimeForInstall(context.Background(), makeDeps(packagedUnit, true, ""), opts, 994)
		if got.Status != "pass" || !strings.Contains(got.Detail, "account podman.socket is active at /run/user/994/podman/podman.sock") || got.Remediation != "" {
			t.Fatalf("got %+v, want pass with active podman.socket detail", got)
		}
	})

	t.Run("drop-in with explicit CONTAINER_HOST does not warn", func(t *testing.T) {
		got := doctorContainerRuntimeForInstall(context.Background(), makeDeps(packagedUnit, false, "host"), opts, 994)
		if got.Status != "pass" || got.Remediation != "" {
			t.Fatalf("got %+v, want pass when drop-in sets CONTAINER_HOST", got)
		}
	})

	t.Run("drop-in disabling NoNewPrivileges does not warn", func(t *testing.T) {
		got := doctorContainerRuntimeForInstall(context.Background(), makeDeps(packagedUnit, false, "nnp-off"), opts, 994)
		if got.Status != "pass" || got.Remediation != "" {
			t.Fatalf("got %+v, want pass when drop-in sets NoNewPrivileges=false", got)
		}
	})
}

// `sudo olivares doctor` answers for the podman that the server's container sessions use: the service account's, with
// the service's own settings. Root has a podman of its own, whose images no session ever sees.
func TestDoctorAsRootAsksThePodmanOfTheServicesAccount(t *testing.T) {
	account := &user.User{Uid: "994", Gid: "991", Username: "olivares", HomeDir: "/var/lib/olivares"}
	opts := doctorOptions{mode: "system", config: "/etc/olivares/olivares.env", dataDir: "/var/lib/olivares"}
	ask := func(t *testing.T, euid int, runtime, settings string, accounts, others sessions.RunnerImageState) (doctorCheck, sessions.ContainerRuntime) {
		t.Helper()
		var asked sessions.ContainerRuntime
		got := doctorContainerRuntimeForInstall(context.Background(), doctorDeps{
			getenv: func(string) string { return "" },
			euid:   func() int { return euid },
			lookPath: func(name string) (string, error) {
				if name == runtime {
					return "/usr/bin/" + name, nil
				}
				return "", errors.New("absent")
			},
			readFile: func(path string) ([]byte, error) {
				if path == opts.config {
					return []byte(settings), nil
				}
				return nil, os.ErrNotExist
			},
			stat: func(string) (os.FileInfo, error) { return nil, nil },
			accountOf: func(uid int) (*user.User, error) {
				if uid != 994 {
					t.Errorf("asked for the account of uid %d", uid)
				}
				return account, nil
			},
			containerImage: func(_ context.Context, rt sessions.ContainerRuntime) (sessions.RunnerImageState, error) {
				asked = rt
				if rt.As == account {
					return accounts, nil
				}
				return others, nil
			},
		}, opts, 994)
		return got, asked
	}
	const present, missing = sessions.RunnerImagePresent, sessions.RunnerImageMissing

	t.Run("the account has the image and root has not", func(t *testing.T) {
		got, _ := ask(t, 0, "podman", "", present, missing)
		if got.Status != "pass" || !strings.Contains(got.Detail, "is on this host for the service's account olivares") ||
			strings.Contains(got.Detail, "user running doctor") {
			t.Fatalf("got %+v, want the image of the service's account", got)
		}
	})
	t.Run("root has the image and the account has not", func(t *testing.T) {
		got, _ := ask(t, 0, "podman", "", missing, present)
		if got.Status != "warn" || !strings.Contains(got.Detail, "is not on this host for the service's account olivares") ||
			!strings.HasPrefix(got.Remediation, "cd / && sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile") ||
			strings.Contains(got.Remediation, "as the user") {
			t.Fatalf("got %+v, want the build command for the service's account", got)
		}
	})
	t.Run("the service's settings name another image", func(t *testing.T) {
		got, asked := ask(t, 0, "podman", "# note\nOLIVARES_SESSION_CONTAINER_IMAGE=localhost/mine:1\n", present, missing)
		if got.Status != "pass" || asked.Image != "localhost/mine:1" {
			t.Fatalf("got %+v for image %q, want the image the service is set to", got, asked.Image)
		}
	})
	t.Run("docker keeps one store for the host", func(t *testing.T) {
		got, asked := ask(t, 0, "docker", "", missing, present)
		if got.Status != "pass" || asked.As != nil {
			t.Fatalf("got %+v asked as %v, want docker asked as root", got, asked.As)
		}
	})
	t.Run("the account itself asks as itself", func(t *testing.T) {
		got, asked := ask(t, 994, "podman", "", missing, present)
		if got.Status != "pass" || asked.As != nil || !strings.Contains(got.Detail, "for the user running doctor") {
			t.Fatalf("got %+v asked as %v, want the user that runs doctor", got, asked.As)
		}
	})
}
