// Package format implements the OmniLang source formatter (omnifmt).
//
// The formatter works on the token stream, comments included, so it never
// loses comments and cannot change the program: it only changes the
// whitespace between tokens. It keeps the line breaks the author wrote and
// normalizes
//
//   - indentation: 4 spaces per open brace, bracket or parenthesis level
//     (several opened on one line count as one level), plus one level for a
//     line continuing an expression that ended in a binary operator;
//   - spacing: none inside () and [], before , ; : . ++ -- or after a unary
//     operator or a type annotation colon (x:int, f():int), one space after
//     , ; and a map/struct literal colon ({"a": 1}, P{x: 1}) and around
//     unambiguous binary operators; tokens whose role depends on context (< > >> * | -> ? and
//     braces) keep the author's choice of space or no space;
//   - blank lines: at most one in a row, none at the start or end of the file;
//   - trailing whitespace (also inside comments) and a final newline.
//
// Multi-line string literals are copied byte for byte.
package format

import (
	"strings"

	"github.com/omni-lang/omni/internal/lexer"
)

// Source formats an OmniLang source file. If the file does not lex, it is
// returned unchanged together with the lexer's error.
func Source(src string) (string, error) {
	lx := lexer.NewWithComments("fmt.omni", src)
	input := lx.Input()
	var toks []lexer.Token
	for {
		tok, err := lx.NextToken()
		if err != nil {
			return src, err
		}
		if tok.Kind == lexer.TokenEOF {
			break
		}
		toks = append(toks, tok)
	}
	bom := ""
	if strings.HasPrefix(input, "\uFEFF") {
		bom = "\uFEFF"
	}
	if len(toks) == 0 {
		return bom, nil
	}

	f := &formatter{input: input, toks: toks}
	f.markValueColons()
	f.run()
	return bom + f.out.String(), nil
}

type formatter struct {
	input string
	toks  []lexer.Token
	out   strings.Builder

	// stack holds the open brackets; inc is 1 for the first bracket of a
	// line that is still open at the end of that line (it indents the
	// following lines).
	stack []opener

	// valueColon marks the colons of map and struct literal entries
	// ({"a": 1}, P{x: 1}), which get a space after them; type annotation
	// colons (x:int, f():int) do not.
	valueColon map[int]bool
}

type opener struct {
	kind lexer.Kind
	inc  int
}

func (f *formatter) text(t lexer.Token) string {
	s := f.input[t.Offset:t.EndOffset]
	switch t.Kind {
	case lexer.TokenLineComment:
		return strings.TrimRight(s, " \t\f\v")
	case lexer.TokenBlockComment:
		lines := strings.Split(s, "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " \t\f\v")
		}
		return strings.Join(lines, "\n")
	}
	return s
}

func (f *formatter) run() {
	toks := f.toks
	continuation := false
	for i := 0; i < len(toks); {
		// Collect the tokens of one output line: up to the first token that
		// starts on a later line than the previous token ends.
		j := i + 1
		for j < len(toks) && toks[j].Span.Start.Line <= toks[j-1].Span.End.Line {
			j++
		}
		line := toks[i:j]

		// Indentation: the open brackets, minus those closed at the start
		// of this line.
		leadingClosers := 0
		for _, t := range line {
			if !isCloser(t.Kind) {
				break
			}
			leadingClosers++
		}
		depth := 0
		keep := len(f.stack) - leadingClosers
		if keep < 0 {
			keep = 0
		}
		for _, o := range f.stack[:keep] {
			depth += o.inc
		}
		if continuation && leadingClosers == 0 {
			depth++
		}

		if i > 0 {
			f.out.WriteByte('\n')
			if line[0].Span.Start.Line-toks[i-1].Span.End.Line > 1 {
				f.out.WriteByte('\n') // at most one blank line
			}
		}
		f.out.WriteString(strings.Repeat("    ", depth))
		f.out.WriteString(f.formatLine(i, j))

		// Track brackets.
		base := len(f.stack)
		for _, t := range line {
			switch {
			case isOpener(t.Kind):
				f.stack = append(f.stack, opener{kind: t.Kind})
			case isCloser(t.Kind):
				if len(f.stack) > 0 {
					f.stack = f.stack[:len(f.stack)-1]
				}
				if len(f.stack) < base {
					base = len(f.stack)
				}
			}
		}
		if base < len(f.stack) {
			f.stack[base].inc = 1
		}

		last := line[len(line)-1]
		if last.Kind == lexer.TokenLineComment || last.Kind == lexer.TokenBlockComment {
			// A trailing comment does not end or continue the expression.
			for k := len(line) - 1; k >= 0; k-- {
				if line[k].Kind != lexer.TokenLineComment && line[k].Kind != lexer.TokenBlockComment {
					last = line[k]
					break
				}
			}
		}
		continuation = continues(last.Kind) && base >= len(f.stack)
		i = j
	}
	f.out.WriteByte('\n')
}

// formatLine renders the tokens toks[i:j] of one line with normalized
// spacing. If the result would not lex back to the same tokens (e.g. joining
// `-` and `-1` gives `--`), the author's spacing is kept for the whole line,
// with each run of whitespace reduced to one space.
func (f *formatter) formatLine(i, j int) string {
	var b strings.Builder
	for k := i; k < j; k++ {
		if k > i && f.wantSpace(k) {
			b.WriteByte(' ')
		}
		b.WriteString(f.text(f.toks[k]))
	}
	if f.lexesAs(b.String(), i, j) {
		return b.String()
	}
	b.Reset()
	for k := i; k < j; k++ {
		if k > i && f.toks[k].Offset > f.toks[k-1].EndOffset {
			b.WriteByte(' ')
		}
		b.WriteString(f.text(f.toks[k]))
	}
	return b.String()
}

// lexesAs reports whether text lexes to the tokens toks[i:j] (same kinds and
// lexemes; comments compared without trailing whitespace).
func (f *formatter) lexesAs(text string, i, j int) bool {
	got, err := lexer.LexAllWithComments("", text)
	if err != nil || len(got) != j-i+1 {
		return false
	}
	for k := i; k < j; k++ {
		g, w := got[k-i], f.toks[k]
		if g.Kind != w.Kind || text[g.Offset:g.EndOffset] != f.text(w) {
			return false
		}
	}
	return true
}

// wantSpace decides whether a space separates toks[k-1] and toks[k].
func (f *formatter) wantSpace(k int) bool {
	a, b := f.toks[k-1], f.toks[k]
	orig := b.Offset > a.EndOffset
	ak, bk := a.Kind, b.Kind
	switch {
	case bk == lexer.TokenLineComment:
		return true
	case ak == lexer.TokenBlockComment || bk == lexer.TokenBlockComment:
		return orig
	case bk == lexer.TokenComma || bk == lexer.TokenSemicolon:
		return false
	case ak == lexer.TokenComma || ak == lexer.TokenSemicolon:
		return bk != lexer.TokenRParen && bk != lexer.TokenRBracket && (bk != lexer.TokenRBrace || orig)
	case ak == lexer.TokenLParen || ak == lexer.TokenLBracket:
		return false
	case bk == lexer.TokenRParen || bk == lexer.TokenRBracket:
		return false
	case ak == lexer.TokenDot || bk == lexer.TokenDot:
		return false
	case bk == lexer.TokenColon:
		return false
	case ak == lexer.TokenColon:
		return f.valueColon[k-1]
	case (bk == lexer.TokenPlusPlus || bk == lexer.TokenMinusMinus) && endsOperand(ak):
		return false
	case ak == lexer.TokenMinus && f.prevKind(k-2) == lexer.TokenRParen:
		return orig // (long) -5 (cast) or (a) - 5: keep the author's choice
	case isUnaryOp(ak) || (ak == lexer.TokenMinus && !endsOperand(f.prevKind(k-2))):
		return false
	case bk == lexer.TokenMinus && ak == lexer.TokenRParen:
		return orig
	case isBinaryOp(ak) || isBinaryOp(bk):
		return true
	case ak == lexer.TokenMinus || bk == lexer.TokenMinus:
		return true // binary minus (unary handled above)
	case isAmbiguous(ak) || isAmbiguous(bk):
		return orig
	case bk == lexer.TokenLParen:
		if ak == lexer.TokenIdentifier || ak == lexer.TokenRParen || ak == lexer.TokenRBracket {
			return false // call
		}
		if isKeyword(ak) {
			return true
		}
		return orig
	case bk == lexer.TokenLBracket:
		if endsOperand(ak) {
			return false // index
		}
		return orig
	case isKeyword(ak):
		return true
	case ak == lexer.TokenRBrace && isKeyword(bk), ak == lexer.TokenRParen && bk == lexer.TokenLBrace:
		return true // } else, ) {
	case ak == lexer.TokenLBrace || bk == lexer.TokenLBrace || bk == lexer.TokenRBrace || ak == lexer.TokenRBrace:
		return orig
	case isWord(ak) && isWord(bk):
		return true
	}
	return orig
}

// markValueColons finds the colons that separate a key or field name from
// its value in a map or struct literal: those directly inside a '{' that
// does not open a struct declaration, and not part of a `let x:T` / `var
// x:T` / `for i:T` annotation in a block.
func (f *formatter) markValueColons() {
	f.valueColon = make(map[int]bool)
	type open struct {
		kind       lexer.Kind
		structDecl bool
	}
	var stack []open
	for k, t := range f.toks {
		switch {
		case isOpener(t.Kind):
			stack = append(stack, open{kind: t.Kind, structDecl: t.Kind == lexer.TokenLBrace && f.opensDeclaration(k)})
		case isCloser(t.Kind):
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case t.Kind == lexer.TokenColon:
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			if top.kind != lexer.TokenLBrace || top.structDecl {
				continue
			}
			if p := f.prevIndex(k - 1); p >= 0 && f.toks[p].Kind == lexer.TokenRParen {
				continue // return type of a function type or declaration
			}
			if p := f.prevIndex(f.prevIndex(k-1) - 1); p >= 0 {
				switch f.toks[p].Kind {
				case lexer.TokenLet, lexer.TokenVar, lexer.TokenFor:
					continue
				}
			}
			f.valueColon[k] = true
		}
	}
}

// opensDeclaration reports whether the '{' at index k opens the body of a
// struct or enum declaration: `struct Name {` or `struct Name<T, U> {`.
func (f *formatter) opensDeclaration(k int) bool {
	p := f.prevIndex(k - 1)
	if p >= 0 && f.toks[p].Kind == lexer.TokenGreater {
		// Skip back over the type parameter list.
		for p >= 0 && f.toks[p].Kind != lexer.TokenLess {
			p = f.prevIndex(p - 1)
		}
		p = f.prevIndex(p - 1)
	}
	if p < 0 || f.toks[p].Kind != lexer.TokenIdentifier {
		return false
	}
	p = f.prevIndex(p - 1)
	return p >= 0 && (f.toks[p].Kind == lexer.TokenStruct || f.toks[p].Kind == lexer.TokenEnum)
}

// prevIndex returns the index of the last non-comment token at or before k,
// or -1.
func (f *formatter) prevIndex(k int) int {
	for ; k >= 0; k-- {
		if pk := f.toks[k].Kind; pk != lexer.TokenLineComment && pk != lexer.TokenBlockComment {
			return k
		}
	}
	return -1
}

// prevKind returns the kind of the last non-comment token at or before
// index k, or TokenEOF at the start of the file.
func (f *formatter) prevKind(k int) lexer.Kind {
	for ; k >= 0; k-- {
		if pk := f.toks[k].Kind; pk != lexer.TokenLineComment && pk != lexer.TokenBlockComment {
			return pk
		}
	}
	return lexer.TokenEOF
}

func isOpener(k lexer.Kind) bool {
	return k == lexer.TokenLParen || k == lexer.TokenLBracket || k == lexer.TokenLBrace
}

func isCloser(k lexer.Kind) bool {
	return k == lexer.TokenRParen || k == lexer.TokenRBracket || k == lexer.TokenRBrace
}

func endsOperand(k lexer.Kind) bool {
	switch k {
	case lexer.TokenIdentifier, lexer.TokenIntLiteral, lexer.TokenFloatLiteral, lexer.TokenStringLiteral,
		lexer.TokenStringInterpolation, lexer.TokenCharLiteral, lexer.TokenNullLiteral, lexer.TokenHexLiteral,
		lexer.TokenBinaryLiteral, lexer.TokenTrue, lexer.TokenFalse, lexer.TokenRParen, lexer.TokenRBracket,
		lexer.TokenRBrace, lexer.TokenPlusPlus, lexer.TokenMinusMinus:
		return true
	}
	return false
}

func isUnaryOp(k lexer.Kind) bool {
	return k == lexer.TokenBang || k == lexer.TokenTilde
}

// isBinaryOp lists operators that are always binary.
func isBinaryOp(k lexer.Kind) bool {
	switch k {
	case lexer.TokenAssign, lexer.TokenPlus, lexer.TokenSlash, lexer.TokenPercent, lexer.TokenBangEqual,
		lexer.TokenEqualEqual, lexer.TokenLessEqual, lexer.TokenGreaterEqual, lexer.TokenAndAnd,
		lexer.TokenOrOr, lexer.TokenAmpersand, lexer.TokenCaret, lexer.TokenLShift, lexer.TokenFatArrow:
		return true
	}
	return false
}

// isAmbiguous lists tokens whose spacing depends on their role (generic
// brackets or comparison, pointer or multiplication, lambda bars or bitwise
// or, member or function arrow, optional marker), so the author's choice of
// space or no space is kept.
func isAmbiguous(k lexer.Kind) bool {
	switch k {
	case lexer.TokenLess, lexer.TokenGreater, lexer.TokenRShift, lexer.TokenStar, lexer.TokenPipe,
		lexer.TokenArrow, lexer.TokenQuestion:
		return true
	}
	return false
}

// continues reports whether a line ending in a token of kind k continues on
// the next line (the expression is incomplete).
func continues(k lexer.Kind) bool {
	return isBinaryOp(k) || k == lexer.TokenMinus || k == lexer.TokenPipe
}

func isKeyword(k lexer.Kind) bool {
	return k >= lexer.TokenLet && k <= lexer.TokenAwait && k != lexer.TokenTrue && k != lexer.TokenFalse ||
		k == lexer.TokenExtern
}

func isWord(k lexer.Kind) bool {
	return isKeyword(k) || endsOperand(k) && !isCloser(k) && k != lexer.TokenPlusPlus && k != lexer.TokenMinusMinus
}
