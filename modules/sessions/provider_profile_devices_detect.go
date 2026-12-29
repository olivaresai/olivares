// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"io"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// HostDevices is what this host has for a profile's device allowances (provider_profile_devices.go).
type HostDevices struct {
	// Nodes are the accelerator device nodes under /dev, the ones a native session may be given.
	Nodes []string
	// CDI are the device names the host's Container Device Interface specifications declare.
	CDI []string
	// UnreadableCDI are specification files that could not be read or understood.
	UnreadableCDI []string
}

// hostDeviceGlobs cover deviceNodePattern, which decides.
var hostDeviceGlobs = []string{
	"/dev/nvidia*", "/dev/nvidia-caps/nvidia-cap*", "/dev/dri/*", "/dev/kfd", "/dev/accel/accel*", "/dev/dxg",
}

// cdiSpecDirs are the directories podman and docker read specifications from.
var cdiSpecDirs = []string{"/etc/cdi", "/var/run/cdi"}

const maxCDISpecBytes = 4 << 20

// DetectHostDevices lists the devices of this host an allowance can name. It reads names and
// specification files only: it opens no device, loads no driver and writes nothing.
func DetectHostDevices() HostDevices {
	var found HostDevices
	for _, glob := range hostDeviceGlobs {
		paths, _ := filepath.Glob(glob)
		for _, path := range paths {
			if deviceNodeRE.MatchString(path) && confine.CheckDeviceNode(path) == nil {
				found.Nodes = append(found.Nodes, path)
			}
		}
	}
	found.CDI, found.UnreadableCDI = readCDISpecs(cdiSpecDirs)
	slices.Sort(found.Nodes)
	return found
}

func readCDISpecs(dirs []string) (names, unreadable []string) {
	for _, dir := range dirs {
		for _, ext := range []string{"*.json", "*.yaml"} {
			paths, _ := filepath.Glob(filepath.Join(dir, ext))
			for _, path := range paths {
				listed, err := readCDISpec(path)
				if err != nil {
					unreadable = append(unreadable, path)
					continue
				}
				names = append(names, listed...)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), unreadable
}

// readCDISpec returns the fully qualified names one specification declares. JSON is YAML.
func readCDISpec(path string) ([]string, error) {
	file, err := os.Open(path) // #nosec G304 -- a file of the host's CDI directories, read by doctor
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var spec struct {
		Kind    string `yaml:"kind"`
		Devices []struct {
			Name string `yaml:"name"`
		} `yaml:"devices"`
	}
	if err := yaml.NewDecoder(io.LimitReader(file, maxCDISpecBytes)).Decode(&spec); err != nil {
		return nil, err
	}
	var names []string
	for _, d := range spec.Devices {
		if name := spec.Kind + "=" + d.Name; validCDIDevice(name) {
			names = append(names, name)
		}
	}
	return names, nil
}
