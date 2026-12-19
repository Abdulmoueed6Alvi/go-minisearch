package minisearch_test

import (
	"fmt"
	"os"

	minisearch "github.com/Abdulmoueed6Alvi/go-minisearch"
)

var documents = []minisearch.Document{
	{"id": 1, "title": "Moby Dick", "text": "Call me Ishmael. Some years ago...", "category": "fiction"},
	{"id": 2, "title": "Zen and the Art of Motorcycle Maintenance", "text": "I can see by my watch...", "category": "fiction"},
	{"id": 3, "title": "Neuromancer", "text": "The sky above the port was...", "category": "fiction"},
	{"id": 4, "title": "Zen and the Art of Archery", "text": "At first sight it must seem...", "category": "non-fiction"},
}

func Example() {
	ms, err := minisearch.New(minisearch.Options[minisearch.Document]{
		Fields:      []string{"title", "text"},
		StoreFields: []string{"title", "category"},
	})
	if err != nil {
		panic(err)
	}
	if err := ms.AddAll(documents); err != nil {
		panic(err)
	}
	for _, r := range ms.Search("zen art motorcycle") {
		fmt.Printf("%v %s (%.2f)\n", r.ID, r.Stored["title"], r.Score)
	}
	// Output:
	// 2 Zen and the Art of Motorcycle Maintenance (9.93)
	// 4 Zen and the Art of Archery (3.71)
}

func ExampleMiniSearch_Search_options() {
	ms, _ := minisearch.New(minisearch.Options[minisearch.Document]{Fields: []string{"title", "text"}})
	_ = ms.AddAll(documents)

	// Prefix and fuzzy search: "moto" matches "motorcycle", "ismael" matches "ishmael".
	for _, r := range ms.Search("moto ismael", minisearch.Prefix(true), minisearch.Fuzzy(0.2)) {
		fmt.Println(r.ID, r.Terms)
	}

	// Only documents with every term, matches in the title count three times.
	for _, r := range ms.Search("zen archery", minisearch.CombineWith(minisearch.AND),
		minisearch.Boost(map[string]float64{"title": 3})) {
		fmt.Println(r.ID)
	}
	// Output:
	// 1 [ishmael]
	// 2 [motorcycle]
	// 4
}

func ExampleMiniSearch_SearchQuery() {
	ms, _ := minisearch.New(minisearch.Options[minisearch.Document]{Fields: []string{"title"}})
	_ = ms.AddAll(documents)

	// zen AND (archery OR motorcycle)
	q := minisearch.And(minisearch.Text("zen"), minisearch.Or(minisearch.Text("archery"), minisearch.Text("motorcycle")))
	fmt.Println(len(ms.SearchQuery(q)))

	// Every document except those about zen.
	for _, r := range ms.SearchQuery(minisearch.AndNot(minisearch.Wildcard, minisearch.Text("zen"))) {
		fmt.Println(r.ID)
	}
	// Output:
	// 2
	// 1
	// 3
}

func ExampleMiniSearch_AutoSuggest() {
	ms, _ := minisearch.New(minisearch.Options[minisearch.Document]{Fields: []string{"title"}})
	_ = ms.AddAll(documents)
	for _, s := range ms.AutoSuggest("zen ar") {
		fmt.Println(s.Suggestion)
	}
	// Unordered output:
	// zen archery art
	// zen art
}

type Movie struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Year  int    `json:"year"`
}

func ExampleNew_structs() {
	ms, _ := minisearch.New(minisearch.Options[Movie]{Fields: []string{"title", "year"}, StoreFields: []string{"year"}})
	_ = ms.AddAll([]Movie{{1, "Blade Runner", 1982}, {2, "Blade Runner 2049", 2017}})
	for _, r := range ms.Search("blade 2017", minisearch.CombineWith(minisearch.AND)) {
		fmt.Println(r.ID, r.Stored["year"])
	}
	// Output:
	// 2 2017
}

func ExampleLoadJSON() {
	opts := minisearch.Options[minisearch.Document]{Fields: []string{"title", "text"}}
	ms, _ := minisearch.New(opts)
	_ = ms.AddAll(documents)

	// Save the index. In the browser: MiniSearch.loadJSON(json, { fields: ['title', 'text'] })
	data, err := ms.MarshalJSON()
	if err != nil {
		panic(err)
	}
	_ = os.WriteFile(os.DevNull, data, 0o644)

	// Load it back with the same options.
	loaded, err := minisearch.LoadJSON(data, opts)
	if err != nil {
		panic(err)
	}
	fmt.Println(loaded.DocumentCount(), loaded.Search("neuromancer")[0].ID)
	// Output:
	// 4 3
}
