package minisearch

import "testing"

func benchIndex(b *testing.B) *MiniSearch[Document] {
	b.Helper()
	ms, _ := New(Options[Document]{Fields: []string{"title", "text"}, DisableAutoVacuum: true})
	_ = ms.AddAll(makeDocuments(5000, 1))
	return ms
}

func BenchmarkAddAll(b *testing.B) {
	docs := makeDocuments(5000, 1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ms, _ := New(Options[Document]{Fields: []string{"title", "text"}})
		_ = ms.AddAll(docs)
	}
}

func BenchmarkSearchExact(b *testing.B) {
	ms := benchIndex(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ms.Search("zen art")
	}
}

func BenchmarkSearchPrefixFuzzy(b *testing.B) {
	ms := benchIndex(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ms.Search("serch engin", Prefix(true), Fuzzy(0.2))
	}
}

func BenchmarkAutoSuggest(b *testing.B) {
	ms := benchIndex(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ms.AutoSuggest("zen ar")
	}
}
