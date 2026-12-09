package kicad

import (
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

// Freerouting's Specctra files: µm, y up.
func um(v float64) string { return ff(roundTo(v*1000, 1)) }

func (bd *builder) viaName() string {
	v := bd.b.Rules.Via
	return fmt.Sprintf("Via[0-1]_%s:%s_um", um(v.Diameter), um(v.Drill))
}

// classVia is the padstack a class routes with: the board's via, or one as wide as its via_room. Either comes back
// from the router as the board's via, as the session's vias are read by place alone.
func (bd *builder) classVia(c string) string {
	if r := bd.b.Rules.Classes[c].ViaRoom; r > 0 {
		return fmt.Sprintf("ViaRoom_%s_um", um(r))
	}
	return bd.viaName()
}

// vias is every padstack the router may use: the board's via first, which is the default, then each via_room.
func (bd *builder) vias() []string {
	out := []string{bd.viaName()}
	seen := map[string]bool{out[0]: true}
	for _, c := range sortedClasses(bd.b) {
		if v := bd.classVia(c); !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func sortedClasses(b *spec.Board) []string {
	names := make([]string, 0, len(b.Rules.Classes))
	for n := range b.Rules.Classes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// dsn is the router's input. Ground stubs and vias placed beforehand go in
// as fixed wiring, so the router routes the pour net only where they leave
// a pad unreached.
func (bd *builder) dsn(pads []placedPad, gs []seg, gv [][2]float64) string {
	b := bd.b
	var o strings.Builder
	fmt.Fprintf(&o, "(pcb %s\n (parser (string_quote \") (space_in_quoted_tokens on) (host_cad \"copperline\") (host_version \"1\"))\n (resolution um 10)\n (unit um)\n (structure\n", bd.b.Name)
	// Inner layers are planes: the router joins their nets with vias and routes nothing on them.
	for i, l := range b.Copper() {
		kind := "signal"
		if strings.HasPrefix(l, "In") {
			kind = "power"
		}
		fmt.Fprintf(&o, "  (layer %s (type %s) (property (index %d)))\n", l, kind, i)
	}
	o.WriteString("  (boundary (path pcb 0")
	for _, p := range bd.edgePoly(0.35) {
		fmt.Fprintf(&o, " %s %s", um(p[0]), um(-p[1]))
	}
	o.WriteString("))\n")
	for i, n := range b.Planes {
		fmt.Fprintf(&o, "  (plane \"%s\" (polygon In%d.Cu 0", n, i+1)
		for _, p := range bd.edgePoly(0.35) {
			fmt.Fprintf(&o, " %s %s", um(p[0]), um(-p[1]))
		}
		o.WriteString("))\n")
	}
	for _, h := range b.Holes {
		fmt.Fprintf(&o, "  (keepout \"\" (circle signal 3600 %s %s))\n", um(h[0]), um(-h[1]))
	}
	for _, s := range bd.coilLines() {
		fmt.Fprintf(&o, "  (keepout \"\" (path %s %s %s %s %s %s))\n", s.layer, um(s.w+0.3), um(s.x0), um(-s.y0), um(s.x1), um(-s.y1))
	}
	for _, k := range b.Keepouts {
		fmt.Fprintf(&o, "  (keepout \"\" (rect signal %s %s %s %s))\n", um(k[0]), um(-k[3]), um(k[2]), um(-k[1]))
	}
	rule := fmt.Sprintf("(rule (width %s) (clearance %s))", um(b.Rules.Track), um(b.Rules.Clearance))
	quoted := make([]string, 0, 2)
	for _, v := range bd.vias() {
		quoted = append(quoted, strconv.Quote(v))
	}
	fmt.Fprintf(&o, "  (via %s)\n  %s\n )\n (placement\n", strings.Join(quoted, " "), rule)
	byRef := map[string][]int{}
	var refs []string
	for i, p := range pads {
		if p.ref == "" {
			continue
		}
		if _, ok := byRef[p.ref]; !ok {
			refs = append(refs, p.ref)
		}
		byRef[p.ref] = append(byRef[p.ref], i)
	}
	// Every pin is placed at its board position in an image at 0, 0: the
	// router then needs no footprint geometry of its own.
	for _, r := range refs {
		fmt.Fprintf(&o, "  (component IMG_%s (place %s 0 0 front 0))\n", r, r)
	}
	o.WriteString(" )\n (library\n")
	netPins := map[string][]string{}
	var stacks strings.Builder
	for _, r := range refs {
		fmt.Fprintf(&o, "  (image IMG_%s\n", r)
		seen := map[string]int{}
		for _, i := range byRef[r] {
			p := pads[i]
			if p.num == "" && p.drill == 0 && len(p.layers) == 0 {
				// A paste window, as on an exposed pad: no copper, nothing to keep out.
				continue
			}
			if p.num == "" {
				// A hole in a footprint, such as a microphone's port; a slot keeps out its whole length.
				if p.w == p.h {
					fmt.Fprintf(&o, "   (keepout \"\" (circle signal %s %s %s))\n", um(p.w+0.4), um(p.x), um(-p.y))
					continue
				}
				half, wide := math.Abs(p.w-p.h)/2, math.Min(p.w, p.h)
				hx, hy := rotate(half, 0, p.angle)
				if p.h > p.w {
					hx, hy = rotate(0, half, p.angle)
				}
				fmt.Fprintf(&o, "   (keepout \"\" (path signal %s %s %s %s %s))\n", um(wide+0.4), um(p.x-hx), um(hy-p.y), um(p.x+hx), um(-p.y-hy))
				continue
			}
			n := p.num
			seen[p.num]++
			if seen[p.num] > 1 {
				n = fmt.Sprintf("%s@%d", p.num, seen[p.num]-1)
			}
			ps := fmt.Sprintf("PS_%s_%d", r, i)
			fmt.Fprintf(&o, "   (pin %s \"%s\" %s %s)\n", ps, n, um(p.x), um(-p.y))
			fmt.Fprintf(&stacks, "  (padstack %s\n", ps)
			for _, l := range p.layers {
				if p.shape == "circle" {
					fmt.Fprintf(&stacks, "   (shape (circle %s %s))\n", l, um(p.w))
					continue
				}
				fmt.Fprintf(&stacks, "   (shape (polygon %s 0", l)
				for _, q := range p.outline() {
					fmt.Fprintf(&stacks, " %s %s", um(q[0]-p.x), um(-(q[1] - p.y)))
				}
				stacks.WriteString("))\n")
			}
			stacks.WriteString("   (attach off)\n  )\n")
			if p.net != "" && !strings.HasPrefix(p.net, "unconnected-") {
				netPins[p.net] = append(netPins[p.net], fmt.Sprintf("\"%s\"-\"%s\"", r, n))
			}
		}
		o.WriteString("  )\n")
	}
	o.WriteString(stacks.String())
	for _, v := range bd.vias() {
		d := b.Rules.Via.Diameter
		for _, c := range sortedClasses(b) {
			if bd.classVia(c) == v && v != bd.viaName() {
				d = b.Rules.Classes[c].ViaRoom
			}
		}
		fmt.Fprintf(&o, "  (padstack %q", v)
		for _, l := range b.Copper() {
			fmt.Fprintf(&o, " (shape (circle %s %s))", l, um(d))
		}
		o.WriteString(" (attach off))\n")
	}
	o.WriteString(" )\n (network\n")
	names := make([]string, 0, len(netPins))
	for n := range netPins {
		names = append(names, n)
	}
	sort.Strings(names)
	classOf := map[string]string{}
	var classes []string
	for name, c := range b.Rules.Classes {
		classes = append(classes, name)
		for _, n := range c.Nets {
			classOf[n] = name
		}
	}
	sort.Strings(classes)
	members := map[string][]string{}
	for _, n := range names {
		fmt.Fprintf(&o, "  (net \"%s\" (pins %s))\n", n, strings.Join(netPins[n], " "))
		c := classOf[n]
		if c == "" {
			c = "Default"
		}
		members[c] = append(members[c], strconv.Quote(n))
	}
	fmt.Fprintf(&o, "  (class Default %s (circuit (use_via %q)) %s)\n", strings.Join(members["Default"], " "), bd.viaName(), rule)
	for _, c := range classes {
		fmt.Fprintf(&o, "  (class %s %s (circuit (use_via %q)) (rule (width %s) (clearance %s)))\n", c, strings.Join(members[c], " "), bd.classVia(c), um(b.Rules.Classes[c].Track), um(b.Rules.Clearance))
	}
	o.WriteString(" )\n (wiring\n")
	for _, p := range b.Preroutes {
		fmt.Fprintf(&o, "  (wire (path %s %s", p.Layer, um(p.Width))
		for _, q := range p.Points {
			fmt.Fprintf(&o, " %s %s", um(q[0]), um(-q[1]))
		}
		fmt.Fprintf(&o, ") (net \"%s\") (type protect))\n", p.Net)
		if p.Via {
			e := p.Points[len(p.Points)-1]
			fmt.Fprintf(&o, "  (via %q %s %s (net \"%s\") (type protect))\n", bd.viaName(), um(e[0]), um(-e[1]), p.Net)
		}
	}
	for _, v := range gv {
		fmt.Fprintf(&o, "  (via %q %s %s (net \"%s\") (type protect))\n", bd.viaName(), um(v[0]), um(-v[1]), b.Pour)
	}
	for _, s := range gs {
		fmt.Fprintf(&o, "  (wire (path %s %s %s %s %s %s) (net \"%s\") (type protect))\n", s.layer, um(s.w), um(s.x0), um(-s.y0), um(s.x1), um(-s.y1), b.Pour)
	}
	o.WriteString(" )\n)\n")
	return o.String()
}

// session reads Freerouting's .ses into tracks and vias, leaving out the
// fixed wiring dsn handed it.
func (bd *builder) session(path string) ([]*N, error) {
	s, err := ParseFile(path)
	if err != nil {
		return nil, err
	}
	routes := s.Find("routes")
	if routes == nil || routes.Find("network_out") == nil {
		return nil, fmt.Errorf("%s: no routes in it", path)
	}
	res := 10.0
	if r := routes.Find("resolution"); r != nil && r.Num(2) > 0 {
		res = r.Num(2)
	}
	mm := func(n *N) float64 { v, _ := strconv.ParseFloat(n.Atom, 64); return v / res / 1000 }
	fixed := func(n *N) bool { t := n.Find("type"); return t != nil && t.Text(1) == "protect" }
	var out []*N
	i := 0
	for _, net := range routes.Find("network_out").All("net") {
		name := net.Text(1)
		if _, ok := bd.nets.ids[name]; !ok {
			return nil, fmt.Errorf("%s: net %s is not on the board", path, name)
		}
		for _, w := range net.All("wire") {
			p := w.Find("path")
			if fixed(w) || p == nil || len(p.List) < 7 {
				continue
			}
			layer, width := p.Text(1), mm(p.List[2])
			pts := p.List[3:]
			for j := 0; j+3 < len(pts); j += 2 {
				i++
				out = append(out, bd.segment(seg{mm(pts[j]), -mm(pts[j+1]), mm(pts[j+2]), -mm(pts[j+3]), width, layer}, name, fmt.Sprint("seg", i)))
			}
		}
		for _, v := range net.All("via") {
			if fixed(v) || len(v.List) < 4 {
				continue
			}
			i++
			out = append(out, bd.via(mm(v.List[2]), -mm(v.List[3]), name, fmt.Sprint("via", i)))
		}
	}
	return out, nil
}

// tracksAndVias reads segments and vias back out of board nodes.
func tracksAndVias(nodes []*N) ([]seg, [][2]float64) {
	var tracks []seg
	var vias [][2]float64
	for _, n := range nodes {
		switch n.Head() {
		case "segment":
			s, e := n.Find("start"), n.Find("end")
			tracks = append(tracks, seg{s.Num(1), s.Num(2), e.Num(1), e.Num(2), n.Find("width").Num(1), n.Find("layer").Text(1)})
		case "via":
			a := n.Find("at")
			vias = append(vias, [2]float64{a.Num(1), a.Num(2)})
		}
	}
	return tracks, vias
}

// fanout runs before routing: exposed pads get vias into both pours, and
// the package's own ground pins a straight stub onto the exposed pad.
func (bd *builder) fanout(pads []placedPad) ([]seg, [][2]float64) {
	gnd := bd.b.Pour
	if gnd == "" {
		return nil, nil
	}
	r := bd.b.Rules.Via.Diameter / 2
	const clr, stubW = 0.22, 0.2
	var segs []seg
	var vias [][2]float64
	ep := map[string]int{}
	for i, p := range pads {
		// An exposed pad: a large ground pad at the middle of a package of 12 pins or more.
		cx, cy, n := 0.0, 0.0, 0
		for _, q := range pads {
			if q.ref == p.ref {
				cx, cy, n = cx+q.x, cy+q.y, n+1
			}
		}
		if n < 12 || math.Hypot(p.x-cx/float64(n), p.y-cy/float64(n)) > 0.3 {
			continue
		}
		if p.net == gnd && p.w*p.h > 1.5 && p.shape != "circle" {
			if j, ok := ep[p.ref]; !ok || pads[j].w*pads[j].h < p.w*p.h {
				ep[p.ref] = i
			}
		}
	}
	free := func(x, y float64, self int) bool {
		if !bd.inside(x, y, 0.9) {
			return false
		}
		for _, h := range bd.b.Holes {
			if math.Hypot(x-h[0], y-h[1]) < 2.2 {
				return false
			}
		}
		for _, v := range vias {
			if math.Hypot(x-v[0], y-v[1]) < 2*r+clr {
				return false
			}
		}
		for _, k := range bd.b.Keepouts {
			if distRect(x, y, rect{k[0], k[1], k[2], k[3]}) < r+clr {
				return false
			}
		}
		for _, pr := range bd.b.Preroutes {
			if pr.Net == gnd {
				continue
			}
			for k := 0; k+1 < len(pr.Points); k++ {
				s := seg{pr.Points[k][0], pr.Points[k][1], pr.Points[k+1][0], pr.Points[k+1][1], pr.Width, pr.Layer}
				if distSeg(x, y, s) < r+pr.Width/2+clr {
					return false
				}
			}
		}
		for i, q := range pads {
			if i != self && q.net != gnd && distRect(x, y, q.bbox()) < r+clr {
				return false
			}
		}
		return true
	}
	for i, p := range pads {
		j, ok := ep[p.ref]
		if p.net != gnd || p.num == "" || !ok {
			continue
		}
		layer := p.layers[0]
		if j == i {
			b := p.bbox()
			for a := range 3 {
				for c := range 3 {
					x := b.x0 + (b.x1-b.x0)*(float64(a)+0.5)/3
					y := b.y0 + (b.y1-b.y0)*(float64(c)+0.5)/3
					if free(x, y, i) {
						vias = append(vias, [2]float64{x, y})
					}
				}
			}
			continue
		}
		e := pads[j].bbox()
		if distRect(p.x, p.y, e) >= 2.5 {
			continue
		}
		// Straight in, across the gap, onto the exposed pad, from the side the pin is on. A pin past the pad's
		// corner has no straight way in: sideways, its stub would run along the pin row into its neighbour.
		tx, ty := p.x, p.y
		dx, dy := math.Max(e.x0-p.x, p.x-e.x1), math.Max(e.y0-p.y, p.y-e.y1)
		switch {
		case dx > dy && p.y > e.y0 && p.y < e.y1:
			tx = math.Max(e.x0+0.1, math.Min(p.x, e.x1-0.1))
		case dy >= dx && p.x > e.x0 && p.x < e.x1:
			ty = math.Max(e.y0+0.1, math.Min(p.y, e.y1-0.1))
		default:
			continue
		}
		segs = append(segs, seg{p.x, p.y, tx, ty, stubW, layer})
	}
	return segs, vias
}

func (bd *builder) fanoutNodes(segs []seg, vias [][2]float64) []*N {
	var out []*N
	for i, s := range segs {
		out = append(out, bd.segment(s, bd.b.Pour, fmt.Sprint("gseg", i)))
	}
	for i, v := range vias {
		out = append(out, bd.via(v[0], v[1], bd.b.Pour, fmt.Sprint("gvia", i)))
	}
	return out
}

// padVias gives each ground pad its own via after routing, so a pad the
// pour cannot reach still joins the ground on the other side.
func (bd *builder) padVias(pads []placedPad, routed []*N, taken [][2]float64, skip map[int]bool) []*N {
	gnd := bd.b.Pour
	tracks, vias := tracksAndVias(routed)
	vias = append(vias, taken...)
	r := bd.b.Rules.Via.Diameter / 2
	const clr, stubW = 0.16, 0.2
	var out []*N
	for i, p := range pads {
		if p.net != gnd || p.num == "" || skip[i] {
			continue
		}
		layer := p.layers[0]
		pr := p.bbox()
		reach := math.Max(pr.x1-pr.x0, pr.y1-pr.y0) / 2
		done := false
		for _, d := range []float64{0.45, 0.65, 0.9, 1.2, 1.6, 2.1, 2.6, 3.2} {
			for k := 0; k < 24 && !done; k++ {
				a := float64(k) * math.Pi / 12
				x, y := p.x+math.Cos(a)*(reach+d), p.y+math.Sin(a)*(reach+d)
				s := seg{p.x, p.y, x, y, stubW, layer}
				if !bd.padViaFits(i, x, y, s, pads, tracks, vias, r, clr) {
					continue
				}
				vias = append(vias, [2]float64{x, y})
				tracks = append(tracks, s)
				out = append(out, bd.segment(s, gnd, fmt.Sprint("pvseg", i)), bd.via(x, y, gnd, fmt.Sprint("pvvia", i)))
				done = true
			}
		}
		if !done {
			slog.Debug("No room for a ground via beside a pad; the pour has to reach it", "ref", p.ref, "pad", p.num)
		}
	}
	return out
}

func (bd *builder) padViaFits(self int, x, y float64, s seg, pads []placedPad, tracks []seg, vias [][2]float64, r, clr float64) bool {
	if !bd.inside(x, y, 0.9) {
		return false
	}
	for _, h := range bd.b.Holes {
		if math.Hypot(x-h[0], y-h[1]) <= 2.2 {
			return false
		}
	}
	for _, v := range vias {
		if math.Hypot(x-v[0], y-v[1]) < 2*r+clr || distSeg(v[0], v[1], s) < r+s.w/2+clr {
			return false
		}
	}
	for j, q := range pads {
		if j == self || q.net == bd.b.Pour {
			continue
		}
		qr := q.bbox()
		if distRect(x, y, qr) < r+clr || (q.on(s.layer) && distSegRect(s, qr) < s.w/2+clr) {
			return false
		}
	}
	for _, t := range tracks {
		if distSeg(x, y, t) < r+clr+t.w/2 || (t.layer == s.layer && segDist(s, t) < (s.w+t.w)/2+clr) {
			return false
		}
	}
	return true
}

// returnVias puts a ground via beside each signal via that has none within
// returnReach, so the signal's return current changes layer beside it and
// does not loop round to the nearest stitch.
func (bd *builder) returnVias(pads []placedPad, routed []*N, own [][2]float64) []*N {
	tracks, vias := tracksAndVias(routed)
	vias = append(vias, own...)
	gnd := bd.nets.id(bd.b.Pour)
	ground := append([][2]float64{}, own...)
	var signal [][2]float64
	for _, n := range routed {
		if n.Head() != "via" {
			continue
		}
		a := n.Find("at")
		at := [2]float64{a.Num(1), a.Num(2)}
		if n.Find("net").Text(1) == gnd {
			ground = append(ground, at)
		} else {
			signal = append(signal, at)
		}
	}
	r := bd.b.Rules.Via.Diameter / 2
	near := func(x, y float64) bool {
		for _, g := range ground {
			if math.Hypot(x-g[0], y-g[1]) <= returnReach {
				return true
			}
		}
		return false
	}
	var out []*N
	for i, v := range signal {
		if near(v[0], v[1]) {
			continue
		}
		done := false
		for d := 2*r + returnClr; d <= returnReach+1e-9 && !done; d += 0.1 {
			for k := 0; k < 24 && !done; k++ {
				a := float64(k) * math.Pi / 12
				x, y := v[0]+math.Cos(a)*d, v[1]+math.Sin(a)*d
				if !bd.viaFits(x, y, pads, tracks, vias, r) {
					continue
				}
				vias = append(vias, [2]float64{x, y})
				ground = append(ground, [2]float64{x, y})
				out = append(out, bd.via(x, y, bd.b.Pour, fmt.Sprint("return", i)))
				done = true
			}
		}
		if !done {
			slog.Debug("No room for a ground via beside a signal via", "x", v[0], "y", v[1])
		}
	}
	return out
}

const (
	returnReach = 1.5
	// The same gap the stitching vias keep: any closer, and the pours cannot flow round the via to join it.
	returnClr = 0.25
)

// viaFits is whether a lone ground via has room at x, y.
func (bd *builder) viaFits(x, y float64, pads []placedPad, tracks []seg, vias [][2]float64, r float64) bool {
	const clr = returnClr
	if !bd.inside(x, y, 1.2) {
		return false
	}
	for _, h := range bd.b.Holes {
		if math.Hypot(x-h[0], y-h[1]) < 2.4 {
			return false
		}
	}
	for _, v := range vias {
		if math.Hypot(x-v[0], y-v[1]) < 2*r+clr {
			return false
		}
	}
	for _, p := range pads {
		if distRect(x, y, p.bbox()) < r+clr+0.1 {
			return false
		}
	}
	for _, t := range tracks {
		if distSeg(x, y, t) < r+clr+t.w/2 {
			return false
		}
	}
	for _, k := range bd.b.Keepouts {
		if distRect(x, y, rect{k[0], k[1], k[2], k[3]}) < r+clr {
			return false
		}
	}
	for _, c := range bd.coilLines() {
		if distSeg(x, y, c) < r+clr+c.w/2 {
			return false
		}
	}
	return true
}

// stitch joins the two pours with vias on a grid wherever there is room.
func (bd *builder) stitch(pads []placedPad, routed []*N, own [][2]float64) []*N {
	tracks, vias := tracksAndVias(routed)
	vias = append(vias, own...)
	r := bd.b.Rules.Via.Diameter / 2
	const clr, pitch, margin = 0.25, 1.6, 1.2
	ok := func(x, y float64) bool {
		return bd.inside(x, y, margin) && bd.viaFits(x, y, pads, tracks, vias, r)
	}
	var out []*N
	o := bd.b.Outline
	for y := origin + margin; y < origin+o.Height; y += pitch {
		for x := origin + margin; x < origin+o.Width; x += pitch {
			if ok(x, y) {
				vias = append(vias, [2]float64{x, y})
				out = append(out, bd.via(x, y, bd.b.Pour, fmt.Sprint("stitch", x, y)))
			}
		}
	}
	return out
}

// widen takes the router's neck-downs back to the rules' track width, or
// as wide as the copper around them allows; never under min_track.
func (bd *builder) widen(nodes []*N, pads []placedPad) {
	type track struct {
		n   *N
		s   seg
		net string
	}
	var ts []track
	for _, n := range nodes {
		if n.Head() != "segment" {
			continue
		}
		s, e := n.Find("start"), n.Find("end")
		ts = append(ts, track{n, seg{s.Num(1), s.Num(2), e.Num(1), e.Num(2), n.Find("width").Num(1), n.Find("layer").Text(1)}, n.Find("net").Text(1)})
	}
	name := func(id string) string {
		i, err := strconv.Atoi(id)
		if err != nil || i >= len(bd.nets.names) {
			return ""
		}
		return strings.TrimPrefix(bd.nets.names[i], "/")
	}
	want, floor := bd.b.Rules.Track, bd.b.Rules.MinTrack
	clr := bd.b.Rules.Clearance + 0.002
	for i, a := range ts {
		if a.s.w >= want {
			continue
		}
		an := name(a.net)
		best := floor
		for w := want; w > floor+1e-9; w = roundTo(w-0.01, 4) {
			fits := true
			for j, b := range ts {
				if j != i && b.net != a.net && b.s.layer == a.s.layer && segDist(a.s, b.s) < (w+b.s.w)/2+clr {
					fits = false
					break
				}
			}
			for _, p := range pads {
				if !fits {
					break
				}
				if p.net != an && p.on(a.s.layer) && distSegRect(a.s, p.bbox()) < w/2+clr {
					fits = false
				}
			}
			if fits {
				best = w
				break
			}
		}
		if best > a.s.w {
			a.n.Find("width").List[1] = F(best)
			ts[i].s.w = best
		}
	}
}
