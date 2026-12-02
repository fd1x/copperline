package kicad

import (
	"fmt"
	"math"
	"sort"
	"strconv"
)

// SizeTol is how far a pad's size may differ before a diff fails: land
// patterns differ a little by design, so this only catches a typo.
const SizeTol = 0.1

// FPPad is a numbered pad: its centre and its width and height after its
// rotation, in footprint mm.
type FPPad struct {
	Num  string
	X, Y float64
	W, H float64
}

// ReadPads reads a .kicad_mod's numbered pads; unnumbered ones (NPTH) are
// skipped. A custom pad drawn as a circle (a ring) counts from its circle.
func ReadPads(path string) ([]FPPad, error) {
	fp, err := ParseFile(path)
	if err != nil {
		return nil, err
	}
	if fp.Head() != "footprint" {
		return nil, fmt.Errorf("%s is not a footprint", path)
	}
	var out []FPPad
	for _, k := range fp.All("pad") {
		if k.Text(1) == "" || k.Text(2) == "np_thru_hole" {
			continue
		}
		at, sz := k.Find("at"), k.Find("size")
		if at == nil || sz == nil {
			return nil, fmt.Errorf("%s: pad %s has no at or size", path, k.Text(1))
		}
		p := FPPad{Num: k.Text(1), X: at.Num(1), Y: at.Num(2), W: sz.Num(1), H: sz.Num(2)}
		if k.Text(3) == "circle" {
			p.H = p.W
		}
		rot := at.Num(3)
		if pr := k.Find("primitives"); k.Text(3) == "custom" && pr != nil {
			if g := pr.Find("gr_circle"); g != nil && g.Find("center") != nil && g.Find("end") != nil {
				c, e := g.Find("center"), g.Find("end")
				dx, dy := rotate(c.Num(1), c.Num(2), rot)
				r := math.Hypot(e.Num(1)-c.Num(1), e.Num(2)-c.Num(2))
				if w := g.Find("width"); w != nil {
					r += w.Num(1) / 2
				}
				p.X, p.Y, p.W, p.H = p.X+dx, p.Y+dy, 2*r, 2*r
				rot = 0
			}
		}
		r := rot * math.Pi / 180
		c, s := math.Abs(math.Cos(r)), math.Abs(math.Sin(r))
		p.W, p.H = p.W*c+p.H*s, p.W*s+p.H*c
		out = append(out, p)
	}
	return out, nil
}

// PadMatch is one pad in both footprints; Old or New is nil when it is
// missing on that side.
type PadMatch struct {
	Num      string
	Old, New *FPPad
	DCentre  float64 // distance between centres
	DSize    float64 // largest difference in width or height
	Bad      bool
}

// Diff is how NEW, turned to fit OLD best, differs from it.
type Diff struct {
	Rot      float64 // degrees, clockwise on screen, applied after mirroring
	Mirrored bool    // x mirrored
	Shift    [2]float64
	Worst    float64 // largest centre error among pads in both
	Pads     []PadMatch
	Failed   int // pads missing, out of place or of the wrong size
}

// ComparePads tries cand in the 8 orientations about the origin, each as is
// and with its pad centroid moved onto OLD's, and keeps the one with the
// fewest failing pads, then the smallest worst-case centre error.
func ComparePads(old, cand []FPPad, tol float64) Diff {
	var best Diff
	first := true
	for _, mirror := range []bool{false, true} {
		for _, rot := range []float64{0, 90, 180, 270} {
			turned := make([]FPPad, len(cand))
			for i, p := range cand {
				x := p.X
				if mirror {
					x = -x
				}
				q := p
				q.X, q.Y = rotate(x, p.Y, rot)
				if rot == 90 || rot == 270 {
					q.W, q.H = p.H, p.W
				}
				turned[i] = q
			}
			for _, centre := range []bool{false, true} {
				var shift [2]float64
				if centre {
					shift = centroidShift(old, turned)
				}
				d := match(old, turned, shift, tol)
				d.Rot, d.Mirrored, d.Shift = rot, mirror, shift
				// Fewest failures first: a symmetric layout ties on centres while its pad sizes still tell the turns apart.
				if first || d.Failed < best.Failed || (d.Failed == best.Failed && d.Worst < best.Worst-1e-9) {
					best, first = d, false
				}
			}
		}
	}
	return best
}

// centroidShift moves the centroid of cand's pads onto old's, over the
// numbers both have.
func centroidShift(old, cand []FPPad) [2]float64 {
	inOld, inNew := map[string]bool{}, map[string]bool{}
	for _, p := range old {
		inOld[p.Num] = true
	}
	for _, p := range cand {
		inNew[p.Num] = true
	}
	mean := func(ps []FPPad, other map[string]bool) (float64, float64, int) {
		var x, y float64
		n := 0
		for _, p := range ps {
			if other[p.Num] {
				x, y, n = x+p.X, y+p.Y, n+1
			}
		}
		if n == 0 {
			return 0, 0, 0
		}
		return x / float64(n), y / float64(n), n
	}
	ox, oy, n := mean(old, inNew)
	nx, ny, _ := mean(cand, inOld)
	if n == 0 {
		return [2]float64{}
	}
	return [2]float64{ox - nx, oy - ny}
}

// match pairs pads by number; a number used on several pads pairs nearest
// first.
func match(old, cand []FPPad, shift [2]float64, tol float64) Diff {
	byNum := func(ps []FPPad, dx, dy float64) map[string][]*FPPad {
		m := map[string][]*FPPad{}
		for _, p := range ps {
			q := p
			q.X, q.Y = q.X+dx, q.Y+dy
			m[p.Num] = append(m[p.Num], &q)
		}
		return m
	}
	o, n := byNum(old, 0, 0), byNum(cand, shift[0], shift[1])
	nums := map[string]bool{}
	for k := range o {
		nums[k] = true
	}
	for k := range n {
		nums[k] = true
	}
	var d Diff
	for num := range nums {
		a, b := append([]*FPPad(nil), o[num]...), append([]*FPPad(nil), n[num]...)
		for len(a) > 0 && len(b) > 0 {
			bi, bj, bd := 0, 0, math.Inf(1)
			for i, p := range a {
				for j, q := range b {
					if dd := math.Hypot(p.X-q.X, p.Y-q.Y); dd < bd {
						bi, bj, bd = i, j, dd
					}
				}
			}
			m := PadMatch{Num: num, Old: a[bi], New: b[bj], DCentre: bd, DSize: math.Max(math.Abs(a[bi].W-b[bj].W), math.Abs(a[bi].H-b[bj].H))}
			m.Bad = m.DCentre > tol || m.DSize > SizeTol
			d.Worst = math.Max(d.Worst, bd)
			d.Pads = append(d.Pads, m)
			a, b = append(a[:bi], a[bi+1:]...), append(b[:bj], b[bj+1:]...)
		}
		for _, p := range a {
			d.Pads = append(d.Pads, PadMatch{Num: num, Old: p, Bad: true})
		}
		for _, q := range b {
			d.Pads = append(d.Pads, PadMatch{Num: num, New: q, Bad: true})
		}
	}
	sort.SliceStable(d.Pads, func(i, j int) bool { return padLess(d.Pads[i], d.Pads[j]) })
	for _, m := range d.Pads {
		if m.Bad {
			d.Failed++
		}
	}
	return d
}

// padLess sorts pad numbers naturally (2 before 10), then by position.
func padLess(a, b PadMatch) bool {
	if a.Num != b.Num {
		an, aerr := strconv.Atoi(a.Num)
		bn, berr := strconv.Atoi(b.Num)
		if aerr == nil && berr == nil {
			return an < bn
		}
		if (aerr == nil) != (berr == nil) {
			return aerr == nil
		}
		return a.Num < b.Num
	}
	pa, pb := a.Old, b.Old
	if pa == nil {
		pa = a.New
	}
	if pb == nil {
		pb = b.New
	}
	if pa.X != pb.X {
		return pa.X < pb.X
	}
	return pa.Y < pb.Y
}
