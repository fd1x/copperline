package kicad

import (
	"fmt"
	"math"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

func (bd *builder) edgeLines() []*N {
	o := bd.b.Outline
	x0, y0, x1, y1, r := origin, origin, origin+o.Width, origin+o.Height, o.Radius
	stroke := L("stroke", L("width", F(0.1)), L("type", A("solid")))
	line := func(ax, ay, bx, by float64) *N {
		return L("gr_line", L("start", F(ax), F(ay)), L("end", F(bx), F(by)), stroke.clone(), L("layer", Q("Edge.Cuts")))
	}
	arc := func(sx, sy, mx, my, ex, ey float64) *N {
		return L("gr_arc", L("start", F(sx), F(sy)), L("mid", F(mx), F(my)), L("end", F(ex), F(ey)), stroke.clone(), L("layer", Q("Edge.Cuts")))
	}
	k := r * (1 - math.Sqrt2/2)
	out := []*N{line(x0+r, y0, x1-r, y0), line(x1, y0+r, x1, y1-r), line(x1-r, y1, x0+r, y1), line(x0, y1-r, x0, y0+r)}
	if r > 0 {
		out = append(out, arc(x1-r, y0, x1-k, y0+k, x1, y0+r), arc(x1, y1-r, x1-k, y1-k, x1-r, y1),
			arc(x0+r, y1, x0+k, y1-k, x0, y1-r), arc(x0, y0+r, x0+k, y0+k, x0+r, y0))
	}
	for i, n := range out {
		n.List = append(n.List, L("uuid", Q(bd.uid(fmt.Sprint("edge", i)))))
	}
	return out
}

// edgePoly is the board edge moved in by inset, as a polygon for zones and
// the router.
func (bd *builder) edgePoly(inset float64) [][2]float64 {
	o := bd.b.Outline
	x0, y0, x1, y1 := origin+inset, origin+inset, origin+o.Width-inset, origin+o.Height-inset
	r := math.Max(o.Radius-inset, 0)
	var pts [][2]float64
	corner := func(cx, cy, a0 float64) {
		for i := range 7 {
			a := (a0 + 15*float64(i)) * math.Pi / 180
			pts = append(pts, [2]float64{cx + r*math.Cos(a), cy - r*math.Sin(a)})
		}
	}
	corner(x1-r, y0+r, 0)
	corner(x0+r, y0+r, 90)
	corner(x0+r, y1-r, 180)
	corner(x1-r, y1-r, 270)
	return pts
}

func (bd *builder) inside(x, y, margin float64) bool {
	o := bd.b.Outline
	if x < origin+margin || y < origin+margin || x > origin+o.Width-margin || y > origin+o.Height-margin {
		return false
	}
	// In a corner square, the point must also be inside the rounded corner.
	r := o.Radius
	cx := math.Max(origin+r, math.Min(x, origin+o.Width-r))
	cy := math.Max(origin+r, math.Min(y, origin+o.Height-r))
	return math.Hypot(x-cx, y-cy) <= math.Max(r-margin, 0)+1e-9
}

func (bd *builder) zone(net, layer string, poly [][2]float64) *N {
	pts := make([]*N, 0, len(poly))
	for _, p := range poly {
		pts = append(pts, L("xy", F(p[0]), F(p[1])))
	}
	return L("zone", L("net", A(bd.nets.id(net))), L("net_name", Q("/"+net)), L("layer", Q(layer)), L("uuid", Q(bd.uid("zone/"+layer))),
		L("hatch", A("edge"), F(0.5)), L("priority", A("0")),
		L("connect_pads", A("yes"), L("clearance", F(math.Max(0.2, bd.b.Rules.Clearance)))), L("min_thickness", F(0.15)), L("filled_areas_thickness", A("no")),
		L("fill", A("yes"), L("thermal_gap", F(0.3)), L("thermal_bridge_width", F(0.3)), L("island_removal_mode", A("0"))),
		L("polygon", L("pts", pts...)))
}

func (bd *builder) keepout(i int, r [4]float64) *N {
	pts := []*N{L("xy", F(r[0]), F(r[1])), L("xy", F(r[2]), F(r[1])), L("xy", F(r[2]), F(r[3])), L("xy", F(r[0]), F(r[3]))}
	return L("zone", L("net", A("0")), L("net_name", Q("")), L("layers", Q("F.Cu"), Q("B.Cu")), L("uuid", Q(bd.uid(fmt.Sprint("keepout/", i)))),
		L("hatch", A("edge"), F(0.5)), L("connect_pads", L("clearance", F(0))), L("min_thickness", F(0.25)),
		L("keepout", L("tracks", A("not_allowed")), L("vias", A("not_allowed")), L("pads", A("allowed")), L("copperpour", A("not_allowed")), L("footprints", A("allowed"))),
		L("fill", L("thermal_gap", F(0.5)), L("thermal_bridge_width", F(0.5))),
		L("polygon", L("pts", pts...)))
}

func (bd *builder) text(i int, t spec.Text) *N {
	font := []*N{L("size", F(t.Size), F(t.Size)), L("thickness", F(t.Size*0.15))}
	if t.Bold {
		font = append(font, L("bold", A("yes")))
	}
	eff := L("effects", L("font", font...))
	if strings.HasPrefix(t.Layer, "B.") {
		eff.List = append(eff.List, L("justify", A("mirror")))
	}
	return L("gr_text", Q(t.Text), L("at", F(t.At[0]), F(t.At[1]), F(t.Rot)), L("layer", Q(t.Layer)), L("uuid", Q(bd.uid(fmt.Sprint("text/", i)))), eff)
}

func (bd *builder) via(x, y float64, net, key string) *N {
	v := bd.b.Rules.Via
	return L("via", L("at", F(x), F(y)), L("size", F(v.Diameter)), L("drill", F(v.Drill)), L("layers", Q("F.Cu"), Q("B.Cu")), L("net", A(bd.nets.id(net))), L("uuid", Q(bd.uid(key))))
}

func (bd *builder) segment(s seg, net, key string) *N {
	return L("segment", L("start", F(s.x0), F(s.y0)), L("end", F(s.x1), F(s.y1)), L("width", F(s.w)), L("layer", Q(s.layer)), L("net", A(bd.nets.id(net))), L("uuid", Q(bd.uid(key))))
}

func (bd *builder) prerouteNodes() []*N {
	var out []*N
	for i, p := range bd.b.Preroutes {
		for j := 0; j+1 < len(p.Points); j++ {
			a, b := p.Points[j], p.Points[j+1]
			out = append(out, bd.segment(seg{a[0], a[1], b[0], b[1], p.Width, p.Layer}, p.Net, fmt.Sprint("pre", i, j)))
		}
		if p.Via {
			e := p.Points[len(p.Points)-1]
			out = append(out, bd.via(e[0], e[1], p.Net, fmt.Sprint("previa", i)))
		}
	}
	return out
}

var boardLayers = [][]string{
	{"0", "F.Cu", "signal"}, {"2", "B.Cu", "signal"}, {"9", "F.Adhes", "user", "F.Adhesive"}, {"11", "B.Adhes", "user", "B.Adhesive"},
	{"13", "F.Paste", "user"}, {"15", "B.Paste", "user"}, {"5", "F.SilkS", "user", "F.Silkscreen"}, {"7", "B.SilkS", "user", "B.Silkscreen"},
	{"1", "F.Mask", "user"}, {"3", "B.Mask", "user"}, {"17", "Dwgs.User", "user", "User.Drawings"}, {"19", "Cmts.User", "user", "User.Comments"},
	{"25", "Edge.Cuts", "user"}, {"27", "Margin", "user"}, {"31", "F.CrtYd", "user", "F.Courtyard"}, {"29", "B.CrtYd", "user", "B.Courtyard"},
	{"35", "F.Fab", "user"}, {"33", "B.Fab", "user"},
}

// placeAll places every footprint and mounting hole.
func (bd *builder) placeAll() ([]*N, []placedPad, error) {
	var fps []*N
	var all []placedPad
	for _, p := range bd.b.Parts() {
		fp, pads, err := bd.footprint(p, p.Ref)
		if err != nil {
			return nil, nil, err
		}
		fps = append(fps, fp)
		all = append(all, pads...)
	}
	for i, h := range bd.b.Holes {
		fp, pads, err := bd.footprint(spec.Part{Footprint: "MountingHole:MountingHole_2.2mm_M2", At: spec.Placement{X: h[0], Y: h[1]}}, fmt.Sprint("hole", i))
		if err != nil {
			return nil, nil, err
		}
		fp.Find("property").List[2] = Q(fmt.Sprintf("H%d", i+1))
		fps = append(fps, fp)
		all = append(all, pads...)
	}
	return fps, all, nil
}

// boardFile is the whole .kicad_pcb, with extra tracks and vias.
func (bd *builder) boardFile(fps, extra []*N) *N {
	b := bd.b
	root := L("kicad_pcb", L("version", A("20241229")), L("generator", Q("pcbnew")), L("generator_version", Q("9.0")),
		L("general", L("thickness", F(1.6)), L("legacy_teardrops", A("no"))), L("paper", Q("A4")),
		L("title_block", L("title", Q(b.Title)), L("rev", Q(b.Rev)), L("date", Q(b.Date))))
	layers := L("layers")
	all := boardLayers[:1]
	// KiCad numbers inner layers 4, 6, …, between F.Cu (0) and B.Cu (2) in the file's order.
	for i := range b.Planes {
		all = append(all[:len(all):len(all)], []string{fmt.Sprint(4 + 2*i), fmt.Sprintf("In%d.Cu", i+1), "power"})
	}
	all = append(all[:len(all):len(all)], boardLayers[1:]...)
	for _, l := range all {
		n := &N{isList: true, List: []*N{A(l[0]), Q(l[1]), A(l[2])}}
		if len(l) > 3 {
			n.List = append(n.List, Q(l[3]))
		}
		layers.List = append(layers.List, n)
	}
	root.List = append(root.List, layers, L("setup", L("pad_to_mask_clearance", F(0)), L("allow_soldermask_bridges_in_footprints", A("no")),
		L("tenting", A("front"), A("back")), L("aux_axis_origin", F(origin), F(origin)), L("grid_origin", F(origin), F(origin))))
	for i, n := range bd.nets.names {
		root.List = append(root.List, L("net", A(fmt.Sprint(i)), Q(n)))
	}
	for _, fp := range fps {
		root.List = append(root.List, fp.clone())
	}
	root.List = append(root.List, bd.edgeLines()...)
	for i, t := range b.Texts {
		root.List = append(root.List, bd.text(i, t))
	}
	if b.Pour != "" {
		poly := bd.edgePoly(0.3)
		root.List = append(root.List, bd.zone(b.Pour, "F.Cu", poly), bd.zone(b.Pour, "B.Cu", poly))
	}
	for i, n := range b.Planes {
		root.List = append(root.List, bd.zone(n, fmt.Sprintf("In%d.Cu", i+1), bd.edgePoly(0.3)))
	}
	for i, k := range b.Keepouts {
		root.List = append(root.List, bd.keepout(i, k))
	}
	root.List = append(root.List, extra...)
	return root
}
