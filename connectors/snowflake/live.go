// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const (
	// defaultTimestampColumn is the column used for incremental sync when none is
	// configured.
	defaultTimestampColumn = "LAST_MODIFIED"

	// defaultPageSize bounds rows fetched per SQL page before returning a cursor.
	defaultPageSize = 1000

	sfListCursorPrefix  = "sflist:"
	sfDeltaCursorPrefix = "sfdelta:"
)

var (
	// validSnowflakeAccountRe matches safe Snowflake account hostnames (no slashes,
	// query strings, or userinfo).
	validSnowflakeAccountRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

	// validSnowflakeIdentRe matches strict unquoted Snowflake SQL identifiers.
	validSnowflakeIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]{0,254}$`)
)

// validateIdent verifies that name is a safe Snowflake SQL identifier.
func validateIdent(kind, name string) error {
	if !validSnowflakeIdentRe.MatchString(name) {
		return fmt.Errorf("snowflake: invalid %s identifier %q", kind, name)
	}
	return nil
}

// validateTableName verifies that table is 1 to 3 dot-separated safe Snowflake
// SQL identifiers (table, schema.table, or database.schema.table).
func validateTableName(table string) error {
	parts := strings.Split(table, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return fmt.Errorf("snowflake: invalid table identifier %q", table)
	}
	for _, p := range parts {
		if err := validateIdent("table", p); err != nil {
			return err
		}
	}
	return nil
}

func quoteIdent(kind, name string) (string, error) {
	if err := validateIdent(kind, name); err != nil {
		return "", err
	}
	return `"` + name + `"`, nil
}

// liveClient holds the runtime state for Snowflake SQL REST API access.
type liveClient struct {
	http          *http.Client
	account       string
	user          string
	warehouse     string
	database      string
	schemaName    string
	tables        []string
	timestampCol  string
	credentialRef string
	baseURL       string // overridden in tests
	pageSize      int    // overridden in tests; defaults to defaultPageSize
}

// newLiveClient constructs a liveClient from resolved configuration.
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	account := strings.TrimSpace(cfg.Get("account"))
	if account == "" {
		return nil, errors.New("snowflake: account is required for live mode")
	}
	if !validSnowflakeAccountRe.MatchString(account) {
		return nil, fmt.Errorf("snowflake: invalid account identifier %q", account)
	}
	user := strings.TrimSpace(cfg.Get("user"))
	if user == "" {
		return nil, errors.New("snowflake: user is required for live mode")
	}
	warehouse := strings.TrimSpace(cfg.Get("warehouse"))
	if warehouse != "" {
		if err := validateIdent("warehouse", warehouse); err != nil {
			return nil, err
		}
	}
	database := strings.TrimSpace(cfg.Get("database"))
	if database != "" {
		if err := validateIdent("database", database); err != nil {
			return nil, err
		}
	}
	schemaName := strings.TrimSpace(cfg.Get("schema_name"))
	if schemaName != "" {
		if err := validateIdent("schema_name", schemaName); err != nil {
			return nil, err
		}
	}
	tablesRaw := strings.TrimSpace(cfg.Get("tables"))
	var tables []string
	for _, t := range strings.Split(tablesRaw, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if err := validateTableName(t); err != nil {
			return nil, err
		}
		tables = append(tables, t)
	}
	timestampCol := strings.TrimSpace(cfg.Get("timestamp_column"))
	if timestampCol == "" {
		timestampCol = defaultTimestampColumn
	}
	if err := validateIdent("timestamp_column", timestampCol); err != nil {
		return nil, err
	}
	baseURL := fmt.Sprintf("https://%s.snowflakecomputing.com", account)
	return &liveClient{
		http:          content.NewLiveHTTPClient(0),
		account:       account,
		user:          user,
		warehouse:     warehouse,
		database:      database,
		schemaName:    schemaName,
		tables:        tables,
		timestampCol:  timestampCol,
		credentialRef: strings.TrimSpace(cfg.Get("credential_ref")),
		baseURL:       baseURL,
		pageSize:      defaultPageSize,
	}, nil
}

func (lc *liveClient) limit() int {
	if lc.pageSize > 0 {
		return lc.pageSize
	}
	return defaultPageSize
}

// ---- Snowflake SQL REST API response shapes -----------------------------------

// sfAPIResponse is the shape of a Snowflake SQL API response
// (POST /api/v2/statements).
type sfAPIResponse struct {
	ResultSetMetaData sfResultSetMetaData `json:"resultSetMetaData"`
	Data              [][]string          `json:"data"`
	Message           string              `json:"message"`
	Code              string              `json:"code"`
}

type sfResultSetMetaData struct {
	NumRows int         `json:"numRows"`
	RowType []sfRowType `json:"rowType"`
}

type sfRowType struct {
	Name string `json:"name"`
}

// sfBinding is a single Snowflake SQL REST API v2 bind variable.
type sfBinding struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// sfStatementRequest is the request body for the Snowflake SQL API.
type sfStatementRequest struct {
	Statement string               `json:"statement"`
	Warehouse string               `json:"warehouse,omitempty"`
	Database  string               `json:"database,omitempty"`
	Schema    string               `json:"schema,omitempty"`
	Timeout   int                  `json:"timeout,omitempty"`
	Bindings  map[string]sfBinding `json:"bindings,omitempty"`
}

// executeSQL sends a parameterized SQL statement to the Snowflake SQL REST API
// and returns the parsed response.
func (lc *liveClient) executeSQL(ctx context.Context, sql string, bindings map[string]sfBinding) (*sfAPIResponse, error) {
	reqBody := sfStatementRequest{
		Statement: sql,
		Warehouse: lc.warehouse,
		Database:  lc.database,
		Schema:    lc.schemaName,
		Timeout:   60,
		Bindings:  bindings,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("snowflake: marshal request: %w", err)
	}

	reqURL := lc.baseURL + "/api/v2/statements"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("snowflake: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	// The credential_ref holds the resolved JWT token for key-pair auth.
	if lc.credentialRef != "" {
		req.Header.Set("Authorization", "Bearer "+lc.credentialRef)
	}
	req.Header.Set("X-Snowflake-Authorization-Token-Type", "KEYPAIR_JWT")

	resp, err := lc.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("snowflake: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("snowflake: SQL API returned HTTP %d", resp.StatusCode)
	}

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return nil, fmt.Errorf("snowflake: read response body: %w", err)
	}

	var apiResp sfAPIResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return nil, fmt.Errorf("snowflake: parse response: %w", err)
	}

	return &apiResp, nil
}

// columnIndex returns the index of a named column in the result set metadata,
// or -1 if not found.
func columnIndex(meta sfResultSetMetaData, name string) int {
	upper := strings.ToUpper(name)
	for i, rt := range meta.RowType {
		if strings.ToUpper(rt.Name) == upper {
			return i
		}
	}
	return -1
}

// cellValue safely extracts a cell value from a row by column index.
func cellValue(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return row[idx]
}

type sfListCursor struct {
	TableIdx int `json:"t"`
	Offset   int `json:"o"`
}

type sfDeltaCursor struct {
	TableIdx  int    `json:"t"`
	Offset    int    `json:"o"`
	Since     string `json:"s,omitempty"`
	HighWater string `json:"hw,omitempty"`
}

func encodeListCursor(c sfListCursor) string {
	b, _ := json.Marshal(c)
	return sfListCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeListCursor(raw string, numTables int) (sfListCursor, error) {
	if !strings.HasPrefix(raw, sfListCursorPrefix) {
		return sfListCursor{}, fmt.Errorf("snowflake: invalid list cursor")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sfListCursorPrefix))
	if err != nil {
		return sfListCursor{}, fmt.Errorf("snowflake: decode list cursor: %w", err)
	}
	var c sfListCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return sfListCursor{}, fmt.Errorf("snowflake: parse list cursor: %w", err)
	}
	if c.TableIdx < 0 || c.TableIdx >= numTables || c.Offset < 0 {
		return sfListCursor{}, errors.New("snowflake: list cursor out of range")
	}
	return c, nil
}

func encodeDeltaCursor(c sfDeltaCursor) string {
	b, _ := json.Marshal(c)
	return sfDeltaCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeDeltaCursor(raw string, numTables int) (sfDeltaCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sfDeltaCursorPrefix))
	if err != nil {
		return sfDeltaCursor{}, fmt.Errorf("snowflake: decode delta cursor: %w", err)
	}
	var c sfDeltaCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return sfDeltaCursor{}, fmt.Errorf("snowflake: parse delta cursor: %w", err)
	}
	if c.TableIdx < 0 || c.TableIdx >= numTables || c.Offset < 0 {
		return sfDeltaCursor{}, errors.New("snowflake: delta cursor out of range")
	}
	if c.Since != "" {
		_, canonical, err := content.ValidateRFC3339(c.Since)
		if err != nil {
			return sfDeltaCursor{}, fmt.Errorf("snowflake: invalid delta cursor since: %w", err)
		}
		c.Since = canonical
	}
	if c.HighWater != "" {
		_, canonical, err := content.ValidateRFC3339(c.HighWater)
		if err != nil {
			return sfDeltaCursor{}, fmt.Errorf("snowflake: invalid delta cursor high-water: %w", err)
		}
		c.HighWater = canonical
	}
	return c, nil
}

// DeltaList queries configured tables page by page for rows modified since
// sinceToken (an RFC3339 high-water timestamp on the configured timestamp
// column, or an intra-pass NextToken returned by an earlier DeltaList call).
// If sinceToken is empty, all rows are returned (full sync). ResumeToken is set
// only on the final page of the pass. Expired is always false (timestamps never
// expire in Snowflake).
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, errors.New("snowflake: DeltaList requires live mode")
	}
	if len(s.live.tables) == 0 {
		return contentsource.DeltaPage{}, nil
	}

	var (
		tableIdx         int
		offset           int
		canonicalSince   string
		latestModifiedAt time.Time
	)
	trimmedToken := strings.TrimSpace(sinceToken)
	switch {
	case trimmedToken == "":
	case strings.HasPrefix(trimmedToken, sfDeltaCursorPrefix):
		cur, err := decodeDeltaCursor(trimmedToken, len(s.live.tables))
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		tableIdx = cur.TableIdx
		offset = cur.Offset
		canonicalSince = cur.Since
		if cur.HighWater != "" {
			latestModifiedAt = parseTime(cur.HighWater)
		}
	default:
		_, canonical, err := content.ValidateRFC3339(trimmedToken)
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("snowflake: invalid sinceToken: %w", err)
		}
		canonicalSince = canonical
	}

	table := s.live.tables[tableIdx]
	fqTable, err := s.live.quotedFQTable(table)
	if err != nil {
		return contentsource.DeltaPage{}, err
	}
	tsCol, err := quoteIdent("timestamp_column", s.live.timestampCol)
	if err != nil {
		return contentsource.DeltaPage{}, err
	}

	limit := s.live.limit()
	sql := fmt.Sprintf("SELECT * FROM %s", fqTable)
	var bindings map[string]sfBinding
	if canonicalSince != "" {
		sql += fmt.Sprintf(" WHERE %s > ?", tsCol)
		bindings = map[string]sfBinding{
			"1": {Type: "TEXT", Value: canonicalSince},
		}
	}
	sql += fmt.Sprintf(` ORDER BY %s ASC, "ID" ASC LIMIT %d OFFSET %d`, tsCol, limit+1, offset)

	apiResp, err := s.live.executeSQL(ctx, sql, bindings)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("snowflake: delta query for %s: %w", table, err)
	}

	rows := apiResp.Data
	hasMoreInTable := len(rows) > limit
	if hasMoreInTable {
		rows = rows[:limit]
	}

	idIdx := columnIndex(apiResp.ResultSetMetaData, "ID")
	titleIdx := columnIndex(apiResp.ResultSetMetaData, "TITLE")
	contentIdx := columnIndex(apiResp.ResultSetMetaData, "CONTENT")
	tsIdx := columnIndex(apiResp.ResultSetMetaData, s.live.timestampCol)

	page := contentsource.DeltaPage{}
	for _, row := range rows {
		rowID := strings.TrimSpace(cellValue(row, idIdx))
		if rowID == "" {
			continue
		}
		modifiedAt := parseTime(cellValue(row, tsIdx))
		if modifiedAt.After(latestModifiedAt) {
			latestModifiedAt = modifiedAt
		}

		title := cellValue(row, titleIdx)
		if title == "" {
			title = cellValue(row, contentIdx)
		}

		page.Changes = append(page.Changes, contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(rowID, content.MaxRefLen),
				Title:       content.Truncate(title, content.MaxTitleLen),
				ContentType: "text/plain",
				ModifiedAt:  modifiedAt,
			},
			ChangeKind: contentsource.ChangeContent,
		})
	}

	hw := ""
	if !latestModifiedAt.IsZero() {
		hw = latestModifiedAt.UTC().Format(time.RFC3339)
	}

	switch {
	case hasMoreInTable:
		page.NextToken = encodeDeltaCursor(sfDeltaCursor{
			TableIdx:  tableIdx,
			Offset:    offset + limit,
			Since:     canonicalSince,
			HighWater: hw,
		})
	case tableIdx+1 < len(s.live.tables):
		page.NextToken = encodeDeltaCursor(sfDeltaCursor{
			TableIdx:  tableIdx + 1,
			Offset:    0,
			Since:     canonicalSince,
			HighWater: hw,
		})
	default:
		page.ResumeToken = hw
	}

	return page, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("snowflake: List requires live mode")
	}
	if len(s.live.tables) == 0 {
		return nil, "", nil
	}

	var cur sfListCursor
	if trimmed := strings.TrimSpace(cursor); trimmed != "" {
		decoded, err := decodeListCursor(trimmed, len(s.live.tables))
		if err != nil {
			return nil, "", err
		}
		cur = decoded
	}

	table := s.live.tables[cur.TableIdx]
	fqTable, err := s.live.quotedFQTable(table)
	if err != nil {
		return nil, "", err
	}
	tsCol, err := quoteIdent("timestamp_column", s.live.timestampCol)
	if err != nil {
		return nil, "", err
	}

	limit := s.live.limit()
	sql := fmt.Sprintf(
		`SELECT * FROM %s ORDER BY %s ASC, "ID" ASC LIMIT %d OFFSET %d`,
		fqTable, tsCol, limit+1, cur.Offset,
	)
	apiResp, err := s.live.executeSQL(ctx, sql, nil)
	if err != nil {
		return nil, "", fmt.Errorf("snowflake: list query for %s: %w", table, err)
	}

	rows := apiResp.Data
	hasMoreInTable := len(rows) > limit
	if hasMoreInTable {
		rows = rows[:limit]
	}

	idIdx := columnIndex(apiResp.ResultSetMetaData, "ID")
	titleIdx := columnIndex(apiResp.ResultSetMetaData, "TITLE")
	contentIdx := columnIndex(apiResp.ResultSetMetaData, "CONTENT")
	tsIdx := columnIndex(apiResp.ResultSetMetaData, s.live.timestampCol)

	refs := make([]contentsource.DocRef, 0, len(rows))
	for _, row := range rows {
		rowID := strings.TrimSpace(cellValue(row, idIdx))
		if rowID == "" {
			continue
		}
		title := cellValue(row, titleIdx)
		if title == "" {
			title = cellValue(row, contentIdx)
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       content.Truncate(rowID, content.MaxRefLen),
			Title:       content.Truncate(title, content.MaxTitleLen),
			ContentType: "application/json",
			ModifiedAt:  parseTime(cellValue(row, tsIdx)),
		})
	}

	var nextCursor string
	switch {
	case hasMoreInTable:
		nextCursor = encodeListCursor(sfListCursor{TableIdx: cur.TableIdx, Offset: cur.Offset + limit})
	case cur.TableIdx+1 < len(s.live.tables):
		nextCursor = encodeListCursor(sfListCursor{TableIdx: cur.TableIdx + 1, Offset: 0})
	}
	return refs, nextCursor, nil
}

func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("snowflake: Fetch requires live mode")
	}
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return contentsource.Document{}, errors.New("snowflake: docID is required")
	}

	candidateTables, lookupID := s.live.tablesForDocID(docID)
	for _, table := range candidateTables {
		fqTable, err := s.live.quotedFQTable(table)
		if err != nil {
			return contentsource.Document{}, err
		}
		sql := fmt.Sprintf(`SELECT * FROM %s WHERE "ID" = ? LIMIT 1`, fqTable)
		bindings := map[string]sfBinding{
			"1": {Type: "TEXT", Value: lookupID},
		}
		apiResp, err := s.live.executeSQL(ctx, sql, bindings)
		if err != nil {
			return contentsource.Document{}, fmt.Errorf("snowflake: fetch query for %s: %w", table, err)
		}
		if len(apiResp.Data) == 0 {
			continue
		}
		raw := rowMap(apiResp.ResultSetMetaData, apiResp.Data[0])
		body, err := json.Marshal(raw)
		if err != nil {
			return contentsource.Document{}, fmt.Errorf("snowflake: marshal row: %w", err)
		}
		title := stringMapValue(raw, "TITLE")
		if title == "" {
			title = stringMapValue(raw, "CONTENT")
		}
		return contentsource.Document{
			Source:      contentsource.SourceSnowflake,
			DocID:       content.Truncate(docID, content.MaxRefLen),
			Title:       content.Truncate(title, content.MaxTitleLen),
			Body:        string(body),
			ContentType: "application/json",
			SpaceRef:    "table:" + table,
			ModifiedAt:  parseTime(stringMapValue(raw, s.live.timestampCol)),
			Attributes:  map[string]string{"table": table},
		}, nil
	}
	return contentsource.Document{}, fmt.Errorf("snowflake: row %s not found in configured tables", docID)
}

func (lc *liveClient) quotedFQTable(table string) (string, error) {
	if err := validateTableName(table); err != nil {
		return "", err
	}
	var segments []string
	if lc.database != "" && lc.schemaName != "" && !strings.Contains(table, ".") {
		segments = []string{lc.database, lc.schemaName, table}
	} else {
		segments = strings.Split(table, ".")
	}
	quoted := make([]string, len(segments))
	for i, seg := range segments {
		q, err := quoteIdent("table", seg)
		if err != nil {
			return "", err
		}
		quoted[i] = q
	}
	return strings.Join(quoted, "."), nil
}

// tablesForDocID checks whether docID is prefixed with "<configured_table>:"
// and returns the matching single table and row ID; otherwise it returns all
// configured tables and the original docID.
func (lc *liveClient) tablesForDocID(docID string) ([]string, string) {
	if prefix, rest, ok := strings.Cut(docID, ":"); ok && rest != "" {
		for _, table := range lc.tables {
			if strings.EqualFold(prefix, table) {
				return []string{table}, rest
			}
		}
	}
	return lc.tables, docID
}

// resolveDocTable returns the single configured table that owns docID.
// When only one table is configured, that table is returned directly.
// When multiple tables are configured, docID is resolved either from an
// explicit "<configured_table>:<id>" qualifier or by probing each table with
// a parameterized existence check — failing closed if the row is not found so
// grants from unrelated tables are never unioned.
func (lc *liveClient) resolveDocTable(ctx context.Context, docID string) (string, error) {
	if len(lc.tables) == 0 {
		return "", errors.New("snowflake: no tables configured")
	}
	candidates, lookupID := lc.tablesForDocID(docID)
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	for _, table := range candidates {
		fqTable, err := lc.quotedFQTable(table)
		if err != nil {
			return "", err
		}
		sql := fmt.Sprintf(`SELECT 1 FROM %s WHERE "ID" = ? LIMIT 1`, fqTable)
		bindings := map[string]sfBinding{
			"1": {Type: "TEXT", Value: lookupID},
		}
		apiResp, err := lc.executeSQL(ctx, sql, bindings)
		if err != nil {
			return "", fmt.Errorf("snowflake: locate doc %s in %s: %w", docID, table, err)
		}
		if len(apiResp.Data) > 0 {
			return table, nil
		}
	}
	return "", fmt.Errorf("snowflake: row %s not found in configured tables", docID)
}

func rowMap(meta sfResultSetMetaData, row []string) map[string]string {
	out := make(map[string]string, len(meta.RowType))
	for i, rt := range meta.RowType {
		out[rt.Name] = cellValue(row, i)
	}
	return out
}

func stringMapValue(raw map[string]string, name string) string {
	upper := strings.ToUpper(name)
	for k, v := range raw {
		if strings.ToUpper(k) == upper {
			return v
		}
	}
	return ""
}

// FetchACL queries SHOW GRANTS ON TABLE strictly for the originating table of
// docID and returns the Snowflake roles with SELECT/ALL/OWNERSHIP privilege.
// Roles from unrelated configured tables are never unioned.
func (s *Source) FetchACL(ctx context.Context, docID string) (contentsource.ACLResult, error) {
	if s.live == nil {
		return contentsource.ACLResult{}, errors.New("snowflake: FetchACL requires live mode")
	}
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return contentsource.ACLResult{}, errors.New("snowflake: docID is required")
	}

	table, err := s.live.resolveDocTable(ctx, docID)
	if err != nil {
		return contentsource.ACLResult{}, err
	}
	fqTable, err := s.live.quotedFQTable(table)
	if err != nil {
		return contentsource.ACLResult{}, err
	}

	sql := fmt.Sprintf("SHOW GRANTS ON TABLE %s", fqTable)
	apiResp, err := s.live.executeSQL(ctx, sql, nil)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("snowflake: grants query for %s: %w", table, err)
	}

	privIdx := columnIndex(apiResp.ResultSetMetaData, "privilege")
	roleIdx := columnIndex(apiResp.ResultSetMetaData, "grantee_name")

	var acl []string
	for _, row := range apiResp.Data {
		priv := strings.ToUpper(strings.TrimSpace(cellValue(row, privIdx)))
		role := strings.TrimSpace(cellValue(row, roleIdx))
		if role == "" {
			continue
		}
		if priv == "SELECT" || priv == "ALL" || priv == "ALL PRIVILEGES" || priv == "OWNERSHIP" {
			acl = append(acl, "role:"+role)
		}
	}

	return contentsource.ACLResult{
		ACL: content.CleanACL(acl),
	}, nil
}
