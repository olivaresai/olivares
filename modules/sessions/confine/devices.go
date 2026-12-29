// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// deviceArg names, in front of the helper's policy, one device node of the launch.
const deviceArg = "--device"

type devicesKey struct{}

// GrantDevices returns ctx naming device nodes of this host (/dev/nvidia0, /dev/dri/renderD128)
// that the command built with it may open, read, write and send ioctl to. The child of any other
// command is refused them with EACCES, as it is every device the helper does not grant by
// default. The published Policy is unchanged.
func GrantDevices(ctx context.Context, nodes ...string) context.Context {
	return context.WithValue(ctx, devicesKey{}, append(devicesOf(ctx), nodes...))
}

func devicesOf(ctx context.Context) []string {
	nodes, _ := ctx.Value(devicesKey{}).([]string)
	return slices.Clone(nodes)
}

// CheckDeviceNode reports why path is not a device node a session may be granted: it is not a
// clean path under /dev, it is not there, or it is a link, a directory, a block device or an
// ordinary file. It looks at the name only; it never opens the device.
func CheckDeviceNode(path string) error {
	if !strings.HasPrefix(path, "/dev/") || filepath.Clean(path) != path {
		return fmt.Errorf("%q is not a path of a device under /dev", path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return fmt.Errorf("%s is not a character device", path)
	}
	return nil
}

// checkDevices refuses a launch that names a device this host does not have as one.
func checkDevices(nodes []string) error {
	for _, node := range nodes {
		if err := CheckDeviceNode(node); err != nil {
			return fmt.Errorf("confine: device: %w", err)
		}
	}
	return nil
}

// deviceRules are the grants of nodes: open to read and write, and ioctl, never execute.
func deviceRules(nodes []string) []coreconfine.Device {
	rules := make([]coreconfine.Device, 0, len(nodes))
	for _, node := range nodes {
		rules = append(rules, coreconfine.Device{Path: node, Write: true, IOCTL: true})
	}
	return rules
}
