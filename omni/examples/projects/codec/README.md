# codec

Run-length encoding (`aaab` → `3a1b`) and Base64 (RFC 4648, with padding)
implemented in OmniLang, with encode→decode round-trip checks. The expected
Base64 values come from the system `base64` tool.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

No workarounds are left. Byte values come from `(int)` casts on
`std.string.char_at`, and `std.string.repeat` is used directly. The earlier
version had ASCII lookup tables, `i + 0` copies and guards for empty input
(findings V04, V09, V16, V20, V22, V27 and the `var b = a` aliasing bug, all
fixed now).
