package spec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestLoadReadsTheProject(t *testing.T) {
	p, err := Load("testdata/ok")
	require.NoError(t, err)
	assert.Equal(t, "demo", p.Library.Name)
	assert.Equal(t, "${DEMO_MODELS}", p.Library.Models)
	assert.Equal(t, []string{"demo"}, p.Boards)
	require.Len(t, p.Coils, 1)
	assert.Equal(t, 2, p.Coils[0].Turns)
}

func TestBoardFillsInPassives(t *testing.T) {
	p, err := Load("testdata/ok")
	require.NoError(t, err)
	b, err := p.Board("demo")
	require.NoError(t, err)

	parts := map[string]Part{}
	for _, part := range b.Parts() {
		parts[part.Ref] = part
	}
	assert.Equal(t, "Device:R", parts["R1"].Symbol.Stock)
	assert.Equal(t, "Resistor_SMD:R_0402_1005Metric", parts["R1"].Footprint)
	assert.Equal(t, "C25744", parts["R1"].LCSC)
	assert.Equal(t, Pins{"1": "VIN", "2": "SENSE"}, parts["R1"].Pins)
	// A value with its own footprint gets it.
	assert.Equal(t, "Capacitor_SMD:C_0805_2012Metric", parts["C1"].Footprint)
	// A value the table does not price stays without a part number.
	assert.Empty(t, parts["C2"].LCSC)
	assert.Equal(t, NC, parts["C2"].Pins["2"])
	assert.True(t, parts["C2"].DNP)
	assert.Equal(t, "Power", parts["J1"].Group)
	assert.True(t, parts["J1"].At.Bottom)
	assert.InDelta(t, 180, parts["J1"].At.Rot, 1e-9)
	assert.Equal(t, "Conn_2", parts["J1"].Symbol.Name)
	assert.True(t, parts["J1"].InBOM())
}

func TestBoardRefusesOneNotListed(t *testing.T) {
	p, err := Load("testdata/ok")
	require.NoError(t, err)
	_, err = p.Board("other")
	require.ErrorContains(t, err, `no board "other"`)
}

func TestNetsCountsConnectedPinsOnly(t *testing.T) {
	p, err := Load("testdata/ok")
	require.NoError(t, err)
	b, err := p.Board("demo")
	require.NoError(t, err)
	n := b.Nets()
	assert.Equal(t, 3, n["VIN"])
	assert.Equal(t, 2, n["GND"])
	assert.NotContains(t, n, NC)
}

// writeProject puts a one-board project with the given board file in a temp dir.
func writeProject(t *testing.T, board string) *Project {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("library: {name: x}\nboards: [b]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yml"), []byte(board), 0o600))
	p, err := Load(dir)
	require.NoError(t, err)
	return p
}

const okRules = "outline: {width: 10, height: 10}\nrules: {clearance: 0.15, track: 0.15, via: {diameter: 0.6, drill: 0.3}}\n"

func TestBoardChecks(t *testing.T) {
	part := func(ref string) string {
		return "      - {ref: " + ref + ", value: x, footprint: \"a:b\", symbol: \"Device:R\", pins: [A, GND], at: [top, 1, 1, 0]}\n"
	}
	for name, tc := range map[string]struct{ board, want string }{
		"duplicate ref":    {okRules + "groups:\n  - name: g\n    parts:\n" + part("R1") + part("R1"), "R1 appears twice"},
		"pour on no pin":   {okRules + "pour: VCC\ngroups:\n  - name: g\n    parts:\n" + part("R1"), "pour net VCC"},
		"one plane":        {okRules + "planes: [A]\ngroups:\n  - name: g\n    parts:\n" + part("R1"), "planes needs two nets"},
		"plane on no pin":  {okRules + "planes: [A, VCC]\ngroups:\n  - name: g\n    parts:\n" + part("R1"), "plane net VCC"},
		"footprint no lib": {okRules + "groups:\n  - name: g\n    parts:\n      - {ref: R1, value: x, footprint: b, symbol: \"Device:R\", pins: [A, B], at: [top, 1, 1, 0]}\n", "library:name"},
		"no outline":       {"rules: {clearance: 0.15, track: 0.15, via: {diameter: 0.6, drill: 0.3}}\n", "outline"},
		"via inside drill": {"outline: {width: 10, height: 10}\nrules: {clearance: 0.15, track: 0.15, via: {diameter: 0.3, drill: 0.3}}\n", "via wider"},
		"class on no pin":  {okRules + "groups:\n  - name: g\n    parts:\n" + part("R1"), ""},
		"preroute one pt":  {okRules + "preroutes: [{net: A, layer: F.Cu, width: 0.2, points: [[1, 1]]}]\ngroups:\n  - name: g\n    parts:\n" + part("R1"), "preroute on A"},
		"group twice":      {okRules + "groups:\n  - name: g\n    parts:\n" + part("R1") + "  - name: g\n    parts:\n" + part("R2"), `group "g" appears twice`},
		"unknown field":    {okRules + "colour: blue\n", "colour"},
		"bad side":         {okRules + "groups:\n  - name: g\n    parts:\n      - {ref: R1, value: x, footprint: \"a:b\", symbol: \"Device:R\", pins: [A, B], at: [left, 1, 1, 0]}\n", "top or bottom"},
		"short placement":  {okRules + "groups:\n  - name: g\n    parts:\n      - {ref: R1, value: x, footprint: \"a:b\", symbol: \"Device:R\", pins: [A, B], at: [top, 1]}\n", "at must be"},
	} {
		t.Run(name, func(t *testing.T) {
			p := writeProject(t, tc.board)
			_, err := p.Board("b")
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLoadRefusesABadCoil(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("library: {name: x}\nboards: [b]\ncoils: [{name: c, turns: 10, outer: 10, width: 0.5, pitch: 1}]\n"), 0o600))
	_, err := Load(dir)
	require.ErrorContains(t, err, `coil "c"`)
}

func TestLoadNeedsALibraryAndBoards(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("boards: [b]\n"), 0o600))
	_, err := Load(dir)
	require.ErrorContains(t, err, "library.name")

	require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("library: {name: x}\n"), 0o600))
	_, err = Load(dir)
	require.ErrorContains(t, err, "no boards")
}

func TestPinsRejectsAScalar(t *testing.T) {
	var p Pins
	require.Error(t, yaml.Unmarshal([]byte("A"), &p))
}

func TestSymbolPinName(t *testing.T) {
	s := Symbol{Left: []string{"1 VDD", "2 GND"}, Right: []string{"MP MP"}}
	assert.Equal(t, "VDD", s.PinName("1"))
	assert.Equal(t, "MP", s.PinName("MP"))
	assert.Equal(t, "7", s.PinName("7"))
}

func TestBoardRefusesANetInTwoClasses(t *testing.T) {
	p := writeProject(t, okRules[:len(okRules)-len("via: {diameter: 0.6, drill: 0.3}}\n")]+"via: {diameter: 0.6, drill: 0.3}, classes: {A: {track: 0.2, nets: [A]}, B: {track: 0.3, nets: [A]}}}\n"+
		"groups:\n  - name: g\n    parts:\n      - {ref: R1, value: x, footprint: \"a:b\", symbol: \"Device:R\", pins: [A, GND], at: [top, 1, 1, 0]}\n")
	_, err := p.Board("b")
	require.ErrorContains(t, err, "net A is in classes A and B")
}

func TestBoardRefusesANetNameTheRouterCannotRead(t *testing.T) {
	p := writeProject(t, okRules+"groups:\n  - name: g\n    parts:\n      - {ref: R1, value: x, footprint: \"a:b\", symbol: \"Device:R\", pins: [\"A B\", GND], at: [top, 1, 1, 0]}\n")
	_, err := p.Board("b")
	require.ErrorContains(t, err, `net "A B"`)
}

func TestBoardChecksTrackRules(t *testing.T) {
	rules := func(r string) string {
		return "outline: {width: 10, height: 10}\nrules: {clearance: 0.15, track: 0.15, via: {diameter: 0.6, drill: 0.3}" + r + "}\n"
	}
	_, err := writeProject(t, rules(", min_track: 0.2")).Board("b")
	require.ErrorContains(t, err, "min_track")
	_, err = writeProject(t, rules(", classes: {P: {nets: []}}")).Board("b")
	require.ErrorContains(t, err, "class P needs a track width")
	_, err = writeProject(t, rules(", classes: {P: {track: 0.15, via_room: 0.6, nets: []}}")).Board("b")
	require.ErrorContains(t, err, "via_room must be wider than the via")
	b, err := writeProject(t, rules("")).Board("b")
	require.NoError(t, err)
	assert.InDelta(t, 0.15, b.Rules.MinTrack, 1e-9, "min_track defaults to track")
}

func TestBoardRefusesSquareBracketsInANetName(t *testing.T) {
	p := writeProject(t, okRules+"groups:\n  - name: g\n    parts:\n      - {ref: R1, value: x, footprint: \"a:b\", symbol: \"Device:R\", pins: [\"A[0]\", GND], at: [top, 1, 1, 0]}\n")
	_, err := p.Board("b")
	require.ErrorContains(t, err, `net "A[0]"`)
}

func TestLoadExpandsFootprintRows(t *testing.T) {
	p, err := Load("testdata/ok")
	require.NoError(t, err)
	require.Len(t, p.Footprints, 1)
	f := p.Footprints[0]
	assert.True(t, f.IsSMD())
	require.Len(t, f.Pads, 6, "a row of three, a ring, a slotted pad and one more")
	var nums []string
	for _, pd := range f.Pads {
		nums = append(nums, pd.Num)
	}
	assert.Equal(t, []string{"1", "2", "3", "4", "MP", "5"}, nums)
	assert.Equal(t, Point{1.5, -1.2}, *f.Pads[2].At)
	assert.Equal(t, "roundrect", f.Pads[2].Shape)
	assert.Equal(t, "rect", f.Pads[5].Shape, "rect by default")
	assert.Equal(t, Drill{W: 0.9, H: 0.6}, *f.Pads[4].Drill)
	assert.Equal(t, Drill{W: 0.5, H: 0.5}, f.Holes[0].Drill)
	assert.False(t, f.Pads[5].HasPaste())
	assert.True(t, f.Pads[3].HasPaste(), "a ring is soldered")
	assert.True(t, f.Pads[0].HasPaste())
}

func TestRowCountsDown(t *testing.T) {
	f := Footprint{Name: "x", Body: Point{1, 1}, Pads: []Pad{{Row: &Row{Num: "A4", Count: 3, Step: Point{0, 1}, NumStep: -1}, Size: Point{0.5, 0.5}}}}
	require.NoError(t, f.expand())
	require.NoError(t, f.check())
	assert.Equal(t, "A2", f.Pads[2].Num)
	assert.Equal(t, Point{0, 2}, *f.Pads[2].At)
}

func TestLoadRefusesABadFootprint(t *testing.T) {
	const pad = `{num: "1", at: [0, 0], size: [1, 1]}`
	fp := func(body, pads string) string {
		return "footprints: [{name: f, body: " + body + ", pads: [" + pads + "]}]\n"
	}
	for name, tc := range map[string]struct{ yml, want string }{
		"no name":        {"footprints: [{body: [1, 1], pads: [" + pad + "]}]\n", `footprint ""`},
		"name is a path": {"footprints: [{name: a/b, body: [1, 1], pads: [" + pad + "]}]\n", "not a path"},
		"coil's name":    {"coils: [{name: f, turns: 1, outer: 10, width: 0.5, pitch: 1}]\n" + fp("[1, 1]", pad), "already taken"},
		"twice":          {"footprints: [{name: f, body: [1, 1], pads: [" + pad + "]}, {name: f, body: [1, 1], pads: [" + pad + "]}]\n", "already taken"},
		"no body":        {fp("[0, 1]", pad), "body"},
		"no num":         {fp("[1, 1]", `{at: [0, 0], size: [1, 1]}`), "pad 1 needs num and at"},
		"no at":          {fp("[1, 1]", `{num: "1", size: [1, 1]}`), "pad 1 needs num and at"},
		"no size":        {fp("[1, 1]", `{num: "1", at: [0, 0]}`), "pad 1 needs a size"},
		"bad shape":      {fp("[1, 1]", `{num: "1", at: [0, 0], size: [1, 1], shape: star}`), "not \"star\""},
		"drill too big":  {fp("[1, 1]", `{num: "1", at: [0, 0], size: [1, 1], drill: 1}`), "smaller than the pad"},
		"slot too long":  {fp("[1, 1]", `{num: "1", at: [0, 0], size: [2, 1], drill: [1.5, 1.2]}`), "smaller than the pad"},
		"flat ring":      {fp("[1, 1]", `{num: "1", at: [0, 0], ring: {outer: 1, inner: 1}}`), "ring needs"},
		"overlap":        {fp("[1, 1]", pad+", "+`{num: "2", at: [0.5, 0], size: [1, 1]}`), "pads 1 and 2 overlap"},
		"same pad twice": {fp("[1, 1]", pad+", "+pad), "pads 1 and 1 overlap"},
		"row into pad":   {fp("[1, 1]", pad+`, {row: {num: "2", count: 2, at: [2, 0], step: [-2, 0]}, size: [1, 1]}`), "pads 1 and 3 overlap"},
		"turned overlap": {fp("[1, 1]", pad+", "+`{num: "2", at: [1.15, 0], size: [1, 1], rot: 45}`), "pads 1 and 2 overlap"},
		"circle in rect": {fp("[1, 1]", pad+", "+`{num: "2", at: [0.7, 0.2], size: [0.6, 0.6], shape: circle}`), "pads 1 and 2 overlap"},
		"row letters":    {fp("[1, 1]", `{row: {num: "A", count: 2, at: [0, 0], step: [2, 0]}, size: [1, 1]}`), "must end in a number"},
		"row and num":    {fp("[1, 1]", `{num: "1", row: {num: "1", count: 2, at: [0, 0], step: [2, 0]}, size: [1, 1]}`), "inside row"},
		"hole no drill":  {"footprints: [{name: f, body: [1, 1], pads: [" + pad + "], holes: [{at: [3, 0]}]}]\n", "hole 1"},
		"unknown field":  {fp("[1, 1]", `{num: "1", at: [0, 0], size: [1, 1], colour: red}`), "colour"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("library: {name: x}\nboards: [b]\n"+tc.yml), 0o600))
			_, err := Load(dir)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestPadsMayTouchAndRepeatMountingNumbers(t *testing.T) {
	dir := t.TempDir()
	yml := `footprints: [{name: f, body: [4, 1], pads: [{num: "1", at: [0, 0], size: [1, 1]}, {num: "2", at: [1, 0], size: [1, 1]}, {num: MP, at: [-3, 0], size: [1, 1]}, {num: MP, at: [3, 0], size: [1, 1]}]}]`
	require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("library: {name: x}\nboards: [b]\n"+yml+"\n"), 0o600))
	_, err := Load(dir)
	require.NoError(t, err)
}

func TestRoundPadsOnADiagonalDoNotOverlap(t *testing.T) {
	// Each pair's boxes overlap, but 1 and 2 are 1.13 mm apart and 1 mm across, and 5 stays 0.35 mm from 4's corner with a 0.3 mm radius.
	dir := t.TempDir()
	yml := `footprints: [{name: f, body: [2, 2], pads: [{num: "1", at: [0, 0], size: [1, 1], shape: circle}, {num: "2", at: [0.8, 0.8], size: [1, 1], shape: circle}, {num: "3", at: [-1.4, 0], ring: {outer: 1, inner: 0.5}}, {num: "4", at: [-2.4, 2], size: [1, 1]}, {num: "5", at: [-1.65, 2.75], size: [0.6, 0.6], shape: circle}]}]`
	require.NoError(t, os.WriteFile(filepath.Join(dir, ConfigFile), []byte("library: {name: x}\nboards: [b]\n"+yml+"\n"), 0o600))
	_, err := Load(dir)
	require.NoError(t, err)
}
