package minisearch

import "strings"

// Combinator says how the results for several terms or sub-queries combine.
type Combinator string

// The ways results can be combined. Matching is case-insensitive.
const (
	// OR returns documents that match any term. Scores add up.
	OR Combinator = "or"
	// AND returns only documents that match every term.
	AND Combinator = "and"
	// AND_NOT returns documents that match the first term (or sub-query)
	// but none of the others.
	AND_NOT Combinator = "and_not" //nolint:revive,stylecheck // same name as MiniSearch
)

// BM25Params are the parameters of the BM25+ ranking. See DefaultBM25.
type BM25Params struct {
	// K controls how quickly a term's score saturates as it repeats.
	K float64
	// B controls how much longer fields are penalized (0 to 1).
	B float64
	// D is the floor added to the score of every matching term (BM25+).
	D float64
}

// DefaultBM25 are MiniSearch's default BM25+ parameters.
var DefaultBM25 = BM25Params{K: 1.2, B: 0.7, D: 0.5}

// Default weights of prefix and fuzzy matches, relative to exact matches.
const (
	DefaultFuzzyWeight  = 0.45
	DefaultPrefixWeight = 0.375
	DefaultMaxFuzzy     = 6
)

// TermFunc decides something for one query term, given its position i in
// the list of all query terms.
type TermFunc[R any] func(term string, i int, terms []string) R

// SearchOption sets one search option. Options apply in order: index
// defaults first, then the options of a call, then those of a sub-query.
type SearchOption func(*searchConfig)

type searchConfig struct {
	fields    []string
	fieldsSet bool

	filter    func(SearchResult) bool
	filterSet bool

	boost    map[string]float64
	boostSet bool

	boostTerm    TermFunc[float64]
	boostTermSet bool

	fuzzyWeight, prefixWeight float64
	weightsSet                bool

	boostDocument    func(id any, term string, stored map[string]any) float64
	boostDocumentSet bool

	prefix     bool
	prefixFunc TermFunc[bool]
	prefixSet  bool

	fuzzy     float64
	fuzzyFunc TermFunc[float64]
	fuzzySet  bool

	maxFuzzy    float64
	maxFuzzySet bool

	combineWith    Combinator
	combineWithSet bool

	tokenize    func(text, field string) []string
	tokenizeSet bool

	processTerm    func(term, field string) []string
	processTermSet bool

	bm25    BM25Params
	bm25Set bool
}

func resolve(layers ...[]SearchOption) searchConfig {
	var c searchConfig
	for _, layer := range layers {
		for _, opt := range layer {
			if opt != nil {
				opt(&c)
			}
		}
	}
	return c
}

func (c *searchConfig) combinator() Combinator {
	if !c.combineWithSet || c.combineWith == "" {
		return OR
	}
	return Combinator(strings.ToLower(string(c.combineWith)))
}

// Fields restricts the search to these fields. By default all indexed fields
// are searched.
func Fields(fields ...string) SearchOption {
	fields = append([]string(nil), fields...)
	return func(c *searchConfig) { c.fields, c.fieldsSet = fields, true }
}

// Filter keeps only the results for which keep returns true.
func Filter(keep func(SearchResult) bool) SearchOption {
	return func(c *searchConfig) { c.filter, c.filterSet = keep, true }
}

// Boost multiplies the score of matches in the given fields, for example
// Boost(map[string]float64{"title": 2}). Fields not listed count as 1.
func Boost(boosts map[string]float64) SearchOption {
	return func(c *searchConfig) { c.boost, c.boostSet = boosts, true }
}

// BoostTerm multiplies the score of each query term by what fn returns.
func BoostTerm(fn TermFunc[float64]) SearchOption {
	return func(c *searchConfig) { c.boostTerm, c.boostTermSet = fn, true }
}

// BoostDocument multiplies the score of each matching document by what fn
// returns. A return value of 0 drops the document from the results. term is
// the matched index term (empty for a wildcard query).
func BoostDocument(fn func(id any, term string, stored map[string]any) float64) SearchOption {
	return func(c *searchConfig) { c.boostDocument, c.boostDocumentSet = fn, true }
}

// Weights sets how prefix and fuzzy matches score relative to exact matches.
// Defaults: DefaultFuzzyWeight and DefaultPrefixWeight.
func Weights(fuzzy, prefix float64) SearchOption {
	return func(c *searchConfig) { c.fuzzyWeight, c.prefixWeight, c.weightsSet = fuzzy, prefix, true }
}

// Prefix makes every query term also match index terms that start with it.
func Prefix(on bool) SearchOption {
	return func(c *searchConfig) { c.prefix, c.prefixFunc, c.prefixSet = on, nil, true }
}

// PrefixFunc decides term by term whether to do a prefix search.
func PrefixFunc(fn TermFunc[bool]) SearchOption {
	return func(c *searchConfig) { c.prefix, c.prefixFunc, c.prefixSet = false, fn, true }
}

// Fuzzy turns on fuzzy matching. A value below 1 is a fraction of the term's
// length (0.2 is a common choice; the result is capped by MaxFuzzy). A value
// of 1 or more is the maximum edit distance itself. 0 turns it off.
func Fuzzy(fuzziness float64) SearchOption {
	return func(c *searchConfig) { c.fuzzy, c.fuzzyFunc, c.fuzzySet = fuzziness, nil, true }
}

// FuzzyFunc decides term by term how fuzzy the match is (see Fuzzy).
func FuzzyFunc(fn TermFunc[float64]) SearchOption {
	return func(c *searchConfig) { c.fuzzy, c.fuzzyFunc, c.fuzzySet = 0, fn, true }
}

// MaxFuzzy caps the edit distance of fuzzy matches set as a fraction.
// Default DefaultMaxFuzzy.
func MaxFuzzy(distance float64) SearchOption {
	return func(c *searchConfig) { c.maxFuzzy, c.maxFuzzySet = distance, true }
}

// CombineWith sets how the results of each term (or sub-query) combine.
// Default OR.
func CombineWith(op Combinator) SearchOption {
	return func(c *searchConfig) { c.combineWith, c.combineWithSet = op, true }
}

// SearchTokenize splits the query into terms. Default: the index's Tokenize.
func SearchTokenize(fn func(text, field string) []string) SearchOption {
	return func(c *searchConfig) { c.tokenize, c.tokenizeSet = fn, true }
}

// SearchProcessTerm normalizes query terms. Default: the index's ProcessTerm.
func SearchProcessTerm(fn func(term, field string) []string) SearchOption {
	return func(c *searchConfig) { c.processTerm, c.processTermSet = fn, true }
}

// BM25 sets the ranking parameters. Default DefaultBM25.
func BM25(params BM25Params) SearchOption {
	return func(c *searchConfig) { c.bm25, c.bm25Set = params, true }
}

var defaultSearchOptions = []SearchOption{
	CombineWith(OR),
	Prefix(false),
	Fuzzy(0),
	MaxFuzzy(DefaultMaxFuzzy),
	Boost(map[string]float64{}),
	Weights(DefaultFuzzyWeight, DefaultPrefixWeight),
	BM25(DefaultBM25),
}

var defaultAutoSuggestOptions = []SearchOption{
	CombineWith(AND),
	PrefixFunc(func(term string, i int, terms []string) bool { return i == len(terms)-1 }),
}

// Query is a search query: a text query, the wildcard, or a group of
// sub-queries combined together.
type Query struct {
	text     string
	wildcard bool
	group    bool
	queries  []Query
	options  []SearchOption
}

// Text is a plain text query.
func Text(query string) Query { return Query{text: query} }

// Wildcard matches every document. Combine it with AND_NOT to exclude
// documents, or use it with BoostDocument to rank all documents.
var Wildcard = Query{wildcard: true}

// Group combines sub-queries. The options apply to every sub-query in the
// group; CombineWith sets how their results combine (OR by default).
func Group(queries []Query, opts ...SearchOption) Query {
	return Query{group: true, queries: append([]Query(nil), queries...), options: append([]SearchOption(nil), opts...)}
}

// And returns documents that match every sub-query.
func And(queries ...Query) Query { return Group(queries, CombineWith(AND)) }

// Or returns documents that match any sub-query.
func Or(queries ...Query) Query { return Group(queries, CombineWith(OR)) }

// AndNot returns documents that match the first sub-query and none of the others.
func AndNot(queries ...Query) Query { return Group(queries, CombineWith(AND_NOT)) }
