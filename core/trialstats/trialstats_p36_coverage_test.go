// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trialstats

import (
	"math"
	"testing"
)

func p36Approx(got, want, tol float64) bool {
	return math.Abs(got-want) <= tol
}

func TestWilson95EdgeCasesAndSymmetryP36(t *testing.T) {
	if lo, hi := Wilson95(0, -5); lo != 0 || hi != 1 {
		t.Fatalf("Wilson95(0, -5) = [%v, %v], want [0, 1]", lo, hi)
	}

	lo0, hi0 := Wilson95(0, 10)
	if lo0 != 0 || hi0 <= 0 || hi0 >= 1 {
		t.Fatalf("Wilson95(0, 10) = [%v, %v], want lo=0 and 0 < hi < 1", lo0, hi0)
	}

	loAll, hiAll := Wilson95(10, 10)
	if loAll <= 0 || loAll >= 1 || hiAll != 1 {
		t.Fatalf("Wilson95(10, 10) = [%v, %v], want 0 < lo < 1 and hi=1", loAll, hiAll)
	}

	// Symmetry: interval for k/n mirrors interval for (n-k)/n around 0.5.
	loA, hiA := Wilson95(3, 10)
	loB, hiB := Wilson95(7, 10)
	if !p36Approx(loA+hiB, 1, 1e-12) || !p36Approx(hiA+loB, 1, 1e-12) {
		t.Fatalf("Wilson95 symmetry broken: 3/10=[%v,%v] 7/10=[%v,%v]", loA, hiA, loB, hiB)
	}

	// Larger sample size yields a strictly narrower interval at the same proportion.
	loSmall, hiSmall := Wilson95(5, 10)
	loLarge, hiLarge := Wilson95(50, 100)
	if (hiLarge - loLarge) >= (hiSmall - loSmall) {
		t.Fatalf("expected narrower interval for 50/100 (%v) than 5/10 (%v)", hiLarge-loLarge, hiSmall-loSmall)
	}
}

func TestTCritical95AllBranchesP36(t *testing.T) {
	if !math.IsNaN(tCritical95(0)) || !math.IsNaN(tCritical95(-3)) {
		t.Fatal("tCritical95(df<=0) must return NaN")
	}
	exact := []struct {
		df   int
		want float64
	}{
		{1, 12.706},
		{10, 2.228},
		{30, 2.042},
		{31, 2.021},
		{40, 2.021},
		{41, 2.000},
		{60, 2.000},
		{61, 1.980},
		{120, 1.980},
		{121, Z95},
	}
	for _, tc := range exact {
		if got := tCritical95(tc.df); got != tc.want {
			t.Errorf("tCritical95(%d) = %v, want %v", tc.df, got, tc.want)
		}
	}

	prev := tCritical95(1)
	for df := 2; df <= 150; df++ {
		cur := tCritical95(df)
		if cur > prev {
			t.Fatalf("tCritical95(%d) = %v > tCritical95(%d) = %v (must be non-increasing)", df, cur, df-1, prev)
		}
		prev = cur
	}
}

func TestTInterval95AndMeanInterval95EdgeCasesP36(t *testing.T) {
	if m, h, ok := TInterval95(nil); ok || m != 0 || h != 0 {
		t.Fatalf("TInterval95(nil) = (%v, %v, %v), want (0, 0, false)", m, h, ok)
	}
	if m, lo, hi, ok := MeanInterval95([]float64{42}); ok || m != 0 || lo != 0 || hi != 0 {
		t.Fatalf("MeanInterval95(n=1) = (%v, %v, %v, %v), want zeros and false", m, lo, hi, ok)
	}

	// Zero-variance sample has half-width 0 and lo == mean == hi.
	m, lo, hi, ok := MeanInterval95([]float64{5, 5, 5, 5})
	if !ok || m != 5 || lo != 5 || hi != 5 {
		t.Fatalf("MeanInterval95(constant) = (%v, %v, %v, %v), want (5, 5, 5, true)", m, lo, hi, ok)
	}

	// Negative values are not clamped to [0, 1].
	mn, lon, hin, okn := MeanInterval95([]float64{-100, -50, 0})
	if !okn || !p36Approx(mn, -50, 1e-12) || !(lon < mn && mn < hin) {
		t.Fatalf("MeanInterval95(negative) = (%v, %v, %v, %v), want mean=-50 with lo<mean<hi", mn, lon, hin, okn)
	}
}

func TestPassRateCIP36(t *testing.T) {
	if ci := PassRateCI(0, 0); ci != nil {
		t.Fatalf("PassRateCI(0, 0) = %+v, want nil", ci)
	}
	if ci := PassRateCI(1, -2); ci != nil {
		t.Fatalf("PassRateCI(1, -2) = %+v, want nil", ci)
	}
	ci := PassRateCI(6, 10)
	if ci == nil {
		t.Fatal("PassRateCI(6, 10) = nil, want interval")
	}
	lo, hi := Wilson95(6, 10)
	if ci.Lo != lo || ci.Hi != hi {
		t.Fatalf("PassRateCI(6, 10) = %+v, want [%v, %v]", ci, lo, hi)
	}
}

func TestSummarizeTrialsEdgeAndBoundaryCasesP36(t *testing.T) {
	if _, err := SummarizeTrials([][]bool{{}}); err == nil {
		t.Fatal("SummarizeTrials(empty cases) succeeded, want error")
	}
	if _, err := SummarizeTrials([][]bool{{true, false, true}, {true, false}}); err == nil {
		t.Fatal("SummarizeTrials(mismatched lengths) succeeded, want error")
	}

	allPass, err := SummarizeTrials([][]bool{{true, true}, {true, true}})
	if err != nil {
		t.Fatalf("SummarizeTrials(allPass): %v", err)
	}
	if allPass.PassAt1 != 1 || allPass.PassAtK != 1 || allPass.PassPowK != 1 {
		t.Fatalf("allPass rates = %+v, want all 1", allPass)
	}
	if allPass.PassAt1CI == nil || allPass.PassAtKCI == nil || allPass.PassPowKCI == nil || allPass.PassPowKCI.Hi != 1 {
		t.Fatalf("allPass CIs = %+v", allPass)
	}

	allFail, err := SummarizeTrials([][]bool{{false, false}, {false, false}})
	if err != nil {
		t.Fatalf("SummarizeTrials(allFail): %v", err)
	}
	if allFail.PassAt1 != 0 || allFail.PassAtK != 0 || allFail.PassPowK != 0 {
		t.Fatalf("allFail rates = %+v, want all 0", allFail)
	}
	if allFail.PassAt1CI == nil || allFail.PassAt1CI.Lo != 0 {
		t.Fatalf("allFail PassAt1CI = %+v, want Lo=0", allFail.PassAt1CI)
	}

	// Ordering invariant: pass^k <= pass@1 <= pass@k.
	mixed, err := SummarizeTrials([][]bool{
		{true, false, true, false},
		{true, true, false, false},
		{true, false, true, false},
	})
	if err != nil {
		t.Fatalf("SummarizeTrials(mixed): %v", err)
	}
	if !(mixed.PassPowK <= mixed.PassAt1 && mixed.PassAt1 <= mixed.PassAtK) {
		t.Fatalf("ordering violated: pass^k=%v pass@1=%v pass@k=%v", mixed.PassPowK, mixed.PassAt1, mixed.PassAtK)
	}
	if !p36Approx(mixed.PassPowK, 0.25, 1e-12) || !p36Approx(mixed.PassAt1, 0.5, 1e-12) || !p36Approx(mixed.PassAtK, 0.75, 1e-12) {
		t.Fatalf("mixed = %+v, want 0.25 / 0.5 / 0.75", mixed)
	}
}
