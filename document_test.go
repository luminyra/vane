package vane

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/codec/toml"
	"github.com/luminyra/veto"
)

const flagsTOML = `
[flags.new-editor]
description = "The rewritten editor."
requires = [{flag = "editor-api"}]
default = "off"

[[flags.new-editor.rules]]
id = "blocked-orgs"
orgs = ["globex"]
serve = "off"

[[flags.new-editor.rules]]
id = "beta"
roles = ["beta"]
serve = "on"

[[flags.new-editor.rules]]
id = "ramp"
percent = 12.5
serve = "on"

[flags.editor-api]
default = "on"

[flags.connector-version]
type = "string"
server_only = true
bucket_by = "device"
variants = {stable = "1.4.2", canary = "1.5.0-rc.1"}
default = "stable"

[[flags.connector-version.rules]]
id = "canary"
attributes = {channel = ["canary"]}
version = ">=2.0.0 <3"
split = [{variant = "canary", weight = 1}, {variant = "stable", weight = 9}]

[flags.limits]
type = "json"
variants.free = {requests = 100, models = ["small"]}
variants.pro = {requests = 10000, models = ["small", "large"]}
default = "free"

[[flags.limits.rules]]
id = "pro"
attributes = {plan = ["pro", "team"]}
serve = "pro"

[flags.launch]
after = 2027-01-01T00:00:00Z
default = "off"
rules = [{id = "everyone", serve = "on"}]

[flags.retries]
type = "int"
variants = {low = 1, high = 5}
default = "low"

[flags.ratio]
type = "float"
variants = {a = 0.5, b = 1}
default = "b"
`

func TestParseTOML(t *testing.T) {
	doc, err := Parse([]byte(flagsTOML), toml.Unmarshal)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Flags["launch"].After; !got.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("after = %v", got)
	}
	f := mustNew(t, doc, Options{Now: func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) }})
	ctx := with(Context{Subject: "u1", Roles: []string{"beta"}, Attrs: map[string]string{"plan": "team"}})
	if !f.Bool(ctx, "new-editor", false) {
		t.Error("beta role")
	}
	if f.Bool(with(Context{Subject: "u1", Org: "globex", Roles: []string{"beta"}}), "new-editor", true) {
		t.Error("blocked org")
	}
	if f.Bool(ctx, "launch", true) {
		t.Error("launch is in the future")
	}
	if got := f.Int(ctx, "retries", 0); got != 1 {
		t.Errorf("retries %d", got)
	}
	if got := f.Float(ctx, "ratio", 0); got != 1 {
		t.Errorf("ratio %v", got)
	}
	type limits struct {
		Requests int      `json:"requests"`
		Models   []string `json:"models"`
	}
	if got := Value(f, ctx, "limits", limits{}); got.Requests != 10000 || len(got.Models) != 2 {
		t.Errorf("limits %+v", got)
	}
	device := func(id, version string) context.Context {
		return with(Context{ClientVersion: version, Attrs: map[string]string{"device": id, "channel": "canary"}})
	}
	canary := 0
	for i := range 1000 {
		id := "dev-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		if f.String(device(id, "2.1.0"), "connector-version", "") == "1.5.0-rc.1" {
			canary++
		}
	}
	if canary < 60 || canary > 140 {
		t.Errorf("%d of 1000 devices on canary, want about 100", canary)
	}
	if got := f.String(device("dev-x", "3.0.0"), "connector-version", ""); got != "1.4.2" {
		t.Errorf("version 3 gets %q", got)
	}
	if _, ok := f.Snapshot(ctx)["connector-version"]; ok {
		t.Error("server-only flag in snapshot")
	}
}

func TestParseJSON(t *testing.T) {
	doc, err := Parse([]byte(`{"flags":{"f":{"type":"int","variants":{"a":1,"b":2},"default":"a",
		"rules":[{"id":"r","percent":50,"serve":"b"}]}}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if *doc.Flags["f"].Rules[0].Percent != 50 {
		t.Error("percent")
	}
	for _, bad := range []string{
		`{"flags":{"f":{"default":"on","unknown":1}}}`,
		`{"flags":{}} {}`,
		`{"flags":{}}}`,
		`{"flags":{}}]`,
		`[`,
	} {
		if _, err := Parse([]byte(bad), nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	_, err = Parse([]byte(`{"flags":{"f":{"default":"maybe"}}}`), json.Unmarshal)
	var ve *veto.Error
	if !errors.As(err, &ve) || ve.Violations[0].Field != "flags.f.default" {
		t.Errorf("got %v", err)
	}
	if !strings.HasPrefix(err.Error(), "vane: invalid document: flags.f.default") {
		t.Errorf("message %q", err)
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	doc, err := Parse([]byte(flagsTOML), toml.Unmarshal)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(data, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	a := mustNew(t, doc, Options{})
	b := mustNew(t, again, Options{})
	ctx := with(Context{Subject: "u7", Attrs: map[string]string{"plan": "pro"}})
	sa, _ := json.Marshal(a.Snapshot(ctx))
	sb, _ := json.Marshal(b.Snapshot(ctx))
	if string(sa) != string(sb) {
		t.Errorf("%s\n%s", sa, sb)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"flags":{"f":{"default":"on","rules":[{"id":"r","percent":5,"serve":"on","version":"^1"}]}}}`))
	f.Add([]byte(`{"flags":{"a":{"default":"on","requires":[{"flag":"b"}]},"b":{"default":"on","requires":[{"flag":"a"}]}}}`))
	f.Add([]byte(`{"flags":{"s":{"type":"string","variants":{"x":"1"},"default":"x","rules":[{"id":"s","split":[{"variant":"x","weight":1}]}]}}}`))
	f.Add([]byte(flagsTOML))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, decode := range []Decoder{nil, toml.Unmarshal} {
			doc, err := Parse(data, decode)
			if err != nil {
				continue
			}
			flags, err := New(doc, Options{OnError: func(error) {}})
			if err != nil {
				t.Fatalf("a parsed document must be valid: %v", err)
			}
			ctx := with(Context{Subject: "s", Org: "o", Roles: []string{"r"}, ClientVersion: "1.2.3"})
			for _, key := range flags.Keys() {
				flags.Evaluate(ctx, key)
			}
			flags.Snapshot(ctx)
		}
	})
}
