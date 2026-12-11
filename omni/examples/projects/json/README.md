# json

Validates `data.json` (full RFC 8259 grammar, including string escapes,
`\uXXXX`, and numbers with fraction and exponent). It pretty-prints the file
with two-space indentation and prints it minified, then checks that the
minified text re-validates. Last, it runs the validator on 13 broken documents
and reports each error offset.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

The parser is recursive descent and returns a `Step {pos, err}` from every
function. Members, elements and string bodies are still walked recursively,
but that is a design choice now, not a workaround.
