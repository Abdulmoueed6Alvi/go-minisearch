# go-minisearch

[![Go Reference](https://pkg.go.dev/badge/github.com/Abdulmoueed6Alvi/go-minisearch.svg)](https://pkg.go.dev/github.com/Abdulmoueed6Alvi/go-minisearch)
[![CI](https://github.com/Abdulmoueed6Alvi/go-minisearch/actions/workflows/ci.yml/badge.svg)](https://github.com/Abdulmoueed6Alvi/go-minisearch/actions/workflows/ci.yml)

Tiny, fast in-memory full-text search for Go, with prefix search, fuzzy
matching, boosting, auto-suggest and BM25+ ranking. No dependencies.

It is a faithful Go port of [MiniSearch](https://github.com/lucaong/minisearch),
the popular JavaScript search library. It returns the **same results with the
same scores**, and it reads and writes the **same index format**. So you can:

- build a search index on your Go server or at build time, ship it as JSON,
  and search it in the browser with MiniSearch;
- take an index made by MiniSearch in Node.js or the browser and search it
  from Go;
- or simply use it as a small search engine inside a Go program.

```sh
go get github.com/Abdulmoueed6Alvi/go-minisearch
```

Requires Go 1.21 or newer.

## Quick start

```go
package main

import (
	"fmt"

	minisearch "github.com/Abdulmoueed6Alvi/go-minisearch"
)

func main() {
	ms, err := minisearch.New(minisearch.Options[minisearch.Document]{
		Fields:      []string{"title", "text"},    // fields to index
		StoreFields: []string{"title", "category"}, // fields to return with results
	})
	if err != nil {
		panic(err)
	}

	_ = ms.AddAll([]minisearch.Document{
		{"id": 1, "title": "Moby Dick", "text": "Call me Ishmael. Some years ago...", "category": "fiction"},
		{"id": 2, "title": "Zen and the Art of Motorcycle Maintenance", "text": "I can see by my watch...", "category": "fiction"},
		{"id": 3, "title": "Neuromancer", "text": "The sky above the port was...", "category": "fiction"},
		{"id": 4, "title": "Zen and the Art of Archery", "text": "At first sight it must seem...", "category": "non-fiction"},
	})

	for _, r := range ms.Search("zen art motorcycle") {
		fmt.Printf("%v %s %.2f\n", r.ID, r.Stored["title"], r.Score)
	}
	// 2 Zen and the Art of Motorcycle Maintenance 9.93
	// 4 Zen and the Art of Archery 3.71
}
```

Each result has the document `ID`, its `Score`, the matched index `Terms`, the
`QueryTerms` that matched, `Match` (which fields each term was found in) and
the `Stored` fields.

## Structs

Documents can be your own structs. Fields are found by their `json` tag, then
by Go field name (ignoring case). Slices are indexed as comma-joined text and
numbers as text.

```go
type Movie struct {
	ID     int      `json:"id"`
	Title  string   `json:"title"`
	Actors []string `json:"actors"`
	Year   int      `json:"year"`
}

ms, _ := minisearch.New(minisearch.Options[Movie]{
	Fields:      []string{"title", "actors"},
	StoreFields: []string{"year"},
})
_ = ms.AddAll(movies)
```

Use `IDField` if the ID field is not called `id`, and `ExtractField` to read
fields any other way (nested values, computed fields).

## Search options

Options are passed to `Search` and apply in order. Set defaults for every
search with `Options.SearchOptions`.

```go
// Prefix search: "moto" finds "motorcycle".
ms.Search("moto", minisearch.Prefix(true))

// Fuzzy search: allows typos, up to 20% of the term length in edits.
ms.Search("ismael", minisearch.Fuzzy(0.2))

// Both, with the prefix only on the last word (search as you type).
ms.Search("zen arch", minisearch.Fuzzy(0.2), minisearch.PrefixFunc(
	func(term string, i int, terms []string) bool { return i == len(terms)-1 }))

// Every word must match.
ms.Search("zen archery", minisearch.CombineWith(minisearch.AND))

// Only search some fields, and count title matches twice.
ms.Search("zen", minisearch.Fields("title", "text"),
	minisearch.Boost(map[string]float64{"title": 2}))

// Keep only some results.
ms.Search("zen", minisearch.Filter(func(r minisearch.SearchResult) bool {
	return r.Stored["category"] == "fiction"
}))

// Rank by your own signal too (popularity, recency...). 0 drops a document.
ms.Search("zen", minisearch.BoostDocument(func(id any, term string, stored map[string]any) float64 {
	return popularity[id]
}))
```

All options: `Fields`, `Filter`, `Boost`, `BoostTerm`, `BoostDocument`,
`Prefix`, `PrefixFunc`, `Fuzzy`, `FuzzyFunc`, `MaxFuzzy`, `Weights`,
`CombineWith`, `BM25`, `SearchTokenize`, `SearchProcessTerm`.

## Combining queries

```go
// zen AND (archery OR motorcycle)
q := minisearch.And(
	minisearch.Text("zen"),
	minisearch.Or(minisearch.Text("archery"), minisearch.Text("motorcycle")),
)
results := ms.SearchQuery(q)

// Everything except documents about zen.
results = ms.SearchQuery(minisearch.AndNot(minisearch.Wildcard, minisearch.Text("zen")))

// Options for one part of the query only.
q = minisearch.Group([]minisearch.Query{minisearch.Text("zen art")},
	minisearch.Prefix(true), minisearch.CombineWith(minisearch.AND))
```

## Auto-suggest

```go
for _, s := range ms.AutoSuggest("zen ar") {
	fmt.Println(s.Suggestion, s.Score) // "zen art", "zen archery art"
}
```

By default every word must match and the last word is a prefix. Pass search
options to change that, for example `minisearch.Fuzzy(0.2)` for typos.

## Tokenizing and term processing

The default tokenizer splits on spaces and Unicode punctuation and the
default term processing lowercases, exactly like MiniSearch. Replace them to
add stop words, stemming or synonyms:

```go
stopWords := map[string]bool{"and": true, "or": true, "the": true, "of": true}

ms, _ := minisearch.New(minisearch.Options[minisearch.Document]{
	Fields: []string{"title", "text"},
	ProcessTerm: func(term, field string) []string {
		term = strings.ToLower(term)
		if stopWords[term] {
			return nil // drop the term
		}
		return []string{term} // or several terms, to index synonyms
	},
})
```

`field` is the field being indexed, or `""` when a query is processed, so you
can treat documents and queries differently.

## Saving, loading and sharing with JavaScript

```go
data, _ := ms.MarshalJSON() // or json.Marshal(ms)
os.WriteFile("search-index.json", data, 0o644)

// Later, with the same options:
ms, err := minisearch.LoadJSON(data, minisearch.Options[minisearch.Document]{
	Fields:      []string{"title", "text"},
	StoreFields: []string{"title", "category"},
})
```

In the browser, load the same file with MiniSearch:

```js
import MiniSearch from 'minisearch'

const json = await (await fetch('/search-index.json')).text()
const ms = MiniSearch.loadJSON(json, { fields: ['title', 'text'], storeFields: ['title', 'category'] })
ms.search('zen art', { prefix: true, fuzzy: 0.2 })
```

[`examples/static-site`](examples/static-site) is a complete example: a Go
program builds the index of a small website, and a plain HTML page searches
it with MiniSearch from a CDN.

## Removing and updating documents

```go
ms.Remove(doc)      // needs the document exactly as it was added
ms.Discard(id)      // only needs the ID
ms.Replace(newDoc)  // same ID, new content
ms.Vacuum()         // clean up after many discards (runs automatically too)
ms.Has(id)
ms.StoredFields(id)
ms.DocumentCount()
```

`Discard` hides a document at once and cleans the index up lazily. Automatic
vacuuming runs when at least 20 documents and 10% of the index are discarded;
change that with `Options.AutoVacuum`, or turn it off with
`Options.DisableAutoVacuum`.

## Compatibility with MiniSearch

go-minisearch follows MiniSearch 7.2 closely. The test suite runs MiniSearch
itself under Node.js and checks, on a corpus with accents, Greek, Japanese,
Arabic, emoji and punctuation, that:

- every result, score (to 1e-9), matched term and field is the same, for
  exact, prefix, fuzzy, boosted, filtered, combined and wildcard queries and
  for auto-suggestions;
- the saved JSON is the same, key for key, after adding, removing,
  discarding, replacing and vacuuming;
- an index saved by either library loads in the other and answers the same.

To get the same tie order as JavaScript, terms are compared as UTF-16 code
units and lowercasing follows JavaScript (dotted capital I, final sigma).

Differences, mostly because Go is not JavaScript:

- Options are functions (`minisearch.Prefix(true)`) instead of an object.
- Stored fields are in `SearchResult.Stored` instead of being mixed into the result.
- `Vacuum` runs synchronously (there is no batching or `isVacuuming`).
- Numeric IDs compare by value: `7`, `int64(7)` and `7.0` are the same ID.
  After loading, whole-number IDs are `int`.
- `ProcessTerm` returns a slice: nil or `[]string{""}` drops a term.
- An invalid `CombineWith` value panics, where MiniSearch throws.
- A `MiniSearch` is safe for concurrent use; option callbacks must not call
  back into the same index.

## Development

```sh
go test ./...                               # unit tests
(cd testdata/js && npm install) && go test ./...   # plus the JavaScript comparison
go test -bench . ./...                      # benchmarks
```

## License

MIT, © 2026 Abdul Moueed Alvi. go-minisearch is a port of MiniSearch by Luca
Ongaro, also MIT licensed; both notices are in [LICENSE](LICENSE).
