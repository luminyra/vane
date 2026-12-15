package vane

import (
	"slices"
	"testing"
)

func TestParseVersion(t *testing.T) {
	valid := map[string]version{
		"1":                    {major: 1, parts: 1},
		"1.2":                  {major: 1, minor: 2, parts: 2},
		"v1.2.3":               {major: 1, minor: 2, patch: 3, parts: 3},
		"0.0.0":                {parts: 3},
		"1.2.3-beta.1":         {major: 1, minor: 2, patch: 3, pre: "beta.1", parts: 3},
		"1.2.3-rc-1+build.5":   {major: 1, minor: 2, patch: 3, pre: "rc-1", parts: 3},
		"1.2.3+20260101":       {major: 1, minor: 2, patch: 3, parts: 3},
		"10.20.30-0A.is.legal": {major: 10, minor: 20, patch: 30, pre: "0A.is.legal", parts: 3},
		"18446744073709551615": {major: 18446744073709551615, parts: 1},
	}
	for s, want := range valid {
		got, err := parseVersion(s)
		if err != nil || got != want {
			t.Errorf("%q: %+v, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "v", "1.", ".1", "1.2.3.4", "01.2.3", "1.02", "1.2.3-", "1.2.3-01", "1.2.3-a..b",
		"1.2.3+", "1.2.3+a_b", "1.2-beta", "1.x", "a.b.c", " 1.2.3", "1.2.3-ä", "99999999999999999999", string(make([]byte, 300))} {
		if v, err := parseVersion(s); err == nil {
			t.Errorf("%q parsed as %+v", s, v)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	// SemVer 2.0.0, section 11, in ascending order.
	ordered := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "2.0.0", "2.1.0", "2.1.1",
	}
	for i, a := range ordered {
		va, _ := parseVersion(a)
		for j, b := range ordered {
			vb, _ := parseVersion(b)
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := va.compare(vb); got != want {
				t.Errorf("compare(%s, %s) = %d, want %d", a, b, got, want)
			}
		}
	}
	a, _ := parseVersion("1.2.3+a")
	b, _ := parseVersion("1.2.3+b")
	if a.compare(b) != 0 {
		t.Error("build metadata must not order")
	}
}

func TestConstraint(t *testing.T) {
	tests := []struct {
		constraint string
		yes, no    []string
	}{
		{">=2.3.0 <3", []string{"2.3.0", "2.9.9"}, []string{"2.2.9", "3.0.0", "3.0.0-beta"}},
		{">=2.3.0, <3", []string{"2.3.0"}, []string{"3.0.0"}},
		{"1.2.3", []string{"1.2.3", "v1.2.3+b"}, []string{"1.2.4"}},
		{"=1.2", []string{"1.2.0"}, []string{"1.2.1"}},
		{"==1", []string{"1.0.0"}, []string{"1.0.1"}},
		{"!=1.2.3", []string{"1.2.4"}, []string{"1.2.3"}},
		{">1.2.3", []string{"1.2.4", "1.3.0-a"}, []string{"1.2.3", "1.2.3-z"}},
		{"<=1.2.3", []string{"1.2.3", "1.2.3-rc.1"}, []string{"1.2.4"}},
		{"^1.4", []string{"1.4.0", "1.9.9"}, []string{"1.3.9", "2.0.0", "2.0.0-alpha"}},
		{"^1", []string{"1.0.0", "1.99.0"}, []string{"2.0.0"}},
		{"^0.2.3", []string{"0.2.3", "0.2.9"}, []string{"0.3.0", "0.2.2"}},
		{"^0.2", []string{"0.2.0", "0.2.9"}, []string{"0.3.0"}},
		{"^0.0.3", []string{"0.0.3"}, []string{"0.0.4"}},
		{"^0", []string{"0.0.0", "0.9.0"}, []string{"1.0.0"}},
		{"~2.3.1", []string{"2.3.1", "2.3.9"}, []string{"2.4.0", "2.3.0"}},
		{"~2.3", []string{"2.3.0"}, []string{"2.4.0"}},
		{"~2", []string{"2.0.0", "2.9.0"}, []string{"3.0.0"}},
		{"^1.4 || >=3 <3.2 || 0.9.0", []string{"1.5.0", "3.1.0", "0.9.0"}, []string{"2.0.0", "3.2.0", "0.9.1"}},
		{">=1.0.0-beta.2", []string{"1.0.0-beta.11", "1.0.0"}, []string{"1.0.0-beta.1", "1.0.0-alpha"}},
	}
	for _, tt := range tests {
		c, err := parseConstraint(tt.constraint)
		if err != nil {
			t.Errorf("%q: %v", tt.constraint, err)
			continue
		}
		for _, s := range tt.yes {
			if v, _ := parseVersion(s); !c.matches(v) {
				t.Errorf("%q must match %s", tt.constraint, s)
			}
		}
		for _, s := range tt.no {
			if v, _ := parseVersion(s); c.matches(v) {
				t.Errorf("%q must not match %s", tt.constraint, s)
			}
		}
	}
	for _, s := range []string{"", "||", ">=1 ||", ">=x", "=>1", "^", "1.2.3.4", "> 1", string(make([]byte, 2000))} {
		if _, err := parseConstraint(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
}

func FuzzVersion(f *testing.F) {
	for _, s := range []string{"1.2.3", "v1.0.0-rc.1+b", "0.0.1-0", "1.2", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := parseVersion(s)
		if err != nil {
			return
		}
		if v.compare(v) != 0 {
			t.Fatalf("%q does not equal itself", s)
		}
		w, _ := parseVersion("1.0.0")
		if v.compare(w) != -w.compare(v) {
			t.Fatalf("compare of %q is not antisymmetric", s)
		}
	})
}

func FuzzConstraint(f *testing.F) {
	for _, s := range []string{">=1.2.0 <2", "^1.4 || ~2", "!=0.0.1-a", "1"} {
		f.Add(s, "1.5.0")
	}
	f.Fuzz(func(t *testing.T, s, ver string) {
		c, err := parseConstraint(s)
		v, verr := parseVersion(ver)
		if err != nil || verr != nil {
			return
		}
		want := slices.ContainsFunc(c, func(all []comparison) bool {
			return !slices.ContainsFunc(all, func(cmp comparison) bool { return !cmp.holds(v) })
		})
		if c.matches(v) != want {
			t.Fatalf("%q on %q", s, ver)
		}
	})
}
