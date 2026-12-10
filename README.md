# mame

A tiny dynamically-typed toy language and compiler that translates source code into GAS (GNU Assembler) x86-64 assembly and standalone native executables.

Supports **Linux**, **Windows**, and **macOS** (x86-64).

## Features

- **Types (16-byte tagged dynamic values)**:
  - 64-bit signed integers (decimal, `0x` hex, `0b` binary, `0o` octal, `_` digit separators, character literals `'A'` / `'\n'`)
  - IEEE 754 `float64` literals (`3.14`) with automatic int→float promotion
  - UTF-8 strings (`"hello\n"`, escapes `\n`, `\t`, `\\`, `\"`) with `+` concatenation and lexicographical comparisons
  - Dynamic arrays/slices (`[1, 2, 3]`, nested arrays, `a[i]`, `a[i] = v`, `a[i] += v`)
- **Operators**:
  - Arithmetic: `+`, `-`, `*`, `/`, `%`, unary `+`, `-`
  - Comparisons: `==`, `!=`, `<`, `<=`, `>`, `>=`
  - Logical (short-circuit): `&&`, `||`, `!`
  - Bitwise: `&`, `|`, `^`, `~`, `<<`, `>>`
  - Compound assignments: `+=`, `-=`, `*=`, `/=`, `%=`, `<<=`, `>>=`, `&=`, `|=`, `^=`
- **Control flow**:
  - `if` / `else if` / `else`
  - `while` and Go-style `for` (`for init; cond; post { ... }`, `for cond { ... }`, `for { ... }`)
  - `break`, `continue`
  - Multiple statements separated by `;` or newlines; `#` line comments
- **User-defined functions**:
  - `func name(a, b) { ... }` with `return` / `return expr`, local stack frames, recursion, and mutual recursion
- **Builtins**:
  - I/O: `print(...)`, `println(...)` (0 or more args), `readline()`, `read_file(path)`, `write_file(path, content)`
  - Conversions & length: `int(x)`, `float(x)`, `str(x)`, `len(s_or_arr)`
  - Math: `abs(x)`, `min(a, b)`, `max(a, b)`, `sqrt(x)`, `floor(x)`, `ceil(x)`
  - Strings: `substr(s, start[, len])`, `index(s, sub)`, `byte(s, i)`, `chr(n)`
  - Arrays: `array(n)`, `push(a, v)`, `pop(a)`
  - CLI & misc: `arg(N)` (1-indexed), `narg()`, `rand()` (non-negative 63-bit random int), `panic(msg)`
- **Compiler & runtime**:
  - Line and column numbers on lex/parse/compile errors (`line:col: message`)
  - Constant folding, dead-branch elimination, and static type tracking to elide runtime tag dispatch
  - 16-byte-aligned heap with freelist reuse and dynamic OS chunk growth (`mmap` on Linux/macOS, `VirtualAlloc` on Windows)
  - Built-in AST interpreter (`mame eval`) matching compiled output

## Requirements

- Go (to build the compiler)
- Linux / Windows: GNU `as` and GNU `ld` (Windows links `-lkernel32 -lshell32 -ladvapi32`)
- macOS: `clang` (Xcode Command Line Tools)

## Building

```sh
go build ./cmd/mame
```

## Usage

```
mame asm     [-target os] [-e expr] [file]
mame compile [-o out] [-e expr] [file]
mame run     [-e expr] [file] [args...]
mame eval    [-e expr] [file] [args...]
mame version
```

- A `file` argument is the default source. Use `-e expr` to pass source inline instead.
- `asm`: prints generated assembly to stdout (use `-target linux|windows|darwin` to inspect cross-target output)
- `compile`: assembles and links into a standalone executable (default output: `a.out` / `a.exe`)
- `run`: compiles to a temp executable and runs it immediately
- `eval`: evaluates in-process via the built-in interpreter (no asm pipeline)

### Quick start

```sh
./mame run -e 'println(3*4+5)'
# 17

./mame run -e 'func fib(n) { if n <= 1 { return n }; return fib(n-1) + fib(n-2) }; println(fib(10))'
# 55

./mame run -e 'a = []; for i = 1; i <= 5; i += 1 { push(a, i * i) }; println(a)'
# [1, 4, 9, 16, 25]

./mame run -e 'println("hello " + arg(1))' mame
# hello mame
```

### Compile to a standalone executable

```sh
./mame compile -o hello -e 'println("Hello")'
./hello
# Hello
```

## How it works

1. Lexes the input into tokens with 1-based line/column positions (`lexer.go`)
2. Parses tokens into an AST (`ast.go`)
3. Optimizes the AST via constant folding, dead-branch elimination, and per-scope static type inference (`optimize.go`)
4. Emits x86-64 assembly using a 16-byte tagged-slot stack machine and platform-specific runtime helpers (`codegen.go`), or evaluates directly via the interpreter (`compiler.go`)
5. Assembles and links into a standalone native executable (`cmd/mame/main.go`)
