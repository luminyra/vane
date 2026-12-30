package vane

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/veto"
)

// state is an immutable, compiled document.
type state struct {
	doc   Document
	flags map[string]*flag
	keys  []string // sorted
	// chained says that a flag has prerequisites.
	chained bool
}

type flag struct {
	key        string
	typ        Type
	variants   []variant // sorted by name
	def        int
	killed     bool
	serverOnly bool
	salt       string
	bucketBy   attr
	requires   []prereq
	// steps is how many flags one evaluation looks at when it keeps no
	// results, counted to maxSteps+1.
	steps  int
	after  time.Time
	before time.Time
	rules  []rule
}

// maxSteps is how many flags an evaluation looks at without keeping their
// results. Prerequisites that share prerequisites double with each link of the
// chain, so beyond it every flag is evaluated once.
const maxSteps = 16

type variant struct {
	name  string
	value any // bool, string, int, float64 or json.RawMessage
}

type prereq struct {
	key      string
	flag     *flag
	variants []int // indices into flag.variants, sorted
}

type rule struct {
	id        string
	conds     []cond
	percent   bool
	threshold int // admitted buckets are below it
	serve     int
	split     []split
}

type split struct {
	variant int
	upto    int64 // cumulative weight
}

type cond struct {
	attr    attr
	set     stringSet
	version constraint
}

// stringSet is a list for a few values and a map for many.
type stringSet struct {
	list []string
	m    map[string]struct{}
}

func newStringSet(values []string) stringSet {
	if len(values) <= 8 {
		return stringSet{list: slices.Clone(values)}
	}
	m := make(map[string]struct{}, len(values))
	for _, v := range values {
		m[v] = struct{}{}
	}
	return stringSet{m: m}
}

func (s *stringSet) has(v string) bool {
	if s.m != nil {
		_, ok := s.m[v]
		return ok
	}
	return slices.Contains(s.list, v)
}

const maxViolations = 100

type checker struct{ err veto.Error }

func (c *checker) add(field, reason, message string) {
	if len(c.err.Violations) == maxViolations {
		c.err.Omitted++
		return
	}
	c.err.Violations = append(c.err.Violations, veto.Violation{Field: field, Reason: reason, Message: message})
}

// compile validates doc and builds its state. The state keeps a deep copy
// of doc.
func compile(doc Document) (*state, error) {
	c := &checker{}
	st := &state{doc: cloneDocument(doc), flags: make(map[string]*flag, len(doc.Flags))}
	st.keys = sortedKeys(doc.Flags)
	for _, key := range st.keys {
		f := doc.Flags[key]
		at := "flags." + key
		if !validKey(key) {
			c.add(at, "INVALID_FORMAT", "must be 1 to 128 letters, digits, '-', '_', '.' or ':'")
		}
		st.flags[key] = c.flag(at, key, &f)
	}
	served := map[*flag][]int{}
	for _, key := range st.keys {
		c.link(st, key, served)
	}
	c.cycles(st)
	if len(c.err.Violations) > 0 {
		return nil, &c.err
	}
	return st, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func validKey(key string) bool {
	if key == "" || len(key) > 128 {
		return false
	}
	for i := range len(key) {
		switch c := key[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == ':':
		default:
			return false
		}
	}
	return true
}

func (c *checker) flag(at, key string, f *Flag) *flag {
	cf := &flag{key: key, typ: f.Type, killed: f.Killed, serverOnly: f.ServerOnly, salt: f.Salt,
		after: f.After, before: f.Before, def: -1}
	if cf.typ == "" {
		cf.typ = Bool
	}
	if cf.salt == "" {
		cf.salt = key
	}
	switch cf.typ {
	case Bool, String, Int, Float, JSON:
	default:
		c.add(at+".type", "ONE_OF", "must be one of bool, string, int, float, json")
	}
	c.variants(at, cf, f.Variants)
	cf.def = c.variantRef(at+".default", cf, f.Default)
	bucketBy := f.BucketBy
	if bucketBy == "" {
		bucketBy = AttrSubject
	}
	cf.bucketBy = attrNamed(bucketBy)
	if cf.bucketBy.list() {
		c.add(at+".bucket_by", "INVALID_FORMAT", "must name an attribute with one value")
	}
	if !f.After.IsZero() && !f.Before.IsZero() && !f.Before.After(f.After) {
		c.add(at+".before", "TOO_SMALL", "must be after after")
	}
	ids := make(map[string]bool, len(f.Rules))
	for i := range f.Rules {
		r := &f.Rules[i]
		rat := at + ".rules[" + strconv.Itoa(i) + "]"
		switch {
		case r.ID == "":
			c.add(rat+".id", "REQUIRED", "is required")
		case ids[r.ID]:
			c.add(rat+".id", "DUPLICATE", "is used by another rule of the flag")
		}
		ids[r.ID] = true
		cf.rules = append(cf.rules, c.rule(rat, cf, r))
	}
	for i, p := range f.Requires {
		cf.requires = append(cf.requires, prereq{key: p.Flag})
		if p.Flag == "" {
			c.add(at+".requires["+strconv.Itoa(i)+"].flag", "REQUIRED", "is required")
		}
	}
	return cf
}

func (c *checker) variants(at string, cf *flag, variants map[string]any) {
	if len(variants) == 0 {
		if cf.typ == Bool {
			cf.variants = []variant{{"off", false}, {"on", true}}
			return
		}
		c.add(at+".variants", "REQUIRED", "is required for a flag of type "+string(cf.typ))
		return
	}
	for _, name := range sortedKeys(variants) {
		vat := at + ".variants." + name
		if name == "" {
			c.add(vat, "REQUIRED", "needs a name")
		}
		v, ok := convert(cf.typ, variants[name])
		if !ok {
			c.add(vat, "INVALID_TYPE", "must be a value of type "+string(cf.typ))
		}
		cf.variants = append(cf.variants, variant{name, v})
	}
}

// convert returns v as a value of type t.
func convert(t Type, v any) (any, bool) {
	switch t {
	case Bool:
		b, ok := v.(bool)
		return b, ok
	case String:
		s, ok := v.(string)
		return s, ok
	case Int:
		return toInt(v)
	case Float:
		return toFloat(v)
	case JSON:
		raw, err := json.Marshal(v)
		return json.RawMessage(raw), err == nil
	}
	return nil, false
}

func toInt(v any) (any, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int8:
		return int(n), true
	case int16:
		return int(n), true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint8:
		return int(n), true
	case uint16:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		if n > math.MaxInt64 {
			return nil, false
		}
		return int(n), true
	case uint:
		if uint64(n) > math.MaxInt64 {
			return nil, false
		}
		return int(n), true
	case float32:
		return toInt(float64(n))
	case float64:
		if n != math.Trunc(n) || n < math.MinInt64 || n >= math.MaxInt64 {
			return nil, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return nil, false
}

func toFloat(v any) (any, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case float32:
		return toFloat(float64(n))
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	if i, ok := toInt(v); ok {
		return float64(i.(int)), true
	}
	return nil, false
}

// variantRef returns the index of the named variant.
func (c *checker) variantRef(field string, cf *flag, name string) int {
	if name == "" {
		c.add(field, "REQUIRED", "is required")
		return -1
	}
	i := cf.variant(name)
	if i < 0 && len(cf.variants) > 0 {
		c.add(field, "NOT_FOUND", "names no variant of the flag")
	}
	return i
}

func (f *flag) variant(name string) int {
	i, ok := slices.BinarySearchFunc(f.variants, name, func(v variant, name string) int {
		return strings.Compare(v.name, name)
	})
	if !ok {
		return -1
	}
	return i
}

func (c *checker) rule(at string, cf *flag, r *Rule) rule {
	cr := rule{id: r.ID, serve: -1, threshold: Buckets}
	lists := []struct {
		name   string
		attr   attrKind
		values []string
	}{
		{"subjects", attrSubject, r.Subjects}, {"apps", attrApp, r.Apps}, {"orgs", attrOrg, r.Orgs},
		{"roles", attrRoles, r.Roles}, {"org_roles", attrOrgRoles, r.OrgRoles},
		{"platforms", attrPlatform, r.Platforms}, {"auth_methods", attrAuthMethod, r.AuthMethods},
	}
	for _, l := range lists {
		if l.values != nil {
			if len(l.values) == 0 {
				c.add(at+"."+l.name, "REQUIRED", "must list at least one value")
			}
			cr.conds = append(cr.conds, cond{attr: attr{kind: l.attr}, set: newStringSet(l.values)})
		}
	}
	for _, name := range sortedKeys(r.Attributes) {
		values := r.Attributes[name]
		if name == "" {
			c.add(at+".attributes", "REQUIRED", "needs attribute names")
		}
		if len(values) == 0 {
			c.add(at+".attributes."+name, "REQUIRED", "must list at least one value")
		}
		cr.conds = append(cr.conds, cond{attr: attrNamed(name), set: newStringSet(values)})
	}
	if r.Version != "" {
		con, err := parseConstraint(r.Version)
		if err != nil {
			c.add(at+".version", "INVALID_FORMAT", err.Error())
		}
		cr.conds = append(cr.conds, cond{attr: attr{kind: attrClientVersion}, version: con})
	}
	if r.Percent != nil {
		p := *r.Percent
		cr.percent = true
		if !(p >= 0 && p <= 100) {
			c.add(at+".percent", "BETWEEN", "must be between 0 and 100")
		} else {
			cr.threshold = int(math.Round(p * 100))
		}
	}
	switch {
	case r.Serve != "" && len(r.Split) > 0:
		c.add(at+".split", "CONFLICT", "excludes serve")
	case r.Serve != "":
		cr.serve = c.variantRef(at+".serve", cf, r.Serve)
	case len(r.Split) > 0:
		var total int64
		for i, w := range r.Split {
			wat := at + ".split[" + strconv.Itoa(i) + "]"
			v := c.variantRef(wat+".variant", cf, w.Variant)
			if w.Weight < 0 || w.Weight > 1_000_000 {
				c.add(wat+".weight", "BETWEEN", "must be between 0 and 1000000")
				continue
			}
			total += int64(w.Weight)
			cr.split = append(cr.split, split{variant: v, upto: total})
		}
		if total == 0 {
			c.add(at+".split", "TOO_SMALL", "needs a positive weight")
		}
	default:
		c.add(at+".serve", "REQUIRED", "is required, or split")
	}
	return cr
}

// link resolves the prerequisites of a flag. served has the variants that are
// true of the flags that were required without a list, which share them.
func (c *checker) link(st *state, key string, served map[*flag][]int) {
	cf := st.flags[key]
	f := st.doc.Flags[key]
	st.chained = st.chained || len(cf.requires) > 0
	for i := range cf.requires {
		p := &cf.requires[i]
		pat := "flags." + key + ".requires[" + strconv.Itoa(i) + "]"
		if p.key == "" {
			continue
		}
		target, ok := st.flags[p.key]
		if !ok {
			c.add(pat+".flag", "NOT_FOUND", "names no flag")
			continue
		}
		p.flag = target
		names := f.Requires[i].Variants
		if len(names) == 0 {
			if target.typ != Bool {
				c.add(pat+".variants", "REQUIRED", "is required unless the flag is a bool")
				continue
			}
			on, ok := served[target]
			if !ok {
				for j, v := range target.variants {
					if v.value == true {
						on = append(on, j)
					}
				}
				served[target] = on
			}
			p.variants = on
			continue
		}
		for j, name := range names {
			if v := target.variant(name); v >= 0 {
				p.variants = append(p.variants, v)
			} else {
				c.add(pat+".variants["+strconv.Itoa(j)+"]", "NOT_FOUND", "names no variant of "+p.key)
			}
		}
		slices.Sort(p.variants)
	}
}

// cycles reports prerequisites that lead back to their flag, and counts the
// steps of every flag.
func (c *checker) cycles(st *state) {
	const (
		unvisited = iota
		visiting
		done
	)
	color := make(map[string]int, len(st.flags))
	var path []string
	var visit func(key string)
	visit = func(key string) {
		color[key] = visiting
		path = append(path, key)
		fl := st.flags[key]
		fl.steps = 1
		for _, p := range fl.requires {
			if p.flag == nil {
				continue
			}
			switch color[p.key] {
			case visiting:
				message := "forms a cycle"
				if len(c.err.Violations) < maxViolations { // else it is only counted
					start := slices.Index(path, p.key)
					message += ": " + strings.Join(append(slices.Clone(path[start:]), p.key), " -> ")
				}
				c.add("flags."+p.key+".requires", "CYCLE", message)
			case unvisited:
				visit(p.key)
			}
			fl.steps = min(fl.steps+p.flag.steps, maxSteps+1)
		}
		path = path[:len(path)-1]
		color[key] = done
	}
	for _, key := range st.keys {
		if color[key] == unvisited {
			visit(key)
		}
	}
}
