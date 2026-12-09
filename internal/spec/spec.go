// Package spec reads a hardware folder's copperline.yml and its boards'
// <name>.yml files: the parts, nets, placement and rules copperline turns into
// KiCad files.
package spec

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// ConfigFile is the name of the folder-wide file.
const ConfigFile = "copperline.yml"

// NC marks a pin as not connected.
const NC = "-"

// Project is a hardware folder: one footprint and symbol library shared by
// its boards.
type Project struct {
	Dir        string             `yaml:"-"`
	Library    Library            `yaml:"library"`
	Passives   map[string]Passive `yaml:"passives"`
	Coils      []Coil             `yaml:"coils"`
	Footprints []Footprint        `yaml:"footprints"`
	Boards     []string           `yaml:"boards"`
}

// Library names the folder's own footprint library (<name>.pretty) and
// symbol library (<name>.kicad_sym), and where footprints find 3D models.
type Library struct {
	Name string `yaml:"name"`
	// Models is written into footprints as is, so it may be a KiCad path
	// variable such as ${MY_MODELS}.
	Models string `yaml:"models"`
}

// Passive fills in a part whose reference starts with its key (R, C, L)
// and that gives only a value and two pins.
type Passive struct {
	Symbol     string            `yaml:"symbol"`
	Footprint  string            `yaml:"footprint"`
	Footprints map[string]string `yaml:"footprints"` // by value, where it differs
	LCSC       map[string]string `yaml:"lcsc"`       // by value
	MPN        map[string]string `yaml:"mpn"`        // by value, written by parts mpn
}

// Coil is a printed square spiral, written to the library as a footprint.
type Coil struct {
	Name  string  `yaml:"name"`
	Turns int     `yaml:"turns"`
	Outer float64 `yaml:"outer"` // mm, outer edge of the outer turn
	Width float64 `yaml:"width"`
	Pitch float64 `yaml:"pitch"`
}

// Board is one board. Coordinates are mm with the board's top-left corner
// at (100, 100), as KiCad's own files are easiest to read that way.
type Board struct {
	Name    string   `yaml:"-"`
	Title   string   `yaml:"title"`
	Comment string   `yaml:"comment"`
	Rev     string   `yaml:"rev"`
	Date    string   `yaml:"date"`
	Notes   []string `yaml:"notes"`
	Outline Outline  `yaml:"outline"`
	Holes   []Point  `yaml:"holes"`
	Pour    string   `yaml:"pour"` // net poured on both layers; empty for none
	// Planes are the nets of the inner copper layers, In1.Cu first: none for a two-layer board, two for four.
	Planes    []string     `yaml:"planes"`
	Rules     Rules        `yaml:"rules"`
	Texts     []Text       `yaml:"texts"`
	Keepouts  [][4]float64 `yaml:"keepouts"`
	Preroutes []Preroute   `yaml:"preroutes"`
	Groups    []Group      `yaml:"groups"`
}

// Copper lists the board's copper layers from top to bottom.
func (b *Board) Copper() []string {
	out := []string{"F.Cu"}
	for i := range b.Planes {
		out = append(out, fmt.Sprintf("In%d.Cu", i+1))
	}
	return append(out, "B.Cu")
}

// Point is x, y in mm.
type Point [2]float64

// Outline is a rounded rectangle.
type Outline struct {
	Width  float64 `yaml:"width"`
	Height float64 `yaml:"height"`
	Radius float64 `yaml:"radius"`
}

// Rules are the board's design rules and net classes.
type Rules struct {
	Clearance float64          `yaml:"clearance"`
	Track     float64          `yaml:"track"`
	MinTrack  float64          `yaml:"min_track"`
	Via       Via              `yaml:"via"`
	Classes   map[string]Class `yaml:"classes"`
}

// Via is the one via size used everywhere.
type Via struct {
	Diameter float64 `yaml:"diameter"`
	Drill    float64 `yaml:"drill"`
}

// Class is a net class: wider tracks for the nets it names. ViaRoom is a circle the router keeps clear round each of
// the class's vias, so that a ground via fits beside it afterwards; the via itself stays the board's.
type Class struct {
	Track   float64  `yaml:"track"`
	ViaRoom float64  `yaml:"via_room"`
	Nets    []string `yaml:"nets"`
}

// Text is silkscreen or other board text.
type Text struct {
	Text  string  `yaml:"text"`
	Layer string  `yaml:"layer"`
	At    Point   `yaml:"at"`
	Size  float64 `yaml:"size"`
	Rot   float64 `yaml:"rot"`
	Bold  bool    `yaml:"bold"`
}

// Preroute is a track drawn by hand and given to the router as fixed, for a
// pin the router cannot get into.
type Preroute struct {
	Net    string  `yaml:"net"`
	Layer  string  `yaml:"layer"`
	Width  float64 `yaml:"width"`
	Points []Point `yaml:"points"`
	Via    bool    `yaml:"via"` // a via at the last point
}

// Group is a column on the schematic.
type Group struct {
	Name  string `yaml:"name"`
	Parts []Part `yaml:"parts"`
}

// Part is one component.
type Part struct {
	Ref       string    `yaml:"ref"`
	Value     string    `yaml:"value"`
	LCSC      string    `yaml:"lcsc"`
	MPN       string    `yaml:"mpn"` // manufacturer part number, written by parts mpn
	Footprint string    `yaml:"footprint"`
	Symbol    Symbol    `yaml:"symbol"`
	Pins      Pins      `yaml:"pins"`
	DNP       bool      `yaml:"dnp"`
	BOM       *bool     `yaml:"bom"`
	At        Placement `yaml:"at"`
	Group     string    `yaml:"-"`
}

// InBOM tells whether the part is bought, as opposed to drawn in copper.
func (p Part) InBOM() bool { return p.BOM == nil || *p.BOM }

// Symbol is a stock KiCad symbol ("Device:R"), or a box drawn from pin
// lists of "number name".
type Symbol struct {
	Stock string   `yaml:"-"`
	Name  string   `yaml:"name"`
	Left  []string `yaml:"left"`
	Right []string `yaml:"right"`
}

// UnmarshalYAML takes a string as a stock symbol.
func (s *Symbol) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		s.Stock = n.Value
		return nil
	}
	type plain Symbol
	return n.Decode((*plain)(s))
}

// PinName is the name the symbol gives a pin number, or the number.
func (s Symbol) PinName(num string) string {
	for _, p := range slices.Concat(s.Left, s.Right) {
		if n, name, _ := strings.Cut(p, " "); n == num {
			return name
		}
	}
	return num
}

// Pins maps pin numbers to nets; NC is not connected.
type Pins map[string]string

// UnmarshalYAML takes a list as pins 1, 2, … and null as not connected.
func (p *Pins) UnmarshalYAML(n *yaml.Node) error {
	*p = Pins{}
	net := func(v *yaml.Node) string {
		if v.Tag == "!!null" {
			return NC
		}
		return v.Value
	}
	switch n.Kind {
	case yaml.SequenceNode:
		for i, v := range n.Content {
			(*p)[fmt.Sprint(i+1)] = net(v)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			(*p)[n.Content[i].Value] = net(n.Content[i+1])
		}
	default:
		return fmt.Errorf("line %d: pins must be a list or a map", n.Line)
	}
	return nil
}

// Placement is [side, x, y, rotation].
type Placement struct {
	Bottom    bool
	X, Y, Rot float64
}

// UnmarshalYAML reads [top|bottom, x, y, rotation].
func (a *Placement) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode || len(n.Content) != 4 {
		return fmt.Errorf("line %d: at must be [top|bottom, x, y, rotation]", n.Line)
	}
	switch n.Content[0].Value {
	case "top":
	case "bottom":
		a.Bottom = true
	default:
		return fmt.Errorf("line %d: side must be top or bottom, not %q", n.Line, n.Content[0].Value)
	}
	for i, f := range []*float64{&a.X, &a.Y, &a.Rot} {
		if err := n.Content[i+1].Decode(f); err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
	}
	return nil
}

func decode(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Load reads dir/copperline.yml.
func Load(dir string) (*Project, error) {
	p := &Project{Dir: dir}
	if err := decode(filepath.Join(dir, ConfigFile), p); err != nil {
		return nil, err
	}
	if p.Library.Name == "" {
		return nil, fmt.Errorf("%s: library.name is missing", ConfigFile)
	}
	if len(p.Boards) == 0 {
		return nil, fmt.Errorf("%s: no boards listed", ConfigFile)
	}
	for _, c := range p.Coils {
		if c.Name == "" || c.Turns < 1 || c.Width <= 0 || c.Pitch <= c.Width || c.Outer <= 2*float64(c.Turns)*c.Pitch {
			return nil, fmt.Errorf("%s: coil %q needs a name, turns ≥ 1, pitch wider than the track, and room for every turn", ConfigFile, c.Name)
		}
	}
	if err := p.checkFootprints(); err != nil {
		return nil, fmt.Errorf("%s: %w", ConfigFile, err)
	}
	return p, nil
}

// Board reads dir/<name>.yml, fills in passives and checks it.
func (p *Project) Board(name string) (*Board, error) {
	if !slices.Contains(p.Boards, name) {
		return nil, fmt.Errorf("no board %q in %s (it lists %s)", name, ConfigFile, strings.Join(p.Boards, ", "))
	}
	b := &Board{Name: name}
	if err := decode(filepath.Join(p.Dir, name+".yml"), b); err != nil {
		return nil, err
	}
	for gi := range b.Groups {
		for pi := range b.Groups[gi].Parts {
			part := &b.Groups[gi].Parts[pi]
			part.Group = b.Groups[gi].Name
			p.fill(part)
		}
	}
	if err := b.check(); err != nil {
		return nil, fmt.Errorf("%s.yml: %w", name, err)
	}
	if b.Rules.MinTrack == 0 {
		b.Rules.MinTrack = b.Rules.Track
	}
	return b, nil
}

func (p *Project) fill(part *Part) {
	pass, ok := p.Passives[strings.TrimRight(part.Ref, "0123456789")]
	if !ok || part.Symbol.Stock != "" || part.Symbol.Name != "" {
		return
	}
	part.Symbol.Stock = pass.Symbol
	if part.Footprint == "" {
		part.Footprint = pass.Footprint
		if fp, ok := pass.Footprints[part.Value]; ok {
			part.Footprint = fp
		}
	}
	if part.LCSC == "" {
		part.LCSC = pass.LCSC[part.Value]
	}
	if part.MPN == "" && part.LCSC == pass.LCSC[part.Value] {
		part.MPN = pass.MPN[part.Value]
	}
}

// Parts lists every part in schematic order.
func (b *Board) Parts() []Part {
	var out []Part
	for _, g := range b.Groups {
		out = append(out, g.Parts...)
	}
	return out
}

// Nets lists every connected net, so a net named once only shows up.
func (b *Board) Nets() map[string]int {
	n := map[string]int{}
	for _, p := range b.Parts() {
		for _, net := range p.Pins {
			if net != NC {
				n[net]++
			}
		}
	}
	return n
}

func (b *Board) check() error {
	var errs []error
	if b.Outline.Width <= 0 || b.Outline.Height <= 0 || b.Outline.Radius < 0 || 2*b.Outline.Radius > min(b.Outline.Width, b.Outline.Height) {
		errs = append(errs, errors.New("outline needs a width, a height and a radius that fits"))
	}
	if b.Rules.Clearance <= 0 || b.Rules.Track <= 0 || b.Rules.Via.Diameter <= b.Rules.Via.Drill || b.Rules.Via.Drill <= 0 {
		errs = append(errs, errors.New("rules need a clearance, a track width and a via wider than its drill"))
	}
	if b.Rules.MinTrack < 0 || b.Rules.MinTrack > b.Rules.Track {
		errs = append(errs, errors.New("min_track must be above 0 and no wider than track; leave it out to use track"))
	}
	for _, name := range sortedKeys(b.Rules.Classes) {
		if b.Rules.Classes[name].Track <= 0 {
			errs = append(errs, fmt.Errorf("class %s needs a track width", name))
		}
		if r := b.Rules.Classes[name].ViaRoom; r != 0 && r <= b.Rules.Via.Diameter {
			errs = append(errs, fmt.Errorf("class %s: via_room must be wider than the via, or left out", name))
		}
	}
	seen := map[string]bool{}
	groups := map[string]bool{}
	for _, g := range b.Groups {
		if groups[g.Name] {
			errs = append(errs, fmt.Errorf("group %q appears twice", g.Name))
		}
		groups[g.Name] = true
	}
	for _, p := range b.Parts() {
		switch {
		case p.Ref == "":
			errs = append(errs, errors.New("a part has no ref"))
			continue
		case seen[p.Ref]:
			errs = append(errs, fmt.Errorf("%s appears twice", p.Ref))
		case p.Footprint == "" || !strings.Contains(p.Footprint, ":"):
			errs = append(errs, fmt.Errorf("%s needs a footprint as library:name", p.Ref))
		case p.Symbol.Stock == "" && p.Symbol.Name == "":
			errs = append(errs, fmt.Errorf("%s needs a symbol", p.Ref))
		case len(p.Pins) == 0:
			errs = append(errs, fmt.Errorf("%s has no pins", p.Ref))
		}
		seen[p.Ref] = true
	}
	nets := b.Nets()
	if b.Pour != "" && nets[b.Pour] == 0 {
		errs = append(errs, fmt.Errorf("pour net %s is on no pin", b.Pour))
	}
	if len(b.Planes) != 0 && len(b.Planes) != 2 {
		errs = append(errs, errors.New("planes needs two nets, one per inner layer, or none"))
	}
	for _, n := range b.Planes {
		if nets[n] == 0 {
			errs = append(errs, fmt.Errorf("plane net %s is on no pin", n))
		}
	}
	classOf := map[string]string{}
	for _, name := range sortedKeys(b.Rules.Classes) {
		for _, n := range b.Rules.Classes[name].Nets {
			if nets[n] == 0 {
				errs = append(errs, fmt.Errorf("class %s names %s, which is on no pin", name, n))
			}
			if other, ok := classOf[n]; ok {
				errs = append(errs, fmt.Errorf("net %s is in classes %s and %s; a net has one class", n, other, name))
			}
			classOf[n] = name
		}
	}
	for _, n := range sortedKeys(nets) {
		// The router's file quotes names but cannot escape them.
		if strings.ContainsAny(n, "\"\\()[]") || strings.IndexFunc(n, unicode.IsSpace) >= 0 {
			errs = append(errs, fmt.Errorf("net %q: a net name has no spaces, quotes, backslashes or brackets", n))
		}
	}
	for _, r := range b.Preroutes {
		if nets[r.Net] == 0 || len(r.Points) < 2 {
			errs = append(errs, fmt.Errorf("preroute on %s needs a net that is on a pin and two points or more", r.Net))
		}
	}
	return errors.Join(errs...)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
