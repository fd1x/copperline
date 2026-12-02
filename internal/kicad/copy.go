package kicad

import (
	"fmt"
	"slices"
)

// CopyFootprint copies a vendor's footprint into a library without its
// artwork on User layers, renamed, with a description and, if model is not
// empty, that 3D model in place of its own.
func CopyFootprint(src, dst, name, descr, model string) error {
	fp, err := ParseFile(src)
	if err != nil {
		return err
	}
	if fp.Head() != "footprint" || len(fp.List) < 2 {
		return fmt.Errorf("%s is not a footprint", src)
	}
	strip(fp)
	fp.List[1] = Q(name)
	if model != "" {
		fp.List = slices.DeleteFunc(fp.List, func(k *N) bool { return k.Head() == "model" })
		fp.List = append(fp.List, L("model", Q(model)))
	}
	if descr != "" {
		fp.List = slices.DeleteFunc(fp.List, func(k *N) bool { return k.Head() == "descr" })
		fp.List = slices.Insert(fp.List, 2, L("descr", Q(descr)))
	}
	return writeFile(dst, fp)
}
