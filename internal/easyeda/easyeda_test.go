package easyeda

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertWritesPadsArtAndModel(t *testing.T) {
	raw, err := os.ReadFile("testdata/part.json")
	require.NoError(t, err)
	fp, err := Convert(raw, "Demo", map[string]string{"3": "GND"}, "${MODELS}")
	require.NoError(t, err)

	assert.Equal(t, 5, fp.Pads, "four pads and a hole")
	assert.Equal(t, "0123456789abcdef0123456789abcdef", fp.ModelUUID)
	for _, want := range []string{
		`(footprint "Demo"`,
		`(pad "1" smd rect (at 0 -2.54 0) (size 1.016 1.524)`,
		// EasyEDA turns counter-clockwise, KiCad clockwise.
		`(pad "2" smd oval (at 2.54 0 -90)`,
		`(pad "GND" smd custom`,
		`(pad "4" thru_hole circle (at 5.08 5.08 0) (size 1.524 1.524) (drill 0.762)`,
		`(pad "" np_thru_hole circle (at 0 5.08)`,
		`(layer "F.SilkS")`,
		`(fp_circle (center -3.81 -3.81)`,
		`(model "${MODELS}/Demo.step" (offset (xyz 0 0 0.508))`,
		"(rotate (xyz 0 0 -90))",
		"JLCEDA/EasyEDA Official Library (https://lceda.cn/, https://easyeda.com)",
	} {
		assert.Contains(t, fp.Text, want)
	}
	assert.Equal(t, 1, strings.Count(fp.Text, "(fp_line"), "art on other layers is left out")
	assert.Contains(t, fp.Text, `(layer "F.CrtYd")`)
}

func TestConvertRefusesWhatIsNotAFootprint(t *testing.T) {
	_, err := Convert([]byte("not json"), "x", nil, "")
	require.Error(t, err)
	_, err = Convert([]byte(`{"result": {}}`), "x", nil, "")
	require.ErrorContains(t, err, "no footprint")
	_, err = Convert([]byte(`{"result": {"packageDetail": {"dataStr": {"shape": ["TRACK~1~3~~0 0 1 1"]}}}}`), "x", nil, "")
	require.ErrorContains(t, err, "no pads")
	_, err = Convert([]byte(`{"result": {"packageDetail": {"dataStr": {"shape": ["PAD~STAR~0~0~1~1~1~g~1"]}}}}`), "x", nil, "")
	require.ErrorContains(t, err, `"STAR"`)
}

func TestConvertSurvivesShortShapes(t *testing.T) {
	_, err := Convert([]byte(`{"result": {"packageDetail": {"dataStr": {"shape": ["PAD~RECT", "HOLE", "CIRCLE", "SVGNODE~{"]}}}}`), "x", nil, "")
	require.NoError(t, err)
}

func FuzzConvert(f *testing.F) {
	raw, err := os.ReadFile("testdata/part.json")
	require.NoError(f, err)
	f.Add(string(raw))
	f.Add(`{"result": {"packageDetail": {"dataStr": {"shape": ["PAD~RECT~0~0~1~1~1~g~1"]}}}}`)
	f.Fuzz(func(_ *testing.T, s string) {
		_, _ = Convert([]byte(s), "x", nil, "")
	})
}

func TestFetchChecksItsInputBeforeAskingAnyone(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("no request should be made")
		return nil, nil
	})}
	_, err := Fetch(context.Background(), c, "C123; rm")
	require.ErrorContains(t, err, "not an LCSC part number")
	_, err = FetchModel(context.Background(), c, "../etc")
	require.ErrorContains(t, err, "not an EasyEDA model id")
}

func TestFetchReportsAFailedRequest(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "/api/products/C9667/components", r.URL.Path)
		return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Body: http.NoBody}, nil
	})}
	_, err := Fetch(context.Background(), c, "C9667")
	require.ErrorContains(t, err, "403")
}

func TestFetchReturnsTheBody(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: nopCloser{strings.NewReader("STEP")}}, nil
	})}
	b, err := FetchModel(context.Background(), c, "0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	assert.Equal(t, "STEP", string(b))
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

func TestFetchRefusesAnOversizedResponse(t *testing.T) {
	prev := maxBody
	maxBody = 3
	t.Cleanup(func() { maxBody = prev })
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: nopCloser{strings.NewReader("STEP")}}, nil
	})}
	_, err := FetchModel(context.Background(), c, "0123456789abcdef0123456789abcdef")
	require.ErrorContains(t, err, "larger than")
}

func TestConvertWithoutAModelsPathWritesNoModel(t *testing.T) {
	raw, err := os.ReadFile("testdata/part.json")
	require.NoError(t, err)
	fp, err := Convert(raw, "Demo\tTab", nil, "")
	require.NoError(t, err)
	assert.NotContains(t, fp.Text, "(model ")
	assert.NotEmpty(t, fp.ModelUUID, "the model can still be fetched")
	assert.Contains(t, fp.Text, "(footprint \"Demo\tTab\"", "a tab is written as itself, as KiCad reads it")
}
