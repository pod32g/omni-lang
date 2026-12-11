package vm

import (
	"encoding/base64"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/omni-lang/omni/internal/mir"
)

// stdIntrinsics implement std functions natively, matching the C runtime
// (runtime/omni_rt.c) byte for byte; see docs/STDLIB.md. They take
// precedence over execIntrinsic's switch.
var stdIntrinsics map[string]func(args []Result) Result

func init() {
	stdIntrinsics = map[string]func(args []Result) Result{
		"std.string_to_int":   func(a []Result) Result { return stringToInt(str(a[0])) },
		"std.string_to_float": func(a []Result) Result { return stringToFloat(str(a[0])) },

		// std.array (results are fresh arrays unless noted)
		"std.array.append":  func(a []Result) Result { return sliceInsert(a[0], sliceLen(a[0]), a[1]) },
		"std.array.prepend": func(a []Result) Result { return sliceInsert(a[0], 0, a[1]) },
		"std.array.insert":  func(a []Result) Result { return sliceInsert(a[0], num(a[1]), a[2]) },
		"std.array.remove":  func(a []Result) Result { return sliceRemove(a[0], num(a[1])) },
		"std.array.slice":   func(a []Result) Result { return sliceSub(a[0], num(a[1]), num(a[2])) },
		"std.array.concat":  func(a []Result) Result { return sliceConcat(a[0], a[1]) },
		"std.array.reverse": func(a []Result) Result { return sliceReverse(a[0]) },
		"std.array.fill":    func(a []Result) Result { sliceFill(a[0], a[1]); return Result{Type: "void"} },
		"std.array.copy":    func(a []Result) Result { sliceCopy(a[0], a[1], num(a[2])); return Result{Type: "void"} },
		"std.array.index_of": func(a []Result) Result {
			return Result{Type: "int", Value: sliceIndexOf(a[0], a[1])}
		},
		"std.array.contains": func(a []Result) Result {
			return Result{Type: "bool", Value: sliceIndexOf(a[0], a[1]) >= 0}
		},
		"std.array.length": func(a []Result) Result { return Result{Type: "int", Value: sliceLen(a[0])} },
		"std.array.get": func(a []Result) Result {
			v := reflect.ValueOf(a[0].Value)
			i := num(a[1])
			checkIndex(i, v.Len())
			return elemResult(a[0].Type, v.Index(i).Interface())
		},
		"std.array.set": func(a []Result) Result {
			v := reflect.ValueOf(a[0].Value)
			i := num(a[1])
			checkIndex(i, v.Len())
			v.Index(i).Set(elemValue(v.Type().Elem(), a[2]))
			return Result{Type: "void"}
		},

		// std.math (float)
		"std.math.sqrt":  floatFn(math.Sqrt),
		"std.math.cbrt":  floatFn(math.Cbrt),
		"std.math.floor": floatFn(math.Floor),
		"std.math.ceil":  floatFn(math.Ceil),
		"std.math.round": floatFn(math.Round), // C round: half away from zero
		"std.math.trunc": floatFn(math.Trunc),
		"std.math.sin":   floatFn(math.Sin),
		"std.math.cos":   floatFn(math.Cos),
		"std.math.tan":   floatFn(math.Tan),
		"std.math.asin":  floatFn(math.Asin),
		"std.math.acos":  floatFn(math.Acos),
		"std.math.atan":  floatFn(math.Atan),
		"std.math.exp":   floatFn(math.Exp),
		"std.math.log":   floatFn(math.Log),
		"std.math.log10": floatFn(math.Log10),
		"std.math.log2":  floatFn(math.Log2),
		"std.math.sinh":  floatFn(math.Sinh),
		"std.math.cosh":  floatFn(math.Cosh),
		"std.math.tanh":  floatFn(math.Tanh),
		"std.math.atan2": func(a []Result) Result { return Result{Type: "float", Value: math.Atan2(flt(a[0]), flt(a[1]))} },
		"std.math.pow":   func(a []Result) Result { return Result{Type: "float", Value: math.Pow(flt(a[0]), flt(a[1]))} },

		// std.string (encodings; byte-oriented like the C runtime)
		"std.string.encode_base64": strFn(func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }),
		"std.string.decode_base64": strFn(func(s string) string {
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return ""
			}
			return string(b)
		}),
		"std.string.encode_url":    strFn(encodeURL),
		"std.string.decode_url":    strFn(decodeURL),
		"std.string.escape_html":   strFn(escapeHTML),
		"std.string.unescape_html": strFn(unescapeHTML),
		"std.string.escape_json":   strFn(escapeJSON),
		"std.string.escape_shell": strFn(func(s string) string {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}),

		// std.collections (map<string, int>)
		"std.collections.size": func(a []Result) Result { return Result{Type: "int", Value: len(mapOf(a[0]))} },
		"std.collections.get": func(a []Result) Result {
			v, _ := mapOf(a[0])[str(a[1])].(int)
			return Result{Type: "int", Value: v}
		},
		"std.collections.set": func(a []Result) Result {
			mapOf(a[0])[str(a[1])] = num(a[2])
			return Result{Type: "void"}
		},
		"std.collections.has": func(a []Result) Result {
			_, ok := mapOf(a[0])[str(a[1])]
			return Result{Type: "bool", Value: ok}
		},
		"std.collections.remove": func(a []Result) Result {
			m := mapOf(a[0])
			_, ok := m[str(a[1])]
			delete(m, str(a[1]))
			return Result{Type: "bool", Value: ok}
		},
		"std.collections.clear": func(a []Result) Result {
			m := mapOf(a[0])
			for k := range m {
				delete(m, k)
			}
			return Result{Type: "void"}
		},
		"std.collections.keys": func(a []Result) Result {
			return Result{Type: "array<string>", Value: sortedKeys(mapOf(a[0]))}
		},
		"std.collections.values": func(a []Result) Result {
			m := mapOf(a[0])
			keys := sortedKeys(m)
			out := make([]int, len(keys))
			for i, k := range keys {
				out[i], _ = m[k].(int)
			}
			return Result{Type: "array<int>", Value: out}
		},
		"std.collections.copy": func(a []Result) Result {
			out := map[interface{}]interface{}{}
			for k, v := range mapOf(a[0]) {
				out[k] = v
			}
			return Result{Type: a[0].Type, Value: out}
		},
		"std.collections.merge": func(a []Result) Result {
			out := map[interface{}]interface{}{}
			for k, v := range mapOf(a[0]) {
				out[k] = v
			}
			for k, v := range mapOf(a[1]) {
				out[k] = v
			}
			return Result{Type: a[0].Type, Value: out}
		},

		// std.time
		"std.time.unix_timestamp": func([]Result) Result { return Result{Type: "int", Value: WrapInt("int", int(time.Now().Unix()))} },
		"std.time.unix_nano":      func([]Result) Result { return Result{Type: "int", Value: WrapInt("int", int(time.Now().UnixNano()))} },
		"std.time.sleep_seconds": func(a []Result) Result {
			time.Sleep(time.Duration(num(a[0])) * time.Second)
			return Result{Type: "void"}
		},
		"std.time.sleep_milliseconds": func(a []Result) Result {
			time.Sleep(time.Duration(num(a[0])) * time.Millisecond)
			return Result{Type: "void"}
		},
	}
}

func execStdIntrinsic(callee string, operands []mir.Operand, fr *frame) (Result, bool) {
	f, ok := stdIntrinsics[callee]
	if !ok {
		return Result{}, false
	}
	args := make([]Result, len(operands))
	for i, op := range operands {
		args[i] = operandValue(fr, op)
	}
	return f(args), true
}

func str(r Result) string   { s, _ := r.Value.(string); return s }
func num(r Result) int      { n, _ := toInt(r); return n }
func flt(r Result) float64  { f, _ := toFloat(r); return f }
func sliceLen(r Result) int { return reflect.ValueOf(r.Value).Len() }

func vmPanic(format string, args ...interface{}) {
	panic(PanicError{Msg: fmt.Sprintf(format, args...)})
}

func checkIndex(i, n int) {
	if i < 0 || i >= n {
		vmPanic("index out of range [%d] with length %d", i, n)
	}
}

func floatFn(f func(float64) float64) func([]Result) Result {
	return func(a []Result) Result { return Result{Type: "float", Value: f(flt(a[0]))} }
}

func strFn(f func(string) string) func([]Result) Result {
	return func(a []Result) Result { return Result{Type: "string", Value: f(str(a[0]))} }
}

// stringToInt parses a base-10 int (optional sign, no spaces); anything else
// is a runtime panic, as in the C runtime.
func stringToInt(s string) Result {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		vmPanic("std.string_to_int: invalid integer \"%s\"", s)
	}
	return Result{Type: "int", Value: int(n)}
}

func stringToFloat(s string) Result {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !isRangeErr(err) || s == "" || strings.TrimSpace(s) != s {
		vmPanic("std.string_to_float: invalid float \"%s\"", s)
	}
	return Result{Type: "float", Value: f}
}

func isRangeErr(err error) bool {
	ne, ok := err.(*strconv.NumError)
	return ok && ne.Err == strconv.ErrRange
}

// elemResult wraps a slice element with the element type of arrType.
func elemResult(arrType string, v interface{}) Result {
	t := arrType
	if i := strings.Index(t, "<"); i >= 0 && strings.HasSuffix(t, ">") {
		t = t[i+1 : len(t)-1]
	}
	return Result{Type: t, Value: v}
}

// elemValue converts an OmniLang value to a slice element of type t.
func elemValue(t reflect.Type, r Result) reflect.Value {
	if r.Value == nil {
		return reflect.Zero(t)
	}
	v := reflect.ValueOf(r.Value)
	if v.Type().AssignableTo(t) {
		return v
	}
	if v.Type().ConvertibleTo(t) {
		return v.Convert(t)
	}
	return reflect.Zero(t)
}

func sliceInsert(arr Result, index int, elem Result) Result {
	v := reflect.ValueOf(arr.Value)
	n := v.Len()
	if index < 0 || index > n {
		vmPanic("index out of range [%d] with length %d", index, n)
	}
	out := reflect.MakeSlice(v.Type(), 0, n+1)
	out = reflect.AppendSlice(out, v.Slice(0, index))
	out = reflect.Append(out, elemValue(v.Type().Elem(), elem))
	out = reflect.AppendSlice(out, v.Slice(index, n))
	return Result{Type: arr.Type, Value: out.Interface()}
}

func sliceRemove(arr Result, index int) Result {
	v := reflect.ValueOf(arr.Value)
	n := v.Len()
	checkIndex(index, n)
	out := reflect.MakeSlice(v.Type(), 0, n-1)
	out = reflect.AppendSlice(out, v.Slice(0, index))
	out = reflect.AppendSlice(out, v.Slice(index+1, n))
	return Result{Type: arr.Type, Value: out.Interface()}
}

func sliceSub(arr Result, start, end int) Result {
	v := reflect.ValueOf(arr.Value)
	n := v.Len()
	if start < 0 || end < start || end > n {
		vmPanic("slice bounds out of range [%d:%d] with length %d", start, end, n)
	}
	out := reflect.MakeSlice(v.Type(), end-start, end-start)
	reflect.Copy(out, v.Slice(start, end))
	return Result{Type: arr.Type, Value: out.Interface()}
}

func sliceConcat(a, b Result) Result {
	va, vb := reflect.ValueOf(a.Value), reflect.ValueOf(b.Value)
	out := reflect.MakeSlice(va.Type(), 0, va.Len()+vb.Len())
	out = reflect.AppendSlice(out, va)
	out = reflect.AppendSlice(out, vb)
	return Result{Type: a.Type, Value: out.Interface()}
}

func sliceReverse(arr Result) Result {
	v := reflect.ValueOf(arr.Value)
	n := v.Len()
	out := reflect.MakeSlice(v.Type(), n, n)
	for i := 0; i < n; i++ {
		out.Index(i).Set(v.Index(n - 1 - i))
	}
	return Result{Type: arr.Type, Value: out.Interface()}
}

func sliceFill(arr, elem Result) {
	v := reflect.ValueOf(arr.Value)
	e := elemValue(v.Type().Elem(), elem)
	for i := 0; i < v.Len(); i++ {
		v.Index(i).Set(e)
	}
}

func sliceCopy(src, dst Result, count int) {
	vs, vd := reflect.ValueOf(src.Value), reflect.ValueOf(dst.Value)
	if count < 0 || count > vs.Len() || count > vd.Len() {
		n := vs.Len()
		if count <= n {
			n = vd.Len()
		}
		vmPanic("index out of range [%d] with length %d", count-1, n)
	}
	reflect.Copy(vd.Slice(0, count), vs.Slice(0, count))
}

func sliceIndexOf(arr, elem Result) int {
	v := reflect.ValueOf(arr.Value)
	e := elemValue(v.Type().Elem(), elem).Interface()
	for i := 0; i < v.Len(); i++ {
		item := v.Index(i).Interface()
		if reflect.TypeOf(item).Comparable() {
			if item == e {
				return i
			}
		} else if reflect.DeepEqual(item, e) {
			return i
		}
	}
	return -1
}

func mapOf(r Result) map[interface{}]interface{} {
	m, _ := r.Value.(map[interface{}]interface{})
	if m == nil {
		return map[interface{}]interface{}{}
	}
	return m
}

func sortedKeys(m map[interface{}]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		if s, ok := k.(string); ok {
			keys = append(keys, s)
		}
	}
	sort.Strings(keys)
	return keys
}

func encodeURL(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func decodeURL(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) && unhex(s[i+1]) >= 0 && unhex(s[i+2]) >= 0 {
			b.WriteByte(byte(unhex(s[i+1])<<4 | unhex(s[i+2])))
			i += 2
		} else if c == '+' {
			b.WriteByte(' ')
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func escapeHTML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(s)
}

func unescapeHTML(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`, "&#39;", "'").Replace(s)
}

func escapeJSON(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// arrayConcat implements `a + b` on arrays: a fresh array with the elements
// of a followed by those of b. An empty untyped literal ([]) adopts the
// other operand's element type.
func arrayConcat(a, b Result) (Result, bool) {
	va, vb := reflect.ValueOf(a.Value), reflect.ValueOf(b.Value)
	if va.Kind() != reflect.Slice || vb.Kind() != reflect.Slice {
		return Result{}, false
	}
	if va.Type() != vb.Type() {
		switch {
		case va.Len() == 0:
			va = reflect.MakeSlice(vb.Type(), 0, 0)
			a.Type = b.Type
		case vb.Len() == 0:
			vb = reflect.MakeSlice(va.Type(), 0, 0)
		default:
			return Result{}, false
		}
	}
	if strings.Contains(a.Type, "<infer>") {
		a.Type = b.Type
	}
	return sliceConcat(Result{Type: a.Type, Value: va.Interface()}, Result{Type: b.Type, Value: vb.Interface()}), true
}
