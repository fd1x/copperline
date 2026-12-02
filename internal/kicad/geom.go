package kicad

import "math"

// The board's top-left corner. KiCad files are easiest to read with the
// board away from the sheet's corner, and every spec coordinate assumes it.
const origin = 100.0

type seg struct {
	x0, y0, x1, y1, w float64
	layer             string
}

type rect struct{ x0, y0, x1, y1 float64 }

// rotate turns a point by deg the way KiCad does: clockwise on screen.
func rotate(x, y, deg float64) (float64, float64) {
	r := deg * math.Pi / 180
	c, s := math.Cos(r), math.Sin(r)
	return x*c + y*s, -x*s + y*c
}

func distSeg(x, y float64, s seg) float64 {
	dx, dy := s.x1-s.x0, s.y1-s.y0
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((x-s.x0)*dx+(y-s.y0)*dy)/l))
	}
	return math.Hypot(x-(s.x0+t*dx), y-(s.y0+t*dy))
}

// segDist is the least distance between two segments: 0 where they cross,
// otherwise from one of the four ends to the other segment.
func segDist(a, b seg) float64 {
	cross := func(ox, oy, px, py, qx, qy float64) float64 { return (px-ox)*(qy-oy) - (py-oy)*(qx-ox) }
	d1 := cross(b.x0, b.y0, b.x1, b.y1, a.x0, a.y0)
	d2 := cross(b.x0, b.y0, b.x1, b.y1, a.x1, a.y1)
	d3 := cross(a.x0, a.y0, a.x1, a.y1, b.x0, b.y0)
	d4 := cross(a.x0, a.y0, a.x1, a.y1, b.x1, b.y1)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return 0
	}
	return min(distSeg(a.x0, a.y0, b), distSeg(a.x1, a.y1, b), distSeg(b.x0, b.y0, a), distSeg(b.x1, b.y1, a))
}

func distRect(x, y float64, r rect) float64 {
	dx := math.Max(math.Max(r.x0-x, 0), x-r.x1)
	dy := math.Max(math.Max(r.y0-y, 0), y-r.y1)
	return math.Hypot(dx, dy)
}

func distSegRect(s seg, r rect) float64 {
	d := math.Inf(1)
	for i := 0; i <= 20; i++ {
		t := float64(i) / 20
		d = math.Min(d, distRect(s.x0+(s.x1-s.x0)*t, s.y0+(s.y1-s.y0)*t, r))
	}
	return d
}

// placedPad is a pad in board coordinates.
type placedPad struct {
	ref, num, net string
	x, y, angle   float64 // centre and absolute angle
	shape         string
	w, h          float64
	layers        []string // copper layers
	drill         float64
	poly          [][2]float64 // custom pads, in pad coordinates before rotation
}

func (p placedPad) on(layer string) bool {
	for _, l := range p.layers {
		if l == layer {
			return true
		}
	}
	return false
}

// outline is the pad's copper in board millimetres.
func (p placedPad) outline() [][2]float64 {
	var local [][2]float64
	switch p.shape {
	case "rect", "roundrect", "trapezoid":
		w, h := p.w/2, p.h/2
		local = [][2]float64{{-w, -h}, {w, -h}, {w, h}, {-w, h}}
	case "oval", "circle":
		w, h := p.w/2, p.h/2
		r := math.Min(w, h)
		cx, cy := w-r, h-r
		for i := range 16 {
			a := float64(i) * math.Pi / 8
			x, y := r*math.Cos(a), r*math.Sin(a)
			x += math.Copysign(cx, x)
			y += math.Copysign(cy, y)
			local = append(local, [2]float64{x, y})
		}
	case "custom":
		local = p.poly
	}
	out := make([][2]float64, 0, len(local))
	for _, q := range local {
		x, y := rotate(q[0], q[1], p.angle)
		out = append(out, [2]float64{p.x + x, p.y + y})
	}
	return out
}

func (p placedPad) bbox() rect {
	poly := p.outline()
	if p.shape == "circle" || len(poly) == 0 {
		return rect{p.x - p.w/2, p.y - p.w/2, p.x + p.w/2, p.y + p.w/2}
	}
	r := rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, q := range poly {
		r.x0, r.y0, r.x1, r.y1 = math.Min(r.x0, q[0]), math.Min(r.y0, q[1]), math.Max(r.x1, q[0]), math.Max(r.y1, q[1])
	}
	return r
}
