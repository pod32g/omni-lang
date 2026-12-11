# OmniLang Grammar

This is the grammar that the reference parser (`omni/internal/parser/parser.go`)
and lexer (`omni/internal/lexer/lexer.go`) actually accept today. Where the parser
accepts something that the type checker (`omni/internal/types/checker`) rejects,
this is marked with **[checker]**. Known parser quirks are listed in
[Ambiguities and quirks](#ambiguities-and-quirks).

Notation (EBNF): `{ x }` zero or more, `[ x ]` optional, `x | y` alternatives,
`( ... )` grouping, `"text"` a literal token, UPPERCASE a token class from the
lexical grammar.

## Lexical grammar

```ebnf
(* Whitespace: any Unicode space. Newlines are NOT significant: statements need
   no separator, and `let a = 1 let b = 2` is two statements. A UTF-8 BOM at the
   start of the file is skipped. \r\n and \r are normalised to \n. *)
comment        = "//" { any char except newline }
               | "/*" { any char | comment } "*/" ;          (* block comments nest *)

IDENT          = ident_start { ident_part } ;                (* NFC-normalised, case-sensitive *)
ident_start    = "_" | unicode_letter ;
ident_part     = "_" | unicode_letter | unicode_digit | unicode_mark ;

keyword        = "let" | "var" | "func" | "return" | "struct" | "enum" | "import"
               | "as" | "if" | "else" | "for" | "in" | "while" | "break"
               | "continue" | "true" | "false" | "null" | "nil" | "new"
               | "delete" | "try" | "catch" | "finally" | "throw" | "type"
               | "optional" | "async" | "await" | "extern" ;  (* "nil" is an alias of "null" *)

INT            = digit { [ "_" ] digit } ;                   (* always base 10, a leading 0 is not octal *)
HEX            = ( "0x" | "0X" ) hex_digit { [ "_" ] hex_digit } ;
BINARY         = ( "0b" | "0B" ) bin_digit { [ "_" ] bin_digit } ;
FLOAT          = INT "." INT [ exponent ] | INT exponent ;
exponent       = ( "e" | "E" ) [ "+" | "-" ] digit { digit } ;
digit          = "0" … "9" ;                                 (* ASCII only *)

STRING         = '"' { string_char | escape | interpolation } '"'   (* single line *)
               | '"""' [ newline ] { any char | escape | interpolation } '"""' ;
                 (* multi-line: text verbatim, a newline right after the opening
                    """ is dropped; an interpolation must fit on one line *)
interpolation  = "${" expression "}" ;                       (* nests up to 16 levels *)
CHAR           = "'" ( char_char | escape ) "'" ;            (* exactly one character *)
escape         = "\n" | "\t" | "\r" | "\\" | '\"' | "\'" | "\0"
               | "\x" hex_digit hex_digit
               | "\u" hex_digit hex_digit hex_digit hex_digit ;  (* not D800–DFFF *)
```

Notes:

- Underscores in numbers must sit between digits (`1_000`; not `_1`, `1_`, `1__0`).
- `.5`, `5.` and suffixes like `1.5f` are not float literals (`5.` is `5` then
  `.`; `1.5f` is `1.5` followed by the identifier `f`).
- Unicode digits other than ASCII `0`–`9` are allowed inside identifiers but
  cannot start a number.
- **[checker]** An integer literal (decimal, hex, binary; optionally negated)
  is `int` (32-bit signed) unless its context expects `long`, `byte`, `float`
  or `double`, in which case it takes that type (contextual typing): a typed
  `let`/`var`, an assignment target, a call argument, a struct field, an array
  literal element when an array of that type is expected, a `return` value,
  or the other operand of a binary operator (`x + 1`, `x > 1000` with
  `x: long`). An explicit cast `(long) 3000000000` does the same. The literal
  must fit the type it takes: -2147483648…2147483647 for `int`, 0…255 for
  `byte`, 64-bit signed for `long`; hex and binary literals cast to an integer
  type are bit patterns (`(int)0xFFFFFFFF == -1`). Float literals that overflow
  a 64-bit float (`1e999`) are rejected.

Operators and punctuation (longest match):

```
(  )  {  }  [  ]  ,  .  :  ;  ?  ->  =>
=  ==  !=  !  <  <=  <<  >  >=  >>  +  ++  -  --  *  /  %  &  &&  |  ||  ^  ~
```

There are no compound assignment operators (`+=` is a syntax error) and no
unary `+`.

## Modules and declarations

```ebnf
module         = { import_decl } { top_decl } EOF ;
top_decl       = import_decl | binding_decl | struct_decl | enum_decl
               | type_alias_decl | func_decl | extern_decl ;

import_decl    = "import" IDENT { "." IDENT } [ "as" IDENT ] ;
binding_decl   = ( "let" | "var" ) IDENT [ ":" type ] "=" expression ;

struct_decl    = "struct" IDENT [ type_params ] "{" { IDENT ":" type } "}" ;
type_params    = "<" IDENT { "," IDENT } ">" ;
enum_decl      = "enum" IDENT "{" { IDENT } "}" ;
type_alias_decl= "type" IDENT [ "<" [ IDENT { "," IDENT } [ "," ] ] ">" ] "=" type ;

func_decl      = [ "async" ] "func" IDENT [ type_params ]
                 "(" [ param { "," param } ] ")"
                 [ ( ":" | "->" ) type ]
                 ( block | "=>" expression ) ;
param          = IDENT ":" type ;
extern_decl    = "extern" "func" IDENT "(" [ param { "," param } ] ")"
                 [ ( ":" | "->" ) type ] ;                   (* no body, not generic or async *)
```

Notes:

- Struct fields and enum variants are separated by whitespace only:
  `struct P { x: int y: int }`, `enum Color { Red Green }`. Commas or
  semicolons between them are syntax errors. Enum variants carry no values.
- `import` may also appear after other declarations.
- Top-level statements other than declarations (e.g. `x = 1`) are rejected.
- No trailing comma in parameter lists; `type_params` of structs and functions
  require at least one name, type aliases accept `<>` and a trailing comma.
- Functions cannot be nested and there are no methods.
- **[checker]** A type alias may not refer to itself directly or through other
  aliases (`type T = int | T`).
- Enum members are referenced as `Color.Red` (a member expression on the
  enum's name). **[checker]** Only `==`/`!=` and `(int)e` are defined on enum
  values; see semantics.md §1a.

## Statements

```ebnf
block          = "{" { { ";" } statement { ";" } } "}" ;     (* stray semicolons are ignored *)
statement      = return_stmt | if_stmt | for_stmt | while_stmt
               | "break" | "continue"
               | binding_decl | block
               | try_stmt | throw_stmt
               | expression ;                                (* expression statement *)

return_stmt    = "return" [ expression ] ;                   (* no value only if "}" follows *)
if_stmt        = "if" header_expr block [ "else" ( if_stmt | block ) ] ;
while_stmt     = "while" header_expr block ;
for_stmt       = "for" IDENT "in" header_expr block          (* range / for-each *)
               | "for" block                                 (* infinite loop *)
               | "for" [ for_init ] ";" [ header_expr ] ";" [ header_expr ] block ;
header_expr    = expression ;   (* without unparenthesized struct literals, see below *)
for_init       = binding_decl | IDENT ":" type "=" expression | expression ;
try_stmt       = "try" block { catch_clause } [ "finally" block ] ;   (* ≥ 1 catch or finally *)
catch_clause   = "catch" [ "(" [ IDENT [ ":" type ] ] ")" ] block ;
throw_stmt     = "throw" expression ;
```

Notes:

- `return` followed by anything other than `}` parses an expression, even on
  the next line: `return\n 1` returns `1`.
- `for i < 10 { }` (while-style `for`) is not accepted; use `while`.
- A statement starting with `{` is always a block, never a map literal.
- **Headers.** In an `if`/`while`/`for` header (condition, iterable, init and
  post), `{` after an identifier starts the body, never a struct literal, as
  in Go: `if x { }`, `while ok { }`, `for v in xs { }`. A struct literal in a
  header must be inside parentheses, brackets or call arguments:
  `if p == (P{x: 1}) { … }`, `for v in [P{x: 1}] { … }`.
- **[checker]** `break`/`continue` outside a loop, `return` with a value in a
  `void` function and a bare `return` in a non-void function are rejected.
  `for i = 0; ...` requires `i` to be declared already.

## Expressions

Precedence from lowest to highest; all binary operators are left-associative
except assignment.

```ebnf
expression     = assignment ;
assignment     = logical_or [ "=" assignment ] ;             (* right-associative *)
logical_or     = logical_and { "||" logical_and } ;
logical_and    = bit_or      { "&&" bit_or } ;
bit_or         = bit_xor     { "|"  bit_xor } ;
bit_xor        = bit_and     { "^"  bit_and } ;
bit_and        = equality    { "&"  equality } ;
equality       = comparison  { ( "==" | "!=" ) comparison } ;
comparison     = shift       { ( "<" | "<=" | ">" | ">=" ) shift } ;
shift          = additive    { ( "<<" | ">>" ) additive } ;
additive       = multiplicative { ( "+" | "-" ) multiplicative } ;
multiplicative = unary       { ( "*" | "/" | "%" ) unary } ;

unary          = "await" unary
               | "delete" postfix
               | ( "!" | "-" | "~" ) unary
               | "*" unary                   (* dereference *)
               | "&" unary                   (* address-of *)
               | "(" type ")" unary          (* cast, only when the cast rule below holds *)
               | postfix ;

postfix        = primary { call_args
                         | "[" expression "]"
                         | ( "." | "->" ) IDENT
                         | "++" | "--"
                         | [ struct_type_args ] struct_literal_body } ;
call_args      = "(" [ expression { "," expression } [ "," ] ] ")" ;
struct_type_args = "<" [ type { "," type } [ "," ] ] ">" ;
struct_literal_body = "{" [ IDENT ":" expression { "," IDENT ":" expression } ] "}" ;

primary        = IDENT
               | "std" { "." ( IDENT | "true" | "false" ) }  (* qualified std name *)
               | INT | HEX | BINARY | FLOAT | STRING | CHAR
               | "true" | "false" | "null" | "nil"
               | "(" expression ")"
               | "[" [ expression { "," expression } [ "," ] ] "]"         (* array literal *)
               | "{" [ expression ":" expression { "," expression ":" expression } ] "}"  (* map literal *)
               | "|" [ IDENT { "," IDENT } ] "|" expression   (* lambda *)
               | "new" ( type | "(" type ")" ) ;
```

**Cast rule.** `"(" type ")"` followed by a unary expression is a cast only if

1. the type can only be a type: a primitive type name (`int`, `long`, `byte`,
   `float`, `double`, `bool`, `char`, `string`, `void`, `any`, `int32`,
   `int64`, `uint8`), a name declared by a top-level `struct`, `enum` or
   `type` in the same file, a pointer to one of those (`*int`, `**Node`),
   an array (`[]T`), generic (`array<int>`), optional (`T?`) or function
   type; or
2. the type is a plain, possibly dotted, name (`T`, `pkg.T`) or a pointer
   to one (`*p`), and the token after `)` can only start an operand: an
   identifier, a literal or `(`.

Otherwise it is a parenthesized expression; a union `(a | b)` is always a
bitwise or. So `(a) * 2`, `(a) - 1`, `-(a) + 1`, `(a)[0]`, `(a).b`,
`f((a), 1)`, `(*p).f` and `if (x) { … }` are expressions, while `(int) -1`,
`(*Node)0`,
`(long)(i + 1)`, `(Point) -p` (declared type), `(T) x` and `(T)(x)` are
casts. Consequence of rule 2: calling a parenthesized callee, `(f)(x)`, is
read as a cast of `x` to type `f`; write `f(x)`.

Notes:

- `x++`/`x--` are postfix only; there is no prefix `++`.
- **Prefix `*` and `&` at the start of a line.** A `*`, `&` or `(` that is
  the first token of a line never continues the expression on the previous
  line: it starts a new statement. So `a = b` followed by a line `*p = 1` is
  two statements (not `a = b * p = 1`), and likewise `&g`, `(*p).f = 1`. To
  continue a multiplication, bitwise and, or call on the next line, end the
  previous line with the operator or `(`.
- **[checker]** Pointer operators (`*p`, `&x`, `p[i]`, `p + n`, `p.f`) and
  `sizeof(T)` are typed as described in semantics.md §5b. `sizeof` is an
  ordinary identifier to the parser: `sizeof(T)` is a call whose argument is
  a type name or `*T` written as a dereference.
- Struct literals: the postfix struct literal applies only when the target is
  an identifier or a dotted identifier chain (`pkg.Type`), the `{` is
  followed by `}` or by `IDENT ":"`, and it is not in a statement header. Generic arguments are recognised only when
  the matching `>` is directly followed by `{` (`Box<int>{v: 1}`). No trailing
  comma in struct or map literals.
- Lambdas take untyped parameters and an expression body (`|a, b| a + b`).
  `||` lexes as the logical-or operator, so a zero-parameter lambda `|| e` is a
  syntax error, and `|x| { ... }` parses `{ ... }` as a map literal.
- Explicit type arguments on calls are not supported: `id<int>(1)` parses as
  the comparisons `(id < int) > (1)` **[checker]** and is rejected.
- **[checker]** `await` is only allowed inside `async` functions and only on
  `Promise<T>` values.
- In an interpolated string every character outside `${…}` is kept
  verbatim, including spaces and non-ASCII text.

## Types

```ebnf
type           = single_type { "|" single_type } ;           (* union *)
single_type    = "[" "]" single_type                         (* array, same as array<T> *)
               | "*" ( "(" type ")" | single_type )          (* pointer *)
               | "(" [ single_type { "," single_type } ] ")" [ "->" type ]
                                                             (* function type, or parenthesised type *)
               | ( IDENT | "optional" ) { "." IDENT } [ "<" type_args ">" ] [ "?" ] ;
type_args      = type { "," type } ;                         (* non-empty, no trailing comma *)
```

Notes:

- Built-in type names (`int`, `long`, `byte`, `float`, `double`, `bool`,
  `char`, `string`, `void`, `any`, `array`, `map`, `Promise`, …) are ordinary
  identifiers to the parser; the checker gives them meaning.
- Function-type parameters are `single_type`s, so a union cannot be written
  directly as a parameter type (`(int | string) -> int` is a syntax error); use
  an alias: `type U = int | string` then `(U) -> int`. `(A, B)` and `()`
  without `->` are errors; `(T)` is just `T`.
- `T?` (optional) may follow a named or generic type, once (`int??` is an
  error). `[]int?` is an array of `int?`.
- `>>` closing nested generics is split into two `>` in declarations,
  parameter lists and struct literal type arguments
  (`let a: array<array<int>> = …`, `Box<array<int>>{v: …}`); everywhere else
  it is the shift operator.
- **[checker]** Unknown type names are not always reported directly; they show
  up as assignment or cast mismatches.

## Limits

To keep malformed or adversarial input from crashing or hanging the compiler,
the parser enforces:

- **Nesting depth 1000** for nested expressions (parentheses, brackets,
  braces, lambdas, prefix operators, casts), blocks, `else if` chains and
  types. Each link of an operator or postfix chain (`a + b + …`, `a.b.c`,
  `f(x)(y)`) counts as 1/10 of a level, so chains of up to about 10 000 links
  are accepted. Beyond that: `expression or block nested too deeply`.
- **String interpolation nesting 16.**
- Struct-literal generic argument lookahead of 512 tokens.
- Each of the parser and the checker reports at most 100 diagnostics, then
  `too many errors; stopped after 100`.

## Ambiguities and quirks

- **Parenthesized callee.** By the cast rule, `(f)(x)` and `(T) x` with an
  undeclared plain name `T` are casts (see above).
- **Almost no newline sensitivity.** `var x = 1` followed by a line `++x`
  parses as `var x = 1++` and then the expression statement `x`; `return`
  followed by an expression on the next line returns it. The only exception
  is a line starting with `*`, `&` or `(` (see the notes on expressions).
