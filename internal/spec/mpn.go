package spec

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/fd1x/copperline/internal/lcsc"
)

// An mpnSite is an lcsc key in a YAML file: a part's code, or a passives
// table of codes by value.
type mpnSite struct {
	parent         *yaml.Node
	key, val       *yaml.Node
	mpnKey, mpnVal *yaml.Node
	flow           bool // the parent is in flow style
}

func (s mpnSite) table() bool { return s.val.Kind == yaml.MappingNode }

// empty tells whether a node is missing, null or blank (`mpn:`, `mpn: ~`, `mpn: ""`).
func empty(n *yaml.Node) bool {
	return n == nil || (n.Kind == yaml.ScalarNode && (n.Value == "" || n.Tag == "!!null"))
}

// missing lists the codes of the site that have no MPN.
func (s mpnSite) missing() []string {
	if !s.table() {
		if empty(s.mpnVal) && lcsc.IsCode(s.val.Value) {
			return []string{s.val.Value}
		}
		return nil
	}
	have := map[string]bool{}
	if s.mpnVal != nil && s.mpnVal.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(s.mpnVal.Content); i += 2 {
			have[s.mpnVal.Content[i].Value] = !empty(s.mpnVal.Content[i+1])
		}
	}
	var out []string
	for i := 0; i+1 < len(s.val.Content); i += 2 {
		if v := s.val.Content[i+1].Value; lcsc.IsCode(v) && !have[s.val.Content[i].Value] {
			out = append(out, v)
		}
	}
	return out
}

func mpnSites(src []byte) ([]mpnSite, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	var sites []mpnSite
	var walk func(n *yaml.Node, flow bool)
	walk = func(n *yaml.Node, flow bool) {
		flow = flow || n.Style&yaml.FlowStyle != 0
		if n.Kind == yaml.MappingNode {
			s := mpnSite{parent: n, flow: flow}
			for i := 0; i+1 < len(n.Content); i += 2 {
				switch n.Content[i].Value {
				case "lcsc":
					s.key, s.val = n.Content[i], n.Content[i+1]
				case "mpn":
					s.mpnKey, s.mpnVal = n.Content[i], n.Content[i+1]
				}
			}
			if s.key != nil && (s.val.Kind == yaml.ScalarNode || s.val.Kind == yaml.MappingNode) {
				sites = append(sites, s)
			}
		}
		for _, c := range n.Content {
			walk(c, flow)
		}
	}
	walk(&doc, false)
	return sites, nil
}

// MissingMPNs lists the LCSC codes in a copperline.yml or <board>.yml that
// have no mpn beside them, once each. Seeed SKUs are not looked up.
func MissingMPNs(src []byte) ([]string, error) {
	sites, err := mpnSites(src)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range sites {
		for _, c := range s.missing() {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

type edit struct {
	at, end int
	text    string
}

// AddMPNs writes an mpn beside every LCSC code that has none and is in
// mpns, editing the text so comments and layout stay: `mpn: X` after a
// part's lcsc, and an `mpn:` table by value after a passives `lcsc:` table
// (or the missing values added to the one there).
func AddMPNs(src []byte, mpns map[string]string) ([]byte, int, error) {
	sites, err := mpnSites(src)
	if err != nil {
		return nil, 0, err
	}
	t := &text{src: src}
	var edits []edit
	added := 0
	for _, s := range sites {
		var es []edit
		var n int
		var err error
		if s.table() {
			es, n, err = t.tableEdits(s, mpns)
		} else {
			es, n, err = t.partEdits(s, mpns)
		}
		if err != nil {
			return nil, 0, err
		}
		edits = append(edits, es...)
		added += n
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].at > edits[j].at })
	out := slices.Clone(src)
	for _, e := range edits {
		out = slices.Concat(out[:e.at], []byte(e.text), out[e.end:])
	}
	return out, added, nil
}

func (t *text) partEdits(s mpnSite, mpns map[string]string) ([]edit, int, error) {
	code := s.val.Value
	m, ok := mpns[code]
	if !empty(s.mpnVal) || !lcsc.IsCode(code) || !ok {
		return nil, 0, nil
	}
	e, err := t.entry(s, "mpn: "+yamlScalar(m))
	return []edit{e}, 1, err
}

// entry puts `mpn: …` in place of an empty one, or after the lcsc entry.
func (t *text) entry(s mpnSite, entry string) (edit, error) {
	if s.mpnKey != nil {
		end, err := t.valueEnd(s.mpnKey, s.mpnVal, s.flow)
		return edit{at: t.offset(s.mpnKey), end: end, text: entry}, err
	}
	end, err := t.end(s.val, s.flow)
	if err != nil {
		return edit{}, err
	}
	if s.flow {
		return edit{at: end, end: end, text: ", " + entry}, nil
	}
	eol := t.eol(end)
	return edit{at: eol, end: eol, text: "\n" + strings.Repeat(" ", s.key.Column-1) + entry}, nil
}

func (t *text) eol(at int) int {
	for at < len(t.src) && t.src[at] != '\n' {
		at++
	}
	return at
}

// tableEdits adds the passives table's missing MPNs: a new mpn map in the
// order of the lcsc map, or entries filled in and added to the one there.
func (t *text) tableEdits(s mpnSite, mpns map[string]string) ([]edit, int, error) {
	known := func(code string) (string, bool) {
		m, ok := mpns[code]
		return m, ok && lcsc.IsCode(code)
	}
	if s.mpnVal == nil || s.mpnVal.Kind != yaml.MappingNode || len(s.mpnVal.Content) == 0 {
		var parts []string
		for i := 0; i+1 < len(s.val.Content); i += 2 {
			if m, ok := known(s.val.Content[i+1].Value); ok {
				parts = append(parts, yamlScalar(s.val.Content[i].Value)+": "+yamlScalar(m))
			}
		}
		if len(parts) == 0 {
			return nil, 0, nil
		}
		e, err := t.entry(s, "mpn: {"+strings.Join(parts, ", ")+"}")
		return []edit{e}, len(parts), err
	}
	have := map[string]int{}
	for i := 0; i+1 < len(s.mpnVal.Content); i += 2 {
		have[s.mpnVal.Content[i].Value] = i
	}
	var edits []edit
	var appended []string
	for i := 0; i+1 < len(s.val.Content); i += 2 {
		k := s.val.Content[i].Value
		m, ok := known(s.val.Content[i+1].Value)
		j, there := have[k]
		switch {
		case !ok:
		case !there:
			appended = append(appended, yamlScalar(k)+": "+yamlScalar(m))
		case empty(s.mpnVal.Content[j+1]):
			key := s.mpnVal.Content[j]
			end, err := t.valueEnd(key, s.mpnVal.Content[j+1], s.flow || s.mpnVal.Style&yaml.FlowStyle != 0)
			if err != nil {
				return nil, 0, err
			}
			edits = append(edits, edit{at: t.offset(key), end: end, text: yamlScalar(k) + ": " + yamlScalar(m)})
		}
	}
	n := len(edits) + len(appended)
	if len(appended) == 0 {
		return edits, n, nil
	}
	end, err := t.end(s.mpnVal, s.flow)
	if err != nil {
		return nil, 0, err
	}
	if s.flow || s.mpnVal.Style&yaml.FlowStyle != 0 {
		at := end - 1 // the closing brace
		sep := ", "
		if prev := bytes.TrimRight(t.src[:at], " \t\r\n"); len(prev) > 0 && prev[len(prev)-1] == ',' {
			at, sep = len(prev), " " // after a trailing comma
		}
		return append(edits, edit{at: at, end: at, text: sep + strings.Join(appended, ", ")}), n, nil
	}
	indent := strings.Repeat(" ", s.mpnVal.Content[0].Column-1)
	eol := t.eol(end)
	return append(edits, edit{at: eol, end: eol, text: "\n" + indent + strings.Join(appended, "\n"+indent)}), n, nil
}

// valueEnd is the end of a key's value, which may be empty (`mpn:`).
func (t *text) valueEnd(key, val *yaml.Node, flow bool) (int, error) {
	if val.Kind != yaml.ScalarNode || val.Value != "" || val.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
		return t.end(val, flow)
	}
	at := t.offset(key)
	end := at + len(key.Value)
	if key.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
		var err error
		if end, err = quoted(t.src, at); err != nil {
			return 0, err
		}
	}
	for end < len(t.src) && t.src[end] == ' ' {
		end++
	}
	if end < len(t.src) && t.src[end] == ':' {
		end++
	}
	return end, nil
}

// yamlScalar writes s plain where YAML reads it back as the same string, and
// double-quoted otherwise ("100" would be a number).
func yamlScalar(s string) string {
	var back any
	if s != "" && s == strings.TrimSpace(s) && !strings.ContainsAny(s, ",[]{}#&*!|>'\"%@`") && !strings.Contains(s, ": ") &&
		yaml.Unmarshal([]byte(s), &back) == nil && back == s {
		return s
	}
	return strconv.Quote(s)
}

// text finds yaml.Node positions (1-based lines, columns in characters) as
// byte offsets.
type text struct {
	src   []byte
	lines []int
}

func (t *text) offset(n *yaml.Node) int {
	if t.lines == nil {
		t.lines = []int{0}
		for i, c := range t.src {
			if c == '\n' {
				t.lines = append(t.lines, i+1)
			}
		}
	}
	at := t.lines[n.Line-1]
	for range n.Column - 1 {
		_, w := utf8.DecodeRune(t.src[at:])
		at += w
	}
	return at
}

// end is the byte offset just past a node's text.
func (t *text) end(n *yaml.Node, flow bool) (int, error) {
	flow = flow || n.Style&yaml.FlowStyle != 0
	src := t.src
	at := t.offset(n)
	switch {
	case n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return 0, fmt.Errorf("line %d: a block scalar here is not supported", n.Line)
	case n.Kind == yaml.ScalarNode && at < len(src) && (src[at] == '"' || src[at] == '\''):
		return quoted(src, at)
	case n.Kind == yaml.ScalarNode:
		stop := func(i int) bool {
			switch src[i] {
			case '\n':
				return true
			case '#':
				return i > at && (src[i-1] == ' ' || src[i-1] == '\t')
			}
			return flow && strings.IndexByte(",]}", src[i]) >= 0
		}
		end := at
		for end < len(src) && !stop(end) {
			end++
		}
		for end > at && (src[end-1] == ' ' || src[end-1] == '\t') {
			end--
		}
		return end, nil
	case n.Style&yaml.FlowStyle != 0:
		depth := 0
		for i := at; i < len(src); i++ {
			switch src[i] {
			case '"', '\'':
				e, err := quoted(src, i)
				if err != nil {
					return 0, err
				}
				i = e - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, nil
				}
			}
		}
		return 0, fmt.Errorf("line %d: unclosed %c", n.Line, src[at])
	case len(n.Content) > 0:
		return t.end(n.Content[len(n.Content)-1], flow)
	}
	return 0, errors.New("an empty block node")
}

func quoted(src []byte, at int) (int, error) {
	q := src[at]
	for i := at + 1; i < len(src); i++ {
		switch {
		case q == '"' && src[i] == '\\':
			i++
		case src[i] == q && q == '\'' && i+1 < len(src) && src[i+1] == '\'':
			i++
		case src[i] == q:
			return i + 1, nil
		}
	}
	return 0, errors.New("an unclosed quoted string")
}
