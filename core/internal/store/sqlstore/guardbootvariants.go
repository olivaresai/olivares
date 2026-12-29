// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// guardEditionEntry is the compiled edition graph and receipt histories of one manifest,
// paired with the owned copy of that manifest they were compiled from. The cache keys by
// manifestDigest, which hashes stored SpecSHA256 values rather than every struct field, so
// reflect.DeepEqual against the owned copy verifies an exact match before serving an entry.
type guardEditionEntry struct {
	manifest guardManifest
	boot     *guardBootVariants
}

// guardEditionCache holds the compiled non-admission edition graphs and memoized receipt
// histories a process asks about. Both are pure functions of the manifest derived from the
// binary's registry; nothing read from a database is cached, and entries are released after
// guardAdmissionKeep of inactivity so a long-running process returns the memory once opens stop.
type guardEditionCache struct {
	keep     time.Duration
	mu       sync.Mutex
	byDigest map[[32]byte]guardEditionEntry
	idle     *time.Timer
}

var guardEditionCompiled = &guardEditionCache{keep: guardAdmissionKeep}

func (c *guardEditionCache) get(current guardManifest) (*guardBootVariants, error) {
	digest, err := current.manifestDigest()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	cached, ok := c.byDigest[digest]
	c.touch()
	c.mu.Unlock()
	if ok && reflect.DeepEqual(cached.manifest, current) {
		return cached.boot, nil
	}
	own := current
	own.Specs = cloneGuardSpecs(current.Specs)
	graph, err := buildGuardEditionGraphFor(own)
	if err != nil {
		return nil, err
	}
	entry := guardEditionEntry{manifest: own, boot: &guardBootVariants{
		graph: graph, variantsByEpoch: make(map[int64][]guardBootstrapReceiptVariant),
	}}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cached, ok := c.byDigest[digest]; ok {
		if reflect.DeepEqual(cached.manifest, current) {
			return cached.boot, nil
		}
		return entry.boot, nil
	}
	if c.byDigest == nil {
		c.byDigest = make(map[[32]byte]guardEditionEntry)
	}
	c.byDigest[digest] = entry
	c.touch()
	return entry.boot, nil
}

func (c *guardEditionCache) touch() {
	if c.idle == nil {
		c.idle = time.AfterFunc(c.keep, c.release)
		return
	}
	c.idle.Reset(c.keep)
}

func (c *guardEditionCache) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.byDigest)
}

// guardBootVariants owns the compiled receipt histories of one edition-history
// verification, at boot and in migrations alike: each edition's variants are derived once.
type guardBootVariants struct {
	graph           guardEditionGraph
	variantsByEpoch map[int64][]guardBootstrapReceiptVariant
	baseByEpoch     map[int64][]guardBootstrapReceiptVariant
	// admission walks the post-module graph, which also holds the completed
	// Community predecessors of a Business census.
	admission bool
	// mu guards variantsByEpoch and baseByEpoch for a boot shared by concurrent opens.
	mu sync.Mutex
}

func (b *guardBootVariants) parentEpochs(epoch int64) []int64 {
	if b.admission {
		return guardAdmissionParentEpochs(b.graph, epoch)
	}
	return b.graph.parentEpochs(epoch)
}

func (b *guardBootVariants) edge(from, to int64) (guardManifestEdge, error) {
	if b.admission {
		return guardAdmissionEdge(b.graph, from, to)
	}
	return b.graph.edge(from, to)
}

// variants expands every compiled history of epoch. Only tests call it: booting matches a
// store through guardActualVariantMatcher.forEpoch and never holds the full expansion.
func (b *guardBootVariants) variants(epoch int64) ([]guardBootstrapReceiptVariant, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.derive(epoch)
}

func (b *guardBootVariants) baseVariants(epoch int64, node guardEditionNode) ([]guardBootstrapReceiptVariant, error) {
	b.mu.Lock()
	if b.baseByEpoch != nil {
		if base, ok := b.baseByEpoch[epoch]; ok {
			b.mu.Unlock()
			return base, nil
		}
	}
	b.mu.Unlock()

	base, err := guardBootstrapVariantsAtNode(node)
	if err != nil {
		return nil, err
	}
	for i := range base {
		base[i].Receipts = slices.Clip(base[i].Receipts)
	}
	base = slices.Clip(base)

	b.mu.Lock()
	if b.baseByEpoch == nil {
		b.baseByEpoch = make(map[int64][]guardBootstrapReceiptVariant)
	}
	if cached, ok := b.baseByEpoch[epoch]; ok {
		b.mu.Unlock()
		return cached, nil
	}
	b.baseByEpoch[epoch] = base
	b.mu.Unlock()
	return base, nil
}

const (
	// maxGuardMismatchDiagnosticItems caps both the distinct epoch list and the
	// not-in-history digest list in a mismatch summary so crafted ledgers cannot
	// produce unbounded output.
	maxGuardMismatchDiagnosticItems = 4
	// maxGuardMismatchDiffBytes caps each printed base-variant diff. At 250 bytes,
	// a relation-named digest diff (stored + expected 64-hex digests) fits without
	// cutting either digest while keeping the full refusal under check-cross-edition's
	// 2,000-character log tail (at most two of the six base variants can share actual's
	// cardinality at once).
	maxGuardMismatchDiffBytes = 250
	// maxGuardDiagnosticFieldBytes caps individual stored field values formatted
	// by receiptDifference while leaving every 64-hex digest untruncated.
	maxGuardDiagnosticFieldBytes = 128
)

// truncateGuardDiagnostic bounds s to at most maxBytes bytes on a UTF-8 rune
// boundary, appending "..." (or `..."` when truncation cuts inside an open
// double-quoted value so the printed diagnostic keeps balanced quotes).
func truncateGuardDiagnostic(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes <= 4 {
		return s
	}
	cut := maxBytes - 3
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if strings.Count(s[:cut], `"`)%2 != 0 {
		cut = min(cut, maxBytes-4)
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		if strings.Count(s[:cut], `"`)%2 != 0 {
			return s[:cut] + `..."`
		}
	}
	return s[:cut] + "..."
}

// guardCompletedV7WalkError summarizes a failed tracked-v7 lineage walk with
// the most informative edition's refusal and a count of other refused compiled
// editions, while keeping every cause reachable to errors.Is/errors.As via Unwrap
// without rendering all of them into Error().
type guardCompletedV7WalkError struct {
	summary error
	causes  []error
}

func (e *guardCompletedV7WalkError) Error() string { return e.summary.Error() }

func (e *guardCompletedV7WalkError) Unwrap() []error {
	out := make([]error, 0, 1+len(e.causes))
	out = append(out, e.summary)
	out = append(out, e.causes...)
	return out
}

func formatGuardCompletedV7WalkError(firstAttempt string, otherRefused int, causes []error) error {
	detail := firstAttempt
	if otherRefused > 0 {
		detail = fmt.Sprintf("%s; %d other compiled editions also refused", firstAttempt, otherRefused)
	}
	summary := fmt.Errorf("%w: tracked core v7 has no completed history in the compiled predecessor lineage (%s)",
		ErrGuardManifestNoEdge, detail)
	if len(causes) == 0 {
		return summary
	}
	return &guardCompletedV7WalkError{summary: summary, causes: causes}
}

// selectGuardMismatchDiagnosticEpoch chooses the most informative compiled edition
// to run mismatchDiagnostic against when no compiled edition's receipts matched:
// the newest edition (by node.Manifest.CodeEpoch) whose CodeSHA256 appears in
// actual, or fallbackEpoch when the store holds no digest from this graph.
func (b *guardBootVariants) selectGuardMismatchDiagnosticEpoch(actual []guardReceipt, fallbackEpoch int64) int64 {
	if len(actual) == 0 {
		return fallbackEpoch
	}
	actualDigests := make(map[[32]byte]struct{}, len(actual))
	for i := range actual {
		actualDigests[actual[i].CodeSHA256] = struct{}{}
	}
	bestEpoch := fallbackEpoch
	bestCodeEpoch := int64(-1)
	for _, epoch := range b.graph.epochsDescending() {
		node, ok := b.graph.node(epoch)
		if !ok || node.Manifest.CodeEpoch < 2 {
			continue
		}
		if _, found := actualDigests[node.Manifest.CodeSHA256]; found && node.Manifest.CodeEpoch > bestCodeEpoch {
			bestCodeEpoch = node.Manifest.CodeEpoch
			bestEpoch = epoch
		}
	}
	return bestEpoch
}

// matchActualAsRoot checks whether actual matches any compiled variant rooted at
// epoch within b's already-compiled graph, including the Business AI Terms profile
// bridge when epoch is an older Business node in an admission graph (the one edge
// that guardAdmissionParentEpochs attaches only at g.Current). Used by the tracked-v7
// lineage walks so refused ancestors reuse one compiled graph and one matcher.
//
// KEEP IN SYNC with guardAdmissionParentEpochs (commercial_admission_graph.go):
// TestGuardMatchActualAsRootEqualsClassifyActualWithAITerms enforces parity across
// all profiles of the 255-node Business+AI-terms census.
func (b *guardBootVariants) matchActualAsRoot(
	epoch int64,
	actual []guardReceipt,
	matcher *guardActualVariantMatcher,
) ([]guardBootstrapReceiptVariant, error) {
	matches, err := b.collectMatchingVariants(epoch, actual, matcher.forEpoch)
	if err != nil {
		return nil, err
	}
	if !b.admission || epoch <= 0 || epoch == b.graph.Current {
		return matches, nil
	}
	node, ok := b.graph.node(epoch)
	if !ok || !node.Membership.has(guardDeltaAccessEvidence) {
		return matches, nil
	}
	aiParent := guardBusinessAITermsParent(epoch)
	aiNode, ok := b.graph.node(aiParent)
	if !ok {
		return matches, nil
	}
	edge, err := guardEdgeBetween(aiNode.Manifest, node.Manifest, aiParent, epoch,
		guardDeltaCommercial, guardProfileDeltaTables(aiNode.Manifest, node.Manifest))
	if err != nil {
		return nil, err
	}
	sources, err := matcher.forEpoch(aiParent)
	if err != nil {
		return nil, err
	}
	empty, err := emptyRetainedDigest()
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		if !guardEditionSealEligible(edge, source) {
			continue
		}
		if guardBootstrapReceiptSetDifference(actual, source.Receipts) == "" {
			s := source
			s.State = guardEditionReceiptsPredecessor
			matches = append(matches, s)
		}
		if len(source.Receipts)+1 != len(actual) {
			continue
		}
		seal, sealErr := guardEditionTransitionSeal(edge, 0, empty, source.TerminalReceiptID)
		if sealErr != nil {
			return nil, sealErr
		}
		if _, ok := matcher.actualIDs[seal.ReceiptID]; !ok {
			continue
		}
		sealed := append(append([]guardReceipt(nil), source.Receipts...), seal)
		if guardBootstrapReceiptSetDifference(actual, sealed) == "" {
			matches = append(matches, guardBootstrapReceiptVariant{
				State:             guardEditionReceiptsSealed,
				Receipts:          sealed,
				Path:              source.Path + guardEditionPath(">") + guardEditionPath(strconv.FormatInt(epoch, 10)),
				CompletedV7:       true,
				CompletedV9:       source.CompletedV9 || node.Membership.has(guardDeltaAccessEvidence),
				TerminalReceiptID: seal.ReceiptID,
				Epoch:             epoch,
			})
		}
	}
	return matches, nil
}

// classifyActual finds every compiled variant at epoch (or seal-eligible
// predecessor) whose receipts match actual. When no variant matches, it reports
// a bounded diagnostic (what the store holds and diffs against every base
// variant of epoch) without expanding the full DAG.
func (b *guardBootVariants) classifyActual(epoch int64, actual []guardReceipt) ([]guardBootstrapReceiptVariant, []string, error) {
	matcher := b.newActualMatcher(actual)
	matches, err := b.collectMatchingVariants(epoch, actual, matcher.forEpoch)
	if err != nil {
		return nil, nil, err
	}
	if len(matches) > 0 {
		return matches, nil, nil
	}
	differences, err := b.mismatchDiagnostic(epoch, actual)
	if err != nil {
		return nil, nil, err
	}
	return nil, differences, nil
}

func (b *guardBootVariants) mismatchDiagnostic(epoch int64, actual []guardReceipt) ([]string, error) {
	node, ok := b.graph.node(epoch)
	if !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}

	knownDigests := make(map[[32]byte]struct{}, len(b.graph.nodes))
	for _, n := range b.graph.nodes {
		knownDigests[n.Manifest.CodeSHA256] = struct{}{}
	}
	type censusKey struct {
		epoch   int64
		codeSHA [32]byte
	}
	notInHistorySeen := make(map[censusKey]struct{})
	var notInHistory []censusKey
	notInHistoryCount := 0
	epochSeen := make(map[int64]struct{})
	var actualEpochs []int64
	for i := range actual {
		r := actual[i]
		if _, ok := epochSeen[r.Epoch]; !ok {
			epochSeen[r.Epoch] = struct{}{}
			actualEpochs = append(actualEpochs, r.Epoch)
		}
		if _, known := knownDigests[r.CodeSHA256]; !known {
			notInHistoryCount++
			k := censusKey{epoch: r.Epoch, codeSHA: r.CodeSHA256}
			if _, ok := notInHistorySeen[k]; !ok {
				notInHistorySeen[k] = struct{}{}
				notInHistory = append(notInHistory, k)
			}
		}
	}
	slices.Sort(actualEpochs)
	slices.SortFunc(notInHistory, func(a, b censusKey) int {
		if c := cmp.Compare(a.epoch, b.epoch); c != 0 {
			return c
		}
		return bytes.Compare(a.codeSHA[:], b.codeSHA[:])
	})

	var summary string
	switch {
	case len(actual) == 0:
		summary = "store holds 0 bootstrap receipts"
	case len(notInHistory) > 0:
		parts := make([]string, 0, min(len(notInHistory), maxGuardMismatchDiagnosticItems)+1)
		for i, u := range notInHistory {
			if i >= maxGuardMismatchDiagnosticItems {
				parts = append(parts, fmt.Sprintf("and %d more", len(notInHistory)-maxGuardMismatchDiagnosticItems))
				break
			}
			parts = append(parts, fmt.Sprintf("epoch %d (%s)", u.epoch, hexDigest(u.codeSHA)))
		}
		summary = fmt.Sprintf("store holds %d bootstrap receipt(s); %d not in the history of edition %d: %s",
			len(actual), notInHistoryCount, node.Manifest.CodeEpoch, strings.Join(parts, ", "))
	default:
		epParts := make([]string, 0, min(len(actualEpochs), maxGuardMismatchDiagnosticItems)+1)
		for i, ep := range actualEpochs {
			if i >= maxGuardMismatchDiagnosticItems {
				epParts = append(epParts, fmt.Sprintf("and %d more", len(actualEpochs)-maxGuardMismatchDiagnosticItems))
				break
			}
			epParts = append(epParts, strconv.FormatInt(ep, 10))
		}
		summary = fmt.Sprintf("store holds %d bootstrap receipt(s) at compiled epoch(s) %s",
			len(actual), strings.Join(epParts, ", "))
	}

	curBases, err := b.baseVariants(epoch, node)
	if err != nil {
		return nil, err
	}

	differences := make([]string, 0, len(curBases)+1)
	differences = append(differences, summary)
	for _, v := range curBases {
		diff := guardBootstrapReceiptSetDifference(actual, v.Receipts)
		if diff == "" {
			continue
		}
		differences = append(differences, fmt.Sprintf("%s/path-%d: %s",
			v.State, node.Manifest.CodeEpoch, truncateGuardDiagnostic(diff, maxGuardMismatchDiffBytes)))
	}
	return differences, nil
}

func (b *guardBootVariants) collectMatchingVariants(
	epoch int64,
	actual []guardReceipt,
	fetch func(int64) ([]guardBootstrapReceiptVariant, error),
) ([]guardBootstrapReceiptVariant, error) {
	variants, err := fetch(epoch)
	if err != nil {
		return nil, err
	}
	var matches []guardBootstrapReceiptVariant
	for _, variant := range variants {
		if guardBootstrapReceiptSetDifference(actual, variant.Receipts) == "" {
			matches = append(matches, variant)
		}
	}
	for _, parent := range b.parentEpochs(epoch) {
		edge, eerr := b.edge(parent, epoch)
		if eerr != nil {
			return nil, eerr
		}
		sources, serr := fetch(parent)
		if serr != nil {
			return nil, serr
		}
		for _, source := range sources {
			if !guardEditionSealEligible(edge, source) {
				continue
			}
			if guardBootstrapReceiptSetDifference(actual, source.Receipts) == "" {
				source.State = guardEditionReceiptsPredecessor
				matches = append(matches, source)
			}
		}
	}
	return matches, nil
}

type guardActualVariantMatcher struct {
	boot      *guardBootVariants
	actualIDs map[[32]byte]struct{}
	maxLen    int
	empty     [32]byte
	memo      map[int64][]guardBootstrapReceiptVariant
	// foreign: actual holds a receipt no edition of boot's graph could have written, so no
	// compiled history equals it and forEpoch builds none.
	foreign bool
}

// guardUnknownBootstrapReceipts reports whether actual holds a receipt whose code digest no
// compiled edition of graph carries. Every receipt of every compiled history, the edge seals
// included, carries the digest of a node of the graph, so such a store matches none of them.
func guardUnknownBootstrapReceipts(graph guardEditionGraph, actual []guardReceipt) bool {
	known := guardGraphDigests(graph)
	return slices.ContainsFunc(actual, func(r guardReceipt) bool { return !known[r.CodeSHA256] })
}

// guardBootstrapReceiptsMismatch is the refusal of a ledger that equals no compiled history.
func guardBootstrapReceiptsMismatch(differences []string) error {
	return fmt.Errorf("%w: bootstrap history is not an exact compiled current, predecessor, or transitioned variant (%s)",
		ErrGuardBootstrapReceiptsInvalid, strings.Join(differences, "; "))
}

func (b *guardBootVariants) newActualMatcher(actual []guardReceipt) *guardActualVariantMatcher {
	actualIDs := make(map[[32]byte]struct{}, len(actual))
	for i := range actual {
		actualIDs[actual[i].ReceiptID] = struct{}{}
	}
	return &guardActualVariantMatcher{
		boot:      b,
		actualIDs: actualIDs,
		maxLen:    len(actual),
		memo:      make(map[int64][]guardBootstrapReceiptVariant),
		foreign:   guardUnknownBootstrapReceipts(b.graph, actual),
	}
}

func (m *guardActualVariantMatcher) allPresent(receipts []guardReceipt) bool {
	if len(receipts) > m.maxLen {
		return false
	}
	for i := range receipts {
		if _, ok := m.actualIDs[receipts[i].ReceiptID]; !ok {
			return false
		}
	}
	return true
}

func (m *guardActualVariantMatcher) forEpoch(epoch int64) ([]guardBootstrapReceiptVariant, error) {
	if m.foreign {
		return nil, nil
	}
	m.boot.mu.Lock()
	if cached, ok := m.boot.variantsByEpoch[epoch]; ok {
		m.boot.mu.Unlock()
		return cached, nil
	}
	m.boot.mu.Unlock()

	if len(m.memo) == 0 {
		empty, err := emptyRetainedDigest()
		if err != nil {
			return nil, err
		}
		m.empty = empty
	}
	return m.derive(epoch)
}

func (m *guardActualVariantMatcher) derive(epoch int64) ([]guardBootstrapReceiptVariant, error) {
	if variants, ok := m.memo[epoch]; ok {
		return variants, nil
	}
	node, ok := m.boot.graph.node(epoch)
	if !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}
	base, err := m.boot.baseVariants(epoch, node)
	if err != nil {
		return nil, err
	}
	var variants []guardBootstrapReceiptVariant
	for _, candidate := range base {
		if m.allPresent(candidate.Receipts) {
			variants = append(variants, candidate)
		}
	}
	for _, parent := range m.boot.parentEpochs(epoch) {
		edge, eerr := m.boot.edge(parent, epoch)
		if eerr != nil {
			return nil, eerr
		}
		sources, serr := m.derive(parent)
		if serr != nil {
			return nil, serr
		}
		for _, source := range sources {
			if len(source.Receipts)+1 > m.maxLen || !guardEditionSealEligible(edge, source) {
				continue
			}
			seal, sealErr := guardEditionTransitionSeal(edge, 0, m.empty, source.TerminalReceiptID)
			if sealErr != nil {
				return nil, sealErr
			}
			if _, ok := m.actualIDs[seal.ReceiptID]; !ok {
				continue
			}
			variants = append(variants, guardBootstrapReceiptVariant{
				State:             guardEditionReceiptsSealed,
				Receipts:          append(append([]guardReceipt(nil), source.Receipts...), seal),
				Path:              source.Path + guardEditionPath(">") + guardEditionPath(strconv.FormatInt(epoch, 10)),
				CompletedV7:       true,
				CompletedV9:       source.CompletedV9 || node.Membership.has(guardDeltaAccessEvidence),
				TerminalReceiptID: seal.ReceiptID,
				Epoch:             epoch,
			})
		}
	}
	m.memo[epoch] = variants
	return variants, nil
}

func (b *guardBootVariants) derive(epoch int64) ([]guardBootstrapReceiptVariant, error) {
	if variants, ok := b.variantsByEpoch[epoch]; ok {
		return variants, nil
	}
	graph := b.graph
	node, ok := graph.node(epoch)
	if !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}
	variants, err := guardBootstrapVariantsAtNode(node)
	if err != nil {
		return nil, err
	}
	empty, err := emptyRetainedDigest()
	if err != nil {
		return nil, err
	}
	for _, parent := range b.parentEpochs(epoch) {
		edge, eerr := b.edge(parent, epoch)
		if eerr != nil {
			return nil, eerr
		}
		sources, serr := b.derive(parent)
		if serr != nil {
			return nil, serr
		}
		for _, source := range sources {
			if !guardEditionSealEligible(edge, source) {
				continue
			}
			seal, sealErr := guardEditionTransitionSeal(edge, 0, empty, source.TerminalReceiptID)
			if sealErr != nil {
				return nil, sealErr
			}
			variants = append(variants, guardBootstrapReceiptVariant{
				State:             guardEditionReceiptsSealed,
				Receipts:          append(append([]guardReceipt(nil), source.Receipts...), seal),
				Path:              source.Path + guardEditionPath(">") + guardEditionPath(strconv.FormatInt(epoch, 10)),
				CompletedV7:       true,
				CompletedV9:       source.CompletedV9 || node.Membership.has(guardDeltaAccessEvidence),
				TerminalReceiptID: seal.ReceiptID,
				Epoch:             epoch,
			})
		}
	}
	// The memo is shared: a caller that appends to the variants or to a variant's
	// receipts must copy them, so neither slice keeps spare capacity to write into.
	for i := range variants {
		variants[i].Receipts = slices.Clip(variants[i].Receipts)
	}
	variants = slices.Clip(variants)
	b.variantsByEpoch[epoch] = variants
	return variants, nil
}
