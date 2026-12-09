// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// editionswitch.go is the one place that says how a Community build with a Business license
// becomes the Business build: the step for the way this installation was installed, read by
// `license install`, `license status` and the console's Updates page. The move itself is
// `olivares upgrade --edition business` (cmd_upgrade.go); nothing here moves anything.

// The ways an installation is installed, as the swap sees them.
const (
	installBinary     = "binary"     // a tarball or a copied binary: the file is the owner's
	installContainer  = "container"  // Docker or Podman: the image is read-only, the data volume is not
	installPackage    = "package"    // deb, rpm, apk, AUR: the package manager says a package owns this binary
	installAppliance  = "appliance"  // Olivares AI Server image (/etc/olivares-appliance/image): olivares-edition.service
	installWSL        = "wsl"        // Windows WSL 2 distribution Olivares: deb package inside WSL 2
	installKubernetes = "kubernetes" // a pod: the manifest rolls the image
	installUnknown    = "unknown"    // a package manager is present and could not be asked who owns this binary
)

const (
	pkgManagerApt = "apt"
	pkgManagerDnf = "dnf"
)

// isInstalledPackage reports that a system package owns this process's binary, as the package
// manager answers (packageowner.go); where the binary sits decides nothing.
func isInstalledPackage() bool {
	return runningBinaryOwnership().Owned()
}

// isApplianceInstall reports that this host is an Olivares AI Server image
// (/etc/olivares-appliance/image). Tests replace it.
var isApplianceInstall = func() bool {
	return readApplianceImage("/etc/olivares-appliance/image")
}

// isWSLInstall reports that this engine runs inside the Olivares AI Windows WSL 2
// distribution (/etc/olivares/wsl-distribution, or WSLInterop alongside a package
// install). Tests replace it.
var isWSLInstall = func() bool {
	if _, err := os.Stat("/etc/olivares/wsl-distribution"); err == nil {
		return true
	}
	if _, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop"); err == nil && isInstalledPackage() {
		return true
	}
	return false
}

// detectPackageManager identifies whether a Linux package install uses apt (.deb) or
// dnf (.rpm), or "" for other package managers (apk, AUR). Tests replace it.
var detectPackageManager = func() string {
	if _, err := os.Stat("/usr/bin/apt-get"); err == nil {
		return pkgManagerApt
	}
	if _, err := os.Stat("/usr/bin/dnf"); err == nil {
		return pkgManagerDnf
	}
	return ""
}

// installKind is how this engine was installed, read from the same facts `olivares upgrade`
// and the appliance units decide from, so the step it names matches the swap mechanism that
// preserves rollback and package ownership.
func installKind() string {
	switch {
	case inContainer():
		return installContainer
	case os.Getenv("KUBERNETES_SERVICE_HOST") != "":
		return installKubernetes
	case isApplianceInstall():
		return installAppliance
	case isWSLInstall():
		return installWSL
	}
	own := runningBinaryOwnership()
	switch {
	case own.Owned():
		return installPackage
	case own.Unknown != "":
		return installUnknown
	}
	// No package owns the binary, wherever it sits: the file is the owner's (an archive install).
	return installBinary
}

// isConnected reports that this data directory holds an approved connected identity, which
// fetches the licensed download's token by itself (cmd_license_connect.go). It reads the state
// the way `license connect` does (owner-only regular file, known schema). A state that
// `license connect start` wrote while the owner has not approved yet, a deleted binding and a
// file that cannot be read are not connected: the token route and its message apply.
func isConnected(dataDir string) bool {
	st, err := readConnectState(connectDir(dataDir))
	return err == nil && st != nil && st.Binding != nil && st.Binding.Status == "active"
}

// downloadTokenNeeded reports that the licensed download has no token to present: none in the
// environment and no connected identity to fetch one. The step then says where to get it.
func downloadTokenNeeded(dataDir string) bool {
	return strings.TrimSpace(osGetenv("OLIVARES_UPGRADE_TOKEN")) == "" && !isConnected(dataDir) && !hasV2ChannelCredential(dataDir)
}

// tokenNote is the sentence a step carries while the licensed binary download has no token.
const tokenNote = " It needs a download token: set OLIVARES_UPGRADE_TOKEN (from the Downloads page at licenses.olivares.ai or your license email), " +
	"or run `olivares license connect start` once to connect this installation."

// applianceConnectNote guides Olivares AI Server admins through connecting to the entitled
// channel before starting olivares-edition.service (preserving rollback snapshots).
const applianceConnectNote = " First connect this server to your purchase once with `sudo olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>` " +
	"(from licenses.olivares.ai), then run `sudo systemctl start olivares-edition.service`. For an air-gapped server, install the signed olivares-business RPM locally."

// packageConnectNote guides deb/rpm package admins through connecting before refreshing the
// entitled package repository and swapping packages cleanly.
const packageConnectNote = " First connect this installation once with `sudo olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>` " +
	"(from licenses.olivares.ai)."

// wslConnectNote guides Windows WSL 2 admins through connecting the Olivares distribution
// from Windows PowerShell before swapping the Debian package inside WSL 2.
const wslConnectNote = " First connect this installation once from Windows PowerShell: `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>` " +
	"(from licenses.olivares.ai)."

// usesEntitledPackageChannel reports whether this install kind swaps packages via the
// connected entitled package repository rather than OLIVARES_UPGRADE_TOKEN.
func usesEntitledPackageChannel(kind string) bool {
	switch kind {
	case installAppliance, installWSL:
		return true
	case installPackage:
		pm := detectPackageManager()
		return pm == pkgManagerApt || pm == pkgManagerDnf
	}
	return false
}

// editionSwitchStep is the next step to the Business build for one kind of installation.
// ConsoleAction says the engine can take the step itself (the console's button runs the same
// command and restarts); where it cannot, the console shows Command instead of a button.
// needsToken (downloadTokenNeeded, or !isConnected for entitled-package channels) adds where
// the credential comes from, and takes the button away: the engine has no credential to
// present, so the apply would only be refused.
func editionSwitchStep(kind string, needsToken bool) api.EditionSwitchDTO {
	s := editionSwitchBase(kind)
	if needsToken && s.Command != "" {
		switch {
		case kind == installUnknown:
			// The step is to ask on the server; no download is involved yet.
		case kind == installAppliance:
			s.Then += applianceConnectNote
		case kind == installWSL:
			s.Then += wslConnectNote
		case kind == installPackage && usesEntitledPackageChannel(kind):
			s.Then += packageConnectNote
		case kind == installContainer:
			ref, _ := containerRef()
			s.Then += containerTokenNote(ref)
		default:
			s.Then += tokenNote
		}
		s.ConsoleAction = false
	}
	if kind == installContainer && s.Command != "" {
		s.Then += containerComposeLine
	}
	return s
}

// containerComposeLine is the Compose form of a container's step, on a line of its own after the
// step, written as the docs, the Compose README and the download page run Compose: from the root
// of the repository clone, naming the file. It runs only there, which the engine cannot know.
const containerComposeLine = "\nWith Docker Compose, the same from the clone of the repository you started it from: " +
	"docker compose -f deploy/compose/docker-compose.yml exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes, " +
	"then docker compose -f deploy/compose/docker-compose.yml restart olivares."

// containerTokenNote is tokenNote for a container, whose connect command runs in the container.
func containerTokenNote(ref string) string {
	return " It needs a download token: set OLIVARES_UPGRADE_TOKEN (from the Downloads page at licenses.olivares.ai or your license email), " +
		"or connect this installation once with `docker exec -i " + ref + " olivares license connect start --data-dir /var/lib/olivares " +
		"--business-id <id> --holder-id <id> --license-id <id>` (from licenses.olivares.ai)."
}

// containerRef names this engine's container for `docker exec`: its ID as `docker ps` prints it,
// read from the mount table (Docker and Podman bind /etc/hostname, /etc/hosts and /etc/resolv.conf
// from a directory named by the container's full ID). read is false when it cannot be read; the
// name is then olivares, the one both documented ways give it (`--name olivares`, `container_name:
// olivares`). The engine cannot ask Docker for its name: it has no access to the daemon. A variable
// so a test can stand either answer in.
var containerRef = func() (ref string, read bool) {
	if id := containerIDFromMountinfo("/proc/self/mountinfo"); id != "" {
		return id[:12], true
	}
	return "olivares", false
}

// containerIDPattern finds a container's full ID in a mount's source path: Docker's
// containers/<id>/ and Podman's overlay-containers/<id>/.
var containerIDPattern = regexp.MustCompile(`(?:^|/)(?:containers|overlay-containers)/([0-9a-f]{64})/`)

// containerIDFromMountinfo returns the full ID of the container whose /etc/hostname, /etc/hosts or
// /etc/resolv.conf the mount table at path binds, or "".
func containerIDFromMountinfo(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		// mountinfo: id parent major:minor root mountpoint options ... (proc(5))
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		switch fields[4] {
		case "/etc/hostname", "/etc/hosts", "/etc/resolv.conf":
			if m := containerIDPattern.FindStringSubmatch(fields[3]); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// switchStepFor is the step for one installation: editionSwitchStep with the token or
// connect note while the download has no credential. When that is because the connect state
// is there but cannot be used (open to others, an unknown schema), it names that state too:
// `license connect start` would meet the same refusal, and main surfaced it with its path.
func switchStepFor(kind, dataDir string) api.EditionSwitchDTO {
	needsToken := downloadTokenNeeded(dataDir)
	if usesEntitledPackageChannel(kind) {
		needsToken = !isConnected(dataDir)
	}
	if kind == installUnknown {
		return unknownInstallStep(dataDir, runningBinaryOwnership().Unknown)
	}
	s := editionSwitchStep(kind, needsToken)
	if needsToken && s.Command != "" {
		if _, err := readConnectState(connectDir(dataDir)); errors.Is(err, errConnectStateUnsafe) {
			s.Then += " The connected-client state here cannot be used: " + err.Error() + "."
		}
	}
	return s
}

// unknownInstallStep is the step when this process could not ask the package manager who owns
// its binary (the engine confined by SELinux may not run rpm): the command that asks, as root on
// the server, and prints the step for this installation.
func unknownInstallStep(dataDir, why string) api.EditionSwitchDTO {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/var/lib/olivares"
	}
	return api.EditionSwitchDTO{
		Install: installUnknown,
		Command: "sudo olivares license status --data-dir " + shellQuote(dataDir),
		Then: "This service could not ask the package manager whether a package owns its binary (" + why + "). " +
			"Run the command on the server: it asks, and prints the step for this installation.",
	}
}

func editionSwitchBase(kind string) api.EditionSwitchDTO {
	s := api.EditionSwitchDTO{Install: kind}
	switch kind {
	case installContainer:
		// One command that runs as written however the container was started, from any folder:
		// `docker exec` names the container, where `docker compose exec` needs the Compose file
		// in the folder it runs from and fails on a `docker run` container (CONTAINER-NEXT-STEP).
		ref, read := containerRef()
		s.Command = "docker exec -i -e OLIVARES_UPGRADE_TOKEN " + ref + " olivares upgrade --edition business --yes"
		s.Then = "Then restart the container: docker restart " + ref + "."
		if !read {
			s.Then += " " + ref + " is the container's name in the documented docker run and Compose files; if yours has another, use that name or the ID that docker ps shows."
		}
		s.Then += " The Olivares AI Business build is kept in the data volume and survives a recreate."
		s.ConsoleAction = true
	case installAppliance:
		s.Command = "sudo systemctl start olivares-edition.service"
		s.Then = "Starts olivares-edition.service to swap the Olivares AI Community package for the Olivares AI Business package through the signed entitled channel and preserve appliance rollback snapshots. Your data directory, configuration and keys stay."
	case installWSL:
		s.Command = `wsl.exe -d Olivares -u root -- sh -c "olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && apt-get install -y olivares-business"`
		s.Then = "Run this in Windows PowerShell to swap the Olivares AI Community package in the Olivares WSL 2 distribution for the Olivares AI Business package. Your data directory, configuration and keys stay."
	case installPackage:
		switch detectPackageManager() {
		case pkgManagerApt:
			s.Command = "sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install -y olivares-business"
			s.Then = "Swaps the Olivares AI Community package for the Olivares AI Business package through the signed entitled apt repository. Your data directory and configuration stay."
		case pkgManagerDnf:
			s.Command = "sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf swap -y olivares olivares-business"
			s.Then = "Swaps the Olivares AI Community package for the Olivares AI Business package through the signed entitled DNF repository. Your data directory and configuration stay."
		default:
			s.Command = "sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition business --target /usr/bin/olivares --data-dir /var/lib/olivares"
			s.Then = "Then restart the service. The package manager no longer describes that file, and a later package upgrade puts the Community build back: run this command again after it."
		}
	case installKubernetes:
		s.Then = "A pod is declarative: roll the Olivares AI Business image through your manifest (docs.olivares.ai/how-to/install-a-license)."
	default:
		s.Install = installBinary
		s.Command = "olivares upgrade --edition business"
		s.Then = "Then restart the service to run the Olivares AI Business build. Your data stays where it is."
		s.ConsoleAction = true
	}
	return s
}

// commercialEdition is the paid edition a live license entitles ("" when it entitles none): the
// one reading of the license (license.Verified.Edition) the display carries. An expired, invalid,
// missing or unknown license entitles nothing, so a Community build with one has no switch to offer.
func commercialEdition(d api.LicenseDisplayInfo) string {
	if d.LicensedEdition == license.EditionCommunity {
		return ""
	}
	return d.LicensedEdition
}

// withEdition names the edition a step moves to: what `license install`, `license status` and the
// console's update status all hand out. Engineer runs the same licensed build, and its step says
// --edition engineer, the name the owner bought. A license for another edition than Business reads
// «the licensed build» where the step says the Business build, so its owner never reads Business.
func withEdition(s api.EditionSwitchDTO, to string) *api.EditionSwitchDTO {
	s.To = to
	if to == license.EditionEngineer {
		s.Command = strings.Replace(s.Command, "--edition business", "--edition engineer", 1)
		s.Then = strings.ReplaceAll(s.Then, "--edition business", "--edition engineer") // a container's Compose form
	}
	if to != license.EditionBusiness {
		s.Then = licensedBuildWords.Replace(s.Then)
	}
	return &s
}

// licensedBuildWords turns editionSwitchBase's Business build/package into the licensed build/package.
var licensedBuildWords = strings.NewReplacer(
	"the Olivares AI Business build", "the licensed build",
	"The Olivares AI Business build", "The licensed build",
	"the Olivares AI Business image", "the licensed image",
	"the Olivares AI Business package", "the licensed package",
	"The Olivares AI Business package", "The licensed package",
)

// licensedEditionSwitch is the switch a license installed on THIS build offers: nil on a
// Business build, and on a license that is not live. status is the lifecycle status the caller
// printed (revocation included), so the step never contradicts it.
func licensedEditionSwitch(lic license.Verified, status license.Status, dataDir string) *api.EditionSwitchDTO {
	if thisEdition.name != "community" {
		return nil
	}
	to := commercialEdition(api.LicenseDisplayInfo{LicensedEdition: lic.Edition(status)})
	if to == "" {
		return nil
	}
	return withEdition(switchStepFor(installKind(), dataDir), to)
}

// editionSwitchNote is the paragraph `license install` prints for a switch.
func editionSwitchNote(s *api.EditionSwitchDTO) string {
	name := "Business"
	switch s.To {
	case license.EditionEngineer:
		name = "Engineer"
	case license.EditionEnterprise:
		name = "Enterprise"
	}
	note := fmt.Sprintf("This license is for Olivares AI %s and this installation runs Olivares AI Community.", name)
	if s.Command != "" {
		note += "\nNext step: " + s.Command
	}
	return note + "\n" + s.Then
}
