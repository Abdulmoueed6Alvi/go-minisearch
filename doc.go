// Package minisearch is a small, fast in-memory full-text search engine with
// prefix search, fuzzy matching, field boosting, auto-suggestions and BM25+
// ranking.
//
// It is a Go port of MiniSearch (https://github.com/lucaong/minisearch), the
// JavaScript library. It gives the same results and scores as MiniSearch
// 7.2, and its index format is the same: an index built and saved in Go can
// be loaded in the browser with MiniSearch.loadJSON, and an index saved by
// MiniSearch can be loaded with LoadJSON. That makes it easy to build a
// search index on a Go server or at build time and search it client-side.
//
// Basic use:
//
//	ms, _ := minisearch.New(minisearch.Options[minisearch.Document]{
//		Fields:      []string{"title", "text"},
//		StoreFields: []string{"title"},
//	})
//	_ = ms.AddAll(docs)
//	results := ms.Search("zen art", minisearch.Prefix(true), minisearch.Fuzzy(0.2))
//
// Documents can be maps (Document is map[string]any) or structs; struct
// fields are matched by json tag, then by name. Use Options.ExtractField for
// anything else.
package minisearch
