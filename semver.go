package vane

import (
	"errors"
	"math"
	"strings"
)

// version is a parsed semantic version. pre is the prerelease, without its
// leading '-'; build metadata is dropped, since it does not order versions.
type version struct {
	major, minor, patch uint64
	pre                 string
	parts               int // how many of major, minor and patch were written
}

const maxVersionLen = 256

var errVersion = errors.New("invalid version")

// parseVersion reads "1", "1.2", "1.2.3", with an optional leading 'v', an
// optional "-prerelease" and "+build". Missing parts are 0. It does not
// allocate.
func parseVersion(s string) (version, error) {
	var v version
	if len(s) > maxVersionLen {
		return v, errVersion
	}
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		if !validIdents(s[i+1:], false) {
			return v, errVersion
		}
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre = s[i+1:]
		if !validIdents(v.pre, true) {
			return v, errVersion
		}
		s = s[:i]
	}
	nums := [3]*uint64{&v.major, &v.minor, &v.patch}
	for {
		if v.parts == 3 {
			return v, errVersion
		}
		part, rest, more := strings.Cut(s, ".")
		n, ok := number(part)
		if !ok {
			return v, errVersion
		}
		*nums[v.parts] = n
		v.parts++
		if !more {
			break
		}
		s = rest
	}
	if v.pre != "" && v.parts < 3 {
		return v, errVersion
	}
	return v, nil
}

// number parses a decimal without a leading zero, as SemVer requires.
func number(s string) (uint64, bool) {
	if s == "" || len(s) > 20 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	var n uint64
	for i := range len(s) {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (math.MaxUint64-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

// validIdents checks dot-separated identifiers of [0-9A-Za-z-]; numeric
// prerelease identifiers must not have leading zeros.
func validIdents(s string, pre bool) bool {
	if s == "" {
		return false
	}
	for id := range strings.SplitSeq(s, ".") {
		if id == "" {
			return false
		}
		digits := true
		for i := range len(id) {
			c := id[i]
			switch {
			case c >= '0' && c <= '9':
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-':
				digits = false
			default:
				return false
			}
		}
		if pre && digits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

// compare orders versions as SemVer 2.0.0 does: by major, minor and patch,
// then a version with a prerelease before the same one without, then the
// prerelease identifiers in turn.
func (v version) compare(w version) int {
	for _, d := range [3][2]uint64{{v.major, w.major}, {v.minor, w.minor}, {v.patch, w.patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case v.pre == w.pre:
		return 0
	case v.pre == "":
		return 1
	case w.pre == "":
		return -1
	}
	a, b := v.pre, w.pre
	for a != "" && b != "" {
		var x, y string
		x, a, _ = strings.Cut(a, ".")
		y, b, _ = strings.Cut(b, ".")
		if c := compareIdent(x, y); c != 0 {
			return c
		}
	}
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return -1
	default:
		return 1
	}
}

// compareIdent orders prerelease identifiers: numeric ones numerically and
// before alphanumeric ones, which compare in ASCII order.
func compareIdent(x, y string) int {
	nx, xNum := number(x)
	ny, yNum := number(y)
	switch {
	case xNum && yNum:
		switch {
		case nx < ny:
			return -1
		case nx > ny:
			return 1
		}
		return 0
	case xNum:
		return -1
	case yNum:
		return 1
	}
	return strings.Compare(x, y)
}

// constraint is a disjunction of conjunctions of comparisons.
type constraint [][]comparison

type comparison struct {
	op op
	v  version
}

type op uint8

const (
	opEQ op = iota
	opNE
	opGT
	opGE
	opLT
	opLE
)

var errConstraint = errors.New(`must be comparisons such as ">=1.2.0 <2", "^1.4" or "~2.3", joined by "||"`)

// parseConstraint reads comparisons separated by spaces or commas, all of
// which must hold, and alternatives separated by "||". The operators are =,
// !=, >, >=, <, <=, ^ (same major version, or same minor below 1.0) and ~
// (same minor version, or same major when only the major is written). A
// version without an operator must be equal. "<3" also excludes the
// prereleases of 3.0.0, such as 3.0.0-beta, as ^ and ~ do.
func parseConstraint(s string) (constraint, error) {
	if len(s) > 1024 {
		return nil, errConstraint
	}
	var c constraint
	for alt := range strings.SplitSeq(s, "||") {
		var all []comparison
		for f := range strings.FieldsFuncSeq(alt, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
			cmp, err := parseComparison(f)
			if err != nil {
				return nil, errConstraint
			}
			all = append(all, cmp...)
		}
		if len(all) == 0 {
			return nil, errConstraint
		}
		c = append(c, all)
	}
	return c, nil
}

func parseComparison(s string) ([]comparison, error) {
	ops := []struct {
		text string
		op   op
	}{{">=", opGE}, {"<=", opLE}, {"!=", opNE}, {"==", opEQ}, {">", opGT}, {"<", opLT}, {"=", opEQ}, {"^", 0}, {"~", 0}}
	for _, o := range ops {
		rest, ok := strings.CutPrefix(s, o.text)
		if !ok {
			continue
		}
		v, err := parseVersion(rest)
		if err != nil {
			return nil, err
		}
		switch o.text {
		case "^":
			return []comparison{{opGE, v}, {opLT, caret(v)}}, nil
		case "~":
			return []comparison{{opGE, v}, {opLT, tilde(v)}}, nil
		}
		if o.op == opLT && v.pre == "" {
			v.pre = "0" // <3 excludes 3.0.0-beta, which is a version 3
		}
		return []comparison{{o.op, v}}, nil
	}
	v, err := parseVersion(s)
	if err != nil {
		return nil, err
	}
	return []comparison{{opEQ, v}}, nil
}

// caret is the first version that ^v excludes.
func caret(v version) version {
	switch {
	case v.major > 0 || v.parts == 1:
		return version{major: v.major + 1, pre: "0"}
	case v.minor > 0 || v.parts == 2:
		return version{minor: v.minor + 1, pre: "0"}
	default:
		return version{patch: v.patch + 1, pre: "0"}
	}
}

// tilde is the first version that ~v excludes.
func tilde(v version) version {
	if v.parts == 1 {
		return version{major: v.major + 1, pre: "0"}
	}
	return version{major: v.major, minor: v.minor + 1, pre: "0"}
}

// matches reports whether v satisfies the constraint.
func (c constraint) matches(v version) bool {
	for _, all := range c {
		ok := true
		for _, cmp := range all {
			if !cmp.holds(v) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (c comparison) holds(v version) bool {
	n := v.compare(c.v)
	switch c.op {
	case opEQ:
		return n == 0
	case opNE:
		return n != 0
	case opGT:
		return n > 0
	case opGE:
		return n >= 0
	case opLT:
		return n < 0
	default:
		return n <= 0
	}
}
