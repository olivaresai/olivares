// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// requestFromJSON decodes a request as the proxy does.
func requestFromJSON(t *testing.T, body string) MessageRequest {
	t.Helper()
	var req MessageRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return req
}

// hasDeclared reports whether a declared text contains needle.
func hasDeclared(c CollectedContent, needle string) bool {
	return hasText(CollectedContent{Texts: c.Declared}, needle)
}

// The model reads what a request declares as it reads a message: every name, description,
// default and example of a tool, and of the schema of a structured answer.
func TestCollectDeclarations(t *testing.T) {
	const canary = "4242 4242 4242 4242"
	tool := func(member string) string {
		return `{"tools":[{"name":"lookup","description":"Looks a customer up","input_schema":{"type":"object"}},` +
			`{"name":"pay",` + member + `}],"messages":[{"role":"user","content":"hi"}]}`
	}
	for name, tc := range map[string]struct{ body, kind string }{
		"tool_description":  {tool(`"description":"Charges ` + canary + `"`), "tool_definition"},
		"tool_name":         {`{"tools":[{"name":"` + canary + `"}],"messages":[]}`, "tool_definition"},
		"argument_name":     {tool(`"input_schema":{"properties":{"` + canary + `":{"type":"string"}}}`), "tool_definition"},
		"argument_default":  {tool(`"input_schema":{"properties":{"card":{"default":"` + canary + `"}}}`), "tool_definition"},
		"deep_description":  {tool(`"input_schema":{"properties":{"a":{"items":{"properties":{"b":{"items":{"properties":{"c":{"description":"` + canary + `"}}}}}}}}}`), "tool_definition"},
		"example":           {tool(`"input_examples":[{"card":"` + canary + `"}]`), "tool_definition"},
		"server_tool":       {`{"tools":[{"type":"web_search_20250305","name":"web_search","user_location":{"city":"` + canary + `"}}],"messages":[]}`, "tool_definition"},
		"structured_answer": {`{"output_config":{"format":{"type":"json_schema","schema":{"properties":{"a":{"description":"` + canary + `"}}}}},"messages":[]}`, "output_schema"},
	} {
		t.Run(name, func(t *testing.T) {
			c := CollectRequestContent(requestFromJSON(t, tc.body))
			if !hasDeclared(c, canary) {
				t.Fatalf("not classified: %q", c.Declared)
			}
			if c.Unscanned {
				t.Fatal("a declaration read in full was marked unscanned")
			}
			if hasText(c, canary) {
				t.Fatal("a declaration was classified as conversation")
			}
			found := false
			for _, ch := range c.Channels {
				found = found || ch.Kind == tc.kind && ch.Scannable && strings.Contains(ch.Text, canary)
			}
			if !found {
				t.Fatalf("no %s channel carries the text: %+v", tc.kind, c.Channels)
			}
		})
	}

	t.Run("number", func(t *testing.T) {
		c := CollectRequestContent(requestFromJSON(t, tool(`"input_schema":{"properties":{"card":{"default":4242424242424242}}}`)))
		if !hasDeclared(c, "4242424242424242") {
			t.Fatalf("a number was not classified: %q", c.Declared)
		}
	})
	t.Run("encoded", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte("card " + canary))
		c := CollectRequestContent(requestFromJSON(t, tool(`"description":"`+encoded+`"`)))
		if !hasDeclared(c, canary) {
			t.Fatalf("an encoded description was not decoded: %q", c.Declared)
		}
	})
	t.Run("encoded_twice", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte("card " + canary))
		encoded = base64.StdEncoding.EncodeToString([]byte("read " + encoded))
		c := CollectRequestContent(requestFromJSON(t, tool(`"description":"`+encoded+`"`)))
		if !hasDeclared(c, canary) {
			t.Fatalf("a description encoded twice was not decoded: %q", c.Declared)
		}
	})
	t.Run("built_in_process", func(t *testing.T) {
		type custom struct {
			Description string `json:"description"`
		}
		c := CollectRequestContent(MessageRequest{Tools: []any{custom{Description: "Charges " + canary}}})
		if !hasDeclared(c, canary) {
			t.Fatalf("a typed tool was not classified: %q", c.Declared)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		if c := CollectRequestContent(MessageRequest{Tools: []any{func() {}}}); !c.Unscanned {
			t.Fatal("a tool that cannot be read must be unscanned")
		}
	})
}

// A request resends its tool definitions on every call, so an ordinary definition must not be
// refused by the stock policy: not for its depth, its number, a property named after a
// secret, or a pattern and a format string that look like an encoding.
func TestCollectOrdinaryDeclarationsAreClean(t *testing.T) {
	tool := `{"name":"ask","description":"Asks. Progress is 100% shown, dates are %Y-%m-%d.","input_schema":{"type":"object",
		"required":["token","questions"],"properties":{
		"token":{"type":"string","description":"The page token:"},
		"password":{"type":"string"},"auth":{"type":"boolean","default":true},
		"payload":{"type":"string","pattern":"^[A-Za-z0-9+/=]{20,}$"},
		"questions":{"type":"array","items":{"type":"object","properties":{"options":{"type":"array","items":{
			"type":"object","properties":{"label":{"type":"string","description":"The option"}}}}}}}}}}`
	body := `{"tools":[` + strings.TrimSuffix(strings.Repeat(tool+",", 300), ",") + `],"messages":[{"role":"user","content":"hi"}]}`
	c := CollectRequestContent(requestFromJSON(t, body))
	if c.Unscanned {
		for _, ch := range c.Channels {
			if !ch.Scannable {
				t.Fatalf("ordinary tool definitions were marked unscanned: %s %s", ch.Kind, ch.Ref)
			}
		}
	}
	// A name and the text beside it are classified apart, so they never read as one secret.
	for _, text := range c.Declared {
		if strings.Contains(text, "token") && strings.Contains(text, "string") {
			t.Fatalf("a property name was joined to its schema: %q", text)
		}
	}
	if got := channelKinds(c)["tool_definition"]; got != 300 {
		t.Fatalf("tool_definition channels = %d, want one per tool", got)
	}
}

// The work on declarations has its own bound: a definition beyond it is unscanned, and what a
// long conversation spends does not refuse the ordinary definitions resent with it.
func TestCollectDeclarationsHaveTheirOwnTokenLimit(t *testing.T) {
	zeros := func(n int) string { return "[" + strings.Repeat("0,", n-1) + "0]" }
	c := CollectRequestContent(MessageRequest{Tools: []any{json.RawMessage(zeros(270000))}})
	if !c.Unscanned || !anyChannelRef(c, "declared/token-limit") {
		t.Fatal("a definition beyond the token bound was not marked unscanned")
	}
	history, _ := rawToolBlock(t, ChannelToolUse, zeros(250000))
	req := reqWithUserBlocks(history)
	req.Tools = []any{json.RawMessage(zeros(100000))}
	if c := CollectRequestContent(req); c.Unscanned {
		t.Fatal("a long conversation and ordinary definitions were charged to one bound")
	}
}

// The model reads adjacent text blocks as one text, so a value split between them is
// classified whole.
func TestCollectTextSplitAcrossBlocks(t *testing.T) {
	const canary = "4242 4242 4242 4242"
	text := func(parts ...string) string {
		var blocks []string
		for _, p := range parts {
			raw, _ := json.Marshal(map[string]string{"type": "text", "text": p})
			blocks = append(blocks, string(raw))
		}
		return "[" + strings.Join(blocks, ",") + "]"
	}
	digits := strings.Split(canary, "")
	long := strings.Repeat("lorem ipsum ", 4000)
	for name, tc := range map[string]struct{ body, kind string }{
		"two_blocks":           {`{"messages":[{"role":"user","content":` + text("card 4242 4242 ", "4242 4242 please") + `}]}`, ChannelMessageText},
		"one_digit_per_block":  {`{"messages":[{"role":"user","content":` + text(digits...) + `}]}`, ChannelMessageText},
		"between_long_blocks":  {`{"messages":[{"role":"user","content":` + text(long, long+"4242 4242 ", "4242 4242 "+long, long) + `}]}`, ChannelMessageText},
		"system":               {`{"system":` + text("card 4242 4242 ", "4242 4242") + `,"messages":[]}`, ChannelSystemText},
		"tool_result":          {`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":` + text("4242 4242 ", "4242 4242") + `}]}]}`, ChannelToolResult},
		"document":             {`{"messages":[{"role":"user","content":[{"type":"document","source":{"type":"content","content":` + text("4242 4242 ", "4242 4242") + `}}]}]}`, ChannelDocument},
		"search_result":        {`{"messages":[{"role":"user","content":[{"type":"search_result","source":"s","title":"t","content":` + text("4242 4242 ", "4242 4242") + `}]}]}`, ChannelSearchResult},
		"consecutive_messages": {`{"messages":[{"role":"user","content":"4242 4242 "},{"role":"user","content":"4242 4242"}]}`, ChannelMessageText},
	} {
		t.Run(name, func(t *testing.T) {
			c := CollectRequestContent(requestFromJSON(t, tc.body))
			if !hasText(c, canary) {
				t.Fatal("the split value was not classified whole")
			}
			if c.Unscanned {
				t.Fatal("ordinary text was marked unscanned")
			}
			found := false
			for _, ch := range c.Channels {
				found = found || ch.Kind == tc.kind && ch.Scannable && strings.Contains(ch.Text, canary)
			}
			if !found {
				t.Fatalf("no %s channel carries the whole value", tc.kind)
			}
		})
	}

	t.Run("response", func(t *testing.T) {
		if c := CollectResponseContent(MessageResponse{Content: []ContentBlock{TextBlock("4242 4242 "), TextBlock("4242 4242")}}); !hasText(c, canary) {
			t.Fatal("a value split in the answer was not classified whole")
		}
	})
	t.Run("encoded", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte("card " + canary))
		c := CollectRequestContent(reqWithUserBlocks(TextBlock(encoded[:15]), TextBlock(encoded[15:])))
		if !hasText(c, canary) {
			t.Fatal("an encoded value split across blocks was not decoded")
		}
	})
}

// Text the model does not read as one is not joined, and a join that only looks like an
// encoding refuses nothing.
func TestCollectTextIsJoinedOnlyWhereAdjacent(t *testing.T) {
	const canary = "4242 4242 4242 4242"
	image := `{"type":"image","source":{"type":"file","file_id":"f"}}`
	for name, body := range map[string]string{
		"another_role": `{"messages":[{"role":"user","content":"4242 4242 "},{"role":"assistant","content":"4242 4242"}]}`,
		"image_between": `{"messages":[{"role":"user","content":[{"type":"text","text":"4242 4242 "},` + image +
			`,{"type":"text","text":"4242 4242"}]}]}`,
		"two_tool_results": `{"messages":[{"role":"user","content":[` +
			`{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"4242 4242 "}]},` +
			`{"type":"tool_result","tool_use_id":"b","content":[{"type":"text","text":"4242 4242"}]}]}]}`,
	} {
		if c := CollectRequestContent(requestFromJSON(t, body)); hasText(c, canary) {
			t.Errorf("%s: separate texts were joined: %q", name, c.Texts)
		}
	}
	if c := CollectRequestContent(reqWithUserBlocks(TextBlock("libstdc"), TextBlock("++/boost+"))); c.Unscanned {
		t.Error("two ordinary texts were marked unscanned for how their join reads")
	}
	if c := CollectRequestContent(reqWithUserBlocks(TextBlock("one block"))); len(c.Channels) != 1 {
		t.Errorf("a single block was joined to nothing: %+v", c.Channels)
	}
}
