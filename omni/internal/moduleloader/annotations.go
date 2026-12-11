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
// Calling such a function is a compile-time error (see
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

var funcDeclLine = regexp.MustCompile(`^\s*(?:async\s+)?func\s+([A-Za-z_][A-Za-z0-9_]*)`)

// ParseUnimplemented returns the functions of a module source tagged with
// UnimplementedTag in the comment block directly above their declaration,
// mapped to the tag's reason (possibly empty).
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
		if m := funcDeclLine.FindStringSubmatch(line); m != nil && tagged {
			out[m[1]] = tag
		}
		if trimmed != "" {
			tagged = false
		}
	}
	return out
}

// Unimplemented returns the std functions tagged UnimplementedTag in the
// modules loaded so far, by qualified name (e.g. "std.string.format").
func (ml *ModuleLoader) Unimplemented() map[string]Unimplemented {
	out := map[string]Unimplemented{}
	for module, fns := range ml.unimplemented {
		for name, tag := range fns {
			out[module+"."+name] = tag
		}
	}
	return out
}
