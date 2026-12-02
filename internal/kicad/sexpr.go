package kicad

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// N is an s-expression as KiCad writes them: an atom or a list.
type N struct {
	Atom   string
	Quoted bool
	List   []*N
	isList bool
}

// A is a bare atom.
func A(s string) *N { return &N{Atom: s} }

// Q is a quoted string.
func Q(s string) *N { return &N{Atom: s, Quoted: true} }

// F is a number, rounded to 0.1 µm.
func F(v float64) *N { return A(ff(v)) }

// L is a list headed by an atom.
func L(head string, kids ...*N) *N {
	return &N{isList: true, List: append([]*N{A(head)}, kids...)}
}

func ff(v float64) string {
	s := strconv.FormatFloat(roundTo(v, 4), 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

func roundTo(v float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return math.Round(v*p) / p
}

// Head is the first atom of a list.
func (n *N) Head() string {
	if n.isList && len(n.List) > 0 && !n.List[0].isList {
		return n.List[0].Atom
	}
	return ""
}

// Find is the first child list headed by head.
func (n *N) Find(head string) *N {
	for _, k := range n.List {
		if k.Head() == head {
			return k
		}
	}
	return nil
}

// All is every child list headed by head.
func (n *N) All(head string) []*N {
	var out []*N
	for _, k := range n.List {
		if k.Head() == head {
			out = append(out, k)
		}
	}
	return out
}

// Num reads child i as a number; a missing or bad one is 0.
func (n *N) Num(i int) float64 {
	if i >= len(n.List) {
		return 0
	}
	v, _ := strconv.ParseFloat(n.List[i].Atom, 64)
	return v
}

// Text is child i's atom, or "".
func (n *N) Text(i int) string {
	if i >= len(n.List) {
		return ""
	}
	return n.List[i].Atom
}

func (n *N) clone() *N {
	c := *n
	c.List = nil
	for _, k := range n.List {
		c.List = append(c.List, k.clone())
	}
	return &c
}

// ParseFile reads one s-expression from a file.
func ParseFile(path string) (*N, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	n, err := Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return n, nil
}

var errEOF = errors.New("unexpected end of input")

// Parse reads one s-expression.
func Parse(s string) (*N, error) {
	p := &parser{s: s}
	n, err := p.node(0)
	if err == nil {
		if p.skip(); p.i < len(p.s) {
			err = errors.New("more after the expression")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("at byte %d: %w", p.i, err)
	}
	return n, nil
}

type parser struct {
	s string
	i int
}

func (p *parser) skip() {
	for p.i < len(p.s) && strings.ContainsRune(" \t\r\n", rune(p.s[p.i])) {
		p.i++
	}
}

// Deep enough for any KiCad file, shallow enough that bad input cannot
// exhaust the stack.
const maxDepth = 256

func (p *parser) node(depth int) (*N, error) {
	if depth > maxDepth {
		return nil, errors.New("nested too deep")
	}
	p.skip()
	if p.i >= len(p.s) {
		return nil, errEOF
	}
	switch p.s[p.i] {
	case '(':
		p.i++
		n := &N{isList: true}
		for {
			p.skip()
			if p.i >= len(p.s) {
				return nil, errEOF
			}
			if p.s[p.i] == ')' {
				p.i++
				return n, nil
			}
			k, err := p.node(depth + 1)
			if err != nil {
				return nil, err
			}
			n.List = append(n.List, k)
		}
	case ')':
		return nil, errors.New("unexpected )")
	case '"':
		p.i++
		var b strings.Builder
		for {
			if p.i >= len(p.s) {
				return nil, errEOF
			}
			c := p.s[p.i]
			if c == '"' {
				p.i++
				return Q(b.String()), nil
			}
			if c == '\\' {
				p.i++
				if p.i >= len(p.s) {
					return nil, errEOF
				}
				c = p.s[p.i]
				if c == 'n' {
					c = '\n'
				}
			}
			b.WriteByte(c)
			p.i++
		}
	default:
		j := p.i
		for p.i < len(p.s) && !strings.ContainsRune(" \t\r\n()\"", rune(p.s[p.i])) {
			p.i++
		}
		return A(p.s[j:p.i]), nil
	}
}

func (n *N) String() string {
	var b strings.Builder
	n.write(&b, 0)
	return b.String()
}

func (n *N) write(b *strings.Builder, depth int) {
	if !n.isList {
		if n.Quoted {
			b.WriteString(Quote(n.Atom))
		} else {
			b.WriteString(n.Atom)
		}
		return
	}
	b.WriteByte('(')
	nested := false
	for _, k := range n.List {
		if k.isList && len(k.List) > 2 {
			nested = true
		}
	}
	for i, k := range n.List {
		if i > 0 {
			if nested && k.isList {
				b.WriteString("\n" + strings.Repeat("  ", depth+1))
			} else {
				b.WriteByte(' ')
			}
		}
		k.write(b, depth+1)
	}
	b.WriteByte(')')
}

// Quote escapes as KiCad does: only backslash, double quote and newline.
func Quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

func writeFile(path string, n *N) error {
	return WriteText(path, n.String()+"\n")
}

// WriteText writes a project file. They are shared through git and read by
// KiCad, so they are world-readable like any other source file.
func WriteText(path, s string) error {
	return os.WriteFile(path, []byte(s), 0o644) //nolint:gosec // see above
}
