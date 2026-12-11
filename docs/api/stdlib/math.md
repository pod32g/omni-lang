# std.math - Mathematical Functions

`import std.math` (call as `std.math.sqrt(...)`) or `import std.math as math`.
Every function below works on both backends; the per-backend
implementation status is in [`docs/STDLIB.md`](../../STDLIB.md#stdmath).

`float` is IEEE-754 binary64. The floating-point functions take and return
`float`; integer arguments are accepted where a `float` parameter is
expected, but a `float` result must be converted explicitly to store it in
an `int` (`(int)std.math.sqrt(50.0)`). To turn numbers into strings, use
string concatenation, interpolation or `std.int_to_string` /
`std.float_to_string`.

## Functions

| Signature |
|---|
| `abs(x:int):int` |
| `abs_float(x:float):float` |
| `max(a:int, b:int):int` |
| `min(a:int, b:int):int` |
| `max_float(a:float, b:float):float` |
| `min_float(a:float, b:float):float` |
| `pow(x:float, y:float):float` |
| `pow_int(x:int, y:int):int` |
| `sqrt(x:float):float` |
| `cbrt(x:float):float` |
| `floor(x:float):float` |
| `ceil(x:float):float` |
| `round(x:float):float` |
| `trunc(x:float):float` |
| `gcd(a:int, b:int):int` |
| `lcm(a:int, b:int):int` |
| `is_prime(n:int):bool` |
| `factorial(n:int):int` |
| `fibonacci(n:int):int` |
| `sin(x:float):float` |
| `cos(x:float):float` |
| `tan(x:float):float` |
| `asin(x:float):float` |
| `acos(x:float):float` |
| `atan(x:float):float` |
| `atan2(y:float, x:float):float` |
| `exp(x:float):float` |
| `log(x:float):float` |
| `log10(x:float):float` |
| `log2(x:float):float` |
| `sinh(x:float):float` |
| `cosh(x:float):float` |
| `tanh(x:float):float` |
| `mean(values:array<int>):float` |
| `median(values:array<int>):float` |
| `clamp(value:int, min_val:int, max_val:int):int` |
| `clamp_float(value:float, min_val:float, max_val:float):float` |
| `lerp(a:float, b:float, t:float):float` |
| `deg_to_rad(degrees:float):float` |
| `rad_to_deg(radians:float):float` |

## Example

Same output on `omnir` and `omnic`:

```omni
import std.io as io
import std.math as math

func main():int {
    io.println(math.abs(-5))                  // 5
    io.println(math.min(5, 10))               // 5
    io.println(math.max(-3, 2))               // 2
    io.println(math.clamp(15, 0, 10))         // 10
    io.println(math.gcd(12, 18))              // 6
    io.println(math.lcm(4, 6))                // 12
    io.println(math.factorial(5))             // 120
    io.println(math.fibonacci(10))            // 55
    io.println(math.pow_int(2, 10))           // 1024
    io.println(math.is_prime(17))             // true
    io.println(math.sqrt(16.0))               // 4
    io.println(math.pow(2.0, 0.5))            // 1.4142135623730951
    io.println(math.floor(2.7))               // 2
    io.println(math.round(2.5))               // 3
    io.println(math.max_float(3.14, 2.71))    // 3.14
    io.println(math.abs_float(-3.14))         // 3.14
    io.println(math.lerp(0.0, 10.0, 0.25))    // 2.5
    let root:int = (int)math.sqrt(50.0)
    io.println(root)                          // 7
    return 0
}
```

## Known issues

* `mean` and `median` lose the fractional part on some inputs
  (`mean([1, 2, 3, 4])` returns `2`; `median([1, 2, 3, 4])` returns `2.5`
  on the VM but `2` on the C backend).
