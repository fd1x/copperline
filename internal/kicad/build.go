// Package kicad writes KiCad schematics, boards and libraries from a spec,
// and runs Freerouting and kicad-cli on them.
package kicad

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

// Library writes the folder's own files: <library>.kicad_sym with every box
// symbol, a footprint per coil and per drawn footprint, both library tables
// and each board's .kicad_pro.
func Library(p *spec.Project) error {
	var boards []*spec.Board
	for _, name := range p.Boards {
		b, err := p.Board(name)
		if err != nil {
			return err
		}
		boards = append(boards, b)
	}
	lib := p.Library.Name
	if err := os.MkdirAll(filepath.Join(p.Dir, lib+".pretty"), 0o755); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(p.Dir, lib+".kicad_sym"), symbolLib(lib, boards)); err != nil {
		return err
	}
	fp, sym := libTables(lib)
	files := map[string]string{"fp-lib-table": fp, "sym-lib-table": sym}
	for _, c := range p.Coils {
		files[filepath.Join(lib+".pretty", c.Name+".kicad_mod")] = coilFootprint(c)
	}
	for _, f := range p.Footprints {
		files[filepath.Join(lib+".pretty", f.Name+".kicad_mod")] = drawnFootprint(f, p.Library.Models)
	}
	for _, b := range boards {
		pro, err := projectFile(b)
		if err != nil {
			return err
		}
		files[b.Name+".kicad_pro"] = string(pro)
	}
	for name, s := range files {
		if err := WriteText(filepath.Join(p.Dir, name), s); err != nil {
			return err
		}
	}
	return nil
}

// Schematic writes <board>.kicad_sch.
func Schematic(p *spec.Project, b *spec.Board, env Env) error {
	n, err := newBuilder(p, b, env).schematic()
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(p.Dir, b.Name+".kicad_sch"), n)
}

// Result counts what a board build added beside the parts.
type Result struct {
	Routed   bool // a session was imported
	Tracks   int  // tracks and vias from the session
	PadVias  int  // ground vias beside pads
	Stitches int  // stitching vias
	Returns  int  // ground vias beside signal vias
}

// SessionPath is where a board's routes are kept: beside it, so a rebuild
// gives the same board.
func SessionPath(p *spec.Project, b *spec.Board) string {
	return filepath.Join(p.Dir, b.Name+".ses")
}

// Board writes <board>.kicad_pcb, routed from <board>.ses when there is one,
// and the router's input to dsnPath. Zones are left unfilled: Fill fills them.
func Board(p *spec.Project, b *spec.Board, env Env, dsnPath string) (Result, error) {
	bd := newBuilder(p, b, env)
	var res Result
	fps, pads, err := bd.placeAll()
	if err != nil {
		return res, err
	}
	gs, gv := bd.fanout(pads)
	extra := bd.prerouteNodes()
	ses := SessionPath(p, b)
	if _, err := os.Stat(ses); err == nil {
		routed, serr := bd.session(ses)
		if serr != nil {
			return res, serr
		}
		res.Routed, res.Tracks = true, len(routed)
		extra = append(extra, routed...)
		if b.Pour != "" {
			skip := map[int]bool{}
			for i, pd := range pads {
				for _, s := range gs {
					if s.x0 == pd.x && s.y0 == pd.y {
						skip[i] = true
					}
				}
			}
			pv := bd.padVias(pads, extra, gv, skip)
			extra = append(extra, pv...)
			rv := bd.returnVias(pads, extra, gv)
			extra = append(extra, rv...)
			st := bd.stitch(pads, extra, gv)
			extra = append(extra, st...)
			res.PadVias, res.Returns, res.Stitches = len(pv)/2, len(rv), len(st)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	extra = append(extra, bd.fanoutNodes(gs, gv)...)
	bd.widen(extra, pads)
	if err := writeFile(filepath.Join(p.Dir, b.Name+".kicad_pcb"), bd.boardFile(fps, extra)); err != nil {
		return res, err
	}
	if dsnPath != "" {
		if err := WriteText(dsnPath, bd.dsn(pads, gs, gv)); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Tools are the programs copperline runs.
type Tools struct {
	Java        string
	Freerouting string // the jar
	KiCadCLI    string
	Passes      int // Freerouting's optimisation passes
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the user's own tools, from flags or config
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %w\n%s", filepath.Base(name), err, tail(out, 20))
	}
	return out, nil
}

func tail(b []byte, lines int) string {
	ls := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	return strings.Join(ls[max(0, len(ls)-lines):], "\n")
}

var unrouted = regexp.MustCompile(`\((\d+) unrouted and (\d+) violations\)`)

// Route runs Freerouting on dsn and writes ses. It returns how many
// connections it left unrouted.
func (t Tools) Route(ctx context.Context, dsn, ses string) (int, error) {
	if t.Freerouting == "" {
		return 0, errors.New("no Freerouting jar given (--freerouting or COPPERLINE_FREEROUTING_JAR)")
	}
	if err := os.Remove(ses); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	out, err := run(ctx, t.Java, "-jar", t.Freerouting, "-de", dsn, "-do", ses, "-mp", strconv.Itoa(t.Passes))
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(ses); err != nil {
		return 0, fmt.Errorf("freerouting wrote no session: %s", tail(out, 20))
	}
	left := 0
	if m := unrouted.FindAllSubmatch(out, -1); len(m) > 0 {
		left, _ = strconv.Atoi(string(m[len(m)-1][1]))
	}
	return left, nil
}

// DRC is what kicad-cli found.
type DRC struct {
	Errors, Warnings int
	Unconnected      int
	Parity           int
	ByType           map[string]int
	Report           string
}

// Fill fills the board's zones, saves it, and checks it against its rules
// and its schematic.
func (t Tools) Fill(ctx context.Context, pcb, report string) (DRC, error) {
	d := DRC{ByType: map[string]int{}, Report: report}
	if err := os.Remove(report); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return d, err
	}
	// A board kicad-cli cannot load still exits 0 and leaves an old report, hence the removal above and the check below.
	if _, err := run(ctx, t.KiCadCLI, "pcb", "drc", "--severity-all", "--schematic-parity", "--refill-zones", "--save-board", "-o", report, pcb); err != nil {
		return d, err
	}
	f, err := os.ReadFile(report)
	if err != nil {
		return d, fmt.Errorf("kicad-cli wrote no report, so it could not load %s: %w", pcb, err)
	}
	return parseDRC(f, d), nil
}

var drcType = regexp.MustCompile(`^\[(\w+)\]:`)

func parseDRC(report []byte, d DRC) DRC {
	sc := bufio.NewScanner(bytes.NewReader(report))
	section, kind := "", ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "** Found"):
			section = line
		case drcType.MatchString(line):
			kind = drcType.FindStringSubmatch(line)[1]
			d.ByType[kind]++
			switch {
			case strings.Contains(section, "unconnected"):
				d.Unconnected++
			case strings.Contains(section, "arity") || strings.Contains(section, "Footprint"):
				d.Parity++
			}
		case kind != "" && strings.HasSuffix(line, "; error"):
			if !strings.Contains(section, "unconnected") && !strings.Contains(section, "arity") && !strings.Contains(section, "Footprint") {
				d.Errors++
			}
			kind = ""
		case kind != "" && strings.HasSuffix(line, "; warning"):
			if !strings.Contains(section, "unconnected") && !strings.Contains(section, "arity") && !strings.Contains(section, "Footprint") {
				d.Warnings++
			}
			kind = ""
		}
	}
	return d
}
