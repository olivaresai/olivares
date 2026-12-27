// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vectorindex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/internal/redact"
)

// weaviate backend — Weaviate v4 via REST (batch CRUD) and GraphQL (nearVector
// search). It follows the same lazy-sync + candidate-id-restricted model as the
// other backends: candidate vectors are batch-upserted into a collection as
// objects whose deterministic UUID is derived from the chunk id, then queries are
// ANN-searched RESTRICTED to the candidate set via a GraphQL where filter.
//
// GOVERNANCE FILTER: both queries carry a where filter with operator "Or" over one
// "Equal" condition on the object id per candidate. Weaviate applies it as a
// pre-filter, so the ANN search only considers governance-allowed vectors. This is
// correct for candidate sets up to the thousands (typical for governance-filtered
// retrieval); for extremely large sets a backend with native has_id filtering
// (pgvector, Qdrant) is preferable. The chunk id itself is the "cid" property.
//
// MULTI-TENANCY: if Config.Namespace is set, it names the Weaviate tenant: it is
// created with the collection, passed as the tenant argument of every Get and set on
// every object. The collection name is fixed to "KnowledgeAnn" (Weaviate requires
// PascalCase class names).
type weaviate struct {
	base       string
	collection string
	apiKey     string
	oidcToken  string
	tenant     string
	doer       Doer
	to         time.Duration

	mu    sync.Mutex
	ready bool
	dim   int
}

const weaviateCollection = "KnowledgeAnn"

func openWeaviate(cfg Config) (Backend, error) {
	doer := cfg.Doer
	if doer == nil {
		doer = keyguard.DefaultClient
	}
	tenant := ""
	if cfg.Namespace != "" && cfg.Namespace != DefaultNamespace {
		tenant = cfg.Namespace
	}
	return &weaviate{
		base:       strings.TrimRight(cfg.DSN, "/"),
		collection: weaviateCollection,
		apiKey:     cfg.APIKey,
		tenant:     tenant,
		doer:       doer,
		to:         cfg.Timeout,
		dim:        cfg.Dim,
	}, nil
}

func (w *weaviate) Close() error { return nil }

func (w *weaviate) Rank(ctx context.Context, query []float32, candidates []Candidate, topK int) ([]Scored, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	dim, err := vectorDim(query, candidates)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, w.to)
	defer cancel()
	if err := w.ensureCollection(ctx, dim); err != nil {
		return nil, err
	}
	if err := w.syncMissing(ctx, candidates); err != nil {
		return nil, err
	}

	// Build GraphQL nearVector query with governance where filter.
	gql := map[string]any{
		"query": fmt.Sprintf(`{
			Get {
				%s(
					nearVector: {vector: %s}
					limit: %d
					where: %s%s
				) {
					cid
					_additional { id distance }
				}
			}
		}`, w.collection, encodeVector(query), capN(topK), weaviateIDFilter(candidates), w.tenantArg()),
	}

	var resp struct {
		Data struct {
			Get map[string][]struct {
				Cid        string `json:"cid"`
				Additional struct {
					ID       string  `json:"id"`
					Distance float64 `json:"distance"`
				} `json:"_additional"`
			} `json:"Get"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := w.call(ctx, http.MethodPost, "/v1/graphql", gql, &resp); err != nil {
		return nil, err
	}
	if len(resp.Errors) > 0 {
		return nil, fmt.Errorf("vectorindex: weaviate graphql: %s", resp.Errors[0].Message)
	}

	results := resp.Data.Get[w.collection]
	out := make([]Scored, 0, len(results))
	for _, r := range results {
		// Weaviate returns cosine DISTANCE (0 = identical); convert to SIMILARITY
		// (1 - distance) to match the seam's score semantics.
		out = append(out, Scored{ID: r.Cid, Score: 1 - r.Additional.Distance})
	}
	return out, nil
}

// ensureCollection creates the Weaviate class with a cosine vectorizer config
// and the "cid" text property, and the configured tenant, idempotently. A 422 (it
// exists) is tolerated: anything else wrong with either fails the next query.
func (w *weaviate) ensureCollection(ctx context.Context, dim int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ready {
		if w.dim != 0 && w.dim != dim {
			return fmt.Errorf("vectorindex: weaviate collection %q built for dim %d, got %d", w.collection, w.dim, dim)
		}
		return nil
	}
	body := map[string]any{
		"class": w.collection,
		"vectorIndexConfig": map[string]any{
			"distance": "cosine",
		},
		"properties": []map[string]any{
			{
				"name":     "cid",
				"dataType": []string{"text"},
			},
		},
	}
	if w.tenant != "" {
		body["multiTenancyConfig"] = map[string]any{"enabled": true}
	}
	if err := w.call(ctx, http.MethodPost, "/v1/schema", body, nil); err != nil {
		if !strings.Contains(err.Error(), "status 422") {
			return err
		}
	}
	if w.tenant != "" {
		tenants := []map[string]string{{"name": w.tenant}}
		if err := w.call(ctx, http.MethodPost, "/v1/schema/"+w.collection+"/tenants", tenants, nil); err != nil {
			if !strings.Contains(err.Error(), "status 422") {
				return err
			}
		}
	}
	w.ready = true
	if dim > 0 {
		w.dim = dim
	}
	return nil
}

// weaviateID is the object id of a chunk: the chunk id when it already is a UUID (the
// module's are), else a UUID derived from it. One chunk is one object, however many
// times it is written.
func weaviateID(chunkID string) string {
	if weaviateUUID.MatchString(chunkID) {
		return strings.ToLower(chunkID)
	}
	h := sha256.Sum256([]byte(chunkID))
	h[6] = h[6]&0x0f | 0x80 // version 8: a derived id
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

var weaviateUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// weaviateIDFilter is the GraphQL where argument that keeps a query inside the
// candidate set. It is GraphQL, not JSON: keys and operators carry no quotes.
func weaviateIDFilter(candidates []Candidate) string {
	conds := make([]string, len(candidates))
	for i, c := range candidates {
		conds[i] = fmt.Sprintf(`{path: ["id"], operator: Equal, valueText: "%s"}`, weaviateID(c.ID))
	}
	if len(conds) == 1 {
		return conds[0]
	}
	return "{operator: Or, operands: [" + strings.Join(conds, ", ") + "]}"
}

// tenantArg is the tenant argument of a Get, or nothing without a tenant. A tenant
// name is a safeIdent, so it needs no escaping.
func (w *weaviate) tenantArg() string {
	if w.tenant == "" {
		return ""
	}
	return ` tenant: "` + w.tenant + `"`
}

// syncMissing checks which candidate chunk IDs already exist and batch-upserts
// only the missing ones.
func (w *weaviate) syncMissing(ctx context.Context, candidates []Candidate) error {
	// Check which IDs exist via a GraphQL aggregate or a batch get. For simplicity
	// and consistency with the other backends, we do a targeted GraphQL query for
	// existing cids.
	gql := map[string]any{
		"query": fmt.Sprintf(`{
			Get {
				%s(
					limit: %d
					where: %s%s
				) {
					cid
				}
			}
		}`, w.collection, len(candidates), weaviateIDFilter(candidates), w.tenantArg()),
	}
	var resp struct {
		Data struct {
			Get map[string][]struct {
				Cid string `json:"cid"`
			} `json:"Get"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := w.call(ctx, http.MethodPost, "/v1/graphql", gql, &resp); err != nil {
		return err
	}
	// A refused probe says nothing about what exists: writing on it would add every
	// candidate again.
	if len(resp.Errors) > 0 {
		return fmt.Errorf("vectorindex: weaviate graphql: %s", resp.Errors[0].Message)
	}
	have := make(map[string]bool, len(resp.Data.Get[w.collection]))
	for _, r := range resp.Data.Get[w.collection] {
		have[r.Cid] = true
	}

	var objects []map[string]any
	for _, c := range candidates {
		if !have[c.ID] {
			obj := map[string]any{
				"class":      w.collection,
				"id":         weaviateID(c.ID),
				"properties": map[string]any{"cid": c.ID},
				"vector":     c.Vector,
			}
			if w.tenant != "" {
				obj["tenant"] = w.tenant
			}
			objects = append(objects, obj)
		}
	}
	if len(objects) == 0 {
		return nil
	}
	// The batch answers 200 and reports each object's own failure in its result.
	var written []struct {
		Result struct {
			Errors struct {
				Error []struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"errors"`
		} `json:"result"`
	}
	if err := w.call(ctx, http.MethodPost, "/v1/batch/objects", map[string]any{"objects": objects}, &written); err != nil {
		return err
	}
	for _, o := range written {
		if e := o.Result.Errors.Error; len(e) > 0 {
			return fmt.Errorf("vectorindex: weaviate did not store a vector: %s", e[0].Message)
		}
	}
	return nil
}

// call issues one JSON request to Weaviate and decodes the response.
func (w *weaviate) call(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("vectorindex: weaviate marshal %s: %w", path, err)
		}
		rdr = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.base+path, rdr)
	if err != nil {
		return fmt.Errorf("vectorindex: weaviate build %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if w.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+w.apiKey)
	}
	resp, err := w.doer.Do(req)
	if err != nil {
		return fmt.Errorf("vectorindex: weaviate %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		excerpt := redact.ReadHTTPError(resp.Body, 512, req, w.apiKey, w.oidcToken)
		return fmt.Errorf("vectorindex: weaviate %s %s: status %d: %s", method, path, resp.StatusCode, excerpt)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("vectorindex: weaviate decode %s: %w", path, err)
	}
	return nil
}
