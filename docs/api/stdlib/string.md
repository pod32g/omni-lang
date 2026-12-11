# std.string - String Functions

`import std.string` (call as `std.string.trim(...)`) or
`import std.string as str`. Strings are immutable; every function returns a
new string. Indexes and lengths count bytes, not characters. Per-backend
implementation status: [`docs/STDLIB.md`](../../STDLIB.md#stdstring).

The functions below work on both backends. The regular-expression functions
(`matches`, `find_match`, `find_all_matches`, `replace_regex`) are declared but not implemented: calling them is a
compile-time error.

## Functions

| Signature |
|---|
| `length(s:string):int` |
| `concat(a:string, b:string):string` |
| `substring(s:string, start:int, end:int):string` |
| `char_at(s:string, index:int):char` |
| `starts_with(s:string, prefix:string):bool` |
| `ends_with(s:string, suffix:string):bool` |
| `contains(s:string, substr:string):bool` |
| `index_of(s:string, substr:string):int` |
| `last_index_of(s:string, substr:string):int` |
| `find_all(s:string, substr:string):array<int>` |
| `trim(s:string):string` |
| `trim_left(s:string):string` |
| `trim_right(s:string):string` |
| `trim_all(s:string):string` |
| `to_upper(s:string):string` |
| `to_lower(s:string):string` |
| `to_title(s:string):string` |
| `capitalize(s:string):string` |
| `reverse(s:string):string` |
| `equals(a:string, b:string):bool` |
| `equals_ignore_case(a:string, b:string):bool` |
| `compare(a:string, b:string):int` |
| `compare_ignore_case(a:string, b:string):int` |
| `split(s:string, delimiter:string):array<string>` |
| `split_lines(s:string):array<string>` |
| `split_words(s:string):array<string>` |
| `join(strings:array<string>, delimiter:string):string` |
| `join_lines(strings:array<string>):string` |
| `replace_all(s:string, old:string, replacement:string):string` |
| `replace(s:string, old:string, replacement:string):string` |
| `replace_first(s:string, old:string, replacement:string):string` |
| `replace_last(s:string, old:string, replacement:string):string` |
| `pad_left(s:string, length:int, pad_char:char):string` |
| `pad_right(s:string, length:int, pad_char:char):string` |
| `pad_center(s:string, length:int, pad_char:char):string` |
| `is_empty(s:string):bool` |
| `is_blank(s:string):bool` |
| `is_alpha(s:string):bool` |
| `is_digit(s:string):bool` |
| `is_alnum(s:string):bool` |
| `is_ascii(s:string):bool` |
| `is_upper(s:string):bool` |
| `is_lower(s:string):bool` |
| `format(template:string, args:array<string>):string` |
| `format_int(value:int, width:int, pad_char:char):string` |
| `format_float(value:float, precision:int):string` |
| `encode_base64(s:string):string` |
| `decode_base64(s:string):string` |
| `encode_url(s:string):string` |
| `decode_url(s:string):string` |
| `escape_html(s:string):string` |
| `unescape_html(s:string):string` |
| `escape_json(s:string):string` |
| `escape_shell(s:string):string` |
| `count_occurrences(s:string, substr:string):int` |
| `count_lines(s:string):int` |
| `count_words(s:string):int` |
| `count_chars(s:string):int` |
| `repeat(s:string, count:int):string` |
| `truncate(s:string, max_length:int):string` |
| `truncate_with_ellipsis(s:string, max_length:int):string` |
| `remove(s:string, substr:string):string` |
| `remove_first(s:string, substr:string):string` |
| `remove_last(s:string, substr:string):string` |
| `interpolate(template:string, variables:map<string,string>):string` |
| `template(template:string, values:array<string>):string` |

`std.string_to_int`, `std.string_to_float`, `std.int_to_string` and the
other conversions live in the top-level `std` module (`import std`).

## Example

Same output on `omnir` and `omnic`:

```omni
import std.io as io
import std.string as str

func main():int {
    let text = "Hello, World!"
    io.println(str.length(text))                          // 13
    io.println(str.substring(text, 0, 5))                 // Hello
    io.println(str.char_at(text, 0))                      // H
    io.println(str.starts_with(text, "Hello"))            // true
    io.println(str.ends_with(text, "Hello"))              // false
    io.println(str.contains(text, "World"))               // true
    io.println(str.index_of(text, "World"))               // 7
    io.println(str.index_of(text, "sample"))              // -1
    io.println(str.last_index_of("Hello, Hello, World!", "Hello"))  // 7
    io.println("[" + str.trim("  padded  ") + "]")        // [padded]
    io.println(str.to_upper(text))                        // HELLO, WORLD!
    io.println(str.to_lower(text))                        // hello, world!
    io.println(str.equals("a", "a"))                      // true
    io.println(str.compare("apple", "banana") < 0)        // true
    let parts = str.split("a,b,c", ",")
    io.println(len(parts))                                // 3
    io.println(str.join(parts, " | "))                    // a | b | c
    io.println(str.replace_all("one two one", "one", "1"))  // 1 two 1
    io.println(str.pad_left("42", 5, '0'))                // 00042
    io.println(str.repeat("ab", 3))                       // ababab
    io.println(str.reverse("abc"))                        // cba
    io.println(str.capitalize("omni"))                    // Omni
    io.println(str.count_occurrences("banana", "an"))     // 2
    io.println(str.encode_base64("hi"))                   // aGk=
    io.println(str.is_digit("12345"))                     // true
    return 0
}
```
