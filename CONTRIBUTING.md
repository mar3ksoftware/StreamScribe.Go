# Contributing

Thanks for your interest in StreamScribe for Go. The wire format is frozen
and shared with the other ports (see the
[WIRE-SPEC](https://github.com/mar3ksoftware/StreamScribe/blob/master/docs/WIRE-SPEC.md)
in the .NET repo) — if a change would alter any golden vector in
`testdata/golden/`, it is a protocol change and belongs in the .NET repo
first, with new vectors blessing it here.

## Development setup

Requires Go 1.21 or newer. The library has zero required dependencies.

```sh
make fmt     # gofmt -w .
make vet     # go vet ./...
make test    # go test ./...
make race    # go test -race ./...
make check   # fmt + vet + test
```

`make lint` runs golangci-lint if you have it installed (optional).

## Standards

- `gofmt`-clean code; tabs for indentation (see `.editorconfig`).
- Every exported identifier (package, type, func, method, var, const) has a
  doc comment starting with its name — the same rule the .NET repo applies
  to its XML docs. The godoc examples in `example_test.go` must keep passing.
- Errors are returned, never swallowed; sentinel-style typed errors
  (`*ScribeError`, `*ScribeTruncatedInputError`, …) carry .NET-matching messages.
- New wire behavior needs golden-vector coverage: decode + byte-identical
  re-encode, cross-checked against the schema API or the .NET output.
- Keep the exported surface documented in the README's API summary and
  parity table when it changes, and note user-visible changes in
  `CHANGELOG.md`.
