package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/fd1x/go-cli-app/config"

	"github.com/fd1x/copperline/internal/easyeda"
	"github.com/fd1x/copperline/internal/kicad"
	"github.com/fd1x/copperline/internal/spec"
)

func load(cfg *config.Config) (*spec.Project, error) {
	return spec.Load(cfg.GetString("dir"))
}

func env(cfg *config.Config) kicad.Env { return kicad.Env{Share: cfg.GetString("kicad.share")} }

func tools(cfg *config.Config) kicad.Tools {
	return kicad.Tools{Java: cfg.GetString("java"), Freerouting: cfg.GetString("freerouting.jar"), KiCadCLI: cfg.GetString("kicad.cli"), Passes: cfg.GetInt("freerouting.passes")}
}

func newBuildCmd(cfg *config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "build",
		Short: "Write the library, then every board's schematic and board, and fill and check each board",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := load(cfg)
			if err != nil {
				return err
			}
			if err := kicad.Library(p); err != nil {
				return err
			}
			var failed []error
			for _, name := range p.Boards {
				b, err := p.Board(name)
				if err != nil {
					return err
				}
				if err := kicad.Schematic(p, b, env(cfg)); err != nil {
					return err
				}
				if err := buildBoard(cmd.Context(), cmd.OutOrStdout(), cfg, p, b, ""); err != nil {
					if !errors.Is(err, errCheck) {
						return err
					}
					failed = append(failed, err)
				}
			}
			return errors.Join(failed...)
		},
	}
}

func newLibraryCmd(cfg *config.Config) *cobra.Command {
	lib := &cobra.Command{Use: "library", Short: "The folder's own symbols and footprints"}
	lib.AddCommand(&cobra.Command{
		Use:   "build",
		Short: "Write the symbol library, coil and drawn footprints, library tables and each board's .kicad_pro",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			p, err := load(cfg)
			if err != nil {
				return err
			}
			return kicad.Library(p)
		},
	})
	return lib
}

func newSchematicCmd(cfg *config.Config) *cobra.Command {
	sch := &cobra.Command{Use: "schematic", Short: "A board's schematic"}
	sch.AddCommand(&cobra.Command{
		Use:   "build <board>",
		Short: "Write <board>.kicad_sch",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			p, err := load(cfg)
			if err != nil {
				return err
			}
			b, err := p.Board(args[0])
			if err != nil {
				return err
			}
			return kicad.Schematic(p, b, env(cfg))
		},
	})
	return sch
}

func newBoardCmd(cfg *config.Config) *cobra.Command {
	board := &cobra.Command{Use: "board", Short: "A board: placement, routes and ground"}
	var dsn string
	build := &cobra.Command{
		Use:   "build <board>",
		Short: "Write <board>.kicad_pcb with the routes in <board>.ses, fill it and check it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, b, err := loadBoard(cfg, args[0])
			if err != nil {
				return err
			}
			return buildBoard(cmd.Context(), cmd.OutOrStdout(), cfg, p, b, dsn)
		},
	}
	build.Flags().StringVar(&dsn, "dsn", "", "Also write the router's input (Specctra DSN) here")

	route := &cobra.Command{
		Use:   "route <board>",
		Short: "Route the board with Freerouting into <board>.ses, then build it",
		Long: `Routes from scratch, replacing <board>.ses: a few minutes for a busy board.
Freerouting needs Java 25 or later.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, b, err := loadBoard(cfg, args[0])
			if err != nil {
				return err
			}
			work, err := os.MkdirTemp("", "copperline-")
			if err != nil {
				return err
			}
			defer func() { _ = os.RemoveAll(work) }()
			in := filepath.Join(work, b.Name+".dsn")
			if _, berr := kicad.Board(p, b, env(cfg), in); berr != nil {
				return berr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Routing %s…\n", b.Name)
			left, err := tools(cfg).Route(cmd.Context(), in, kicad.SessionPath(p, b))
			if err != nil {
				return err
			}
			if left > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Freerouting left %d connections unrouted: move parts or add a preroute, and route again.\n", left)
			}
			return buildBoard(cmd.Context(), cmd.OutOrStdout(), cfg, p, b, "")
		},
	}
	route.Flags().String("freerouting", "", "Freerouting jar (2.x)")
	bind(cfg, "freerouting.jar", route.Flags().Lookup("freerouting"))
	route.Flags().Int("passes", 40, "Freerouting's optimisation passes")
	bind(cfg, "freerouting.passes", route.Flags().Lookup("passes"))

	board.AddCommand(build, route, newBOMCmd(cfg))
	return board
}

func loadBoard(cfg *config.Config, name string) (*spec.Project, *spec.Board, error) {
	p, err := load(cfg)
	if err != nil {
		return nil, nil, err
	}
	b, err := p.Board(name)
	return p, b, err
}

func buildBoard(ctx context.Context, w io.Writer, cfg *config.Config, p *spec.Project, b *spec.Board, dsn string) error {
	res, err := kicad.Board(p, b, env(cfg), dsn)
	if err != nil {
		return err
	}
	if !res.Routed {
		fmt.Fprintf(w, "%s: not routed yet (no %s.ses); run copperline board route %s\n", b.Name, b.Name, b.Name)
	}
	report := filepath.Join(os.TempDir(), "copperline-"+b.Name+"-drc.rpt")
	d, err := tools(cfg).Fill(ctx, filepath.Join(p.Dir, b.Name+".kicad_pcb"), report)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: %d tracks and vias, %d ground vias beside pads, %d beside signal vias, %d stitching vias\n", b.Name, res.Tracks, res.PadVias, res.Returns, res.Stitches)
	fmt.Fprintf(w, "%s: %d errors, %d warnings, %d unconnected, %d schematic mismatches (%s)\n", b.Name, d.Errors, d.Warnings, d.Unconnected, d.Parity, d.Report)
	kinds := make([]string, 0, len(d.ByType))
	for k := range d.ByType {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		fmt.Fprintf(w, "  %4d %s\n", d.ByType[k], k)
	}
	if d.Errors+d.Unconnected+d.Parity > 0 {
		return fmt.Errorf("%w: %s has errors, unconnected items or schematic mismatches; see %s", errCheck, b.Name, d.Report)
	}
	return nil
}

// errCheck is a board that was written but does not pass its check.
var errCheck = errors.New("check failed")

// footprintPath is where a footprint named by the user goes; a name is a
// file name, never a path.
func footprintPath(p *spec.Project, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\\`) {
		return "", fmt.Errorf("--name %q: a footprint name, not a path", name)
	}
	dir := filepath.Join(p.Dir, p.Library.Name+".pretty")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, name+".kicad_mod"), nil
}

func newFootprintCmd(cfg *config.Config) *cobra.Command {
	fp := &cobra.Command{Use: "footprint", Short: "Footprints in the folder's library"}

	var name string
	var pads []string
	imp := &cobra.Command{
		Use:   "import <LCSC number>",
		Short: "Convert a part from the LCSC/EasyEDA library, with its 3D model",
		Long: `Fetches the part from EasyEDA, writes <library>.pretty/<name>.kicad_mod and,
if the part has a 3D model, <models dir>/<name>.step. EasyEDA's licence asks for
attribution, which the footprint carries in its description.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := load(cfg)
			if err != nil {
				return err
			}
			rename := map[string]string{}
			for _, r := range pads {
				from, to, ok := strings.Cut(r, "=")
				if !ok {
					return fmt.Errorf("--pad %q: want old=new", r)
				}
				rename[from] = to
			}
			c := &http.Client{Timeout: 2 * time.Minute}
			raw, err := easyeda.Fetch(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			f, err := easyeda.Convert(raw, name, rename, p.Library.Models)
			if err != nil {
				return fmt.Errorf("%s: %w", args[0], err)
			}
			dst, err := footprintPath(p, name)
			if err != nil {
				return err
			}
			if err = kicad.WriteText(dst, f.Text); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %d pads\n", dst, f.Pads)
			if f.ModelUUID == "" {
				return nil
			}
			dir := cfg.GetString("models.dir")
			if dir == "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Not fetching its 3D model: no --models-dir (COPPERLINE_MODELS_DIR)\n")
				return nil
			}
			step, err := easyeda.FetchModel(cmd.Context(), c, f.ModelUUID)
			if err != nil {
				return err
			}
			mdst := filepath.Join(dir, name+".step")
			if err = kicad.WriteText(mdst, string(step)); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %d KB\n", mdst, len(step)/1024)
			return nil
		},
	}
	imp.Flags().StringVar(&name, "name", "", "Footprint name (required)")
	imp.Flags().StringArrayVar(&pads, "pad", nil, "Rename a pad, old=new (repeatable)")
	imp.Flags().String("models-dir", "", "Folder the library's models path points to, for the STEP file")
	bind(cfg, "models.dir", imp.Flags().Lookup("models-dir"))
	_ = imp.MarkFlagRequired("name")

	var descr, model string
	var cname string
	cp := &cobra.Command{
		Use:   "copy <file.kicad_mod>",
		Short: "Copy a vendor's footprint into the library, without its artwork on User layers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := load(cfg)
			if err != nil {
				return err
			}
			dst, err := footprintPath(p, cname)
			if err != nil {
				return err
			}
			if err := kicad.CopyFootprint(args[0], dst, cname, descr, model); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), dst)
			return nil
		},
	}
	cp.Flags().StringVar(&cname, "name", "", "Footprint name (required)")
	cp.Flags().StringVar(&descr, "descr", "", "Description, such as where it came from")
	cp.Flags().StringVar(&model, "model", "", "3D model path in place of the footprint's own")
	_ = cp.MarkFlagRequired("name")

	var tol float64
	diff := &cobra.Command{
		Use:   "diff <old.kicad_mod> <new.kicad_mod>",
		Short: "Compare two footprints pad by pad, with NEW turned and moved to fit OLD best",
		Long: `Matches pads by number and tries NEW in 8 orientations (0/90/180/270, mirrored
or not) about the origin, each also with its pad centroid moved onto OLD's, and
keeps the one with the fewest failing pads, then the smallest worst-case centre
error. Fails when a pad is missing on either side, a centre is off by more than
--tol, or a size differs by more than 0.1 mm.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !(tol >= 0) || math.IsInf(tol, 0) {
				return fmt.Errorf("--tol must be 0 or more mm, not %g", tol)
			}
			old, err := kicad.ReadPads(args[0])
			if err != nil {
				return err
			}
			cand, err := kicad.ReadPads(args[1])
			if err != nil {
				return err
			}
			d := kicad.ComparePads(old, cand, tol)
			if err := printDiff(cmd.OutOrStdout(), d); err != nil {
				return err
			}
			if d.Failed > 0 {
				return fmt.Errorf("%d of %d pads missing, more than %g mm out of place or more than %g mm off in size", d.Failed, len(d.Pads), tol, kicad.SizeTol)
			}
			return nil
		},
	}
	diff.Flags().Float64Var(&tol, "tol", 0.05, "Largest centre error in mm")

	fp.AddCommand(imp, cp, diff)
	return fp
}

func printDiff(out io.Writer, d kicad.Diff) error {
	mirror := ""
	if d.Mirrored {
		mirror = ", mirrored"
	}
	fmt.Fprintf(out, "NEW turned %g°%s, moved by (%.3f, %.3f); worst centre error %.3f mm\n", d.Rot, mirror, d.Shift[0], d.Shift[1], d.Worst)
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PAD\tOLD AT\tNEW AT\tOLD SIZE\tNEW SIZE\tΔ AT\tΔ SIZE\t")
	xy := func(p *kicad.FPPad, a, b float64) string {
		if p == nil {
			return "missing"
		}
		return fmt.Sprintf("%.3f, %.3f", a, b)
	}
	for _, m := range d.Pads {
		flag, da, ds := "", fmt.Sprintf("%.3f", m.DCentre), fmt.Sprintf("%.3f", m.DSize)
		if m.Old == nil || m.New == nil {
			da, ds = "", ""
		}
		if m.Bad {
			flag = "FAIL"
		}
		var o, n kicad.FPPad
		if m.Old != nil {
			o = *m.Old
		}
		if m.New != nil {
			n = *m.New
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Num, xy(m.Old, o.X, o.Y), xy(m.New, n.X, n.Y), xy(m.Old, o.W, o.H), xy(m.New, n.W, n.H), da, ds, flag)
	}
	return w.Flush()
}
