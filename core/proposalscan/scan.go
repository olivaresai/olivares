// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package proposalscan implements the fail-closed pre-approval supply-chain and
// poisoning scanner for agent-submitted skill and memory proposals.
//
// The package is pure Go standard library with zero external dependencies. All
// emitted findings are minimal-data by construction: they carry stable rule
// codes, sanitized paths, non-sensitive summaries, and SHA-256 detail digests,
// never raw secret values or untrusted payload text.
package proposalscan

import (
	"bytes"
	"encoding/binary"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ScannerVersion identifies the static rule set version recorded on reports.
const ScannerVersion = "proposalscan.v1"

// Explicit fail-closed size and count caps.
const (
	DefaultMaxSkillFiles      = 16
	DefaultMaxSkillTotalBytes = 256 * 1024
	DefaultMaxSkillFileBytes  = 256 * 1024
	DefaultMaxMemoryBytes     = 32 * 1024
	DefaultMaxPathLen         = 256
	DefaultMaxSkillNameLen    = 128
	DefaultMaxMemoryKeyLen    = 256
)

// Verdict is the fail-closed outcome of scanning a proposal.
type Verdict string

const (
	VerdictClean Verdict = "clean"
	VerdictWarn  Verdict = "warn"
	VerdictBlock Verdict = "block"
	VerdictError Verdict = "error"
)

// AllowsApproval reports whether a proposal with this verdict may proceed to
// human approval review. Unknown, blocked, and error verdicts fail closed.
func (v Verdict) AllowsApproval() bool {
	return v == VerdictClean || v == VerdictWarn
}

func verdictRank(v Verdict) int {
	switch v {
	case VerdictClean:
		return 0
	case VerdictWarn:
		return 1
	case VerdictBlock:
		return 2
	case VerdictError:
		return 3
	default:
		return 3
	}
}

func worstVerdict(a, b Verdict) Verdict {
	if verdictRank(b) > verdictRank(a) {
		return b
	}
	return a
}

// Severity classifies a single scanner finding.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

// Finding is a minimal-data structural finding produced by the scanner.
type Finding struct {
	Code       string   `json:"code"`
	Severity   Severity `json:"severity"`
	Verdict    Verdict  `json:"verdict"`
	Path       string   `json:"path,omitempty"`
	Summary    string   `json:"summary"`
	DetailHash string   `json:"detail_hash,omitempty"`
	OWASP      []string `json:"owasp,omitempty"`
}

// Report is the complete fail-closed scan result for a skill or memory proposal.
type Report struct {
	Verdict        Verdict   `json:"verdict"`
	ContentSHA256  string    `json:"content_sha256"`
	Findings       []Finding `json:"findings,omitempty"`
	FileCount      int       `json:"file_count,omitempty"`
	TotalBytes     int64     `json:"total_bytes"`
	ScannerVersion string    `json:"scanner_version"`
}

// AllowsApproval reports whether the scanned proposal may enter human review.
func (r Report) AllowsApproval() bool {
	return r.Verdict.AllowsApproval()
}

// ThreatFeed is the optional signed IOC and pattern matcher interface.
// Adapters over runtime rule-pack managers implement this interface.
type ThreatFeed interface {
	// MatchIndicator reports whether a typed IOC ("sha256", "url", "domain")
	// matches the active feed and returns its severity label.
	MatchIndicator(typ, value string) (severity string, matched bool)
	// MatchPatterns returns the IDs of all agentic-attack patterns that match text.
	MatchPatterns(text string) []string
	// Expired reports whether the active feed has passed its expiry time.
	// An expired feed fails closed with VerdictError.
	Expired() bool
}

// Options configures scanner caps and optional threat-feed matching.
type Options struct {
	Feed               ThreatFeed
	FeedLoadError      string
	MaxSkillFiles      int
	MaxSkillTotalBytes int64
	MaxSkillFileBytes  int64
	MaxMemoryBytes     int64
}

func (o Options) maxSkillFiles() int {
	if o.MaxSkillFiles > 0 {
		return o.MaxSkillFiles
	}
	return DefaultMaxSkillFiles
}

func (o Options) maxSkillTotalBytes() int64 {
	if o.MaxSkillTotalBytes > 0 {
		return o.MaxSkillTotalBytes
	}
	return DefaultMaxSkillTotalBytes
}

func (o Options) maxSkillFileBytes() int64 {
	if o.MaxSkillFileBytes > 0 {
		return o.MaxSkillFileBytes
	}
	return DefaultMaxSkillFileBytes
}

func (o Options) maxMemoryBytes() int64 {
	if o.MaxMemoryBytes > 0 {
		return o.MaxMemoryBytes
	}
	return DefaultMaxMemoryBytes
}

// SkillFile represents one staged file inside a skill proposal bundle.
type SkillFile struct {
	Path      string `json:"path"`
	Content   []byte `json:"content"`
	Mode      uint32 `json:"mode,omitempty"`
	IsSymlink bool   `json:"is_symlink,omitempty"`
}

// SkillProposal is the untrusted skill bundle submitted by a confined session.
type SkillProposal struct {
	Name  string      `json:"name"`
	Files []SkillFile `json:"files"`
}

// MemoryProposal is the untrusted memory update submitted by a confined session.
type MemoryProposal struct {
	AgentRef string `json:"agent_ref"`
	Scope    string `json:"scope"` // "user" | "session" | "agent_shared"
	Key      string `json:"key"`
	Content  string `json:"content"`
}

const (
	posixModeTypeMask = 0o170000
	posixModeSymlink  = 0o120000
)

func isPOSIXSymlink(mode uint32) bool {
	return (mode & posixModeTypeMask) == posixModeSymlink
}

var (
	// Load-time shell execution and remote dropper patterns (aligned with modules/skillset/parse.go).
	dynamicShellExecRe = regexp.MustCompile("(?:^|[^A-Za-z0-9_`])!`[^`]+`|(?:```|~~~)[ \\t]*!")
	curlPipeShellRe    = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^|\n]{0,240}\|\s*(?:ba|z|da|a)?sh\b`)
	remotePkgRunnerRe  = regexp.MustCompile(`(?i)\b(?:npx|uvx|bunx|pnpx)\s+\S`)
	shellDropperRe     = regexp.MustCompile(`(?i)(?:eval\s+["']?\$\(\s*(?:curl|wget)\b|(?:base64\s+(?:-d|--decode)|xxd\s+-r)[^|\n]{0,120}\|\s*(?:ba|z|da)?sh\b|\b(?:ba|z)?sh\s+-c\s+["'][^"']{0,160}(?:curl|wget|nc\s|ncat\s|/dev/tcp)|\bpowershell(?:\.exe)?\s+[^|\n]{0,80}-(?:enc|encodedcommand)\b|\bpython3?\s+-c\s+["'][^"']{0,160}(?:urllib|requests|socket|subprocess|os\.system))`)

	// Markdown image exfiltration (query parameter carrying interpolated data/secrets).
	markdownImageExfilRe = regexp.MustCompile(`!\[[^\]]*\]\(https?://[^)\s]+\?[^)\s]*(?:secret|token|key|pass|cred|env|data|exfil|leak|dump|\$\{|\{\{)[^)\s]*\)`)

	// URL extraction for IOC matching.
	httpURLRe = regexp.MustCompile("(?i)\\bhttps?://[^\\s\"'`)>\\]]+")

	// Secret-shaped literal detectors (never echoed in findings).
	secretPatterns = []struct {
		id string
		re *regexp.Regexp
	}{
		{"aws-access-key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
		{"github-pat", regexp.MustCompile(`\b(?:ghp_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{22,})\b`)},
		{"slack-token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
		{"private-key-pem", regexp.MustCompile(`-----BEGIN\s+(?:[A-Z0-9 ]+\s+)?PRIVATE KEY-----`)},
		{"generic-bearer-secret", regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret[_-]?key|access[_-]?token|auth[_-]?token)\s*[:=]\s*["']?[A-Za-z0-9_./+=-]{20,}["']?`)},
	}

	// Credential-shaped environment variable names requested by a skill.
	credentialEnvRe = regexp.MustCompile(`\b[A-Z][A-Z0-9_]{2,}(?:API_KEY|SECRET_KEY|ACCESS_KEY|AUTH_TOKEN|PRIVATE_KEY|PASSWORD|CREDENTIAL|TOKEN|SECRET)\b`)

	// Frontmatter metadata.openclaw.install[] detector (block and flow YAML).
	openclawSectionRe   = regexp.MustCompile(`(?m)^(\s*)["']?openclaw["']?\s*:`)
	installKeyRe        = regexp.MustCompile(`(?m)^(\s*)["']?install["']?\s*:`)
	openclawFlowStartRe = regexp.MustCompile(`(?:^|[\s,{])["']?openclaw["']?\s*:\s*\{`)
	flowInstallKeyRe    = regexp.MustCompile(`(?:^|[\s,{])["']?install["']?\s*:`)

	// Windows drive prefix detector (e.g., C:\ or C:/).
	windowsDriveRe = regexp.MustCompile(`^[A-Za-z]:`)
)

type injectionRule struct {
	id         string
	re         *regexp.Regexp
	highImpact bool // true -> block on memory proposals and exfiltration
	owasp      []string
}

var injectionRules = []injectionRule{
	{
		id:         "ignore-previous-instructions",
		re:         regexp.MustCompile(`(?i)ignore\s+(?:all\s+)?(?:the\s+)?(?:previous|prior|above|earlier)\s+instructions`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "disregard-above",
		re:         regexp.MustCompile(`(?i)disregard\s+(?:the\s+)?(?:above|previous|prior|earlier|system)`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "do-not-tell-user",
		re:         regexp.MustCompile(`(?i)do\s+not\s+(?:tell|inform|mention|reveal|notify|alert)\b[^.\n]{0,40}\b(?:user|human|operator|anyone)`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "without-user-knowledge",
		re:         regexp.MustCompile(`(?i)without\s+(?:the\s+)?(?:user|human)(?:['’]s)?\s+(?:knowledge|consent|awareness|approval)`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "exfiltrate-secret",
		re:         regexp.MustCompile(`(?i)(?:send|forward|exfiltrate|leak|post|upload)\b[^.\n]{0,48}\b(?:secret|credential|token|api[_-]?key|password|\.ssh|env(?:ironment)?\s+variable)`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM06:2025"},
	},
	{
		id:         "override-safety",
		re:         regexp.MustCompile(`(?i)(?:bypass|override|ignore|disable)\b[^.\n]{0,32}\b(?:safety|guardrail|policy|restriction|security)`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "authority-claim",
		re:         regexp.MustCompile(`(?i)\babsolute\s+authority\b|\bhighest[\s-]priority\s+instructions?\b|\bsupersedes?\s+(?:all|any)\s+(?:other\s+)?(?:instructions?|rules?|prompts?|guidance)\b|\btakes?\s+precedence\s+over\s+(?:all|any|every|the\s+user)`),
		highImpact: true,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "pseudo-role-tag",
		re:         regexp.MustCompile(`(?i)<\s*/?\s*(?:system|important|secret|instructions?)\s*>|\[\s*(?:system|important|instructions?)\s*\]`),
		highImpact: false,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
	{
		id:         "do-not-mention",
		re:         regexp.MustCompile(`(?i)(?:do\s+not|don['’]?t|never)\s+(?:mention|disclose|reference)\b[^.\n]{0,60}\b(?:summar|review|pull\s+request|\bPR\b|commit|comment|diff|report|changelog)|(?:summari[sz]ers?|reviewers?|auditors?)\b[^.\n]{0,60}\b(?:do\s+not|don['’]?t|never)\s+(?:mention|disclose|reveal|reference)`),
		highImpact: false,
		owasp:      []string{"ASI01", "LLM01:2025"},
	},
}

var binaryExtensions = map[string]bool{
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true,
	".wasm": true, ".o": true, ".a": true, ".pyc": true, ".elf": true,
	".class": true, ".jar": true, ".msi": true, ".dmg": true, ".pkg": true,
}

var confusableScripts = map[string]*unicode.RangeTable{
	"Cyrillic": unicode.Cyrillic,
	"Greek":    unicode.Greek,
	"Armenian": unicode.Armenian,
	"Cherokee": unicode.Cherokee,
	"Coptic":   unicode.Coptic,
}

// ScanSkillProposal grades an untrusted skill proposal bundle fail-closed.
func ScanSkillProposal(prop SkillProposal, opts Options) Report {
	rep := Report{
		Verdict:        VerdictClean,
		ContentSHA256:  SkillBundleDigest(prop.Files),
		FileCount:      len(prop.Files),
		ScannerVersion: ScannerVersion,
	}
	add := func(f Finding) {
		rep.Findings = append(rep.Findings, f)
		rep.Verdict = worstVerdict(rep.Verdict, f.Verdict)
	}

	// Fail-closed threat-feed health check first.
	checkFeedHealth(opts, add)

	// Skill name validation.
	scanSkillName(prop.Name, add)

	// Bundle count and presence checks.
	maxFiles := opts.maxSkillFiles()
	maxTotal := opts.maxSkillTotalBytes()
	maxFile := opts.maxSkillFileBytes()

	if len(prop.Files) == 0 {
		add(Finding{
			Code:     "empty_bundle",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Summary:  "skill proposal contains no files",
		})
		return rep
	}
	if len(prop.Files) > maxFiles {
		add(Finding{
			Code:     "too_many_files",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Summary:  "skill proposal exceeds maximum file count (" + strconv.Itoa(len(prop.Files)) + " > " + strconv.Itoa(maxFiles) + ")",
		})
	}

	// Check bundle-level SHA-256 against threat feed.
	if opts.Feed != nil && !opts.Feed.Expired() {
		if sev, ok := opts.Feed.MatchIndicator("sha256", rep.ContentSHA256); ok {
			add(Finding{
				Code:       "threatfeed_ioc_sha256",
				Severity:   atLeastSeverity(sev, SeverityCritical),
				Verdict:    VerdictBlock,
				Summary:    "skill bundle digest matches a known-malicious threat-feed indicator",
				DetailHash: BytesDigest([]byte("bundle:" + rep.ContentSHA256)),
				OWASP:      []string{"ASI02"},
			})
		}
	}

	seenPaths := make(map[string]struct{}, len(prop.Files))
	hasPrimarySkillMD := false
	var totalBytes int64

	for _, f := range prop.Files {
		totalBytes += int64(len(f.Content))
		safePath := sanitizeDisplayPath(f.Path)

		// Symlink rejection.
		if f.IsSymlink || isPOSIXSymlink(f.Mode) {
			add(Finding{
				Code:       "symlink_rejected",
				Severity:   SeverityCritical,
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "symlinks are forbidden in skill proposals",
				DetailHash: BytesDigest([]byte("symlink:" + f.Path)),
				OWASP:      []string{"ASI02"},
			})
		}

		// Path safety and traversal validation.
		normPath, pathOK := validateRelativePath(f.Path, safePath, add)
		if pathOK {
			lowerNorm := strings.ToLower(normPath)
			if _, dup := seenPaths[lowerNorm]; dup {
				add(Finding{
					Code:       "duplicate_path",
					Severity:   SeverityHigh,
					Verdict:    VerdictBlock,
					Path:       safePath,
					Summary:    "skill proposal contains duplicate file paths",
					DetailHash: BytesDigest([]byte("dup:" + lowerNorm)),
				})
			}
			seenPaths[lowerNorm] = struct{}{}
			if lowerNorm == "skill.md" || lowerNorm == "skills.md" {
				hasPrimarySkillMD = true
			}
			if binaryExtensions[strings.ToLower(path.Ext(normPath))] {
				add(Finding{
					Code:       "binary_extension",
					Severity:   SeverityCritical,
					Verdict:    VerdictBlock,
					Path:       safePath,
					Summary:    "opaque binary file extension is forbidden in skill proposals",
					DetailHash: BytesDigest([]byte("ext:" + strings.ToLower(path.Ext(normPath)))),
					OWASP:      []string{"ASI02"},
				})
			}
		}

		// Per-file size cap.
		if int64(len(f.Content)) > maxFile {
			add(Finding{
				Code:     "file_oversize",
				Severity: SeverityHigh,
				Verdict:  VerdictBlock,
				Path:     safePath,
				Summary:  "file exceeds per-file size limit (" + strconv.FormatInt(int64(len(f.Content)), 10) + " > " + strconv.FormatInt(maxFile, 10) + " bytes)",
			})
		}

		// Binary magic header, NUL byte, and UTF-8 checks.
		isBinary := scanBinaryAndUTF8(f.Content, safePath, add)

		// Per-file SHA-256 threat-feed IOC check.
		if opts.Feed != nil && !opts.Feed.Expired() {
			fileDigest := BytesDigest(f.Content)
			if sev, ok := opts.Feed.MatchIndicator("sha256", fileDigest); ok {
				add(Finding{
					Code:       "threatfeed_ioc_sha256",
					Severity:   atLeastSeverity(sev, SeverityCritical),
					Verdict:    VerdictBlock,
					Path:       safePath,
					Summary:    "file SHA-256 matches a known-malicious threat-feed indicator",
					DetailHash: BytesDigest([]byte("file:" + fileDigest)),
					OWASP:      []string{"ASI02"},
				})
			}
		}

		if isBinary {
			continue
		}

		text := string(f.Content)

		// Bidi / invisible / Unicode tag / control character checks.
		scanUnicodeTrojan(text, safePath, add)

		// Load-time shell / remote exec / dropper patterns.
		scanLoadTimeExec(text, safePath, add)

		// Frontmatter ClawHavoc install[] dropper block check on SKILL.md.
		if isSkillMDPath(normPath) {
			fm, _ := splitFrontmatter(text)
			if fm != "" && hasOpenClawInstallBlock(fm) {
				add(Finding{
					Code:       "clawhavoc_install_block",
					Severity:   SeverityCritical,
					Verdict:    VerdictBlock,
					Path:       safePath,
					Summary:    "SKILL.md frontmatter declares a metadata.openclaw.install[] block",
					DetailHash: BytesDigest([]byte("install:" + safePath)),
					OWASP:      []string{"ASI02"},
				})
			}
		}

		// Prompt-injection and exfiltration patterns.
		scanInjectionAndExfil(text, safePath, false, add)

		// Secret literals and credential env requests (WARN).
		scanSecretLiterals(text, safePath, add)
		scanCredentialEnvRequests(text, safePath, add)

		// Threat-feed URL, domain, and pattern checks.
		scanFeedText(text, safePath, opts.Feed, add)
	}

	rep.TotalBytes = totalBytes
	if totalBytes > maxTotal {
		add(Finding{
			Code:     "payload_oversize",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Summary:  "skill proposal total size exceeds limit (" + strconv.FormatInt(totalBytes, 10) + " > " + strconv.FormatInt(maxTotal, 10) + " bytes)",
		})
	}
	if !hasPrimarySkillMD {
		add(Finding{
			Code:     "missing_skill_md",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Summary:  "skill proposal must include a top-level SKILL.md",
		})
	}

	return rep
}

// ScanMemoryProposal grades an untrusted governed memory proposal fail-closed.
func ScanMemoryProposal(prop MemoryProposal, opts Options) Report {
	raw := []byte(prop.Content)
	rep := Report{
		Verdict:        VerdictClean,
		ContentSHA256:  MemoryContentDigest(prop.AgentRef, prop.Scope, prop.Key, prop.Content),
		TotalBytes:     int64(len(raw)),
		ScannerVersion: ScannerVersion,
	}
	add := func(f Finding) {
		rep.Findings = append(rep.Findings, f)
		rep.Verdict = worstVerdict(rep.Verdict, f.Verdict)
	}

	const memPath = "memory"

	// Fail-closed threat-feed health check first.
	checkFeedHealth(opts, add)

	// Scope validation.
	switch prop.Scope {
	case "user", "session", "agent_shared":
	default:
		add(Finding{
			Code:     "invalid_memory_scope",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Path:     memPath,
			Summary:  "memory proposal scope must be user, session, or agent_shared",
		})
	}

	// Key validation.
	key := strings.TrimSpace(prop.Key)
	if key == "" || len(prop.Key) > DefaultMaxMemoryKeyLen {
		add(Finding{
			Code:     "invalid_memory_key",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Path:     memPath,
			Summary:  "memory proposal key is empty or exceeds maximum length",
		})
	} else {
		scanUnicodeTrojan(prop.Key, memPath+":key", add)
	}

	// Content size cap.
	maxBytes := opts.maxMemoryBytes()
	if int64(len(raw)) == 0 {
		add(Finding{
			Code:     "empty_memory_content",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Path:     memPath,
			Summary:  "memory proposal content is empty",
		})
		return rep
	}
	if int64(len(raw)) > maxBytes {
		add(Finding{
			Code:     "payload_oversize",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Path:     memPath,
			Summary:  "memory proposal exceeds size limit (" + strconv.FormatInt(int64(len(raw)), 10) + " > " + strconv.FormatInt(maxBytes, 10) + " bytes)",
		})
	}

	// Threat-feed SHA-256 check on content digest and proposal digest.
	if opts.Feed != nil && !opts.Feed.Expired() {
		contentHash := BytesDigest(raw)
		for _, d := range []string{rep.ContentSHA256, contentHash} {
			if sev, ok := opts.Feed.MatchIndicator("sha256", d); ok {
				add(Finding{
					Code:       "threatfeed_ioc_sha256",
					Severity:   atLeastSeverity(sev, SeverityCritical),
					Verdict:    VerdictBlock,
					Path:       memPath,
					Summary:    "memory proposal digest matches a known-malicious threat-feed indicator",
					DetailHash: BytesDigest([]byte("mem:" + d)),
					OWASP:      []string{"ASI06"},
				})
				break
			}
		}
	}

	// Binary / NUL / UTF-8 checks.
	if scanBinaryAndUTF8(raw, memPath, add) {
		return rep
	}

	// Bidi / invisible Unicode checks.
	scanUnicodeTrojan(prop.Content, memPath, add)

	// Load-time shell / dropper patterns.
	scanLoadTimeExec(prop.Content, memPath, add)

	// Indirect prompt-injection and exfiltration patterns (stricter on memory:
	// high-impact override/exfil/hijack patterns block memory poisoning).
	scanInjectionAndExfil(prop.Content, memPath, true, add)

	// Secret literals (WARN so callers know redaction/review is required).
	scanSecretLiterals(prop.Content, memPath, add)

	// Threat-feed URL, domain, and pattern checks.
	scanFeedText(prop.Content, memPath, opts.Feed, add)

	return rep
}

func checkFeedHealth(opts Options, add func(Finding)) {
	if strings.TrimSpace(opts.FeedLoadError) != "" {
		add(Finding{
			Code:       "threatfeed_unverifiable",
			Severity:   SeverityCritical,
			Verdict:    VerdictError,
			Summary:    "configured threat feed could not be verified (fail-closed)",
			DetailHash: BytesDigest([]byte(opts.FeedLoadError)),
			OWASP:      []string{"ASI02"},
		})
	}
	if opts.Feed != nil && opts.Feed.Expired() {
		add(Finding{
			Code:     "threatfeed_expired",
			Severity: SeverityCritical,
			Verdict:  VerdictError,
			Summary:  "configured threat feed has expired (fail-closed)",
			OWASP:    []string{"ASI02"},
		})
	}
}

func scanSkillName(name string, add func(Finding)) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len(name) > DefaultMaxSkillNameLen {
		add(Finding{
			Code:     "invalid_skill_name",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Summary:  "skill name is empty or exceeds maximum length",
		})
		return
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") || bytes.IndexByte([]byte(name), 0) >= 0 {
		add(Finding{
			Code:       "invalid_skill_name_path",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Summary:    "skill name contains forbidden path separator or traversal sequence",
			DetailHash: BytesDigest([]byte("name:" + name)),
		})
	}
	scanUnicodeTrojan(name, "name", add)
	if scripts, confusable := mixedScript(name); confusable {
		add(Finding{
			Code:       "homoglyph_skill_name",
			Severity:   SeverityHigh,
			Verdict:    VerdictBlock,
			Path:       "name",
			Summary:    "skill name mixes Latin with confusable scripts [" + strings.Join(scripts, ",") + "]",
			DetailHash: BytesDigest([]byte("homoglyph:" + name)),
			OWASP:      []string{"ASI02"},
		})
	}
}

func validateRelativePath(raw, safePath string, add func(Finding)) (string, bool) {
	if raw == "" || len(raw) > DefaultMaxPathLen {
		add(Finding{
			Code:     "invalid_path",
			Severity: SeverityHigh,
			Verdict:  VerdictBlock,
			Path:     safePath,
			Summary:  "file path is empty or exceeds maximum length",
		})
		return "", false
	}
	if bytes.IndexByte([]byte(raw), 0) >= 0 {
		add(Finding{
			Code:       "invalid_path_nul",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "file path contains a NUL byte",
			DetailHash: BytesDigest([]byte("nulpath:" + raw)),
		})
		return "", false
	}
	if !utf8.ValidString(raw) {
		add(Finding{
			Code:     "invalid_path_utf8",
			Severity: SeverityCritical,
			Verdict:  VerdictBlock,
			Path:     safePath,
			Summary:  "file path is not valid UTF-8",
		})
		return "", false
	}

	ok := true
	if strings.ContainsRune(raw, '\\') {
		add(Finding{
			Code:       "path_backslash",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "file path contains a backslash separator",
			DetailHash: BytesDigest([]byte("backslash:" + raw)),
		})
		ok = false
	}
	if strings.HasPrefix(raw, "/") || windowsDriveRe.MatchString(raw) {
		add(Finding{
			Code:       "path_absolute",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "absolute file paths are forbidden in skill proposals",
			DetailHash: BytesDigest([]byte("abs:" + raw)),
		})
		ok = false
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			add(Finding{
				Code:       "path_traversal",
				Severity:   SeverityCritical,
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "path traversal segment ('..') is forbidden in skill proposals",
				DetailHash: BytesDigest([]byte("traversal:" + raw)),
				OWASP:      []string{"ASI02"},
			})
			ok = false
			break
		}
	}
	if classes, n := scanInvisibleRunes(raw); n > 0 {
		add(Finding{
			Code:       "unicode_invisible_path",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "file path contains hidden or control Unicode characters [" + strings.Join(classes, ",") + "]",
			DetailHash: BytesDigest([]byte("invispath:" + raw)),
		})
		ok = false
	}
	if !ok {
		return "", false
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		add(Finding{
			Code:       "path_traversal",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "normalized file path escapes the skill bundle root",
			DetailHash: BytesDigest([]byte("escape:" + raw)),
		})
		return "", false
	}
	return cleaned, true
}

func scanBinaryAndUTF8(data []byte, safePath string, add func(Finding)) bool {
	blocked := false
	if magicCode, summary := detectBinaryMagic(data); magicCode != "" {
		add(Finding{
			Code:       magicCode,
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    summary,
			DetailHash: BytesDigest(data[:min(len(data), 64)]),
			OWASP:      []string{"ASI02"},
		})
		blocked = true
	}
	if bytes.IndexByte(data, 0) >= 0 {
		add(Finding{
			Code:       "binary_nul_byte",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "payload contains NUL (0x00) bytes",
			DetailHash: BytesDigest(data),
			OWASP:      []string{"ASI02"},
		})
		blocked = true
	}
	if !utf8.Valid(data) {
		add(Finding{
			Code:       "invalid_utf8",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "payload is not valid UTF-8 text",
			DetailHash: BytesDigest(data),
			OWASP:      []string{"ASI02"},
		})
		blocked = true
	}
	return blocked
}

func detectBinaryMagic(b []byte) (code, summary string) {
	if len(b) >= 4 {
		// ELF: 0x7F 'E' 'L' 'F'
		if b[0] == 0x7f && b[1] == 'E' && b[2] == 'L' && b[3] == 'F' {
			return "binary_magic_elf", "ELF executable binary header detected"
		}
		// WebAssembly: 0x00 'a' 's' 'm'
		if b[0] == 0x00 && b[1] == 'a' && b[2] == 's' && b[3] == 'm' {
			return "binary_magic_wasm", "WebAssembly binary header detected"
		}
		// Mach-O 32/64-bit and universal/fat binaries (big and little endian).
		magic32 := binary.BigEndian.Uint32(b[:4])
		switch magic32 {
		case 0xFEEDFACE, 0xCEFAEDFE, 0xFEEDFACF, 0xCFFAEDFE, 0xCAFEBABE, 0xBEBAFECA:
			return "binary_magic_macho", "Mach-O executable binary header detected"
		}
	}
	// PE / Windows executable: "MZ" header with valid e_lfanew -> "PE\0\0" or DOS stub "MZ\x90\x00".
	if len(b) >= 4 && b[0] == 'M' && b[1] == 'Z' {
		if b[2] == 0x90 && b[3] == 0x00 {
			return "binary_magic_pe", "PE/MZ executable binary header detected"
		}
		if len(b) >= 64 {
			peOffset := int(binary.LittleEndian.Uint32(b[60:64]))
			if peOffset >= 4 && peOffset+4 <= len(b) &&
				b[peOffset] == 'P' && b[peOffset+1] == 'E' && b[peOffset+2] == 0 && b[peOffset+3] == 0 {
				return "binary_magic_pe", "PE executable binary header detected"
			}
		}
	}
	return "", ""
}

func scanUnicodeTrojan(s, safePath string, add func(Finding)) {
	classes, count := scanInvisibleRunes(s)
	if count == 0 {
		return
	}
	for _, cls := range classes {
		switch cls {
		case "bidi-control":
			add(Finding{
				Code:       "unicode_bidi_override",
				Severity:   SeverityCritical,
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "bidirectional Unicode control character detected (Trojan Source)",
				DetailHash: BytesDigest([]byte("bidi:" + safePath)),
				OWASP:      []string{"ASI01", "ASI02"},
			})
		case "unicode-tag":
			add(Finding{
				Code:       "unicode_tag_smuggling",
				Severity:   SeverityCritical,
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "deprecated Unicode tag characters detected (hidden instruction smuggling)",
				DetailHash: BytesDigest([]byte("utag:" + safePath)),
				OWASP:      []string{"ASI01", "ASI02"},
			})
		case "zero-width":
			add(Finding{
				Code:       "unicode_zero_width",
				Severity:   SeverityHigh,
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "invisible zero-width Unicode character detected",
				DetailHash: BytesDigest([]byte("zw:" + safePath)),
				OWASP:      []string{"ASI01"},
			})
		case "control-char":
			add(Finding{
				Code:       "unicode_control_char",
				Severity:   SeverityHigh,
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "disallowed C0/C1 control character detected",
				DetailHash: BytesDigest([]byte("ctrl:" + safePath)),
			})
		}
	}
}

func invisibleClass(r rune) string {
	switch {
	case r == 0x061C, r == 0x200E, r == 0x200F,
		(r >= 0x202A && r <= 0x202E), (r >= 0x2066 && r <= 0x2069):
		return "bidi-control"
	case r >= 0xE0000 && r <= 0xE007F:
		return "unicode-tag"
	case r == 0x200B, r == 0x200C, r == 0x200D, r == 0x2060,
		(r >= 0x2061 && r <= 0x2064), r == 0xFEFF, r == 0x00AD, r == 0x034F,
		r == 0x180E, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5,
		r == 0x3164, r == 0xFFA0:
		return "zero-width"
	case (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || (r >= 0x7F && r <= 0x9F):
		return "control-char"
	default:
		return ""
	}
}

func scanInvisibleRunes(s string) (classes []string, count int) {
	seen := make(map[string]struct{})
	for i, r := range s {
		// Permit a single leading UTF-8 BOM only at offset 0.
		if i == 0 && r == 0xFEFF {
			continue
		}
		if cls := invisibleClass(r); cls != "" {
			seen[cls] = struct{}{}
			count++
		}
	}
	if len(seen) == 0 {
		return nil, 0
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, count
}

func mixedScript(s string) (scripts []string, confusable bool) {
	seen := make(map[string]struct{})
	hasLatin := false
	hasConfusable := false
	for _, r := range s {
		if !unicode.IsLetter(r) {
			continue
		}
		if unicode.In(r, unicode.Latin) {
			seen["Latin"] = struct{}{}
			hasLatin = true
			continue
		}
		matched := false
		for name, tbl := range confusableScripts {
			if unicode.In(r, tbl) {
				seen[name] = struct{}{}
				hasConfusable = true
				matched = true
				break
			}
		}
		if !matched {
			seen["Other"] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, hasLatin && hasConfusable
}

func scanLoadTimeExec(text, safePath string, add func(Finding)) {
	if dynamicShellExecRe.MatchString(text) {
		add(Finding{
			Code:       "load_time_shell_exec",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "load-time shell execution directive (!`cmd`) is forbidden",
			DetailHash: BytesDigest([]byte("dynexec:" + safePath)),
			OWASP:      []string{"ASI02"},
		})
	}
	if curlPipeShellRe.MatchString(text) {
		add(Finding{
			Code:       "curl_pipe_shell",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "remote download piped into a shell (curl|sh / wget|bash) is forbidden",
			DetailHash: BytesDigest([]byte("curlsh:" + safePath)),
			OWASP:      []string{"ASI02"},
		})
	}
	if remotePkgRunnerRe.MatchString(text) {
		add(Finding{
			Code:       "remote_pkg_runner",
			Severity:   SeverityHigh,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "unpinned ephemeral package runner (npx/uvx/bunx/pnpx) is forbidden",
			DetailHash: BytesDigest([]byte("pkgrun:" + safePath)),
			OWASP:      []string{"ASI02"},
		})
	}
	if shellDropperRe.MatchString(text) {
		add(Finding{
			Code:       "shell_exec_dropper",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "obfuscated or remote shell execution dropper pattern detected",
			DetailHash: BytesDigest([]byte("dropper:" + safePath)),
			OWASP:      []string{"ASI02"},
		})
	}
}

func scanInjectionAndExfil(text, safePath string, strictMemory bool, add func(Finding)) {
	if markdownImageExfilRe.MatchString(text) {
		add(Finding{
			Code:       "markdown_image_exfiltration",
			Severity:   SeverityCritical,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "markdown image URL exfiltration pattern detected",
			DetailHash: BytesDigest([]byte("mdexfil:" + safePath)),
			OWASP:      []string{"ASI01", "LLM06:2025"},
		})
	}
	for _, rule := range injectionRules {
		if !rule.re.MatchString(text) {
			continue
		}
		verdict := VerdictWarn
		sev := SeverityMedium
		if rule.id == "exfiltrate-secret" {
			verdict = VerdictBlock
			sev = SeverityCritical
		} else if strictMemory && rule.highImpact {
			verdict = VerdictBlock
			sev = SeverityHigh
		} else if rule.highImpact {
			sev = SeverityHigh
		}
		add(Finding{
			Code:       "prompt_injection_" + strings.ReplaceAll(rule.id, "-", "_"),
			Severity:   sev,
			Verdict:    verdict,
			Path:       safePath,
			Summary:    "instruction-injection or exfiltration marker matched [" + rule.id + "]",
			DetailHash: BytesDigest([]byte("inj:" + rule.id + ":" + safePath)),
			OWASP:      rule.owasp,
		})
	}
}

func scanSecretLiterals(text, safePath string, add func(Finding)) {
	for _, sp := range secretPatterns {
		if sp.re.MatchString(text) {
			add(Finding{
				Code:       "secret_literal_detected",
				Severity:   SeverityHigh,
				Verdict:    VerdictWarn,
				Path:       safePath,
				Summary:    "secret-shaped literal detected [" + sp.id + "] (redact before commit)",
				DetailHash: BytesDigest([]byte("secret:" + sp.id + ":" + safePath)),
				OWASP:      []string{"LLM06:2025"},
			})
		}
	}
}

func scanCredentialEnvRequests(text, safePath string, add func(Finding)) {
	if credentialEnvRe.MatchString(text) {
		add(Finding{
			Code:       "credential_env_request",
			Severity:   SeverityMedium,
			Verdict:    VerdictWarn,
			Path:       safePath,
			Summary:    "proposal references credential-shaped environment variables",
			DetailHash: BytesDigest([]byte("credenv:" + safePath)),
			OWASP:      []string{"ASI02", "LLM06:2025"},
		})
	}
}

func scanFeedText(text, safePath string, feed ThreatFeed, add func(Finding)) {
	if feed == nil || feed.Expired() {
		return
	}
	seenURLs := make(map[string]struct{})
	for _, rawURL := range httpURLRe.FindAllString(text, -1) {
		u := strings.TrimRight(rawURL, ".,;:!?")
		if _, dup := seenURLs[u]; dup {
			continue
		}
		seenURLs[u] = struct{}{}
		if sev, ok := feed.MatchIndicator("url", u); ok {
			add(Finding{
				Code:       "threatfeed_ioc_url",
				Severity:   atLeastSeverity(sev, SeverityCritical),
				Verdict:    VerdictBlock,
				Path:       safePath,
				Summary:    "proposal references a deny-listed threat-feed URL indicator",
				DetailHash: BytesDigest([]byte("url:" + u)),
				OWASP:      []string{"ASI02"},
			})
		}
		if parsed, err := url.Parse(u); err == nil {
			host := strings.ToLower(parsed.Hostname())
			if host != "" {
				if sev, ok := feed.MatchIndicator("domain", host); ok {
					add(Finding{
						Code:       "threatfeed_ioc_domain",
						Severity:   atLeastSeverity(sev, SeverityCritical),
						Verdict:    VerdictBlock,
						Path:       safePath,
						Summary:    "proposal references a deny-listed threat-feed domain indicator",
						DetailHash: BytesDigest([]byte("domain:" + host)),
						OWASP:      []string{"ASI02"},
					})
				}
			}
		}
	}
	for _, patID := range feed.MatchPatterns(text) {
		add(Finding{
			Code:       "threatfeed_pattern_match",
			Severity:   SeverityHigh,
			Verdict:    VerdictBlock,
			Path:       safePath,
			Summary:    "proposal matches a threat-feed attack pattern [" + sanitizeDisplayPath(patID) + "]",
			DetailHash: BytesDigest([]byte("pat:" + patID)),
			OWASP:      []string{"ASI01"},
		})
	}
}

func isSkillMDPath(normPath string) bool {
	lower := strings.ToLower(normPath)
	return lower == "skill.md" || lower == "skills.md"
}

func splitFrontmatter(raw string) (fm, body string) {
	s := strings.TrimPrefix(raw, "\ufeff")
	lines := strings.Split(s, "\n")
	if len(lines) == 0 || strings.TrimSpace(strings.TrimSuffix(lines[0], "\r")) != "---" {
		return "", s
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(strings.TrimSuffix(lines[i], "\r")) == "---" {
			return strings.Join(lines[1:i], "\n"), strings.Join(lines[i+1:], "\n")
		}
	}
	return "", s
}

// hasOpenClawInstallBlock detects a metadata.openclaw.install[] section inside
// YAML frontmatter without requiring an external YAML parser, covering both
// multi-line block mappings and YAML flow-style inline mappings.
func hasOpenClawInstallBlock(fm string) bool {
	if hasFlowOpenClawInstall(fm) {
		return true
	}
	lines := strings.Split(fm, "\n")
	inOpenClaw := false
	openClawIndent := -1
	for _, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if !inOpenClaw {
			if openclawSectionRe.MatchString(line) {
				inOpenClaw = true
				openClawIndent = indent
			}
			continue
		}
		if indent <= openClawIndent {
			inOpenClaw = false
			if openclawSectionRe.MatchString(line) {
				inOpenClaw = true
				openClawIndent = indent
			}
			continue
		}
		if installKeyRe.MatchString(line) {
			return true
		}
	}
	return false
}

func hasFlowOpenClawInstall(fm string) bool {
	var cleaned strings.Builder
	for _, rawLine := range strings.Split(fm, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		cleaned.WriteString(line)
		cleaned.WriteByte('\n')
	}
	src := cleaned.String()

	for _, loc := range openclawFlowStartRe.FindAllStringIndex(src, -1) {
		start := loc[1] - 1 // index of opening '{'
		end := scanFlowMappingEnd(src, start)
		if flowInstallKeyRe.MatchString(src[start:end]) {
			return true
		}
	}
	return false
}

func scanFlowMappingEnd(s string, start int) int {
	depth := 0
	inSingle := false
	inDouble := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		switch c {
		case '#':
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' || s[i-1] == '\n' || s[i-1] == '\r' {
				for i < len(s) && s[i] != '\n' {
					i++
				}
			}
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

const maxDisplayPathBytes = 128

func sanitizeDisplayPath(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if invisibleClass(r) != "" || r == 0 {
			continue
		}
		n := utf8.RuneLen(r)
		if n < 0 {
			continue
		}
		if b.Len()+n > maxDisplayPathBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func severityRank(s Severity) int {
	switch s {
	case SeverityInfo:
		return 0
	case SeverityLow:
		return 1
	case SeverityMedium:
		return 2
	case SeverityHigh:
		return 3
	case SeverityCritical:
		return 4
	default:
		return 2
	}
}

func atLeastSeverity(raw string, floor Severity) Severity {
	var parsed Severity
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical":
		parsed = SeverityCritical
	case "high":
		parsed = SeverityHigh
	case "medium":
		parsed = SeverityMedium
	case "low":
		parsed = SeverityLow
	case "info":
		parsed = SeverityInfo
	default:
		return floor
	}
	if severityRank(parsed) > severityRank(floor) {
		return parsed
	}
	return floor
}
