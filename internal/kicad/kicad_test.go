package kicad

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fd1x/copperline/internal/spec"
)

// demo copies testdata/demo into a temp dir, as building writes beside it.
func demo(t *testing.T) (*spec.Project, *spec.Board, Env) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("testdata/demo")))
	p, err := spec.Load(dir)
	require.NoError(t, err)
	b, err := p.Board("demo")
	require.NoError(t, err)
	share, err := filepath.Abs("testdata/share")
	require.NoError(t, err)
	return p, b, Env{Share: share}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestParseRoundTrips(t *testing.T) {
	src := `(footprint "R" (layer "F.Cu") (pad "1" smd rect (at -0.5 0) (size 0.6 1)) (descr "two\nlines \"quoted\""))`
	n, err := Parse(src)
	require.NoError(t, err)
	assert.Equal(t, "footprint", n.Head())
	assert.Equal(t, "R", n.Text(1))
	pad := n.Find("pad")
	require.NotNil(t, pad)
	assert.InDelta(t, -0.5, pad.Find("at").Num(1), 1e-9)
	assert.Equal(t, "two\nlines \"quoted\"", n.Find("descr").Text(1))

	again, err := Parse(n.String())
	require.NoError(t, err)
	assert.Equal(t, n.String(), again.String())
}

func TestParseRefusesBrokenInput(t *testing.T) {
	for _, s := range []string{"", "(", "(a (b)", "(a) (b)", "(a) x", `("open`, ")", `("x\`, strings.Repeat("(", maxDepth+2)} {
		_, err := Parse(s)
		assert.Error(t, err, "%q", s)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{`(a "b" (c 1 2))`, `(kicad_pcb (net 0 ""))`, `("\n")`, "(", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := Parse(s)
		if err != nil {
			return
		}
		// Whatever parses prints back to something that parses the same.
		again, err := Parse(n.String())
		require.NoError(t, err)
		assert.Equal(t, n.String(), again.String())
	})
}

func TestNumbersRoundToATenthOfAMicron(t *testing.T) {
	assert.Equal(t, "1.2346", ff(1.23456))
	assert.Equal(t, "0", ff(-0.00001))
	assert.Equal(t, "-2.5", ff(-2.5))
}

func TestLibraryWritesTheFoldersOwnFiles(t *testing.T) {
	p, _, _ := demo(t)
	require.NoError(t, Library(p))

	sym := read(t, filepath.Join(p.Dir, "demo.kicad_sym"))
	assert.Contains(t, sym, `(symbol "Conn_2"`)
	assert.NotContains(t, sym, `"Device:R"`, "stock symbols stay in KiCad's library")

	coil := read(t, filepath.Join(p.Dir, "demo.pretty", "Coil_2T_10mm.kicad_mod"))
	assert.Contains(t, coil, "exclude_from_bom")
	assert.Equal(t, 3, strings.Count(coil, "(pad "))

	assert.Contains(t, read(t, filepath.Join(p.Dir, "fp-lib-table")), `${KIPRJMOD}/demo.pretty`)
	assert.Contains(t, read(t, filepath.Join(p.Dir, "sym-lib-table")), `${KIPRJMOD}/demo.kicad_sym`)
	pro := read(t, filepath.Join(p.Dir, "demo.kicad_pro"))
	assert.Contains(t, pro, `"pattern": "/VIN"`)
	assert.Contains(t, pro, `"min_track_width": 0.1`)
}

func TestSchematicLabelsEveryPin(t *testing.T) {
	p, b, env := demo(t)
	require.NoError(t, Schematic(p, b, env))
	sch, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_sch"))
	require.NoError(t, err)

	labels := map[string]int{}
	for _, l := range sch.All("label") {
		labels[l.Text(1)]++
	}
	assert.Equal(t, map[string]int{"VIN": 3, "GND": 2, "SENSE": 2}, labels)
	assert.Len(t, sch.All("no_connect"), 1)
	for _, s := range sch.All("symbol") {
		if s.Find("property").Text(2) == "C2" {
			assert.Equal(t, "yes", s.Find("dnp").Text(1))
		}
	}
}

func TestSchematicNeedsEveryPinsNet(t *testing.T) {
	p, b, env := demo(t)
	delete(b.Groups[0].Parts[1].Pins, "2")
	require.ErrorContains(t, Schematic(p, b, env), "R1: symbol pin 2 has no net")
}

func TestBoardPlacesPartsWithTheirNets(t *testing.T) {
	p, b, env := demo(t)
	dsn := filepath.Join(t.TempDir(), "demo.dsn")
	res, err := Board(p, b, env, dsn)
	require.NoError(t, err)
	assert.False(t, res.Routed)

	pcb, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_pcb"))
	require.NoError(t, err)
	assert.Len(t, pcb.All("footprint"), 5, "four parts and a mounting hole")
	assert.Len(t, pcb.All("zone"), 2, "the pour on both layers")

	for _, fp := range pcb.All("footprint") {
		if fp.Text(1) != "demo:Plug" {
			continue
		}
		assert.Equal(t, "B.Cu", fp.Find("layer").Text(1))
		for _, k := range fp.List {
			if l := k.Find("layer"); l != nil {
				assert.NotContains(t, l.Text(1), "User.", "artwork on User layers is dropped")
			}
		}
		var nets []string
		for _, pad := range fp.All("pad") {
			nets = append(nets, pad.Find("net").Text(2))
		}
		assert.Equal(t, []string{"/VIN", "/GND"}, nets)
	}

	net := map[string]bool{}
	for _, n := range pcb.All("net") {
		net[n.Text(2)] = true
	}
	assert.True(t, net["unconnected-(C2-Pad2)"], "a not-connected pin gets KiCad's own net name")

	// The preroute and its via.
	assert.Len(t, pcb.All("segment"), 1)
	assert.Len(t, pcb.All("via"), 1)

	in := read(t, dsn)
	assert.Contains(t, in, `(net "VIN" (pins`)
	assert.Contains(t, in, `(class Power "VIN"`)
	assert.Contains(t, in, `(type protect)`)
	assert.NotContains(t, in, "unconnected-")
}

func TestBoardImportsTheSessionAndStitchesGround(t *testing.T) {
	p, b, env := demo(t)
	// A route the router might write: VIN from J1 pad 1 to R1, with a neck-down to 0.09 mm.
	ses := `(session demo (routes (resolution um 10) (parser) (network_out
  (net VIN (wire (path F.Cu 900 1040000 -1050000 1100000 -1050000)))
  (net SENSE (via "ViaRoom_2500_um" 1120000 -1080000)))))`
	require.NoError(t, os.WriteFile(SessionPath(p, b), []byte(ses), 0o600))
	res, err := Board(p, b, env, "")
	require.NoError(t, err)
	assert.True(t, res.Routed)
	assert.Equal(t, 2, res.Tracks)
	assert.Positive(t, res.Stitches)
	assert.Equal(t, 2, res.Returns, "SENSE's via and the preroute's each get a ground via beside them")

	pcb, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_pcb"))
	require.NoError(t, err)
	widths := map[string]float64{}
	for _, s := range pcb.All("segment") {
		widths[s.Find("start").Text(1)] = s.Find("width").Num(1)
	}
	assert.InDelta(t, 0.15, widths["104"], 1e-9, "the neck-down is widened back to the track width")
	var signal, ground [][2]float64
	for _, v := range pcb.All("via") {
		assert.InDelta(t, 0.6, v.Find("size").Num(1), 1e-9, "a via routed in a via_room is the board's via")
		at := [2]float64{v.Find("at").Num(1), v.Find("at").Num(2)}
		if v.Find("net").Text(1) == "1" {
			ground = append(ground, at)
		} else {
			signal = append(signal, at)
		}
	}
	require.Len(t, signal, 2)
	for _, v := range signal {
		nearest := math.Inf(1)
		for _, g := range ground {
			nearest = math.Min(nearest, math.Hypot(g[0]-v[0], g[1]-v[1]))
		}
		assert.LessOrEqual(t, nearest, returnReach, v)
	}
}

func TestFourLayersHaveGroundPlanesTheRouterKnows(t *testing.T) {
	p, b, env := demo(t)
	b.Planes = []string{"GND", "GND"}
	dsn := filepath.Join(t.TempDir(), "demo.dsn")
	_, err := Board(p, b, env, dsn)
	require.NoError(t, err)

	pcb, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_pcb"))
	require.NoError(t, err)
	var copper []string
	for _, l := range pcb.Find("layers").List[1:] {
		if strings.HasSuffix(l.Text(1), ".Cu") {
			copper = append(copper, l.Text(0)+" "+l.Text(1))
		}
	}
	assert.Equal(t, []string{"0 F.Cu", "4 In1.Cu", "6 In2.Cu", "2 B.Cu"}, copper)
	zones := map[string]string{}
	for _, z := range pcb.All("zone") {
		if l := z.Find("layer"); l != nil {
			zones[l.Text(1)] = z.Find("net_name").Text(1)
		}
	}
	assert.Equal(t, map[string]string{"F.Cu": "/GND", "In1.Cu": "/GND", "In2.Cu": "/GND", "B.Cu": "/GND"}, zones)

	in := read(t, dsn)
	assert.Contains(t, in, "(layer In1.Cu (type power) (property (index 1)))")
	assert.Contains(t, in, "(layer B.Cu (type signal) (property (index 3)))")
	assert.Contains(t, in, `(plane "GND" (polygon In2.Cu 0`)
	assert.Contains(t, in, "(shape (circle In1.Cu 600))")
}

func TestBoardRefusesASessionWithAnUnknownNet(t *testing.T) {
	p, b, env := demo(t)
	require.NoError(t, os.WriteFile(SessionPath(p, b), []byte(`(session demo (routes (network_out (net NOPE))))`), 0o600))
	_, err := Board(p, b, env, "")
	require.ErrorContains(t, err, "net NOPE is not on the board")
}

func TestBoardIsTheSameWhenBuiltTwice(t *testing.T) {
	p, b, env := demo(t)
	_, err := Board(p, b, env, "")
	require.NoError(t, err)
	first := read(t, filepath.Join(p.Dir, "demo.kicad_pcb"))
	_, err = Board(p, b, env, "")
	require.NoError(t, err)
	assert.Equal(t, first, read(t, filepath.Join(p.Dir, "demo.kicad_pcb")))
}

func TestBoardNeedsEveryPadsNet(t *testing.T) {
	p, b, env := demo(t)
	delete(b.Groups[0].Parts[0].Pins, "2")
	_, err := Board(p, b, env, "")
	require.ErrorContains(t, err, "J1 pad 2 has no net")
}

func TestInductanceOfTheCapsuleCoil(t *testing.T) {
	assert.InDelta(t, 0.74, Inductance(spec.Coil{Turns: 4, Outer: 26, Width: 0.5, Pitch: 1}), 0.01)
}

func TestNcNameMatchesKiCad(t *testing.T) {
	p := spec.Part{Ref: "U4", Symbol: spec.Symbol{Left: []string{"8 INT1"}}}
	assert.Equal(t, "unconnected-(U4-INT1-Pad8)", ncName(p, "8"))
	assert.Equal(t, "unconnected-(U4-Pad3)", ncName(p, "3"))
}

func TestParseDRCSortsBySection(t *testing.T) {
	d := parseDRC([]byte(read(t, "testdata/drc.rpt")), DRC{ByType: map[string]int{}})
	assert.Equal(t, 1, d.Errors)
	assert.Equal(t, 2, d.Warnings)
	assert.Equal(t, 1, d.Unconnected)
	assert.Equal(t, 1, d.Parity)
	assert.Equal(t, 2, d.ByType["silk_over_copper"])
}

func TestCopyFootprintReplacesArtworkAndModel(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "Copy.kicad_mod")
	require.NoError(t, CopyFootprint("testdata/demo/demo.pretty/Plug.kicad_mod", dst, "Copy", "From a vendor", "${M}/copy.wrl"))
	fp, err := ParseFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "Copy", fp.Text(1))
	assert.Equal(t, "From a vendor", fp.Find("descr").Text(1))
	require.Len(t, fp.All("model"), 1)
	assert.Equal(t, "${M}/copy.wrl", fp.Find("model").Text(1))
	assert.NotContains(t, fp.String(), "User.Drawings")
	assert.Error(t, CopyFootprint("testdata/drc.rpt", dst, "x", "", ""))
}

func TestRotateIsClockwiseOnScreen(t *testing.T) {
	x, y := rotate(1, 0, 90)
	assert.InDelta(t, 0, x, 1e-9)
	assert.InDelta(t, -1, y, 1e-9)
}

func TestDistances(t *testing.T) {
	s := seg{0, 0, 2, 0, 0.2, "F.Cu"}
	assert.InDelta(t, 1, distSeg(1, 1, s), 1e-9)
	assert.InDelta(t, 1, distSeg(3, 0, s), 1e-9)
	assert.InDelta(t, 1, segDist(seg{0, 1, 2, 1, 0, ""}, s), 1e-9)
	assert.InDelta(t, 0, distRect(0.5, 0.5, rect{0, 0, 1, 1}), 1e-9)
	assert.InDelta(t, 1, distSegRect(seg{2, 0, 2, 1, 0, ""}, rect{0, 0, 1, 1}), 1e-9)
}

func TestInsideKeepsOutOfRoundedCorners(t *testing.T) {
	_, b, _ := demo(t)
	b.Outline = spec.Outline{Width: 20, Height: 10, Radius: 2}
	bd := &builder{b: b}
	assert.True(t, bd.inside(110, 105, 0.5))
	assert.True(t, bd.inside(100.5, 105, 0.5), "on the margin of a straight edge")
	assert.False(t, bd.inside(100.6, 100.6, 0.5), "inside the corner square, outside the arc")
	assert.True(t, bd.inside(101.2, 101.2, 0.5))
	b.Outline.Radius = 0.5
	assert.True(t, bd.inside(101.2, 101.2, 1.2), "a margin wider than the radius leaves a square corner")
}

func TestBoardsInOneFolderShareNoIds(t *testing.T) {
	p, b, _ := demo(t)
	other := *b
	other.Name = "other"
	assert.NotEqual(t, (&builder{proj: p, b: b}).uid("sheet"), (&builder{proj: p, b: &other}).uid("sheet"))
}

func TestTwoTextsAlikeGetTheirOwnIds(t *testing.T) {
	p, b, env := demo(t)
	b.Texts = append(b.Texts, b.Texts[0])
	_, err := Board(p, b, env, "")
	require.NoError(t, err)
	pcb, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_pcb"))
	require.NoError(t, err)
	texts := pcb.All("gr_text")
	require.Len(t, texts, 2)
	assert.NotEqual(t, texts[0].Find("uuid").Text(1), texts[1].Find("uuid").Text(1))
}

func TestABottomCoilIsKeptOffBCu(t *testing.T) {
	p, b, _ := demo(t)
	b.Groups[0].Parts = append(b.Groups[0].Parts, spec.Part{Ref: "L1", Footprint: "demo:Coil_2T_10mm", At: spec.Placement{Bottom: true, X: 110, Y: 105, Rot: 0}})
	lines := (&builder{proj: p, b: b}).coilLines()
	require.NotEmpty(t, lines)
	for _, s := range lines {
		assert.Equal(t, "B.Cu", s.layer)
	}
	// Mirrored: a point above the centre on top is below it underneath.
	b.Groups[0].Parts[len(b.Groups[0].Parts)-1].At.Bottom = false
	top := (&builder{proj: p, b: b}).coilLines()
	assert.InDelta(t, 105-top[0].y0, lines[0].y0-105, 1e-9)
}

func TestProjectAllowsTheRulesOwnVia(t *testing.T) {
	_, b, _ := demo(t)
	b.Rules.Via = spec.Via{Diameter: 0.4, Drill: 0.2}
	pro, err := projectFile(b)
	require.NoError(t, err)
	assert.Contains(t, string(pro), `"min_via_diameter": 0.4`)
	assert.Contains(t, string(pro), `"min_through_hole_diameter": 0.2`)
}

func TestSegDistFindsCrossingSegments(t *testing.T) {
	// Two long diagonals crossing between any sampled points.
	assert.InDelta(t, 0, segDist(seg{0, 0, 100, 1, 0, ""}, seg{50.25, -10, 50.25, 10, 0, ""}), 1e-9)
	assert.InDelta(t, 1, segDist(seg{0, 0, 10, 0, 0, ""}, seg{0, 1, 10, 1, 0, ""}), 1e-9)
}

func TestQuoteIsKiCads(t *testing.T) {
	assert.Equal(t, "\"a\tb \\\"c\\\" \\\\ \\n\"", Quote("a\tb \"c\" \\ \n"))
}

func TestASlotKeepsTheRouterOffItsWholeLength(t *testing.T) {
	p, b, _ := demo(t)
	bd := &builder{proj: p, b: b}
	pads := []placedPad{
		{ref: "J1", x: 110, y: 105, w: 0.6, h: 0.6, drill: 0.6},
		{ref: "J1", x: 112, y: 105, w: 0.5, h: 2, angle: 90, drill: 0.5},
	}
	out := bd.dsn(pads, nil, nil)
	assert.Contains(t, out, `(keepout "" (circle signal 1000 110000 -105000))`)
	// A 2 × 0.5 slot turned 90° lies along x: a 0.9 mm path 1.5 mm long.
	assert.Contains(t, out, `(keepout "" (path signal 900 111250 -105000 112750 -105000))`)
}

func TestAPasteWindowIsNotAKeepout(t *testing.T) {
	p, b, _ := demo(t)
	bd := &builder{proj: p, b: b}
	pads := []placedPad{
		{ref: "U1", x: 110, y: 105, w: 0.8, h: 0.8},
		{ref: "U1", x: 112, y: 105, w: 0.6, h: 0.6, drill: 0.6, layers: []string{"F.Cu", "B.Cu"}},
	}
	out := bd.dsn(pads, nil, nil)
	assert.NotContains(t, out, "110000 -105000", "an exposed pad's paste window has no copper")
	assert.Contains(t, out, `(keepout "" (circle signal 1000 112000 -105000))`, "a hole still keeps out")
}

func TestAnMPNLeavesTheFootprintsOtherIdsAlone(t *testing.T) {
	p, b, env := demo(t)
	_, err := Board(p, b, env, "")
	require.NoError(t, err)
	before := read(t, filepath.Join(p.Dir, "demo.kicad_pcb"))

	b.Groups[0].Parts[1].MPN = "0402WGF1002TCE"
	_, err = Board(p, b, env, "")
	require.NoError(t, err)
	after := read(t, filepath.Join(p.Dir, "demo.kicad_pcb"))

	pcb, err := Parse(after)
	require.NoError(t, err)
	var mpn []string
	for _, fp := range pcb.All("footprint") {
		for _, prop := range fp.All("property") {
			if prop.Text(1) == "MPN" {
				mpn = append(mpn, prop.Text(2))
			}
		}
	}
	assert.Equal(t, []string{"0402WGF1002TCE"}, mpn, "R1's footprint carries the MPN for KiCad's parity check")

	ids := regexp.MustCompile(`\(uuid "[^"]+"\)`)
	afterIDs := ids.FindAllString(after, -1)
	for _, id := range ids.FindAllString(before, -1) {
		assert.Contains(t, afterIDs, id)
	}
	assert.Len(t, afterIDs, len(ids.FindAllString(before, -1))+1)
}

func TestAFootprintsOwnMPNIsSetNotRepeated(t *testing.T) {
	p, b, env := demo(t)
	plug := filepath.Join(p.Dir, "demo.pretty", "Plug.kicad_mod")
	src := read(t, plug)
	i := strings.Index(src, "(pad ")
	require.Positive(t, i)
	require.NoError(t, os.WriteFile(plug, []byte(src[:i]+`(property "MPN" "OLD" (at 0 0 0) (layer "F.Fab") (hide yes)) `+src[i:]), 0o600))
	b.Groups[0].Parts[0].MPN = "PLUG-2"
	_, err := Board(p, b, env, "")
	require.NoError(t, err)
	pcb, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_pcb"))
	require.NoError(t, err)
	var mpn []string
	for _, fp := range pcb.All("footprint") {
		for _, prop := range fp.All("property") {
			if prop.Text(1) == "MPN" {
				mpn = append(mpn, prop.Text(2))
			}
		}
	}
	assert.Equal(t, []string{"PLUG-2"}, mpn)
}

func TestAClassWithViaRoomRoutesWithAWideVia(t *testing.T) {
	p, b, env := demo(t)
	power := b.Rules.Classes["Power"]
	power.ViaRoom = 2.5
	b.Rules.Classes["Power"] = power
	dsn := filepath.Join(t.TempDir(), "demo.dsn")
	_, err := Board(p, b, env, dsn)
	require.NoError(t, err)

	in := read(t, dsn)
	assert.Contains(t, in, `(via "Via[0-1]_600:300_um" "ViaRoom_2500_um")`, "the board's via stays the default")
	assert.Contains(t, in, `(padstack "ViaRoom_2500_um" (shape (circle F.Cu 2500))`)
	assert.Contains(t, in, `(circuit (use_via "ViaRoom_2500_um"))`)
	assert.Contains(t, in, `(class Default `)
	assert.Regexp(t, `\(class Default [^\n]*\(use_via "Via\[0-1\]_600:300_um"\)`, in)
}
