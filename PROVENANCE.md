# Provenance

`internal/` is a snapshot of logis's renderer and its dependency closure, imported as-is from
[nerdwave-nick/logis](https://github.com/nerdwave-nick/logis) at commit `9b2f134`
(2026-11-29). Full history stays in logis.

## Path map

| hololith | logis |
|---|---|
| `internal/{render,render/rendertest,gles,egl,scale}` | `internal/{render,render/rendertest,gles,egl,scale}` |
| `internal/{text,ft,fc,ot,shape,bidi,grapheme,linebreak,ucd}` | same paths |
| `internal/{effects,custom,oserr}` | same paths |
| `tests/fonts/` | `tests/fonts/` (pinned test fonts, OFL; `OFL.txt`) |
| `tests/goldens/{text,harness}/` | `tests/goldens/{text,harness}/` |
| `LICENSE` | `LICENSE` (MIT) |

## Changes made in the import

- Import paths: `github.com/nerdwave-nick/logis/internal/` → `github.com/nerdwave-nick/hololith/internal/`.
  No other source edits.
- Three test files were left out because they draw logis's themed panel (they import logis's
  `theme`, `list`, `list/scene` and `input`, which are not part of the renderer):
  `internal/render/crt_compat_test.go`, `internal/render/glitch_compat_test.go`,
  `internal/render/custompass_test.go`. Their coverage of the CRT, glitch and custom passes stays
  in logis.
- `go.mod`: the same `golang.org/x/image` v0.47.0 and `golang.org/x/text` v0.43.0 that logis pins.

## Licences and notices carried along

- `LICENSE` (MIT, logis).
- `internal/bidi/LICENSE.x-text` (golang.org/x/text, from which the bidi algorithm derives).
- `internal/shape/testdata/fonts/LICENSE-{Adwaita,Noto}.txt`; `tests/fonts/OFL.txt`.
- Generated Unicode tables: `internal/ucd` and `internal/grapheme` (`go generate`, see `gen.go`).

## Verified at import

`go build ./...`, `go vet ./...` and `go test ./...` pass on Arch Linux, Intel Arc (Mesa), niri
26.04: 17 packages, 83 GPU tests in `render`/`egl`/`gles` run (none skipped).
