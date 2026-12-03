package kicad

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fd1x/copperline/internal/spec"
)

type symPin struct {
	num   string
	x, y  float64 // connection point, symbol coordinates (y up)
	angle int
}

type symbol struct {
	lib  string // lib_id
	node *N
	pins []symPin
	box  [4]float64 // x0 y0 x1 y1, y up
}

func (bd *builder) stockSymbol(id string) (*N, error) {
	lib, name, _ := strings.Cut(id, ":")
	if _, ok := bd.stock[lib]; !ok {
		n, err := ParseFile(filepath.Join(bd.env.Share, "symbols", lib+".kicad_sym"))
		if err != nil {
			return nil, err
		}
		bd.stock[lib] = n
	}
	for _, s := range bd.stock[lib].All("symbol") {
		if s.Text(1) == name {
			c := s.clone()
			c.List[1] = Q(id)
			return c, nil
		}
	}
	return nil, fmt.Errorf("KiCad has no symbol %s", id)
}

func pinsOf(n *N, out *[]symPin, box *[4]float64) {
	for _, k := range n.List {
		if !k.isList {
			continue
		}
		switch k.Head() {
		case "pin":
			at := k.Find("at")
			num := k.Find("number")
			if at == nil || num == nil {
				continue
			}
			*out = append(*out, symPin{num: num.Text(1), x: at.Num(1), y: at.Num(2), angle: int(at.Num(3))})
			box[0], box[2] = math.Min(box[0], at.Num(1)), math.Max(box[2], at.Num(1))
			box[1], box[3] = math.Min(box[1], at.Num(2)), math.Max(box[3], at.Num(2))
		case "symbol":
			pinsOf(k, out, box)
		}
	}
}

// boxSymbol draws a part as a box with its pins down either side.
func boxSymbol(lib string, s spec.Symbol, ref string) *N {
	width := 0
	for _, p := range slices.Concat(s.Left, s.Right) {
		_, n, _ := strings.Cut(p, " ")
		width = max(width, len(n))
	}
	w := math.Ceil(float64(width)*1.27*0.7/2.54+1) * 2.54
	rows := max(len(s.Left), len(s.Right))
	top := math.Round(float64(rows-1)*2.54/2/2.54) * 2.54
	h := float64(rows)*2.54 + 1.27
	font := func() *N { return L("effects", L("font", L("size", F(1.27), F(1.27)))) }
	hidden := func() *N { return L("effects", L("font", L("size", F(1.27), F(1.27))), L("hide", A("yes"))) }
	var pins []*N
	add := func(list []string, x float64, angle int) {
		for i, p := range list {
			num, name, _ := strings.Cut(p, " ")
			pins = append(pins, L("pin", A("passive"), A("line"), L("at", F(x), F(top-2.54*float64(i)), A(fmt.Sprint(angle))), L("length", F(2.54)),
				L("name", Q(name), font()), L("number", Q(num), font())))
		}
	}
	add(s.Left, -w-2.54, 0)
	add(s.Right, w+2.54, 180)
	return L("symbol", Q(lib+":"+s.Name), L("pin_names", L("offset", F(1.016))), L("exclude_from_sim", A("no")), L("in_bom", A("yes")), L("on_board", A("yes")),
		L("property", Q("Reference"), Q(ref), L("at", F(0), F(top+2.54), F(0)), font()),
		L("property", Q("Value"), Q(s.Name), L("at", F(0), F(top-h-1.27), F(0)), font()),
		L("property", Q("Footprint"), Q(""), L("at", F(0), F(0), F(0)), hidden()),
		L("property", Q("Datasheet"), Q(""), L("at", F(0), F(0), F(0)), hidden()),
		L("property", Q("Description"), Q(""), L("at", F(0), F(0), F(0)), hidden()),
		L("symbol", Q(s.Name+"_0_1"), L("rectangle", L("start", F(-w), F(top+1.27)), L("end", F(w), F(top-h+1.27)),
			L("stroke", L("width", F(0.254)), L("type", A("default"))), L("fill", L("type", A("background"))))),
		&N{isList: true, List: append([]*N{A("symbol"), Q(s.Name + "_1_1")}, pins...)},
		L("embedded_fonts", A("no")))
}

func refPrefix(ref string) string { return strings.TrimRight(ref, "0123456789") }

func (bd *builder) symbolFor(p spec.Part) (symbol, error) {
	var n *N
	var id string
	if p.Symbol.Stock != "" {
		id = p.Symbol.Stock
		var err error
		if n, err = bd.stockSymbol(id); err != nil {
			return symbol{}, fmt.Errorf("%s: %w", p.Ref, err)
		}
	} else {
		id = bd.proj.Library.Name + ":" + p.Symbol.Name
		n = boxSymbol(bd.proj.Library.Name, p.Symbol, refPrefix(p.Ref))
	}
	s := symbol{lib: id, node: n, box: [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}}
	pinsOf(n, &s.pins, &s.box)
	return s, nil
}

func snap(v float64) float64 { return math.Round(v/1.27) * 1.27 }

func yesNo(b bool) *N {
	if b {
		return A("yes")
	}
	return A("no")
}

// schematic lays each group out as a column of symbols, every pin with a
// net label, on an A3 sheet.
func (bd *builder) schematic() (*N, error) {
	b := bd.b
	sheet := bd.uid("sheet")
	root := L("kicad_sch", L("version", A("20250114")), L("generator", Q("eeschema")), L("generator_version", Q("9.0")),
		L("uuid", Q(sheet)), L("paper", Q("A3")),
		L("title_block", L("title", Q(b.Title)), L("rev", Q(b.Rev)), L("date", Q(b.Date)), L("comment", A("1"), Q(b.Comment))))
	libs := L("lib_symbols")
	seen := map[string]bool{}
	syms := map[string]symbol{}
	for _, p := range b.Parts() {
		s, err := bd.symbolFor(p)
		if err != nil {
			return nil, err
		}
		syms[p.Ref] = s
		if !seen[s.lib] {
			seen[s.lib] = true
			libs.List = append(libs.List, s.node)
		}
	}
	root.List = append(root.List, libs)
	x, y, colW := 30.0, 30.0, 0.0
	group := ""
	var body []*N
	for _, p := range b.Parts() {
		s := syms[p.Ref]
		w := s.box[2] - s.box[0] + 40
		h := s.box[3] - s.box[1] + 16
		if p.Group != group {
			if group != "" {
				x += colW + 10
				y = 30
				colW = 0
			}
			group = p.Group
			body = append(body, L("text", Q(group), L("exclude_from_sim", A("no")), L("at", F(x), F(y-8), F(0)),
				L("effects", L("font", L("size", F(2.54), F(2.54)), L("bold", A("yes"))), L("justify", A("left"))), L("uuid", Q(bd.uid("group/"+group)))))
		}
		if y+h > 270 {
			x += colW + 10
			y = 30
			colW = 0
		}
		colW = math.Max(colW, w)
		sx := snap(x + 20 - s.box[0])
		sy := snap(y + s.box[3] + 4)
		y += h
		for _, pn := range s.pins {
			net, ok := p.Pins[pn.num]
			if !ok {
				return nil, fmt.Errorf("%s: symbol pin %s has no net", p.Ref, pn.num)
			}
			px, py := sx+pn.x, sy-pn.y
			if net == spec.NC {
				body = append(body, L("no_connect", L("at", F(px), F(py)), L("uuid", Q(bd.uid(p.Ref+"/nc/"+pn.num)))))
				continue
			}
			a := (pn.angle + 180) % 360
			just := map[int]string{0: "left", 180: "right", 90: "left", 270: "right"}[a]
			body = append(body, L("label", Q(net), L("at", F(px), F(py), A(fmt.Sprint(a))),
				L("effects", L("font", L("size", F(1.27), F(1.27))), L("justify", A(just), A("bottom"))), L("uuid", Q(bd.uid(p.Ref+"/label/"+pn.num)))))
		}
		prop := func(name, value string, at *N, hide bool) *N {
			eff := L("effects", L("font", L("size", F(1.27), F(1.27))))
			if hide {
				eff.List = append(eff.List, L("hide", A("yes")))
			}
			return L("property", Q(name), Q(value), at, eff)
		}
		inst := L("symbol", L("lib_id", Q(s.lib)), L("at", F(sx), F(sy), F(0)), L("unit", A("1")), L("exclude_from_sim", A("no")), L("in_bom", yesNo(p.InBOM())),
			L("on_board", A("yes")), L("dnp", yesNo(p.DNP)), L("uuid", Q(bd.uid(p.Ref))),
			prop("Reference", p.Ref, L("at", F(sx), F(sy-s.box[3]-3.5), F(0)), false),
			prop("Value", p.Value, L("at", F(sx), F(sy-s.box[1]+3.5), F(0)), false),
			prop("Footprint", p.Footprint, L("at", F(sx), F(sy), F(0)), true),
			prop("Datasheet", "", L("at", F(sx), F(sy), F(0)), true),
			prop("LCSC", p.LCSC, L("at", F(sx), F(sy), F(0)), true))
		if p.MPN != "" {
			inst.List = append(inst.List, prop("MPN", p.MPN, L("at", F(sx), F(sy), F(0)), true))
		}
		done := map[string]bool{}
		for _, pn := range s.pins {
			if !done[pn.num] {
				done[pn.num] = true
				inst.List = append(inst.List, L("pin", Q(pn.num), L("uuid", Q(bd.uid(p.Ref+"/pin/"+pn.num)))))
			}
		}
		inst.List = append(inst.List, L("instances", L("project", Q(b.Name), L("path", Q("/"+sheet), L("reference", Q(p.Ref)), L("unit", A("1"))))))
		body = append(body, inst)
	}
	if len(b.Notes) > 0 {
		body = append(body, L("text", Q("Notes\n- "+strings.Join(b.Notes, "\n- ")), L("exclude_from_sim", A("no")), L("at", F(30), F(275), F(0)),
			L("effects", L("font", L("size", F(1.524), F(1.524))), L("justify", A("left"), A("bottom"))), L("uuid", Q(bd.uid("notes")))))
	}
	root.List = append(root.List, body...)
	root.List = append(root.List, L("sheet_instances", L("path", Q("/"), L("page", Q("1")))), L("embedded_fonts", A("no")))
	return root, nil
}

// symbolLib is every box symbol of every board, as <library>.kicad_sym.
func symbolLib(lib string, boards []*spec.Board) *N {
	root := L("kicad_symbol_lib", L("version", A("20251024")), L("generator", Q("kicad_symbol_editor")), L("generator_version", Q("10.0")))
	seen := map[string]bool{}
	for _, b := range boards {
		for _, p := range b.Parts() {
			if p.Symbol.Stock != "" || seen[p.Symbol.Name] {
				continue
			}
			seen[p.Symbol.Name] = true
			n := boxSymbol(lib, p.Symbol, refPrefix(p.Ref))
			n.List[1] = Q(p.Symbol.Name)
			root.List = append(root.List, n)
		}
	}
	return root
}
