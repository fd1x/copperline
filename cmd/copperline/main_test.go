package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fd1x/go-cli-app/buildinfo"
	"github.com/fd1x/go-cli-app/config"
)

func root() *testRoot {
	cfg := config.New(envPrefix, setDefaults)
	return &testRoot{cfg: cfg}
}

type testRoot struct{ cfg *config.Config }

func (r *testRoot) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newRoot(r.cfg)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestNewRootCarriesEverySubcommand(t *testing.T) {
	cmd := newRoot(config.New(envPrefix, setDefaults))
	var got []string
	for _, c := range cmd.Commands() {
		got = append(got, c.Name())
	}
	assert.ElementsMatch(t, []string{"board", "build", "footprint", "library", "parts", "schematic", "version"}, got)
	assert.True(t, cmd.SilenceUsage)
	assert.True(t, cmd.SilenceErrors)
}

func TestVersionPrintsBuildInfo(t *testing.T) {
	prev := buildinfo.Version
	buildinfo.Version = "v20261202-test"
	t.Cleanup(func() { buildinfo.Version = prev })
	out, err := root().run(t, "version")
	require.NoError(t, err)
	assert.Contains(t, out, "v20261202-test")
}

func TestLibraryAndSchematicBuild(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("../../internal/kicad/testdata/demo")))
	share, err := filepath.Abs("../../internal/kicad/testdata/share")
	require.NoError(t, err)
	t.Setenv("COPPERLINE_KICAD_SHARE", share)

	_, err = root().run(t, "--dir", dir, "library", "build")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "demo.kicad_sym"))

	_, err = root().run(t, "--dir", dir, "schematic", "build", "demo")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "demo.kicad_sch"))

	_, err = root().run(t, "--dir", dir, "schematic", "build", "nope")
	require.ErrorContains(t, err, `no board "nope"`)
}

func TestRouteNeedsFreerouting(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("../../internal/kicad/testdata/demo")))
	share, err := filepath.Abs("../../internal/kicad/testdata/share")
	require.NoError(t, err)
	t.Setenv("COPPERLINE_KICAD_SHARE", share)
	t.Setenv("COPPERLINE_FREEROUTING_JAR", "")
	_, err = root().run(t, "--dir", dir, "board", "route", "demo")
	require.ErrorContains(t, err, "no Freerouting jar")
}

func TestFootprintImportWantsPadRenamesAsOldEqualsNew(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("../../internal/kicad/testdata/demo")))
	_, err := root().run(t, "--dir", dir, "footprint", "import", "C9667", "--name", "X", "--pad", "10")
	require.ErrorContains(t, err, "want old=new")
}

func TestFootprintNamesAreNotPaths(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("../../internal/kicad/testdata/demo")))
	for _, name := range []string{"../../outside", "a/b", ".."} {
		_, err := root().run(t, "--dir", dir, "footprint", "copy", "../../internal/kicad/testdata/demo/demo.pretty/Plug.kicad_mod", "--name", name)
		require.ErrorContains(t, err, "not a path", name)
	}
	// A fresh folder has no library yet; copying makes it.
	require.NoError(t, os.RemoveAll(filepath.Join(dir, "demo.pretty")))
	_, err := root().run(t, "--dir", dir, "footprint", "copy", "../../internal/kicad/testdata/demo/demo.pretty/Plug.kicad_mod", "--name", "Plug2")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "demo.pretty", "Plug2.kicad_mod"))
}

func TestFootprintDiffFailsOnAMovedPad(t *testing.T) {
	plug := "../../internal/kicad/testdata/demo/demo.pretty/Plug.kicad_mod"
	out, err := root().run(t, "footprint", "diff", plug, plug)
	require.NoError(t, err)
	assert.Contains(t, out, "worst centre error 0.000 mm")

	// Plug with pad 2 moved 0.2 mm down: only that pad fails, as fewest failures beats sharing the error.
	moved := filepath.Join(t.TempDir(), "Moved.kicad_mod")
	const src = `(footprint "Moved" (pad "1" smd rect (at -0.5 0) (size 0.6 1)) (pad "2" smd rect (at 0.5 0.2) (size 0.6 1)))`
	require.NoError(t, os.WriteFile(moved, []byte(src), 0o600))
	out, err = root().run(t, "footprint", "diff", plug, moved, "--tol", "0.05")
	require.ErrorContains(t, err, "1 of 2 pads")
	assert.Contains(t, out, "FAIL")
	_, err = root().run(t, "footprint", "diff", plug, moved, "--tol", "0.3")
	require.NoError(t, err)
}

func TestFootprintDiffRefusesANegativeTolerance(t *testing.T) {
	plug := "../../internal/kicad/testdata/demo/demo.pretty/Plug.kicad_mod"
	_, err := root().run(t, "footprint", "diff", plug, plug, "--tol=-0.1")
	require.ErrorContains(t, err, "--tol must be 0 or more")
}

func TestPartsMPNThenBOM(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("../../internal/kicad/testdata/demo")))
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		assert.True(t, strings.HasPrefix(r.UserAgent(), "copperline/"))
		model := map[string]string{"C25744": "0402WGF1002TCE", "C16780": "CL21A476MQYNNNE"}[r.URL.Query().Get("productCode")]
		_, _ = fmt.Fprintf(w, `{"code":200,"result":{"productModel":%q,"brandNameEn":"Maker"}}`, model)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("COPPERLINE_LCSC_URL", srv.URL)
	t.Setenv("COPPERLINE_LCSC_DELAY", "0s")

	_, err := root().run(t, "--dir", dir, "board", "bom", "demo")
	require.ErrorContains(t, err, "R1 (C25744) has no mpn")

	out, err := root().run(t, "--dir", dir, "parts", "mpn")
	require.NoError(t, err)
	assert.Contains(t, out, "copperline.yml: 2 mpn added")
	assert.Equal(t, 2, calls)
	cfg, err := os.ReadFile(filepath.Join(dir, "copperline.yml"))
	require.NoError(t, err)
	assert.Contains(t, string(cfg), "lcsc: {10k: C25744}, mpn: {10k: 0402WGF1002TCE}}")

	out, err = root().run(t, "--dir", dir, "parts", "mpn", "demo")
	require.NoError(t, err)
	assert.Contains(t, out, "Every LCSC code has an mpn.")
	assert.Equal(t, 2, calls)

	// The plug has no LCSC code; give it an MPN by hand.
	board := filepath.Join(dir, "demo.yml")
	src, err := os.ReadFile(board)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(board, []byte(strings.Replace(string(src), "value: Plug\n", "value: Plug\n        mpn: PLUG-2\n", 1)), 0o600)) //nolint:gosec // a copy in the test's temp dir

	bomPath := filepath.Join(dir, "fab", "demo-bom-seeed.csv")
	_, err = root().run(t, "--dir", dir, "board", "bom", "demo", "-o", bomPath)
	require.NoError(t, err)
	got, err := os.ReadFile(bomPath)
	require.NoError(t, err)
	assert.Equal(t, `Designator,Manufacturer Part Number or Seeed SKU,Qty,Link
"C1","CL21A476MQYNNNE",1,https://www.lcsc.com/product-detail/C16780.html
"J1","PLUG-2",1,
"R1","0402WGF1002TCE",1,https://www.lcsc.com/product-detail/C25744.html
`, string(got))

	_, err = root().run(t, "--dir", dir, "board", "bom", "demo", "--format", "jlc")
	require.ErrorContains(t, err, "only seeed")

	share, err := filepath.Abs("../../internal/kicad/testdata/share")
	require.NoError(t, err)
	t.Setenv("COPPERLINE_KICAD_SHARE", share)
	_, err = root().run(t, "--dir", dir, "schematic", "build", "demo")
	require.NoError(t, err)
	sch, err := os.ReadFile(filepath.Join(dir, "demo.kicad_sch"))
	require.NoError(t, err)
	assert.Contains(t, string(sch), `(property "MPN" "0402WGF1002TCE"`)
}
