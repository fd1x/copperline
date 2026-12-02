// Package easyeda turns a part from the LCSC/EasyEDA library into a KiCad
// footprint, and fetches the part and its 3D model.
//
// The library's licence asks for attribution to JLCEDA (https://lceda.cn/)
// and EasyEDA (https://easyeda.com); every footprint carries it in its descr.
package easyeda

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/fd1x/copperline/internal/kicad"
)

// The endpoints EasyEDA's own editor uses.
const (
	componentURL = "https://easyeda.com/api/products/%s/components?version=6.4.19.5"
	modelURL     = "https://modules.easyeda.com/qAxj6KHrDKw4blvCG8QJPs7Y/%s"
)

// EasyEDA's unit is 10 mil.
const unit = 0.254

type doc struct {
	Success *bool `json:"success"`
	Result  struct {
		Title         string `json:"title"`
		PackageDetail struct {
			Title   string `json:"title"`
			DataStr struct {
				Head struct {
					X json.Number `json:"x"`
					Y json.Number `json:"y"`
				} `json:"head"`
				Shape []string `json:"shape"`
			} `json:"dataStr"`
		} `json:"packageDetail"`
	} `json:"result"`
}

// Footprint is a converted footprint.
type Footprint struct {
	Text      string // the .kicad_mod
	Pads      int
	ModelUUID string // EasyEDA's 3D model, if the part has one
}

var lcscNumber = regexp.MustCompile(`^C\d+$`)

// Fetch reads a part's component JSON.
func Fetch(ctx context.Context, c *http.Client, lcsc string) ([]byte, error) {
	if !lcscNumber.MatchString(lcsc) {
		return nil, fmt.Errorf("%q is not an LCSC part number (C and digits)", lcsc)
	}
	return get(ctx, c, fmt.Sprintf(componentURL, lcsc))
}

var modelID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// FetchModel reads a 3D model as STEP.
func FetchModel(ctx context.Context, c *http.Client, uuid string) ([]byte, error) {
	if !modelID.MatchString(uuid) {
		return nil, fmt.Errorf("%q is not an EasyEDA model id", uuid)
	}
	return get(ctx, c, fmt.Sprintf(modelURL, uuid))
}

// A model is a few MB; a reply many times that is not one.
// maxBody is a variable so a test can lower it.
var maxBody int64 = 64 << 20

func get(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err == nil && int64(len(b)) > maxBody {
		return nil, fmt.Errorf("%s: larger than %d MB", url, maxBody>>20)
	}
	return b, err
}

func num(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func mm(v float64) string {
	s := strconv.FormatFloat(math.Round(v*10000)/10000, 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

type box struct{ x0, y0, x1, y1 float64 }

func (b *box) add(x, y float64) {
	b.x0, b.y0, b.x1, b.y1 = math.Min(b.x0, x), math.Min(b.y0, y), math.Max(b.x1, x), math.Max(b.y1, y)
}

// fields is one EasyEDA shape, split on ~; a missing field reads as "".
type fields []string

func (f fields) at(i int) string {
	if i < len(f) {
		return f[i]
	}
	return ""
}

// Convert turns component JSON into a footprint named name. rename maps
// EasyEDA's pad numbers to the ones the schematic uses; models is the
// folder the footprint names for its 3D model, such as ${MY_MODELS}.
func Convert(raw []byte, name string, rename map[string]string, models string) (Footprint, error) {
	var d doc
	if err := json.Unmarshal(raw, &d); err != nil {
		return Footprint{}, err
	}
	pd := d.Result.PackageDetail
	if len(pd.DataStr.Shape) == 0 {
		return Footprint{}, errors.New("the part has no footprint")
	}
	ox, oy := num(string(pd.DataStr.Head.X)), num(string(pd.DataStr.Head.Y))
	px := func(s string) float64 { return (num(s) - ox) * unit }
	py := func(s string) float64 { return (num(s) - oy) * unit }
	bb := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	var pads, gfx []string
	var model string
	var out Footprint
	for _, s := range pd.DataStr.Shape {
		f := fields(strings.Split(s, "~"))
		switch f.at(0) {
		case "PAD":
			cx, cy, w, h := px(f.at(2)), py(f.at(3)), num(f.at(4))*unit, num(f.at(5))*unit
			n := f.at(8)
			if r, ok := rename[n]; ok {
				n = r
			}
			rot := num(f.at(11))
			layers := `"F.Cu" "F.Paste" "F.Mask"`
			kind, drill := "smd", ""
			if f.at(6) == "11" {
				kind, layers = "thru_hole", `"*.Cu" "*.Mask"`
				drill = fmt.Sprintf(" (drill %s)", mm(num(f.at(9))*2*unit))
			}
			if f.at(1) == "POLYGON" {
				pts := strings.Fields(f.at(10))
				var p []string
				for i := 0; i+1 < len(pts); i += 2 {
					x, y := px(pts[i])-cx, py(pts[i+1])-cy
					p = append(p, fmt.Sprintf("(xy %s %s)", mm(x), mm(y)))
					bb.add(x+cx, y+cy)
				}
				pads = append(pads, fmt.Sprintf("  (pad %s %s custom (at %s %s) (size 0.2 0.2) (layers %s)%s (options (clearance outline) (anchor circle)) (primitives (gr_poly (pts %s) (width 0) (fill yes))))",
					kicad.Quote(n), kind, mm(cx), mm(cy), layers, drill, strings.Join(p, " ")))
				continue
			}
			shape, ok := map[string]string{"RECT": "rect", "OVAL": "oval", "ELLIPSE": "circle"}[f.at(1)]
			if !ok {
				return Footprint{}, fmt.Errorf("pad %s has a shape copperline does not know: %q", n, f.at(1))
			}
			// The size is before rotation; a quarter turn swaps the extent.
			ew, eh := w, h
			if math.Mod(math.Abs(rot), 180) == 90 {
				ew, eh = h, w
			}
			bb.add(cx-ew/2, cy-eh/2)
			bb.add(cx+ew/2, cy+eh/2)
			pads = append(pads, fmt.Sprintf("  (pad %s %s %s (at %s %s %s) (size %s %s)%s (layers %s))", kicad.Quote(n), kind, shape, mm(cx), mm(cy), mm(-rot), mm(w), mm(h), drill, layers))
		case "HOLE":
			x, y, r := px(f.at(1)), py(f.at(2)), num(f.at(3))*unit
			bb.add(x-r, y-r)
			bb.add(x+r, y+r)
			pads = append(pads, fmt.Sprintf("  (pad \"\" np_thru_hole circle (at %s %s) (size %s %s) (drill %s) (layers \"*.Cu\" \"*.Mask\"))", mm(x), mm(y), mm(2*r), mm(2*r), mm(2*r)))
		case "TRACK":
			layer := map[string]string{"3": "F.SilkS", "13": "F.Fab"}[f.at(2)]
			if layer == "" {
				continue
			}
			pts := strings.Fields(f.at(4))
			for i := 0; i+3 < len(pts); i += 2 {
				x0, y0, x1, y1 := px(pts[i]), py(pts[i+1]), px(pts[i+2]), py(pts[i+3])
				bb.add(x0, y0)
				bb.add(x1, y1)
				gfx = append(gfx, fmt.Sprintf("  (fp_line (start %s %s) (end %s %s) (stroke (width %s) (type solid)) (layer %q))", mm(x0), mm(y0), mm(x1), mm(y1), mm(math.Max(num(f.at(1))*unit, 0.1)), layer))
			}
		case "CIRCLE":
			layer := map[string]string{"3": "F.SilkS", "13": "F.Fab"}[f.at(5)]
			if layer == "" {
				continue
			}
			x, y, r := px(f.at(1)), py(f.at(2)), num(f.at(3))*unit
			gfx = append(gfx, fmt.Sprintf("  (fp_circle (center %s %s) (end %s %s) (stroke (width %s) (type solid)) (fill no) (layer %q))", mm(x), mm(y), mm(x+r), mm(y), mm(math.Max(num(f.at(4))*unit, 0.1)), layer))
		case "SVGNODE":
			var n struct {
				Attrs map[string]string `json:"attrs"`
			}
			if json.Unmarshal([]byte(f.at(1)), &n) != nil || n.Attrs["uuid"] == "" {
				continue
			}
			o := fields(strings.Split(n.Attrs["c_origin"], ","))
			rz := num(fields(strings.Split(n.Attrs["c_rotation"], ",")).at(2))
			out.ModelUUID = n.Attrs["uuid"]
			if models == "" {
				continue // nowhere to point it
			}
			model = fmt.Sprintf("  (model %s (offset (xyz %s %s %s)) (scale (xyz 1 1 1)) (rotate (xyz 0 0 %s)))\n",
				kicad.Quote(models+"/"+name+".step"), mm(px(o.at(0))), mm(-py(o.at(1))), mm(num(n.Attrs["z"])*unit), mm(-rz))
		}
	}
	if len(pads) == 0 {
		return Footprint{}, errors.New("the part's footprint has no pads")
	}
	const margin = 0.25
	var b strings.Builder
	fmt.Fprintf(&b, "(footprint %s\n  (version 20250114)\n  (generator \"copperline\")\n  (layer \"F.Cu\")\n", kicad.Quote(name))
	fmt.Fprintf(&b, "  (descr %s)\n", kicad.Quote(fmt.Sprintf("%s, %s. Converted from the JLCEDA/EasyEDA Official Library (https://lceda.cn/, https://easyeda.com).", d.Result.Title, pd.Title)))
	fmt.Fprintf(&b, "  (property \"Reference\" \"REF**\" (at 0 %s 0) (layer \"F.SilkS\") (effects (font (size 0.8 0.8) (thickness 0.12))))\n", mm(bb.y0-1))
	fmt.Fprintf(&b, "  (property \"Value\" %s (at 0 %s 0) (layer \"F.Fab\") (effects (font (size 0.8 0.8) (thickness 0.12))))\n", kicad.Quote(name), mm(bb.y1+1))
	b.WriteString("  (attr smd)\n")
	for _, g := range gfx {
		b.WriteString(g + "\n")
	}
	fmt.Fprintf(&b, "  (fp_rect (start %s %s) (end %s %s) (stroke (width 0.05) (type solid)) (fill no) (layer \"F.CrtYd\"))\n", mm(bb.x0-margin), mm(bb.y0-margin), mm(bb.x1+margin), mm(bb.y1+margin))
	for _, p := range pads {
		b.WriteString(p + "\n")
	}
	b.WriteString(model)
	b.WriteString("  (embedded_fonts no)\n)\n")
	out.Text, out.Pads = b.String(), len(pads)
	return out, nil
}
