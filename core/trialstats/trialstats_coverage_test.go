// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trialstats

import (
	"math"
	"testing"
)

func TestWilson95BoundsAndSymmetry(t *testing.T) {
	cases := []struct {
		name      string
		successes int
		n         int
		wantLo    float64
		wantHi    float64
		exact     bool
	}{
		{name: "negative n yields [0,1]", successes: 0, n: -5, wantLo: 0, wantHi: 1, exact: true},
		{name: "zero n yields [0,1]", successes: 0, n: 0, wantLo: 0, wantHi: 1, exact: true},
		{name: "zero successes clamps lo to 0", successes: 0, n: 10, wantLo: 0, wantHi: 0.2775, exact: false},
		{name: "all successes clamps hi to 1", successes: 10, n: 10, wantLo: 0.7225, wantHi: 1, exact: false},
		{name: "half of 100 symmetric around 0.5", successes: 50, n: 100, wantLo: 0.4038, wantHi: 0.5962, exact: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lo, hi := Wilson95(tc.successes, tc.n)
			if lo < 0 || hi > 1 || lo > hi {
				t.Fatalf("Wilson95(%d,%d) = [%v,%v] out of valid range", tc.successes, tc.n, lo, hi)
			}
			if tc.exact {
				if lo != tc.wantLo || hi != tc.wantHi {
					t.Fatalf("Wilson95(%d,%d) = [%v,%v], want [%v,%v]", tc.successes, tc.n, lo, hi, tc.wantLo, tc.wantHi)
				}
				return
			}
			if math.Abs(lo-tc.wantLo) > 0.002 || math.Abs(hi-tc.wantHi) > 0.002 {
				t.Fatalf("Wilson95(%d,%d) = [%v,%v], want ≈[%v,%v]", tc.successes, tc.n, lo, hi, tc.wantLo, tc.wantHi)
			}
		})
	}

	// Symmetry: Wilson95(k, n) mirrors Wilson95(n-k, n) around 0.5.
	lo1, hi1 := Wilson95(3, 20)
	lo2, hi2 := Wilson95(17, 20)
	if math.Abs(lo1-(1-hi2)) > 1e-12 || math.Abs(hi1-(1-lo2)) > 1e-12 {
		t.Fatalf("asymmetry: (3,20)=[%v,%v] vs (17,20)=[%v,%v]", lo1, hi1, lo2, hi2)
	}
}

func TestTCritical95Branches(t *testing.T) {
	if !math.IsNaN(tCritical95(0)) || !math.IsNaN(tCritical95(-3)) {
		t.Fatal("tCritical95(df<=0) must return NaN")
	}

	cases := []struct {
		df   int
		want float64
	}{
		{1, 12.706},
		{10, 2.228},
		{20, 2.086},
		{30, 2.042},
		{31, 2.021},
		{40, 2.021},
		{41, 2.000},
		{60, 2.000},
		{61, 1.980},
		{120, 1.980},
		{121, Z95},
		{500, Z95},
	}
	for _, tc := range cases {
		if got := tCritical95(tc.df); got != tc.want {
			t.Errorf("tCritical95(%d) = %v, want %v", tc.df, got, tc.want)
		}
	}
}

func TestTIntervalAndMeanIntervalEdgeCases(t *testing.T) {
	for _, empty := range [][]float64{nil, {}, {42}} {
		if _, _, ok := TInterval95(empty); ok {
			t.Errorf("TInterval95(%v) returned ok=true; want false", empty)
		}
		if _, _, _, ok := MeanInterval95(empty); ok {
			t.Errorf("MeanInterval95(%v) returned ok=true; want false", empty)
		}
	}

	// Zero-variance sample yields half=0 and lo==hi==mean.
	mean, lo, hi, ok := MeanInterval95([]float64{5, 5, 5, 5})
	if !ok || mean != 5 || lo != 5 || hi != 5 {
		t.Fatalf("constant sample = (%v, %v, %v, %v), want (5, 5, 5, true)", mean, lo, hi, ok)
	}

	// Negative values are not clamped.
	mean, lo, hi, ok = MeanInterval95([]float64{-20, -10})
	if !ok || mean != -15 || lo >= mean || hi <= mean {
		t.Fatalf("negative sample = (%v, [%v,%v], %v)", mean, lo, hi, ok)
	}
}

func TestPassRateCIAndSummarizeTrialsEdgeCases(t *testing.T) {
	if ci := PassRateCI(1, -1); ci != nil {
		t.Fatalf("PassRateCI(1, -1) = %+v, want nil", ci)
	}
	ci := PassRateCI(4, 10)
	if ci == nil {
		t.Fatal("PassRateCI(4, 10) = nil, want non-nil")
	}
	lo, hi := Wilson95(4, 10)
	if ci.Lo != lo || ci.Hi != hi {
		t.Fatalf("PassRateCI(4, 10) = %+v, want [%v,%v]", ci, lo, hi)
	}

	// Error cases for SummarizeTrials.
	for _, bad := range [][][]bool{
		{},
		{{}},
		{{true, false}, {true, false, true}},
	} {
		if _, err := SummarizeTrials(bad); err == nil {
			t.Errorf("SummarizeTrials(%v) succeeded; want error", bad)
		}
	}

	// Single trial: pass@1 == pass@k == pass^k.
	single, err := SummarizeTrials([][]bool{{true, false, true, true}})
	if err != nil {
		t.Fatalf("SummarizeTrials(single): %v", err)
	}
	if single.PassAt1 != 0.75 || single.PassAtK != 0.75 || single.PassPowK != 0.75 {
		t.Fatalf("single trial = %+v, want all 0.75", single)
	}

	// Multi-trial ordering invariant: pass^k <= pass@1 <= pass@k.
	multi, err := SummarizeTrials([][]bool{
		{true, true, false, false},
		{true, false, true, false},
		{true, true, false, false},
	})
	if err != nil {
		t.Fatalf("SummarizeTrials(multi): %v", err)
	}
	if multi.PassPowK > multi.PassAt1 || multi.PassAt1 > multi.PassAtK {
		t.Fatalf("ordering violated: pass^k=%v pass@1=%v pass@k=%v", multi.PassPowK, multi.PassAt1, multi.PassAtK)
	}
	if multi.PassPowK != 0.25 || multi.PassAt1 != 0.5 || multi.PassAtK != 0.75 {
		t.Fatalf("multi = %+v, want pass^k=0.25 pass@1=0.5 pass@k=0.75", multi)
	}
	for name, pair := range map[string]struct {
		est float64
		ci  *Interval
	}{
		"pass@1": {multi.PassAt1, multi.PassAt1CI},
		"pass@k": {multi.PassAtK, multi.PassAtKCI},
		"pass^k": {multi.PassPowK, multi.PassPowKCI},
	} {
		if pair.ci == nil || pair.ci.Lo > pair.est || pair.ci.Hi < pair.est {
			t.Errorf("%s CI %+v does not contain estimate %v", name, pair.ci, pair.est)
		}
	}
}
