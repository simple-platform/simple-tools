# SCL Parser

Line-aware parser for Simple Configuration Language (SCL) written in Elixir.

## Capabilities

- **Line and column tracking:** Every AST node records line and column coordinates.
- **Strict syntax checks:** Enforces comma-separated value lists and valid block nesting.
- **Typed literals:** Parses integers, floats, booleans, atoms, and quoted, unquoted, or triple-backtick strings.
- **Expressions:** Includes `SCLParser.ExpressionParser` for SCL pipelines (`$func() |> $next()`).

## Installation

Add `scl_parser` to `deps` in `mix.exs`:

```elixir
def deps do
  [
    {:scl_parser, "~> 1.0.0"}
  ]
end
```

## Usage

```elixir
{:ok, ast} = SCLParser.parse("key value")
{:ok, expr_ast} = SCLParser.ExpressionParser.parse("$var('foo')")
```

AST tuples use two shapes:

- Key-value: `{{:key, line, col}, {value, line, col}}`
- Block: `{{:block_name, line, col}, {name_param, line, col}, [children...]}`

For command-line JSON output, use [SCL Parser CLI](../../tools/scl_parser_cli/README.md).

## Development

```bash
mix test
mix credo --strict
```

## License

Apache 2.0
