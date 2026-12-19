package minisearch

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strconv"
	"sync"
)

// Errors returned when adding, removing or discarding documents. They are
// wrapped, so test them with errors.Is.
var (
	ErrMissingID   = errors.New("minisearch: document has no ID")
	ErrDuplicateID = errors.New("minisearch: duplicate document ID")
	ErrNotFound    = errors.New("minisearch: document is not in the index")
	ErrInvalidID   = errors.New("minisearch: document ID cannot be used as a map key")
)

// Document is a convenient document type: a map from field name to value.
type Document = map[string]any

// VacuumConditions say when vacuuming should run: only when at least
// MinDirtCount documents were discarded and they make up at least
// MinDirtFactor of the index. Zero values mean the defaults (20 and 0.1).
type VacuumConditions struct {
	MinDirtCount  int
	MinDirtFactor float64
}

// Default vacuum conditions, the same as MiniSearch's.
const (
	DefaultMinDirtCount  = 20
	DefaultMinDirtFactor = 0.1
)

// Options configure a MiniSearch index. Only Fields is required.
//
// The function options receive the field name as their last argument. When
// a query is tokenized or processed the field name is the empty string, as
// in MiniSearch.
type Options[T any] struct {
	// Fields to index. Required (it may be empty but not nil).
	Fields []string
	// IDField is the field that uniquely identifies a document. Default "id".
	IDField string
	// StoreFields are copied into search results (SearchResult.Stored).
	StoreFields []string
	// ExtractField reads a field's value from a document. Return nil when
	// the field is missing. Default: DefaultExtractField.
	ExtractField func(doc T, field string) any
	// StringifyField turns a field value into text. Default: DefaultStringifyField.
	StringifyField func(value any, field string) string
	// Tokenize splits text into terms. Default: DefaultTokenize.
	Tokenize func(text string, field string) []string
	// ProcessTerm normalizes a term. Return one term, several terms (to
	// index synonyms or variants), or nil (or a single empty string) to drop
	// it. Default: DefaultProcessTerm (lowercase).
	ProcessTerm func(term string, field string) []string
	// SearchOptions are the default options of every search.
	SearchOptions []SearchOption
	// AutoSuggestOptions are the default options of AutoSuggest. They apply
	// on top of the built-in ones (all terms must match, last term is a prefix).
	AutoSuggestOptions []SearchOption
	// Logger receives warnings, such as a document that changed before it
	// was removed. Default: log/slog's default logger.
	Logger func(level, message, code string)
	// AutoVacuum sets when Discard cleans up the index by itself. Nil means
	// the default conditions. Ignored when DisableAutoVacuum is set.
	AutoVacuum *VacuumConditions
	// DisableAutoVacuum turns automatic vacuuming off. Call Vacuum yourself.
	DisableAutoVacuum bool
}

// docFreq is the number of times a term appears in one field of one document.
type docFreq struct {
	doc  int
	freq int
}

// termData holds, for one term, its frequencies by field ID. Each list is
// sorted by short document ID; an empty list means the field is absent.
type termData struct {
	fields [][]docFreq
}

func (d *termData) empty() bool {
	for _, f := range d.fields {
		if len(f) > 0 {
			return false
		}
	}
	return true
}

func (d *termData) field(id int) []docFreq {
	if id < 0 || id >= len(d.fields) {
		return nil
	}
	return d.fields[id]
}

func findDoc(list []docFreq, doc int) (int, bool) {
	i := sort.Search(len(list), func(i int) bool { return list[i].doc >= doc })
	return i, i < len(list) && list[i].doc == doc
}

// MiniSearch is an in-memory full-text search index. It is a Go port of the
// MiniSearch JavaScript library, and its serialized form can be loaded by
// MiniSearch in a browser.
//
// A MiniSearch is safe for concurrent use. Option functions (Tokenize,
// Filter, BoostDocument and so on) run while the index is locked, so they
// must not call methods of the same index.
type MiniSearch[T any] struct {
	mu sync.Mutex

	fields             []string
	idField            string
	storeFields        []string
	extract            func(doc T, field string) any
	stringify          func(value any, field string) string
	tokenize           func(text, field string) []string
	processTerm        func(term, field string) []string
	logger             func(level, message, code string)
	autoVacuum         *VacuumConditions
	searchOptions      []SearchOption
	autoSuggestOptions []SearchOption

	index         *termTree[*termData]
	documentCount int
	documentIDs   docTable[any] // short ID -> original ID
	idToShortID   map[any]int   // normalized ID -> short ID
	fieldIDs      map[string]int
	fieldLength   docTable[[]int] // short ID -> length by field ID (-1 = none)
	avgLength     []float64
	avgSet        []bool
	nextID        int
	storedFields  docTable[map[string]any]
	dirtCount     int
}

// New creates an empty index.
func New[T any](opts Options[T]) (*MiniSearch[T], error) {
	if opts.Fields == nil {
		return nil, errors.New(`minisearch: option "Fields" must be provided`)
	}
	ms := &MiniSearch[T]{
		fields:      append([]string(nil), opts.Fields...),
		idField:     opts.IDField,
		storeFields: append([]string(nil), opts.StoreFields...),
		extract:     opts.ExtractField,
		stringify:   opts.StringifyField,
		tokenize:    opts.Tokenize,
		processTerm: opts.ProcessTerm,
		logger:      opts.Logger,
	}
	if ms.idField == "" {
		ms.idField = "id"
	}
	if ms.extract == nil {
		ms.extract = func(doc T, field string) any { return DefaultExtractField(doc, field) }
	}
	if ms.stringify == nil {
		ms.stringify = DefaultStringifyField
	}
	if ms.tokenize == nil {
		ms.tokenize = DefaultTokenize
	}
	if ms.processTerm == nil {
		ms.processTerm = DefaultProcessTerm
	}
	if ms.logger == nil {
		ms.logger = defaultLogger
	}
	if !opts.DisableAutoVacuum {
		c := VacuumConditions{}
		if opts.AutoVacuum != nil {
			c = *opts.AutoVacuum
		}
		ms.autoVacuum = &c
	}
	ms.searchOptions = append(append([]SearchOption(nil), defaultSearchOptions...), opts.SearchOptions...)
	ms.autoSuggestOptions = append(append([]SearchOption(nil), defaultAutoSuggestOptions...), opts.AutoSuggestOptions...)
	ms.fieldIDs = make(map[string]int, len(ms.fields))
	for i, f := range ms.fields {
		ms.fieldIDs[f] = i
	}
	ms.reset()
	return ms, nil
}

func defaultLogger(level, message, code string) {
	switch level {
	case "error":
		slog.Error(message, "code", code)
	case "info":
		slog.Info(message, "code", code)
	case "debug":
		slog.Debug(message, "code", code)
	default:
		slog.Warn(message, "code", code)
	}
}

func (ms *MiniSearch[T]) reset() {
	ms.index = newTermTree[*termData]()
	ms.documentCount = 0
	ms.documentIDs = docTable[any]{}
	ms.idToShortID = map[any]int{}
	ms.fieldLength = docTable[[]int]{}
	ms.avgLength = nil
	ms.avgSet = nil
	ms.storedFields = docTable[map[string]any]{}
	ms.nextID = 0
	ms.dirtCount = 0
}

// idKey normalizes an ID for lookups: all numeric types compare by value, as
// JavaScript numbers do, so 7, int64(7) and 7.0 are the same ID.
func idKey(id any) (any, error) {
	switch x := id.(type) {
	case nil:
		return nil, ErrMissingID
	case string:
		return x, nil
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f, nil
		}
		return string(x), nil
	}
	v := reflect.ValueOf(id)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(v.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.String:
		return v.String(), nil
	}
	if !v.Type().Comparable() {
		return nil, fmt.Errorf("%w: %T", ErrInvalidID, id)
	}
	return id, nil
}

func idString(id any) string {
	if s, ok := id.(string); ok {
		return strconv.Quote(s)
	}
	return jsString(id)
}

// Add indexes a document. It returns an error wrapping ErrMissingID or
// ErrDuplicateID when the document's ID is missing or already indexed.
func (ms *MiniSearch[T]) Add(doc T) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.add(doc)
}

// AddAll indexes several documents. It stops at the first error.
func (ms *MiniSearch[T]) AddAll(docs []T) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for _, d := range docs {
		if err := ms.add(d); err != nil {
			return err
		}
	}
	return nil
}

func (ms *MiniSearch[T]) add(doc T) error {
	id := ms.extract(doc, ms.idField)
	if id == nil {
		return fmt.Errorf("%w: field %q is missing", ErrMissingID, ms.idField)
	}
	key, err := idKey(id)
	if err != nil {
		return err
	}
	if _, dup := ms.idToShortID[key]; dup {
		return fmt.Errorf("%w: %s", ErrDuplicateID, idString(id))
	}
	short := ms.nextID
	ms.idToShortID[key] = short
	ms.documentIDs.set(short, id)
	ms.documentCount++
	ms.nextID++
	ms.saveStoredFields(short, doc)

	for _, field := range ms.fields {
		value := ms.extract(doc, field)
		if value == nil {
			continue
		}
		tokens := ms.tokenize(ms.stringify(value, field), field)
		fieldID := ms.fieldIDs[field]
		ms.addFieldLength(short, fieldID, ms.documentCount-1, uniqueCount(tokens))
		for _, token := range tokens {
			for _, term := range processed(ms.processTerm(token, field)) {
				ms.addTerm(fieldID, short, term)
			}
		}
	}
	return nil
}

// processed applies MiniSearch's rules to a ProcessTerm result: a single
// empty term is dropped; several terms are all kept.
func processed(terms []string) []string {
	if len(terms) == 1 && terms[0] == "" {
		return nil
	}
	return terms
}

func uniqueCount(tokens []string) int {
	seen := make(map[string]struct{}, len(tokens))
	for _, t := range tokens {
		seen[t] = struct{}{}
	}
	return len(seen)
}

// Remove removes a document. The document must have the same content it had
// when it was added, or the index can be corrupted; use Discard when you only
// have the ID or the document has changed.
func (ms *MiniSearch[T]) Remove(doc T) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.remove(doc)
}

// RemoveAll removes the given documents.
func (ms *MiniSearch[T]) RemoveAll(docs []T) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for _, d := range docs {
		if err := ms.remove(d); err != nil {
			return err
		}
	}
	return nil
}

// Clear removes every document, leaving an empty index.
func (ms *MiniSearch[T]) Clear() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.reset()
}

func (ms *MiniSearch[T]) remove(doc T) error {
	id := ms.extract(doc, ms.idField)
	if id == nil {
		return fmt.Errorf("%w: field %q is missing", ErrMissingID, ms.idField)
	}
	key, err := idKey(id)
	if err != nil {
		return err
	}
	short, ok := ms.idToShortID[key]
	if !ok {
		return fmt.Errorf("%w: cannot remove document with ID %s", ErrNotFound, idString(id))
	}
	for _, field := range ms.fields {
		value := ms.extract(doc, field)
		if value == nil {
			continue
		}
		tokens := ms.tokenize(ms.stringify(value, field), field)
		fieldID := ms.fieldIDs[field]
		ms.removeFieldLength(fieldID, ms.documentCount, uniqueCount(tokens))
		for _, token := range tokens {
			for _, term := range processed(ms.processTerm(token, field)) {
				ms.removeTerm(fieldID, short, term)
			}
		}
	}
	ms.storedFields.del(short)
	ms.documentIDs.del(short)
	delete(ms.idToShortID, key)
	ms.fieldLength.del(short)
	ms.documentCount--
	return nil
}

// Discard removes a document by ID, without needing its content. Its terms
// are cleaned out of the index lazily, or all at once by Vacuum (which runs
// automatically unless disabled).
func (ms *MiniSearch[T]) Discard(id any) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if err := ms.discard(id); err != nil {
		return err
	}
	ms.maybeAutoVacuum()
	return nil
}

// DiscardAll discards several documents, vacuuming at most once at the end.
func (ms *MiniSearch[T]) DiscardAll(ids []any) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	defer ms.maybeAutoVacuum()
	for _, id := range ids {
		if err := ms.discard(id); err != nil {
			return err
		}
	}
	return nil
}

func (ms *MiniSearch[T]) discard(id any) error {
	key, err := idKey(id)
	if err != nil {
		return err
	}
	short, ok := ms.idToShortID[key]
	if !ok {
		return fmt.Errorf("%w: cannot discard document with ID %s", ErrNotFound, idString(id))
	}
	delete(ms.idToShortID, key)
	ms.documentIDs.del(short)
	ms.storedFields.del(short)
	for fieldID, length := range ms.fieldLength.at(short) {
		if length >= 0 {
			ms.removeFieldLength(fieldID, ms.documentCount, length)
		}
	}
	ms.fieldLength.del(short)
	ms.documentCount--
	ms.dirtCount++
	return nil
}

// Replace replaces the indexed document that has the same ID as doc.
func (ms *MiniSearch[T]) Replace(doc T) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	id := ms.extract(doc, ms.idField)
	if err := ms.discard(id); err != nil {
		return err
	}
	ms.maybeAutoVacuum()
	return ms.add(doc)
}

// Vacuum removes the leftovers of discarded documents from the index. It runs
// synchronously.
func (ms *MiniSearch[T]) Vacuum() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.vacuum()
}

// VacuumIf vacuums only when the conditions are met, and reports whether it did.
func (ms *MiniSearch[T]) VacuumIf(c VacuumConditions) bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if !ms.vacuumConditionsMet(c) {
		return false
	}
	ms.vacuum()
	return true
}

func (ms *MiniSearch[T]) maybeAutoVacuum() {
	if ms.autoVacuum != nil && ms.vacuumConditionsMet(*ms.autoVacuum) {
		ms.vacuum()
	}
}

func (ms *MiniSearch[T]) vacuumConditionsMet(c VacuumConditions) bool {
	count, factor := c.MinDirtCount, c.MinDirtFactor
	if count == 0 {
		count = DefaultMinDirtCount
	}
	if factor == 0 {
		factor = DefaultMinDirtFactor
	}
	return ms.dirtCount >= count && ms.dirtFactor() >= factor
}

func (ms *MiniSearch[T]) vacuum() {
	initial := ms.dirtCount
	for _, item := range ms.index.items() {
		data := item.value
		for fieldID, list := range data.fields {
			kept := list[:0]
			for _, df := range list {
				if ms.documentIDs.has(df.doc) {
					kept = append(kept, df)
				}
			}
			data.fields[fieldID] = kept
		}
		if data.empty() {
			ms.index.delete(item.term)
		}
	}
	ms.dirtCount -= initial
}

func (ms *MiniSearch[T]) dirtFactor() float64 {
	return float64(ms.dirtCount) / float64(1+ms.documentCount+ms.dirtCount)
}

// DirtCount is the number of discarded documents whose terms are still in the index.
func (ms *MiniSearch[T]) DirtCount() int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.dirtCount
}

// DirtFactor is the share of the index taken by discarded documents, from 0 to 1.
func (ms *MiniSearch[T]) DirtFactor() float64 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.dirtFactor()
}

// Has reports whether a document with this ID is indexed.
func (ms *MiniSearch[T]) Has(id any) bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	key, err := idKey(id)
	if err != nil {
		return false
	}
	_, ok := ms.idToShortID[key]
	return ok
}

// StoredFields returns the stored fields of a document, or nil when it is not
// indexed. The returned map must not be modified.
func (ms *MiniSearch[T]) StoredFields(id any) map[string]any {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	key, err := idKey(id)
	if err != nil {
		return nil
	}
	short, ok := ms.idToShortID[key]
	if !ok {
		return nil
	}
	return ms.storedFields.at(short)
}

// DocumentCount is the number of indexed documents.
func (ms *MiniSearch[T]) DocumentCount() int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.documentCount
}

// TermCount is the number of distinct terms in the index.
func (ms *MiniSearch[T]) TermCount() int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.index.len()
}

// -- index internals --------------------------------------------------------

func (ms *MiniSearch[T]) addTerm(fieldID, short int, term string) {
	term = validTerm(term)
	data, ok := ms.index.get(term)
	if !ok {
		data = &termData{}
		ms.index.set(term, data)
	}
	for len(data.fields) <= fieldID {
		data.fields = append(data.fields, nil)
	}
	list := data.fields[fieldID]
	i, found := findDoc(list, short)
	if found {
		list[i].freq++
		return
	}
	list = append(list, docFreq{})
	copy(list[i+1:], list[i:])
	list[i] = docFreq{doc: short, freq: 1}
	data.fields[fieldID] = list
}

func (ms *MiniSearch[T]) removeTerm(fieldID, short int, term string) {
	term = validTerm(term)
	data, ok := ms.index.get(term)
	if !ok {
		ms.warnDocumentChanged(short, fieldID, term)
		return
	}
	list := data.field(fieldID)
	i, found := findDoc(list, short)
	switch {
	case !found:
		ms.warnDocumentChanged(short, fieldID, term)
	case list[i].freq <= 1:
		data.fields[fieldID] = append(list[:i], list[i+1:]...)
	default:
		list[i].freq--
	}
	if data.empty() {
		ms.index.delete(term)
	}
}

func (ms *MiniSearch[T]) warnDocumentChanged(short, fieldID int, term string) {
	for name, id := range ms.fieldIDs {
		if id == fieldID {
			ms.logger("warn", fmt.Sprintf(
				"MiniSearch: document with ID %s has changed before removal: term %q was not present in field %q. Removing a document after it has changed can corrupt the index!",
				idString(ms.documentIDs.at(short)), term, name), "version_conflict")
			return
		}
	}
}

func (ms *MiniSearch[T]) addFieldLength(short, fieldID, count, length int) {
	lengths := ms.fieldLength.at(short)
	for len(lengths) <= fieldID {
		lengths = append(lengths, -1)
	}
	lengths[fieldID] = length
	ms.fieldLength.set(short, lengths)
	ms.growAvg(fieldID)
	avg := ms.avgLength[fieldID]
	total := avg*float64(count) + float64(length)
	ms.avgLength[fieldID] = total / float64(count+1)
	ms.avgSet[fieldID] = true
}

func (ms *MiniSearch[T]) removeFieldLength(fieldID, count, length int) {
	ms.growAvg(fieldID)
	ms.avgSet[fieldID] = true
	if count == 1 {
		ms.avgLength[fieldID] = 0
		return
	}
	total := ms.avgLength[fieldID]*float64(count) - float64(length)
	ms.avgLength[fieldID] = total / float64(count-1)
}

func (ms *MiniSearch[T]) growAvg(fieldID int) {
	for len(ms.avgLength) <= fieldID {
		ms.avgLength = append(ms.avgLength, 0)
		ms.avgSet = append(ms.avgSet, false)
	}
}

func (ms *MiniSearch[T]) saveStoredFields(short int, doc T) {
	if len(ms.storeFields) == 0 {
		return
	}
	stored := ms.storedFields.at(short)
	if stored == nil {
		stored = map[string]any{}
		ms.storedFields.set(short, stored)
	}
	for _, name := range ms.storeFields {
		if v := ms.extract(doc, name); v != nil {
			stored[name] = v
		}
	}
}
