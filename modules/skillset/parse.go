// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const invalidSkillMessage = "This skill has an invalid SKILL.md. Correct the reported name, description, or format before installing it."

// Interpolation matches the two forms Claude Code runs when a skill loads: !`cmd`
// inline or a ```! / ~~~! fence.
var Interpolation = regexp.MustCompile("(?:^|[^A-Za-z0-9_`])!`[^`]+`|(?:```|~~~)[ \\t]*!")

// FileImport matches Claude @file imports while loading rules.
var FileImport = regexp.MustCompile(`(?:^|[\s\p{Z}\x{FEFF}\x{000B}])@\S`)

// PortableName validates kebab-case instruction identifiers.
var PortableName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// Digest returns the lowercase hex SHA-256 of b.
func Digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Printable bounds pack-supplied text that is listed, audited or printed: no
// control characters, at most 120 runes.
func Printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}

func refuseInvalidSkill(detail string) error {
	if len(detail) > 160 {
		detail = detail[:160]
	}
	detail = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, detail)
	return &ImportError{Code: "invalid_skill", Message: invalidSkillMessage, Detail: detail}
}

// Instruction holds the validated frontmatter metadata and extensions parsed from a skill,
// agent, command, or rule markdown document.
type Instruction struct {
	Kind          string
	Name          string
	Directory     string
	Description   string
	License       string
	Compatibility string
	Metadata      map[string]string
	SkillDigest   string
	Extensions    []string
}

// ParseDetectedSkill reads one SKILL.md found in a tool's own folder using the same
// frontmatter validation and digest rules as catalog imports.
func ParseDetectedSkill(dir string, body []byte) (DetectedSkill, error) {
	inst, err := ParseInstruction(dir, body, "")
	return DetectedSkill{Name: inst.Name, Description: inst.Description, Hash: inst.SkillDigest}, err
}

// ParseInstruction parses and validates one instruction markdown document (skill when kind == "").
func ParseInstruction(dir string, b []byte, kind string) (Instruction, error) {
	m := Instruction{Kind: kind, Directory: dir, SkillDigest: Digest(b), Extensions: []string{}}
	if len(b) > MaxSkillBytes || !utf8.Valid(b) || bytes.ContainsRune(b, 0) {
		return m, refuseInvalidSkill("encoding/size")
	}
	lines := strings.Split(string(b), "\n")
	end := -1
	root := &yaml.Node{Kind: yaml.MappingNode}
	if strings.TrimSuffix(lines[0], "\r") == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSuffix(lines[i], "\r") == "---" {
				end = i
				break
			}
		}
		if end < 1 {
			return m, refuseInvalidSkill("frontmatter")
		}
		var err error
		root, err = ParseYAML([]byte(strings.Join(lines[1:end], "\n")))
		if err != nil {
			return m, err
		}
	} else if kind == "" || kind == "agent" {
		return m, refuseInvalidSkill("frontmatter")
	}
	for i := 0; i < len(root.Content); i += 2 {
		k, v := root.Content[i].Value, root.Content[i+1]
		switch k {
		case "name", "description", "license", "compatibility":
			if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
				return m, refuseInvalidSkill(k)
			}
			switch k {
			case "name":
				m.Name = v.Value
			case "description":
				m.Description = v.Value
			case "license":
				m.License = v.Value
			case "compatibility":
				m.Compatibility = v.Value
			}
		case "metadata":
			if v.Kind != yaml.MappingNode {
				return m, refuseInvalidSkill(k)
			}
			m.Metadata = map[string]string{}
			for j := 0; j < len(v.Content); j += 2 {
				if v.Content[j+1].Kind != yaml.ScalarNode || v.Content[j+1].Tag != "!!str" {
					return m, refuseInvalidSkill(k)
				}
				m.Metadata[v.Content[j].Value] = v.Content[j+1].Value
			}
		default:
			m.Extensions = append(m.Extensions, Printable(k))
		}
	}
	if kind == "command" || kind == "rule" {
		if m.Name == "" {
			m.Name = path.Base(dir)
		}
		if m.Description == "" {
			m.Description = path.Base(dir)
		}
	}
	if !PortableName.MatchString(m.Name) || len(m.Name) > 64 || m.Name != path.Base(dir) || strings.TrimSpace(m.Description) == "" || utf8.RuneCountInString(m.Description) > 1024 || utf8.RuneCountInString(m.Compatibility) > 500 {
		return m, refuseInvalidSkill("name/description/compatibility")
	}
	if Interpolation.MatchString(strings.Join(lines[end+1:], "\n")) {
		m.Extensions = append(m.Extensions, "dynamic-command-interpolation")
	}
	if kind == "rule" && FileImport.Match(b) {
		m.Extensions = append(m.Extensions, "file-import")
	}
	return m, nil
}

// ParseYAML decodes one bounded YAML mapping node without aliases or exotic tags.
func ParseYAML(b []byte) (*yaml.Node, error) {
	if len(b) > MaxSkillBytes || !utf8.Valid(b) || bytes.ContainsRune(b, 0) {
		return nil, refuseInvalidSkill("YAML")
	}
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, refuseInvalidSkill("YAML")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, refuseInvalidSkill("multiple YAML documents")
	}
	count := 0
	var check func(*yaml.Node, int) bool
	check = func(n *yaml.Node, depth int) bool {
		count++
		if depth > MaxDepth || count > MaxFiles || n.Kind == yaml.AliasNode || n.Anchor != "" {
			return false
		}
		switch n.Tag {
		case "!!str", "!!map", "!!seq", "!!bool", "!!int", "!!float", "!!null":
		default:
			return false
		}
		if n.Kind == yaml.MappingNode {
			seen := map[string]bool{}
			for i := 0; i < len(n.Content); i += 2 {
				key := n.Content[i]
				if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value == "<<" || seen[key.Value] {
					return false
				}
				seen[key.Value] = true
			}
		}
		for _, child := range n.Content {
			if !check(child, depth+1) {
				return false
			}
		}
		return true
	}
	root := doc.Content[0]
	if !check(root, 0) {
		return nil, refuseInvalidSkill("YAML tags, aliases, duplicate keys or nesting")
	}
	return root, nil
}
