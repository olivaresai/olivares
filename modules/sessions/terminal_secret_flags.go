// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"path"
	"regexp"
	"strings"
)

// A one-letter flag means what its program says: -p is a password for sshpass, a port for
// ssh and "make parents" for mkdir. So the scrubber of a terminal's command line follows
// the program, and hides the value of -p and -P when it does not know the program.

// secretFlags is how a program takes a secret on its command line.
type secretFlags struct {
	separate string // letters whose value is the next word: -p VALUE
	attached string // letters whose value is in the same word: -pVALUE, -p=VALUE
	// user are the letters that take a user with its password, and userSep what stands
	// between the two: a value without it is only a user.
	user, userSep string
	// passWord is set for openssl, whose secrets are written pass:VALUE.
	passWord bool
	// runs is set for a program whose quoted argument is itself a command line.
	runs bool
	// wraps is set for a program that takes a secret and then runs another program.
	wraps bool
	// unknown is set for a program that is in neither list below.
	unknown bool
}

// takesSecret reports whether the flags of the program carry a secret.
func (f secretFlags) takesSecret() bool {
	return f.separate != "" || f.attached != "" || f.user != "" || f.passWord
}

// terminalSecretPrograms are the common programs whose one-letter flags are known: first
// those that take a secret in one, then those that do not.
var terminalSecretPrograms = func() map[string]secretFlags {
	out := map[string]secretFlags{
		"sshpass":    {separate: "p", attached: "p", wraps: true},
		"ssh-keygen": {separate: "NP", attached: "NP"},
		"curl":       {user: "uU", userSep: ":"},
		"lftp":       {user: "u", userSep: ","},
		"ldappasswd": {separate: "was", attached: "was"},
		"openssl":    {separate: "kK", passWord: true}, // -key is another flag, not -k with a value
	}
	for flags, names := range map[secretFlags]string{
		{separate: "p", attached: "p"}:     "mongo mongosh mongodump mongorestore mongoexport mongoimport mongostat mongotop cqlsh rabbitmqadmin twine rdesktop ncftp ncftpget ncftpput hydra useradd usermod",
		{attached: "p"}:                    "mysql mysqldump mysqladmin mysqlimport mysqlshow mysqlcheck mysqlbinlog mysqlslap mysqlsh mariadb mariadb-dump mariadb-admin mariadb-import mariadb-show mariadb-check mariadb-binlog mariadb-slap 7z 7za 7zr 7zz rar unrar", // a -p on its own asks for the password
		{separate: "P", attached: "P"}:     "zip unzip zipcloak sqlcmd bcp mosquitto_pub mosquitto_sub ipmitool",
		{separate: "a", attached: "a"}:     "redis-cli redis-benchmark valkey-cli valkey-benchmark keydb-cli",
		{separate: "w", attached: "w"}:     "ldapsearch ldapadd ldapmodify ldapdelete ldapmodrdn ldapcompare ldapwhoami ldapexop",
		{separate: "AXc", attached: "AXc"}: "snmpget snmpgetnext snmpset snmpwalk snmpbulkget snmpbulkwalk snmptrap snmptable",
		{user: "U", userSep: "%"}:          "smbclient rpcclient smbget net",
	} {
		for _, name := range strings.Fields(names) {
			out[name] = flags
		}
	}
	// Programs whose -p and -P are known to be something else.
	for _, name := range strings.Fields(`[ [[ awk bind cargo cat cc cd chmod chown clang claude codex column
		command compgen complete cp createdb createuser cut declare df diff dig docker docker-compose dropdb du echo
		export fdisk ffmpeg ffprobe find g++ gcc gdb gemini gh git go grep hash helm install ip ip6tables iptables
		java journalctl kill kubectl less local ln lp lpr ls lsof ltrace make man mkdir mkfifo more mosh mount mv nc
		ncat netstat nmap node npm npx olivares opencode patch perf perl pg_basebackup pg_dump pg_dumpall pg_isready
		pg_restore pgbench pgrep pidstat ping pkill pnpm podman podman-compose printf ps psql pwd pwdx rclone read
		readonly rmdir rpm rsync ruby scp screen sed set sftp socat sort ss sshfs strace stat systemctl systemd-run
		tail tar tcpdump tee telnet terraform test tmux tofu top touch traceroute trap tree type typeset umask unshare
		uv uvx vacuumdb virtualenv wget yarn`) {
		out[name] = secretFlags{}
	}
	for _, name := range strings.Fields("ash autossh bash dash eval fish ksh runuser sh ssh su watch zsh") {
		out[name] = secretFlags{runs: true}
	}
	return out
}()

// terminalWrappers run the program that follows them.
var terminalWrappers = func() map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields("doas env exec ionice nice nohup setsid stdbuf sudo time timeout xargs") {
		out[name] = true
	}
	return out
}()

// terminalCurlUserRe is a curl flag word that ends in the user: -u, -sSu, -sSuNAME:PASSWORD.
// Only flags without a value can stand before it.
var terminalCurlUserRe = regexp.MustCompile(`^(-[a-tv-zGIJLNORS#0-9]*[uU])(.*)$`)

// terminalFlagWords are the long flags with one dash that start as -p does (-print,
// -parallel=4). The general rules look at the ones that name a secret.
var terminalFlagWords = func() map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Fields(`package packages page parallel parallelism param params parent partition pass
		passin passout passphrase passwd password path pattern pedantic period pid ping pipe pkg platform plugin plugins
		policy poll pool port ports prefix pretty preview print print0 priority process processor profile progress project
		prompt properties property protocol provider proxy prune pthread publish pull push`) {
		out[word] = true
	}
	return out
}()

// terminalNamingFlags take a free name, which can be that of a program:
// docker run --name mongo -p 27017:27017 mongo.
var terminalNamingFlags = map[string]bool{"--name": true, "--hostname": true, "--network": true, "--net": true, "--network-alias": true, "--link": true}

// terminalCommand follows one simple command of a line, word by word.
type terminalCommand struct {
	named   bool // the program was seen
	program string
	flags   secretFlags
	// next is what the next word is: a secret, a user with its password, or nothing special.
	next terminalNextWord
	// label is set when the next word is only a name that the user gives.
	label bool
}

type terminalNextWord int

const (
	nextPlain terminalNextWord = iota
	nextSecret
	nextMaybeSecret // of an unknown program: a flag there is a flag
	nextUser
)

// hide returns word with its secret replaced, and whether this command had something to
// say about it: when it had not, the general rules apply.
func (c *terminalCommand) hide(word string) (string, bool) {
	was, label := c.next, c.label
	c.next, c.label = nextPlain, terminalNamingFlags[word]
	bare := stripOuterShellQuotes(word)
	switch {
	case was == nextSecret, was == nextMaybeSecret && !strings.HasPrefix(word, "-"): // in quotes, a dash starts a value
		if was == nextSecret && (isTerminalCredentialFlag(word) || isUserFlag(word)) {
			c.next = nextMaybeSecret // -p --password VALUE: the word may be a flag, so its value is hidden too
		}
		return hideTerminalValue(word), true
	case was == nextUser && strings.Contains(bare, c.flags.userSep):
		return hideTerminalValue(word), true
	}
	if strings.HasPrefix(bare, "-") {
		if len(bare) == 1 || bare[1] == '-' {
			return word, false
		}
		hidden, ok := c.hideFlag(bare)
		if hidden == bare {
			return word, ok
		}
		return hidden, ok
	}
	if c.flags.passWord && strings.HasPrefix(bare, "pass:") {
		return "pass:" + hideTerminalValue(bare[len("pass:"):]), true
	}
	if c.flags.runs && bare != word && strings.ContainsAny(bare, " \t") {
		// A header stands in quotes of its own there, which the command line splits.
		return word[:1] + scrubTerminalCommandLine(scrubTokenURLAndHeaders(bare)) + word[len(word)-1:], true
	}
	if !label && !isTerminalAssignment(bare) {
		c.name(path.Base(strings.Trim(bare, "`")))
	}
	return word, false
}

// name reads a word that is not a flag. A known program that comes later in the command
// takes over (sudo -u ana mysql, docker exec db mongosh, sshpass -p … ssh), except from a
// program that takes a secret: there the word is a host, a user or a database.
func (c *terminalCommand) name(name string) {
	if c.flags.takesSecret() && !c.flags.wraps {
		return
	}
	if known, ok := terminalSecretPrograms[name]; ok {
		c.named, c.program, c.flags = true, name, known
		return
	}
	switch {
	case terminalWrappers[name]:
		c.named, c.program, c.flags = false, "", secretFlags{}
	case name == "login" && c.named && c.program != "gh" && !c.flags.runs: // docker login -p, helm registry login -p
		c.flags = secretFlags{separate: "p", attached: "p"}
	case !c.named || c.flags.wraps:
		c.named, c.program, c.flags = true, name, secretFlags{unknown: true}
	}
}

func (c *terminalCommand) hideFlag(word string) (string, bool) {
	letter, value := word[1:2], word[2:]
	switch {
	case c.program == "curl":
		m := terminalCurlUserRe.FindStringSubmatch(word)
		switch {
		case m == nil:
			return word, false
		case m[2] == "":
			c.next = nextUser
			return word, false // the general rules know -u too: USER:PASSWORD
		case strings.Contains(m[2], c.flags.userSep):
			return m[1] + hideTerminalValue(m[2]), true
		}
		return word, false
	case value == "" && strings.Contains(c.flags.separate, letter):
		c.next = nextSecret
		return word, true
	case value != "" && strings.Contains(c.flags.attached, letter):
		return c.hideAttached(word), true
	case value == "" && strings.Contains(c.flags.user, letter):
		c.next = nextUser
		return word, false
	case value != "" && strings.Contains(c.flags.user, letter) && strings.Contains(value, c.flags.userSep):
		return word[:2] + hideTerminalAttached(value), true
	case c.flags.unknown && (letter == "p" || letter == "P"):
		if value == "" {
			c.next = nextMaybeSecret
			return word, true
		}
		long, _, _ := strings.Cut(word[1:], "=")
		long, _, _ = strings.Cut(long, "-")
		if !terminalFlagWords[long] {
			return c.hideAttached(word), true
		}
	}
	return word, false
}

// hideAttached hides what follows the letter of a flag. When the word can also be read as
// a long flag that names a secret (-private-key VALUE), the next word is hidden too.
func (c *terminalCommand) hideAttached(word string) string {
	hidden := word[:2] + hideTerminalAttached(word[2:])
	if hidden != word && isTerminalCredentialFlag(word) {
		c.next = nextMaybeSecret
	}
	return hidden
}

func isTerminalAssignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	return ok && isValidShellAssignName(name)
}

func hideTerminalAttached(value string) string {
	if rest, ok := strings.CutPrefix(value, "="); ok {
		return "=" + hideTerminalValue(rest)
	}
	return hideTerminalValue(value)
}

// hideTerminalValue keeps a value that was hidden already, so a second pass changes nothing.
func hideTerminalValue(value string) string {
	if terminalCleanMarkerRe.MatchString(stripOuterShellQuotes(value)) {
		return value
	}
	return terminalRedactedCLI
}
