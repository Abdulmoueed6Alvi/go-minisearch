package minisearch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
)

// SerializationVersion is the version of the index format written by
// MarshalJSON. It is the format of MiniSearch 6 and 7.
const SerializationVersion = 2

// MarshalJSON writes the index in MiniSearch's format, so that JavaScript's
// MiniSearch.loadJSON (and LoadJSON) can read it. Document IDs and stored
// field values must be JSON-serializable.
func (ms *MiniSearch[T]) MarshalJSON() ([]byte, error) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.marshal()
}

// ToJSON is MarshalJSON under a friendlier name.
func (ms *MiniSearch[T]) ToJSON() ([]byte, error) { return ms.MarshalJSON() }

func writeValue(buf *bytes.Buffer, v any) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	buf.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
	return nil
}

func writeString(buf *bytes.Buffer, s string) {
	_ = writeValue(buf, s)
}

func writeNumber(buf *bytes.Buffer, f float64) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		buf.WriteString("null") // what JSON.stringify writes
		return
	}
	_ = writeValue(buf, f)
}

func (ms *MiniSearch[T]) marshal() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(`{"documentCount":`)
	buf.WriteString(strconv.Itoa(ms.documentCount))
	buf.WriteString(`,"nextId":`)
	buf.WriteString(strconv.Itoa(ms.nextID))

	buf.WriteString(`,"documentIds":{`)
	for i, short := range ms.documentIDs.keys() {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(`"` + strconv.Itoa(short) + `":`)
		if err := writeValue(&buf, ms.documentIDs.at(short)); err != nil {
			return nil, fmt.Errorf("minisearch: document ID: %w", err)
		}
	}

	buf.WriteString(`},"fieldIds":{`)
	names := make([]string, 0, len(ms.fieldIDs))
	for name := range ms.fieldIDs {
		names = append(names, name)
	}
	sort.SliceStable(names, func(i, j int) bool {
		a, b := ms.fieldIDs[names[i]], ms.fieldIDs[names[j]]
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	for i, name := range jsKeyOrder(names) {
		if i > 0 {
			buf.WriteByte(',')
		}
		writeString(&buf, name)
		buf.WriteString(":" + strconv.Itoa(ms.fieldIDs[name]))
	}

	buf.WriteString(`},"fieldLength":{`)
	for i, short := range ms.fieldLength.keys() {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(`"` + strconv.Itoa(short) + `":[`)
		for j, n := range ms.fieldLength.at(short) {
			if j > 0 {
				buf.WriteByte(',')
			}
			if n < 0 {
				buf.WriteString("null")
			} else {
				buf.WriteString(strconv.Itoa(n))
			}
		}
		buf.WriteByte(']')
	}

	buf.WriteString(`},"averageFieldLength":[`)
	for i, avg := range ms.avgLength {
		if i > 0 {
			buf.WriteByte(',')
		}
		if !ms.avgSet[i] {
			buf.WriteString("null")
		} else {
			writeNumber(&buf, avg)
		}
	}

	buf.WriteString(`],"storedFields":{`)
	for i, short := range ms.storedFields.keys() {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(`"` + strconv.Itoa(short) + `":{`)
		stored := ms.storedFields.at(short)
		keys := make([]string, 0, len(stored))
		for _, name := range ms.storeFields {
			if _, ok := stored[name]; ok && !containsString(keys, name) {
				keys = append(keys, name)
			}
		}
		extra := make([]string, 0)
		for name := range stored {
			if !containsString(keys, name) {
				extra = append(extra, name)
			}
		}
		sort.Strings(extra)
		for j, name := range jsKeyOrder(append(keys, extra...)) {
			if j > 0 {
				buf.WriteByte(',')
			}
			writeString(&buf, name)
			buf.WriteByte(':')
			if err := writeValue(&buf, stored[name]); err != nil {
				return nil, fmt.Errorf("minisearch: stored field %q: %w", name, err)
			}
		}
		buf.WriteByte('}')
	}

	buf.WriteString(`},"dirtCount":`)
	buf.WriteString(strconv.Itoa(ms.dirtCount))
	buf.WriteString(`,"index":[`)
	for i, item := range ms.index.items() {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteByte('[')
		writeString(&buf, item.term)
		buf.WriteString(",{")
		first := true
		for fieldID, list := range item.value.fields {
			if len(list) == 0 {
				continue
			}
			if !first {
				buf.WriteByte(',')
			}
			first = false
			buf.WriteString(`"` + strconv.Itoa(fieldID) + `":{`)
			for j, df := range list {
				if j > 0 {
					buf.WriteByte(',')
				}
				buf.WriteString(`"` + strconv.Itoa(df.doc) + `":` + strconv.Itoa(df.freq))
			}
			buf.WriteByte('}')
		}
		buf.WriteString("}]")
	}
	buf.WriteString(`],"serializationVersion":2}`)
	return buf.Bytes(), nil
}

type serialized struct {
	DocumentCount        *int                                  `json:"documentCount"`
	NextID               *int                                  `json:"nextId"`
	DocumentIDs          map[string]json.RawMessage            `json:"documentIds"`
	FieldIDs             map[string]int                        `json:"fieldIds"`
	FieldLength          map[string][]*float64                 `json:"fieldLength"`
	AverageFieldLength   []*float64                            `json:"averageFieldLength"`
	StoredFields         map[string]map[string]json.RawMessage `json:"storedFields"`
	DirtCount            int                                   `json:"dirtCount"`
	Index                []json.RawMessage                     `json:"index"`
	SerializationVersion int                                   `json:"serializationVersion"`
}

// LoadJSON loads an index written by MarshalJSON, or by JavaScript's
// JSON.stringify(miniSearch). Pass the same options that were used to build
// the index (Fields, StoreFields, Tokenize and so on).
//
// LoadJSON checks the shape of the data but otherwise trusts it: load only
// indexes you built or trust.
//
// Document IDs that are whole JSON numbers load as int, other numbers as
// float64. Stored field values load the way encoding/json decodes into any.
func LoadJSON[T any](data []byte, opts Options[T]) (*MiniSearch[T], error) {
	ms, err := New(opts)
	if err != nil {
		return nil, err
	}
	var s serialized
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("minisearch: cannot load index: %w", err)
	}
	version := s.SerializationVersion
	if version != 1 && version != 2 {
		return nil, errors.New("minisearch: cannot deserialize an index created with an incompatible version")
	}
	if s.DocumentCount == nil || s.NextID == nil || s.FieldIDs == nil {
		return nil, errors.New("minisearch: cannot load index: required data is missing")
	}
	if *s.NextID < 0 || *s.NextID > math.MaxInt32 {
		return nil, errors.New("minisearch: cannot load index: bad nextId")
	}
	ms.documentCount = *s.DocumentCount
	ms.nextID = *s.NextID
	ms.fieldIDs = s.FieldIDs
	ms.dirtCount = s.DirtCount
	for _, avg := range s.AverageFieldLength {
		if avg == nil {
			ms.avgLength = append(ms.avgLength, 0)
			ms.avgSet = append(ms.avgSet, false)
		} else {
			ms.avgLength = append(ms.avgLength, *avg)
			ms.avgSet = append(ms.avgSet, true)
		}
	}
	for k, raw := range s.DocumentIDs {
		short, err := shortID(k, ms.nextID)
		if err != nil {
			return nil, err
		}
		id, err := decodeID(raw)
		if err != nil {
			return nil, err
		}
		key, err := idKey(id)
		if err != nil {
			return nil, err
		}
		ms.documentIDs.set(short, id)
		ms.idToShortID[key] = short
	}
	for k, lengths := range s.FieldLength {
		short, err := shortID(k, ms.nextID)
		if err != nil {
			return nil, err
		}
		out := make([]int, len(lengths))
		for i, n := range lengths {
			if n == nil {
				out[i] = -1
			} else {
				out[i] = int(*n)
			}
		}
		ms.fieldLength.set(short, out)
	}
	for k, fields := range s.StoredFields {
		short, err := shortID(k, ms.nextID)
		if err != nil {
			return nil, err
		}
		stored := make(map[string]any, len(fields))
		for name, raw := range fields {
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, fmt.Errorf("minisearch: cannot load stored field %q: %w", name, err)
			}
			stored[name] = v
		}
		ms.storedFields.set(short, stored)
	}
	for _, raw := range s.Index {
		var entry []json.RawMessage
		if err := json.Unmarshal(raw, &entry); err != nil || len(entry) != 2 {
			return nil, errors.New("minisearch: cannot load index: bad index entry")
		}
		var term string
		if err := json.Unmarshal(entry[0], &term); err != nil {
			return nil, errors.New("minisearch: cannot load index: bad term")
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(entry[1], &fields); err != nil {
			return nil, errors.New("minisearch: cannot load index: bad term data")
		}
		td := &termData{}
		for fk, fraw := range fields {
			fieldID, err := strconv.Atoi(fk)
			if err != nil || fieldID < 0 || fieldID > 1<<16 {
				return nil, fmt.Errorf("minisearch: cannot load index: bad field ID %q", fk)
			}
			var freqs map[string]int
			if version == 1 {
				var v1 struct {
					DS map[string]int `json:"ds"`
				}
				if err := json.Unmarshal(fraw, &v1); err != nil {
					return nil, errors.New("minisearch: cannot load index: bad term data")
				}
				freqs = v1.DS
			} else if err := json.Unmarshal(fraw, &freqs); err != nil {
				return nil, errors.New("minisearch: cannot load index: bad term data")
			}
			list := make([]docFreq, 0, len(freqs))
			for dk, freq := range freqs {
				doc, err := shortID(dk, ms.nextID)
				if err != nil {
					return nil, err
				}
				list = append(list, docFreq{doc: doc, freq: freq})
			}
			sort.Slice(list, func(i, j int) bool { return list[i].doc < list[j].doc })
			for len(td.fields) <= fieldID {
				td.fields = append(td.fields, nil)
			}
			td.fields[fieldID] = list
		}
		ms.index.set(validTerm(term), td)
	}
	return ms, nil
}

// shortID parses a document key of the serialized index.
func shortID(key string, nextID int) (int, error) {
	n, err := strconv.Atoi(key)
	if err != nil || n < 0 || n >= nextID {
		return 0, fmt.Errorf("minisearch: cannot load index: bad document key %q", key)
	}
	return n, nil
}

func decodeID(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("minisearch: cannot load document ID: %w", err)
	}
	if n, ok := v.(json.Number); ok {
		if i, err := strconv.ParseInt(string(n), 10, 64); err == nil && i >= math.MinInt && i <= math.MaxInt {
			return int(i), nil
		}
		f, err := n.Float64()
		if err != nil {
			return nil, fmt.Errorf("minisearch: cannot load document ID: %w", err)
		}
		if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return int(f), nil
		}
		return f, nil
	}
	return v, nil
}
