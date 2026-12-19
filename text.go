package minisearch

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// spaceOrPunctuation is MiniSearch's default separator: /[\n\r\p{Z}\p{P}]+/u
var spaceOrPunctuation = regexp.MustCompile(`[\n\r\p{Z}\p{P}]+`)

// DefaultTokenize splits text on spaces, newlines and Unicode punctuation,
// exactly like MiniSearch's default tokenizer. Like JavaScript's split, it can
// return empty strings at the start or end; the default term processing
// drops them.
func DefaultTokenize(text string, field string) []string {
	return spaceOrPunctuation.Split(text, -1)
}

// DefaultProcessTerm lowercases a term the way JavaScript's toLowerCase does.
func DefaultProcessTerm(term string, field string) []string {
	return []string{jsToLower(term)}
}

// DefaultStringifyField turns a field value into text the way JavaScript's
// toString would: numbers are formatted like JavaScript numbers, booleans as
// "true"/"false", and slices are joined with commas. Other values use
// fmt.Sprint.
func DefaultStringifyField(value any, field string) string {
	return jsString(value)
}

// DefaultExtractField reads a field from a document. It supports maps with
// string keys and structs (or pointers to structs). For structs it matches
// the field's json tag name first, then the Go field name, then the Go field
// name ignoring case. It returns nil when the field is missing.
func DefaultExtractField(doc any, field string) any {
	return extractField(reflect.ValueOf(doc), field)
}

func extractField(v reflect.Value, field string) any {
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return nil
	}
	switch v.Kind() {
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return nil
		}
		value := v.MapIndex(reflect.ValueOf(field).Convert(v.Type().Key()))
		if !value.IsValid() {
			return nil
		}
		return normalizeValue(value)
	case reflect.Struct:
		t := v.Type()
		index := -1
		for i := 0; i < t.NumField() && index < 0; i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == field {
				index = i
			}
		}
		for i := 0; i < t.NumField() && index < 0; i++ {
			if f := t.Field(i); f.IsExported() && f.Name == field {
				index = i
			}
		}
		for i := 0; i < t.NumField() && index < 0; i++ {
			if f := t.Field(i); f.IsExported() && strings.EqualFold(f.Name, field) {
				index = i
			}
		}
		if index < 0 {
			return nil
		}
		return normalizeValue(v.Field(index))
	}
	return nil
}

// normalizeValue unwraps pointers and interfaces; nil becomes a missing value.
func normalizeValue(v reflect.Value) any {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if (v.Kind() == reflect.Slice || v.Kind() == reflect.Map) && v.IsNil() {
		return nil
	}
	return v.Interface()
}

func jsString(value any) string {
	switch x := value.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return jsNumber(x)
	case float32:
		return jsNumber(float64(x))
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case fmt.Stringer:
		return x.String()
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return jsNumber(v.Float())
	case reflect.String:
		return v.String()
	case reflect.Bool:
		return jsString(v.Bool())
	case reflect.Slice, reflect.Array:
		parts := make([]string, v.Len())
		for i := range parts {
			parts[i] = jsString(normalizeValue(v.Index(i)))
		}
		return strings.Join(parts, ",")
	}
	return fmt.Sprint(value)
}

// jsNumber formats f the way JavaScript's Number.prototype.toString does.
func jsNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	case f < 0:
		return "-" + jsNumber(-f)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64) // d.dddde±XX
	mantissa, exp, _ := strings.Cut(s, "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	e, _ := strconv.Atoi(exp)
	k := len(digits)
	n := e + 1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	abs := n - 1
	if abs < 0 {
		abs = -abs
	}
	if k == 1 {
		return digits + "e" + sign + strconv.Itoa(abs)
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(abs)
}

// jsToLower lowercases like JavaScript's String.prototype.toLowerCase: Go's
// strings.ToLower plus the two differences that matter in practice, the
// dotted capital I (İ -> i̇) and the final form of sigma (Σ -> ς at the end of
// a word).
func jsToLower(s string) string {
	if !strings.ContainsAny(s, "\u0130\u03a3") {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 2)
	for i, r := range runes {
		switch r {
		case '\u0130':
			b.WriteString("i\u0307")
		case '\u03a3':
			if isFinalSigma(runes, i) {
				b.WriteRune('\u03c2')
			} else {
				b.WriteRune('\u03c3')
			}
		default:
			b.WriteString(strings.ToLower(string(r)))
		}
	}
	return b.String()
}

func isCased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

func isCaseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '^', '`', '\u00b7', '\u2018', '\u2019', '\u2024', '\ufe52', '\ufe55', '\uff07', '\uff0e', '\uff1a':
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// isFinalSigma implements the Final_Sigma condition of Unicode SpecialCasing.
func isFinalSigma(runes []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if isCaseIgnorable(runes[j]) {
			continue
		}
		before = isCased(runes[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(runes); j++ {
		if isCaseIgnorable(runes[j]) {
			continue
		}
		return !isCased(runes[j])
	}
	return true
}

// validTerm replaces invalid UTF-8 so a term has one spelling everywhere.
func validTerm(term string) string {
	if utf8.ValidString(term) {
		return term
	}
	return strings.ToValidUTF8(term, "\uFFFD")
}
