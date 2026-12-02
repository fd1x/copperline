package spec

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Footprint is a land pattern drawn from a datasheet's dimensions, written
// to the library like a coil. Coordinates are mm, x right, y down, top view.
type Footprint struct {
	Name  string `yaml:"name"`
	Descr string `yaml:"descr"`
	Body  Point  `yaml:"body"` // package outline, centred on the origin
	SMD   *bool  `yaml:"smd"`
	Pads  []Pad  `yaml:"pads"` // rows are expanded into single pads by Load
	Holes []Hole `yaml:"holes"`
	Pin1  *Point `yaml:"pin1"`
	Model *Model `yaml:"model"`
}

// IsSMD tells the position file how the part is placed; true unless set.
func (f Footprint) IsSMD() bool { return f.SMD == nil || *f.SMD }

// Pad is one pad, or with Row set, a row of them.
type Pad struct {
	Num        string  `yaml:"num"`
	At         *Point  `yaml:"at"`
	Size       Point   `yaml:"size"`
	Shape      string  `yaml:"shape"` // rect (default), roundrect, oval, circle
	Drill      *Drill  `yaml:"drill"`
	Ring       *Ring   `yaml:"ring"`
	Row        *Row    `yaml:"row"`
	Rot        float64 `yaml:"rot"`
	Paste      *bool   `yaml:"paste"`
	MaskMargin float64 `yaml:"mask_margin"`
}

// HasPaste is false for through-hole pads and pads with paste: false. A ring has paste: on a microphone it is a ground pin and the seal round the sound port.
func (p Pad) HasPaste() bool {
	return p.Drill == nil && (p.Paste == nil || *p.Paste)
}

// Extent is half the pad's width and height after its rotation.
func (p Pad) Extent() (hw, hh float64) {
	if p.Ring != nil {
		return p.Ring.Outer / 2, p.Ring.Outer / 2
	}
	if p.Shape == "circle" {
		return p.Size[0] / 2, p.Size[0] / 2
	}
	r := p.Rot * math.Pi / 180
	c, s := math.Abs(math.Cos(r)), math.Abs(math.Sin(r))
	w, h := p.Size[0]/2, p.Size[1]/2
	return w*c + h*s, w*s + h*c
}

// Row is count pads from Num, Step apart, numbered by NumStep (default 1).
type Row struct {
	Num     string `yaml:"num"`
	Count   int    `yaml:"count"`
	At      Point  `yaml:"at"`
	Step    Point  `yaml:"step"`
	NumStep int    `yaml:"num_step"`
}

// Ring is an annulus by its outer and inner diameters.
type Ring struct {
	Outer float64 `yaml:"outer"`
	Inner float64 `yaml:"inner"`
}

// Drill is a round hole (W == H) or, given as [w, h], a slot.
type Drill struct {
	W, H float64
}

// UnmarshalYAML reads a diameter or [w, h].
func (d *Drill) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if err := n.Decode(&d.W); err != nil {
			return err
		}
		d.H = d.W
		return nil
	}
	var wh Point
	if err := n.Decode(&wh); err != nil {
		return fmt.Errorf("line %d: drill is a diameter or [w, h]", n.Line)
	}
	d.W, d.H = wh[0], wh[1]
	return nil
}

// Hole is a non-plated hole.
type Hole struct {
	At    *Point `yaml:"at"`
	Drill Drill  `yaml:"drill"`
}

// Model is a 3D model under library.models.
type Model struct {
	File   string     `yaml:"file"`
	Offset [3]float64 `yaml:"offset"`
	Rot    [3]float64 `yaml:"rot"`
}

var shapes = map[string]bool{"rect": true, "roundrect": true, "oval": true, "circle": true}

// checkFootprints expands rows and checks every footprint.
func (p *Project) checkFootprints() error {
	taken := map[string]bool{}
	for _, c := range p.Coils {
		taken[c.Name] = true
	}
	var errs []error
	for i := range p.Footprints {
		f := &p.Footprints[i]
		switch {
		case f.Name == "" || strings.ContainsAny(f.Name, `/\`) || f.Name == "." || f.Name == "..":
			errs = append(errs, fmt.Errorf("footprint %q needs a name that is not a path", f.Name))
			continue
		case taken[f.Name]:
			errs = append(errs, fmt.Errorf("footprint %q: the name is already taken by a coil or footprint", f.Name))
		}
		taken[f.Name] = true
		if err := f.expand(); err != nil {
			errs = append(errs, fmt.Errorf("footprint %s: %w", f.Name, err))
			continue
		}
		if err := f.check(); err != nil {
			errs = append(errs, fmt.Errorf("footprint %s: %w", f.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (f *Footprint) expand() error {
	var out []Pad
	for _, pd := range f.Pads {
		r := pd.Row
		if r == nil {
			out = append(out, pd)
			continue
		}
		if pd.Num != "" || pd.At != nil {
			return errors.New("a row takes num and at inside row")
		}
		if r.Count < 1 {
			return fmt.Errorf("row from %q needs a count ≥ 1", r.Num)
		}
		prefix := strings.TrimRight(r.Num, "0123456789")
		first, err := strconv.Atoi(r.Num[len(prefix):])
		if err != nil {
			return fmt.Errorf("row num %q must end in a number", r.Num)
		}
		step := r.NumStep
		if step == 0 {
			step = 1
		}
		if last := first + (r.Count-1)*step; last < 0 {
			return fmt.Errorf("row from %q counts below 0", r.Num)
		}
		for k := range r.Count {
			one := pd
			one.Row = nil
			one.Num = prefix + strconv.Itoa(first+k*step)
			one.At = &Point{r.At[0] + float64(k)*r.Step[0], r.At[1] + float64(k)*r.Step[1]}
			out = append(out, one)
		}
	}
	f.Pads = out
	return nil
}

func (f *Footprint) check() error {
	var errs []error
	if f.Body[0] <= 0 || f.Body[1] <= 0 {
		errs = append(errs, errors.New("body needs a width and a height above 0"))
	}
	if len(f.Pads) == 0 {
		errs = append(errs, errors.New("no pads"))
	}
	if f.Model != nil && f.Model.File == "" {
		errs = append(errs, errors.New("model needs a file"))
	}
	for i, pd := range f.Pads {
		switch {
		case pd.Num == "" || pd.At == nil:
			errs = append(errs, fmt.Errorf("pad %d needs num and at", i+1))
			continue
		case pd.Ring != nil:
			if pd.Ring.Inner <= 0 || pd.Ring.Outer <= pd.Ring.Inner {
				errs = append(errs, fmt.Errorf("pad %s: ring needs inner > 0 and outer > inner", pd.Num))
			}
			if pd.Drill != nil {
				errs = append(errs, fmt.Errorf("pad %s: a ring has no drill", pd.Num))
			}
			continue
		case pd.Size[0] <= 0 || pd.Size[1] <= 0:
			errs = append(errs, fmt.Errorf("pad %s needs a size above 0", pd.Num))
			continue
		}
		if pd.Shape == "" {
			f.Pads[i].Shape = "rect"
		} else if !shapes[pd.Shape] {
			errs = append(errs, fmt.Errorf("pad %s: shape is rect, roundrect, oval or circle, not %q", pd.Num, pd.Shape))
		}
		if d := pd.Drill; d != nil && (d.W <= 0 || d.H <= 0 || d.W >= pd.Size[0] || d.H >= pd.Size[1]) {
			errs = append(errs, fmt.Errorf("pad %s: drill must be above 0 and smaller than the pad", pd.Num))
		}
	}
	for i, h := range f.Holes {
		if h.At == nil || h.Drill.W <= 0 || h.Drill.H <= 0 {
			errs = append(errs, fmt.Errorf("hole %d needs at and a drill above 0", i+1))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	// Overlapping pads are a pad entered twice or a row running into another pad.
	for i, a := range f.Pads {
		for _, b := range f.Pads[i+1:] {
			if padsOverlap(a, b) {
				errs = append(errs, fmt.Errorf("pads %s and %s overlap", a.Num, b.Num))
			}
		}
	}
	return errors.Join(errs...)
}

// padsOverlap tests copper: circles and rings as circles, other pads as
// rectangles at their angle (an oval's or a roundrect's corners count, so it
// errs towards refusing). Touching is not overlapping.
func padsOverlap(a, b Pad) bool {
	const eps = 1e-6
	ra, ca := a.radius()
	rb, cb := b.radius()
	dx, dy := b.At[0]-a.At[0], b.At[1]-a.At[1]
	switch {
	case ca && cb:
		return math.Hypot(dx, dy) < ra+rb-eps
	case ca:
		return circleInRect(b, a.At[0], a.At[1], ra, eps)
	case cb:
		return circleInRect(a, b.At[0], b.At[1], rb, eps)
	}
	// Separating axes: the two sides of each rectangle.
	for _, deg := range []float64{a.Rot, a.Rot + 90, b.Rot, b.Rot + 90} {
		ux, uy := math.Cos(deg*math.Pi/180), math.Sin(deg*math.Pi/180)
		if math.Abs(dx*ux+dy*uy) >= a.halfOn(ux, uy)+b.halfOn(ux, uy)-eps {
			return false
		}
	}
	return true
}

func (p Pad) radius() (float64, bool) {
	switch {
	case p.Ring != nil:
		return p.Ring.Outer / 2, true
	case p.Shape == "circle":
		return p.Size[0] / 2, true
	}
	return 0, false
}

// halfOn is half the pad's width along the unit vector (ux, uy).
func (p Pad) halfOn(ux, uy float64) float64 {
	r := p.Rot * math.Pi / 180
	c, s := math.Cos(r), math.Sin(r)
	return p.Size[0]/2*math.Abs(ux*c+uy*s) + p.Size[1]/2*math.Abs(-ux*s+uy*c)
}

// circleInRect is whether a circle at (x, y) reaches into rectangle pad p.
func circleInRect(p Pad, x, y, r, eps float64) bool {
	a := p.Rot * math.Pi / 180
	c, s := math.Cos(a), math.Sin(a)
	dx, dy := x-p.At[0], y-p.At[1]
	lx, ly := dx*c+dy*s, -dx*s+dy*c
	qx := math.Max(math.Abs(lx)-p.Size[0]/2, 0)
	qy := math.Max(math.Abs(ly)-p.Size[1]/2, 0)
	return math.Hypot(qx, qy) < r-eps
}
