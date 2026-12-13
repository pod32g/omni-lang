package moduleloader

import (
	"regexp"
	"strings"
)

// UnimplementedTag marks a std declaration whose body is a placeholder:
//
//	// @unimplemented: <optional reason>
//	func format(template:string, args:array<string>):string { ... }
//
// `@unimplemented(vm)` or `@unimplemented(c)` limits the tag to one backend.
// Calling such a function, or using such a struct, is a compile-time error (see
// internal/compiler/stdlib.go) instead of silently running the placeholder.
const UnimplementedTag = "@unimplemented"

// Unimplemented describes an @unimplemented tag.
type Unimplemented struct {
	Backend string // "" (all backends), "vm" or "c"
	Reason  string
}

// Applies reports whether the tag covers the backend ("vm" or "c").
func (u Unimplemented) Applies(backend string) bool {
	return u.Backend == "" || u.Backend == backend
}

var declLine = regexp.MustCompile(`^\s*(?:(?:async\s+)?func|(struct))\s+([A-Za-z_][A-Za-z0-9_]*)`)

// ParseUnimplemented returns the functions and structs of a module source tagged with
// UnimplementedTag in the comment block directly above their declaration,
// mapped to the tag's reason (possibly empty). The name of a struct follows
// "type ".
func ParseUnimplemented(src string) map[string]Unimplemented {
	out := map[string]Unimplemented{}
	var tag Unimplemented
	tagged := false
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			if i := strings.Index(trimmed, UnimplementedTag); i >= 0 {
				rest := trimmed[i+len(UnimplementedTag):]
				tag = Unimplemented{}
				if strings.HasPrefix(rest, "(") {
					if j := strings.Index(rest, ")"); j > 0 {
						tag.Backend = strings.TrimSpace(rest[1:j])
						rest = rest[j+1:]
					}
				}
				tag.Reason = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), ":"))
				tagged = true
			}
			continue
		}
		if m := declLine.FindStringSubmatch(line); m != nil && tagged {
			name := m[2]
			if m[1] != "" {
				name = "type " + name // std.collections has both a type set and a function set
			}
			out[name] = tag
		}
		if trimmed != "" {
			tagged = false
		}
	}
	return out
}

// Unimplemented returns the std declarations tagged UnimplementedTag in the
// modules loaded so far, by qualified name (e.g. "std.string.format").
func (ml *ModuleLoader) Unimplemented() map[string]Unimplemented {
	out := map[string]Unimplemented{}
	for module, fns := range ml.unimplemented {
		for name, tag := range fns {
			if typ, ok := strings.CutPrefix(name, "type "); ok {
				out["type "+module+"."+typ] = tag
			} else {
				out[module+"."+name] = tag
			}
		}
	}
	return out
}
