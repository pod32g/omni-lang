package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/compiler"
	"github.com/omni-lang/omni/internal/format"
	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/parser"
)

// document is an open text document.
type document struct {
	uri   string
	path  string
	text  string
	lines []string
	// mod is the most recent successful parse, kept while the text does not
	// parse so navigation keeps working during edits.
	mod *ast.Module
}

// Server is an OmniLang language server. It processes messages sequentially.
type Server struct {
	conn        *conn
	docs        map[string]*document
	initialized bool
	shutdown    bool
	// Log receives internal errors (recovered panics); nil discards them.
	Log io.Writer
	// analyze runs the frontend; replaceable in tests.
	analyze func(path, src string) error
}

// NewServer creates a server speaking LSP over r/w.
func NewServer(r io.Reader, w io.Writer) *Server {
	return &Server{conn: newConn(r, w), docs: map[string]*document{}, analyze: compiler.Analyze}
}

// Run serves until the client sends exit or the input ends. It returns the
// process exit status: 0 after shutdown+exit, 1 otherwise.
func (s *Server) Run() int {
	for {
		body, err := s.conn.read()
		if err != nil {
			var skipped errSkipped
			if errors.As(err, &skipped) {
				s.logf("%v", err)
				_ = s.conn.reply(nil, nil, &responseError{Code: codeInvalidRequest, Message: err.Error()})
				continue
			}
			if err != io.EOF {
				s.logf("read: %v", err)
			}
			return 1
		}
		if exit := s.handle(body); exit {
			if s.shutdown {
				return 0
			}
			return 1
		}
	}
}

func (s *Server) logf(format string, args ...interface{}) {
	if s.Log != nil {
		fmt.Fprintf(s.Log, "omnils: "+format+"\n", args...)
	}
}

// handle processes one message and reports whether the server must exit.
// A panic while handling a message is recovered and, for requests, turned
// into an error response: the server never dies on bad input.
func (s *Server) handle(body []byte) (exit bool) {
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		_ = s.conn.reply(nil, nil, &responseError{Code: codeParseError, Message: "invalid JSON: " + err.Error()})
		return false
	}
	var id json.RawMessage
	if req.ID != nil {
		id = *req.ID
	}
	defer func() {
		if r := recover(); r != nil {
			s.logf("panic handling %s: %v\n%s", req.Method, r, debug.Stack())
			if req.ID != nil {
				_ = s.conn.reply(id, nil, &responseError{Code: codeInternalError, Message: fmt.Sprintf("internal error: %v", r)})
			}
		}
	}()
	if req.Method == "exit" {
		return true
	}
	result, rerr := s.dispatch(req)
	if req.ID != nil {
		_ = s.conn.reply(id, result, rerr)
	}
	return false
}

func (s *Server) dispatch(req request) (interface{}, *responseError) {
	if !s.initialized && req.Method != "initialize" {
		if req.ID == nil {
			return nil, nil // notifications before initialize are dropped
		}
		return nil, &responseError{Code: codeNotInitialized, Message: "server not initialized"}
	}
	decode := func(v interface{}) *responseError {
		if err := json.Unmarshal(req.Params, v); err != nil {
			return &responseError{Code: codeInvalidParams, Message: err.Error()}
		}
		return nil
	}
	switch req.Method {
	case "initialize":
		s.initialized = true
		return map[string]interface{}{
			"capabilities": map[string]interface{}{
				"textDocumentSync": map[string]interface{}{
					"openClose": true,
					"change":    1, // full
					"save":      map[string]interface{}{"includeText": true},
				},
				"documentSymbolProvider":     true,
				"definitionProvider":         true,
				"hoverProvider":              true,
				"documentFormattingProvider": true,
			},
			"serverInfo": map[string]interface{}{"name": "omnils"},
		}, nil
	case "initialized", "$/cancelRequest", "$/setTrace", "workspace/didChangeConfiguration":
		return nil, nil
	case "shutdown":
		s.shutdown = true
		return nil, nil
	case "textDocument/didOpen":
		var p DidOpenParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		s.update(p.TextDocument.URI, p.TextDocument.Text)
		return nil, nil
	case "textDocument/didChange":
		var p DidChangeParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		if n := len(p.ContentChanges); n > 0 {
			// Full synchronisation: the last change holds the whole text.
			s.update(p.TextDocument.URI, p.ContentChanges[n-1].Text)
		}
		return nil, nil
	case "textDocument/didSave":
		var p DidSaveParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		if p.Text != nil {
			s.update(p.TextDocument.URI, *p.Text)
		} else if d := s.docs[p.TextDocument.URI]; d != nil {
			s.update(d.uri, d.text)
		}
		return nil, nil
	case "textDocument/didClose":
		var p DidCloseParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		delete(s.docs, p.TextDocument.URI)
		_ = s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: p.TextDocument.URI, Diagnostics: []Diagnostic{}})
		return nil, nil
	case "textDocument/documentSymbol":
		var p DocumentSymbolParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		d := s.docs[p.TextDocument.URI]
		if d == nil || d.mod == nil {
			return []DocumentSymbol{}, nil
		}
		return documentSymbols(d.mod, d.lines), nil
	case "textDocument/definition":
		var p TextDocumentPositionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		d := s.docs[p.TextDocument.URI]
		if d == nil || d.mod == nil {
			return nil, nil
		}
		ref, ok := resolve(d.mod, d.lines, fromLSP(d.lines, p.Position))
		if !ok {
			return nil, nil
		}
		return Location{URI: d.uri, Range: spanRange(d.lines, ref.nameSpan)}, nil
	case "textDocument/formatting":
		var p DocumentFormattingParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		d := s.docs[p.TextDocument.URI]
		if d == nil {
			return nil, nil
		}
		return formattingEdits(d.text), nil
	case "textDocument/hover":
		var p TextDocumentPositionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		d := s.docs[p.TextDocument.URI]
		if d == nil || d.mod == nil {
			return nil, nil
		}
		ref, ok := resolve(d.mod, d.lines, fromLSP(d.lines, p.Position))
		if !ok || ref.hover == "" {
			return nil, nil
		}
		return Hover{Contents: MarkupContent{Kind: "markdown", Value: hoverMarkdown(ref)}}, nil
	}
	if req.ID == nil || strings.HasPrefix(req.Method, "$/") {
		return nil, nil // unknown notifications are ignored
	}
	return nil, &responseError{Code: codeMethodNotFound, Message: "method not supported: " + req.Method}
}

// update stores the new text of a document, re-parses it for navigation and
// publishes fresh diagnostics.
func (s *Server) update(uri, text string) {
	d := s.docs[uri]
	if d == nil {
		d = &document{uri: uri, path: uriToPath(uri)}
		s.docs[uri] = d
	}
	d.text = text
	d.lines = splitLines(text)
	if mod, err := safeParse(d.path, text); err == nil && mod != nil {
		d.mod = mod
	}
	_ = s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: uri, Diagnostics: s.diagnose(d)})
}

func safeParse(path, text string) (mod *ast.Module, err error) {
	defer func() {
		if r := recover(); r != nil {
			mod, err = nil, fmt.Errorf("internal parser error: %v", r)
		}
	}()
	return parser.Parse(path, text)
}

// diagnose runs the compiler frontend on the document.
func (s *Server) diagnose(d *document) []Diagnostic {
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("internal compiler error: %v", r)
			}
		}()
		err = s.analyze(d.path, d.text)
	}()
	out := []Diagnostic{}
	for _, e := range leafErrors(err) {
		out = append(out, toDiagnostic(d, e))
	}
	return out
}

// leafErrors flattens errors.Join trees.
func leafErrors(err error) []error {
	if err == nil {
		return nil
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range multi.Unwrap() {
			out = append(out, leafErrors(e)...)
		}
		return out
	}
	return []error{err}
}

// posPrefix matches "path:line:col: message" as produced for errors that are
// not lexer.Diagnostic values (import resolution, core imports, ...).
var posPrefix = regexp.MustCompile(`^(.*?):(\d+):(\d+):\s*(.*)`)

func toDiagnostic(d *document, err error) Diagnostic {
	var ld lexer.Diagnostic
	if errors.As(err, &ld) {
		sev := SeverityError
		switch ld.Severity {
		case lexer.Warning:
			sev = SeverityWarning
		case lexer.Info:
			sev = SeverityInformation
		}
		msg := ld.Message
		if strings.TrimSpace(ld.Hint) != "" {
			msg += "\nhint: " + ld.Hint
		}
		r := spanRange(d.lines, ld.Span)
		if ld.Span.Start.Line == 0 {
			r = Range{}
		}
		return Diagnostic{Range: r, Severity: sev, Source: "omni", Message: msg}
	}
	msg := strings.TrimSpace(err.Error())
	first, rest, _ := strings.Cut(msg, "\n")
	// The message may carry several "path: " prefixes
	// ("f.omni: f.omni:3:1: ..."); the lazy group absorbs them.
	if m := posPrefix.FindStringSubmatch(first); m != nil && strings.HasSuffix(m[1], d.path) {
		line, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		text := m[4]
		if rest != "" {
			text += "\n" + rest
		}
		p := lexer.Position{Line: line, Column: col}
		return Diagnostic{Range: spanRange(d.lines, lexer.Span{Start: p, End: p}), Severity: SeverityError, Source: "omni", Message: text}
	}
	// MIR builder errors carry "line:col:" without a file name.
	if m := builderPos.FindStringSubmatch(first); m != nil {
		line, _ := strconv.Atoi(m[1])
		col, _ := strconv.Atoi(m[2])
		p := lexer.Position{Line: line, Column: col}
		return Diagnostic{Range: spanRange(d.lines, lexer.Span{Start: p, End: p}), Severity: SeverityError, Source: "omni", Message: msg}
	}
	trimmed := strings.TrimPrefix(msg, d.path+": ")
	// Import resolution errors name the import; point at it.
	if d.mod != nil {
		for _, imp := range imports(d.mod) {
			if name := strings.Join(imp.Path, "."); name != "" && strings.Contains(first, "import "+name+":") {
				return Diagnostic{Range: spanRange(d.lines, imp.Span()), Severity: SeverityError, Source: "omni", Message: trimmed}
			}
		}
	}
	return Diagnostic{Range: Range{}, Severity: SeverityError, Source: "omni", Message: trimmed}
}

var builderPos = regexp.MustCompile(`^mir builder: (\d+):(\d+):`)

func imports(mod *ast.Module) []*ast.ImportDecl {
	out := append([]*ast.ImportDecl{}, mod.Imports...)
	for _, d := range mod.Decls {
		if imp, ok := d.(*ast.ImportDecl); ok {
			out = append(out, imp)
		}
	}
	return out
}

// formattingEdits returns the edits that format text: none if it is already
// formatted or does not lex, otherwise one edit replacing the whole document.
func formattingEdits(text string) []TextEdit {
	out, err := format.Source(text)
	if err != nil || out == text {
		return []TextEdit{}
	}
	lines := splitLines(text)
	end := Position{Line: len(lines) - 1, Character: lineUTF16Len(lines[len(lines)-1])}
	return []TextEdit{{Range: Range{End: end}, NewText: out}}
}
