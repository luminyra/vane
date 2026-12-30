package vane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/seal/pass"
	"github.com/luminyra/veto"
)

func mustNew(t testing.TB, doc Document, opts Options) *Flags {
	t.Helper()
	f, err := New(doc, opts)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func onFor(rules ...Rule) Document {
	return Document{Flags: map[string]Flag{"f": {Default: "off", Rules: rules}}}
}

func with(c Context) context.Context { return NewContext(context.Background(), c) }

func TestRules(t *testing.T) {
	tests := []struct {
		name string
		rule Rule
		ctx  Context
		want bool
	}{
		{"no conditions", Rule{}, Context{}, true},
		{"subject listed", Rule{Subjects: []string{"u1", "u2"}}, Context{Subject: "u2"}, true},
		{"subject not listed", Rule{Subjects: []string{"u1"}}, Context{Subject: "u3"}, false},
		{"no subject", Rule{Subjects: []string{"u1"}}, Context{}, false},
		{"empty value never matches", Rule{Subjects: []string{""}}, Context{}, false},
		{"org listed", Rule{Orgs: []string{"acme"}}, Context{Org: "acme"}, true},
		{"org not listed", Rule{Orgs: []string{"acme"}}, Context{Org: "globex"}, false},
		{"app listed", Rule{Apps: []string{"web"}}, Context{App: "web"}, true},
		{"app not listed", Rule{Apps: []string{"web"}}, Context{App: "cli"}, false},
		{"role held", Rule{Roles: []string{"beta", "staff"}}, Context{Roles: []string{"user", "staff"}}, true},
		{"role not held", Rule{Roles: []string{"beta"}}, Context{Roles: []string{"user"}}, false},
		{"no roles", Rule{Roles: []string{"beta"}}, Context{}, false},
		{"org role held", Rule{OrgRoles: []string{"owner"}}, Context{OrgRoles: []string{"owner"}}, true},
		{"org role not held", Rule{OrgRoles: []string{"owner"}}, Context{Roles: []string{"owner"}}, false},
		{"platform", Rule{Platforms: []string{"ios", "android"}}, Context{Platform: "android"}, true},
		{"other platform", Rule{Platforms: []string{"ios"}}, Context{Platform: "web"}, false},
		{"auth method", Rule{AuthMethods: []string{"api_key"}}, Context{AuthMethod: "api_key"}, true},
		{"other auth method", Rule{AuthMethods: []string{"api_key"}}, Context{AuthMethod: "jwt"}, false},
		{"attribute equal", Rule{Attributes: map[string][]string{"plan": {"pro"}}}, Context{Attrs: map[string]string{"plan": "pro"}}, true},
		{"attribute in", Rule{Attributes: map[string][]string{"plan": {"pro", "team"}}}, Context{Attrs: map[string]string{"plan": "team"}}, true},
		{"attribute other", Rule{Attributes: map[string][]string{"plan": {"pro"}}}, Context{Attrs: map[string]string{"plan": "free"}}, false},
		{"attribute missing", Rule{Attributes: map[string][]string{"plan": {"pro"}}}, Context{}, false},
		{"built-in attribute", Rule{Attributes: map[string][]string{"org": {"acme"}}}, Context{Org: "acme"}, true},
		{"built-in name in Attrs ignored", Rule{Attributes: map[string][]string{"org": {"acme"}}}, Context{Attrs: map[string]string{"org": "acme"}}, false},
		{"list attribute", Rule{Attributes: map[string][]string{"scopes": {"admin:write"}}}, Context{Scopes: []string{"read", "admin:write"}}, true},
		{"list attribute missing", Rule{Attributes: map[string][]string{"scopes": {"admin:write"}}}, Context{Scopes: []string{"read"}}, false},
		{"client version attribute", Rule{Attributes: map[string][]string{"client_version": {"2.0.0"}}}, Context{ClientVersion: "2.0.0"}, true},
		{"version in range", Rule{Version: ">=2.3.0 <3"}, Context{ClientVersion: "2.4.1"}, true},
		{"version below", Rule{Version: ">=2.3.0 <3"}, Context{ClientVersion: "2.2.9"}, false},
		{"version alternatives", Rule{Version: "^1.4 || ^3"}, Context{ClientVersion: "3.1.0"}, true},
		{"no version", Rule{Version: ">=1"}, Context{}, false},
		{"invalid version", Rule{Version: ">=1"}, Context{ClientVersion: "latest"}, false},
		{"all conditions hold", Rule{Orgs: []string{"acme"}, Roles: []string{"beta"}, Platforms: []string{"web"}}, Context{Org: "acme", Roles: []string{"beta"}, Platform: "web"}, true},
		{"one condition fails", Rule{Orgs: []string{"acme"}, Roles: []string{"beta"}}, Context{Org: "acme"}, false},
		{"many subjects", Rule{Subjects: manyIDs(100)}, Context{Subject: "id-57"}, true},
		{"many subjects, absent", Rule{Subjects: manyIDs(100)}, Context{Subject: "id-570"}, false},
		{"0 percent", Rule{Percent: new(0.0)}, Context{Subject: "u1"}, false},
		{"100 percent", Rule{Percent: new(100.0)}, Context{Subject: "u1"}, true},
		{"percent without subject", Rule{Percent: new(100.0)}, Context{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.rule.ID = "r"
			if tt.rule.Split == nil {
				tt.rule.Serve = "on"
			}
			f := mustNew(t, onFor(tt.rule), Options{})
			if got := f.Bool(with(tt.ctx), "f", false); got != tt.want {
				t.Errorf("Bool = %v, want %v", got, tt.want)
			}
			e := f.Evaluate(with(tt.ctx), "f")
			if want := map[bool]Reason{true: ReasonRule, false: ReasonFallthrough}[tt.want]; e.Reason != want {
				t.Errorf("reason %v, want %v", e.Reason, want)
			}
		})
	}
}

func manyIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("id-%d", i)
	}
	return ids
}

func TestFirstMatchWins(t *testing.T) {
	f := mustNew(t, onFor(
		Rule{ID: "deny", Orgs: []string{"blocked"}, Serve: "off"},
		Rule{ID: "beta", Roles: []string{"beta"}, Serve: "on"},
	), Options{})
	tests := []struct {
		ctx  Context
		want Evaluation
	}{
		{Context{Org: "blocked", Roles: []string{"beta"}}, Evaluation{Key: "f", Value: false, Variant: "off", Reason: ReasonRule, Rule: "deny", Bucket: -1}},
		{Context{Org: "acme", Roles: []string{"beta"}}, Evaluation{Key: "f", Value: true, Variant: "on", Reason: ReasonRule, Rule: "beta", Bucket: -1}},
		{Context{Org: "acme"}, Evaluation{Key: "f", Value: false, Variant: "off", Reason: ReasonFallthrough, Bucket: -1}},
	}
	for _, tt := range tests {
		if got := f.Evaluate(with(tt.ctx), "f"); got != tt.want {
			t.Errorf("%+v: got %+v, want %+v", tt.ctx, got, tt.want)
		}
	}
}

func TestTypes(t *testing.T) {
	doc := Document{Flags: map[string]Flag{
		"b": {Default: "on"},
		"s": {Type: String, Variants: map[string]any{"stable": "1.4.2", "canary": "1.5.0-rc.1"}, Default: "stable"},
		"i": {Type: Int, Variants: map[string]any{"small": 10, "big": int64(100), "f": 3.0, "n": json.Number("7")}, Default: "big"},
		"x": {Type: Float, Variants: map[string]any{"a": 0.25, "b": 2, "n": json.Number("1.5")}, Default: "a"},
		"j": {Type: JSON, Variants: map[string]any{"v": map[string]any{"limit": 5, "tags": []any{"a"}}}, Default: "v"},
	}}
	f := mustNew(t, doc, Options{})
	ctx := context.Background()
	if !f.Bool(ctx, "b", false) {
		t.Error("Bool")
	}
	if got := f.String(ctx, "s", ""); got != "1.4.2" {
		t.Errorf("String = %q", got)
	}
	if got := f.Int(ctx, "i", 0); got != 100 {
		t.Errorf("Int = %d", got)
	}
	if got := f.Float(ctx, "x", 0); got != 0.25 {
		t.Errorf("Float = %v", got)
	}
	type limits struct {
		Limit int      `json:"limit"`
		Tags  []string `json:"tags"`
	}
	if got := Value(f, ctx, "j", limits{}); got.Limit != 5 || len(got.Tags) != 1 {
		t.Errorf("Value = %+v", got)
	}
	if got := Value(f, ctx, "s", "x"); got != "1.4.2" {
		t.Errorf("Value[string] = %q", got)
	}
	if got := Value(f, ctx, "i", 0); got != 100 {
		t.Errorf("Value[int] = %d", got)
	}
	if got := string(Value[json.RawMessage](f, ctx, "j", nil)); got != `{"limit":5,"tags":["a"]}` {
		t.Errorf("Value[RawMessage] = %s", got)
	}
}

func TestCodeDefault(t *testing.T) {
	var reported []error
	doc := Document{Flags: map[string]Flag{
		"b":      {Default: "on"},
		"s":      {Type: String, Variants: map[string]any{"a": "x"}, Default: "a"},
		"j":      {Type: JSON, Variants: map[string]any{"v": []any{1}}, Default: "v"},
		"killed": {Default: "on", Killed: true},
	}}
	f := mustNew(t, doc, Options{OnError: func(err error) { reported = append(reported, err) }})
	ctx := context.Background()
	if got := f.String(ctx, "b", "def"); got != "def" {
		t.Errorf("mismatch: %q", got)
	}
	if got := f.Bool(ctx, "missing", true); !got {
		t.Error("unknown flag must serve the code default")
	}
	if got := f.Bool(ctx, "missing", true); !got {
		t.Error("unknown flag must serve the code default")
	}
	if got := f.Bool(ctx, "killed", false); got {
		t.Error("killed flag must serve the code default")
	}
	if got := Value(f, ctx, "s", 7); got != 7 {
		t.Errorf("Value of a string flag as int = %d", got)
	}
	if got := Value(f, ctx, "j", "def"); got != "def" {
		t.Errorf("Value of undecodable JSON = %q", got)
	}
	if got := Value(f, ctx, "nope", 1.5); got != 1.5 {
		t.Errorf("Value of unknown = %v", got)
	}
	if len(reported) != 5 {
		t.Fatalf("reported %d errors, want 5 (each once): %v", len(reported), reported)
	}
	if !errors.Is(reported[0], ErrTypeMismatch) || !errors.Is(reported[1], ErrUnknownFlag) {
		t.Errorf("reported %v", reported)
	}
	if got := reported[0].Error(); got != "vane: flag type mismatch b: is bool, not string" {
		t.Errorf("error = %q", got)
	}
	if e := f.Evaluate(ctx, "killed"); e.Reason != ReasonKilled || e.Value != nil || e.Variant != "" || !e.Reason.CodeDefault() {
		t.Errorf("killed: %+v", e)
	}
	if e := f.Evaluate(ctx, "missing"); e.Reason != ReasonUnknown || !errors.Is(e.Err, ErrUnknownFlag) {
		t.Errorf("unknown: %+v", e)
	}
}

func TestReportLimit(t *testing.T) {
	n := 0
	f := mustNew(t, Document{}, Options{OnError: func(error) { n++ }})
	for i := range maxReported + 10 {
		f.Bool(context.Background(), fmt.Sprint("k", i), false)
	}
	if n != maxReported {
		t.Errorf("reported %d", n)
	}
}

func TestDefaultLogger(t *testing.T) {
	f := mustNew(t, Document{}, Options{})
	f.Bool(context.Background(), "missing", false) // logs; must not panic
}

func TestReasonText(t *testing.T) {
	for r, want := range map[Reason]string{ReasonFallthrough: "fallthrough", ReasonRule: "rule", ReasonKilled: "killed",
		ReasonInactive: "inactive", ReasonPrerequisite: "prerequisite", ReasonUnknown: "unknown", ReasonError: "error", 99: "reason(99)"} {
		if r.String() != want {
			t.Errorf("%d: %q", r, r.String())
		}
	}
	data, _ := json.Marshal(Evaluation{Key: "k", Value: true, Variant: "on", Reason: ReasonRule, Rule: "r", Bucket: 42})
	if string(data) != `{"key":"k","value":true,"variant":"on","reason":"rule","rule":"r","bucket":42}` {
		t.Error(string(data))
	}
}

func TestPrerequisites(t *testing.T) {
	doc := Document{Flags: map[string]Flag{
		"base":   {Default: "off", Rules: []Rule{{ID: "beta", Roles: []string{"beta"}, Serve: "on"}}},
		"theme":  {Type: String, Variants: map[string]any{"dark": "dark", "light": "light"}, Default: "light", Rules: []Rule{{ID: "staff", Roles: []string{"staff"}, Serve: "dark"}}},
		"editor": {Default: "off", Requires: []Prerequisite{{Flag: "base"}}, Rules: []Rule{{ID: "all", Serve: "on"}}},
		"dark":   {Default: "off", Requires: []Prerequisite{{Flag: "theme", Variants: []string{"dark"}}}, Rules: []Rule{{ID: "all", Serve: "on"}}},
		"chain":  {Default: "off", Requires: []Prerequisite{{Flag: "editor"}}, Rules: []Rule{{ID: "all", Serve: "on"}}},
		"gone":   {Default: "off", Killed: true},
		"orphan": {Default: "off", Requires: []Prerequisite{{Flag: "gone"}}, Rules: []Rule{{ID: "all", Serve: "on"}}},
	}}
	f := mustNew(t, doc, Options{})
	beta := with(Context{Roles: []string{"beta"}})
	staff := with(Context{Roles: []string{"staff"}})
	if !f.Bool(beta, "editor", false) || !f.Bool(beta, "chain", false) {
		t.Error("prerequisite met")
	}
	if e := f.Evaluate(staff, "editor"); e.Reason != ReasonPrerequisite || e.Value != false {
		t.Errorf("prerequisite unmet: %+v", e)
	}
	if !f.Bool(staff, "dark", false) || f.Bool(beta, "dark", false) {
		t.Error("variant prerequisite")
	}
	if f.Bool(beta, "orphan", true) {
		t.Error("a killed prerequisite is not met")
	}
}

// However flags require each other, an evaluation and a snapshot look at each
// of them a limited number of times.
func TestSharedPrerequisites(t *testing.T) {
	const n = 20
	calls := 0
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	now := func() time.Time { calls++; return start } // once for each flag looked at
	for name, requires := range map[string]func(i int) []int{
		"the one before, twice": func(i int) []int { return []int{i - 1, i - 1} },
		"the two before":        func(i int) []int { return []int{i - 1, max(i-2, 0)} },
		"all before": func(i int) []int {
			all := make([]int, i)
			for j := range all {
				all[j] = i - 1 - j
			}
			return all
		},
	} {
		key := func(i int) string { return fmt.Sprintf("f%02d", i) }
		flags := map[string]Flag{}
		for i := range n {
			f := Flag{Default: "off", After: start, Rules: []Rule{{ID: "beta", Roles: []string{"beta"}, Serve: "on"}}}
			for _, r := range requires(i) {
				if i > 0 {
					f.Requires = append(f.Requires, Prerequisite{Flag: key(r)})
				}
			}
			flags[key(i)] = f
		}
		f := mustNew(t, Document{Flags: flags}, Options{Now: now})
		beta := with(Context{Roles: []string{"beta"}})
		for i := range n {
			calls = 0
			if e := f.Evaluate(beta, key(i)); e.Reason != ReasonRule || e.Value != true {
				t.Errorf("%s: %s = %+v", name, key(i), e)
			}
			if limit := max(i+1, maxSteps); calls > limit {
				t.Errorf("%s: %s looks at %d flags, want %d at most", name, key(i), calls, limit)
			}
		}
		calls = 0
		if s := f.Snapshot(beta); len(s) != n || s[key(n-1)].Value != true {
			t.Errorf("%s: snapshot = %v", name, s)
		}
		if calls > 2*n {
			t.Errorf("%s: a snapshot looks at %d flags, want %d at most", name, calls, 2*n)
		}
		if e := f.Evaluate(with(Context{}), key(n-1)); e.Reason != ReasonPrerequisite || e.Value != false {
			t.Errorf("%s: unmet = %+v", name, e)
		}
	}
}

func TestPrerequisiteAllocations(t *testing.T) {
	f := mustNew(t, Document{Flags: map[string]Flag{
		"plain": {Default: "on"},
		"child": {Default: "on", Requires: []Prerequisite{{Flag: "plain"}}},
	}}, Options{})
	ctx := with(Context{Subject: "u"})
	for _, key := range []string{"plain", "child"} {
		if n := testing.AllocsPerRun(100, func() { f.Bool(ctx, key, false) }); n != 0 {
			t.Errorf("%s: %v allocations", key, n)
		}
	}
}

func TestTimeWindow(t *testing.T) {
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	now := start.Add(-time.Second)
	doc := Document{Flags: map[string]Flag{
		"promo": {Default: "off", After: start, Before: start.Add(24 * time.Hour), Rules: []Rule{{ID: "all", Serve: "on"}}},
		"from":  {Default: "off", After: start, Rules: []Rule{{ID: "all", Serve: "on"}}},
		"until": {Default: "off", Before: start, Rules: []Rule{{ID: "all", Serve: "on"}}},
	}}
	f := mustNew(t, doc, Options{Now: func() time.Time { return now }})
	ctx := context.Background()
	check := func(key string, want bool, reason Reason) {
		t.Helper()
		e := f.Evaluate(ctx, key)
		if e.Value != want || e.Reason != reason {
			t.Errorf("%s at %v: %+v", key, now, e)
		}
	}
	check("promo", false, ReasonInactive)
	check("from", false, ReasonInactive)
	check("until", true, ReasonRule)
	now = start
	check("promo", true, ReasonRule)
	check("from", true, ReasonRule)
	check("until", false, ReasonInactive)
	now = start.Add(24 * time.Hour)
	check("promo", false, ReasonInactive)
}

func TestSplit(t *testing.T) {
	doc := Document{Flags: map[string]Flag{"ab": {
		Type:     String,
		Variants: map[string]any{"control": "a", "treatment": "b", "never": "c"},
		Default:  "control",
		Rules:    []Rule{{ID: "ab", Split: []Weight{{"control", 1}, {"treatment", 3}, {"never", 0}}}},
	}}}
	f := mustNew(t, doc, Options{})
	counts := map[string]int{}
	const n = 20000
	for i := range n {
		e := f.Evaluate(with(Context{Subject: fmt.Sprint("user-", i)}), "ab")
		counts[e.Variant]++
		if e.Bucket < 0 || e.Rule != "ab" {
			t.Fatalf("%+v", e)
		}
		if again := f.Evaluate(with(Context{Subject: fmt.Sprint("user-", i)}), "ab"); again.Variant != e.Variant {
			t.Fatal("split is not stable")
		}
	}
	if counts["never"] != 0 {
		t.Error("zero weight served")
	}
	if share := float64(counts["treatment"]) / n; share < 0.73 || share > 0.77 {
		t.Errorf("treatment share %.3f, want about 0.75", share)
	}
	if e := f.Evaluate(context.Background(), "ab"); e.Reason != ReasonFallthrough {
		t.Errorf("no subject: %+v", e)
	}
}

func TestSplitIndependentOfPercent(t *testing.T) {
	doc := Document{Flags: map[string]Flag{"ab": {
		Variants: map[string]any{"a": true, "b": false},
		Default:  "b",
		Rules:    []Rule{{ID: "ab", Percent: new(10.0), Split: []Weight{{"a", 1}, {"b", 1}}}},
	}}}
	f := mustNew(t, doc, Options{})
	counts := map[string]int{}
	for i := range 20000 {
		e := f.Evaluate(with(Context{Subject: fmt.Sprint(i)}), "ab")
		if e.Reason == ReasonRule {
			counts[e.Variant]++
		}
	}
	total := counts["a"] + counts["b"]
	if total < 1800 || total > 2200 {
		t.Errorf("admitted %d of 20000, want about 2000", total)
	}
	if share := float64(counts["a"]) / float64(total); share < 0.45 || share > 0.55 {
		t.Errorf("split share %.3f within the percentage, want about 0.5", share)
	}
}

func TestBucketBy(t *testing.T) {
	doc := Document{Flags: map[string]Flag{
		"org":    {Default: "off", BucketBy: "org", Rules: []Rule{{ID: "half", Percent: new(50.0), Serve: "on"}}},
		"device": {Default: "off", BucketBy: "device", Salt: "shared", Rules: []Rule{{ID: "half", Percent: new(50.0), Serve: "on"}}},
	}}
	f := mustNew(t, doc, Options{})
	for i := range 200 {
		org := fmt.Sprint("org-", i)
		first := f.Bool(with(Context{Org: org, Subject: "a"}), "org", false)
		if f.Bool(with(Context{Org: org, Subject: "b"}), "org", false) != first {
			t.Fatal("members of one org must agree")
		}
		e := f.Evaluate(with(Context{Attrs: map[string]string{"device": org}}), "device")
		want := Bucket("shared", org)
		if (e.Reason == ReasonRule) != (want < 5000) || (e.Reason == ReasonRule && e.Bucket != want) {
			t.Fatalf("device bucket %+v, want %d", e, want)
		}
	}
}

func TestSnapshot(t *testing.T) {
	doc := Document{Flags: map[string]Flag{
		"editor": {Default: "off", Rules: []Rule{{ID: "beta", Roles: []string{"beta"}, Serve: "on"}}},
		"secret": {Default: "on", ServerOnly: true},
		"killed": {Default: "on", Killed: true},
		"limits": {Type: JSON, Variants: map[string]any{"v": map[string]any{"max": 3}}, Default: "v"},
	}}
	f := mustNew(t, doc, Options{Observe: func(context.Context, Evaluation) { t.Error("snapshot observed") }})
	data, err := json.Marshal(f.Snapshot(with(Context{Roles: []string{"beta"}})))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"editor":{"value":true,"variant":"on"},"limits":{"value":{"max":3},"variant":"v"}}`
	if string(data) != want {
		t.Errorf("got %s\nwant %s", data, want)
	}
}

func TestObserve(t *testing.T) {
	var seen []Evaluation
	f := mustNew(t, Document{Flags: map[string]Flag{
		"b": {Default: "off", Rules: []Rule{{ID: "all", Percent: new(100.0), Serve: "on"}}},
		"j": {Type: JSON, Variants: map[string]any{"v": 1}, Default: "v"},
	}}, Options{Observe: func(_ context.Context, e Evaluation) { seen = append(seen, e) }, OnError: func(error) {}})
	ctx := with(Context{Subject: "u"})
	f.Bool(ctx, "b", false)
	f.String(ctx, "b", "d")
	f.Int(ctx, "missing", 3)
	f.Float(ctx, "missing", 3)
	f.Evaluate(ctx, "b")
	Value(f, ctx, "j", 0)
	if len(seen) != 6 {
		t.Fatalf("%d observations", len(seen))
	}
	if e := seen[0]; e.Value != true || e.Variant != "on" || e.Rule != "all" || e.Bucket != Bucket("b", "u") {
		t.Errorf("Bool: %+v", e)
	}
	if e := seen[1]; e.Value != "d" || e.Reason != ReasonError || e.Variant != "" || e.Err == nil {
		t.Errorf("mismatch: %+v", e)
	}
	if e := seen[2]; e.Value != 3 || e.Reason != ReasonUnknown {
		t.Errorf("unknown: %+v", e)
	}
	if e := seen[5]; e.Value != 1 || e.Variant != "v" {
		t.Errorf("Value: %+v", e)
	}
}

func TestContext(t *testing.T) {
	if _, ok := FromContext(context.Background()); ok {
		t.Error("empty context")
	}
	c := Context{Subject: "u", ClientVersion: "1.2.3"}
	got, ok := FromContext(NewContext(context.Background(), c))
	if !ok || got.Subject != "u" {
		t.Errorf("%+v %v", got, ok)
	}
	id := pass.Identity{Subject: "s", App: "a", Org: "o", Roles: []string{"r"}, OrgRoles: []string{"or"},
		Scopes: []string{"sc"}, AuthMethod: "api_key", Platform: "ios", Device: "d", Session: "x"}
	got, ok = FromContext(pass.WithIdentity(context.Background(), id))
	want := Context{Subject: "s", App: "a", Org: "o", Roles: []string{"r"}, OrgRoles: []string{"or"},
		Scopes: []string{"sc"}, AuthMethod: "api_key", Platform: "ios"}
	if !ok || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("from identity: %+v", got)
	}
	// An explicit context wins over the identity.
	ctx := NewContext(pass.WithIdentity(context.Background(), id), Context{Subject: "explicit"})
	if got, _ := FromContext(ctx); got.Subject != "explicit" {
		t.Errorf("explicit: %+v", got)
	}
	f := mustNew(t, onFor(Rule{ID: "agents", AuthMethods: []string{"api_key"}, Serve: "on"}), Options{})
	if !f.Bool(pass.WithIdentity(context.Background(), id), "f", false) {
		t.Error("evaluation must use the pass identity")
	}
}

func TestValidate(t *testing.T) {
	bad := Document{Flags: map[string]Flag{
		"bad key!": {Default: "off"},
		"t":        {Type: "date", Variants: map[string]any{"a": 1}, Default: "a"},
		"nv":       {Type: String, Default: "x"},
		"vt":       {Type: Int, Variants: map[string]any{"a": 1.5, "b": "2", "": 3, "c": uint64(1 << 63), "d": json.Number("x")}, Default: "zz"},
		"nodef":    {},
		"bb":       {Default: "on", BucketBy: "roles", After: time.Unix(10, 0), Before: time.Unix(5, 0)},
		"r": {Default: "off", Rules: []Rule{
			{},
			{ID: "dup", Serve: "on"},
			{ID: "dup", Serve: "maybe", Orgs: []string{}, Attributes: map[string][]string{"": {"x"}, "plan": nil}},
			{ID: "v", Serve: "on", Version: ">=x"},
			{ID: "p", Serve: "on", Percent: new(101.0)},
			{ID: "both", Serve: "on", Split: []Weight{{"on", 1}}},
			{ID: "split", Split: []Weight{{"on", 0}, {"nope", -1}, {"", 1_000_001}}},
		}},
		"req": {Default: "off", Requires: []Prerequisite{{}, {Flag: "missing"}, {Flag: "nv"}, {Flag: "r", Variants: []string{"on", "x"}}}},
		"a":   {Default: "off", Requires: []Prerequisite{{Flag: "b"}}},
		"b":   {Default: "off", Requires: []Prerequisite{{Flag: "c"}}},
		"c":   {Default: "off", Requires: []Prerequisite{{Flag: "a"}}},
		"f":   {Type: Float, Variants: map[string]any{"nan": "x", "inf": float32(1)}, Default: "inf"},
		"js":  {Type: JSON, Variants: map[string]any{"ch": make(chan int)}, Default: "ch"},
	}}
	err := bad.Validate()
	var ve *veto.Error
	if !errors.As(err, &ve) {
		t.Fatalf("got %v", err)
	}
	got := map[string]string{}
	for _, v := range ve.Violations {
		got[v.Field] = v.Reason
	}
	want := map[string]string{
		"flags.bad key!":                    "INVALID_FORMAT",
		"flags.t.type":                      "ONE_OF",
		"flags.t.variants.a":                "INVALID_TYPE",
		"flags.nv.variants":                 "REQUIRED",
		"flags.vt.variants.a":               "INVALID_TYPE",
		"flags.vt.variants.b":               "INVALID_TYPE",
		"flags.vt.variants.":                "REQUIRED",
		"flags.vt.variants.c":               "INVALID_TYPE",
		"flags.vt.variants.d":               "INVALID_TYPE",
		"flags.vt.default":                  "NOT_FOUND",
		"flags.nodef.default":               "REQUIRED",
		"flags.bb.bucket_by":                "INVALID_FORMAT",
		"flags.bb.before":                   "TOO_SMALL",
		"flags.r.rules[0].id":               "REQUIRED",
		"flags.r.rules[0].serve":            "REQUIRED",
		"flags.r.rules[2].id":               "DUPLICATE",
		"flags.r.rules[2].serve":            "NOT_FOUND",
		"flags.r.rules[2].orgs":             "REQUIRED",
		"flags.r.rules[2].attributes":       "REQUIRED",
		"flags.r.rules[2].attributes.plan":  "REQUIRED",
		"flags.r.rules[3].version":          "INVALID_FORMAT",
		"flags.r.rules[4].percent":          "BETWEEN",
		"flags.r.rules[5].split":            "CONFLICT",
		"flags.r.rules[6].split[1].variant": "NOT_FOUND",
		"flags.r.rules[6].split[1].weight":  "BETWEEN",
		"flags.r.rules[6].split[2].variant": "REQUIRED",
		"flags.r.rules[6].split[2].weight":  "BETWEEN",
		"flags.r.rules[6].split":            "TOO_SMALL",
		"flags.req.requires[0].flag":        "REQUIRED",
		"flags.req.requires[1].flag":        "NOT_FOUND",
		"flags.req.requires[2].variants":    "REQUIRED",
		"flags.req.requires[3].variants[1]": "NOT_FOUND",
		"flags.a.requires":                  "CYCLE",
		"flags.f.variants.nan":              "INVALID_TYPE",
		"flags.js.variants.ch":              "INVALID_TYPE",
	}
	for field, reason := range want {
		if got[field] != reason {
			t.Errorf("%s: got %q, want %q", field, got[field], reason)
		}
	}
	for field := range got {
		if _, ok := want[field]; !ok {
			t.Errorf("unexpected violation %s %s", field, got[field])
		}
	}
	if !strings.Contains(err.Error(), "a -> b -> c -> a") {
		t.Errorf("cycle message: %v", err)
	}
	if _, err := New(bad, Options{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("New: %v", err)
	}
}

func TestSelfCycle(t *testing.T) {
	err := Document{Flags: map[string]Flag{"a": {Default: "off", Requires: []Prerequisite{{Flag: "a"}}}}}.Validate()
	if err == nil || !strings.Contains(err.Error(), "a -> a") {
		t.Errorf("got %v", err)
	}
}

func TestViolationLimit(t *testing.T) {
	doc := Document{Flags: map[string]Flag{}}
	for i := range 120 {
		doc.Flags[fmt.Sprint("f", i)] = Flag{}
	}
	var ve *veto.Error
	if !errors.As(doc.Validate(), &ve) || len(ve.Violations) != maxViolations || ve.Omitted != 20 {
		t.Errorf("got %d violations, %d omitted", len(ve.Violations), ve.Omitted)
	}
}

func TestConvertNumbers(t *testing.T) {
	ints := []any{int8(1), int16(1), int32(1), int64(1), uint8(1), uint16(1), uint32(1), uint64(1), uint(1), float32(1), 1.0, json.Number("1")}
	for _, v := range ints {
		if got, ok := convert(Int, v); !ok || got != 1 {
			t.Errorf("Int %T: %v %v", v, got, ok)
		}
		if got, ok := convert(Float, v); !ok || got != 1.0 {
			t.Errorf("Float %T: %v %v", v, got, ok)
		}
	}
	for _, v := range []any{uint(1 << 63), 1.5, 1e19, "1", true, nil} {
		if _, ok := convert(Int, v); ok {
			t.Errorf("Int %T %v converted", v, v)
		}
	}
	if _, ok := convert(Float, json.Number("x")); ok {
		t.Error("Float of a bad number")
	}
	if _, ok := convert("other", 1); ok {
		t.Error("unknown type")
	}
}
