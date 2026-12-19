# Changelog

All notable changes to this project are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [0.1.0] - 2026-12-19

### Added

- First release: a Go port of MiniSearch 7.2 (JavaScript).
- Indexing of maps and structs, with custom field extraction, tokenizing and
  term processing (stop words, synonyms, stemming).
- Search with prefix and fuzzy matching, field and term boosting, document
  boosting, filters, AND / OR / AND_NOT, nested query groups and the wildcard
  query; BM25+ ranking with adjustable parameters.
- Auto-suggestions.
- Remove, discard, replace and vacuum (manual and automatic).
- Saving and loading in MiniSearch's JSON format: indexes move both ways
  between Go and JavaScript.
- Tests that compare results, scores and the saved index with MiniSearch
  itself, running under Node.js.

[0.1.0]: https://github.com/Abdulmoueed6Alvi/go-minisearch/releases/tag/v0.1.0
