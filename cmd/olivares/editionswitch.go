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
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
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
var isWSLInstall = wslInstall

func wslInstall() bool {
	if _, err := os.Stat("/etc/olivares/wsl-distribution"); err == nil {
		return true
	}
	// Only a WSL kernel holds WSLInterop: everywhere else the look under /proc/sys/fs is not made, so
	// an engine confined by SELinux, which may not search /proc/sys/fs, is not refused at every start.
	if !wslKernel(procVersionFile) {
		return false
	}
	return wslInterop() && isInstalledPackage()
}

// wslInterop reports that the kernel registered Windows interop (WSLInterop under binfmt_misc); a variable so
// a test can see whether it is looked up.
var wslInterop = func() bool {
	_, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop")
	return err == nil
}

// procVersionFile names the running kernel and its build; a variable so a test can stand for a WSL
// kernel or another one.
var procVersionFile = "/proc/version"

// wslKernel reports that the kernel described by file is a Windows Subsystem for Linux kernel, whose
// release Microsoft builds with "microsoft" in its name (for example 6.6.87.2-microsoft-standard-WSL2).
func wslKernel(file string) bool {
	b, err := os.ReadFile(file)
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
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
	// `olivares activate` asks for its activation key and needs no download token or connection.
	if needsToken && s.Command != "" && s.Command != packageSwitchCommand {
		switch {
		case kind == installUnknown:
			// The step is to ask on the server; no download is involved yet.
		case kind == installAppliance:
			s.Then += applianceConnectNote
		case kind == installWSL:
			s.Then += wslConnectNote
		case kind == installPackage && usesEntitledPackageChannel(kind):
			s.Then += packageConnectNote
		case kind == installContainer, kind == installKubernetes:
			// The activation key is the credential: nothing else to fetch.
		default:
			s.Then += tokenNote
		}
		s.ConsoleAction = false
	}
	return s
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

// airgapEnvKey names the fail-closed zero-egress air-gap mode toggle.
const airgapEnvKey = "OLIVARES_AIRGAP"

// isAirgapMode reports whether air-gap mode is enabled in the environment.
func isAirgapMode() bool {
	raw := strings.TrimSpace(osGetenv(airgapEnvKey))
	if raw == "" {
		return false
	}
	on, err := strconv.ParseBool(raw)
	return err == nil && on
}

// airgapEditionSwitchStep returns the offline edition-switch guidance for an air-gapped host.
// It never directs the operator to online licensing endpoints or `olivares license connect start`.
func airgapEditionSwitchStep(kind string) api.EditionSwitchDTO {
	s := api.EditionSwitchDTO{Install: kind}
	switch kind {
	case installAppliance:
		s.Command = "sudo olivares airgap import --bundle <kit.tar.zst> --switch-edition"
		s.Then = "Air-gap mode is active. Import a signed Olivares AI Air-Gap Kit to stage the verified local RPM repository and run olivares-edition.service offline with zero outbound network access. Your data directory, configuration, and keys stay."
	case installWSL:
		s.Command = "wsl.exe -d Olivares -u root -- olivares airgap import --bundle <kit.tar.zst> --switch-edition"
		s.Then = "Air-gap mode is active. Run this in Windows PowerShell with a signed Olivares AI Air-Gap Kit to switch the Olivares WSL 2 distribution offline. Your data directory, configuration, and keys stay."
	case installPackage:
		s.Command = "sudo olivares airgap import --bundle <kit.tar.zst> --switch-edition"
		s.Then = "Air-gap mode is active. Import a signed Olivares AI Air-Gap Kit to verify and install the licensed package offline without contacting licenses.olivares.ai. Your data directory and configuration stay."
	case installContainer, installKubernetes:
		s.Command = "olivares airgap mirror --bundle <kit.tar.zst> --registry <private-registry>"
		s.Then = "Air-gap mode is active. Mirror the signed Olivares AI Air-Gap Kit into your private container registry and deploy the licensed image by digest. Your data volume stays."
	default:
		s.Install = installBinary
		s.Command = "olivares airgap import --bundle <kit.tar.zst> --apply"
		s.Then = "Air-gap mode is active. Import a signed Olivares AI Air-Gap Kit to verify and apply the licensed binary offline, then restart the service. Your data stays where it is."
	}
	return s
}

// switchStepFor is the step for one installation: editionSwitchStep with the token or
// connect note while the download has no credential. When that is because the connect state
// is there but cannot be used (open to others, an unknown schema), it names that state too:
// `license connect start` would meet the same refusal, and main surfaced it with its path.
func switchStepFor(kind, dataDir string) api.EditionSwitchDTO {
	if isAirgapMode() {
		if kind == installUnknown {
			return unknownInstallStep(dataDir, runningBinaryOwnership().Unknown)
		}
		return airgapEditionSwitchStep(kind)
	}
	if s, ok := keyActivationStep(kind, dataDir); ok {
		return s
	}
	needsToken := downloadTokenNeeded(dataDir)
	if usesEntitledPackageChannel(kind) {
		needsToken = !isConnected(dataDir)
	}
	if kind == installUnknown {
		return unknownInstallStep(dataDir, runningBinaryOwnership().Unknown)
	}
	s := editionSwitchStep(kind, needsToken)
	if needsToken && s.Command != "" && s.Command != packageSwitchCommand {
		if _, err := readConnectState(connectDir(dataDir)); errors.Is(err, errConnectStateUnsafe) {
			s.Then += " The connected-client state here cannot be used: " + err.Error() + "."
		}
	}
	return s
}

// packageSwitchCommand is the edition switch of a package host as one command: `olivares activate` installs the
// licensed package through the host's package manager (apt, dnf or zypper), and finishes a stored activation with no
// key. It also takes a server out of a licensed build swapped over the Community package's file.
const packageSwitchCommand = "sudo olivares activate"

// switchRouteActivate is EditionSwitchDTO.Route on a server activated with a key: its step is `olivares activate`,
// which finishes the switch from the activation the server stores, with no key, connection or download token.
const switchRouteActivate = "activate"

// keyActivationStep is the step of a server activated with a key (`olivares activate` or Settings › Edition) whose
// switch to the licensed package has not completed: `olivares activate` again, which finishes it from the stored
// activation, with the reason the last attempt stopped. Where `olivares activate` switches a package (apt, dnf or
// zypper, the Windows WSL 2 distribution, an Olivares AI Server), it is the one step whatever the engine could
// learn about its own install (an engine confined by SELinux cannot ask rpm): the activation recorded how the server
// was installed, and the command, run as root, asks again. A binary, a container and a pod keep their own step, which
// already needs nothing but the activation's credential. ok is false on a server with no key activation: its step is
// the installation's (license file, `license connect`, download token), exactly as before.
func keyActivationStep(kind, dataDir string) (api.EditionSwitchDTO, bool) {
	st, ok, err := activation.ReadRefreshState(dataDir)
	if err != nil || !ok || st == nil {
		return api.EditionSwitchDTO{}, false
	}
	return keyActivationStepFrom(kind, st, activation.ReadEditionSwitchStatus(dataDir))
}

// keyActivationStepFrom is keyActivationStep on the activation and the last switch status the caller holds:
// `olivares activate` builds its own failure from the switch it just ran.
func keyActivationStepFrom(kind string, st *activation.RefreshState, sw *activation.EditionSwitchStatus) (api.EditionSwitchDTO, bool) {
	if kind == installUnknown {
		switch st.Install {
		case installPackage, installWSL, installAppliance:
			kind = st.Install
		}
	}
	s := api.EditionSwitchDTO{Install: kind, Route: switchRouteActivate, Command: packageSwitchCommand}
	switch kind {
	case installPackage, installUnknown:
		// Arch Linux and Alpine have no switcher (it needs apt, dnf or zypper): the license guide's --target
		// command, which the activation's credential lets download, stays their step.
		if detectActivationPackageManager() == "" {
			return api.EditionSwitchDTO{}, false
		}
	case installAppliance:
	case installWSL:
		s.Command = "wsl.exe -d Olivares -u root -- olivares activate"
	default:
		return api.EditionSwitchDTO{}, false
	}
	s.Then = keyActivationThen(st, sw)
	if kind == installWSL {
		s.Then += " Run it in Windows PowerShell."
	}
	return s, true
}

// keyActivationThen says where a key activation's switch stands and what the command does: one sentence for the
// state, the reason the last attempt stopped in words a person can act on (the package manager's own answer after
// it), and that no key is needed. A refusal of the license service is the exception: activating again needs the key.
func keyActivationThen(st *activation.RefreshState, sw *activation.EditionSwitchStatus) string {
	if st.State == activation.StateRefused {
		return "The license service no longer accepts this server's activation. Run the command and enter the activation key to activate this server again."
	}
	then := "This server is activated with a key, and the switch to the Olivares AI Business package has not completed. "
	if sw != nil {
		said := strings.TrimSuffix(strings.TrimSpace(sw.Message), ".")
		switch {
		case sw.Phase == activation.SwitchPhaseChecking || sw.Phase == activation.SwitchPhaseConfiguringChannel ||
			sw.Phase == activation.SwitchPhaseInstalling || sw.Phase == activation.SwitchPhaseRestarting:
			then += "A switch is running now: wait for it to finish, and run the command only if it stops. "
		case sw.Phase != activation.SwitchPhaseFailed:
		case sw.ErrorCode == activation.SwitchErrPaidPackageOlder:
			// The floor's refusal has its own sentence: what the channel offers, and that nothing changed.
			then += said + ". "
		case sw.ErrorCode == activation.SwitchErrNetworkUnreachable:
			then += "The last attempt could not reach the private package repository, or the repository did not answer: check this server's network, proxy and firewall; if they are fine, the repository is down for now and the command works once it answers again. The package manager said: " + said + ". "
		case sw.ErrorCode == activation.SwitchErrSignatureVerificationFailed:
			then += "The last attempt stopped because the package manager could not verify the signature of the private package repository. The package manager said: " + said + ". "
		case sw.ErrorCode == activation.SwitchErrPackageManagerBusy:
			then += "The last attempt found the package manager busy with another operation: wait for it to finish. The package manager said: " + said + ". "
		case said != "":
			then += "The last attempt stopped: " + said + ". "
		}
	}
	if waitsForPaidRelease(sw) {
		return then + "The command finishes the switch from the activation stored on this server once that release is published, and not before: no key is needed. Your data directory and configuration stay."
	}
	return then + "The command finishes the switch from the activation stored on this server: no key is needed. Your data directory and configuration stay."
}

// waitsForPaidRelease reports a switch stopped only because the paid package of this server's version is
// not published yet: nothing the person can run helps before, and the server makes the switch by itself.
func waitsForPaidRelease(sw *activation.EditionSwitchStatus) bool {
	return sw != nil && sw.Phase == activation.SwitchPhaseFailed && sw.ErrorCode == activation.SwitchErrPaidPackageOlder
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
		s.Command = "docker exec -it " + ref + " olivares activate"
		s.Then = "Enter the activation key from your license email: the server in this container restarts by itself on the Olivares AI Business build of the same version, " +
			"kept in the data volume across a restart, a recreate and a pull of a newer image."
		if !read {
			s.Then += " " + ref + " is the container's name in the documented docker run and Compose files; if yours has another, use that name or the ID that docker ps shows."
		}
	case installAppliance:
		s.Command = "sudo systemctl start olivares-edition.service"
		s.Then = "Starts olivares-edition.service to swap the Olivares AI Community package for the Olivares AI Business package through the signed entitled channel and preserve appliance rollback snapshots. Your data directory, configuration and keys stay."
	case installWSL:
		// The same script as the install guide's WSL 2 step: a single-quoted PowerShell string holding no quote
		// of its own, which installs the channel's candidate only when it is not older than the running engine.
		s.Command = `wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'`
		s.Then = "Run this in Windows PowerShell to swap the Olivares AI Community package in the Olivares WSL 2 distribution for the Olivares AI Business package. Your data directory, configuration and keys stay."
	case installPackage:
		switch detectPackageManager() {
		case pkgManagerApt:
			// Installs the channel's candidate only when it is not older than the running engine, as the
			// edition switch does (dpkg --compare-versions), and otherwise changes nothing and says so.
			s.Command = `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && v=$(dpkg-query -W -f='${Version}' olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') && if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install -y olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; false; fi`
			s.Then = "Swaps the Olivares AI Community package for the Olivares AI Business package through the signed entitled apt repository. Your data directory and configuration stay."
		case pkgManagerDnf:
			// The relational request never resolves to a paid package older than the running engine.
			s.Command = `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf swap -y olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)"`
			s.Then = "Swaps the Olivares AI Community package for the Olivares AI Business package through the signed entitled DNF repository. Your data directory and configuration stay."
		default:
			if detectActivationPackageManager() == entitledrepo.ManagerZypper {
				s.Command = packageSwitchCommand
				s.Then = "Asks for your activation key and swaps the Olivares AI Community package for the Olivares AI Business package through the signed entitled zypper repository, at the version of the engine you run or newer. Your data directory and configuration stay."
				break
			}
			// apk and pacman: no licensed package, and a swap of the package's file would last only until the next
			// package update put the Community build back over it, so no command is offered for that file.
			s.Then = "The licensed build is packaged for deb, rpm and zypper systems only. Here it runs from the binary archive: remove the olivares package and install the archive as docs.olivares.ai/how-to/install-a-license describes for a binary install. Your data directory stays."
		}
	case installKubernetes:
		pod, _ := osHostname()
		if strings.TrimSpace(pod) == "" {
			pod = "<pod>"
		}
		s.Command = "kubectl exec -it " + pod + " -- olivares activate"
		s.Then = "Or give the activation key to the server as a Secret (the Helm chart's license.activationKeySecret, or a file named by OLIVARES_ACTIVATION_KEY_FILE). " +
			"The pod runs the Olivares AI Business build of its image's version, kept with the license and its renewal in its volume."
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
