package minisearch

// docTable maps short document IDs to values. Short IDs are small,
// consecutive integers, so a slice beats a map for lookups.
type docTable[V any] struct {
	values  []V
	present []bool
	count   int
}

func (t *docTable[V]) get(id int) (V, bool) {
	if id >= 0 && id < len(t.values) && t.present[id] {
		return t.values[id], true
	}
	var zero V
	return zero, false
}

func (t *docTable[V]) at(id int) V {
	v, _ := t.get(id)
	return v
}

func (t *docTable[V]) has(id int) bool {
	return id >= 0 && id < len(t.present) && t.present[id]
}

func (t *docTable[V]) set(id int, v V) {
	for len(t.values) <= id {
		var zero V
		t.values = append(t.values, zero)
		t.present = append(t.present, false)
	}
	if !t.present[id] {
		t.count++
	}
	t.values[id] = v
	t.present[id] = true
}

func (t *docTable[V]) del(id int) {
	if t.has(id) {
		var zero V
		t.values[id] = zero
		t.present[id] = false
		t.count--
	}
}

// keys returns the IDs present, in ascending order.
func (t *docTable[V]) keys() []int {
	out := make([]int, 0, t.count)
	for id, ok := range t.present {
		if ok {
			out = append(out, id)
		}
	}
	return out
}
