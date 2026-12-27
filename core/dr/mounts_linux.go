// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// Where the system says what is mounted and what it mounts. Variables so a test can stand for a
// host's tables.
var (
	mountTablePath = "/proc/self/mountinfo"
	fstabPath      = "/etc/fstab"
	// The administrator's and the runtime's unit folders, each with the units enabled from there
	// (*.wants, *.requires). A vendor unit that is not enabled (AlmaLinux ships tmp.mount off)
	// declares nothing.
	mountUnitDirs = []string{"/etc/systemd/system", "/run/systemd/system"}
)

type mountEntry struct {
	Point, Dev string
}

// readMountTable is what is mounted now, as /proc/self/mountinfo says (proc(5)): the fifth field
// is the mount point, the third the device's major:minor.
func readMountTable() ([]mountEntry, error) {
	raw, err := os.ReadFile(mountTablePath)
	if err != nil {
		return nil, err
	}
	var out []mountEntry
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		out = append(out, mountEntry{Point: filepath.Clean(unescapeMountPath(f[4])), Dev: f[2]})
	}
	return out, sc.Err()
}

func majorMinor(dev uint64) string {
	return fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev))
}

// pathWithin reports whether p is dir or lies below it.
func pathWithin(p, dir string) bool {
	if dir == "/" {
		return strings.HasPrefix(p, "/")
	}
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// unescapeMountPath undoes the octal escapes fstab and mountinfo give a blank, a tab, a newline
// and a backslash in a path (\040, \011, \012, \134).
func unescapeMountPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// declared is a mount point the system declares: where (DeclaredBy), the command that mounts it
// ("" when it cannot work: Absent names the disk that is not on this machine), and what stops the
// system declaring it.
type declared struct {
	DeclaredBy, Mount, Absent, Undeclare string
}

// devDiskDir is where udev names the disks by UUID and label. A variable so a test can stand for a
// host's disks.
var devDiskDir = "/dev/disk"

// absentDisk is spec when it names a local disk (UUID=, LABEL=, PARTUUID=, PARTLABEL=, a /dev path)
// that is not on this machine, so that no command mounts it now; "" otherwise, also for what cannot be
// told from here (a network share, a pseudo filesystem, a bind of a path).
func absentDisk(spec string) string {
	key, value, _ := strings.Cut(spec, "=")
	value = strings.Trim(value, `"`)
	udev := strings.NewReplacer("/", `\x2f`, " ", `\x20`).Replace(value)
	var candidates []string
	switch key {
	case "UUID", "PARTUUID":
		// blkid gives a FAT volume's id in capitals and the others in small letters; fstab may
		// spell either.
		by := filepath.Join(devDiskDir, "by-"+strings.ToLower(key))
		candidates = []string{filepath.Join(by, value), filepath.Join(by, strings.ToLower(value)), filepath.Join(by, strings.ToUpper(value))}
	case "LABEL", "PARTLABEL":
		candidates = []string{filepath.Join(devDiskDir, "by-"+strings.ToLower(key), udev)}
	default:
		switch {
		case strings.HasPrefix(spec, "/dev/disk/"):
			candidates = []string{filepath.Join(devDiskDir, strings.TrimPrefix(spec, "/dev/disk/"))}
		case strings.HasPrefix(spec, "/dev/"):
			candidates = []string{spec}
		default:
			return ""
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			return ""
		}
	}
	return spec
}

// fstabOption reports whether the comma-separated options of an fstab line hold opt.
func fstabOption(options, opt string) bool {
	for _, o := range strings.Split(options, ",") {
		if o == opt {
			return true
		}
	}
	return false
}

// declaredMounts are the mount points the system declares: the lines of /etc/fstab that are mounted
// at boot (not swap; a noauto line declares nothing: it is mounted by hand when wanted), and the
// systemd mount and automount units enabled from mountUnitDirs (linked from a *.wants or *.requires
// folder there). A masked unit (a link to /dev/null, or an empty file) and a unit nobody enabled
// declare nothing.
func declaredMounts() map[string]declared {
	out := map[string]declared{}
	if raw, err := os.ReadFile(fstabPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Fields(line)
			if len(f) < 3 || f[2] == "swap" {
				continue
			}
			if len(f) > 3 && fstabOption(f[3], "noauto") {
				continue
			}
			p := unescapeMountPath(f[1])
			if !filepath.IsAbs(p) {
				continue
			}
			p = filepath.Clean(p)
			d := declared{DeclaredBy: fstabPath, Mount: "sudo mount " + hostcmd.Word(p),
				Undeclare: "remove its line from " + fstabPath + ", then sudo systemctl daemon-reload"}
			if d.Absent = absentDisk(unescapeMountPath(f[0])); d.Absent != "" {
				d.Mount = ""
			}
			out[p] = d
		}
	}
	for _, dir := range mountUnitDirs {
		disable := "sudo systemctl disable "
		if strings.HasPrefix(dir, "/run/") {
			disable = "sudo systemctl disable --runtime "
		}
		for _, pattern := range []string{"*.wants/*.mount", "*.wants/*.automount", "*.requires/*.mount", "*.requires/*.automount"} {
			units, _ := filepath.Glob(filepath.Join(dir, pattern))
			for _, unit := range units {
				name := filepath.Base(unit)
				if unitMasked(unit, name) {
					continue
				}
				p, what := mountUnitWhere(unit)
				if p == "" {
					continue
				}
				if _, seen := out[p]; seen {
					continue
				}
				d := declared{DeclaredBy: "the systemd unit " + name, Mount: "sudo systemctl start " + hostcmd.Word(name),
					Undeclare: disable + hostcmd.Word(name)}
				if d.Absent = absentDisk(what); d.Absent != "" {
					d.Mount = ""
				}
				out[p] = d
			}
		}
	}
	return out
}

// unitMasked reports whether the unit linked at link is masked: it, or a unit of the same name in
// one of mountUnitDirs, is a link to /dev/null or an empty file (systemd.unit(5)).
func unitMasked(link, name string) bool {
	paths := []string{link}
	for _, dir := range mountUnitDirs {
		paths = append(paths, filepath.Join(dir, name))
	}
	for _, p := range paths {
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		if resolved == os.DevNull {
			return true
		}
		if info, err := os.Stat(resolved); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
			return true
		}
	}
	return false
}

// mountUnitWhere is the mount point a systemd mount or automount unit names, its Where= or the path
// its name escapes (systemd.unit(5): «-» for «/», \xNN for a byte), and its What=.
func mountUnitWhere(unit string) (where, what string) {
	if raw, err := os.ReadFile(unit); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if v, ok := strings.CutPrefix(line, "Where="); ok && filepath.IsAbs(strings.TrimSpace(v)) {
				where = filepath.Clean(strings.TrimSpace(v))
			}
			if v, ok := strings.CutPrefix(line, "What="); ok {
				what = strings.TrimSpace(v)
			}
		}
	}
	if where != "" {
		return where, what
	}
	name := filepath.Base(unit)
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".mount"), ".automount")
	if name == "" || name == "-" {
		return "/", what
	}
	var b strings.Builder
	b.WriteByte('/')
	for i := 0; i < len(name); i++ {
		switch {
		case name[i] == '-':
			b.WriteByte('/')
		case name[i] == '\\' && i+3 < len(name) && name[i+1] == 'x':
			if n, err := strconv.ParseUint(name[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
			b.WriteByte(name[i])
		default:
			b.WriteByte(name[i])
		}
	}
	return filepath.Clean(b.String()), what
}

// CheckRestoreMounts refuses with a *MissingMountError when a destination lies under a mount point
// the system declares and nothing is mounted there: walking up from the destination, a declared
// mount point is met before any mounted one. When the mount table cannot be read, nothing is checked.
func CheckRestoreMounts(dests []RestoreDestination) error {
	mounts, err := readMountTable()
	if err != nil {
		return nil
	}
	mounted := map[string]bool{}
	for _, m := range mounts {
		mounted[m.Point] = true
	}
	declared := declaredMounts()
	if len(declared) == 0 {
		return nil
	}
	var missing []MissingMount
	for _, d := range dests {
		p := realDestination(d.Path)
		for !mounted[p] {
			if decl, ok := declared[p]; ok {
				missing = append(missing, MissingMount{Dest: d, MountPoint: p, DeclaredBy: decl.DeclaredBy,
					Mount: decl.Mount, Absent: decl.Absent, Undeclare: decl.Undeclare})
				break
			}
			up := filepath.Dir(p)
			if up == p {
				break
			}
			p = up
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &MissingMountError{Missing: missing}
}

// realDestination is p with the symlinks of its part that exists resolved, as the mount table names
// paths.
func realDestination(p string) string {
	at, _, ok := nearestExisting(p)
	if !ok {
		return filepath.Clean(p)
	}
	resolved, err := filepath.EvalSymlinks(at)
	if err != nil {
		return filepath.Clean(p)
	}
	rest, err := filepath.Rel(at, filepath.Clean(p))
	if err != nil {
		return filepath.Clean(p)
	}
	return filepath.Join(resolved, rest)
}
