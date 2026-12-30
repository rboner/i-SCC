package mockclaude

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const goodSchema = `{"type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"type":["string","null"]}}}`

func body(schema, more string) string {
	return `{"model":"m","max_tokens":10,"stream":true,"messages":[{"role":"user","content":[{"type":"text","text":"q"}]}],` +
		`"output_config":{"effort":"low","format":{"type":"json_schema","schema":` + schema + `}}` + more + `}`
}

func post(t *testing.T, reply Reply, request string, headers ...string) (int, string) {
	t.Helper()
	server := httptest.NewServer(Handler(func(Request) Reply { return reply }))
	defer server.Close()
	r, err := http.NewRequest("POST", server.URL+"/v1/messages", strings.NewReader(request))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("x-api-key", "k")
	r.Header.Set("anthropic-version", "2026-10-21")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Del(headers[i])
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	all, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(all)
}

// The mock refuses what the real API refuses. Otherwise a request that only
// the mock takes would pass every test and fail with the first real key.
func TestTheMockRefusesWhatTheRealAPIRefuses(t *testing.T) {
	good := Reply{Text: `{"a": "x"}`}
	if status, said := post(t, good, body(goodSchema, "")); status != http.StatusOK || !strings.Contains(said, "message_stop") {
		t.Fatalf("a request that is in order: %d %s", status, said)
	}
	for what, schema := range map[string]string{
		"a keyword that is not taken":              `{"type":"object","additionalProperties":false,"properties":{"a":{"type":"integer","minimum":1}}}`,
		"oneOf":                                    `{"oneOf":[{"type":"string"}]}`,
		"an object that takes more":                `{"type":"object","properties":{"a":{"type":"string"}}}`,
		"anyOf next to a type":                     `{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string","anyOf":[{"type":"string"}]}}}`,
		"a list of at least two":                   `{"type":"array","minItems":2,"items":{"type":"string"}}`,
		"a mistake deep inside a list of branches": `{"anyOf":[{"type":"null"},{"type":"array","items":{"type":"string","maxLength":3}}]}`,
		"a required field that is none":            `{"type":"object","additionalProperties":false,"required":["b"],"properties":{"a":{"type":"string"}}}`,
		"no schema":                                `{}`,
	} {
		if status, said := post(t, good, body(schema, "")); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", what, status, said)
		}
	}
	for what, more := range map[string]string{
		"a temperature":         `,"temperature":0`,
		"thinking switched off": `,"thinking":{"type":"disabled"}`,
		"a field nobody knows":  `,"output_format":{}`,
	} {
		if status, said := post(t, good, body(goodSchema, more)); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", what, status, said)
		}
	}
	prefilled := strings.Replace(body(goodSchema, ""), `}]}],`, `}]},{"role":"assistant","content":[{"type":"text","text":"{"}]}],`, 1)
	if status, said := post(t, good, prefilled); status != http.StatusBadRequest {
		t.Errorf("a last word of the assistant: %d %s, want 400", status, said)
	}
	if status, _ := post(t, good, body(goodSchema, ""), "x-api-key", ""); status != http.StatusUnauthorized {
		t.Errorf("without a key: %d, want 401", status)
	}
	if status, _ := post(t, good, body(goodSchema, ""), "anthropic-version", ""); status != http.StatusBadRequest {
		t.Errorf("without a version: %d, want 400", status)
	}
}

// The mock keeps the promise of the real API: a whole answer follows the
// schema. An answer that ended some other way promises nothing.
func TestAWholeAnswerFollowsTheSchema(t *testing.T) {
	for _, text := range []string{`{"a": 1}`, `{"a": "x", "b": "y"}`, `{}`, `{"a": "x"`, `[]`} {
		if status, said := post(t, Reply{Text: text}, body(goodSchema, "")); status != http.StatusInternalServerError {
			t.Errorf("%s: %d %s, want the mock to say that its answer is wrong", text, status, said)
		}
		if status, _ := post(t, Reply{Text: text, StopReason: "max_tokens"}, body(goodSchema, "")); status != http.StatusOK {
			t.Errorf("%s, cut off: %d, want 200", text, status)
		}
	}
}

func TestMatch(t *testing.T) {
	const schema = `{"type":"object","additionalProperties":false,"required":["kind","n","list"],"properties":{
		"kind":{"type":"string","enum":["x","y"]},"n":{"anyOf":[{"type":"integer"},{"type":"null"}]},
		"list":{"type":"array","minItems":1,"items":{"type":"string"}}}}`
	var s map[string]any
	if err := json.Unmarshal([]byte(schema), &s); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{
		`{"kind":"x","n":3,"list":["a"]}`:     true,
		`{"kind":"y","n":null,"list":["a"]}`:  true,
		`{"kind":"z","n":3,"list":["a"]}`:     false,
		`{"kind":"x","n":3.5,"list":["a"]}`:   false,
		`{"kind":"x","n":"3","list":["a"]}`:   false,
		`{"kind":"x","n":3,"list":[]}`:        false,
		`{"kind":"x","n":3,"list":["a",1]}`:   false,
		`{"kind":"x","n":3}`:                  false,
		`{"kind":null,"n":3,"list":["a"]}`:    false,
		`{"kind":"x","n":3,"list":{"0":"a"}}`: false,
	} {
		if err := follows(s, text); (err == nil) != want {
			t.Errorf("%s: %v, want it to follow: %v", text, err, want)
		}
	}
}
