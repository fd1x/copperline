package kicad

import (
	"crypto/sha256"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

// Env is where copperline finds KiCad's own libraries.
type Env struct {
	// Share holds KiCad's stock footprints/ and symbols/.
	Share string
}

// builder writes one board's files.
type builder struct {
	proj  *spec.Project
	b     *spec.Board
	env   Env
	nets  *netTable
	stock map[string]*N
}

func newBuilder(p *spec.Project, b *spec.Board, env Env) *builder {
	return &builder{proj: p, b: b, env: env, nets: newNets(b.Parts()), stock: map[string]*N{}}
}

// uid is stable for a key, so a rebuilt file differs only where it changed;
// the board name keeps two boards' files from sharing ids.
func (bd *builder) uid(key string) string {
	h := sha256.Sum256([]byte(bd.proj.Library.Name + "/" + bd.b.Name + "/" + key))
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func (bd *builder) fpPath(id string) string {
	lib, name, _ := strings.Cut(id, ":")
	if lib == bd.proj.Library.Name {
		return filepath.Join(bd.proj.Dir, lib+".pretty", name+".kicad_mod")
	}
	return filepath.Join(bd.env.Share, "footprints", lib+".pretty", name+".kicad_mod")
}

// strip drops what a placed footprint must not carry over: uuids, and art
// on User layers.
func strip(n *N) {
	var keep []*N
	for _, k := range n.List {
		if k.Head() == "uuid" {
			continue
		}
		if l := k.Find("layer"); l != nil && strings.HasPrefix(l.Text(1), "User.") {
			continue
		}
		strip(k)
		keep = append(keep, k)
	}
	n.List = keep
}

func flipLayer(s string) string {
	switch {
	case strings.HasPrefix(s, "F."):
		return "B." + s[2:]
	case strings.HasPrefix(s, "B."):
		return "F." + s[2:]
	}
	return s
}

// orient mirrors a footprint's items for the bottom side and turns pad and
// text angles absolute, as the board file stores them.
func orient(n *N, parent string, bottom bool, rot float64) {
	h := n.Head()
	switch h {
	case "at", "start", "end", "center", "mid", "xy":
		if bottom && len(n.List) >= 3 {
			n.List[2] = F(-n.Num(2))
		}
		if h == "at" && (parent == "pad" || parent == "property" || parent == "fp_text") {
			a := n.Num(3)
			if bottom {
				a = -a
			}
			a = math.Mod(a+rot+720, 360)
			if len(n.List) >= 4 {
				n.List[3] = F(a)
			} else {
				n.List = append(n.List, F(a))
			}
		}
		return
	case "layer", "layers":
		if bottom {
			for _, k := range n.List[1:] {
				k.Atom = flipLayer(k.Atom)
			}
		}
		return
	case "effects":
		if bottom {
			if j := n.Find("justify"); j != nil {
				j.List = append(j.List, A("mirror"))
			} else {
				n.List = append(n.List, L("justify", A("mirror")))
			}
		}
		return
	}
	for _, k := range n.List {
		if k.isList {
			orient(k, h, bottom, rot)
		}
	}
}

// netTable numbers nets the way KiCad does: connected nets as /NAME in
// order, then the not-connected pins.
type netTable struct {
	ids   map[string]int
	names []string
}

func newNets(ps []spec.Part) *netTable {
	set := map[string]bool{}
	var ncs []string
	for _, p := range ps {
		for num, n := range p.Pins {
			if n != spec.NC {
				set[n] = true
			} else {
				ncs = append(ncs, ncName(p, num))
			}
		}
	}
	t := &netTable{ids: map[string]int{}, names: []string{""}}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.ids[n] = len(t.names)
		t.names = append(t.names, "/"+n)
	}
	sort.Strings(ncs)
	for _, n := range ncs {
		t.ids[n] = len(t.names)
		t.names = append(t.names, n)
	}
	return t
}

func (t *netTable) id(name string) string { return fmt.Sprint(t.ids[name]) }

// ncName is the net KiCad gives a pin marked not connected.
func ncName(p spec.Part, num string) string {
	if name := p.Symbol.PinName(num); name != num {
		return fmt.Sprintf("unconnected-(%s-%s-Pad%s)", p.Ref, name, num)
	}
	return fmt.Sprintf("unconnected-(%s-Pad%s)", p.Ref, num)
}

// Items KiCad gives an id; given one here, a rebuilt board keeps its ids.
var itemHeads = map[string]bool{"property": true, "pad": true, "fp_line": true, "fp_rect": true, "fp_circle": true, "fp_arc": true, "fp_poly": true, "fp_curve": true, "fp_text": true, "fp_text_box": true}

// footprint places a library footprint on the board, with its nets; key
// makes its ids, the reference for a part.
func (bd *builder) footprint(p spec.Part, key string) (*N, []placedPad, error) {
	fp, err := ParseFile(bd.fpPath(p.Footprint))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", p.Ref, err)
	}
	strip(fp)
	if len(fp.List) < 2 {
		return nil, nil, fmt.Errorf("%s: %s is not a footprint", p.Ref, p.Footprint)
	}
	var kids []*N
	for _, k := range fp.List[2:] {
		switch k.Head() {
		case "version", "generator", "generator_version", "layer":
			continue
		case "property":
			switch k.Text(1) {
			case "Reference":
				k.List[2] = Q(p.Ref)
				// Names go on the assembly drawing; silkscreen is for what a person plugs in.
				if l := k.Find("layer"); l != nil {
					l.List[1] = Q("F.Fab")
				}
			case "Value":
				k.List[2] = Q(p.Value)
			case "MPN":
				if p.MPN != "" {
					k.List[2] = Q(p.MPN)
				}
			}
		case "attr":
			if p.Ref == "" {
				k.List = append(k.List, A("board_only"))
			}
			if p.DNP {
				k.List = append(k.List, A("dnp"))
			}
		}
		kids = append(kids, k)
	}
	layer := "F.Cu"
	if p.At.Bottom {
		layer = "B.Cu"
	}
	head := []*N{A("footprint"), Q(p.Footprint), L("layer", Q(layer)), L("uuid", Q(bd.uid(key))), L("at", F(p.At.X), F(p.At.Y), F(p.At.Rot)),
		L("property", Q("LCSC"), Q(p.LCSC), L("at", F(0), F(0), F(0)), L("layer", Q("F.Fab")), L("hide", A("yes")), L("effects", L("font", L("size", F(1), F(1)))))}
	has := map[string]bool{}
	for _, k := range kids {
		if k.Head() == "property" {
			has[k.Text(1)] = true
		}
	}
	for _, name := range []string{"Datasheet", "Description"} {
		if !has[name] {
			head = append(head, L("property", Q(name), Q(""), L("at", F(0), F(0), F(0)), L("layer", Q("F.Fab")), L("hide", A("yes")), L("effects", L("font", L("size", F(1.27), F(1.27))))))
		}
	}
	fp.List = append(head, kids...)
	for i, k := range fp.List {
		if itemHeads[k.Head()] && k.Find("uuid") == nil {
			k.List = append(k.List, L("uuid", Q(bd.uid(fmt.Sprint(key, "/item/", i)))))
		}
	}
	// Inserted after the ids are given, so a part's other items keep theirs.
	// KiCad's parity check wants every symbol field on the footprint.
	if p.MPN != "" && !has["MPN"] {
		mpn := L("property", Q("MPN"), Q(p.MPN), L("at", F(0), F(0), F(0)), L("layer", Q("F.Fab")), L("hide", A("yes")),
			L("uuid", Q(bd.uid(key+"/mpn"))), L("effects", L("font", L("size", F(1), F(1)))))
		fp.List = slices.Insert(fp.List, 6, mpn)
	}

	var pads []placedPad
	for _, k := range fp.List {
		if k.isList && k.Head() != "at" && k.Head() != "layer" {
			orient(k, "", p.At.Bottom, p.At.Rot)
		}
		if k.Head() != "pad" {
			continue
		}
		pp, err := bd.pad(p, k)
		if err != nil {
			return nil, nil, err
		}
		pads = append(pads, pp)
	}
	return fp, pads, nil
}

func (bd *builder) pad(p spec.Part, k *N) (placedPad, error) {
	num := k.Text(1)
	pp := placedPad{num: num, ref: p.Ref, shape: k.Text(3)}
	at := k.Find("at")
	sz := k.Find("size")
	layers := k.Find("layers")
	if at == nil || sz == nil || layers == nil {
		return pp, fmt.Errorf("%s pad %s: no at, size or layers", p.Ref, num)
	}
	pp.angle = at.Num(3)
	dx, dy := rotate(at.Num(1), at.Num(2), p.At.Rot)
	pp.x, pp.y = p.At.X+dx, p.At.Y+dy
	pp.w, pp.h = sz.Num(1), sz.Num(2)
	if d := k.Find("drill"); d != nil {
		pp.drill = d.Num(1)
	}
	for _, l := range layers.List[1:] {
		switch l.Atom {
		case "F.Cu", "B.Cu":
			pp.layers = append(pp.layers, l.Atom)
		case "*.Cu":
			pp.layers = append(pp.layers, "F.Cu", "B.Cu")
		}
	}
	if pr := k.Find("primitives"); pr != nil {
		for _, g := range pr.All("gr_poly") {
			if pts := g.Find("pts"); pts != nil {
				for _, xy := range pts.List[1:] {
					pp.poly = append(pp.poly, [2]float64{xy.Num(1), xy.Num(2)})
				}
			}
		}
		// A ring's copper is its outer circle, for the router to keep off.
		for _, g := range pr.All("gr_circle") {
			c, e := g.Find("center"), g.Find("end")
			if c == nil || e == nil {
				continue
			}
			r := math.Hypot(e.Num(1)-c.Num(1), e.Num(2)-c.Num(2))
			if w := g.Find("width"); w != nil {
				r += w.Num(1) / 2
			}
			for i := range 24 {
				a := float64(i) * math.Pi / 12
				pp.poly = append(pp.poly, [2]float64{c.Num(1) + r*math.Cos(a), c.Num(2) + r*math.Sin(a)})
			}
		}
	}
	if p.Ref == "" || num == "" {
		return pp, nil
	}
	net, ok := p.Pins[num]
	switch {
	case !ok:
		return pp, fmt.Errorf("%s pad %s has no net in the parts list", p.Ref, num)
	case net == spec.NC:
		net = ncName(p, num)
		k.List = append(k.List, L("net", A(bd.nets.id(net)), Q(net)))
	default:
		k.List = append(k.List, L("net", A(bd.nets.id(net)), Q("/"+net)))
	}
	pp.net = net
	return pp, nil
}
