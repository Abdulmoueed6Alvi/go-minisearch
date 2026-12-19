package minisearch

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
)

// SearchResult is one matching document.
type SearchResult struct {
	// ID is the document's ID.
	ID any
	// Score is the relevance score; results are sorted by it, highest first.
	Score float64
	// Terms are the index terms that matched (after prefix and fuzzy expansion).
	Terms []string
	// QueryTerms are the query terms that matched.
	QueryTerms []string
	// Match maps each matched index term to the fields it was found in.
	Match map[string][]string
	// Stored holds the document's stored fields (Options.StoreFields).
	Stored map[string]any
}

// Suggestion is an auto-suggested query.
type Suggestion struct {
	// Suggestion is the suggested query text.
	Suggestion string
	// Terms are the terms of the suggestion.
	Terms []string
	// Score is the suggestion's relevance score.
	Score float64
}

// rawResult is the score of one document while a query runs. Matches are
// kept as parallel slices in insertion order; small fixed buffers avoid most
// allocations for the common case of one or two terms.
type rawResult struct {
	score     float64
	terms     []string
	matchKeys []string
	matchVals [][]string
	termsBuf  [2]string
	keysBuf   [2]string
	valsBuf   [2][]string
}

// newRawResult hands out results from a slab, to keep allocations low.
type resultSlab struct{ free []rawResult }

func (s *resultSlab) get() *rawResult {
	if len(s.free) == 0 {
		s.free = make([]rawResult, 128)
	}
	r := &s.free[0]
	s.free = s.free[1:]
	r.terms = r.termsBuf[:0]
	r.matchKeys = r.keysBuf[:0]
	r.matchVals = r.valsBuf[:0]
	return r
}

func (r *rawResult) matchIndex(term string) int {
	for i, k := range r.matchKeys {
		if k == term {
			return i
		}
	}
	return -1
}

func (r *rawResult) setMatch(term string, fields []string) {
	if i := r.matchIndex(term); i >= 0 {
		r.matchVals[i] = fields
		return
	}
	r.matchKeys = append(r.matchKeys, term)
	r.matchVals = append(r.matchVals, fields)
}

// assignMatch copies other's matches into r, like Object.assign.
func (r *rawResult) assignMatch(other *rawResult) {
	for i, k := range other.matchKeys {
		r.setMatch(k, other.matchVals[i])
	}
}

func (r *rawResult) matchMap() map[string][]string {
	m := make(map[string][]string, len(r.matchKeys))
	for i, k := range r.matchKeys {
		m[k] = r.matchVals[i]
	}
	return m
}

// rawResults is a map from short document ID to result that remembers
// insertion order, like a JavaScript Map.
type rawResults struct {
	entries []rawEntry
	pos     map[int]int
	live    int
}

type rawEntry struct {
	id int
	r  *rawResult // nil once deleted
}

func newRawResults() *rawResults {
	return &rawResults{pos: map[int]int{}}
}

func (m *rawResults) get(id int) *rawResult {
	if i, ok := m.pos[id]; ok {
		return m.entries[i].r
	}
	return nil
}

func (m *rawResults) set(id int, r *rawResult) {
	if i, ok := m.pos[id]; ok {
		m.entries[i].r = r
		return
	}
	m.pos[id] = len(m.entries)
	m.entries = append(m.entries, rawEntry{id, r})
	m.live++
}

func (m *rawResults) delete(id int) {
	if i, ok := m.pos[id]; ok {
		m.entries[i].r = nil
		delete(m.pos, id)
		m.live--
	}
}

func (m *rawResults) each(fn func(id int, r *rawResult)) {
	for _, e := range m.entries {
		if e.r != nil {
			fn(e.id, e.r)
		}
	}
}

func assignUniqueTerms(target []string, source []string) []string {
	for _, t := range source {
		if !containsString(target, t) {
			target = append(target, t)
		}
	}
	return target
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func combineOr(a, b *rawResults) *rawResults {
	b.each(func(id int, other *rawResult) {
		existing := a.get(id)
		if existing == nil {
			a.set(id, other)
			return
		}
		existing.score += other.score
		existing.assignMatch(other)
		existing.terms = assignUniqueTerms(existing.terms, other.terms)
	})
	return a
}

func combineAnd(a, b *rawResults) *rawResults {
	combined := newRawResults()
	b.each(func(id int, other *rawResult) {
		existing := a.get(id)
		if existing == nil {
			return
		}
		existing.terms = assignUniqueTerms(existing.terms, other.terms)
		existing.assignMatch(other)
		combined.set(id, &rawResult{
			score:     existing.score + other.score,
			terms:     existing.terms,
			matchKeys: existing.matchKeys,
			matchVals: existing.matchVals,
		})
	})
	return combined
}

func combineAndNot(a, b *rawResults) *rawResults {
	b.each(func(id int, _ *rawResult) { a.delete(id) })
	return a
}

func combineResults(results []*rawResults, op Combinator) *rawResults {
	if len(results) == 0 {
		return newRawResults()
	}
	var fn func(a, b *rawResults) *rawResults
	switch op {
	case OR:
		fn = combineOr
	case AND:
		fn = combineAnd
	case AND_NOT:
		fn = combineAndNot
	default:
		panic(fmt.Sprintf("minisearch: invalid combination operator: %q", string(op)))
	}
	combined := results[0]
	for _, r := range results[1:] {
		combined = fn(combined, r)
	}
	return combined
}

// isArrayIndex reports whether a JavaScript object would treat key as an
// integer key (those come first, in numeric order, in Object.keys).
func isArrayIndex(key string) bool {
	if key == "" || len(key) > 10 || (len(key) > 1 && key[0] == '0') {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < '0' || key[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(key, 10, 64)
	return err == nil && n < 4294967295
}

// jsKeyOrder orders keys the way JavaScript's Object.keys would. It may
// return keys itself.
func jsKeyOrder(keys []string) []string {
	var numeric, other []string
	for _, k := range keys {
		if isArrayIndex(k) {
			numeric = append(numeric, k)
		} else {
			other = append(other, k)
		}
	}
	if len(numeric) == 0 {
		return keys
	}
	sort.SliceStable(numeric, func(i, j int) bool {
		a, _ := strconv.ParseUint(numeric[i], 10, 64)
		b, _ := strconv.ParseUint(numeric[j], 10, 64)
		return a < b
	})
	return append(numeric, other...)
}

// Search runs a text query and returns the matching documents, best first.
func (ms *MiniSearch[T]) Search(query string, opts ...SearchOption) []SearchResult {
	return ms.SearchQuery(Text(query), opts...)
}

// SearchQuery runs a query built with Text, Wildcard, Group, And, Or or AndNot.
func (ms *MiniSearch[T]) SearchQuery(query Query, opts ...SearchOption) []SearchResult {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.search(query, opts)
}

func (ms *MiniSearch[T]) search(query Query, opts []SearchOption) []SearchResult {
	merged := resolve(ms.searchOptions, opts)
	raw := ms.executeQuery(query, opts)
	results := make([]SearchResult, 0, raw.live)
	raw.each(func(id int, v *rawResult) {
		quality := len(v.terms)
		if quality == 0 {
			quality = 1
		}
		result := SearchResult{
			ID:         ms.documentIDs.at(id),
			Score:      v.score * float64(quality),
			Terms:      jsKeyOrder(v.matchKeys),
			QueryTerms: v.terms,
			Match:      v.matchMap(),
			Stored:     ms.storedFields.at(id),
		}
		if merged.filter == nil || merged.filter(result) {
			results = append(results, result)
		}
	})
	if query.wildcard && merged.boostDocument == nil {
		return results
	}
	return sortByScore(results)
}

// sortByScore sorts results by score, highest first, keeping the order of
// equal scores (as JavaScript's stable sort does). It sorts small keys and
// then moves each result once, which is much faster than swapping results.
func sortByScore(results []SearchResult) []SearchResult {
	type key struct {
		score float64
		i     int
	}
	keys := make([]key, len(results))
	for i := range results {
		keys[i] = key{results[i].Score, i}
	}
	// Ties are broken by original position, which makes the sort stable.
	slices.SortFunc(keys, func(a, b key) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return cmp.Compare(a.i, b.i)
	})
	sorted := make([]SearchResult, len(results))
	for i, k := range keys {
		sorted[i] = results[k.i]
	}
	return sorted
}

// AutoSuggest suggests complete queries for what the user has typed so far.
// By default every term must match and the last term is treated as a prefix,
// so "zen ar" can suggest "zen art".
func (ms *MiniSearch[T]) AutoSuggest(query string, opts ...SearchOption) []Suggestion {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	layer := append(append([]SearchOption(nil), ms.autoSuggestOptions...), opts...)
	type group struct {
		score float64
		terms []string
		count int
	}
	var order []string
	groups := map[string]*group{}
	for _, r := range ms.search(Text(query), layer) {
		phrase := joinTerms(r.Terms)
		if g, ok := groups[phrase]; ok {
			g.score += r.Score
			g.count++
		} else {
			groups[phrase] = &group{score: r.Score, terms: r.Terms, count: 1}
			order = append(order, phrase)
		}
	}
	out := make([]Suggestion, 0, len(order))
	for _, phrase := range order {
		g := groups[phrase]
		out = append(out, Suggestion{Suggestion: phrase, Terms: g.terms, Score: g.score / float64(g.count)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func joinTerms(terms []string) string {
	n := 0
	for _, t := range terms {
		n += len(t) + 1
	}
	b := make([]byte, 0, n)
	for i, t := range terms {
		if i > 0 {
			b = append(b, ' ')
		}
		b = append(b, t...)
	}
	return string(b)
}

func (ms *MiniSearch[T]) executeQuery(query Query, layer []SearchOption) *rawResults {
	if query.wildcard {
		return ms.executeWildcardQuery(layer)
	}
	if query.group {
		options := append(append([]SearchOption(nil), layer...), query.options...)
		results := make([]*rawResults, len(query.queries))
		for i, sub := range query.queries {
			results[i] = ms.executeQuery(sub, options)
		}
		c := resolve(options)
		return combineResults(results, c.combinator())
	}

	options := append(append([]SearchOption(nil), ms.searchOptions...), layer...)
	c := resolve(options)
	tokenize, processTerm := ms.tokenize, ms.processTerm
	if c.tokenizeSet && c.tokenize != nil {
		tokenize = c.tokenize
	}
	if c.processTermSet && c.processTerm != nil {
		processTerm = c.processTerm
	}
	var terms []string
	for _, token := range tokenize(query.text, "") {
		for _, term := range processTerm(token, "") {
			if term != "" {
				terms = append(terms, validTerm(term))
			}
		}
	}
	results := make([]*rawResults, len(terms))
	for i, term := range terms {
		results[i] = ms.executeTerm(term, i, terms, &c)
	}
	return combineResults(results, c.combinator())
}

func (ms *MiniSearch[T]) executeTerm(term string, i int, terms []string, c *searchConfig) *rawResults {
	var fuzzy float64
	switch {
	case c.fuzzyFunc != nil:
		fuzzy = c.fuzzyFunc(term, i, terms)
	default:
		fuzzy = c.fuzzy
	}
	prefix := c.prefix
	if c.prefixFunc != nil {
		prefix = c.prefixFunc(term, i, terms)
	}
	termBoost := 1.0
	if c.boostTerm != nil {
		termBoost = c.boostTerm(term, i, terms)
	}

	fields := ms.fields
	if c.fieldsSet && c.fields != nil {
		fields = c.fields
	}
	var boostKeys []string
	boosts := map[string]float64{}
	for _, f := range fields {
		b := c.boost[f]
		if b == 0 || math.IsNaN(b) {
			b = 1
		}
		if _, ok := boosts[f]; !ok {
			boostKeys = append(boostKeys, f)
		}
		boosts[f] = b
	}
	boostKeys = jsKeyOrder(boostKeys)

	fuzzyWeight, prefixWeight := DefaultFuzzyWeight, DefaultPrefixWeight
	if c.weightsSet {
		fuzzyWeight, prefixWeight = c.fuzzyWeight, c.prefixWeight
	}
	bm25 := DefaultBM25
	if c.bm25Set {
		bm25 = c.bm25
	}
	maxFuzzy := float64(DefaultMaxFuzzy)
	if c.maxFuzzySet {
		maxFuzzy = c.maxFuzzy
	}
	s := &scorer[T]{ms: ms, fieldSlices: map[string][]string{}, boostKeys: boostKeys, boosts: boosts, boostDocument: c.boostDocument, bm25: bm25}

	results := newRawResults()
	if data, ok := ms.index.get(term); ok {
		s.termResults(term, term, 1, termBoost, data, results)
	}

	var prefixMatches []termValue[*termData]
	if prefix {
		prefixMatches = ms.index.prefixItems(term)
	}
	var fuzzyMatches []fuzzyMatch[*termData]
	if fuzzy != 0 && !math.IsNaN(fuzzy) {
		maxDistance := fuzzy
		if fuzzy < 1 {
			maxDistance = math.Min(maxFuzzy, jsRound(float64(jsLength(term))*fuzzy))
		}
		if maxDistance != 0 && !math.IsNaN(maxDistance) {
			fuzzyMatches = ms.index.fuzzyGet(term, maxDistance)
		}
	}

	termLength := jsLength(term)
	if len(prefixMatches) > 0 {
		dropped := map[string]bool{}
		for _, m := range prefixMatches {
			matchedLength := jsLength(m.term)
			distance := matchedLength - termLength
			if distance == 0 {
				continue
			}
			dropped[m.term] = true
			weight := prefixWeight * float64(matchedLength) / (float64(matchedLength) + 0.3*float64(distance))
			s.termResults(term, m.term, weight, termBoost, m.value, results)
		}
		if len(dropped) > 0 && len(fuzzyMatches) > 0 {
			kept := fuzzyMatches[:0]
			for _, m := range fuzzyMatches {
				if !dropped[m.term] {
					kept = append(kept, m)
				}
			}
			fuzzyMatches = kept
		}
	}
	for _, m := range fuzzyMatches {
		if m.distance == 0 {
			continue
		}
		matchedLength := float64(jsLength(m.term))
		weight := fuzzyWeight * matchedLength / (matchedLength + m.distance)
		s.termResults(term, m.term, weight, termBoost, m.value, results)
	}
	return results
}

// jsRound is JavaScript's Math.round.
func jsRound(x float64) float64 { return math.Floor(x + 0.5) }

func (ms *MiniSearch[T]) executeWildcardQuery(layer []SearchOption) *rawResults {
	c := resolve(ms.searchOptions, layer)
	results := newRawResults()
	for _, short := range ms.documentIDs.keys() {
		score := 1.0
		if c.boostDocument != nil {
			score = c.boostDocument(ms.documentIDs.at(short), "", ms.storedFields.at(short))
		}
		results.set(short, &rawResult{score: score})
	}
	return results
}

type scorer[T any] struct {
	ms            *MiniSearch[T]
	slab          resultSlab
	fieldSlices   map[string][]string
	boostKeys     []string
	boosts        map[string]float64
	boostDocument func(id any, term string, stored map[string]any) float64
	bm25          BM25Params
}

func bm25Score(termFreq float64, matchingCount, totalCount int, fieldLength, avgFieldLength float64, p BM25Params) float64 {
	invDocFreq := math.Log(1 + (float64(totalCount-matchingCount)+0.5)/(float64(matchingCount)+0.5))
	return invDocFreq * (p.D + termFreq*(p.K+1)/(termFreq+p.K*(1-p.B+p.B*fieldLength/avgFieldLength)))
}

func (s *scorer[T]) termResults(sourceTerm, derivedTerm string, termWeight, termBoost float64, data *termData, results *rawResults) {
	ms := s.ms
	for _, field := range s.boostKeys {
		fieldBoost := s.boosts[field]
		single := s.fieldSlices[field]
		if single == nil {
			single = []string{field}[:1:1] // full, so append copies
			s.fieldSlices[field] = single
		}
		fieldID, ok := ms.fieldIDs[field]
		if !ok {
			continue
		}
		list := data.field(fieldID)
		if len(list) == 0 {
			continue
		}
		matching := len(list)
		avg := math.NaN()
		if fieldID < len(ms.avgLength) && ms.avgSet[fieldID] {
			avg = ms.avgLength[fieldID]
		}
		snapshot := append([]docFreq(nil), list...)
		for _, df := range snapshot {
			id, live := ms.documentIDs.get(df.doc)
			if !live {
				ms.removeTerm(fieldID, df.doc, derivedTerm)
				matching--
				continue
			}
			docBoost := 1.0
			if s.boostDocument != nil {
				docBoost = s.boostDocument(id, derivedTerm, ms.storedFields.at(df.doc))
			}
			if docBoost == 0 || math.IsNaN(docBoost) {
				continue
			}
			fieldLength := math.NaN()
			if lengths := ms.fieldLength.at(df.doc); fieldID < len(lengths) && lengths[fieldID] >= 0 {
				fieldLength = float64(lengths[fieldID])
			}
			raw := bm25Score(float64(df.freq), matching, ms.documentCount, fieldLength, avg, s.bm25)
			weighted := termWeight * termBoost * fieldBoost * docBoost * raw
			if r := results.get(df.doc); r != nil {
				r.score += weighted
				if !containsString(r.terms, sourceTerm) {
					r.terms = append(r.terms, sourceTerm)
				}
				if i := r.matchIndex(derivedTerm); i >= 0 {
					r.matchVals[i] = append(r.matchVals[i], field)
				} else {
					r.setMatch(derivedTerm, single)
				}
			} else {
				r := s.slab.get()
				r.score = weighted
				r.terms = append(r.terms, sourceTerm)
				r.matchKeys = append(r.matchKeys, derivedTerm)
				r.matchVals = append(r.matchVals, single)
				results.set(df.doc, r)
			}
		}
	}
}
