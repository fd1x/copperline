package kicad

import (
	"fmt"
	"math"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

// coilPoints is a square spiral from the outer end inward, in footprint
// coordinates, and the inner end.
func coilPoints(c spec.Coil) [][2]float64 {
	h0 := c.Outer/2 - c.Width/2
	pts := [][2]float64{{-h0, -h0}}
	for k := range c.Turns {
		h := h0 - float64(k)*c.Pitch
		pts = append(pts, [2]float64{h, -h}, [2]float64{h, h}, [2]float64{-h, h}, [2]float64{-h, -h + c.Pitch}, [2]float64{-h + c.Pitch, -h + c.Pitch})
	}
	return pts
}

// Inductance estimates a square coil by the modified Wheeler formula, in µH.
func Inductance(c spec.Coil) float64 {
	const mu0 = 4 * math.Pi * 1e-7
	dOut := c.Outer / 1000
	dIn := (c.Outer - 2*(float64(c.Turns-1)*c.Pitch+c.Width)) / 1000
	n := float64(c.Turns)
	avg := (dOut + dIn) / 2
	fill := (dOut - dIn) / (dOut + dIn)
	return 2.34 * mu0 * n * n * avg / (1 + 2.75*fill) * 1e6
}

// coilFootprint draws the coil on the top layer with three pads: pad 1 at
// the outer end and again just inside the inner end, where a bottom-layer
// track (a preroute) brings the outer end back in; pad 2 at the inner end.
func coilFootprint(c spec.Coil) string {
	pts := coilPoints(c)
	in := pts[len(pts)-1]
	cross := [2]float64{in[0] + 1.6, in[1] + 1.6}
	var b strings.Builder
	fmt.Fprintf(&b, "(footprint %s\n  (version 20250114)\n  (generator \"copperline\")\n  (layer \"F.Cu\")\n", Quote(c.Name))
	fmt.Fprintf(&b, "  (descr \"Printed square coil: %d turns, %s mm outside, %s mm track, %s mm pitch. About %.2f uH.\")\n", c.Turns, ff(c.Outer), ff(c.Width), ff(c.Pitch), Inductance(c))
	edge := ff(c.Outer/2 + 1.5)
	fmt.Fprintf(&b, "  (property \"Reference\" \"REF**\" (at 0 -%s 0) (layer \"F.Fab\") (effects (font (size 0.8 0.8) (thickness 0.12))))\n", edge)
	fmt.Fprintf(&b, "  (property \"Value\" %s (at 0 %s 0) (layer \"F.Fab\") (effects (font (size 0.8 0.8) (thickness 0.12))))\n", Quote(c.Name), edge)
	b.WriteString("  (attr smd exclude_from_pos_files exclude_from_bom allow_missing_courtyard)\n  (net_tie_pad_groups \"1,2\")\n")
	for i := 0; i+1 < len(pts); i++ {
		fmt.Fprintf(&b, "  (fp_line (start %s %s) (end %s %s) (stroke (width %s) (type solid)) (layer \"F.Cu\"))\n", ff(pts[i][0]), ff(pts[i][1]), ff(pts[i+1][0]), ff(pts[i+1][1]), ff(c.Width))
	}
	pad := func(num string, p [2]float64) {
		fmt.Fprintf(&b, "  (pad %q thru_hole circle (at %s %s) (size 0.7 0.7) (drill 0.3) (layers \"*.Cu\" \"*.Mask\"))\n", num, ff(p[0]), ff(p[1]))
	}
	pad("1", pts[0])
	pad("1", cross)
	pad("2", in)
	b.WriteString("  (embedded_fonts no)\n)\n")
	return b.String()
}

// coilLines is the copper of every coil on the board, for the router to
// keep off.
func (bd *builder) coilLines() []seg {
	var out []seg
	for _, p := range bd.b.Parts() {
		lib, name, _ := strings.Cut(p.Footprint, ":")
		if lib != bd.proj.Library.Name {
			continue
		}
		for _, c := range bd.proj.Coils {
			if c.Name != name {
				continue
			}
			pts := coilPoints(c)
			// Flipped as footprint() flips it: local y mirrored, then rotated.
			layer, flip := "F.Cu", 1.0
			if p.At.Bottom {
				layer, flip = "B.Cu", -1
			}
			for i := 0; i+1 < len(pts); i++ {
				ax, ay := rotate(pts[i][0], flip*pts[i][1], p.At.Rot)
				bx, by := rotate(pts[i+1][0], flip*pts[i+1][1], p.At.Rot)
				out = append(out, seg{p.At.X + ax, p.At.Y + ay, p.At.X + bx, p.At.Y + by, c.Width, layer})
			}
		}
	}
	return out
}
