package minisearch

// These tests compare go-minisearch with MiniSearch, the JavaScript library it
// ports, by running testdata/js/compat.mjs with Node.js. They are skipped when
// Node.js or the npm package is missing. To run them:
//
//	cd testdata/js && npm install
//
// Set MINISEARCH_REQUIRE_JS=1 to make a missing setup a failure (CI does).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func requireJS(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err == nil {
		if _, err = os.Stat(filepath.Join("testdata", "js", "node_modules", "minisearch")); err == nil {
			return node
		}
	}
	if os.Getenv("MINISEARCH_REQUIRE_JS") != "" {
		t.Fatalf("Node.js and testdata/js/node_modules/minisearch are required: %v", err)
	}
	t.Skip("Node.js or the minisearch npm package is not installed")
	return ""
}

type jsResult struct {
	ID         any                 `json:"id"`
	Score      float64             `json:"score"`
	Terms      []string            `json:"terms"`
	QueryTerms []string            `json:"query_terms"`
	Match      map[string][]string `json:"match"`
}

type jsOutput struct {
	IndexJSON     string         `json:"index_json"`
	DocumentCount int            `json:"document_count"`
	TermCount     int            `json:"term_count"`
	Results       [][]jsResult   `json:"results"`
	Suggestions   [][]Suggestion `json:"suggestions"`
	Tokens        [][]string     `json:"tokens"`
	Lowered       []string       `json:"lowered"`
	Numbers       []string       `json:"numbers"`
}

func runJS(t *testing.T, scenario map[string]any) jsOutput {
	t.Helper()
	node := requireJS(t)
	input, err := json.Marshal(scenario)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "compat.mjs")
	cmd.Dir = filepath.Join("testdata", "js")
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, stderr.String())
	}
	var res jsOutput
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&res); err != nil {
		t.Fatal(err)
	}
	return res
}

var corpusWords = strings.Fields(
	"search engine index query fuzzy prefix term document field score rank boost " +
		"python javascript rust go golang browser server static site docs guide tutorial api " +
		"summer summit sum sun sunny zen zenith art artist archery motorcycle maintenance " +
		"café naïve résumé über straße ΣΟΦΙΑ ΟΔΟΣ İstanbul 東京 اردو don't e-mail co-op 2024 v1.2 C++ #tag 😀emoji 😀emojis")

func makeDocuments(n int, seed int64) []Document {
	rng := rand.New(rand.NewSource(seed))
	pick := func(lo, hi int) string {
		words := make([]string, lo+rng.Intn(hi-lo+1))
		for i := range words {
			words[i] = corpusWords[rng.Intn(len(corpusWords))]
		}
		return strings.Join(words, " ")
	}
	endings := []string{".", "!", "...", " — end", ", (note)"}
	docs := make([]Document, 0, n)
	for i := 0; i < n; i++ {
		doc := Document{"title": titleCase(pick(1, 5)), "text": pick(0, 30), "rank": 1 + rng.Intn(5)}
		if i%3 == 0 {
			doc["id"] = i
		} else {
			doc["id"] = fmt.Sprintf("doc-%d", i)
		}
		if rng.Float64() < 0.3 {
			doc["text"] = doc["text"].(string) + endings[rng.Intn(len(endings))]
		}
		if rng.Float64() < 0.15 {
			delete(doc, "title")
		}
		if rng.Float64() < 0.1 {
			doc["text"] = ""
		}
		docs = append(docs, doc)
	}
	return docs
}

// titleCase upper-cases the first letter of each word.
func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

type compatQuery struct {
	query   any // string, "*WILDCARD*" or map with "queries"
	options map[string]any
}

var compatQueries = []compatQuery{
	{"zen art", nil},
	{"SEARCH engine", nil},
	{"sum", map[string]any{"prefix": true}},
	{"sum", map[string]any{"fuzzy": 1}},
	{"sum", map[string]any{"prefix": true, "fuzzy": 1}},
	{"serch engin", map[string]any{"fuzzy": 0.2}},
	{"zenit artst", map[string]any{"fuzzy": 0.3, "prefix": true}},
	{"motorcycle archery", map[string]any{"combine_with": "AND"}},
	{"python", map[string]any{"combine_with": "and_not"}},
	{"python rust", map[string]any{"combine_with": "and_not"}},
	{"docs guide", map[string]any{"fields": []string{"title"}}},
	{"docs guide", map[string]any{"boost": map[string]any{"title": 3}}},
	{"art", map[string]any{"prefix": true, "weights": map[string]any{"prefix": 0.9, "fuzzy": 0.1}}},
	{"index", map[string]any{"bm25": map[string]any{"k": 1.5, "b": 0.5, "d": 0.2}}},
	{"tutorial api", map[string]any{"prefix": "last"}},
	{"café über", nil},
	{"東京", nil},
	{"σοφια οδος", nil},
	{"i̇stanbul", nil},
	{"😀emoj", map[string]any{"prefix": true, "fuzzy": 2}},
	{"don't e-mail", nil},
	{"go", map[string]any{"prefix": true}},
	{"zen", map[string]any{"boost_document_field": "rank"}},
	{"art", map[string]any{"filter_eq": []any{"rank", 3}}},
	{"zenith artist", map[string]any{"fuzzy": 2, "max_fuzzy": 1}},
	{"zenith artist", map[string]any{"fuzzy": 0.5, "max_fuzzy": 1}},
	{map[string]any{"combine_with": "and", "queries": []any{"python", map[string]any{"queries": []any{"rust", "javascript"}, "prefix": true}}}, nil},
	{map[string]any{"combine_with": "and_not", "queries": []any{"*WILDCARD*", "python"}}, nil},
	{map[string]any{"queries": []any{"sun", "summer"}}, map[string]any{"combine_with": "and"}},
	{"*WILDCARD*", nil},
	{"*WILDCARD*", map[string]any{"boost_document_field": "rank"}},
}

var compatSuggestions = []compatQuery{
	{"zen ar", nil},
	{"sea", nil},
	{"serch eng", map[string]any{"fuzzy": 0.2}},
	{"python ja", map[string]any{"combine_with": "or"}},
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case float64:
		return x
	}
	panic(fmt.Sprintf("not a number: %#v", v))
}

func goOptions(opts map[string]any) []SearchOption {
	var out []SearchOption
	for k, v := range opts {
		switch k {
		case "prefix":
			if v == "last" {
				out = append(out, PrefixFunc(func(term string, i int, terms []string) bool { return i == len(terms)-1 }))
			} else {
				out = append(out, Prefix(v.(bool)))
			}
		case "fuzzy":
			out = append(out, Fuzzy(toFloat(v)))
		case "max_fuzzy":
			out = append(out, MaxFuzzy(toFloat(v)))
		case "combine_with":
			out = append(out, CombineWith(Combinator(v.(string))))
		case "fields":
			out = append(out, Fields(v.([]string)...))
		case "boost":
			b := map[string]float64{}
			for f, x := range v.(map[string]any) {
				b[f] = toFloat(x)
			}
			out = append(out, Boost(b))
		case "weights":
			w := v.(map[string]any)
			out = append(out, Weights(toFloat(w["fuzzy"]), toFloat(w["prefix"])))
		case "bm25":
			p := v.(map[string]any)
			out = append(out, BM25(BM25Params{K: toFloat(p["k"]), B: toFloat(p["b"]), D: toFloat(p["d"])}))
		case "boost_document_field":
			name := v.(string)
			out = append(out, BoostDocument(func(id any, term string, stored map[string]any) float64 {
				if stored == nil {
					return 1
				}
				return toFloat(stored[name])
			}))
		case "filter_eq":
			pair := v.([]any)
			out = append(out, Filter(func(r SearchResult) bool {
				return r.Stored != nil && toFloat(r.Stored[pair[0].(string)]) == toFloat(pair[1])
			}))
		case "queries":
		default:
			panic("unknown option " + k)
		}
	}
	return out
}

func goQuery(q any) Query {
	switch x := q.(type) {
	case string:
		if x == "*WILDCARD*" {
			return Wildcard
		}
		return Text(x)
	case map[string]any:
		subs := x["queries"].([]any)
		qs := make([]Query, len(subs))
		for i, s := range subs {
			qs[i] = goQuery(s)
		}
		return Group(qs, goOptions(x)...)
	}
	panic("bad query")
}

func numberValue(v any) any {
	if n, ok := v.(json.Number); ok {
		f, _ := n.Float64()
		return f
	}
	return v
}

func closeEnough(a, b float64) bool {
	if a == b {
		return true
	}
	return math.Abs(a-b) <= 1e-9*math.Max(math.Abs(a), math.Abs(b))
}

func sameStrings(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func compareResults(t *testing.T, label string, got []SearchResult, want []jsResult) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d results, JavaScript has %d", label, len(got), len(want))
		return
	}
	for i := range got {
		g, w := got[i], want[i]
		gid, _ := idKey(g.ID)
		wid, _ := idKey(numberValue(w.ID))
		if gid != wid {
			t.Errorf("%s: result %d is %v, JavaScript has %v", label, i, g.ID, w.ID)
			return
		}
		if !closeEnough(g.Score, w.Score) {
			t.Errorf("%s: result %d (%v) score %v, JavaScript has %v", label, i, g.ID, g.Score, w.Score)
		}
		if !sameStrings(g.Terms, w.Terms) || !sameStrings(g.QueryTerms, w.QueryTerms) {
			t.Errorf("%s: result %d terms %v/%v, JavaScript has %v/%v", label, i, g.Terms, g.QueryTerms, w.Terms, w.QueryTerms)
		}
		if len(g.Match) != len(w.Match) {
			t.Errorf("%s: result %d match %v, JavaScript has %v", label, i, g.Match, w.Match)
		}
		for k, fields := range w.Match {
			if !sameStrings(g.Match[k], fields) {
				t.Errorf("%s: result %d match[%q] %v, JavaScript has %v", label, i, k, g.Match[k], fields)
			}
		}
	}
}

func compareSuggestions(t *testing.T, label string, got, want []Suggestion) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d suggestions, JavaScript has %d", label, len(got), len(want))
		return
	}
	for i := range got {
		if got[i].Suggestion != want[i].Suggestion || !closeEnough(got[i].Score, want[i].Score) || !sameStrings(got[i].Terms, want[i].Terms) {
			t.Errorf("%s: suggestion %d %+v, JavaScript has %+v", label, i, got[i], want[i])
		}
	}
}

func scenarioQueries(qs []compatQuery) []map[string]any {
	out := make([]map[string]any, len(qs))
	for i, q := range qs {
		opts := q.options
		if opts == nil {
			opts = map[string]any{}
		}
		out[i] = map[string]any{"query": q.query, "options": opts}
	}
	return out
}

var compatIndexOptions = map[string]any{"fields": []string{"title", "text"}, "store_fields": []string{"title", "rank"}}

func newCompatIndex(t *testing.T) *MiniSearch[Document] {
	t.Helper()
	ms, err := New(Options[Document]{Fields: []string{"title", "text"}, StoreFields: []string{"title", "rank"}, DisableAutoVacuum: true})
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

// normalizeJSON parses an index and sorts nothing: the key order must match too.
func canonicalIndex(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func checkAgainstJS(t *testing.T, ms *MiniSearch[Document], js jsOutput, label string) {
	t.Helper()
	for i, q := range compatQueries {
		got := ms.SearchQuery(goQuery(q.query), goOptions(q.options)...)
		compareResults(t, fmt.Sprintf("%s query %d %v %v", label, i, q.query, q.options), got, js.Results[i])
	}
	for i, q := range compatSuggestions {
		got := ms.AutoSuggest(q.query.(string), goOptions(q.options)...)
		compareSuggestions(t, fmt.Sprintf("%s suggestion %q", label, q.query), got, js.Suggestions[i])
	}
	if ms.DocumentCount() != js.DocumentCount || ms.TermCount() != js.TermCount {
		t.Errorf("%s: counts %d/%d, JavaScript has %d/%d", label, ms.DocumentCount(), ms.TermCount(), js.DocumentCount, js.TermCount)
	}
}

func TestCompatSearchAndSerialize(t *testing.T) {
	docs := makeDocuments(250, 7)
	js := runJS(t, map[string]any{
		"options":     compatIndexOptions,
		"operations":  []any{map[string]any{"op": "add_all", "documents": docs}},
		"queries":     scenarioQueries(compatQueries),
		"suggestions": scenarioQueries(compatSuggestions),
	})
	ms := newCompatIndex(t)
	if err := ms.AddAll(docs); err != nil {
		t.Fatal(err)
	}
	checkAgainstJS(t, ms, js, "live")

	data, err := ms.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(canonicalIndex(t, data), canonicalIndex(t, []byte(js.IndexJSON))) {
		t.Errorf("serialized index differs from JavaScript's")
	}
	if !jsonKeyOrderEqual(t, data, []byte(js.IndexJSON)) {
		t.Errorf("serialized index key order differs from JavaScript's")
	}

	// Loading reinserts terms in serialized order, which can change the
	// order of equal-score results, so compare a loaded index with a loaded one.
	jsLoaded := runJS(t, map[string]any{
		"options":     compatIndexOptions,
		"index_json":  js.IndexJSON,
		"queries":     scenarioQueries(compatQueries),
		"suggestions": scenarioQueries(compatSuggestions),
	})
	loadOpts := Options[Document]{Fields: []string{"title", "text"}, StoreFields: []string{"title", "rank"}, DisableAutoVacuum: true}

	// An index written by JavaScript loads in Go and gives the same answers.
	fromJS, err := LoadJSON([]byte(js.IndexJSON), loadOpts)
	if err != nil {
		t.Fatal(err)
	}
	checkAgainstJS(t, fromJS, jsLoaded, "JS index loaded in Go")

	// An index written by Go loads back in Go and in JavaScript alike.
	fromGo, err := LoadJSON(data, loadOpts)
	if err != nil {
		t.Fatal(err)
	}
	checkAgainstJS(t, fromGo, jsLoaded, "Go index loaded in Go")
	again, _ := fromGo.MarshalJSON()
	if !jsonKeyOrderEqual(t, again, []byte(jsLoaded.IndexJSON)) {
		t.Errorf("re-serialized index differs from JavaScript's")
	}
}

// jsonKeyOrderEqual compares two JSON texts token by token, so object key
// order counts.
func jsonKeyOrderEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	ta, tb := tokens(t, a), tokens(t, b)
	if len(ta) != len(tb) {
		if dir := os.Getenv("MINISEARCH_DUMP"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "go.json"), a, 0o644)
			_ = os.WriteFile(filepath.Join(dir, "js.json"), b, 0o644)
		}
		t.Logf("token counts differ: %d vs %d", len(ta), len(tb))
		return false
	}
	for i := range ta {
		if fmt.Sprint(ta[i]) != fmt.Sprint(tb[i]) {
			t.Logf("first difference at token %d: %v vs %v", i, ta[i], tb[i])
			return false
		}
	}
	return true
}

func tokens(t *testing.T, data []byte) []any {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out []any
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		out = append(out, tok)
	}
	return out
}

func TestCompatChangesAndVacuum(t *testing.T) {
	docs := makeDocuments(120, 11)
	var removed []Document
	var discarded []any
	for i, d := range docs {
		switch i % 7 {
		case 1:
			removed = append(removed, d)
		case 3:
			discarded = append(discarded, d["id"])
		}
	}
	replacement := Document{"id": docs[5]["id"], "title": "Zen And The Art Of Search", "text": "summer sun zen art", "rank": 5}
	ops := []any{map[string]any{"op": "add_all", "documents": docs}}
	for _, d := range removed {
		ops = append(ops, map[string]any{"op": "remove", "document": d})
	}
	for _, id := range discarded {
		ops = append(ops, map[string]any{"op": "discard", "id": id})
	}
	ops = append(ops, map[string]any{"op": "replace", "document": replacement})

	t.Run("before vacuum", func(t *testing.T) {
		js := runJS(t, map[string]any{"options": compatIndexOptions, "operations": ops, "queries": scenarioQueries(compatQueries), "suggestions": scenarioQueries(compatSuggestions)})
		ms := newCompatIndex(t)
		applyOps(t, ms, docs, removed, discarded, replacement)
		// Searching cleans up discarded documents it meets, as in MiniSearch,
		// and the JavaScript side serializes after searching.
		checkAgainstJS(t, ms, js, "changed")
		data, _ := ms.MarshalJSON()
		if !jsonKeyOrderEqual(t, data, []byte(js.IndexJSON)) {
			t.Errorf("serialized index differs from JavaScript's")
		}
	})
	t.Run("after vacuum", func(t *testing.T) {
		withVacuum := append(append([]any(nil), ops...), map[string]any{"op": "vacuum"})
		js := runJS(t, map[string]any{"options": compatIndexOptions, "operations": withVacuum, "queries": scenarioQueries(compatQueries), "suggestions": scenarioQueries(compatSuggestions)})
		ms := newCompatIndex(t)
		applyOps(t, ms, docs, removed, discarded, replacement)
		ms.Vacuum()
		checkAgainstJS(t, ms, js, "vacuumed")
		data, _ := ms.MarshalJSON()
		if !jsonKeyOrderEqual(t, data, []byte(js.IndexJSON)) {
			t.Errorf("serialized index differs from JavaScript's")
		}
	})
}

func applyOps(t *testing.T, ms *MiniSearch[Document], docs, removed []Document, discarded []any, replacement Document) {
	t.Helper()
	if err := ms.AddAll(docs); err != nil {
		t.Fatal(err)
	}
	if err := ms.RemoveAll(removed); err != nil {
		t.Fatal(err)
	}
	for _, id := range discarded {
		if err := ms.Discard(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.Replace(replacement); err != nil {
		t.Fatal(err)
	}
}

func TestCompatTextHelpers(t *testing.T) {
	texts := []string{
		"", "hello", "Hello, world!", ",lead", "trail,", "a,,b", "  spaced  out  ", "tab\there", "line\nbreak\r\nwin",
		"don't stop", "e-mail co-op", "東京タワー、大阪。", "اردو، زبان", "«quoted»", "a\u00a0b", "x\u2014y", "100% sure?",
		"$5 + 3 = 8", "emoji 😀 here", "under_score", "@user #tag", "v1.2.3",
	}
	lower := []string{"HELLO", "ΣΟΦΙΑ", "ΟΔΟΣ ΚΑΙ ΣΟΦΙΑ.", "Σ", "AΣ", "AΣB", "İstanbul", "ÇİĞDEM", "Straße", "ǅungla", "ΌΣΟΣ", "MIXED Case 123"}
	numbers := []float64{0, 1, -1, 1.5, 0.1, 1e21, 1e20, 123456789012345680000, 1e-7, 1.234e-7, 0.000001, 2.5e-6, 3.14159, 1 / 3.0, 255, 1e300, math.Copysign(0, -1)}
	js := runJS(t, map[string]any{"options": map[string]any{"fields": []string{"text"}}, "tokenize": texts, "lowercase": lower, "numbers": numbers})
	for i, text := range texts {
		if got := DefaultTokenize(text, ""); !reflect.DeepEqual(got, js.Tokens[i]) {
			t.Errorf("DefaultTokenize(%q) = %q, JavaScript has %q", text, got, js.Tokens[i])
		}
	}
	for i, s := range lower {
		if got := jsToLower(s); got != js.Lowered[i] {
			t.Errorf("jsToLower(%q) = %q, JavaScript has %q", s, got, js.Lowered[i])
		}
	}
	for i, f := range numbers {
		if got := jsNumber(f); got != js.Numbers[i] {
			t.Errorf("jsNumber(%v) = %q, JavaScript has %q", f, got, js.Numbers[i])
		}
	}
}
