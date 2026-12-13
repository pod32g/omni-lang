package types

import "strings"

// The compiler passes types around as strings. These helpers take them apart;
// splitting on "," or "<" by hand breaks on nested types. MIR uses the one
// spelling Canonical returns (docs/spec/mir.md section 2): array<T>, map<K,V>
// and Name<A,B> with no space after the commas, (A, B) -> R for functions.

// splitTopLevel splits s at every sep outside <>, () and [], trimming the
// parts. It returns nil for a blank string.
func splitTopLevel(s string, sep byte) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '[':
			depth++
		case '>':
			if i > 0 && s[i-1] == '-' {
				continue // the arrow of a function type
			}
			depth--
		case ')', ']':
			depth--
		case sep:
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(parts, strings.TrimSpace(s[start:]))
}

// UnionMembers returns the members of a union type "A | B", or t alone.
func UnionMembers(t string) []string {
	return splitTopLevel(t, '|')
}

// Generic splits a generic type: "map<string,array<int>>" is ("map",
// ["string", "array<int>"]). ok is false for any other type.
func Generic(t string) (base string, args []string, ok bool) {
	t = strings.TrimSpace(t)
	i := strings.IndexByte(t, '<')
	if i <= 0 || t[0] == '(' || t[0] == '*' || !strings.HasSuffix(t, ">") {
		return t, nil, false
	}
	args = splitTopLevel(t[i+1:len(t)-1], ',')
	return t[:i], args, len(args) > 0
}

// ArrayElem returns the element type of an array type.
func ArrayElem(t string) (string, bool) {
	if base, args, ok := Generic(t); ok && (base == "array" || base == "[]") && len(args) == 1 {
		return args[0], true
	}
	return "", false
}

// MapOf returns the key and value types of a map type.
func MapOf(t string) (key, value string, ok bool) {
	if base, args, ok := Generic(t); ok && base == "map" && len(args) == 2 {
		return args[0], args[1], true
	}
	return "", "", false
}

// Func returns the parameter types and the result type of a function
// type "(A, B) -> R". R may itself be a function type.
func Func(t string) (params []string, result string, ok bool) {
	t = strings.TrimSpace(t)
	if !strings.HasPrefix(t, "(") {
		return nil, "", false
	}
	depth := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				rest := strings.TrimSpace(t[i+1:])
				if !strings.HasPrefix(rest, "->") {
					return nil, "", false
				}
				return splitTopLevel(t[1:i], ','), strings.TrimSpace(rest[2:]), true
			}
		}
	}
	return nil, "", false
}

// Parts returns the types t is directly made of: the arguments of a generic
// type, the parameters and result of a function, the members of a union, the
// type behind a pointer or an optional. A plain name has none.
func Parts(t string) []string {
	t = strings.TrimSpace(t)
	if params, result, ok := Func(t); ok {
		return append(params, result)
	}
	if members := splitTopLevel(t, '|'); len(members) > 1 {
		return members
	}
	if strings.HasPrefix(t, "*") {
		return []string{t[1:]}
	}
	if strings.HasSuffix(t, "?") {
		return []string{t[:len(t)-1]}
	}
	_, args, _ := Generic(t)
	return args
}

// IsFunc reports whether t is a function type.
func IsFunc(t string) bool {
	_, _, ok := Func(t)
	return ok
}

// FormatFunc is the inverse of Func.
func FormatFunc(params []string, result string) string {
	return "(" + strings.Join(params, ", ") + ") -> " + result
}

// Rewrite returns t in canonical spelling with rewrite applied to every
// name in it (int, a struct, a type parameter) and, innermost first, to every
// generic type (array<int>).
func Rewrite(t string, rewrite func(string) string) string {
	t = strings.TrimSpace(t)
	each := func(ts []string) []string {
		out := make([]string, len(ts))
		for i, e := range ts {
			out[i] = Rewrite(e, rewrite)
		}
		return out
	}
	if params, result, ok := Func(t); ok {
		return FormatFunc(each(params), Rewrite(result, rewrite))
	}
	if members := splitTopLevel(t, '|'); len(members) > 1 {
		return strings.Join(each(members), " | ")
	}
	if strings.HasPrefix(t, "*") {
		return "*" + Rewrite(t[1:], rewrite)
	}
	if strings.HasSuffix(t, "?") {
		return Rewrite(t[:len(t)-1], rewrite) + "?"
	}
	if base, args, ok := Generic(t); ok {
		if base == "[]" {
			base = "array"
		}
		return rewrite(base + "<" + strings.Join(each(args), ",") + ">")
	}
	return rewrite(t)
}

// Canonical returns t in canonical spelling.
func Canonical(t string) string {
	return Rewrite(t, func(name string) string { return name })
}

// Substitute replaces type parameters in t: params[i] by args[i].
func Substitute(t string, params, args []string) string {
	return Rewrite(t, func(name string) string {
		for i, p := range params {
			if p == name && i < len(args) {
				return args[i]
			}
		}
		return name
	})
}
