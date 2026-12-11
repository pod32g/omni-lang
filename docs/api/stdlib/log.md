## std.log

Leveled logging for OmniLang programs. Messages go to **stderr** as
`<date> <time> - [LEVEL] message`. Per-backend status:
[`docs/STDLIB.md`](../../STDLIB.md#stdlog).

### Functions

| Function | Description |
| -------- | ----------- |
| `std.log.debug(message:string)` | Log at `DEBUG` level (hidden at the default level). |
| `std.log.info(message:string)` | Log at `INFO` level. |
| `std.log.warn(message:string)` | Log a warning. |
| `std.log.error(message:string)` | Log an error. |
| `std.log.set_level(level:string):bool` | Change the level for the rest of the process. Accepts `debug`, `info`, `warn`, `error`; returns `false` for anything else. |

The initial level is `info`.

### Example

```omni
import std

func main():int {
    std.log.info("service starting")

    if std.log.set_level("debug") {
        std.log.debug("debug logging enabled")
    } else {
        std.log.warn("invalid log level requested")
    }

    std.log.error("fatal path encountered")
    return 0
}
```

stderr, on both backends:

```
2026-12-11 14:57:41 - [INFO] service starting
2026-12-11 14:57:41 - [DEBUG] debug logging enabled
2026-12-11 14:57:41 - [ERROR] fatal path encountered
```

### Backend differences

* Compiled programs use the C runtime's logger (`omni_log_*`), which prints
  plain text and ignores the `LOG_*` environment variables.
* On the VM (`omnir`) `std.log` goes through the same Go logger
  ([`simple-logger`](https://github.com/pod32g/simple-logger)) that the
  OmniLang tools use for their own messages, so the level name is colored
  and settings such as `LOG_FORMAT=json` apply.

`omnic` controls its own messages with `-quiet`, `-verbose` and
`-no-color`.
