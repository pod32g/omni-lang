# std.web

**There is no web server yet.** The module declares the types and functions of
one (`Server`, `Context`, `Handler`, routes, middleware, WebSockets), but
nothing accepts connections, so a program that calls them does not compile:

```text
error: std.web.server_get is not implemented yet (used by main): no web server runs yet: nothing accepts connections
```

What a server needs is listed in [docs/BACKLOG.md](../../../docs/BACKLOG.md);
[docs/STDLIB.md](../../../docs/STDLIB.md) has the state of every function.

## What works

In compiled programs (`omnic`, or `omnir --backend c`):

| Function | Result |
|---|---|
| `validate_string(value, pattern, min_len, max_len):bool` | length in bytes within the limits (0: no limit) and, unless `pattern` is empty, a match for the regular expression |
| `validate_int(value, min, max):bool` | the text is a whole number in the range |
| `validate_email(email):bool` | looks like an e-mail address |
| `validate_url(url):bool` | looks like a URL |
| `sanitize_html(html):string` | `&`, `<`, `>`, `"` and `'` escaped for HTML |
| `sanitize_sql(sql):string` | quotes and backslashes escaped; use parameters of the database instead where it has them |

```omni
import std

func main():int {
    std.io.println(std.web.validate_int("42", 1, 100))
    std.io.println(std.web.validate_email("ana@example.com"))
    std.io.println(std.web.sanitize_html("<b>hi</b>"))
    return 0
}
```

prints `true`, `true` and `&lt;b&gt;hi&lt;/b&gt;`.

`template_load(path)` reads a file; there is no template rendering.
