package minisearch

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"testing"
)

var movies = []Document{
	{"id": 1, "title": "Moby Dick", "text": "Call me Ishmael. Some years ago...", "category": "fiction"},
	{"id": 2, "title": "Zen and the Art of Motorcycle Maintenance", "text": "I can see by my watch...", "category": "fiction"},
	{"id": 3, "title": "Neuromancer", "text": "The sky above the port was...", "category": "fiction"},
	{"id": 4, "title": "Zen and the Art of Archery", "text": "At first sight it must seem...", "category": "non-fiction"},
}

func newMovies(t *testing.T, opts ...func(*Options[Document])) *MiniSearch[Document] {
	t.Helper()
	o := Options[Document]{Fields: []string{"title", "text"}, StoreFields: []string{"title", "category"}}
	for _, fn := range opts {
		fn(&o)
	}
	ms, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := ms.AddAll(movies); err != nil {
		t.Fatal(err)
	}
	return ms
}

func ids(results []SearchResult) []any {
	out := make([]any, len(results))
	for i, r := range results {
		out[i] = r.ID
	}
	return out
}

func TestNewRequiresFields(t *testing.T) {
	if _, err := New(Options[Document]{}); err == nil {
		t.Fatal("expected an error without Fields")
	}
}

func TestBasicSearch(t *testing.T) {
	ms := newMovies(t)
	got := ms.Search("zen art motorcycle")
	if fmt.Sprint(ids(got)) != "[2 4]" {
		t.Fatalf("got %v", ids(got))
	}
	r := got[0]
	if r.Stored["title"] != "Zen and the Art of Motorcycle Maintenance" || r.Stored["category"] != "fiction" {
		t.Errorf("stored fields: %v", r.Stored)
	}
	if strings.Join(r.QueryTerms, ",") != "zen,art,motorcycle" || strings.Join(r.Terms, ",") != "zen,art,motorcycle" {
		t.Errorf("terms: %v %v", r.Terms, r.QueryTerms)
	}
	if fmt.Sprint(r.Match["zen"]) != "[title]" {
		t.Errorf("match: %v", r.Match)
	}
	if len(ms.Search("nothing here")) != 0 {
		t.Error("expected no results")
	}
	if len(ms.Search("")) != 0 {
		t.Error("expected no results for an empty query")
	}
}

func TestPrefixFuzzyAndCombine(t *testing.T) {
	ms := newMovies(t)
	if got := ms.Search("moto", Prefix(true)); fmt.Sprint(ids(got)) != "[2]" {
		t.Errorf("prefix: %v", ids(got))
	}
	if got := ms.Search("ishmael", Fuzzy(0.2)); fmt.Sprint(ids(got)) != "[1]" {
		t.Errorf("exact with fuzzy on: %v", ids(got))
	}
	if got := ms.Search("ismael", Fuzzy(0.2)); fmt.Sprint(ids(got)) != "[1]" {
		t.Errorf("fuzzy: %v", ids(got))
	}
	if got := ms.Search("ismael", Fuzzy(0.2), MaxFuzzy(0)); len(got) != 0 {
		t.Errorf("MaxFuzzy(0) should turn fuzzy off: %v", ids(got))
	}
	if got := ms.Search("zen archery", CombineWith(AND)); fmt.Sprint(ids(got)) != "[4]" {
		t.Errorf("and: %v", ids(got))
	}
	if got := ms.Search("zen archery", CombineWith("AND")); fmt.Sprint(ids(got)) != "[4]" {
		t.Errorf("AND in capitals: %v", ids(got))
	}
	if got := ms.Search("zen archery", CombineWith(AND_NOT)); fmt.Sprint(ids(got)) != "[2]" {
		t.Errorf("and not: %v", ids(got))
	}
	q := And(Text("zen"), Or(Text("archery"), Text("motorcycle")))
	if got := ms.SearchQuery(q); fmt.Sprint(ids(got)) != "[2 4]" && fmt.Sprint(ids(got)) != "[4 2]" {
		t.Errorf("tree: %v", ids(got))
	}
	if got := ms.SearchQuery(AndNot(Wildcard, Text("zen"))); len(got) != 2 {
		t.Errorf("wildcard and not: %v", ids(got))
	}
	if got := ms.SearchQuery(Wildcard); fmt.Sprint(ids(got)) != "[1 2 3 4]" {
		t.Errorf("wildcard keeps insertion order: %v", ids(got))
	}
}

func TestInvalidCombinatorPanics(t *testing.T) {
	ms := newMovies(t)
	defer func() {
		if recover() == nil {
			t.Error("expected a panic")
		}
	}()
	ms.Search("zen art", CombineWith("xor"))
}

func TestFieldsBoostFilterAndBoostDocument(t *testing.T) {
	ms := newMovies(t)
	if got := ms.Search("zen", Fields("text")); len(got) != 0 {
		t.Errorf("fields: %v", ids(got))
	}
	plain := ms.Search("art")
	boosted := ms.Search("art", Boost(map[string]float64{"title": 3}))
	if boosted[0].Score <= plain[0].Score {
		t.Errorf("boost should raise the score: %v vs %v", boosted[0].Score, plain[0].Score)
	}
	got := ms.Search("zen", Filter(func(r SearchResult) bool { return r.Stored["category"] == "fiction" }))
	if fmt.Sprint(ids(got)) != "[2]" {
		t.Errorf("filter: %v", ids(got))
	}
	got = ms.Search("zen", BoostDocument(func(id any, term string, stored map[string]any) float64 {
		if id == 4 {
			return 10
		}
		return 0
	}))
	if fmt.Sprint(ids(got)) != "[4]" {
		t.Errorf("boost document: %v", ids(got))
	}
	got = ms.SearchQuery(Wildcard, BoostDocument(func(id any, _ string, _ map[string]any) float64 { return float64(id.(int)) }))
	if fmt.Sprint(ids(got)) != "[4 3 2 1]" {
		t.Errorf("wildcard sorted by boost: %v", ids(got))
	}
	got = ms.Search("zen art", BoostTerm(func(term string, i int, terms []string) float64 {
		if term == "art" {
			return 0
		}
		return 1
	}))
	if len(got) != 2 || got[0].Score == 0 {
		t.Errorf("boost term: %v", got)
	}
}

func TestIndexDefaultsAndOverrides(t *testing.T) {
	ms := newMovies(t, func(o *Options[Document]) {
		o.SearchOptions = []SearchOption{Prefix(true), CombineWith(AND)}
	})
	if got := ms.Search("zen art moto"); fmt.Sprint(ids(got)) != "[2]" {
		t.Errorf("defaults: %v", ids(got))
	}
	if got := ms.Search("zen art moto", Prefix(false)); len(got) != 0 {
		t.Errorf("override prefix: %v", ids(got))
	}
	if got := ms.Search("zen art moto", CombineWith(OR)); len(got) != 2 {
		t.Errorf("override combine: %v", ids(got))
	}
}

func TestAutoSuggest(t *testing.T) {
	ms := newMovies(t)
	got := ms.AutoSuggest("zen ar")
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	var phrases []string
	for _, s := range got {
		phrases = append(phrases, s.Suggestion)
	}
	sort.Strings(phrases)
	if strings.Join(phrases, "|") != "zen archery art|zen art" {
		t.Errorf("suggestions: %v", phrases)
	}
	if got := ms.AutoSuggest("neromancer", Fuzzy(0.2)); len(got) != 1 || got[0].Suggestion != "neuromancer" {
		t.Errorf("fuzzy suggestion: %+v", got)
	}
}

func TestErrors(t *testing.T) {
	ms := newMovies(t)
	if err := ms.Add(Document{"title": "no id"}); !errors.Is(err, ErrMissingID) {
		t.Errorf("missing ID: %v", err)
	}
	if err := ms.Add(Document{"id": 1, "title": "dup"}); !errors.Is(err, ErrDuplicateID) {
		t.Errorf("duplicate: %v", err)
	}
	if err := ms.Add(Document{"id": 1.0, "title": "dup"}); !errors.Is(err, ErrDuplicateID) {
		t.Errorf("1.0 and 1 are the same ID: %v", err)
	}
	if err := ms.Add(Document{"id": []int{1}, "title": "bad"}); !errors.Is(err, ErrInvalidID) {
		t.Errorf("slice ID: %v", err)
	}
	if err := ms.Discard(99); !errors.Is(err, ErrNotFound) {
		t.Errorf("discard missing: %v", err)
	}
	if err := ms.Remove(Document{"id": 99}); !errors.Is(err, ErrNotFound) {
		t.Errorf("remove missing: %v", err)
	}
	if err := ms.Replace(Document{"id": 99}); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace missing: %v", err)
	}
}

func TestRemoveDiscardReplace(t *testing.T) {
	ms := newMovies(t)
	terms := ms.TermCount()
	if err := ms.Add(Document{"id": "x", "title": "Brand new words here"}); err != nil {
		t.Fatal(err)
	}
	if err := ms.Remove(Document{"id": "x", "title": "Brand new words here"}); err != nil {
		t.Fatal(err)
	}
	if ms.TermCount() != terms || ms.DocumentCount() != 4 || ms.Has("x") {
		t.Errorf("remove should undo add: %d terms, %d docs", ms.TermCount(), ms.DocumentCount())
	}

	if err := ms.Discard(3); err != nil {
		t.Fatal(err)
	}
	if ms.Has(3) || ms.StoredFields(3) != nil || ms.DocumentCount() != 3 || ms.DirtCount() != 1 {
		t.Error("discard did not hide the document")
	}
	if got := ms.Search("neuromancer"); len(got) != 0 {
		t.Errorf("discarded document found: %v", ids(got))
	}
	ms.Vacuum()
	if ms.DirtCount() != 0 {
		t.Error("vacuum should reset the dirt count")
	}

	if err := ms.Replace(Document{"id": 1, "title": "Moby Dick, revised", "text": "whale", "category": "classic"}); err != nil {
		t.Fatal(err)
	}
	if got := ms.Search("whale"); fmt.Sprint(ids(got)) != "[1]" || got[0].Stored["category"] != "classic" {
		t.Errorf("replace: %v", got)
	}
	if got := ms.Search("ishmael"); len(got) != 0 {
		t.Errorf("old content still found: %v", ids(got))
	}

	ms.Clear()
	if ms.DocumentCount() != 0 || ms.TermCount() != 0 {
		t.Error("clear should empty the index")
	}
}

func TestRemoveChangedDocumentWarns(t *testing.T) {
	var warnings []string
	ms := newMovies(t, func(o *Options[Document]) {
		o.Logger = func(level, message, code string) { warnings = append(warnings, level+":"+code) }
	})
	if err := ms.Remove(Document{"id": 1, "title": "Something else"}); err != nil {
		t.Fatal(err)
	}
	if len(warnings) == 0 || warnings[0] != "warn:version_conflict" {
		t.Errorf("warnings: %v", warnings)
	}
}

func TestAutoVacuum(t *testing.T) {
	docs := make([]Document, 100)
	for i := range docs {
		docs[i] = Document{"id": i, "text": fmt.Sprintf("word%d common", i)}
	}
	ms, _ := New(Options[Document]{Fields: []string{"text"}, AutoVacuum: &VacuumConditions{MinDirtCount: 5, MinDirtFactor: 0.01}})
	_ = ms.AddAll(docs)
	for i := 0; i < 4; i++ {
		_ = ms.Discard(i)
	}
	if ms.DirtCount() != 4 {
		t.Fatalf("dirt count %d", ms.DirtCount())
	}
	_ = ms.Discard(4)
	if ms.DirtCount() != 0 {
		t.Errorf("auto vacuum did not run: %d", ms.DirtCount())
	}
	if err := ms.DiscardAll([]any{10, 11, 12, 13, 14}); err != nil {
		t.Fatal(err)
	}
	if ms.DirtCount() != 0 {
		t.Errorf("DiscardAll should vacuum once at the end: %d", ms.DirtCount())
	}

	off, _ := New(Options[Document]{Fields: []string{"text"}, DisableAutoVacuum: true})
	_ = off.AddAll(docs)
	_ = off.DiscardAll([]any{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21})
	if off.DirtCount() != 21 {
		t.Errorf("auto vacuum should be off: %d", off.DirtCount())
	}
	if off.VacuumIf(VacuumConditions{MinDirtCount: 50}) {
		t.Error("VacuumIf should not run below the conditions")
	}
	if !off.VacuumIf(VacuumConditions{}) || off.DirtCount() != 0 {
		t.Error("VacuumIf should run with the default conditions")
	}
}

type book struct {
	ISBN    string   `json:"isbn"`
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
	Year    int
	Rating  *float64
	secret  string
}

func TestStructDocuments(t *testing.T) {
	rating := 4.5
	ms, err := New(Options[book]{IDField: "isbn", Fields: []string{"title", "authors", "year", "secret"}, StoreFields: []string{"title", "Rating"}})
	if err != nil {
		t.Fatal(err)
	}
	books := []book{
		{ISBN: "111", Title: "The Go Programming Language", Authors: []string{"Alan Donovan", "Brian Kernighan"}, Year: 2015, Rating: &rating, secret: "hidden"},
		{ISBN: "222", Title: "Learning Go", Authors: []string{"Jon Bodner"}, Year: 2021},
	}
	if err := ms.AddAll(books); err != nil {
		t.Fatal(err)
	}
	if got := ms.Search("kernighan"); fmt.Sprint(ids(got)) != "[111]" {
		t.Errorf("slice field: %v", ids(got))
	}
	if got := ms.Search("2021"); fmt.Sprint(ids(got)) != "[222]" {
		t.Errorf("int field matched by Go name, ignoring case: %v", ids(got))
	}
	if got := ms.Search("hidden"); len(got) != 0 {
		t.Error("unexported fields must not be indexed")
	}
	stored := ms.StoredFields("111")
	if stored["title"] != "The Go Programming Language" || stored["Rating"] != 4.5 {
		t.Errorf("stored: %v", stored)
	}
	if _, ok := ms.StoredFields("222")["Rating"]; ok {
		t.Error("nil pointer fields are missing values")
	}
	// Pointers to structs work too.
	pms, _ := New(Options[*book]{IDField: "isbn", Fields: []string{"title"}})
	if err := pms.Add(&books[1]); err != nil || len(pms.Search("learning")) != 1 {
		t.Errorf("pointer documents: %v", err)
	}
}

func TestCustomTokenizeAndProcessTerm(t *testing.T) {
	stop := map[string]bool{"and": true, "the": true, "of": true}
	ms, _ := New(Options[Document]{
		Fields:   []string{"title"},
		Tokenize: func(text, _ string) []string { return strings.Fields(text) },
		ProcessTerm: func(term, field string) []string {
			term = strings.ToLower(strings.Trim(term, ",.!?"))
			if stop[term] {
				return nil
			}
			if term == "motorcycle" && field != "" {
				return []string{"motorcycle", "motorbike"} // a synonym, at index time only
			}
			return []string{term}
		},
	})
	_ = ms.AddAll(movies)
	if got := ms.Search("motorbike"); fmt.Sprint(ids(got)) != "[2]" {
		t.Errorf("synonym: %v", ids(got))
	}
	if got := ms.Search("the"); len(got) != 0 {
		t.Errorf("stop word: %v", ids(got))
	}
	// Per-search tokenizer and term processing.
	got := ms.Search("ZEN|ARCHERY", SearchTokenize(func(text, _ string) []string { return strings.Split(text, "|") }),
		SearchProcessTerm(func(term, _ string) []string { return []string{strings.ToLower(term)} }), CombineWith(AND))
	if fmt.Sprint(ids(got)) != "[4]" {
		t.Errorf("search tokenizer: %v", ids(got))
	}
}

func TestSerializeRoundTrip(t *testing.T) {
	ms := newMovies(t)
	_ = ms.Discard(2)
	data, err := json.Marshal(ms)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadJSON(data, Options[Document]{Fields: []string{"title", "text"}, StoreFields: []string{"title", "category"}})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DocumentCount() != 3 || !loaded.Has(1) || loaded.Has(2) || loaded.DirtCount() != 1 {
		t.Error("loaded index state differs")
	}
	got := loaded.Search("zen art")
	want := ms.Search("zen art")
	if fmt.Sprint(ids(got)) != fmt.Sprint(ids(want)) || got[0].Score != want[0].Score {
		t.Errorf("loaded search %v, want %v", got, want)
	}
	if _, isInt := got[0].ID.(int); !isInt {
		t.Errorf("whole-number IDs load as int, got %T", got[0].ID)
	}
	if err := loaded.Add(Document{"id": 1, "title": "dup"}); !errors.Is(err, ErrDuplicateID) {
		t.Error("loaded IDs must be checked for duplicates")
	}
	if err := loaded.Add(Document{"id": 5, "title": "Zen again"}); err != nil {
		t.Fatal(err)
	}
	if len(loaded.Search("zen")) != 2 {
		t.Error("adding after load failed")
	}
}

func TestLoadJSONErrors(t *testing.T) {
	opts := Options[Document]{Fields: []string{"title"}}
	for _, data := range []string{`not json`, `{"serializationVersion":3}`, `{"serializationVersion":2}`} {
		if _, err := LoadJSON([]byte(data), opts); err == nil {
			t.Errorf("expected an error for %s", data)
		}
	}
	if _, err := LoadJSON([]byte(`{}`), Options[Document]{}); err == nil {
		t.Error("expected an error without Fields")
	}
}

func TestLoadVersion1(t *testing.T) {
	data := `{"documentCount":2,"nextId":2,"documentIds":{"0":"a","1":"b"},"fieldIds":{"title":0},
	"fieldLength":{"0":[2],"1":[1]},"averageFieldLength":[1.5],"storedFields":{},
	"index":[["hello",{"0":{"df":2,"ds":{"0":1,"1":1}}}],["world",{"0":{"df":1,"ds":{"0":1}}}]],"serializationVersion":1}`
	ms, err := LoadJSON([]byte(data), Options[Document]{Fields: []string{"title"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := ms.Search("hello world"); fmt.Sprint(ids(got)) != "[a b]" {
		t.Errorf("v1 index: %v", ids(got))
	}
}

func TestConcurrentUse(t *testing.T) {
	ms := newMovies(t)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				id := fmt.Sprintf("g%d-%d", g, i)
				_ = ms.Add(Document{"id": id, "title": "zen garden " + id})
				ms.Search("zen", Prefix(true), Fuzzy(0.2))
				ms.AutoSuggest("zen ga")
				if i%2 == 0 {
					_ = ms.Discard(id)
				}
			}
		}(g)
	}
	wg.Wait()
	if ms.DocumentCount() != 4+8*25 {
		t.Errorf("document count %d", ms.DocumentCount())
	}
}

func TestTreeAgainstMap(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	alphabet := []rune("abcab😀é")
	randomWord := func() string {
		n := rng.Intn(6)
		r := make([]rune, n)
		for i := range r {
			r[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return string(r)
	}
	tree := newTermTree[int]()
	ref := map[string]int{}
	for step := 0; step < 4000; step++ {
		w := randomWord()
		if rng.Intn(3) == 0 {
			tree.delete(w)
			delete(ref, w)
		} else {
			tree.set(w, step)
			ref[w] = step
		}
		if step%250 != 0 {
			continue
		}
		items := tree.items()
		if len(items) != len(ref) || tree.len() != len(ref) {
			t.Fatalf("step %d: %d items, want %d", step, len(items), len(ref))
		}
		for _, it := range items {
			if ref[it.term] != it.value {
				t.Fatalf("step %d: %q = %d, want %d", step, it.term, it.value, ref[it.term])
			}
		}
		prefix := randomWord()
		if len(prefix) > 2 {
			prefix = string([]rune(prefix)[:1])
		}
		var want []string
		for k := range ref {
			if strings.HasPrefix(k, prefix) {
				want = append(want, k)
			}
		}
		var got []string
		for _, it := range tree.prefixItems(prefix) {
			got = append(got, it.term)
		}
		sort.Strings(want)
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("prefix %q: %v, want %v", prefix, got, want)
		}
		query := randomWord()
		for _, maxD := range []float64{0, 1, 2, 3} {
			found := map[string]float64{}
			for _, m := range tree.fuzzyGet(query, maxD) {
				found[m.term] = m.distance
			}
			for k := range ref {
				d := float64(levenshtein(toUnits(k), toUnits(query)))
				if (d <= maxD) != (found[k] == d && containsKey(found, k)) {
					t.Fatalf("fuzzy %q~%v: %q distance %v, found %v", query, maxD, k, d, found)
				}
			}
			if len(found) > len(ref) {
				t.Fatal("fuzzy found terms that are not in the tree")
			}
		}
	}
}

func containsKey(m map[string]float64, k string) bool { _, ok := m[k]; return ok }

func levenshtein(a, b []uint16) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

func TestHelpers(t *testing.T) {
	cases := map[any]string{nil: "", "x": "x", true: "true", false: "false", 3: "3", int8(-2): "-2", uint(7): "7",
		2.5: "2.5", float32(0.5): "0.5", 1e21: "1e+21"}
	for v, want := range cases {
		if got := DefaultStringifyField(v, ""); got != want {
			t.Errorf("DefaultStringifyField(%v) = %q, want %q", v, got, want)
		}
	}
	if got := DefaultStringifyField([]any{"a", nil, 1, []string{"b", "c"}}, ""); got != "a,,1,b,c" {
		t.Errorf("slice: %q", got)
	}
	if DefaultExtractField(map[string]string{"a": "b"}, "a") != "b" || DefaultExtractField(42, "a") != nil || DefaultExtractField(nil, "a") != nil {
		t.Error("DefaultExtractField")
	}
	if jsLength("a😀") != 3 {
		t.Error("jsLength counts UTF-16 units")
	}
	if got := jsKeyOrder([]string{"b", "10", "a", "2", "01"}); strings.Join(got, ",") != "2,10,b,a,01" {
		t.Errorf("jsKeyOrder: %v", got)
	}
	if validTerm("ok\xff") != "ok\uFFFD" {
		t.Error("validTerm")
	}
}
