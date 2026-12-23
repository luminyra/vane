package vane

import (
	"context"
	"testing"

	"github.com/luminyra/seal/pass"
)

func benchFlags(b *testing.B) (*Flags, context.Context) {
	b.Helper()
	f := mustNew(b, Document{Flags: map[string]Flag{
		"new-editor": {Default: "off", Rules: []Rule{
			{ID: "blocked", Orgs: []string{"globex", "initech"}, Serve: "off"},
			{ID: "beta", Roles: []string{"beta"}, Serve: "on"},
			{ID: "mobile", Platforms: []string{"ios", "android"}, Version: ">=2.3.0 <3", Serve: "on"},
			{ID: "ramp", Percent: new(25.0), Serve: "on"},
		}},
		"variant": {Type: String, Variants: map[string]any{"a": "a", "b": "b"}, Default: "a",
			Rules: []Rule{{ID: "ab", Split: []Weight{{"a", 1}, {"b", 1}}}}},
	}}, Options{})
	ctx := NewContext(context.Background(), Context{Subject: "6f1c9a2e-4b7d-4c1a-9e3f-2a5b8c7d0e1f", Org: "acme",
		Roles: []string{"member"}, Platform: "web", ClientVersion: "2.4.1"})
	return f, ctx
}

// BenchmarkBool evaluates a flag with four rules, the last a percentage.
func BenchmarkBool(b *testing.B) {
	f, ctx := benchFlags(b)
	b.ReportAllocs()
	for b.Loop() {
		f.Bool(ctx, "new-editor", false)
	}
}

func BenchmarkString(b *testing.B) {
	f, ctx := benchFlags(b)
	b.ReportAllocs()
	for b.Loop() {
		f.String(ctx, "variant", "")
	}
}

func BenchmarkBoolObserved(b *testing.B) {
	f, ctx := benchFlags(b)
	f.opts.Observe = func(context.Context, Evaluation) {}
	b.ReportAllocs()
	for b.Loop() {
		f.Bool(ctx, "new-editor", false)
	}
}

func BenchmarkEvaluate(b *testing.B) {
	f, ctx := benchFlags(b)
	b.ReportAllocs()
	for b.Loop() {
		f.Evaluate(ctx, "new-editor")
	}
}

func BenchmarkSnapshot(b *testing.B) {
	f, ctx := benchFlags(b)
	b.ReportAllocs()
	for b.Loop() {
		f.Snapshot(ctx)
	}
}

func BenchmarkNewContext(b *testing.B) {
	c := Context{Subject: "u", ClientVersion: "2.4.1"}
	b.ReportAllocs()
	for b.Loop() {
		NewContext(context.Background(), c)
	}
}

func BenchmarkParse(b *testing.B) {
	data := []byte(`{"flags":{"f":{"default":"off","rules":[{"id":"r","orgs":["a","b"],"version":">=1.2 <2","percent":5,"serve":"on"}]}}}`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(data, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkBoolIdentity reads the caller from a pass identity.
func BenchmarkBoolIdentity(b *testing.B) {
	f, _ := benchFlags(b)
	ctx := pass.WithIdentity(context.Background(), pass.Identity{Subject: "u", Org: "acme", Roles: []string{"member"}})
	b.ReportAllocs()
	for b.Loop() {
		f.Bool(ctx, "new-editor", false)
	}
}

// BenchmarkWatch measures one notification through Flags.Watch to the end of
// the load it causes, with a debounce too short to matter.
func BenchmarkWatch(b *testing.B) {
	old := debounce
	debounce = 1
	defer func() { debounce = old }()
	doc := Document{Flags: map[string]Flag{"f": {Default: "on"}}}
	f := mustNew(b, doc, Options{})
	ready, loaded := make(chan func(), 1), make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(b.Context())
	done := make(chan error)
	go func() {
		done <- f.Watch(ctx, func() (Document, error) { loaded <- struct{}{}; return doc, nil },
			func(ctx context.Context, notify func()) error { ready <- notify; <-ctx.Done(); return nil })
	}()
	notify := <-ready
	b.ReportAllocs()
	for b.Loop() {
		notify()
		<-loaded
	}
	cancel()
	if err := <-done; err != nil {
		b.Fatal(err)
	}
}
