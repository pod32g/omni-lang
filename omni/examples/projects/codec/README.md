# codec

Run-length encoding (`aaab` → `3a1b`) and Base64 (RFC 4648, with padding)
implemented in OmniLang, with encode→decode round-trip checks. The expected
Base64 values come from the system `base64` tool.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

Workarounds:

- There is no char↔code conversion, so byte values are looked up in an ASCII
  table string. `"` and `\` are not supported in the input, because the VM
  does not process escape sequences in string literals.
- `std.string.repeat` fails to compile on C (`std_string_repeat` is undeclared,
  because std bodies are not compiled into C programs). It is reimplemented here.
- `var j:int = i` aliases `i` (known), which made `run_length` loop forever on
  the VM. The fix is `i + 0`.
- On the VM, a variable assigned in a loop that runs zero times is `nil`
  afterwards (`interface conversion: interface {} is nil`). Empty inputs return early.
- `std.string.encode_base64` returns `""` on the VM (stub body); it works on C.
