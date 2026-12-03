package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/fd1x/go-cli-app/buildinfo"
	"github.com/fd1x/go-cli-app/config"

	"github.com/fd1x/copperline/internal/bom"
	"github.com/fd1x/copperline/internal/kicad"
	"github.com/fd1x/copperline/internal/lcsc"
	"github.com/fd1x/copperline/internal/spec"
)

func newPartsCmd(cfg *config.Config) *cobra.Command {
	parts := &cobra.Command{Use: "parts", Short: "The parts lists' part numbers"}
	mpn := &cobra.Command{
		Use:   "mpn [board…]",
		Short: "Look up the manufacturer part number of every LCSC code that has none, and write it into the YAML",
		Long: `Reads copperline.yml and each board's <board>.yml (every board when none is
named), asks LCSC for the MPN of each LCSC code without an mpn beside it, and
writes it in: "mpn: X" after a part's lcsc, and an mpn table by value after a
passives lcsc table. Comments and layout are kept. Seeed SKUs (digits only)
are their own part number and are not looked up.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := load(cfg)
			if err != nil {
				return err
			}
			boards := args
			if len(boards) == 0 {
				boards = p.Boards
			}
			files := []string{filepath.Join(p.Dir, spec.ConfigFile)}
			for _, name := range boards {
				if _, err := p.Board(name); err != nil {
					return err
				}
				files = append(files, filepath.Join(p.Dir, name+".yml"))
			}
			return addMPNs(cmd, cfg, files)
		},
	}
	mpn.Flags().String("lcsc-url", lcsc.DefaultURL, "LCSC's part details host")
	bind(cfg, "lcsc.url", mpn.Flags().Lookup("lcsc-url"))
	parts.AddCommand(mpn)
	return parts
}

func addMPNs(cmd *cobra.Command, cfg *config.Config, files []string) error {
	out := cmd.OutOrStdout()
	srcs := make([][]byte, len(files))
	var codes []string
	for i, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		srcs[i] = src
		missing, err := spec.MissingMPNs(src)
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		for _, c := range missing {
			if !slices.Contains(codes, c) {
				codes = append(codes, c)
			}
		}
	}
	if len(codes) == 0 {
		fmt.Fprintln(out, "Every LCSC code has an mpn.")
		return nil
	}
	c := &lcsc.Client{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		BaseURL:   cfg.GetString("lcsc.url"),
		UserAgent: "copperline/" + buildinfo.Version + " (+https://github.com/fd1x/copperline)",
		Delay:     cfg.GetDuration("lcsc.delay"),
	}
	mpns := map[string]string{}
	var failed []error
	for _, code := range codes {
		prod, err := c.Product(cmd.Context(), code)
		if err != nil {
			if cmd.Context().Err() != nil {
				return err
			}
			failed = append(failed, err)
			continue
		}
		mpns[code] = prod.MPN
		fmt.Fprintf(out, "%-10s %-24s %s\n", code, prod.MPN, prod.Maker)
	}
	for i, f := range files {
		edited, n, err := spec.AddMPNs(srcs[i], mpns)
		if err == nil {
			err = checkEdit(edited, mpns)
		}
		if err != nil {
			handList(out, f, srcs[i], mpns)
			failed = append(failed, fmt.Errorf("%s: could not write the MPNs in (%w); add them by hand", f, err))
			continue
		}
		if n == 0 {
			continue
		}
		if err := writeKeepingMode(f, edited); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d mpn added\n", f, n)
	}
	return errors.Join(failed...)
}

// checkEdit makes sure the edited YAML still reads and carries every MPN.
func checkEdit(src []byte, mpns map[string]string) error {
	left, err := spec.MissingMPNs(src)
	if err != nil {
		return err
	}
	for _, code := range left {
		if _, ok := mpns[code]; ok {
			return fmt.Errorf("%s is still without one", code)
		}
	}
	return nil
}

func handList(w io.Writer, file string, src []byte, mpns map[string]string) {
	missing, _ := spec.MissingMPNs(src)
	for _, code := range missing {
		if m, ok := mpns[code]; ok {
			fmt.Fprintf(w, "%s: lcsc %s → mpn: %s\n", file, code, m)
		}
	}
}

func writeKeepingMode(path string, b []byte) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, st.Mode().Perm())
}

func newBOMCmd(cfg *config.Config) *cobra.Command {
	var format, outPath string
	c := &cobra.Command{
		Use:   "bom <board>",
		Short: "Write the board's bill of materials for an assembly service",
		Long: `Groups parts as kicad-cli's BOM does (value, footprint and LCSC code), leaving
out dnp and bom: false parts. --format seeed is Seeed Fusion's PCBA template:
Designator, Manufacturer Part Number or Seeed SKU, Qty, Link. Every part needs
an mpn (copperline parts mpn) or a Seeed SKU as its lcsc.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "seeed" {
				return fmt.Errorf("--format %q: only seeed is supported", format)
			}
			_, b, err := loadBoard(cfg, args[0])
			if err != nil {
				return err
			}
			lines, err := bom.Group(b.Parts())
			if err != nil {
				return fmt.Errorf("%s: %w", b.Name, err)
			}
			if outPath == "" {
				return bom.Seeed(cmd.OutOrStdout(), lines)
			}
			var sb strings.Builder
			if err := bom.Seeed(&sb, lines); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return err
			}
			return kicad.WriteText(outPath, sb.String())
		},
	}
	c.Flags().StringVar(&format, "format", "seeed", "BOM format: seeed")
	c.Flags().StringVarP(&outPath, "out", "o", "", "File to write; standard output when not given")
	return c
}
