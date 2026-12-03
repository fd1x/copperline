// Package bom writes a board's bill of materials for an assembly service.
package bom

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/fd1x/copperline/internal/lcsc"
	"github.com/fd1x/copperline/internal/spec"
)

// Line is the parts of one value, footprint and part number.
type Line struct {
	Refs []string
	MPN  string // or a Seeed SKU
	Link string
}

// Group puts a board's bought parts into lines as kicad-cli's BOM does
// (grouped by value, footprint and LCSC code, and by MPN so parts without a code keep theirs; ordered by first reference),
// leaving out parts marked dnp or bom: false. A Seeed SKU is its own MPN.
func Group(parts []spec.Part) ([]Line, error) {
	type key struct{ value, footprint, lcsc, mpn string }
	idx := map[key]int{}
	var lines []Line
	var errs []error
	for _, p := range parts {
		if p.DNP || !p.InBOM() {
			continue
		}
		mpn := p.MPN
		if lcsc.IsSeeedSKU(p.LCSC) {
			mpn = p.LCSC
		}
		if mpn == "" {
			if lcsc.IsCode(p.LCSC) {
				errs = append(errs, fmt.Errorf("%s (%s) has no mpn; run copperline parts mpn", p.Ref, p.LCSC))
			} else {
				errs = append(errs, fmt.Errorf("%s has neither an LCSC code nor an mpn", p.Ref))
			}
			continue
		}
		k := key{p.Value, p.Footprint, p.LCSC, mpn}
		i, ok := idx[k]
		if !ok {
			i = len(lines)
			idx[k] = i
			lines = append(lines, Line{MPN: mpn, Link: lcsc.Link(p.LCSC)})
		}
		lines[i].Refs = append(lines[i].Refs, p.Ref)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for i := range lines {
		slices.SortFunc(lines[i].Refs, compareRefs)
	}
	slices.SortFunc(lines, func(a, b Line) int { return compareRefs(a.Refs[0], b.Refs[0]) })
	return lines, nil
}

// Seeed writes the lines as Seeed Fusion's PCBA BOM template wants them.
func Seeed(w io.Writer, lines []Line) error {
	var b strings.Builder
	b.WriteString("Designator,Manufacturer Part Number or Seeed SKU,Qty,Link\n")
	for _, l := range lines {
		fmt.Fprintf(&b, "%s,%s,%d,%s\n", csvQuote(Designators(l.Refs)), csvQuote(l.MPN), len(l.Refs), l.Link)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func csvQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// Designators joins sorted references as KiCad does: a run of three or
// more (C6, C7, C8) becomes C6-C8.
func Designators(refs []string) string {
	var out []string
	for i := 0; i < len(refs); {
		j := i
		for j+1 < len(refs) && next(refs[j], refs[j+1]) {
			j++
		}
		if j-i >= 2 {
			out = append(out, refs[i]+"-"+refs[j])
		} else {
			out = append(out, refs[i:j+1]...)
		}
		i = j + 1
	}
	return strings.Join(out, ",")
}

func next(a, b string) bool {
	pa, na, oka := split(a)
	pb, nb, okb := split(b)
	return oka && okb && pa == pb && nb == na+1
}

func split(ref string) (string, int, bool) {
	prefix := strings.TrimRight(ref, "0123456789")
	n, err := strconv.Atoi(ref[len(prefix):])
	return prefix, n, err == nil
}

func compareRefs(a, b string) int {
	pa, na, _ := split(a)
	pb, nb, _ := split(b)
	return cmp.Or(cmp.Compare(pa, pb), cmp.Compare(na, nb), cmp.Compare(a, b))
}
