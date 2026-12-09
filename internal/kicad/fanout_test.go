package kicad

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fd1x/copperline/internal/spec"
)

// A QFN-like part: an exposed ground pad, a row of pins above it that runs past its corner, and pins round the rest.
func TestAGroundPinPastTheExposedPadsCornerGetsNoStub(t *testing.T) {
	bd := &builder{b: &spec.Board{Pour: "GND", Outline: spec.Outline{Width: 20, Height: 20}, Rules: spec.Rules{Via: spec.Via{Diameter: 0.6, Drill: 0.3}}}}
	pin := func(num, net string, x, y float64) placedPad {
		return placedPad{ref: "U", num: num, net: net, x: x, y: y, shape: "rect", w: 0.25, h: 0.6, layers: []string{"F.Cu"}}
	}
	pads := []placedPad{{ref: "U", num: "33", net: "GND", x: 110, y: 110, shape: "rect", w: 3.4, h: 3.4, layers: []string{"F.Cu"}}}
	// Top row at y 107.6: the first pin is past the pad's left edge (108.3), the second is above it.
	pads = append(pads, pin("1", "GND", 108.25, 107.6), pin("2", "SCL", 108.75, 107.6), pin("3", "GND", 109.25, 107.6))
	// The rest balances it round the pad's middle, where the exposed pad is found.
	pads = append(pads, pin("4", "N", 110.75, 112.4), pin("5", "N", 111.25, 112.4), pin("6", "N", 111.75, 112.4))
	for i := range 5 {
		pads = append(pads, pin("x", "N", 107.6, 109+0.5*float64(i)), pin("y", "N", 112.4, 109+0.5*float64(i)))
	}
	segs, _ := bd.fanout(pads)
	require.Len(t, segs, 1, "only the pin above the pad")
	s := segs[0]
	assert.InDelta(t, 109.25, s.x0, 1e-9)
	assert.InDelta(t, s.x0, s.x1, 1e-9, "straight down onto the pad")
	assert.Greater(t, s.y1, 108.3)
}

func TestALoneGroundViaKeepsOutOfAKeepout(t *testing.T) {
	bd := &builder{b: &spec.Board{Pour: "GND", Outline: spec.Outline{Width: 20, Height: 20}, Keepouts: [][4]float64{{105, 105, 110, 110}}}}
	assert.False(t, bd.viaFits(107, 107, nil, nil, nil, 0.3), "inside")
	assert.False(t, bd.viaFits(110.4, 107, nil, nil, nil, 0.3), "too close to its edge")
	assert.True(t, bd.viaFits(112, 107, nil, nil, nil, 0.3), "clear of it")
}
