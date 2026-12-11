package lsp

import (
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/omni-lang/omni/internal/lexer"
)

// Positions: the frontend reports 1-based lines and 1-based columns that
// count runes, with tabs advancing to the next multiple-of-8 tab stop (see
// lexer.advance). LSP positions are 0-based lines and UTF-16 code unit
// offsets. The conversions below walk the line text, so they are exact for
// any Unicode text and tabs.

const tabWidth = 8

// splitLines splits text into lines without their terminators.
func splitLines(text string) []string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func nextColumn(col int, r rune) int {
	if r == '\t' {
		return ((col-1)/tabWidth+1)*tabWidth + 1
	}
	return col + 1
}

// utf16Len is the number of UTF-16 code units encoding r (2 for code points
// outside the Basic Multilingual Plane).
func utf16Len(r rune) int {
	if r >= 0x10000 && r <= utf8.MaxRune {
		return 2
	}
	return 1
}

// toLSP converts a frontend position to an LSP position.
func toLSP(lines []string, p lexer.Position) Position {
	line := p.Line - 1
	if line < 0 {
		return Position{}
	}
	if line >= len(lines) {
		if len(lines) == 0 {
			return Position{}
		}
		last := len(lines) - 1
		return Position{Line: last, Character: lineUTF16Len(lines[last])}
	}
	col, u16 := 1, 0
	for _, r := range lines[line] {
		if col >= p.Column {
			break
		}
		col = nextColumn(col, r)
		u16 += utf16Len(r)
	}
	return Position{Line: line, Character: u16}
}

func lineUTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16Len(r)
	}
	return n
}

// fromLSP converts an LSP position to a frontend position.
func fromLSP(lines []string, p Position) lexer.Position {
	if p.Line < 0 || p.Line >= len(lines) {
		return lexer.Position{Line: p.Line + 1, Column: 1}
	}
	col, u16 := 1, 0
	for _, r := range lines[p.Line] {
		if u16 >= p.Character {
			break
		}
		col = nextColumn(col, r)
		u16 += utf16Len(r)
	}
	return lexer.Position{Line: p.Line + 1, Column: col}
}

// spanRange converts a frontend span (end exclusive) to an LSP range. An
// empty or inverted span becomes a one-character range so it stays visible.
func spanRange(lines []string, s lexer.Span) Range {
	start := toLSP(lines, s.Start)
	end := toLSP(lines, s.End)
	if s.End.Line < s.Start.Line || (s.End.Line == s.Start.Line && s.End.Column <= s.Start.Column) {
		end = start
		if start.Line < len(lines) && start.Character < lineUTF16Len(lines[start.Line]) {
			end.Character++
		}
	}
	return Range{Start: start, End: end}
}

// before reports whether a is strictly before b.
func before(a, b lexer.Position) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Column < b.Column)
}

// contains reports whether p lies within s (start inclusive, end exclusive).
func contains(s lexer.Span, p lexer.Position) bool {
	return !before(p, s.Start) && before(p, s.End)
}

// containsIncl is contains with an inclusive end, so a cursor placed right
// after an identifier still selects it.
func containsIncl(s lexer.Span, p lexer.Position) bool {
	return !before(p, s.Start) && !before(s.End, p)
}

// nameSpan locates name inside the declaration starting at decl.Start: the
// first occurrence of name as a whole identifier on or after that position.
// Declarations only record the span of the whole declaration.
func nameSpan(lines []string, decl lexer.Span, name string) lexer.Span {
	if name == "" {
		return lexer.Span{Start: decl.Start, End: decl.Start}
	}
	for ln := decl.Start.Line; ln <= decl.End.Line && ln-1 < len(lines) && ln >= 1; ln++ {
		text := lines[ln-1]
		col := 1
		runes := []rune(text)
		cols := make([]int, len(runes)+1)
		for i, r := range runes {
			cols[i] = col
			col = nextColumn(col, r)
		}
		cols[len(runes)] = col
		nameRunes := []rune(name)
		for i := 0; i+len(nameRunes) <= len(runes); i++ {
			if ln == decl.Start.Line && cols[i] < decl.Start.Column {
				continue
			}
			if string(runes[i:i+len(nameRunes)]) != name {
				continue
			}
			if i > 0 && isIdentRune(runes[i-1]) {
				continue
			}
			if j := i + len(nameRunes); j < len(runes) && isIdentRune(runes[j]) {
				continue
			}
			return lexer.Span{
				Start: lexer.Position{Line: ln, Column: cols[i]},
				End:   lexer.Position{Line: ln, Column: cols[i+len(nameRunes)]},
			}
		}
	}
	return lexer.Span{Start: decl.Start, End: decl.Start}
}

func isIdentRune(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > utf8.RuneSelf
}

// uriToPath converts a file:// URI to a file system path. Other URIs (e.g.
// untitled documents) map to a pseudo path in the current directory.
func uriToPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		name := uri
		if i := strings.LastIndexAny(name, "/:"); i >= 0 {
			name = name[i+1:]
		}
		if name == "" {
			name = "untitled"
		}
		if !strings.HasSuffix(name, ".omni") {
			name += ".omni"
		}
		return name
	}
	return filepath.FromSlash(u.Path)
}
