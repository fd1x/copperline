package spec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const boardSrc = `groups:
  - name: Power
    parts:
      # The battery.
      - ref: J1
        value: Battery (JST PH)
        lcsc: C295747   # PH, side entry
        footprint: "Connector_JST:JST_PH"
      - {ref: C1, value: 47µF, pins: [VBAT, GND], lcsc: C16780, at: [bottom, 1, 2, 0]}
      - {ref: C2, value: 33pF, lcsc: "C1562"}
      - {ref: U1, value: XIAO, lcsc: "102010671"}
      - {ref: U2, value: Done, lcsc: C9667, mpn: ADXL345BCCZ-RL7}
`

const configSrc = `passives:
  R:
    symbol: "Device:R"
    lcsc: {"100": C25076, 10k: C25744}   # UNI-ROYAL
    footprint: "Resistor_SMD:R_0402_1005Metric"
  C: {symbol: "Device:C", lcsc: {47µF: C16780, 1nF: C1523}, mpn: {1nF: 0402B102K500NT}}
  L:
    lcsc:
      560nH: C139215
`

var mpns = map[string]string{
	"C295747": "S2B-PH-SM4-TB(LF)(SN)",
	"C16780":  "CL21A476MQYNNNE",
	"C1562":   "0402CG330J500NT",
	"C25076":  "0402WGF1000TCE",
	"C25744":  "0402WGF1002TCE",
	"C139215": "CMI160808VR56KT",
	"C9667":   "WRONG",
	"C1523":   "WRONG",
}

func TestMissingMPNsSkipsSKUsAndPartsThatHaveOne(t *testing.T) {
	got, err := MissingMPNs([]byte(boardSrc))
	require.NoError(t, err)
	assert.Equal(t, []string{"C295747", "C16780", "C1562"}, got)

	got, err = MissingMPNs([]byte(configSrc))
	require.NoError(t, err)
	assert.Equal(t, []string{"C25076", "C25744", "C16780", "C139215"}, got)
}

func TestAddMPNsKeepsCommentsAndLayout(t *testing.T) {
	out, n, err := AddMPNs([]byte(boardSrc), mpns)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.Equal(t, `groups:
  - name: Power
    parts:
      # The battery.
      - ref: J1
        value: Battery (JST PH)
        lcsc: C295747   # PH, side entry
        mpn: S2B-PH-SM4-TB(LF)(SN)
        footprint: "Connector_JST:JST_PH"
      - {ref: C1, value: 47µF, pins: [VBAT, GND], lcsc: C16780, mpn: CL21A476MQYNNNE, at: [bottom, 1, 2, 0]}
      - {ref: C2, value: 33pF, lcsc: "C1562", mpn: 0402CG330J500NT}
      - {ref: U1, value: XIAO, lcsc: "102010671"}
      - {ref: U2, value: Done, lcsc: C9667, mpn: ADXL345BCCZ-RL7}
`, string(out))

	out, n, err = AddMPNs([]byte(configSrc), mpns)
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	assert.Equal(t, `passives:
  R:
    symbol: "Device:R"
    lcsc: {"100": C25076, 10k: C25744}   # UNI-ROYAL
    mpn: {"100": 0402WGF1000TCE, 10k: 0402WGF1002TCE}
    footprint: "Resistor_SMD:R_0402_1005Metric"
  C: {symbol: "Device:C", lcsc: {47µF: C16780, 1nF: C1523}, mpn: {1nF: 0402B102K500NT, 47µF: CL21A476MQYNNNE}}
  L:
    lcsc:
      560nH: C139215
    mpn: {560nH: CMI160808VR56KT}
`, string(out))

	left, err := MissingMPNs(out)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestAddMPNsLeavesUnknownCodes(t *testing.T) {
	out, n, err := AddMPNs([]byte(configSrc), map[string]string{"C25744": "0402WGF1002TCE"})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Contains(t, string(out), "    mpn: {10k: 0402WGF1002TCE}\n")
	left, err := MissingMPNs(out)
	require.NoError(t, err)
	assert.Equal(t, []string{"C25076", "C16780", "C139215"}, left)
}

func TestYAMLScalarQuotesWhatWouldReadBackDifferently(t *testing.T) {
	for _, s := range []string{"0402WGF1002TCE", "MAX98357AETE+T", "100", "1.5", "true", "a, b", "x: y", "#1", "", "it's"} {
		var m map[string]string
		require.NoError(t, yaml.Unmarshal([]byte("{k: "+yamlScalar(s)+"}"), &m), s)
		assert.Equal(t, s, m["k"], s)
	}
	assert.Equal(t, `"100"`, yamlScalar("100"))
	assert.Equal(t, "S2B-PH-SM4-TB(LF)(SN)", yamlScalar("S2B-PH-SM4-TB(LF)(SN)"))
}

func TestBoardFillsInPassiveMPNs(t *testing.T) {
	p := &Project{Passives: map[string]Passive{"R": {Symbol: "Device:R", LCSC: map[string]string{"10k": "C25744"}, MPN: map[string]string{"10k": "0402WGF1002TCE"}}}}
	same := Part{Ref: "R1", Value: "10k"}
	p.fill(&same)
	assert.Equal(t, "0402WGF1002TCE", same.MPN)
	// A part with its own code does not take the table's MPN.
	own := Part{Ref: "R2", Value: "10k", LCSC: "C99"}
	p.fill(&own)
	assert.Empty(t, own.MPN)
}

func TestAddMPNsFillsEmptyOnesAndKeepsAnExistingTable(t *testing.T) {
	const src = `passives:
  R:
    lcsc: {"100": C25076, 10k: C25744, 1k: C11702}
    mpn:
      # Checked by hand.
      "100": 0402WGF1000TCE
      1k: ""
  C: {lcsc: {47µF: C16780}, mpn: {}}
parts:
  - {ref: R1, lcsc: C25744, mpn: }
  - {ref: R2, lcsc: C25744, mpn: "", at: 1}
  - ref: R3
    lcsc: C25744
    mpn:
    at: 2
`
	got, err := MissingMPNs([]byte(src))
	require.NoError(t, err)
	assert.Equal(t, []string{"C25744", "C11702", "C16780"}, got)

	out, n, err := AddMPNs([]byte(src), map[string]string{"C25744": "0402WGF1002TCE", "C11702": "0402WGF1001TCE", "C16780": "CL21A476MQYNNNE"})
	require.NoError(t, err)
	assert.Equal(t, 6, n)
	assert.Equal(t, `passives:
  R:
    lcsc: {"100": C25076, 10k: C25744, 1k: C11702}
    mpn:
      # Checked by hand.
      "100": 0402WGF1000TCE
      1k: 0402WGF1001TCE
      10k: 0402WGF1002TCE
  C: {lcsc: {47µF: C16780}, mpn: {47µF: CL21A476MQYNNNE}}
parts:
  - {ref: R1, lcsc: C25744, mpn: 0402WGF1002TCE }
  - {ref: R2, lcsc: C25744, mpn: 0402WGF1002TCE, at: 1}
  - ref: R3
    lcsc: C25744
    mpn: 0402WGF1002TCE
    at: 2
`, string(out))
}

func TestAddMPNsTakesNullsAndTrailingCommas(t *testing.T) {
	const src = `R: {lcsc: {10k: C25744, 1k: C11702}, mpn: {10k: X, }}
C:
  lcsc: {1nF: C1523}
  mpn: {1nF: ~}
parts:
  - {ref: R1, lcsc: C25744, mpn: null}
  - {ref: R2, lcsc: C25744, mpn: ~, at: 1}
`
	got, err := MissingMPNs([]byte(src))
	require.NoError(t, err)
	assert.Equal(t, []string{"C11702", "C1523", "C25744"}, got)

	out, n, err := AddMPNs([]byte(src), map[string]string{"C25744": "A", "C11702": "B", "C1523": "C"})
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	assert.Equal(t, `R: {lcsc: {10k: C25744, 1k: C11702}, mpn: {10k: X, 1k: B }}
C:
  lcsc: {1nF: C1523}
  mpn: {1nF: C}
parts:
  - {ref: R1, lcsc: C25744, mpn: A}
  - {ref: R2, lcsc: C25744, mpn: A, at: 1}
`, string(out))
}
