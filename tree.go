package minisearch

import (
	"unicode/utf16"
)

// The term index is a radix tree whose edges are sequences of UTF-16 code
// units, the same layout as MiniSearch's SearchableMap. Using UTF-16 (and
// keeping children in insertion order) makes prefix and fuzzy lookups return
// terms in exactly the order MiniSearch does, and measures edit distances the
// way JavaScript strings do.

// treeEntry is either a leaf marker (child == nil) or an edge to a child node.
type treeEntry struct {
	key   []uint16
	child *treeNode
}

func (e *treeEntry) isLeaf() bool { return e.child == nil }

// treeNode keeps its entries in insertion order, like a JavaScript Map.
type treeNode struct {
	entries []treeEntry
}

func (n *treeNode) size() int { return len(n.entries) }

func (n *treeNode) hasLeaf() bool {
	for i := range n.entries {
		if n.entries[i].isLeaf() {
			return true
		}
	}
	return false
}

func (n *treeNode) setLeaf() {
	if !n.hasLeaf() {
		n.entries = append(n.entries, treeEntry{})
	}
}

func (n *treeNode) deleteLeaf() {
	for i := range n.entries {
		if n.entries[i].isLeaf() {
			n.entries = append(n.entries[:i], n.entries[i+1:]...)
			return
		}
	}
}

func (n *treeNode) indexOf(key []uint16) int {
	for i := range n.entries {
		e := &n.entries[i]
		if !e.isLeaf() && equalUnits(e.key, key) {
			return i
		}
	}
	return -1
}

func (n *treeNode) remove(i int) {
	n.entries = append(n.entries[:i], n.entries[i+1:]...)
}

func equalUnits(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasPrefixUnits(s, prefix []uint16) bool {
	return len(s) >= len(prefix) && equalUnits(s[:len(prefix)], prefix)
}

func concatUnits(a, b []uint16) []uint16 {
	out := make([]uint16, 0, len(a)+len(b))
	out = append(out, a...)
	return append(out, b...)
}

func toUnits(s string) []uint16 { return utf16.Encode([]rune(s)) }

func fromUnits(u []uint16) string { return string(utf16.Decode(u)) }

// jsLength is the length of s in UTF-16 code units, as JavaScript counts it.
func jsLength(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// termTree maps terms to values. Exact lookups use the map; the tree keeps
// only the shape of the keys, for prefix and fuzzy search.
type termTree[V any] struct {
	values map[string]V
	root   *treeNode
}

func newTermTree[V any]() *termTree[V] {
	return &termTree[V]{values: map[string]V{}, root: &treeNode{}}
}

func (t *termTree[V]) len() int { return len(t.values) }

func (t *termTree[V]) get(term string) (V, bool) {
	v, ok := t.values[term]
	return v, ok
}

func (t *termTree[V]) set(term string, value V) {
	if _, ok := t.values[term]; !ok {
		t.insert(toUnits(term))
	}
	t.values[term] = value
}

func (t *termTree[V]) delete(term string) {
	if _, ok := t.values[term]; !ok {
		return
	}
	delete(t.values, term)
	t.removeKey(toUnits(term))
}

// insert mirrors SearchableMap's createPath followed by setting the leaf.
func (t *termTree[V]) insert(key []uint16) {
	node := t.root
	pos := 0
outer:
	for pos < len(key) {
		for i := range node.entries {
			e := &node.entries[i]
			if e.isLeaf() || e.key[0] != key[pos] {
				continue
			}
			limit := len(key) - pos
			if len(e.key) < limit {
				limit = len(e.key)
			}
			offset := 1
			for offset < limit && key[pos+offset] == e.key[offset] {
				offset++
			}
			child := e.child
			if offset == len(e.key) {
				node = child
			} else {
				// Split the edge. The new edge goes last, as Map.set would put it.
				intermediate := &treeNode{entries: []treeEntry{{key: append([]uint16(nil), e.key[offset:]...), child: child}}}
				prefix := append([]uint16(nil), key[pos:pos+offset]...)
				node.remove(i)
				node.entries = append(node.entries, treeEntry{key: prefix, child: intermediate})
				node = intermediate
			}
			pos += offset
			continue outer
		}
		child := &treeNode{}
		node.entries = append(node.entries, treeEntry{key: append([]uint16(nil), key[pos:]...), child: child})
		node = child
		break
	}
	node.setLeaf()
}

type pathStep struct {
	node *treeNode
	key  []uint16
}

// trackDown follows key down the tree. It returns nil when key is not a node.
func trackDown(node *treeNode, key []uint16) (*treeNode, []pathStep) {
	var path []pathStep
	for len(key) > 0 {
		found := false
		for i := range node.entries {
			e := &node.entries[i]
			if !e.isLeaf() && hasPrefixUnits(key, e.key) {
				path = append(path, pathStep{node, e.key})
				node = e.child
				key = key[len(e.key):]
				found = true
				break
			}
		}
		if !found {
			path = append(path, pathStep{node, key})
			return nil, path
		}
	}
	return node, path
}

// removeKey mirrors SearchableMap's remove, cleanup and merge.
func (t *termTree[V]) removeKey(key []uint16) {
	node, path := trackDown(t.root, key)
	if node == nil {
		return
	}
	node.deleteLeaf()
	if node.size() == 0 {
		cleanup(path)
	} else if node.size() == 1 {
		e := node.entries[0]
		merge(path, e.key, e.child)
	}
}

func cleanup(path []pathStep) {
	if len(path) == 0 {
		return
	}
	last := path[len(path)-1]
	if i := last.node.indexOf(last.key); i >= 0 {
		last.node.remove(i)
	}
	if last.node.size() == 0 {
		cleanup(path[:len(path)-1])
	} else if last.node.size() == 1 {
		e := last.node.entries[0]
		if !e.isLeaf() {
			merge(path[:len(path)-1], e.key, e.child)
		}
	}
}

func merge(path []pathStep, key []uint16, child *treeNode) {
	if len(path) == 0 {
		return
	}
	last := path[len(path)-1]
	merged := concatUnits(last.key, key)
	last.node.entries = append(last.node.entries, treeEntry{key: merged, child: child})
	if i := last.node.indexOf(last.key); i >= 0 {
		last.node.remove(i)
	}
}

type termValue[V any] struct {
	term  string
	value V
}

// items returns every term in the order MiniSearch's iterator visits them:
// depth first, newest entry first.
func (t *termTree[V]) items() []termValue[V] {
	var out []termValue[V]
	t.collect(t.root, nil, &out)
	return out
}

func (t *termTree[V]) collect(node *treeNode, prefix []uint16, out *[]termValue[V]) {
	for i := len(node.entries) - 1; i >= 0; i-- {
		e := &node.entries[i]
		if e.isLeaf() {
			term := fromUnits(prefix)
			*out = append(*out, termValue[V]{term, t.values[term]})
		} else {
			t.collect(e.child, concatUnits(prefix, e.key), out)
		}
	}
}

// prefixItems returns every term that starts with prefix.
func (t *termTree[V]) prefixItems(prefix string) []termValue[V] {
	key := toUnits(prefix)
	node, path := trackDown(t.root, key)
	walked := key
	if node == nil {
		last := path[len(path)-1]
		rest := last.key
		base := key[:len(key)-len(rest)]
		for i := range last.node.entries {
			e := &last.node.entries[i]
			if !e.isLeaf() && hasPrefixUnits(e.key, rest) {
				node = e.child
				walked = concatUnits(base, e.key)
				break
			}
		}
		if node == nil {
			return nil
		}
	}
	var out []termValue[V]
	t.collect(node, walked, &out)
	return out
}

type fuzzyMatch[V any] struct {
	term     string
	value    V
	distance float64
}

// fuzzyGet returns the terms within maxDistance edits (Levenshtein, counted
// in UTF-16 code units) of query, in the order MiniSearch finds them.
func (t *termTree[V]) fuzzyGet(query string, maxDistance float64) []fuzzyMatch[V] {
	q := toUnits(query)
	row := make([]int, len(q)+1)
	for i := range row {
		row[i] = i
	}
	var out []fuzzyMatch[V]
	t.fuzzy(t.root, nil, row, q, maxDistance, &out)
	return out
}

func (t *termTree[V]) fuzzy(node *treeNode, prefix []uint16, row []int, q []uint16, maxDistance float64, out *[]fuzzyMatch[V]) {
	width := len(q) + 1
	for i := range node.entries {
		e := &node.entries[i]
		if e.isLeaf() {
			if d := float64(row[width-1]); d <= maxDistance {
				term := fromUnits(prefix)
				*out = append(*out, fuzzyMatch[V]{term, t.values[term], d})
			}
			continue
		}
		current := row
		pruned := false
		for _, ch := range e.key {
			previous := current
			current = make([]int, width)
			current[0] = previous[0] + 1
			smallest := current[0]
			for j := 1; j < width; j++ {
				cost := 1
				if q[j-1] == ch {
					cost = 0
				}
				v := current[j-1] + 1
				if previous[j]+1 < v {
					v = previous[j] + 1
				}
				if previous[j-1]+cost < v {
					v = previous[j-1] + cost
				}
				current[j] = v
				if v < smallest {
					smallest = v
				}
			}
			if float64(smallest) > maxDistance {
				pruned = true
				break
			}
		}
		if !pruned {
			t.fuzzy(e.child, concatUnits(prefix, e.key), current, q, maxDistance, out)
		}
	}
}
