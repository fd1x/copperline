package kicad

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"github.com/fd1x/copperline/internal/spec"
)

type netClass struct {
	Name           string  `json:"name"`
	Clearance      float64 `json:"clearance"`
	TrackWidth     float64 `json:"track_width"`
	ViaDiameter    float64 `json:"via_diameter"`
	ViaDrill       float64 `json:"via_drill"`
	MicroviaDia    float64 `json:"microvia_diameter"`
	MicroviaDrill  float64 `json:"microvia_drill"`
	DiffPairGap    float64 `json:"diff_pair_gap"`
	DiffPairWidth  float64 `json:"diff_pair_width"`
	DiffPairViaGap float64 `json:"diff_pair_via_gap"`
	WireWidth      int     `json:"wire_width"`
	BusWidth       int     `json:"bus_width"`
	LineStyle      int     `json:"line_style"`
	PCBColor       string  `json:"pcb_color"`
	SchematicColor string  `json:"schematic_color"`
	Priority       int     `json:"priority"`
}

type pattern struct {
	NetClass string `json:"netclass"`
	Pattern  string `json:"pattern"`
}

type proRules struct {
	MinClearance       float64 `json:"min_clearance"`
	MinTrackWidth      float64 `json:"min_track_width"`
	MinViaDiameter     float64 `json:"min_via_diameter"`
	MinViaAnnularWidth float64 `json:"min_via_annular_width"`
	MinThroughHole     float64 `json:"min_through_hole_diameter"`
	MinHoleToHole      float64 `json:"min_hole_to_hole"`
	MinHoleClearance   float64 `json:"min_hole_clearance"`
	MinCopperEdge      float64 `json:"min_copper_edge_clearance"`
	MinSilkClearance   float64 `json:"min_silk_clearance"`
	MinTextHeight      float64 `json:"min_text_height"`
	MinTextThickness   float64 `json:"min_text_thickness"`
}

type proFile struct {
	Board struct {
		DesignSettings struct {
			Defaults map[string]float64 `json:"defaults"`
			Rules    proRules           `json:"rules"`
		} `json:"design_settings"`
	} `json:"board"`
	NetSettings struct {
		Classes []netClass `json:"classes"`
		Meta    struct {
			Version int `json:"version"`
		} `json:"meta"`
		Patterns []pattern `json:"netclass_patterns"`
	} `json:"net_settings"`
	Meta struct {
		Filename string `json:"filename"`
		Version  int    `json:"version"`
	} `json:"meta"`
}

// projectFile is <board>.kicad_pro: the design rules and net classes DRC
// checks against, from the board's rules. Fab limits that the spec does not
// set are those of the cheap two-layer services (JLCPCB, Seeed, Aisler).
func projectFile(b *spec.Board) ([]byte, error) {
	r := b.Rules
	minTrack := r.MinTrack
	if minTrack == 0 {
		minTrack = r.Track
	}
	class := func(name string, track float64, prio int) netClass {
		return netClass{Name: name, Clearance: r.Clearance, TrackWidth: track, ViaDiameter: r.Via.Diameter, ViaDrill: r.Via.Drill,
			MicroviaDia: 0.3, MicroviaDrill: 0.1, DiffPairGap: 0.25, DiffPairWidth: 0.2, DiffPairViaGap: 0.25,
			WireWidth: 6, BusWidth: 12, PCBColor: "rgba(0, 0, 0, 0.000)", SchematicColor: "rgba(0, 0, 0, 0.000)", Priority: prio}
	}
	var p proFile
	p.Board.DesignSettings.Defaults = map[string]float64{"copper_line_width": 0.2, "silk_line_width": 0.15, "silk_text_size_h": 0.8, "silk_text_size_v": 0.8, "silk_text_thickness": 0.15}
	p.Board.DesignSettings.Rules = proRules{MinClearance: r.Clearance, MinTrackWidth: minTrack, MinViaDiameter: math.Min(0.5, r.Via.Diameter), MinViaAnnularWidth: math.Min(0.1, (r.Via.Diameter-r.Via.Drill)/2),
		MinThroughHole: math.Min(0.3, r.Via.Drill), MinHoleToHole: 0.25, MinHoleClearance: 0.2, MinCopperEdge: 0.3, MinTextHeight: 0.8, MinTextThickness: 0.12}
	p.NetSettings.Classes = []netClass{class("Default", r.Track, 2147483647)}
	names := make([]string, 0, len(r.Classes))
	for n := range r.Classes {
		names = append(names, n)
	}
	sort.Strings(names)
	for i, n := range names {
		c := r.Classes[n]
		p.NetSettings.Classes = append(p.NetSettings.Classes, class(n, c.Track, i))
		for _, net := range c.Nets {
			p.NetSettings.Patterns = append(p.NetSettings.Patterns, pattern{n, "/" + net})
		}
	}
	p.NetSettings.Meta.Version = 4
	p.Meta.Filename = b.Name + ".kicad_pro"
	p.Meta.Version = 3
	out, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%s.kicad_pro: %w", b.Name, err)
	}
	return append(out, '\n'), nil
}

func libTables(lib string) (fp, sym string) {
	fp = fmt.Sprintf("(fp_lib_table\n  (version 7)\n  (lib (name %q) (type \"KiCad\") (uri \"${KIPRJMOD}/%s.pretty\") (options \"\") (descr \"Footprints of this folder's boards\"))\n)\n", lib, lib)
	sym = fmt.Sprintf("(sym_lib_table\n  (version 7)\n  (lib (name %q) (type \"KiCad\") (uri \"${KIPRJMOD}/%s.kicad_sym\") (options \"\") (descr \"Symbols of this folder's boards\"))\n)\n", lib, lib)
	return fp, sym
}
