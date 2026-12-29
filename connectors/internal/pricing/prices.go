// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pricing

import (
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	genai_prices "github.com/pydantic/genai-prices/packages/go"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

// Embedded list prices (issue). The genai-prices Go package (MIT) compiles the
// pydantic/genai-prices dataset into the binary at release time, so an appliance
// with no network still prices every model the dataset covers, and the numbers are
// maintained upstream instead of in per-connector hand tables. It replaces the hand
// tables as the source of declared list prices; a curated fallback below keeps only
// the rows the dataset does not carry.
//
// datasetAsOf is the release date of the vendored dataset, genai-prices
// datasetVersion — the date every dataset answer is stamped with. A module bump
// moves both; TestDatasetAsOfMatchesLinkedModule fails until it does.
const (
	datasetVersion = "v0.2.5"
	datasetAsOf    = "2026-11-19"
)

// perMTok is the unit the derived rates are expressed in (USD per million
// tokens, the unit providers publish).
const perMTok = 1_000_000

// probeTokens is the volume each tier is probed at: 100,000 tokens, BELOW every
// volume-tier boundary the vendored dataset declares (its lowest tier start is
// 128,000, on Gemini long-context rows). The dataset selects a tier by total
// input tokens, so probing a full million would price tiered models at their
// long-context rate — claude-sonnet-4-5 at $6/MTok instead of its standard $3 —
// and every ordinary request would meter at double list price.
// rate = probeTotal × (perMTok / probeTokens); published rates carry at most a
// few decimals, so the rescale is rounded at ten decimal places to shed float
// noise without touching real data.
const probeTokens = 100_000

// rateScale and ratePrecision implement the rescale above.
const (
	rateScale     = perMTok / probeTokens // exactly 10
	ratePrecision = 10
)

// datasetTime pins conditional dataset prices (e.g. rates that changed on a
// date) to the snapshot the AsOf stamp names, so a lookup is deterministic on
// any appliance clock and the stamp never lies about which tariff was picked.
var datasetTime = time.Date(2026, 9, 25, 0, 0, 0, 0, time.UTC)

// rate derives one tier's per-MTok rate from the probe total.
func rate(total float64) float64 {
	return math.Round(total*rateScale*math.Pow(10, ratePrecision)) / math.Pow(10, ratePrecision)
}

// dataset is the release-embedded calculator, built the first time a price is
// asked for. A NewCalculator failure leaves it nil and For answers not-found, so
// pricing fails open to the operator/fallback paths instead of erroring on the
// metering path. (The library's own package init panics on corrupt embedded data
// before this could matter; that data is compiled in, so a build that reaches
// boot has already passed that point.)
//
// Not at package init: building it takes about 9 MB of heap, and every process of
// the engine binary would pay it, among them the session guard and process init
// each session starts, which never price anything.
var (
	datasetOnce  sync.Once
	datasetCalc  *genai_prices.Calculator
	datasetBuilt atomic.Bool
)

// DatasetBuilt says whether this process has built the dataset yet: it is built the
// first time a price is asked for, so a process that prices nothing never pays for it.
func DatasetBuilt() bool { return datasetBuilt.Load() }

func dataset() *genai_prices.Calculator {
	datasetOnce.Do(func() {
		datasetBuilt.Store(true)
		c, err := genai_prices.NewCalculator()
		if err == nil {
			datasetCalc = c
		}
	})
	return datasetCalc
}

// calculate is the one call For makes into the dataset. It is a variable only so a
// test can make a lookup fail transiently (see TestForRetriesTransientCalculateError).
var calculate = func(request genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
	return dataset().Calculate(request)
}

// lookupAttempts bounds how often each probe's Calculate call runs before For answers
// not-found. The dataset guards each regex match with a 100 ms wall-clock timeout that a
// CPU stall can trip on a model the dataset does carry, so a single errored run says
// nothing about the model. A missing model or provider errors the same way on every run,
// so For does not retry it. ponytail: a stall that outlasts all three runs still answers
// not-found; upgrade when genai-prices offers matching without a wall-clock timeout.
const lookupAttempts = 3

// datasetCorrections holds the prices the linked dataset states otherwise than the
// provider's own page. When the dataset agrees again, the row goes
// (TestDatasetCorrectionsAreStillNeeded).
var datasetCorrections = map[string]map[string]modelprovider.ModelPricing{
	// The dataset has $4/$20 from 2026-08-21; read on 2026-12-28 at
	// developers.openai.com/api/docs/pricing.
	modelprovider.ProviderOpenAI: {"gpt-5.6-sol": gpt56Sol, "gpt-5.6": gpt56Sol},
}

var gpt56Sol = modelprovider.ModelPricing{
	InputPerMTokUSD: 5, OutputPerMTokUSD: 30,
	CacheWritePerMTokUSD: 6.25, CacheReadPerMTokUSD: 0.50,
	Currency: "USD", AsOf: "2026-12-28", Source: modelprovider.PricingList,
}

// curatedFor finds modelID, or the model it is a dated snapshot of, in rows.
func curatedFor(rows map[string]modelprovider.ModelPricing, modelID string) (modelprovider.ModelPricing, bool) {
	if p, ok := rows[modelID]; ok {
		return p, true
	}
	for id, p := range rows {
		if modelprovider.SnapshotDateSuffix(modelID, id) {
			return p, true
		}
	}
	return modelprovider.ModelPricing{}, false
}

// For returns the declared list pricing the embedded dataset carries for one
// provider's model, as USD per million tokens per tier. ok is false when the
// dataset has no such provider/model, or a lookup keeps failing (see lookupAttempts):
// it never guesses a price.
//
// Rates are derived by pricing probeTokens of each tier through the dataset
// calculator (see probeTokens: always the standard tier, never a long-context
// one). The dataset's usage buckets are hierarchical the way the OTel token
// conventions are: input_tokens is the INCLUSIVE input total and the cache
// buckets are subsets of it, so a tier probe declares the parent buckets too
// (all input as the probed tier) and its total is that tier's rate. A cache
// tier the dataset does not declare prices at the model's base input rate —
// the amount the provider charges for those tokens — so a derived rate equal
// to InputPerMTokUSD means "no separate tier", never a fabricated one.
//
// A price in datasetCorrections answers before the dataset.
func For(providerID, modelID string) (modelprovider.ModelPricing, bool) {
	if p, ok := curatedFor(datasetCorrections[providerID], modelID); ok {
		return p, true
	}
	return fromDataset(providerID, modelID)
}

func fromDataset(providerID, modelID string) (modelprovider.ModelPricing, bool) {
	if modelID == "" || providerID == "" || dataset() == nil {
		return modelprovider.ModelPricing{}, false
	}
	total := func(u genai_prices.Usage) (float64, bool) {
		request := genai_prices.PriceRequest{
			Usage: u, Model: modelID, ProviderID: providerID, Timestamp: datasetTime,
		}
		for attempt := 0; attempt < lookupAttempts; attempt++ {
			res, err := calculate(request)
			if err == nil {
				return res.TotalPrice, true
			}
			if errors.Is(err, genai_prices.ErrModelNotFound) || errors.Is(err, genai_prices.ErrProviderNotFound) {
				break
			}
		}
		return 0, false
	}
	input, ok := total(genai_prices.Usage{genai_prices.UsageInputTokens: probeTokens})
	if !ok {
		return modelprovider.ModelPricing{}, false
	}
	output, ok := total(genai_prices.Usage{genai_prices.UsageOutputTokens: probeTokens})
	if !ok {
		return modelprovider.ModelPricing{}, false
	}
	if input <= 0 && output <= 0 {
		// A row priced only in non-token units (per audio hour, per page) has no
		// per-token list price to declare; reporting it as a $0 token price would
		// meter real usage as free.
		return modelprovider.ModelPricing{}, false
	}
	// Every input token of the probe is the probed cache tier, so each total is
	// that tier's rate. A probe that FAILS after the input probe succeeded is a
	// data anomaly, not an undeclared tier (undeclared tiers price at the base
	// input rate): the whole lookup answers not-found rather than return a
	// silently zero-priced tier.
	cacheRead, ok := total(genai_prices.Usage{
		genai_prices.UsageInputTokens: probeTokens, genai_prices.UsageCacheReadTokens: probeTokens,
	})
	if !ok {
		return modelprovider.ModelPricing{}, false
	}
	cacheWrite5m, ok := total(genai_prices.Usage{
		genai_prices.UsageInputTokens: probeTokens, genai_prices.UsageCacheWriteTokens: probeTokens,
		genai_prices.UsageCacheWrite5MTokens: probeTokens,
	})
	if !ok {
		return modelprovider.ModelPricing{}, false
	}
	cacheWrite1h, ok := total(genai_prices.Usage{
		genai_prices.UsageInputTokens: probeTokens, genai_prices.UsageCacheWriteTokens: probeTokens,
		genai_prices.UsageCacheWrite1HTokens: probeTokens,
	})
	if !ok {
		return modelprovider.ModelPricing{}, false
	}
	return modelprovider.ModelPricing{
		InputPerMTokUSD:     rate(input),
		OutputPerMTokUSD:    rate(output),
		CacheReadPerMTokUSD: rate(cacheRead),
		// The untiered cache-write rate is the 5-minute tier: the standard tier
		// providers publish, and the rate DeriveCostMicroUSD applies to untiered
		// cache-write usage.
		CacheWritePerMTokUSD:   rate(cacheWrite5m),
		CacheWrite1hPerMTokUSD: rate(cacheWrite1h),
		Currency:               "USD",
		AsOf:                   datasetAsOf,
		Source:                 modelprovider.PricingList,
	}, true
}
