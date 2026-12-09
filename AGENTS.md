# AGENTS.md — `copperline`

Go CLI that writes KiCad files from a YAML parts list and routes boards with `Freerouting`.

## Table of Contents

1. [Build & Test](#build--test)
2. [Architecture](#architecture)
3. [Conventions](#conventions)
4. [Known problems](#known-problems)

## Build & Test

`task build test lint fuzz`. Tests use the fake KiCad library in `internal/kicad/testdata/share`, so CI needs no KiCad; only `copperline build` and `board route` run `kicad-cli` and Java.

The Taskfile includes shared task files from a sibling `../tooling` checkout when one exists and falls back to plain Go tooling when it does not:
`go test -race`, then `gofmt`, `golangci-lint` v2 with the public `golangci.yml` CI uses (fetched from `fd1x/.github`) and `govulncheck`, which must be installed. `task fuzz` needs `../tooling`. CI does not use the Taskfile.

## Architecture

- `internal/spec`: the YAML. `Board` fills passives from `copperline.yml` and checks the board before anything is written.
- `internal/kicad`: s-expressions, footprints placed and flipped, footprints drawn from `footprints:` (`drawn.go`) and compared (`diff.go`), schematic, board, the router's DSN and session import, ground fan-out, pad via holes, stitching, neck-down widening, `kicad-cli` and `Freerouting`.
- `internal/easyeda`: EasyEDA component JSON to `.kicad_mod`, and fetching parts and STEP models.
- `internal/lcsc`: MPN lookup by LCSC code, one call at a time with a delay between. `internal/bom`: the Seeed Fusion BOM.

A board build, in order: place footprints; fan out exposed pads (via holes inside, stubs from the package's own ground pins); add `preroutes`; import `<board>.ses`; a via beside every other ground pad;
a ground via within 1.5 mm of every signal via where there is room (`returnVias`); stitching via holes on a 1.6 mm grid; widen neck-downs; write; `kicad-cli` fills zones and checks. The DSN hands the router the fan-out and `preroutes` as fixed wiring.
A class's `via_room` reaches only the router: each of its via holes is routed as a pad that wide, so tracks keep off the space a ground via needs, and the session's via holes are read by place alone and come back as the board's via.
Without it the router packs tracks round each fast via until `returnVias` finds no room.

## Conventions

- **A rebuild must give the same file byte for byte.** Every id comes from `uid(key)`, a hash of the library name, the board name and a key; anything KiCad would give a random id (footprint items, edge lines,
  `Datasheet` and `Description` properties) gets one from us. A new kind of item needs one too, or every `copperline build` churns the user's git diff.
- **Routes live in `<board>.ses` beside the board and are committed.** `board route` is the only command that changes them.
- Strings are escaped as KiCad does (`\\`, `\"`, `\n` only), not with `strconv.Quote`: KiCad reads `\t` as `t`. `FuzzParse` found it.
- Not connected is `~` in YAML and `spec.NC` (`-`) in code; its net is named as KiCad names it (`unconnected-(REF-PIN-PadN)`), or the parity check fails.
- Board nets carry KiCad's `/` prefix; the DSN and session use the bare name.
- The pour net (`pour:`) is routed like any other; the pours, pad via holes and stitching join what the router leaves.
- `build` and `board build` fail when a board has errors, unconnected items or schematic mismatches, after writing it so it can be opened; `build` still builds every board first.
- Net names reach the router quoted but unescaped, so `check()` refuses spaces, quotes, backslashes and brackets in them; a net belongs to one class.
- A ring pad (`ring:`) is a custom pad whose anchor sits on the ring, not at its centre: the anchor is copper and would fill the sound port. `ReadPads` and the router take the ring from its `gr_circle`. It has paste: a microphone's ring is a ground pin and the seal round its port.
- `kicad-cli` exits 0 on a board it cannot load and leaves an old report: `Fill` deletes the report first and fails when none appears.
- `parts mpn` edits the YAML as text at the nodes' positions (`spec.AddMPNs`), never by encoding the tree again, which would drop comments and flow style; it checks the result reads back before writing.
  The board's footprints get the `MPN` field too (KiCad's parity check wants every symbol field there), inserted after the other items get their ids so those keep them.
  Tests point `COPPERLINE_LCSC_URL` at an `httptest` server and never call LCSC.
- `board bom` groups by value, footprint, LCSC code and MPN, the same grouping as `kicad-cli`'s own BOM export, so the two lists have the same lines.

## Known problems

- `Freerouting` may leave connections without a route on a busy board; `board route` says how many. Move parts or add a `preroutes:` entry for the pin it cannot reach, and route again.
- `Freerouting` narrows tracks to 0.09 mm to reach tight pins; `widen` brings them back to `rules.track` where they fit, never under `rules.min_track`.
- Ground islands only show up as unconnected items in the check; `board build` prints the count.
- Fab limits in `.kicad_pro` that the spec does not set are those of the two-layer boards of the usual board makers (JLCPCB, Seeed).
