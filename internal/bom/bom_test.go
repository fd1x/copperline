package bom

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fd1x/copperline/internal/spec"
)

func TestDesignatorsJoinRunsOfThreeOrMore(t *testing.T) {
	assert.Equal(t, "C1,C2", Designators([]string{"C1", "C2"}))
	assert.Equal(t, "C3,C6-C8,C10,C15,C16", Designators([]string{"C3", "C6", "C7", "C8", "C10", "C15", "C16"}))
	assert.Equal(t, "R3,R9-R12", Designators([]string{"R3", "R9", "R10", "R11", "R12"}))
	assert.Equal(t, "SW1", Designators([]string{"SW1"}))
}

func TestSeeedGroupsAsKiCadDoes(t *testing.T) {
	no := false
	parts := []spec.Part{
		{Ref: "R10", Value: "10k", Footprint: "R", LCSC: "C25744", MPN: "0402WGF1002TCE"},
		{Ref: "R3", Value: "10k", Footprint: "R", LCSC: "C25744", MPN: "0402WGF1002TCE"},
		{Ref: "R9", Value: "10k", Footprint: "R", LCSC: "C25744", MPN: "0402WGF1002TCE"},
		{Ref: "R11", Value: "10k", Footprint: "R", LCSC: "C25744", MPN: "0402WGF1002TCE"},
		{Ref: "J3", Value: "Motor", Footprint: "J", LCSC: "C160402", MPN: "SM02B-SRSS-TB(LF)(SN)"},
		{Ref: "J4", Value: "Speaker", Footprint: "J", LCSC: "C160402", MPN: "SM02B-SRSS-TB(LF)(SN)"},
		{Ref: "U1", Value: "XIAO", Footprint: "U", LCSC: "102010671"},
		{Ref: "C5", Value: "DNP", LCSC: "C39122", DNP: true},
		{Ref: "L1", Value: "Coil", BOM: &no},
		{Ref: "J10", Value: `Odd "one"`, Footprint: "J", MPN: "X1"},
		{Ref: "J11", Value: `Odd "one"`, Footprint: "J", MPN: "X2"},
	}
	lines, err := Group(parts)
	require.NoError(t, err)
	var b strings.Builder
	require.NoError(t, Seeed(&b, lines))
	assert.Equal(t, `Designator,Manufacturer Part Number or Seeed SKU,Qty,Link
"J3","SM02B-SRSS-TB(LF)(SN)",1,https://www.lcsc.com/product-detail/C160402.html
"J4","SM02B-SRSS-TB(LF)(SN)",1,https://www.lcsc.com/product-detail/C160402.html
"J10","X1",1,
"J11","X2",1,
"R3,R9-R11","0402WGF1002TCE",4,https://www.lcsc.com/product-detail/C25744.html
"U1","102010671",1,https://www.seeedstudio.com/
`, b.String())
}

func TestGroupWantsAnMPNForEveryPart(t *testing.T) {
	_, err := Group([]spec.Part{{Ref: "R1", LCSC: "C25744"}, {Ref: "J1"}})
	require.ErrorContains(t, err, "R1 (C25744) has no mpn; run copperline parts mpn")
	require.ErrorContains(t, err, "J1 has neither")
}
