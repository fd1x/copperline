package kicad

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

const (
	fabWidth  = 0.1
	silkWidth = 0.12
	crtWidth  = 0.05
	silkOut   = 0.1  // silk outline outside the body
	silkGap   = 0.2  // silk to pad copper
	crtMargin = 0.25 // courtyard around body and pads
)

// drawnFootprint writes a footprint described in copperline.yml.
func drawnFootprint(f spec.Footprint, models string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "(footprint %s\n  (version 20250114)\n  (generator \"copperline\")\n  (layer \"F.Cu\")\n", Quote(f.Name))
	fmt.Fprintf(&b, "  (descr %s)\n", Quote(f.Descr))
	crt := courtyard(f)
	font := "(effects (font (size 0.8 0.8) (thickness 0.12)))"
	fmt.Fprintf(&b, "  (property \"Reference\" \"REF**\" (at 0 %s 0) (layer \"F.Fab\") %s)\n", ff(crt.y0-0.6), font)
	fmt.Fprintf(&b, "  (property \"Value\" %s (at 0 %s 0) (layer \"F.Fab\") %s)\n", Quote(f.Name), ff(crt.y1+0.6), font)
	if f.IsSMD() {
		b.WriteString("  (attr smd)\n")
	} else {
		b.WriteString("  (attr through_hole)\n")
	}
	bw, bh := f.Body[0]/2, f.Body[1]/2
	rectLine := func(r rect, layer string, w float64) {
		fmt.Fprintf(&b, "  (fp_rect (start %s %s) (end %s %s) (stroke (width %s) (type solid)) (fill no) (layer %q))\n", ff(r.x0), ff(r.y0), ff(r.x1), ff(r.y1), ff(w), layer)
	}
	rectLine(rect{-bw, -bh, bw, bh}, "F.Fab", fabWidth)
	for _, s := range silk(f) {
		fmt.Fprintf(&b, "  (fp_line (start %s %s) (end %s %s) (stroke (width %s) (type solid)) (layer \"F.SilkS\"))\n", ff(s.x0), ff(s.y0), ff(s.x1), ff(s.y1), ff(silkWidth))
	}
	if f.Pin1 != nil {
		for _, l := range []string{"F.SilkS", "F.Fab"} {
			fmt.Fprintf(&b, "  (fp_circle (center %s %s) (end %s %s) (stroke (width 0.1) (type solid)) (fill yes) (layer %q))\n", ff(f.Pin1[0]), ff(f.Pin1[1]), ff(f.Pin1[0]+0.1), ff(f.Pin1[1]), l)
		}
	}
	rectLine(crt, "F.CrtYd", crtWidth)
	for _, p := range f.Pads {
		b.WriteString("  " + padExpr(p) + "\n")
	}
	for _, h := range f.Holes {
		shape, drill := "circle", ff(h.Drill.W)
		if h.Drill.W != h.Drill.H {
			shape, drill = "oval", "oval "+ff(h.Drill.W)+" "+ff(h.Drill.H)
		}
		fmt.Fprintf(&b, "  (pad \"\" np_thru_hole %s (at %s %s) (size %s %s) (drill %s) (layers \"*.Cu\" \"*.Mask\"))\n", shape, ff(h.At[0]), ff(h.At[1]), ff(h.Drill.W), ff(h.Drill.H), drill)
	}
	if m := f.Model; m != nil {
		path := m.File
		if models != "" {
			path = models + "/" + m.File
		}
		fmt.Fprintf(&b, "  (model %s (offset (xyz %s %s %s)) (scale (xyz 1 1 1)) (rotate (xyz %s %s %s)))\n",
			Quote(path), ff(m.Offset[0]), ff(m.Offset[1]), ff(m.Offset[2]), ff(m.Rot[0]), ff(m.Rot[1]), ff(m.Rot[2]))
	}
	b.WriteString("  (embedded_fonts no)\n)\n")
	return b.String()
}

func padExpr(p spec.Pad) string {
	x, y := p.At[0], p.At[1]
	mask := ""
	if p.MaskMargin != 0 {
		mask = " (solder_mask_margin " + ff(p.MaskMargin) + ")"
	}
	if r := p.Ring; r != nil {
		// The anchor is copper too, so it sits on the ring rather than filling the port.
		w, mid := (r.Outer-r.Inner)/2, (r.Outer+r.Inner)/4
		// The pad's angle turns the circle about the anchor, so the anchor turns about the centre with it.
		ox, oy := rotate(mid, 0, p.Rot)
		at := ff(x+ox) + " " + ff(y+oy)
		if p.Rot != 0 {
			at += " " + ff(p.Rot)
		}
		layers := `"F.Cu" "F.Mask"`
		if p.HasPaste() {
			layers = `"F.Cu" "F.Paste" "F.Mask"`
		}
		return fmt.Sprintf("(pad %s smd custom (at %s) (size %s %s) (layers %s)%s (options (clearance outline) (anchor circle)) (primitives (gr_circle (center %s 0) (end 0 0) (width %s) (fill no))))",
			Quote(p.Num), at, ff(w), ff(w), layers, mask, ff(-mid), ff(w))
	}
	at := ff(x) + " " + ff(y)
	if p.Rot != 0 {
		at += " " + ff(p.Rot)
	}
	extra := mask
	if p.Shape == "roundrect" {
		extra += fmt.Sprintf(" (roundrect_rratio %s)", ff(math.Min(0.25, 0.25/math.Min(p.Size[0], p.Size[1]))))
	}
	if d := p.Drill; d != nil {
		drill := ff(d.W)
		if d.W != d.H {
			drill = "oval " + ff(d.W) + " " + ff(d.H)
		}
		return fmt.Sprintf("(pad %s thru_hole %s (at %s) (size %s %s) (drill %s) (layers \"*.Cu\" \"*.Mask\")%s)", Quote(p.Num), p.Shape, at, ff(p.Size[0]), ff(p.Size[1]), drill, extra)
	}
	layers := `"F.Cu" "F.Mask"`
	if p.HasPaste() {
		layers = `"F.Cu" "F.Paste" "F.Mask"`
	}
	return fmt.Sprintf("(pad %s smd %s (at %s) (size %s %s) (layers %s)%s)", Quote(p.Num), p.Shape, at, ff(p.Size[0]), ff(p.Size[1]), layers, extra)
}

// copper is every pad's and hole's bounding box.
func copper(f spec.Footprint) []rect {
	var out []rect
	for _, p := range f.Pads {
		hw, hh := p.Extent()
		out = append(out, rect{p.At[0] - hw, p.At[1] - hh, p.At[0] + hw, p.At[1] + hh})
	}
	for _, h := range f.Holes {
		out = append(out, rect{h.At[0] - h.Drill.W/2, h.At[1] - h.Drill.H/2, h.At[0] + h.Drill.W/2, h.At[1] + h.Drill.H/2})
	}
	return out
}

// courtyard is body and pads plus the margin, rounded outward to 0.01 mm.
func courtyard(f spec.Footprint) rect {
	r := rect{-f.Body[0] / 2, -f.Body[1] / 2, f.Body[0] / 2, f.Body[1] / 2}
	for _, c := range copper(f) {
		r = rect{math.Min(r.x0, c.x0), math.Min(r.y0, c.y0), math.Max(r.x1, c.x1), math.Max(r.y1, c.y1)}
	}
	down := func(v float64) float64 { return math.Floor(v*100+1e-6) / 100 }
	up := func(v float64) float64 { return math.Ceil(v*100-1e-6) / 100 }
	return rect{down(r.x0 - crtMargin), down(r.y0 - crtMargin), up(r.x1 + crtMargin), up(r.y1 + crtMargin)}
}

// silk is the body outline just outside the body, broken where it would
// come too close to a pad or hole.
func silk(f spec.Footprint) []seg {
	hw, hh := f.Body[0]/2+silkOut, f.Body[1]/2+silkOut
	keep := silkGap + silkWidth/2
	var blocks []rect
	for _, c := range copper(f) {
		blocks = append(blocks, rect{c.x0 - keep, c.y0 - keep, c.x1 + keep, c.y1 + keep})
	}
	var out []seg
	// Each edge as a fixed coordinate and a span along x (horizontal) or y.
	for _, e := range []struct {
		horiz      bool
		at, lo, hi float64
	}{{true, -hh, -hw, hw}, {true, hh, -hw, hw}, {false, -hw, -hh, hh}, {false, hw, -hh, hh}} {
		var cuts [][2]float64
		for _, r := range blocks {
			a0, a1, p0, p1 := r.x0, r.x1, r.y0, r.y1
			if !e.horiz {
				a0, a1, p0, p1 = r.y0, r.y1, r.x0, r.x1
			}
			if e.at > p0 && e.at < p1 {
				cuts = append(cuts, [2]float64{a0, a1})
			}
		}
		sort.Slice(cuts, func(i, j int) bool { return cuts[i][0] < cuts[j][0] })
		from := e.lo
		emit := func(to float64) {
			if to-from < 0.2 {
				return
			}
			if e.horiz {
				out = append(out, seg{from, e.at, to, e.at, silkWidth, "F.SilkS"})
			} else {
				out = append(out, seg{e.at, from, e.at, to, silkWidth, "F.SilkS"})
			}
		}
		for _, c := range cuts {
			if c[0] > from {
				emit(math.Min(c[0], e.hi))
			}
			from = math.Max(from, c[1])
		}
		emit(e.hi)
	}
	return out
}
