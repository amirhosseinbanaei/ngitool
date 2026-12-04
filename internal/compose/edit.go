package compose

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// In-place edits of a project's compose file (prompt 7). NgiTool adds
// exactly the lines that put one service on an nginx network with its
// alias (and the external network entry they need), or the bind mount of
// an externalized config, and removes exactly those lines again. The file
// is parsed with yaml.v3 only to find positions; the change is a splice of
// whole lines into the original bytes, so comments, blank lines, key
// order, quoting and indentation elsewhere stay byte for byte.
//
// Every line NgiTool writes ends with a marker comment: "# ngitool: edge
// network" (or "externalized config") on key lines, "# ngitool" on the
// rest, and "# ngitool: was <json>" on a list item that had to become a map
// entry, which keeps the original line so removal puts it back.

// Marker is the comment every line NgiTool writes ends with.
const Marker = "# ngitool"

const (
	markNet   = Marker + ": edge network"
	markMount = Marker + ": externalized config"
	markWas   = Marker + ": was "
)

var (
	markedRE = regexp.MustCompile(`\s# ngitool(?::[^\r\n]*)?$`)
	wasRE    = regexp.MustCompile(`\s# ngitool: was ("(?:[^"\\]|\\.)*")$`)
	plainRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	// bareKeyRE is a mapping key line with no value after the colon.
	bareKeyRE = regexp.MustCompile(`^\s*(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^#'"\s][^#]*?)\s*:\s*(?:#.*)?$`)
	// itemRE is one list item on its own line: the dash and a scalar.
	itemRE = regexp.MustCompile(`^(\s*)-\s+("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^#'"\s{}\[\]][^#{}\[\]]*?)\s*(#.*)?$`)
)

// RefusedError is an edit NgiTool will not guess at (anchors, merge keys,
// flow style …): the caller prints the manual snippet instead.
type RefusedError struct{ Why string }

func (e *RefusedError) Error() string { return e.Why }

func refuse(format string, a ...any) error { return &RefusedError{Why: fmt.Sprintf(format, a...)} }

// Edit is one change to a compose file.
type Edit struct {
	Before  []byte `json:"-"`
	After   []byte `json:"-"`
	Key     string `json:"key,omitempty"` // the network key the service uses
	Changed bool   `json:"changed"`
}

// NetSpec is a service joining an external network with an alias.
type NetSpec struct {
	Service string
	Network string // the real network name
	Alias   string
	// Key is the network's key in the file; "" = an existing entry for
	// Network, else NetKey(Network).
	Key string
	// Keys are the service's own network keys (from the resolved config),
	// written when the file gives the service no networks: of its own, so
	// it does not fall off them.
	Keys []string
}

// MountSpec is a bind mount NgiTool adds to a service (CONF-06).
type MountSpec struct {
	Service  string
	Source   string
	Target   string
	ReadOnly bool
}

// ---- the text --------------------------------------------------------------

type text struct {
	lines []string // each with its line ending
	eol   string
}

func splitText(src []byte) text {
	t := text{eol: "\n"}
	s := string(src)
	if i := strings.Index(s, "\n"); i > 0 && s[i-1] == '\r' {
		t.eol = "\r\n"
	}
	for len(s) > 0 {
		i := strings.Index(s, "\n")
		if i < 0 {
			t.lines = append(t.lines, s)
			break
		}
		t.lines = append(t.lines, s[:i+1])
		s = s[i+1:]
	}
	return t
}

// body is line n (1-based) without its line ending.
func (t text) body(n int) string { return strings.TrimRight(t.lines[n-1], "\r\n") }

func indentOf(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

func isContent(s string) bool {
	x := strings.TrimSpace(s)
	return x != "" && !strings.HasPrefix(x, "#")
}

func isMarked(s string) bool {
	return isContent(s) && markedRE.MatchString(strings.TrimRight(s, "\r\n"))
}

// extent is the last line of the block whose key is on line n at column
// col (1-based): every following line that is blank, a comment, or
// indented deeper than the key.
func (t text) extent(n, col int) int {
	end := n
	for i := n + 1; i <= len(t.lines); i++ {
		b := t.body(i)
		if isContent(b) && indentOf(b) <= col-1 {
			break
		}
		end = i
	}
	return end
}

type insert struct {
	after int // line number the lines go after (0 = top of the file)
	lines []string
}

// splice applies inserts, replacements and deletions to t, in one pass.
func (t text) splice(ins []insert, repl map[int]string, del map[int]bool) []byte {
	sort.SliceStable(ins, func(i, j int) bool { return ins[i].after < ins[j].after })
	lastNoEOL := len(t.lines) > 0 && !strings.HasSuffix(t.lines[len(t.lines)-1], "\n")
	var out []string
	add := func(after int) {
		for _, in := range ins {
			if in.after == after {
				for _, l := range in.lines {
					out = append(out, l+t.eol)
				}
			}
		}
	}
	add(0)
	for i := 1; i <= len(t.lines); i++ {
		l := t.lines[i-1]
		if r, ok := repl[i]; ok {
			l = r + lineEnd(l)
		}
		if !del[i] {
			if i == len(t.lines) && lastNoEOL && hasInsertAfter(ins, i) {
				l += t.eol // the file's last line gains an ending before ours
			}
			out = append(out, l)
		}
		add(i)
	}
	s := strings.Join(out, "")
	if lastNoEOL && hasInsertAfter(ins, len(t.lines)) {
		s = strings.TrimSuffix(s, t.eol) // ours is the last line now, without an ending
	}
	return []byte(s)
}

func hasInsertAfter(ins []insert, n int) bool {
	for _, in := range ins {
		if in.after == n && len(in.lines) > 0 {
			return true
		}
	}
	return false
}

func lineEnd(l string) string {
	switch {
	case strings.HasSuffix(l, "\r\n"):
		return "\r\n"
	case strings.HasSuffix(l, "\n"):
		return "\n"
	}
	return ""
}

// ---- the tree --------------------------------------------------------------

type doc struct {
	t     text
	root  *yaml.Node
	svcsK *yaml.Node // "services" key
	svcs  *yaml.Node
	unit  int
}

func parse(src []byte) (*doc, error) {
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var n yaml.Node
	if err := dec.Decode(&n); err != nil {
		return nil, fmt.Errorf("not valid YAML: %v", err)
	}
	var more yaml.Node
	if dec.Decode(&more) == nil {
		return nil, refuse("the file holds several YAML documents")
	}
	if n.Kind != yaml.DocumentNode || len(n.Content) == 0 || n.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("not a compose file: the top level is not a mapping")
	}
	d := &doc{t: splitText(src), root: n.Content[0], unit: 2}
	if d.root.Style&yaml.FlowStyle != 0 {
		return nil, refuse("the file is written in flow style ({…})")
	}
	d.svcsK, d.svcs = get(d.root, "services")
	if d.svcs != nil && d.svcs.Kind == yaml.MappingNode && len(d.svcs.Content) > 0 && d.svcs.Style&yaml.FlowStyle == 0 {
		if u := d.svcs.Content[0].Column - d.svcsK.Column; u > 0 {
			d.unit = u
		}
	}
	return d, nil
}

// get is the key and value of key in mapping m.
func get(m *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key && m.Content[i].Kind == yaml.ScalarNode {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// tricky says why NgiTool will not edit inside n: anchors, aliases, merge
// keys or flow style.
func tricky(n *yaml.Node, what string) error {
	switch {
	case n == nil:
		return nil
	case n.Kind == yaml.AliasNode:
		return refuse("%s is a YAML alias (*%s)", what, n.Value)
	case n.Anchor != "":
		return refuse("%s carries a YAML anchor (&%s)", what, n.Anchor)
	case (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && n.Style&yaml.FlowStyle != 0:
		return refuse("%s is written in flow style ([…] or {…})", what)
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "<<" {
				return refuse("%s uses a merge key (<<)", what)
			}
		}
	}
	return nil
}

func isNull(n *yaml.Node) bool {
	return n == nil || (n.Kind == yaml.ScalarNode && n.Tag == "!!null")
}

// service finds services.<name> and checks NgiTool may edit it.
func (d *doc) service(name string) (*yaml.Node, *yaml.Node, error) {
	if d.svcs == nil {
		return nil, nil, errors.New("the file has no services:")
	}
	if err := tricky(d.svcs, "services:"); err != nil {
		return nil, nil, err
	}
	k, v := get(d.svcs, name)
	if k == nil {
		return nil, nil, fmt.Errorf("the file does not define service %s", name)
	}
	if err := tricky(v, "service "+name); err != nil {
		return nil, nil, err
	}
	if !isNull(v) && v.Kind != yaml.MappingNode {
		return nil, nil, refuse("service %s is not a mapping", name)
	}
	return k, v, nil
}

// childCol is the column of v's children, or parent column + unit.
func (d *doc) childCol(k, v *yaml.Node) int {
	if v != nil && v.Kind == yaml.MappingNode && len(v.Content) > 0 {
		return v.Content[0].Column
	}
	if v != nil && v.Kind == yaml.SequenceNode && len(v.Content) > 0 {
		// the dash is two columns left of an item's value, at the least
		if c := v.Content[0].Column - 2; c > k.Column {
			return c
		}
	}
	return k.Column + d.unit
}

func pad(col int) string { return strings.Repeat(" ", col-1) }

// scalar quotes s for a YAML key or value when a plain scalar would not
// read back as the same string.
func scalar(s string) string {
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no", "on", "off", "null", "y", "n":
		return q(s)
	}
	if plainRE.MatchString(s) {
		return s
	}
	return q(s)
}

func valueString(n *yaml.Node) string {
	if n != nil && n.Kind == yaml.ScalarNode {
		return n.Value
	}
	return ""
}

func truthyNode(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind == yaml.MappingNode {
		return true // the old external: {name: x}
	}
	return n.Kind == yaml.ScalarNode && strings.EqualFold(n.Value, "true")
}

// netName is the real network a top-level networks entry stands for, ""
// when compose would make a project-scoped one.
func netName(k, v *yaml.Node) string {
	if v != nil && v.Kind == yaml.MappingNode {
		if _, n := get(v, "name"); valueString(n) != "" {
			return valueString(n)
		}
		if _, ext := get(v, "external"); truthyNode(ext) {
			if ext.Kind == yaml.MappingNode {
				if _, n := get(ext, "name"); valueString(n) != "" {
					return valueString(n)
				}
			}
			return k.Value
		}
	}
	return ""
}

// netKeyFor is the key of the top-level entry for network, "".
func (d *doc) netKeyFor(network string) string {
	_, nets := get(d.root, "networks")
	if nets == nil || nets.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(nets.Content); i += 2 {
		if netName(nets.Content[i], nets.Content[i+1]) == network {
			return nets.Content[i].Value
		}
	}
	return ""
}

// hasTopNet reports whether the file defines networks.<key>.
func (d *doc) hasTopNet(key string) bool {
	_, nets := get(d.root, "networks")
	k, _ := get(nets, key)
	return k != nil
}

// svcNetKeys are the network keys a service lists (map or list form).
func svcNetKeys(v *yaml.Node) []string {
	_, nets := get(v, "networks")
	var out []string
	switch {
	case nets == nil:
	case nets.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(nets.Content); i += 2 {
			out = append(out, nets.Content[i].Value)
		}
	case nets.Kind == yaml.SequenceNode:
		for _, it := range nets.Content {
			out = append(out, it.Value)
		}
	}
	return out
}

func aliasesOf(v *yaml.Node) []string {
	_, al := get(v, "aliases")
	var out []string
	if al != nil && al.Kind == yaml.SequenceNode {
		for _, a := range al.Content {
			out = append(out, a.Value)
		}
	}
	return out
}

// ---- networks --------------------------------------------------------------

// HasNetwork reports whether the file puts service on network with alias:
// the service lists a key with that alias, and the file's top-level entry
// for the key names the network. It does not look for markers: lines a
// person wrote count the same.
func HasNetwork(src []byte, service, network, alias string) bool {
	d, err := parse(src)
	if err != nil || d.svcs == nil {
		return false
	}
	_, v := get(d.svcs, service)
	_, nets := get(v, "networks")
	if nets == nil || nets.Kind != yaml.MappingNode {
		return false
	}
	_, top := get(d.root, "networks")
	for i := 0; i+1 < len(nets.Content); i += 2 {
		k := nets.Content[i]
		tk, tv := get(top, k.Value)
		if tk == nil || netName(tk, tv) != network {
			continue
		}
		if alias == "" || contains(aliasesOf(nets.Content[i+1]), alias) {
			return true
		}
	}
	return false
}

// AddNetwork puts a service on an external network with its alias, adding
// only marked lines. A file that already does so is returned unchanged.
func AddNetwork(src []byte, s NetSpec) (*Edit, error) {
	ed := &Edit{Before: src, After: src}
	d, err := parse(src)
	if err != nil {
		return nil, err
	}
	sk, sv, err := d.service(s.Service)
	if err != nil {
		return nil, err
	}
	_, top := get(d.root, "networks")
	topK, _ := get(d.root, "networks")
	if err := tricky(top, "the top-level networks:"); err != nil {
		return nil, err
	}
	if top != nil && !isNull(top) && top.Kind != yaml.MappingNode {
		return nil, refuse("the top-level networks: is not a mapping")
	}
	key, reuse := d.netKeyFor(s.Network), true
	if key == "" {
		reuse = false
		key = s.Key
		if key == "" {
			key = NetKey(s.Network)
		}
		if d.hasTopNet(key) {
			return nil, refuse("networks.%s exists already for another network", key)
		}
	}
	ed.Key = key
	if HasNetwork(src, s.Service, s.Network, s.Alias) {
		return ed, nil
	}
	var ins []insert
	repl := map[int]string{}
	u := d.unit
	entry := func(col int, keyMark string) []string {
		return []string{pad(col) + scalar(key) + ":  " + keyMark, pad(col+u) + "aliases: [" + scalar(s.Alias) + "]  " + Marker}
	}
	nk, nets := get(sv, "networks")
	if err := tricky(nets, "service "+s.Service+"'s networks:"); err != nil {
		return nil, err
	}
	keep := func() []string {
		keys := s.Keys
		if len(keys) == 0 {
			keys = []string{"default"}
		}
		var out []string
		for _, k := range keys {
			if k != key && (k == "default" || d.hasTopNet(k)) {
				out = append(out, k)
			}
		}
		return out
	}
	switch {
	case nk == nil:
		col := d.childCol(sk, sv)
		lines := []string{pad(col) + "networks:  " + markNet}
		for _, k := range keep() {
			lines = append(lines, pad(col+u)+scalar(k)+": {}  "+Marker)
		}
		ins = append(ins, insert{sk.Line, append(lines, entry(col+u, markNet)...)})
	case isNull(nets):
		if !bareKeyRE.MatchString(d.t.body(nk.Line)) {
			return nil, refuse("service %s's networks: has an explicit null value", s.Service)
		}
		var lines []string
		for _, k := range keep() {
			lines = append(lines, pad(nk.Column+u)+scalar(k)+": {}  "+Marker)
		}
		ins = append(ins, insert{nk.Line, append(lines, entry(nk.Column+u, markNet)...)})
	case nets.Kind == yaml.MappingNode:
		ek, ev := get(nets, key)
		switch {
		case ek == nil:
			ins = append(ins, insert{nk.Line, entry(nets.Content[0].Column, markNet)})
		case isNull(ev):
			if !bareKeyRE.MatchString(d.t.body(ek.Line)) {
				return nil, refuse("networks.%s of service %s has an explicit null or empty value", key, s.Service)
			}
			ins = append(ins, insert{ek.Line, []string{pad(ek.Column+u) + "aliases: [" + scalar(s.Alias) + "]  " + markNet}})
		case ev.Kind == yaml.MappingNode:
			if err := tricky(ev, "networks."+key+" of service "+s.Service); err != nil {
				return nil, err
			}
			ak, av := get(ev, "aliases")
			switch {
			case ak == nil:
				ins = append(ins, insert{ek.Line, []string{pad(ev.Content[0].Column) + "aliases: [" + scalar(s.Alias) + "]  " + markNet}})
			case av.Kind == yaml.SequenceNode && av.Style&yaml.FlowStyle == 0 && av.Anchor == "" && len(av.Content) > 0:
				ins = append(ins, insert{ak.Line, []string{pad(av.Content[0].Column-2) + "- " + scalar(s.Alias) + "  " + markNet}})
			default:
				return nil, refuse("the aliases of networks.%s of service %s are not a plain block list", key, s.Service)
			}
		default:
			return nil, refuse("networks.%s of service %s is not a mapping", key, s.Service)
		}
	case nets.Kind == yaml.SequenceNode:
		// The list form cannot carry an alias: each item becomes the same
		// entry in map form, keeping its original line in the marker.
		col := d.childCol(nk, nets)
		if col <= nk.Column {
			col = nk.Column + u
		}
		has := false
		for _, it := range nets.Content {
			if it.Kind != yaml.ScalarNode || it.Anchor != "" {
				return nil, refuse("service %s's networks list holds something other than plain names", s.Service)
			}
			body := d.t.body(it.Line)
			m := itemRE.FindStringSubmatch(body)
			if m == nil {
				return nil, refuse("service %s's networks list is not one plain name per line", s.Service)
			}
			if _, done := repl[it.Line]; done {
				return nil, refuse("service %s's networks list has two items on one line", s.Service)
			}
			was := markWas + q(body)
			if it.Value == key {
				has = true
				repl[it.Line] = pad(col) + m[2] + ":  " + was
				ins = append(ins, insert{it.Line, []string{pad(col+u) + "aliases: [" + scalar(s.Alias) + "]  " + markNet}})
			} else {
				repl[it.Line] = pad(col) + m[2] + ": {}  " + was
			}
		}
		if !has {
			ins = append(ins, insert{nk.Line, entry(col, markNet)})
		}
	default:
		return nil, refuse("service %s's networks: is neither a map nor a list", s.Service)
	}
	if !reuse {
		def := func(col int) []string {
			return []string{pad(col) + scalar(key) + ":  " + markNet, pad(col+u) + "name: " + scalar(s.Network) + "  " + Marker, pad(col+u) + "external: true  " + Marker}
		}
		switch {
		case topK == nil:
			col := d.root.Content[0].Column
			ins = append(ins, insert{len(d.t.lines), append([]string{pad(col) + "networks:  " + markNet}, def(col+u)...)})
		case isNull(top):
			if !bareKeyRE.MatchString(d.t.body(topK.Line)) {
				return nil, refuse("the top-level networks: has an explicit null value")
			}
			ins = append(ins, insert{topK.Line, def(topK.Column + u)})
		default:
			ins = append(ins, insert{topK.Line, def(top.Content[0].Column)})
		}
	}
	ed.After = d.t.splice(ins, repl, nil)
	ed.Changed = !bytes.Equal(ed.After, src)
	if _, err := parse(ed.After); err != nil {
		return nil, fmt.Errorf("the edit would not parse (%v) — please report this", err)
	}
	if !HasNetwork(ed.After, s.Service, s.Network, s.Alias) {
		return nil, refuse("the edited file would still not put %s on %s — please report this", s.Service, s.Network)
	}
	return ed, nil
}

// RemoveNetwork removes NgiTool's marked network lines of service, puts
// converted list items back, and drops the top-level entry NgiTool added
// once no service uses it. Lines a person wrote are never touched.
func RemoveNetwork(src []byte, service string) (*Edit, error) {
	ed := &Edit{Before: src, After: src}
	d, err := parse(src)
	if err != nil {
		return nil, err
	}
	if d.svcs == nil {
		return ed, nil
	}
	_, sv := get(d.svcs, service)
	nk, _ := get(sv, "networks")
	if nk == nil {
		return ed, nil
	}
	out, err := stripBlock(d.t, nk, true)
	if err != nil {
		return nil, err
	}
	out, err = dropUnusedNets(out)
	if err != nil {
		return nil, err
	}
	ed.After = out
	ed.Changed = !bytes.Equal(out, src)
	return ed, nil
}

// stripBlock deletes the marked lines in the block of key k, restores
// "was" lines (when restore) and deletes k's own line too when NgiTool
// wrote it and nothing else is left under it.
func stripBlock(t text, k *yaml.Node, restore bool) ([]byte, error) {
	end := t.extent(k.Line, k.Column)
	repl, del := map[int]string{}, map[int]bool{}
	left := false
	for i := k.Line + 1; i <= end; i++ {
		b := t.body(i)
		if m := wasRE.FindStringSubmatch(b); m != nil && restore {
			var orig string
			if err := json.Unmarshal([]byte(m[1]), &orig); err != nil {
				return nil, fmt.Errorf("line %d: unreadable ngitool marker: %v", i, err)
			}
			repl[i] = orig
			left = true
			continue
		}
		if isMarked(b) {
			del[i] = true
		} else if isContent(b) {
			left = true
		}
	}
	if !left && isMarked(t.body(k.Line)) {
		del[k.Line] = true
	}
	return t.unsplice(repl, del), nil
}

// unsplice is splice without inserts, keeping a missing final line ending
// missing when the old last line goes.
func (t text) unsplice(repl map[int]string, del map[int]bool) []byte {
	out := t.splice(nil, repl, del)
	if len(t.lines) > 0 && del[len(t.lines)] && lineEnd(t.lines[len(t.lines)-1]) == "" {
		out = bytes.TrimSuffix(out, []byte(t.eol))
	}
	return out
}

// dropUnusedNets removes marked top-level network entries no service
// lists any more, then the marked networks: line when it is left empty.
func dropUnusedNets(src []byte) ([]byte, error) {
	d, err := parse(src)
	if err != nil {
		return nil, err
	}
	topK, top := get(d.root, "networks")
	if topK == nil || top == nil || top.Kind != yaml.MappingNode {
		return src, nil
	}
	used := map[string]bool{}
	if d.svcs != nil && d.svcs.Kind == yaml.MappingNode {
		for i := 1; i < len(d.svcs.Content); i += 2 {
			for _, k := range svcNetKeys(d.svcs.Content[i]) {
				used[k] = true
			}
		}
	}
	del := map[int]bool{}
	left := false
	for i := 0; i+1 < len(top.Content); i += 2 {
		k := top.Content[i]
		if used[k.Value] || !isMarked(d.t.body(k.Line)) {
			left = true
			continue
		}
		del[k.Line] = true
		for j := k.Line + 1; j <= d.t.extent(k.Line, k.Column); j++ {
			if isMarked(d.t.body(j)) {
				del[j] = true
			}
		}
	}
	if !left && isMarked(d.t.body(topK.Line)) {
		del[topK.Line] = true
	}
	return d.t.unsplice(nil, del), nil
}

// ---- volumes ---------------------------------------------------------------

// AddMount adds a bind mount to a service as marked lines (long syntax).
func AddMount(src []byte, m MountSpec) (*Edit, error) {
	ed := &Edit{Before: src, After: src}
	d, err := parse(src)
	if err != nil {
		return nil, err
	}
	sk, sv, err := d.service(m.Service)
	if err != nil {
		return nil, err
	}
	u := d.unit
	item := func(col int) []string {
		l := []string{pad(col) + "- type: bind  " + markMount, pad(col+2) + "source: " + q(m.Source) + "  " + Marker, pad(col+2) + "target: " + q(m.Target) + "  " + Marker}
		if m.ReadOnly {
			l = append(l, pad(col+2)+"read_only: true  "+Marker)
		}
		return l
	}
	vk, vols := get(sv, "volumes")
	if err := tricky(vols, "service "+m.Service+"'s volumes:"); err != nil {
		return nil, err
	}
	var ins []insert
	switch {
	case vk == nil:
		col := d.childCol(sk, sv)
		ins = append(ins, insert{sk.Line, append([]string{pad(col) + "volumes:  " + markMount}, item(col+u)...)})
	case vols.Kind == yaml.SequenceNode && len(vols.Content) > 0:
		for _, it := range vols.Content {
			if err := tricky(it, "a volume of service "+m.Service); err != nil {
				return nil, err
			}
			if mountTarget(it) == m.Target {
				if it.Kind == yaml.MappingNode && isMarked(d.t.body(it.Line)) {
					return ed, nil // NgiTool's own, already there
				}
				return nil, refuse("service %s already mounts something over %s", m.Service, m.Target)
			}
		}
		col := vols.Content[0].Column - 2
		if col < vk.Column {
			col = vk.Column
		}
		ins = append(ins, insert{vk.Line, item(col)})
	default:
		return nil, refuse("service %s's volumes: is not a plain block list", m.Service)
	}
	ed.After = d.t.splice(ins, nil, nil)
	ed.Changed = true
	if _, err := parse(ed.After); err != nil {
		return nil, fmt.Errorf("the edit would not parse (%v) — please report this", err)
	}
	return ed, nil
}

// mountTarget is the container path of a volumes item (short or long).
func mountTarget(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		_, t := get(n, "target")
		return valueString(t)
	case yaml.ScalarNode:
		parts := strings.Split(n.Value, ":")
		if len(parts) == 1 {
			return parts[0]
		}
		return parts[1]
	}
	return ""
}

// RemoveMount removes NgiTool's marked volumes lines of service.
func RemoveMount(src []byte, service string) (*Edit, error) {
	ed := &Edit{Before: src, After: src}
	d, err := parse(src)
	if err != nil {
		return nil, err
	}
	if d.svcs == nil {
		return ed, nil
	}
	_, sv := get(d.svcs, service)
	vk, _ := get(sv, "volumes")
	if vk == nil {
		return ed, nil
	}
	out, err := stripBlock(d.t, vk, false)
	if err != nil {
		return nil, err
	}
	ed.After = out
	ed.Changed = !bytes.Equal(out, src)
	return ed, nil
}

// HasMarks reports whether the file holds any line NgiTool wrote.
func HasMarks(src []byte) bool {
	t := splitText(src)
	for i := 1; i <= len(t.lines); i++ {
		if isMarked(t.body(i)) {
			return true
		}
	}
	return false
}

// ManualMountSnippet is what to paste when NgiTool refuses a mount edit.
func ManualMountSnippet(service string, m Mount) string {
	l := []string{"services:", "  " + service + ":", "    volumes:", "      - type: bind", "        source: " + m.Source, "        target: " + m.Target}
	if m.ReadOnly {
		l = append(l, "        read_only: true")
	}
	return strings.Join(l, "\n")
}

// ---- which file ------------------------------------------------------------

// ServiceFile is the file of files that gets a service's lines: the first
// one defining its image: or build:, else the first one naming it at all.
func ServiceFile(files []string, service string) (string, error) {
	first := ""
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc struct {
			Services map[string]map[string]any `yaml:"services"`
		}
		if yaml.Unmarshal(b, &doc) != nil {
			continue
		}
		s, ok := doc.Services[service]
		if !ok {
			continue
		}
		if _, img := s["image"]; img {
			return f, nil
		}
		if _, bld := s["build"]; bld {
			return f, nil
		}
		if first == "" {
			first = f
		}
	}
	if first == "" {
		return "", fmt.Errorf("no compose file of the app defines service %s (it may come from include: or extends:)", service)
	}
	return first, nil
}
