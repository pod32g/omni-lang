package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/omni-lang/omni/internal/lexer"
)

// client drives a Server through in-memory pipes with real LSP framing.
type client struct {
	t      *testing.T
	in     *io.PipeWriter
	out    *bufio.Reader
	nextID int
	done   chan int
	// notifications received while waiting for responses
	notes []map[string]interface{}
}

func startServer(t *testing.T) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(inR, outW)
	c := &client{t: t, in: inW, out: bufio.NewReader(outR), done: make(chan int, 1)}
	go func() {
		code := srv.Run()
		outW.Close()
		c.done <- code
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func (c *client) sendRaw(body []byte) {
	c.t.Helper()
	if _, err := fmt.Fprintf(c.in, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

func (c *client) send(v interface{}) {
	c.t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	c.sendRaw(body)
}

func (c *client) readMessage() map[string]interface{} {
	c.t.Helper()
	type result struct {
		msg map[string]interface{}
		err error
	}
	ch := make(chan result, 1)
	go func() {
		length := -1
		for {
			line, err := c.out.ReadString('\n')
			if err != nil {
				ch <- result{err: err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
				length, _ = strconv.Atoi(v)
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(c.out, body); err != nil {
			ch <- result{err: err}
			return
		}
		var m map[string]interface{}
		ch <- result{msg: m, err: json.Unmarshal(body, &m)}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			c.t.Fatalf("read: %v", r.err)
		}
		if r.msg == nil {
			var m map[string]interface{}
			return m
		}
		return r.msg
	case <-time.After(30 * time.Second):
		c.t.Fatal("timeout waiting for a server message")
	}
	return nil
}

// request sends a request and returns its response.
func (c *client) request(method string, params interface{}) map[string]interface{} {
	c.t.Helper()
	c.nextID++
	id := c.nextID
	c.send(map[string]interface{}{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	for {
		m := c.readMessage()
		if _, isResp := m["id"]; isResp && m["method"] == nil {
			if got, _ := m["id"].(float64); int(got) == id {
				return m
			}
			c.t.Fatalf("unexpected response %v", m)
		}
		c.notes = append(c.notes, m)
	}
}

func (c *client) notify(method string, params interface{}) {
	c.t.Helper()
	c.send(map[string]interface{}{"jsonrpc": "2.0", "method": method, "params": params})
}

// diagnostics waits for the next publishDiagnostics for uri.
func (c *client) diagnostics(uri string) []interface{} {
	c.t.Helper()
	for i, m := range c.notes {
		if m["method"] == "textDocument/publishDiagnostics" {
			p := m["params"].(map[string]interface{})
			if p["uri"] == uri {
				c.notes = append(c.notes[:i], c.notes[i+1:]...)
				return p["diagnostics"].([]interface{})
			}
		}
	}
	for {
		m := c.readMessage()
		if m["method"] == "textDocument/publishDiagnostics" {
			p := m["params"].(map[string]interface{})
			if p["uri"] == uri {
				return p["diagnostics"].([]interface{})
			}
		}
		c.notes = append(c.notes, m)
	}
}

func (c *client) initialize() {
	c.t.Helper()
	resp := c.request("initialize", map[string]interface{}{"processId": nil, "capabilities": map[string]interface{}{}})
	caps := resp["result"].(map[string]interface{})["capabilities"].(map[string]interface{})
	for _, k := range []string{"documentSymbolProvider", "definitionProvider", "hoverProvider"} {
		if caps[k] != true {
			c.t.Fatalf("capability %s missing: %v", k, caps)
		}
	}
	c.notify("initialized", map[string]interface{}{})
}

func (c *client) open(uri, text string) []interface{} {
	c.t.Helper()
	c.notify("textDocument/didOpen", map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": uri, "languageId": "omni", "version": 1, "text": text},
	})
	return c.diagnostics(uri)
}

func (c *client) shutdown() {
	c.t.Helper()
	resp := c.request("shutdown", nil)
	if _, ok := resp["result"]; !ok || resp["error"] != nil {
		c.t.Fatalf("shutdown response: %v", resp)
	}
	c.notify("exit", nil)
	select {
	case code := <-c.done:
		if code != 0 {
			c.t.Fatalf("exit code %d, want 0", code)
		}
	case <-time.After(10 * time.Second):
		c.t.Fatal("server did not exit")
	}
}

func rangeOf(v interface{}) [4]int {
	r := v.(map[string]interface{})
	s := r["start"].(map[string]interface{})
	e := r["end"].(map[string]interface{})
	return [4]int{int(s["line"].(float64)), int(s["character"].(float64)), int(e["line"].(float64)), int(e["character"].(float64))}
}

func pos(line, char int) map[string]interface{} {
	return map[string]interface{}{"line": line, "character": char}
}

func docPos(uri string, line, char int) map[string]interface{} {
	return map[string]interface{}{"textDocument": map[string]interface{}{"uri": uri}, "position": pos(line, char)}
}

// writeDoc creates a real file so local imports and std resolution behave as
// for omnic; the server analyses the in-memory text.
func writeDoc(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return "file://" + filepath.ToSlash(path)
}

const sample = `import std

struct Point {
    x:int
    y:int
}

let LIMIT:int = 10

func add(a:int, b:int):int => a + b

func main():int {
    let p:Point = Point{x: 1, y: 2}
    let s:string = "😀 é" + missing
    var n:int = "text"
    var total = add(p.x, LIMIT)
    return add(total, n)
}
`

func TestDiagnostics(t *testing.T) {
	c := startServer(t)
	c.initialize()
	uri := writeDoc(t, "sample.omni", sample)
	diags := c.open(uri, sample)
	if len(diags) != 2 {
		t.Fatalf("want 2 diagnostics, got %d: %v", len(diags), diags)
	}
	d0 := diags[0].(map[string]interface{})
	// "missing" starts at rune column 28 on line 14; the emoji before it is
	// two UTF-16 code units, so the LSP character is 28 (0-based).
	if r := rangeOf(d0["range"]); r != [4]int{13, 28, 13, 35} {
		t.Errorf("undefined identifier range = %v", r)
	}
	if !strings.Contains(d0["message"].(string), `undefined identifier "missing"`) || d0["severity"].(float64) != SeverityError {
		t.Errorf("diagnostic 0: %v", d0)
	}
	d1 := diags[1].(map[string]interface{})
	if r := rangeOf(d1["range"]); r[0] != 14 || r[1] != 4 || !strings.Contains(d1["message"].(string), "type mismatch") {
		t.Errorf("diagnostic 1: %v", d1)
	}

	// Fixing the program clears the diagnostics.
	fixed := strings.Replace(strings.Replace(sample, " + missing", "", 1), `var n:int = "text"`, "var n:int = 3", 1)
	c.notify("textDocument/didChange", map[string]interface{}{
		"textDocument":   map[string]interface{}{"uri": uri, "version": 2},
		"contentChanges": []interface{}{map[string]interface{}{"text": fixed}},
	})
	if diags := c.diagnostics(uri); len(diags) != 0 {
		t.Fatalf("expected no diagnostics after the fix, got %v", diags)
	}
	c.shutdown()
}

func TestNavigation(t *testing.T) {
	c := startServer(t)
	c.initialize()
	uri := writeDoc(t, "nav.omni", sample)
	c.open(uri, sample)

	def := func(line, char int) [4]int {
		resp := c.request("textDocument/definition", docPos(uri, line, char))
		if resp["result"] == nil {
			t.Fatalf("no definition at %d:%d: %v", line, char, resp)
		}
		return rangeOf(resp["result"].(map[string]interface{})["range"])
	}
	// `add` in `return add(total, n)` -> func add
	if r := def(16, 12); r != [4]int{9, 5, 9, 8} {
		t.Errorf("definition of add = %v", r)
	}
	// `total` -> the local declaration on line 16
	if r := def(16, 16); r != [4]int{15, 8, 15, 13} {
		t.Errorf("definition of total = %v", r)
	}
	// `LIMIT` -> the global
	if r := def(15, 26); r != [4]int{7, 4, 7, 9} {
		t.Errorf("definition of LIMIT = %v", r)
	}
	// `Point` in the type annotation -> the struct
	if r := def(12, 12); r != [4]int{2, 7, 2, 12} {
		t.Errorf("definition of Point = %v", r)
	}
	// parameter `a` inside add's body
	if r := def(9, 30); r != [4]int{9, 9, 9, 10} {
		t.Errorf("definition of parameter a = %v", r)
	}
	if resp := c.request("textDocument/definition", docPos(uri, 0, 0)); resp["result"] != nil {
		t.Errorf("definition on `import` should be null: %v", resp)
	}

	hover := func(line, char int) string {
		resp := c.request("textDocument/hover", docPos(uri, line, char))
		if resp["result"] == nil {
			t.Fatalf("no hover at %d:%d", line, char)
		}
		return resp["result"].(map[string]interface{})["contents"].(map[string]interface{})["value"].(string)
	}
	if h := hover(16, 12); !strings.Contains(h, "func add(a:int, b:int):int") {
		t.Errorf("hover add = %q", h)
	}
	if h := hover(16, 16); !strings.Contains(h, "var total:int") {
		t.Errorf("hover total (inferred from add's return type) = %q", h)
	}
	if h := hover(12, 8); !strings.Contains(h, "let p:Point") {
		t.Errorf("hover p = %q", h)
	}
	if h := hover(12, 12); !strings.Contains(h, "struct Point {") || !strings.Contains(h, "x:int") {
		t.Errorf("hover Point = %q", h)
	}
	if h := hover(9, 30); !strings.Contains(h, "(parameter) a:int") {
		t.Errorf("hover a = %q", h)
	}

	resp := c.request("textDocument/documentSymbol", map[string]interface{}{"textDocument": map[string]interface{}{"uri": uri}})
	syms := resp["result"].([]interface{})
	var names []string
	for _, s := range syms {
		m := s.(map[string]interface{})
		names = append(names, fmt.Sprintf("%s/%v", m["name"], m["kind"]))
	}
	if got := strings.Join(names, " "); got != "Point/23 LIMIT/14 add/12 main/12" {
		t.Errorf("symbols = %s", got)
	}
	point := syms[0].(map[string]interface{})
	if kids := point["children"].([]interface{}); len(kids) != 2 || kids[0].(map[string]interface{})["name"] != "x" {
		t.Errorf("Point children = %v", kids)
	}
	if r := rangeOf(point["selectionRange"]); r != [4]int{2, 7, 2, 12} {
		t.Errorf("Point selection range = %v", r)
	}
	c.shutdown()
}

// Shadowing: the innermost visible declaration wins.
func TestDefinitionScopes(t *testing.T) {
	src := "func f(x:int):int {\n    var y:int = x\n    if y > 0 {\n        let x:int = 5\n        y = x\n    }\n    return x\n}\n"
	c := startServer(t)
	c.initialize()
	uri := writeDoc(t, "scope.omni", src)
	if d := c.open(uri, src); len(d) != 0 {
		t.Fatalf("unexpected diagnostics %v", d)
	}
	def := func(line, char int) [4]int {
		resp := c.request("textDocument/definition", docPos(uri, line, char))
		return rangeOf(resp["result"].(map[string]interface{})["range"])
	}
	if r := def(4, 12); r != [4]int{3, 12, 3, 13} {
		t.Errorf("inner x = %v", r)
	}
	if r := def(6, 11); r != [4]int{0, 7, 0, 8} {
		t.Errorf("outer x (parameter) = %v", r)
	}
	c.shutdown()
}

func TestRobustness(t *testing.T) {
	c := startServer(t)
	// Requests before initialize are rejected, not fatal.
	if resp := c.request("textDocument/hover", docPos("file:///x.omni", 0, 0)); resp["error"] == nil {
		t.Errorf("expected not-initialized error: %v", resp)
	}
	c.initialize()

	// Malformed JSON gets a parse error response.
	c.sendRaw([]byte("{not json"))
	if m := c.readMessage(); m["error"] == nil || m["error"].(map[string]interface{})["code"].(float64) != codeParseError {
		t.Errorf("malformed JSON: %v", m)
	}
	// Unknown methods.
	if resp := c.request("textDocument/fancyFeature", nil); resp["error"].(map[string]interface{})["code"].(float64) != codeMethodNotFound {
		t.Errorf("unknown method: %v", resp)
	}
	// Bad params.
	if resp := c.request("textDocument/hover", "nope"); resp["error"] == nil {
		t.Errorf("bad params: %v", resp)
	}
	// Garbage, deeply nested and huge documents produce diagnostics, not crashes.
	rng := rand.New(rand.NewSource(1))
	garbage := make([]byte, 200_000)
	for i := range garbage {
		garbage[i] = byte(rng.Intn(256))
	}
	inputs := map[string]string{
		"garbage.omni": string(garbage),
		"nested.omni":  "func f():int { return " + strings.Repeat("(", 5000) + "1" + strings.Repeat(")", 5000) + " }",
		"huge.omni":    strings.Repeat("func f():int { return 1 }\n", 20000),
		"unicode.omni": "func 函数():int { return \"🙂\" }\n\t\tlet x = é\n",
		"empty.omni":   "",
		"partial.omni": "struct P {\n  x:",
	}
	for name, text := range inputs {
		uri := "file:///tmp/omnils-test/" + name
		c.open(uri, text)
		// The server still answers.
		c.request("textDocument/documentSymbol", map[string]interface{}{"textDocument": map[string]interface{}{"uri": uri}})
		c.request("textDocument/hover", docPos(uri, 1, 5))
		c.request("textDocument/definition", docPos(uri, 0, 3))
	}
	// Positions far outside the document.
	uri := writeDoc(t, "small.omni", "func f():int => 1\n")
	c.open(uri, "func f():int => 1\n")
	c.request("textDocument/hover", docPos(uri, 999, 999))
	c.request("textDocument/definition", docPos(uri, -1, -5))
	c.shutdown()
}

func TestExitWithoutShutdown(t *testing.T) {
	c := startServer(t)
	c.initialize()
	c.notify("exit", nil)
	if code := <-c.done; code != 1 {
		t.Fatalf("exit without shutdown: code %d, want 1", code)
	}
}

func TestPositionConversion(t *testing.T) {
	lines := []string{"\tx = \"😀\" + é"}
	// Columns: tab -> 1..8, x at 9, ' ' 10, '=' 11, ' ' 12, '"' 13, 😀 14, '"' 15, ...
	for _, tc := range []struct{ col, char int }{{1, 0}, {9, 1}, {14, 6}, {15, 8}, {19, 12}} {
		p := toLSP(lines, lexPos(1, tc.col))
		if p.Character != tc.char {
			t.Errorf("toLSP col %d = %d, want %d", tc.col, p.Character, tc.char)
		}
		if back := fromLSP(lines, Position{Line: 0, Character: tc.char}); back.Column != tc.col {
			t.Errorf("fromLSP char %d = col %d, want %d", tc.char, back.Column, tc.col)
		}
	}
}

func lexPos(line, col int) lexer.Position { return lexer.Position{Line: line, Column: col} }

// Errors from import resolution and the MIR builder are placed on the
// offending import / declaration.
func TestNonCheckerDiagnostics(t *testing.T) {
	c := startServer(t)
	c.initialize()
	src := "import nosuchmod\nfunc main():int => 0\n"
	uri := writeDoc(t, "imp.omni", src)
	d := c.open(uri, src)
	if len(d) != 1 || rangeOf(d[0].(map[string]interface{})["range"]) != [4]int{0, 0, 0, 16} {
		t.Errorf("import diagnostic: %v", d)
	}
	src = "func foo():int => 1\nlet X:int = foo()\n"
	uri = writeDoc(t, "glob.omni", src)
	d = c.open(uri, src)
	if len(d) != 1 || rangeOf(d[0].(map[string]interface{})["range"])[0] != 1 || !strings.Contains(d[0].(map[string]interface{})["message"].(string), "constant expression") {
		t.Errorf("builder diagnostic: %v", d)
	}
	c.shutdown()
}

func TestFormatting(t *testing.T) {
	c := startServer(t)
	c.initialize()
	src := "func main():int{\n  let x=1+2 // sum\nreturn x\n}"
	uri := writeDoc(t, "fmt.omni", src)
	c.open(uri, src)
	resp := c.request("textDocument/formatting", map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": uri},
		"options":      map[string]interface{}{"tabSize": 4, "insertSpaces": true},
	})
	edits, ok := resp["result"].([]interface{})
	if !ok || len(edits) != 1 {
		t.Fatalf("formatting result: %v", resp)
	}
	edit := edits[0].(map[string]interface{})
	if r := rangeOf(edit["range"]); r != [4]int{0, 0, 3, 1} {
		t.Errorf("edit range = %v", r)
	}
	want := "func main():int{\n    let x = 1 + 2 // sum\n    return x\n}\n"
	if got := edit["newText"]; got != want {
		t.Errorf("newText = %q, want %q", got, want)
	}

	// Already formatted, or not lexable: no edits.
	for _, text := range []string{want, "let s = \"unterminated"} {
		c.notify("textDocument/didChange", map[string]interface{}{
			"textDocument":   map[string]interface{}{"uri": uri, "version": 2},
			"contentChanges": []interface{}{map[string]interface{}{"text": text}},
		})
		c.diagnostics(uri)
		resp = c.request("textDocument/formatting", map[string]interface{}{"textDocument": map[string]interface{}{"uri": uri}})
		if edits, ok := resp["result"].([]interface{}); !ok || len(edits) != 0 {
			t.Errorf("%q: expected no edits, got %v", text, resp)
		}
	}
	c.shutdown()
}
