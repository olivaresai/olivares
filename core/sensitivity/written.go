// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"iter"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	writtenSecretMinLen     = 8
	writtenSecretMinEntropy = 2.8 // bits per character
	// A value of joined words is still a secret when its characters change between
	// digits, capitals and small letters at least this often, as random ones do.
	writtenSecretMinChange = 0.35
	// From this length on, words do not change as often as every other character, nor hold
	// three numbers without a separator. A short name does: useAuthV2.
	randomKeyMinLen    = 16
	randomKeyMinChange = 0.5
	randomKeyMinRuns   = 3
)

var (
	placeholderRe = regexp.MustCompile(`(?i)example|placeholder|change[_-]?me|your|redact|replace|dummy|insert|x{4}|\*{3}|\.{3}|1234567|abcdef`)
	expansionRe   = regexp.MustCompile(`\$\(|\{\{`)
	// locationRe matches a path and a URL.
	locationRe = regexp.MustCompile(`://|^[a-z]+:/|^(?:~|\.{1,2})?/[\w.-]+/|^[\w.-]+(?:/[\w.-]+)+\.[A-Za-z0-9]{1,5}$`)
	// factRe matches a port or a line number, a date and a version.
	factRe = regexp.MustCompile(`[A-Za-z]:[0-9]{1,5}(?:-[0-9]+)?$|^[0-9]{4}-[0-9]{2}-[0-9]{2}|^v?[0-9]+(?:\.[0-9]+)+`)
	uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

	// referenceRe matches what stands for a secret and is none: a variable, a command, a template, a
	// list, a mark such as <token>, a file, and a value that is encrypted or names its place in a vault.
	referenceRe = regexp.MustCompile(`^(?:\$[A-Za-z_(]|%[A-Za-z_]\w*%|%[a-z(\[{]|<[^<>]*>|\{.*\}|\[.*\]|\x60[^\x60]*\x60|#\{|\\[A-Za-z]|@[\w-]*[./][\w./-]*$|ENC[(\[]|vault:)`)
	// defaultRe matches what stands before the value that a reference gives itself: ${NAME:-value}, the
	// same with = or + or without the colon, and ${name.key:value}, as Spring writes it. ${env:NAME}
	// gives none.
	defaultRe = regexp.MustCompile(`:[-=+]|^[A-Z_][A-Z0-9_]*[-=+]|^[\w.-]*[A-Z_.-][\w.-]*:[-=+]?`)
	// codeRe matches an expression: a bracket after a name, a regular expression, process.env.KEY!
	codeRe = regexp.MustCompile(`^(?:[A-Za-z_][\w.:>?!-]*[()\[\]{}<>|]|/.*[()\[\]{}|]|[a-z]\w*(?:\??\.[A-Za-z_]\w*)+!$)`)
	// callRe matches a value that is an expression as a whole, or one and what follows it: getenv("KEY"),
	// tokens[1].value;
	callRe = regexp.MustCompile(`^[A-Za-z_][\w.]*[(\[<](?:[A-Za-z]{0,2}["']|.*[)\]>][\w.()!]*(?:,?$|;)|$)`)
	// joinRe matches code after the end of a text, as in "token=" + token(), without its spaces.
	joinRe = regexp.MustCompile(`^\+[A-Za-z_][\w.]*(?:[(\[]|(?:\+[A-Za-z_][\w.]*)*\+?$)`)
	// escapeRe matches an escape in a quoted text: \n.
	escapeRe = regexp.MustCompile(`\\[nrt"'\\]`)
	// pairRe matches where another name=value follows in a list of them.
	pairRe = regexp.MustCompile(`,[\w.-]+=`)
	// symbolRe matches a character that neither words nor code have much of.
	symbolRe = regexp.MustCompile(`[!#%^&*~?=\\,;"'<>|\x60]`)

	sensitiveKeyRe = regexp.MustCompile(`(?i)` + sensitiveKey)
	// givenKeyRe matches a key and the first characters of a value that the wide rule takes.
	givenKeyRe = regexp.MustCompile(`(?i)(` + sensitiveKey + `)[^\s"'&;]{4}`)
	lastKeyRe  = regexp.MustCompile(`(?i)` + sensitiveKey + `$`)
	// nextKeyRe matches the key that a line begins with.
	nextKeyRe = regexp.MustCompile(`^[\w.-]+["']?[ \t]*(?:=|:(?:\s|$))`)
	// lineKeyRe matches what may stand on a line before a key that begins it, referenceKeyRe what
	// stands before one that is the name of a reference: ${DB_.
	lineKeyRe      = regexp.MustCompile(`^[ \t]*(?:(?:export|set|ENV|ARG|-)[ \t]+)?[\w.-]*$`)
	referenceKeyRe = regexp.MustCompile(`\$\{[\w.-]*$`)
	// configFileRe matches the files that hold settings and no code.
	configFileRe = regexp.MustCompile(`(?i)(?:^|/)(?:\.env[^/]*|\.(?:npmrc|pypirc)|[^/]+\.(?:env|ya?ml|json[5c]?|toml|ini|properties|cfg|cnf|conf|config|tfvars))$`)

	// nameRe matches words joined as code and configuration join them: process.env.KEY,
	// db-credentials-v2, getToken.
	nameRe = regexp.MustCompile(`^[A-Za-z_][\w-]*(?:[./:+@][\w-]+)*$`)
	// joinedNameRe matches the name of a secret as Kubernetes and the clouds want it: db-credentials-v2.
	joinedNameRe = regexp.MustCompile(`^[a-z0-9]+(?:[-_./:+@][a-z0-9]+)+$`)
	// chosenRe matches words and a number, as people choose passwords.
	chosenRe   = regexp.MustCompile(`^[A-Za-z]+[0-9]{3,}$`)
	randomRe   = regexp.MustCompile(`^(?:[0-9a-fA-F-]{16,}|[A-Z0-9]{16,})$`)
	digitRunRe = regexp.MustCompile(`[0-9]+`)

	// issuedRe matches a key as services issue them, a short prefix and one long part:
	// hf_…, sk_live_…, glpat-….
	issuedRe = regexp.MustCompile(`^[a-z]{2,8}[-_](?:[a-z0-9]{1,8}[-_])?([\w-]{20,})$`)
	// awsSecretKeyRe matches the format of an AWS secret access key, which has no prefix of its
	// own: the name before it says what it is.
	awsSecretKeyRe = regexp.MustCompile(`^[A-Za-z0-9/+]{40}$`)
	// kindRe matches the start of an identifier that names its kind, as ses_… does.
	kindRe = regexp.MustCompile(`^[a-z]{2,8}[-_]`)

	// openAIKeyAloneRe is the catalog's rule for a key that stands alone or after an escape (\n,
	// %3D, \u003d). The end of a longer word, as in task-0193f3a2b4c57d8e9f0a1b2c, is no key.
	openAIKeyAloneRe = regexp.MustCompile(`(^|[^0-9A-Za-z]|\\[nrt]|\\u[0-9A-Fa-f]{4}|%[0-9A-Fa-f]{2})` + openAIKey)

	bearerRe = regexp.MustCompile(`(?i)(bearer\s+)([0-9A-Za-z._~+/=-]{12,})`)
	// userRe matches the user of a URL and the colon after it. A colon inside ${NAME:-default} is
	// part of the user.
	userRe = regexp.MustCompile(`^(?:\$\{[^}]*\}|[^:$]|\$[^:{])*\$?:`)
	// stockPasswordRe matches what stands for a password in an example or a template.
	stockPasswordRe = regexp.MustCompile(`(?i)^(?:<.*>|\{.*\}|%.*%|%[a-z]|\$[a-z_]\w*|\*+|…|pass|passwd|password|pw|pwd|secret|token)$`)
)

// The catalog's wide rules: each one also matches text that names a credential and does not
// give it, or a word that only ends like one. The other rules match a credential's own format.
const (
	ruleOpenAIKey   = "openai-key"
	ruleKeyValue    = "key-value-secret"
	ruleBearer      = "bearer-token"
	ruleURLUserinfo = "url-userinfo"
)

// ClassifyWritten is Classify for a decision that refuses, blocks or holds something. A wide
// rule counts only the matches that give the credential itself, so an ordinary line such as
// password = readPassword(), "bearer authentication" or postgres://app:${DB_PASS}@db is no hit.
// Redaction keeps the wide rules: hiding too much costs a reader nothing.
func ClassifyWritten(text string) []Hit { return classifyWritten(text, false) }

// ClassifyWrittenFile is ClassifyWritten for the text of the file at path. A configuration file holds
// no code, so a value that reads as a call or a variable is the secret itself there.
func ClassifyWrittenFile(path, text string) []Hit {
	return classifyWritten(text, configFileRe.MatchString(path))
}

func classifyWritten(text string, config bool) []Hit {
	var out []Hit
	for _, h := range Classify(text) {
		switch h.Rule {
		case ruleOpenAIKey:
			h.Count = len(openAIKeyAloneRe.FindAllStringIndex(text, -1))
		case ruleKeyValue:
			h.Count = 0
			for range writtenValues(text, config) {
				h.Count++
			}
		case ruleBearer, ruleURLUserinfo:
			h.Count = 0
			for _, m := range wideRules[h.Rule].FindAllStringSubmatch(text, -1) {
				if givesCredential(h.Rule, m[1], m[2], config) {
					h.Count++
				}
			}
		}
		if h.Count > 0 {
			out = append(out, h)
		}
	}
	return out
}

// wideRules are the wide rules of two parts: what introduces the credential, and the credential.
var wideRules = map[string]*regexp.Regexp{
	ruleKeyValue: keyValueSecretRe, ruleBearer: bearerRe, ruleURLUserinfo: urlUserinfoRe,
}

// givesCredential reports whether value, which a wide rule found after before, is a credential.
func givesCredential(rule, before, value string, config bool) bool {
	if rule == ruleURLUserinfo {
		return givesPassword(value)
	}
	return keyOf(before, config).gives(value)
}

// givesPassword reports whether userinfo, the user:password of a URL, gives a password, and not a
// reference, a placeholder or the user's own name, as the sample postgres://postgres:postgres@ has.
func givesPassword(userinfo string) bool {
	user := userRe.FindString(userinfo)
	if user == "" {
		return false
	}
	password := userinfo[len(user):]
	var name strings.Builder
	for text := range literals(strings.TrimSuffix(user, ":")) {
		name.WriteString(text)
	}
	for text, reference := range literals(password) {
		// What stands beside a reference is a password only when it is long enough to be one.
		if reference == "" && text != password && len(text) < writtenSecretMinLen {
			continue
		}
		if text != "" && text != name.String() && !stockPasswordRe.MatchString(text) &&
			!placeholderRe.MatchString(text) && !expansionRe.MatchString(text) {
			return true
		}
	}
	return false
}

// HasWrittenSecret reports whether text gives a secret itself after a sensitive key, as
// API_KEY=<the key> does and password = readPassword() does not.
//
// KeyValueSecret matches both on purpose: hiding too much costs a reader nothing. Refusing
// too much does, because source code and configuration name secrets on ordinary lines. A
// decision that refuses, blocks or drops something asks this function, or ClassifyWritten for
// the whole catalog; redaction keeps the pattern.
//
// It leaves out references, placeholders, paths, names and types, and values published by
// design (a nonce, a salt, a signature). A secret that reads as a name is left out as well,
// such as a password made of words and no number.
func HasWrittenSecret(text string) bool {
	for range writtenValues(text, false) {
		return true
	}
	return false
}

// IsWrittenSecret reports whether value is a secret given after key. key carries its separator
// and the quote that opens the value, when there is one: password: ", API_KEY=.
func IsWrittenSecret(key, value string) bool { return keyOf(key, false).gives(value) }

// writtenValues yields where each secret begins and ends that text gives after a sensitive key.
// config says that text is a configuration file. One text can hold millions of keys and references, so
// the search goes on where the value of a key ends, and the value itself is judged for the keys in it.
func writtenValues(text string, config bool) iter.Seq2[int, int] {
	return func(yield func(from, to int) bool) {
		for at := 0; ; {
			m := givenKeyRe.FindStringSubmatchIndex(text[at:])
			if m == nil {
				return
			}
			start, from := at+m[2], at+m[3]
			k := keyOf(text[start:from], config)
			if rest := text[from:]; k.endsItsLine(rest) || k.isScheme(rest) {
				at = from
				continue
			}
			from, to := k.read(text, start, from)
			if last := lastKeyRe.FindStringIndex(text[from:to]); last != nil {
				to = from + last[0] // {password: x}: what stands after the key is another key
			}
			if k.gives(text[from:to]) && !yield(from, to) {
				return
			}
			at = to
		}
	}
}

// writtenKey is a sensitive key, and what it and its place say of the value after it.
type writtenKey struct {
	name      string // in small letters, with the separator
	quote     string // what opens the value, if a quote does
	password  bool   // people choose passwords, and they choose words
	assigned  bool   // API_KEY=, which an environment takes with what follows as it is
	config    bool   // in a configuration file
	line      bool   // the value is all that its line has after the key
	isDefault bool   // the key is the name of a reference, and the value its default
	part      bool   // what is judged is the start of the value
}

func keyOf(key string, config bool) writtenKey {
	name := strings.TrimRight(key, `"'`)
	k := writtenKey{name: strings.ToLower(name), quote: key[len(name):], config: config}
	k.password = hasAnyPrefix(k.name, "pass", "pwd")
	k.assigned = strings.HasSuffix(name, "=") && name == strings.ToUpper(name)
	return k
}

// endsItsLine reports whether the line ends after the key and the next one, where rest begins, has a
// key of its own: auth: over password: x, or API_KEY= with nothing after it.
func (k writtenKey) endsItsLine(rest string) bool {
	if k.quote != "" || !strings.Contains(k.name, "\n") {
		return false
	}
	next := nextKeyRe.FindString(rest)
	return next != "" && strings.Contains(next, "=") == strings.Contains(k.name, "=")
}

// isScheme reports whether k, before rest, is the scheme of an address, as in otpauth://totp/x?secret=…:
// what the address gives has a key of its own there.
func (k writtenKey) isScheme(rest string) bool {
	return strings.HasSuffix(k.name, "auth:") && k.quote == "" && strings.HasPrefix(rest, "//")
}

// read returns where the value of k begins and ends, which stands at text[from:]. The wide rule ends a
// value at a quote, & and ;, and a password can have them where the place of the key says how far it goes.
func (k *writtenKey) read(text string, start, from int) (int, int) {
	const blank, wide, longestName = " \t\n\f\r", `"'&;`, 128
	next := func(at int, chars string) int { return at + indexOrEnd(text[at:], blank+chars) }
	before := text[max(0, start-longestName):start]
	line := strings.LastIndexByte(before, '\n') + 1
	var to int
	switch {
	case referenceKeyRe.MatchString(before): // ${DB_PASSWORD:-value}
		k.isDefault = true
		if strings.IndexByte("-=+", text[from]) >= 0 {
			from++
		}
		to = next(from, `"'}`)
	case k.quote != "":
		to = next(from, k.quote)
		for text[to-1] == '\\' && strings.HasPrefix(text[to:], k.quote) { // \" is part of it
			to = next(to+1, k.quote)
		}
		if !strings.HasPrefix(text[to:], k.quote) {
			to = next(from, wide)
		}
	default:
		to = next(from, wide)
		if (line > 0 || start <= longestName) && lineKeyRe.MatchString(before[line:]) {
			end := next(to, "")
			k.line = (end == len(text) || text[end] == '\n' || text[end] == '\r') && text[end-1] != ',' && text[end-1] != ';'
			if k.line || k.assigned || k.config {
				to = end
			}
		}
	}
	if open := strings.LastIndex(text[from:to], "${"); open >= 0 {
		// ${NAME:- value}, ${NAME:-'value'}: the default stands after a blank or a quote.
		reference := text[from+open+2 : to]
		if sign := defaultRe.FindStringIndex(reference); sign != nil && sign[1] == len(reference) {
			to = len(text) - len(strings.TrimLeft(text[to:], " \t\"'"))
			to = next(to, `"'}`)
		}
	}
	return from, to
}

// indexOrEnd returns where the first of chars stands in s, or the end of s.
func indexOrEnd(s, chars string) int {
	if i := strings.IndexAny(s, chars); i >= 0 {
		return i
	}
	return len(s)
}

// gives reports whether value, which stands after k, gives a secret itself. The name of a reference can
// be a sensitive key too, and says what its default is: auth: ${DB_PASSWORD:-value}.
func (k writtenKey) gives(value string) bool {
	for text, reference := range literals(value) {
		if k.finds(text, reference != "") {
			return true
		}
		if reference == "" {
			continue
		}
		if key := sensitiveKeyRe.FindString(strings.TrimRight(reference, ":-=+") + ":"); key != "" {
			if own := keyOf(key, k.config); own.finds(text, true) {
				return true
			}
		}
	}
	return false
}

// finds reports whether text, which stands after k and holds no reference, gives a secret itself. What
// follows another sensitive key, as in Auth=Sql,Password=x, is judged by that one, which k becomes.
func (k *writtenKey) finds(text string, isDefault bool) bool {
	for {
		own, next := text, sensitiveKeyRe.FindStringIndex(text)
		if next != nil {
			own = text[:next[0]]
		}
		// A secret can hold a quote, & and ;, and something else can follow it after one of them.
		last := -1
		for _, stop := range [...]string{"", k.quote, `"'&;`} {
			end := indexOrEnd(own, stop)
			k.part = end < len(text)
			if end != last && k.isSecret(own[:end], isDefault || k.isDefault) {
				return true
			}
			last = end
		}
		if next == nil {
			return false
		}
		*k, text = keyOf(text[next[0]:next[1]], k.config), text[next[1]:]
	}
}

// literals yields what value gives itself: the text outside its references, and the default of each one,
// with what stands before it in the reference. The text after a reference may be joined to it by a
// separator. A loop, because one text can hold millions of references.
func literals(value string) iter.Seq2[string, string] {
	return func(yield func(text, reference string) bool) {
		text, rest, more := strings.Cut(value, "${")
		if !yield(text, "") {
			return
		}
		for more {
			var reference string
			reference, rest, _ = strings.Cut(rest, "}")
			for part := range strings.SplitSeq(reference, "${") { // a default may hold another reference
				if sign := defaultRe.FindStringIndex(part); sign != nil && !yield(strings.Trim(part[sign[1]:], " \t\"'"), part[:sign[1]]) {
					return
				}
			}
			text, rest, more = strings.Cut(rest, "${")
			if !yield(strings.TrimLeft(text, "-_./:+@"), "") {
				return
			}
		}
	}
}

// isSecret reports whether value, which holds no reference, is the secret that k names. isDefault says
// that it is the default of a reference.
func (k writtenKey) isSecret(value string, isDefault bool) bool {
	if value == "" || hasAnyPrefix(k.name, "nonce", "salt", "signature") {
		return false // nothing is given, or it is published beside what it protects
	}
	assigned := k.assigned && k.quote == ""
	mayBeCode := k.quote == "" && !k.config && !isDefault
	switch {
	case referenceRe.MatchString(value), isDefault && value[0] == '?',
		k.quote != "" && joinRe.MatchString(value) && !awsSecretKeyRe.MatchString(value):
		return false // a reference, the message of ${NAME:?message}, or code after a text
	case !assigned && strings.IndexByte("{[`#\\", value[0]) >= 0, !assigned && k.quote == "" && value[0] == '*':
		return false // a list, a command, a comment, an alias of YAML
	case mayBeCode && !assigned && strings.IndexByte("(@!%<", value[0]) >= 0:
		return false // an expression
	case mayBeCode && (assigned || k.line) && callRe.MatchString(value):
		return false
	case k.isScheme(value):
		return false
	}
	if k.quote == "" {
		if escape := escapeRe.FindStringIndex(value); escape != nil {
			value = value[:escape[0]] // the text around it is quoted
		}
		value = strings.TrimRight(value, ",.):]}>`|")
		if mayBeCode && (k.part || !assigned && !k.line) && codeRe.MatchString(value) {
			return false
		}
	}
	if pair := pairRe.FindStringIndex(value); pair != nil {
		value = value[:pair[0]]
	}
	if hasAnyPrefix(k.name, "access_key", "access-key", "accesskey") && awsSecretKeyRe.MatchString(value) {
		return true
	}
	if utf8.RuneCountInString(value) < writtenSecretMinLen || !strings.ContainsFunc(value, isLetter) || entropy(value) < writtenSecretMinEntropy {
		return false
	}
	if !strings.ContainsAny(value, "0123456789") && !readsAsIssued(value) && (mayBeCode && !assigned || !readsAsNoise(value)) {
		return false
	}
	if placeholderRe.MatchString(value) || expansionRe.MatchString(value) ||
		locationRe.MatchString(value) || factRe.MatchString(value) ||
		strings.HasPrefix(k.name, "session") && uuidRe.MatchString(value) ||
		hasAnyPrefix(k.name, "session_id", "session-id", "sessionid") && kindRe.MatchString(value) {
		return false
	}
	// A name is a variable, a type or the name of a secret, except where its place says that it is the
	// value: API_KEY=, a quoted password, a default, a configuration file.
	switch {
	case !readsAsName(value), assigned, k.password && !mayBeCode:
		return true
	case isDefault, k.config, k.assigned:
		return !joinedNameRe.MatchString(value)
	}
	return k.password && chosenRe.MatchString(value)
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}

func isLetter(r rune) bool { return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' }

// readsAsName reports whether value is made of joined words rather than random characters.
func readsAsName(value string) bool {
	if !nameRe.MatchString(value) || randomRe.MatchString(value) || readsAsIssued(value) {
		return false
	}
	runs, change := len(digitRunRe.FindAllString(value, randomKeyMinRuns)), changeRate(value)
	if len(value) >= randomKeyMinLen &&
		(change >= randomKeyMinChange || runs == randomKeyMinRuns && !strings.ContainsAny(value, "-_./:+@")) {
		return false
	}
	return runs < 2 || change < writtenSecretMinChange
}

// readsAsIssued reports whether value is a prefix and random characters after it.
func readsAsIssued(value string) bool {
	m := issuedRe.FindStringSubmatch(value)
	return m != nil && (randomRe.MatchString(m[1]) || changeRate(m[1]) >= writtenSecretMinChange)
}

// readsAsNoise reports whether value mixes capitals, small letters and symbols as words do not.
func readsAsNoise(value string) bool {
	return strings.ContainsFunc(value, unicode.IsUpper) && strings.ContainsFunc(value, unicode.IsLower) &&
		len(symbolRe.FindAllStringIndex(value, 3)) == 3
}

// changeRate is how often, from 0 to 1, a letter or digit of value is of another kind
// (digit, capital, small letter) than the one before it.
func changeRate(value string) float64 {
	const none, digit, upper, lower = 0, 1, 2, 3
	last, pairs, changes := none, 0, 0
	for _, r := range value {
		var kind int
		switch {
		case r >= '0' && r <= '9':
			kind = digit
		case r >= 'A' && r <= 'Z':
			kind = upper
		case r >= 'a' && r <= 'z':
			kind = lower
		default:
			continue
		}
		if last != none {
			pairs++
			if kind != last {
				changes++
			}
		}
		last = kind
	}
	if pairs == 0 {
		return 0
	}
	return float64(changes) / float64(pairs)
}

// entropy is the Shannon entropy of value in bits per character.
func entropy(value string) float64 {
	counts := map[rune]int{}
	total := 0
	for _, r := range value {
		counts[r]++
		total++
	}
	var bits float64
	for _, n := range counts {
		p := float64(n) / float64(total)
		bits -= p * math.Log2(p)
	}
	return bits
}
