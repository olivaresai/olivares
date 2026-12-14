// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// maxModelBody is the most of a request body the proxy reads to find the model it names:
// the largest request the providers accept. A larger body fails closed when source bindings
// enforce per-request model use, because the proxy cannot inspect which model it names.
const maxModelBody = 32 << 20

// requestModelError is a fail-closed refusal when the proxy cannot safely verify which model
// a provider request names (path traversal, unsupported/corrupt encoding, oversized body,
// malformed JSON/multipart body, non-UTF-8 encoding, or conflicting/duplicate model fields).
type requestModelError struct {
	msg string
}

func (e *requestModelError) Error() string { return e.msg }

type extractedModels struct {
	path         []string
	query        []string
	body         []string
	batch        []string
	ambiguousMsg string
}

// modelAllowed asks Policy.UseModel about every model r names (in its path, query
// parameters, JSON body, Message Batches requests array, or multipart form) and, when
// refused, answers the session in the provider's own error shape, so the tool shows the
// person why. r's body is left whole for the provider.
func (p *proxy) modelAllowed(w http.ResponseWriter, r *http.Request) bool {
	extracted, err := requestModels(r)
	if err != nil {
		var deny *requestModelError
		if errors.As(err, &deny) {
			writeModelRefusal(w, deny.msg)
			return false
		}
		http.Error(w, "session request denied: its body could not be read", http.StatusBadRequest)
		return false
	}
	var all []string
	all = appendUnique(all, extracted.path...)
	all = appendUnique(all, extracted.query...)
	all = appendUnique(all, extracted.body...)
	all = appendUnique(all, extracted.batch...)

	if len(all) == 0 {
		if extracted.ambiguousMsg != "" {
			writeModelRefusal(w, extracted.ambiguousMsg)
			return false
		}
		if err := p.useModel(r.Context(), ""); err != nil {
			writeModelRefusal(w, err.Error())
			return false
		}
		return true
	}
	for _, name := range all {
		if err := p.useModel(r.Context(), name); err != nil {
			writeModelRefusal(w, err.Error())
			return false
		}
	}
	if extracted.ambiguousMsg != "" {
		writeModelRefusal(w, extracted.ambiguousMsg)
		return false
	}
	if len(extracted.path) > 1 || len(extracted.query) > 1 || len(extracted.body) > 1 {
		writeModelRefusal(w, "session request denied: request names conflicting models")
		return false
	}
	var expected string
	for _, single := range [][]string{extracted.path, extracted.query, extracted.body} {
		if len(single) == 1 {
			if expected == "" {
				expected = single[0]
			} else if single[0] != expected {
				writeModelRefusal(w, "session request denied: request names conflicting models")
				return false
			}
		}
	}
	if expected != "" {
		for _, m := range extracted.batch {
			if m != expected {
				writeModelRefusal(w, "session request denied: request names conflicting models")
				return false
			}
		}
	}
	return true
}

func appendUnique(dst []string, items ...string) []string {
	for _, item := range items {
		if !slices.Contains(dst, item) {
			dst = append(dst, item)
		}
	}
	return dst
}

// writeModelRefusal answers a refused request with 403 and a body both provider families'
// tools read: Anthropic's {"type":"error","error":{...}} and OpenAI's {"error":{...}} both
// carry error.message.
func writeModelRefusal(w http.ResponseWriter, message string) {
	body, _ := json.Marshal(map[string]any{
		"type":  "error",
		"error": map[string]string{"type": "permission_error", "code": "source_binding_refused", "message": message},
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(body)
}

// requestModels extracts EVERY model named by r's path (".../model/<m>/..." for Bedrock,
// ".../models/<m>:..." or ".../models/<m>/..." for Gemini/Vertex, ".../deployments/<m>/..."
// for Azure), query parameters ("?model=<m>"), AND r's JSON/multipart body ("model", nested
// batch "requests", or multipart form field "model"). Path, query, and body are always
// inspected so none can mask another. The body read is restored whole for the provider.
func requestModels(r *http.Request) (extractedModels, error) {
	pModels, err := pathModels(r.URL)
	if err != nil {
		return extractedModels{}, err
	}
	qModels, qAmbiguous, err := queryModels(r.URL)
	if err != nil {
		return extractedModels{}, err
	}
	body, err := decodeRequestBody(r)
	if err != nil {
		return extractedModels{}, err
	}
	bModels, batchModels, ambiguousMsg, err := bodyModels(r, body)
	if err != nil {
		return extractedModels{}, err
	}
	if ambiguousMsg == "" {
		ambiguousMsg = qAmbiguous
	}
	return extractedModels{
		path:         appendUnique(nil, pModels...),
		query:        appendUnique(nil, qModels...),
		body:         appendUnique(nil, bModels...),
		batch:        appendUnique(nil, batchModels...),
		ambiguousMsg: ambiguousMsg,
	}, nil
}

// decodeRequestBody reads up to maxModelBody bytes of r.Body, restores r.Body whole for
// upstream forwarding, and decodes supported Content-Encoding values (identity, gzip,
// x-gzip, deflate). Non-empty bodies with unsupported/stacked encodings, corrupt streams, or
// sizes exceeding maxModelBody fail closed.
func decodeRequestBody(r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxModelBody+1))
	if err != nil {
		return nil, err
	}
	rest := r.Body
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(raw), rest), rest}
	if len(raw) > maxModelBody {
		return nil, &requestModelError{msg: "session request denied: request body is too large to verify its model"}
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var encodings []string
	for _, hdr := range r.Header.Values("Content-Encoding") {
		for _, tok := range strings.Split(hdr, ",") {
			if tok = strings.ToLower(strings.TrimSpace(tok)); tok != "" {
				encodings = append(encodings, tok)
			}
		}
	}
	if len(encodings) == 0 {
		return raw, nil
	}
	if len(encodings) > 1 {
		return nil, &requestModelError{msg: "session request denied: stacked Content-Encoding prevents model verification"}
	}
	switch encodings[0] {
	case "identity":
		return raw, nil
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, &requestModelError{msg: "session request denied: compressed request body could not be decoded"}
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, maxModelBody+1))
		if err != nil || len(out) > maxModelBody {
			return nil, &requestModelError{msg: "session request denied: compressed request body could not be decoded"}
		}
		if err := zr.Close(); err != nil {
			return nil, &requestModelError{msg: "session request denied: compressed request body could not be decoded"}
		}
		return out, nil
	case "deflate":
		return decodeDeflate(raw)
	default:
		return nil, &requestModelError{msg: "session request denied: unsupported Content-Encoding prevents model verification"}
	}
}

// decodeDeflate decodes HTTP Content-Encoding: deflate (RFC 9110 zlib wrapper, falling back
// to raw RFC 1951 deflate if the zlib header is absent), failing closed on any decode error
// or decompressed payload above maxModelBody.
func decodeDeflate(raw []byte) ([]byte, error) {
	if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
		out, rerr := io.ReadAll(io.LimitReader(zr, maxModelBody+1))
		cerr := zr.Close()
		if rerr == nil && cerr == nil && len(out) <= maxModelBody {
			return out, nil
		}
		return nil, &requestModelError{msg: "session request denied: compressed request body could not be decoded"}
	}
	fr := flate.NewReader(bytes.NewReader(raw))
	out, rerr := io.ReadAll(io.LimitReader(fr, maxModelBody+1))
	cerr := fr.Close()
	if rerr != nil || cerr != nil || len(out) > maxModelBody {
		return nil, &requestModelError{msg: "session request denied: compressed request body could not be decoded"}
	}
	return out, nil
}

func isBatchEndpoint(u *url.URL) bool {
	if u == nil {
		return false
	}
	clean := strings.TrimRight(strings.ToLower(u.Path), "/")
	return strings.HasSuffix(clean, "/messages/batches")
}

func isOpaqueBatchEndpoint(u *url.URL) bool {
	if u == nil {
		return false
	}
	clean := strings.TrimRight(strings.ToLower(u.Path), "/")
	return strings.HasSuffix(clean, "/batches") && !strings.HasSuffix(clean, "/messages/batches")
}

func hasBatchesPath(u *url.URL) bool {
	if u == nil {
		return false
	}
	for _, seg := range strings.Split(strings.ToLower(u.Path), "/") {
		if seg == "batches" {
			return true
		}
	}
	return false
}

func isBatchSubmission(r *http.Request) bool {
	if r == nil || strings.EqualFold(r.Method, http.MethodGet) || strings.EqualFold(r.Method, http.MethodHead) {
		return false
	}
	return isBatchEndpoint(r.URL)
}

func isJSONMediaType(mediaType string) bool {
	return mediaType == "application/json" || mediaType == "text/json" || strings.HasSuffix(mediaType, "+json")
}

const asciiWhitespace = " \t\r\n\v\f"

func hasBOMOrNulHazard(body []byte) bool {
	wsTrimmed := bytes.TrimLeft(body, asciiWhitespace)
	for _, b := range [][]byte{body, wsTrimmed} {
		if len(b) == 0 {
			continue
		}
		if bytes.HasPrefix(b, []byte{0xff, 0xfe}) ||
			bytes.HasPrefix(b, []byte{0xfe, 0xff}) ||
			bytes.HasPrefix(b, []byte{0x00, 0x00, 0xfe, 0xff}) {
			return true
		}
		if b[0] == 0x00 {
			return true
		}
		if len(b) >= 2 && (b[0] == '{' || b[0] == '[') && b[1] == 0x00 {
			return true
		}
	}
	// Reject leading whitespace before a UTF-8 BOM or multiple leading UTF-8 BOMs.
	afterBOM := bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	return bytes.HasPrefix(bytes.TrimLeft(afterBOM, asciiWhitespace), []byte{0xef, 0xbb, 0xbf})
}

// bodyModels inspects JSON or multipart/form-data request bodies to extract every model
// named directly ("model"), inside batch items ("requests"), or in multipart form fields.
// Opaque batch endpoints/uploads (OpenAI/Azure /batches and purpose=batch), non-UTF-8/BOM
// smuggling, malformed JSON when Content-Type declares JSON or the body looks like JSON, and
// malformed or smuggled multipart requests fail closed.
func bodyModels(r *http.Request, body []byte) (topModels []string, batchModels []string, ambiguousMsg string, err error) {
	isReadOnly := r != nil && (strings.EqualFold(r.Method, http.MethodGet) || strings.EqualFold(r.Method, http.MethodHead))
	if r != nil && !isReadOnly && isOpaqueBatchEndpoint(r.URL) {
		return nil, nil, "", &requestModelError{msg: "session request denied: opaque batch submission prevents model verification"}
	}
	isBatchSubmit := isBatchSubmission(r)
	isBatchPath := r != nil && hasBatchesPath(r.URL)
	var ctValues []string
	if r != nil {
		ctValues = r.Header.Values("Content-Type")
	}
	if len(ctValues) > 1 {
		return nil, nil, "", &requestModelError{msg: "session request denied: multiple Content-Type headers prevent model verification"}
	}
	var (
		rawCT       string
		mediaType   string
		params      map[string]string
		isJSON      bool
		isMultipart bool
	)
	if len(ctValues) == 1 {
		rawCT = strings.TrimSpace(ctValues[0])
	}
	if rawCT != "" {
		var perr error
		mediaType, params, perr = mime.ParseMediaType(rawCT)
		if perr != nil {
			lowerCT := strings.ToLower(rawCT)
			if isBatchSubmit || strings.Contains(lowerCT, "json") || strings.Contains(lowerCT, "multipart") {
				return nil, nil, "", &requestModelError{msg: "session request denied: malformed Content-Type prevents model verification"}
			}
		} else {
			isJSON = isJSONMediaType(mediaType)
			isMultipart = mediaType == "multipart/form-data"
			if isJSON {
				if cs := strings.TrimSpace(params["charset"]); cs != "" && !strings.EqualFold(cs, "utf-8") {
					return nil, nil, "", &requestModelError{msg: "session request denied: non-UTF-8 JSON charset prevents model verification"}
				}
			}
		}
	}

	if len(body) == 0 {
		if isBatchSubmit {
			return nil, nil, "session request denied: batch request is missing requests", nil
		}
		return nil, nil, "", nil
	}

	if isMultipart {
		if isBatchSubmit {
			return nil, nil, "", &requestModelError{msg: "session request denied: batch request must be JSON"}
		}
		models, amb, merr := multipartBodyModels(body, params["boundary"])
		return models, nil, amb, merr
	}

	if hasBOMOrNulHazard(body) {
		return nil, nil, "", &requestModelError{msg: "session request denied: unsupported text encoding prevents model verification"}
	}
	if (isJSON || isBatchSubmit) && bytes.IndexByte(body, 0x00) >= 0 {
		return nil, nil, "", &requestModelError{msg: "session request denied: non-UTF-8 JSON body prevents model verification"}
	}

	afterBOM := bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	trimmed := bytes.TrimSpace(afterBOM)
	if len(afterBOM) < len(body) && len(trimmed) == 0 {
		return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}

	looksJSONObject := len(trimmed) > 0 && trimmed[0] == '{'
	looksJSONArray := len(trimmed) > 0 && trimmed[0] == '['
	if isJSON || isBatchSubmit || looksJSONObject || (rawCT == "" && looksJSONArray) {
		if !utf8.Valid(body) {
			return nil, nil, "", &requestModelError{msg: "session request denied: non-UTF-8 JSON body prevents model verification"}
		}
		if !looksJSONObject {
			return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		return jsonBodyModels(trimmed, isBatchSubmit, isBatchPath)
	}
	return nil, nil, "", nil
}

func validateMultipartPartHeaders(part *multipart.Part) (string, error) {
	cdVals := part.Header.Values("Content-Disposition")
	if len(cdVals) != 1 {
		return "", &requestModelError{msg: "session request denied: malformed multipart Content-Disposition prevents model verification"}
	}
	disp, params, err := mime.ParseMediaType(cdVals[0])
	if err != nil || disp != "form-data" {
		return "", &requestModelError{msg: "session request denied: malformed multipart Content-Disposition prevents model verification"}
	}
	if len(part.Header.Values("Content-Encoding")) > 0 {
		return "", &requestModelError{msg: "session request denied: multipart Content-Encoding prevents model verification"}
	}
	cteVals := part.Header.Values("Content-Transfer-Encoding")
	if len(cteVals) > 1 {
		return "", &requestModelError{msg: "session request denied: multiple multipart Content-Transfer-Encoding headers prevent model verification"}
	}
	if len(cteVals) == 1 {
		switch strings.ToLower(strings.TrimSpace(cteVals[0])) {
		case "", "7bit", "8bit", "binary":
		default:
			return "", &requestModelError{msg: "session request denied: multipart Content-Transfer-Encoding prevents model verification"}
		}
	}
	return params["name"], nil
}

func readMultipartField(part *multipart.Part) ([]byte, error) {
	valBytes, err := io.ReadAll(io.LimitReader(part, maxModelBody+1))
	_ = part.Close()
	if err != nil || len(valBytes) > maxModelBody || !utf8.Valid(valBytes) {
		return nil, errors.New("invalid multipart field")
	}
	return valBytes, nil
}

func multipartBodyModels(body []byte, boundary string) (models []string, ambiguousMsg string, err error) {
	if strings.TrimSpace(boundary) == "" {
		return nil, "", &requestModelError{msg: "session request denied: malformed multipart request prevents model verification"}
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	partCount := 0
	modelCount := 0
	purposeCount := 0
	for {
		part, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", &requestModelError{msg: "session request denied: malformed multipart request prevents model verification"}
		}
		partCount++
		name, derr := validateMultipartPartHeaders(part)
		if derr != nil {
			_ = part.Close()
			return nil, "", derr
		}
		switch {
		case strings.EqualFold(strings.TrimSpace(name), "model"):
			modelCount++
			if name != "model" && ambiguousMsg == "" {
				ambiguousMsg = "session request denied: request uses non-canonical model field"
			}
			valBytes, rerr := readMultipartField(part)
			if rerr != nil {
				return nil, "", &requestModelError{msg: "session request denied: malformed multipart model field prevents verification"}
			}
			if val := strings.TrimSpace(string(valBytes)); val != "" {
				models = append(models, val)
			}
		case strings.EqualFold(strings.TrimSpace(name), "purpose"):
			purposeCount++
			if name != "purpose" && ambiguousMsg == "" {
				ambiguousMsg = "session request denied: request uses non-canonical purpose field"
			}
			valBytes, rerr := readMultipartField(part)
			if rerr != nil {
				return nil, "", &requestModelError{msg: "session request denied: malformed multipart purpose field prevents verification"}
			}
			if strings.EqualFold(strings.TrimSpace(string(valBytes)), "batch") {
				return nil, "", &requestModelError{msg: "session request denied: batch file upload prevents model verification"}
			}
		default:
			_ = part.Close()
		}
	}
	if partCount == 0 {
		return nil, "", &requestModelError{msg: "session request denied: malformed multipart request prevents model verification"}
	}
	if modelCount > 1 {
		ambiguousMsg = "session request denied: request names multiple model fields"
	} else if purposeCount > 1 && ambiguousMsg == "" {
		ambiguousMsg = "session request denied: request names multiple purpose fields"
	}
	return models, ambiguousMsg, nil
}

func jsonBodyModels(trimmed []byte, isBatchSubmit, isBatchPath bool) (topModels []string, batchModels []string, ambiguousMsg string, err error) {
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	modelKeyCount := 0
	requestsKeyCount := 0
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		switch {
		case isBatchPath && strings.EqualFold(strings.TrimSpace(key), "input_file_id"):
			return nil, nil, "", &requestModelError{msg: "session request denied: batch input_file_id prevents model verification"}
		case strings.EqualFold(key, "model"):
			modelKeyCount++
			if key != "model" && ambiguousMsg == "" {
				ambiguousMsg = "session request denied: request uses non-canonical model field"
			}
			if _, err := readModelToken(dec, &topModels, &ambiguousMsg); err != nil {
				return nil, nil, "", err
			}
		case strings.EqualFold(key, "requests"):
			requestsKeyCount++
			if key != "requests" && ambiguousMsg == "" {
				ambiguousMsg = "session request denied: request uses non-canonical requests field"
			}
			if err := walkBatchRequests(dec, &batchModels, &ambiguousMsg, isBatchSubmit); err != nil {
				return nil, nil, "", err
			}
		default:
			if err := skipJSONValue(dec); err != nil {
				return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
			}
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return nil, nil, "", &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, "", &requestModelError{msg: "session request denied: trailing JSON data prevents model verification"}
	}
	if modelKeyCount > 1 {
		ambiguousMsg = "session request denied: request names multiple model fields"
	} else if requestsKeyCount > 1 && ambiguousMsg == "" {
		ambiguousMsg = "session request denied: request names multiple requests fields"
	} else if isBatchSubmit && requestsKeyCount == 0 && ambiguousMsg == "" {
		ambiguousMsg = "session request denied: batch request is missing requests"
	}
	return topModels, batchModels, ambiguousMsg, nil
}

func readModelToken(dec *json.Decoder, dst *[]string, ambiguousMsg *string) (bool, error) {
	valTok, err := dec.Token()
	if err != nil {
		return false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	switch v := valTok.(type) {
	case string:
		if name := strings.TrimSpace(v); name != "" {
			*dst = append(*dst, name)
			return true, nil
		}
		return false, nil
	case nil:
		return false, nil
	case json.Delim:
		if v == '{' || v == '[' {
			if err := skipJSONContainer(dec); err != nil {
				return false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
			}
		}
		if *ambiguousMsg == "" {
			*ambiguousMsg = "session request denied: request model field is not a string"
		}
		return false, nil
	default:
		if *ambiguousMsg == "" {
			*ambiguousMsg = "session request denied: request model field is not a string"
		}
		return false, nil
	}
}

func walkBatchRequests(dec *json.Decoder, batchModels *[]string, ambiguousMsg *string, isBatchSubmit bool) error {
	tok, err := dec.Token()
	if err != nil {
		return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		if ok && delim == '{' {
			if err := skipJSONContainer(dec); err != nil {
				return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
			}
		}
		if isBatchSubmit && *ambiguousMsg == "" {
			*ambiguousMsg = "session request denied: batch requests field must be an array"
		}
		return nil
	}
	itemCount := 0
	for dec.More() {
		itemCount++
		if err := walkBatchItem(dec, batchModels, ambiguousMsg, isBatchSubmit); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != ']' {
		return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if isBatchSubmit && itemCount == 0 && *ambiguousMsg == "" {
		*ambiguousMsg = "session request denied: batch request contains no items"
	}
	return nil
}

func walkBatchItem(dec *json.Decoder, batchModels *[]string, ambiguousMsg *string, isBatchSubmit bool) error {
	tok, err := dec.Token()
	if err != nil {
		return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		if ok && delim == '[' {
			if err := skipJSONContainer(dec); err != nil {
				return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
			}
		}
		if isBatchSubmit && *ambiguousMsg == "" {
			*ambiguousMsg = "session request denied: batch request item must be an object"
		}
		return nil
	}
	itemModelCount := 0
	itemHasModel := false
	paramsCount := 0
	bodyCount := 0
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		key, ok := keyTok.(string)
		if !ok {
			return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		switch {
		case strings.EqualFold(key, "model"):
			itemModelCount++
			if key != "model" && *ambiguousMsg == "" {
				*ambiguousMsg = "session request denied: request uses non-canonical model field"
			}
			found, err := readModelToken(dec, batchModels, ambiguousMsg)
			if err != nil {
				return err
			}
			if found {
				itemHasModel = true
			}
		case strings.EqualFold(key, "params"), strings.EqualFold(key, "body"):
			isParams := strings.EqualFold(key, "params")
			if isParams {
				paramsCount++
				if isBatchSubmit && key != "params" && *ambiguousMsg == "" {
					*ambiguousMsg = "session request denied: batch request uses non-canonical params field"
				}
				if paramsCount > 1 && *ambiguousMsg == "" {
					*ambiguousMsg = "session request denied: batch request item names multiple params fields"
				}
			} else {
				bodyCount++
				if isBatchSubmit && key != "body" && *ambiguousMsg == "" {
					*ambiguousMsg = "session request denied: batch request uses non-canonical body field"
				}
				if bodyCount > 1 && *ambiguousMsg == "" {
					*ambiguousMsg = "session request denied: batch request item names multiple body fields"
				}
			}
			count, found, err := walkObjectForModel(dec, batchModels, ambiguousMsg)
			if err != nil {
				return err
			}
			itemModelCount += count
			if found {
				itemHasModel = true
			}
		default:
			if err := skipJSONValue(dec); err != nil {
				return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
			}
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if itemModelCount > 1 && *ambiguousMsg == "" {
		*ambiguousMsg = "session request denied: request names multiple model fields"
	} else if isBatchSubmit && !itemHasModel && *ambiguousMsg == "" {
		*ambiguousMsg = "session request denied: batch request item is missing model"
	}
	return nil
}

func walkObjectForModel(dec *json.Decoder, dst *[]string, ambiguousMsg *string) (modelCount int, found bool, err error) {
	tok, err := dec.Token()
	if err != nil {
		return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		if ok && delim == '[' {
			if err := skipJSONContainer(dec); err != nil {
				return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
			}
		}
		return 0, false, nil
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		key, ok := keyTok.(string)
		if !ok {
			return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
		if strings.EqualFold(key, "model") {
			modelCount++
			if key != "model" && *ambiguousMsg == "" {
				*ambiguousMsg = "session request denied: request uses non-canonical model field"
			}
			hasVal, err := readModelToken(dec, dst, ambiguousMsg)
			if err != nil {
				return 0, false, err
			}
			if hasVal {
				found = true
			}
			continue
		}
		if err := skipJSONValue(dec); err != nil {
			return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return 0, false, &requestModelError{msg: "session request denied: malformed JSON body prevents model verification"}
	}
	return modelCount, found, nil
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); ok && (d == '{' || d == '[') {
		return skipJSONContainer(dec)
	}
	return nil
}

func skipJSONContainer(dec *json.Decoder) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}

// queryModels extracts any model named in u's query string ("?model=<m>") and rejects
// non-canonical keys, empty values, duplicate parameters, or malformed query syntax.
func queryModels(u *url.URL) ([]string, string, error) {
	if u == nil || u.RawQuery == "" {
		return nil, "", nil
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, "", &requestModelError{msg: "session request denied: malformed query string prevents model verification"}
	}
	var models []string
	var ambiguousMsg string
	for k, vals := range q {
		if !strings.EqualFold(strings.TrimSpace(k), "model") {
			continue
		}
		if k != "model" && ambiguousMsg == "" {
			ambiguousMsg = "session request denied: request uses non-canonical query model parameter"
		}
		if len(vals) != 1 && ambiguousMsg == "" {
			ambiguousMsg = "session request denied: request names multiple query model parameters"
		}
		for _, v := range vals {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				models = append(models, trimmed)
			} else if ambiguousMsg == "" {
				ambiguousMsg = "session request denied: query model parameter is empty"
			}
		}
	}
	return models, ambiguousMsg, nil
}

// pathModels extracts every model named by a provider's request path after "model/" (AWS
// Bedrock), "models/" (Gemini/Vertex), or "deployments/" (Azure). Double slashes, matrix
// parameters (";"), percent-encoded slashes/backslashes/semicolons/NULs, dot-segments
// (literal, percent-encoded, or double-encoded), and invalid escapes fail closed so path
// normalization differences cannot smuggle a forbidden model past the proxy.
func pathModels(u *url.URL) ([]string, error) {
	if u == nil {
		return nil, nil
	}
	escaped := u.EscapedPath()
	for _, candidate := range []string{u.Path, u.RawPath, escaped} {
		if candidate == "" {
			continue
		}
		lower := strings.ToLower(candidate)
		if strings.Contains(candidate, "//") ||
			strings.Contains(candidate, ";") ||
			strings.Contains(lower, "%2f") ||
			strings.Contains(lower, "%5c") ||
			strings.Contains(lower, "%00") ||
			strings.Contains(lower, "%3b") ||
			strings.Contains(lower, "%252e") {
			return nil, &requestModelError{msg: "session request denied: request path cannot be verified"}
		}
	}
	rawParts := strings.Split(escaped, "/")
	parts := make([]string, len(rawParts))
	for i, raw := range rawParts {
		seg, err := url.PathUnescape(raw)
		if err != nil || strings.ContainsAny(seg, "/\\;\x00") {
			return nil, &requestModelError{msg: "session request denied: request path cannot be verified"}
		}
		if seg == "." || seg == ".." {
			return nil, &requestModelError{msg: "session request denied: request path traversal is not allowed"}
		}
		if seg2, err2 := url.PathUnescape(seg); err2 == nil && (seg2 == "." || seg2 == "..") {
			return nil, &requestModelError{msg: "session request denied: request path traversal is not allowed"}
		}
		parts[i] = seg
	}
	var out []string
	for i := 0; i+1 < len(parts); i++ {
		switch strings.ToLower(parts[i]) {
		case "model":
			// AWS Bedrock: /model/{modelId}/invoke, /invoke-with-response-stream, /converse,
			// /converse-stream. Keep colons intact (version suffixes like :0 and ARNs).
			if seg := strings.TrimSpace(parts[i+1]); seg != "" {
				out = append(out, seg)
			}
		case "models", "deployments":
			seg := parts[i+1]
			if j := strings.IndexByte(seg, ':'); j >= 0 {
				seg = seg[:j]
			}
			if seg = strings.TrimSpace(seg); seg != "" {
				out = append(out, seg)
			}
		}
	}
	return out, nil
}
