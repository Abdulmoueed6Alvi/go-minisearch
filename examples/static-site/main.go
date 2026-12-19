// Command static-site builds a search index for a static website in Go and
// writes it as search-index.json. index.html (next to this file) loads it in
// the browser with MiniSearch, the JavaScript library, and searches it there.
//
//	go run ./examples/static-site
//	python3 -m http.server -d examples/static-site
//
// Then open http://localhost:8000.
package main

import (
	"log"
	"os"
	"path/filepath"

	minisearch "github.com/Abdulmoueed6Alvi/go-minisearch"
)

type Page struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

func main() {
	pages := []Page{
		{"home", "Welcome", "A small site about Go, search and static websites.", "/"},
		{"install", "Installing Go", "Download Go, set up your PATH and run go version.", "/install/"},
		{"search", "Adding search to a static site", "Build the index at build time and search it in the browser.", "/search/"},
		{"modules", "Go modules", "Modules, versions, go.mod and go.sum explained.", "/modules/"},
	}

	// The options here must match the ones given to MiniSearch.loadJSON in index.html.
	ms, err := minisearch.New(minisearch.Options[Page]{
		Fields:      []string{"title", "body"},
		StoreFields: []string{"title", "url"},
	})
	if err != nil {
		log.Fatal(err)
	}
	if err := ms.AddAll(pages); err != nil {
		log.Fatal(err)
	}
	data, err := ms.MarshalJSON()
	if err != nil {
		log.Fatal(err)
	}
	out := filepath.Join("examples", "static-site", "search-index.json")
	if err := os.WriteFile(out, data, 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote %s (%d bytes, %d pages)", out, len(data), ms.DocumentCount())
}
