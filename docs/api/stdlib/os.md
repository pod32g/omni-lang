# std.os - Operating System Helpers

The `std.os` module surfaces process-level functionality such as exiting, reading environment variables, working with files, and reading command-line arguments. Per-backend status: [`docs/STDLIB.md`](../../STDLIB.md#stdos); the `*_async` variants exist only on the VM. The examples work on both backends (`omnir prog.omni args...` passes arguments to the program).

## Process & CLI helpers

| Function | Description |
|----------|-------------|
| `args(): array<string>` | Returns the arguments passed to the program (excluding the executable name). |
| `args_count(): int` | Returns the number of arguments available. |
| `has_flag(name:string): bool` | Returns true if `--name` is present in the argument list. |
| `get_flag(name:string, default:string): string` | Retrieves `--name=value` or the following argument. |
| `positional_arg(index:int, default:string): string` | Fetches positional args by index. |
| `exit(code:int)` | Terminates the program with the provided exit code. |
| `getpid(): int` / `getppid(): int` | Process identifiers. |

```omni
import std

func main():int {
    let args = std.os.args()
    if len(args) == 0 {
        std.io.println("usage: greet <name>")
        std.os.exit(1)
    }
    std.io.println("hello " + args[0])
    return 0
}
```

## Environment variables

| Function | Description |
|----------|-------------|
| `getenv(name:string): string` | Returns the value of the named variable (empty string if unset). |
| `setenv(name:string, value:string): bool` | Sets/overrides an environment variable. |
| `unsetenv(name:string): bool` | Removes a variable from the environment. |

```omni
import std

func main():int {
    var token = std.os.getenv("OMNI_DOC_TOKEN")
    if token == "" {
        std.os.setenv("OMNI_DOC_TOKEN", "dev-token")
        token = std.os.getenv("OMNI_DOC_TOKEN")
    }
    std.io.println("TOKEN=" + token)
    return 0
}
```

## Files, directories, and metadata

The remaining helpers proxy through to the VM/runtime for common file operations:

- `getcwd()`, `chdir(path)`
- `mkdir`, `rmdir`, `exists`, `is_file`, `is_dir`
- `remove`, `rename`, `copy`
- `read_file`, `write_file`, `append_file`

They are exercised by `omni/tests/std/std_os_comprehensive.omni`.


Use the helpers to mix flag parsing with positional fallbacks:

```omni
import std

func main():int {
    var name = std.os.get_flag("name", "world")
    let loud = std.os.has_flag("loud")
    let first = std.os.positional_arg(0, "")
    if first != "" {
        name = first
    }
    if loud {
        std.io.println("HELLO, " + name + "!")
    } else {
        std.io.println("Hello, " + name)
    }
    return 0
}
```

`get_flag` accepts both `--name=value` and `--name value` forms. `positional_arg` skips entries that begin with `--`. On the VM it also skips the word right after a bare `--flag` (`--loud Cy` has no positional argument); compiled programs treat that word as positional, so put positional arguments before bare flags.

Known difference: in compiled programs `args_count()` currently also counts the program name (it is one more than `len(args())`); on the VM it equals `len(args())`. Use `len(std.os.args())`.
