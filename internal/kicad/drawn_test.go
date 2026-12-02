package kicad

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fd1x/copperline/internal/spec"
)

// mic writes the demo library and reads back its drawn footprint.
func mic(t *testing.T) (*spec.Project, *N) {
	t.Helper()
	p, _, _ := demo(t)
	require.NoError(t, Library(p))
	fp, err := ParseFile(filepath.Join(p.Dir, "demo.pretty", "Mic.kicad_mod"))
	require.NoError(t, err)
	return p, fp
}

func TestDrawnFootprintPads(t *testing.T) {
	_, fp := mic(t)
	assert.Equal(t, "Mic", fp.Text(1))
	assert.Equal(t, "copperline", fp.Find("generator").Text(1))
	assert.Equal(t, "smd", fp.Find("attr").Text(1))
	pads := map[string]*N{}
	for _, p := range fp.All("pad") {
		pads[p.Text(1)] = p
	}
	require.Len(t, fp.All("pad"), 7, "six pads and the port hole")

	// The row, 1.5 mm apart.
	for num, x := range map[string]string{"1": "-1.5", "2": "0", "3": "1.5"} {
		assert.Equal(t, x, pads[num].Find("at").Text(1), num)
		assert.Equal(t, "-1.2", pads[num].Find("at").Text(2), num)
		assert.Equal(t, "roundrect", pads[num].Text(3))
		assert.Equal(t, []string{"F.Cu", "F.Paste", "F.Mask"}, texts(pads[num].Find("layers")))
	}

	ring := pads["4"]
	assert.Equal(t, "custom", ring.Text(3))
	assert.Equal(t, []string{"F.Cu", "F.Paste", "F.Mask"}, texts(ring.Find("layers")), "a mic's ring is soldered")
	c := ring.Find("primitives").Find("gr_circle")
	require.NotNil(t, c)
	assert.InDelta(t, 0.2, c.Find("width").Num(1), 1e-9, "(outer − inner) / 2")
	// The anchor sits on the ring, and the circle is centred back on the port.
	assert.InDelta(t, 0.5, ring.Find("at").Num(1), 1e-9, "anchor at the ring's middle radius")
	assert.InDelta(t, 0.5, c.Find("end").Num(1)-c.Find("center").Num(1), 1e-9)
	assert.InDelta(t, 0, ring.Find("at").Num(1)+c.Find("center").Num(1), 1e-9)

	mp := pads["MP"]
	assert.Equal(t, "thru_hole", mp.Text(2))
	assert.Equal(t, []string{"oval", "0.9", "0.6"}, texts(mp.Find("drill")))
	assert.Equal(t, []string{"*.Cu", "*.Mask"}, texts(mp.Find("layers")))
	assert.Equal(t, "90", mp.Find("at").Text(3))

	assert.Equal(t, []string{"F.Cu", "F.Mask"}, texts(pads["5"].Find("layers")), "paste: false")
	assert.Equal(t, "0.05", pads["5"].Find("solder_mask_margin").Text(1))
	assert.Equal(t, "np_thru_hole", pads[""].Text(2))

	assert.Equal(t, "${DEMO_MODELS}/Mic.step", fp.Find("model").Text(1))
	assert.Equal(t, []string{"0", "0", "90"}, texts(fp.Find("model").Find("rotate").Find("xyz")))
}

func texts(n *N) []string {
	var out []string
	for _, k := range n.List[1:] {
		out = append(out, k.Atom)
	}
	return out
}

func TestDrawnFootprintArtwork(t *testing.T) {
	_, fp := mic(t)
	layers := map[string][]*N{}
	for _, k := range fp.List {
		if l := k.Find("layer"); l != nil && k.Head() != "property" {
			layers[l.Text(1)] = append(layers[l.Text(1)], k)
		}
	}
	// Body 4 × 3, pads out to x 3.3, ring to y 1.5; plus 0.25.
	crt := layers["F.CrtYd"]
	require.Len(t, crt, 1)
	assert.Equal(t, []string{"-2.25", "-1.75"}, texts(crt[0].Find("start")))
	assert.Equal(t, []string{"3.55", "1.75"}, texts(crt[0].Find("end")))

	assert.Len(t, layers["F.Fab"], 2, "the body and the pin-1 mark")

	// Silk runs 0.1 mm outside the body and stays 0.2 mm off every pad.
	var lines []seg
	for _, k := range layers["F.SilkS"] {
		if k.Head() == "fp_line" {
			s, e := k.Find("start"), k.Find("end")
			lines = append(lines, seg{s.Num(1), s.Num(2), e.Num(1), e.Num(2), silkWidth, "F.SilkS"})
		}
	}
	require.NotEmpty(t, lines)
	assert.Greater(t, len(lines), 4, "the outline is broken around pads")
	var pads []rect
	for _, p := range fp.All("pad") {
		at, sz := p.Find("at"), p.Find("size")
		pads = append(pads, rect{at.Num(1) - sz.Num(1)/2, at.Num(2) - sz.Num(2)/2, at.Num(1) + sz.Num(1)/2, at.Num(2) + sz.Num(2)/2})
	}
	for _, s := range lines {
		for _, r := range pads {
			assert.GreaterOrEqual(t, distSegRect(s, r), silkGap+silkWidth/2-1e-6, "%v near %v", s, r)
		}
	}
	assert.Len(t, layers["F.SilkS"], len(lines)+1, "and the pin-1 dot")
}

func TestABoardPlacesADrawnFootprint(t *testing.T) {
	p, b, env := demo(t)
	require.NoError(t, Library(p))
	b.Groups[0].Parts = append(b.Groups[0].Parts, spec.Part{Ref: "U1", Value: "Mic", Footprint: "demo:Mic",
		Pins: spec.Pins{"1": "VIN", "2": "GND", "3": "SENSE", "4": "GND", "5": spec.NC, "MP": "GND"}, At: spec.Placement{X: 110, Y: 107}})
	_, err := Board(p, b, env, filepath.Join(t.TempDir(), "demo.dsn"))
	require.NoError(t, err)
	pcb, err := ParseFile(filepath.Join(p.Dir, "demo.kicad_pcb"))
	require.NoError(t, err)
	var u1 *N
	for _, fp := range pcb.All("footprint") {
		if fp.Text(1) == "demo:Mic" {
			u1 = fp
		}
	}
	require.NotNil(t, u1)
	nets := map[string]string{}
	for _, pad := range u1.All("pad") {
		if n := pad.Find("net"); n != nil {
			nets[pad.Text(1)] = n.Text(2)
		}
	}
	assert.Equal(t, map[string]string{"1": "/VIN", "2": "/GND", "3": "/SENSE", "4": "/GND", "5": "unconnected-(U1-Pad5)", "MP": "/GND"}, nets)
}

func TestDiffOfAFootprintWithItself(t *testing.T) {
	p, _ := mic(t)
	path := filepath.Join(p.Dir, "demo.pretty", "Mic.kicad_mod")
	pads, err := ReadPads(path)
	require.NoError(t, err)
	require.Len(t, pads, 6, "the hole has no number")
	for _, pd := range pads {
		if pd.Num == "4" {
			assert.InDelta(t, 0, pd.X, 1e-9, "a ring counts from its centre")
			assert.InDelta(t, 1.2, pd.W, 1e-9, "and its outer diameter")
		}
		if pd.Num == "MP" {
			assert.InDelta(t, 1.4, pd.H, 1e-9)
		}
	}
	d := ComparePads(pads, pads, 0.05)
	assert.Zero(t, d.Failed)
	assert.InDelta(t, 0, d.Worst, 1e-9)
	assert.Len(t, d.Pads, 6)
	assert.Equal(t, "1", d.Pads[0].Num)
}

var soic = []FPPad{
	{Num: "1", X: -2.7, Y: -1.905, W: 1.5, H: 0.6}, {Num: "2", X: -2.7, Y: -0.635, W: 1.5, H: 0.6},
	{Num: "3", X: -2.7, Y: 0.635, W: 1.5, H: 0.6}, {Num: "4", X: -2.7, Y: 1.905, W: 1.5, H: 0.6},
	{Num: "5", X: 2.7, Y: 1.905, W: 1.5, H: 0.6}, {Num: "6", X: 2.7, Y: 0.635, W: 1.5, H: 0.6},
	{Num: "7", X: 2.7, Y: -0.635, W: 1.5, H: 0.6}, {Num: "8", X: 2.7, Y: -1.905, W: 1.5, H: 0.6},
}

func TestDiffFindsARotatedAndShiftedCopy(t *testing.T) {
	var turned []FPPad
	for _, p := range soic {
		q := p
		x, y := rotate(p.X, p.Y, -90)
		q.X, q.Y, q.W, q.H = x+1, y+2, p.H, p.W
		turned = append(turned, q)
	}
	d := ComparePads(soic, turned, 0.05)
	assert.Zero(t, d.Failed)
	assert.InDelta(t, 0, d.Worst, 1e-9)
	assert.InDelta(t, 90, d.Rot, 1e-9)
	assert.False(t, d.Mirrored)
}

func TestDiffFailsOnAMovedPad(t *testing.T) {
	moved := append([]FPPad(nil), soic...)
	moved[2].Y += 0.2
	d := ComparePads(soic, moved, 0.05)
	assert.Equal(t, 1, d.Failed)
	for _, m := range d.Pads {
		assert.Equal(t, m.Num == "3", m.Bad, m.Num)
	}
}

func TestDiffFailsOnAMissingPadOrAWrongSize(t *testing.T) {
	d := ComparePads(soic, soic[:7], 0.05)
	assert.Equal(t, 1, d.Failed)
	last := d.Pads[len(d.Pads)-1]
	assert.Equal(t, "8", last.Num)
	assert.Nil(t, last.New)

	wide := append([]FPPad(nil), soic...)
	wide[0].W += 0.15
	assert.Equal(t, 1, ComparePads(soic, wide, 0.05).Failed)
}

func TestReadPadsRefusesWhatIsNotAFootprint(t *testing.T) {
	_, err := ReadPads("testdata/drc.rpt")
	require.Error(t, err)
	path := filepath.Join(t.TempDir(), "x.kicad_mod")
	require.NoError(t, os.WriteFile(path, []byte(`(kicad_pcb)`), 0o600))
	_, err = ReadPads(path)
	require.ErrorContains(t, err, "not a footprint")
}

func TestDiffPrefersTheTurnWhoseSizesFit(t *testing.T) {
	// One pad at the origin: every turn puts it in the same place, so only its size tells them apart.
	one := []FPPad{{Num: "1", W: 2, H: 1}}
	d := ComparePads(one, one, 0.05)
	assert.Zero(t, d.Failed)
	assert.True(t, d.Rot == 0 || d.Rot == 180, "turned %v", d.Rot)
}

func TestATurnedRingStaysOnItsPort(t *testing.T) {
	n, err := Parse(padExpr(spec.Pad{Num: "3", At: &spec.Point{1, 2}, Ring: &spec.Ring{Outer: 1.2, Inner: 0.8}, Rot: 90}))
	require.NoError(t, err)
	at, c := n.Find("at"), n.Find("primitives").Find("gr_circle").Find("center")
	assert.InDelta(t, 90, at.Num(3), 1e-9)
	// The circle's centre, turned with the pad, lands back on the port.
	dx, dy := rotate(c.Num(1), c.Num(2), at.Num(3))
	assert.InDelta(t, 1, at.Num(1)+dx, 1e-9)
	assert.InDelta(t, 2, at.Num(2)+dy, 1e-9)
}
