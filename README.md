# `copperline`

> Writes KiCad schematics and two- or four-layer boards from a parts list in YAML, routes them with [`Freerouting`](https://github.com/freerouting/freerouting), and imports footprints from the LCSC/EasyEDA library.

## Table of Contents

<!-- TOC -->
- [`copperline`](#copperline)
  - [Table of Contents](#table-of-contents)
  - [Requirements](#requirements)
    - [Development requirements](#development-requirements)
  - [Usage](#usage)
    - [A hardware folder](#a-hardware-folder)
      - [Footprints drawn from a data sheet](#footprints-drawn-from-a-data-sheet)
    - [Commands](#commands)
    - [Configuration](#configuration)
  - [Notes](#notes)
    - [Licensing](#licensing)
    - [Development](#development)
  - [Author Information](#author-information)
  - [License](#license)
<!-- TOC -->

## Requirements

- KiCad `v10` or [newer](https://www.kicad.org/download/) and its `kicad-cli`, for stock symbols and footprints, filling zones and checks.
- Java `v25` or [newer](https://adoptium.net/), for `Freerouting` 2.x, for `board route` only.
- `Freerouting` `v2.6.0` or [newer](https://github.com/freerouting/freerouting/releases) as a jar, for `board route` only; `task deps-freerouting` downloads the pinned one to `.deps/freerouting.jar`.

### Development requirements

- Task `v3.55.0` or [newer](https://taskfile.dev/docs/installation).
- Go `v1.27.5` or [newer](https://go.dev/dl/), for `task build` and `task test`.
- golangci-lint `v2.16.0` or [newer](https://golangci-lint.run/welcome/install/), for `task lint`.
- govulncheck `v1.11.0` or [newer](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck), for `task lint`.
- markdownlint-cli `v0.50.1` or [newer](https://github.com/igorshubovych/markdownlint-cli), for `task lint`, with `tooling` checked out beside this repository.
- yamllint `v1.38.0` or [newer](https://github.com/adrienverge/yamllint), for `task lint`, with `tooling` checked out beside this repository.
- shellcheck `v0.12.0` or [newer](https://github.com/koalaman/shellcheck#installing), for `task lint`, with `tooling` checked out beside this repository.
- Vale `v3.32.0` or [newer](https://vale.sh/docs/install), for `task lint`, with `tooling` checked out beside this repository.
- pnpm `v12.30.1` or [newer](https://pnpm.io/installation), which installs the JavaScript and CSS linters pinned in `tooling`, for `task lint`, with `tooling` checked out beside this repository.
- Semgrep `v1.189.0` or [newer](https://semgrep.dev/docs/getting-started/quickstart), for `task lint-semgrep`, with `tooling` checked out beside this repository.

## Usage

`internal/kicad/testdata/demo/` is a small complete project (`copperline.yml` plus a board) to copy from.

### A hardware folder

| File | Written by | Holds |
|------|------------|-------|
| `copperline.yml` | You | Library name, 3D model path, passive defaults, coils, footprints, the list of boards |
| `<board>.yml` | You | Outline, holes, rules, silkscreen, `preroutes`, and parts in schematic groups with nets and placement |
| `<board>.ses` | `board route` | The routes. Commit it: `build` then gives the same board every time |
| `<board>.kicad_sch`, `.kicad_pcb`, `.kicad_pro` | `build` | KiCad's files |
| `<library>.kicad_sym`, `<library>.pretty/`, `fp-lib-table`, `sym-lib-table` | `library build`, `footprint` | The folder's own symbols and footprints |

Coordinates are millimetres with the board's top-left corner at (100, 100). A part that gives only a value and two pins (`{ref: R1, value: 10k, pins: [VIN, SENSE], …}`)
takes its symbol, footprint and LCSC number from `passives`. A pin set to `~` is not connected.

A part's `mpn` (and a passives table's `mpn`, by value) is the manufacturer part number: `parts mpn` fills it in from LCSC, the schematic and the board carry it as an `MPN` field,
and `board bom` writes it. An `lcsc` of digits only is a Seeed SKU, which Seeed takes in place of an MPN.

#### Footprints drawn from a data sheet

`footprints:` in `copperline.yml` describes land patterns from a data sheet's dimensions, so they are the folder's own to license. `library build` writes each to `<library>.pretty/<name>.kicad_mod`,
with the body on `F.Fab`, the outline on `F.SilkS` 0.1 mm outside it and broken 0.2 mm short of pads, a pin-1 dot, and a courtyard 0.25 mm around body and pads.
Coordinates are mm, x right, y down, top view, from the package centre (or the data sheet's own origin, said in `descr`).

```yaml
footprints:
  - name: MSM261DDB019
    descr: "MEMSensing MSM261DDB019 PDM microphone, 3.5 × 2.65 mm. Land pattern from its datasheet (v1.3, p. 12)."
    body: [3.5, 2.65]                    # outline, centred on the origin
    smd: true                            # the default; false marks it through-hole
    pads:
      - {num: "1", at: [-1.075, 0.825], size: [0.6, 0.6], shape: roundrect}    # rect (default), roundrect, oval, circle
      - {row: {num: "1", count: 7, at: [-7.62, -8.89], step: [0, 2.54], num_step: 1}, size: [2.0, 1.2]}
      - {num: "MP", at: [3.0, 0], size: [1.6, 1.6], drill: 1.0, shape: circle} # drill: [w, h] is a slot
      - {num: "5", at: [0, 0], ring: {outer: 1.6, inner: 1.0}}                  # copper, paste and mask
      # Also per pad: rot, paste: false, mask_margin.
    holes: [{at: [0, 0], drill: 0.6}]    # not plated
    pin1: [-2.0, 1.2]
    model: {file: "MSM261DDB019.step", offset: [0, 0, 0], rot: [0, 0, 0]}  # under library.models
```

Loading refuses a footprint without a name or a body, a name a coil or another footprint has, a pad without `num`, `at` and a size (or `ring`), a drill as large as its pad, and overlapping pads.
Pad numbers may repeat (`MP`) where the pads are apart.

### Commands

| Command | Does |
|---------|------|
| `copperline build` | Library, then every board's schematic and board; fills zones and prints the check |
| `copperline board route <board>` | Routes from scratch into `<board>.ses`, then builds the board |
| `copperline board build <board>` | Writes the board with its routes, ground via holes, a ground via beside each signal via where there is room, and stitching; `--dsn` also writes the router's input |
| `copperline board bom <board>` | Writes the Seeed Fusion PCBA BOM (`--format seeed`, the default) to standard output or `-o <file>`: parts grouped as `kicad-cli` groups them, without `dnp` and `bom: false` parts |
| `copperline schematic build <board>` | Writes the schematic |
| `copperline library build` | Writes the symbol library, coil and drawn footprints, library tables and `.kicad_pro` files |
| `copperline parts mpn [board…]` | Asks LCSC for the manufacturer part number of every LCSC code without an `mpn` and writes it into the YAML, keeping comments and layout |
| `copperline footprint import <LCSC>` | Converts a part from EasyEDA, `--name`, `--pad old=new`, `--models-dir` for its STEP model |
| `copperline footprint copy <file>` | Copies a vendor's footprint without its User-layer artwork, `--name`, `--descr`, `--model` |
| `copperline footprint diff <old> <new>` | Compares pads by number, NEW turned (8 orientations) and centred to fit OLD; fails on a missing pad, a centre off by more than `--tol` (0.05 mm) or a size off by more than 0.1 mm |

### Configuration

Flags win over `COPPERLINE_*` variables.

| Variable | Default | Flag |
|----------|---------|------|
| `COPPERLINE_DIR` | `.` | `--dir` |
| `COPPERLINE_KICAD_SHARE` | `/Applications/KiCad/KiCad.app/Contents/SharedSupport` | |
| `COPPERLINE_KICAD_CLI` | `kicad-cli` | |
| `COPPERLINE_JAVA` | `java` | |
| `COPPERLINE_FREEROUTING_JAR` | | `--freerouting` |
| `COPPERLINE_FREEROUTING_PASSES` | `40` | `--passes` |
| `COPPERLINE_MODELS_DIR` | | `--models-dir` |
| `COPPERLINE_LCSC_URL` | `https://wmsc.lcsc.com` | `--lcsc-url` |
| `COPPERLINE_LCSC_DELAY` | `500ms` | |

## Notes

### Licensing

Footprints from EasyEDA carry the attribution its licence asks for: © [JLCEDA](https://lceda.cn/) / [EasyEDA](https://easyeda.com).

### Development

`task build`, `task test`, `task lint`, and `task fuzz` (with `../tooling` beside the checkout). `task install` puts `copperline` in `GOBIN`.

You need Go 1.27 or later and [Task](https://taskfile.dev). `task lint` runs `gofmt`, [`golangci-lint`](https://golangci-lint.run/welcome/install/) with the config CI uses, `govulncheck`, which must be installed, and, with `../tooling` beside the checkout, markdownlint, yamllint, shellcheck, Vale, ESLint and stylelint.

## Author Information

This repository is maintained by the contributors listed on [GitHub](https://github.com/fd1x/copperline/graphs/contributors).

## License

Licensed under the Apache License, Version 2.0 (the "License").

You may obtain a copy of the License at [apache.org/licenses/LICENSE-2.0](https://www.apache.org/licenses/LICENSE-2.0).

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an _"AS IS"_ basis, without WARRANTIES or conditions of any kind, either express or implied.

See the [License](LICENSE) for the specific language governing permissions and limitations under the License.

<!-- fd1x README format v1.6 -->
