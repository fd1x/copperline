# `copperline`

Writes KiCad schematics and two-layer boards from a parts list in YAML, routes them with
[`Freerouting`](https://github.com/freerouting/freerouting), and imports footprints from the LCSC/EasyEDA library.

`internal/kicad/testdata/demo/` is a small complete project (`copperline.yml` plus a board) to copy from.

## Table of Contents

1. [Requirements](#requirements)
2. [A hardware folder](#a-hardware-folder)
3. [Commands](#commands)
4. [Configuration](#configuration)
5. [Development](#development)

## Requirements

| Tool | For |
|------|-----|
| KiCad 10 and `kicad-cli` | Stock symbols and footprints, filling zones, checks |
| Java 25 or later | `Freerouting` 2.x, for `board route` only |
| `Freerouting` 2.x jar | `board route` only |

## A hardware folder

| File | Written by | Holds |
|------|------------|-------|
| `copperline.yml` | You | Library name, 3D model path, passive defaults, coils, the list of boards |
| `<board>.yml` | You | Outline, holes, rules, silkscreen, `preroutes`, and parts in schematic groups with nets and placement |
| `<board>.ses` | `board route` | The routes. Commit it: `build` then gives the same board every time |
| `<board>.kicad_sch`, `.kicad_pcb`, `.kicad_pro` | `build` | KiCad's files |
| `<library>.kicad_sym`, `<library>.pretty/`, `fp-lib-table`, `sym-lib-table` | `library build`, `footprint` | The folder's own symbols and footprints |

Coordinates are millimetres with the board's top-left corner at (100, 100). A part that gives only a value and two pins (`{ref: R1, value: 10k, pins: [VIN, SENSE], …}`)
takes its symbol, footprint and LCSC number from `passives`. A pin set to `~` is not connected.

## Commands

| Command | Does |
|---------|------|
| `copperline build` | Library, then every board's schematic and board; fills zones and prints the check |
| `copperline board route <board>` | Routes from scratch into `<board>.ses`, then builds the board |
| `copperline board build <board>` | Writes the board with its routes, ground via holes and stitching; `--dsn` also writes the router's input |
| `copperline schematic build <board>` | Writes the schematic |
| `copperline library build` | Writes the symbol library, coil footprints, library tables and `.kicad_pro` files |
| `copperline footprint import <LCSC>` | Converts a part from EasyEDA, `--name`, `--pad old=new`, `--models-dir` for its STEP model |
| `copperline footprint copy <file>` | Copies a vendor's footprint without its User-layer artwork, `--name`, `--descr`, `--model` |

Footprints from EasyEDA carry the attribution its licence asks for: © [JLCEDA](https://lceda.cn/) / [EasyEDA](https://easyeda.com).

## Configuration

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

## Development

`task build`, `task test`, `task lint`, `task fuzz`. `task install` puts `copperline` in `GOBIN`.
