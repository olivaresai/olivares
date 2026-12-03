// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"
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

// classifyActual finds every compiled variant at epoch (or seal-eligible
// predecessor) whose receipts match actual. When no variant matches, it falls
// back to the full compiled expansion to report every variant difference.
func (b *guardBootVariants) classifyActual(epoch int64, actual []guardReceipt) ([]guardBootstrapReceiptVariant, []string, error) {
	matcher := b.newActualMatcher(actual)
	matches, err := b.collectMatchingVariants(epoch, actual, matcher.forEpoch)
	if err != nil {
		return nil, nil, err
	}
	if len(matches) > 0 {
		return matches, nil, nil
	}
	// Only expand every combinatorial variant when constructing an invalid-history diagnostic.
	variants, err := b.variants(epoch)
	if err != nil {
		return nil, nil, err
	}
	differences := make([]string, 0, len(variants))
	for _, variant := range variants {
		differences = append(differences, fmt.Sprintf("%s/path-%s: %s",
			variant.State, variant.Path, guardBootstrapReceiptSetDifference(actual, variant.Receipts)))
	}
	for _, parent := range b.parentEpochs(epoch) {
		edge, eerr := b.edge(parent, epoch)
		if eerr != nil {
			return nil, nil, eerr
		}
		sources, serr := b.variants(parent)
		if serr != nil {
			return nil, nil, serr
		}
		for _, source := range sources {
			if !guardEditionSealEligible(edge, source) {
				continue
			}
			differences = append(differences, fmt.Sprintf("predecessor-%d/path-%s: %s",
				parent, source.Path, guardBootstrapReceiptSetDifference(actual, source.Receipts)))
		}
	}
	return nil, differences, nil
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
