package vane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/veto"
)

func percentDoc(p float64) Document {
	return Document{Flags: map[string]Flag{"f": {Default: "off", Rules: []Rule{{ID: "ramp", Percent: new(p), Serve: "on"}}}}}
}

func TestUpdate(t *testing.T) {
	var changes [][]Change
	f := mustNew(t, percentDoc(0), Options{OnChange: func(c []Change) { changes = append(changes, c) }})
	ctx := with(Context{Subject: "u"})
	if f.Bool(ctx, "f", false) {
		t.Fatal("0%")
	}
	if err := f.Update(percentDoc(100)); err != nil {
		t.Fatal(err)
	}
	if !f.Bool(ctx, "f", false) {
		t.Fatal("100%")
	}
	// An invalid document keeps the last good one.
	err := f.Update(Document{Flags: map[string]Flag{"f": {}}})
	var ve *veto.Error
	if !errors.Is(err, ErrInvalid) || !errors.As(err, &ve) {
		t.Fatalf("got %v", err)
	}
	if !f.Bool(ctx, "f", false) {
		t.Fatal("last good document lost")
	}
	// The same document again changes nothing.
	if err := f.Update(percentDoc(100)); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || len(changes[0]) != 1 || changes[0][0].Key != "f" ||
		*changes[0][0].Old.Rules[0].Percent != 0 || *changes[0][0].New.Rules[0].Percent != 100 {
		t.Errorf("changes %+v", changes)
	}
}

func TestDocumentIsCopied(t *testing.T) {
	doc := Document{Flags: map[string]Flag{"f": {
		Variants: map[string]any{"on": true, "off": false, "x": map[string]any{"a": []any{1}}},
		Default:  "off",
		Requires: []Prerequisite{{Flag: "g", Variants: []string{"on"}}},
		Rules:    []Rule{{ID: "r", Orgs: []string{"acme"}, Attributes: map[string][]string{"plan": {"pro"}}, Percent: new(50.0), Serve: "on"}},
	}, "g": {Default: "on"}}}
	doc.Flags["f"] = func() Flag { fl := doc.Flags["f"]; fl.Type = JSON; return fl }()
	f := mustNew(t, doc, Options{})
	doc.Flags["f"].Rules[0].Orgs[0] = "changed"
	*doc.Flags["f"].Rules[0].Percent = 1
	doc.Flags["f"].Variants["x"].(map[string]any)["a"].([]any)[0] = 2
	doc.Flags["f"].Rules[0].Attributes["plan"][0] = "free"
	doc.Flags["f"].Requires[0].Variants[0] = "off"
	got := f.Document()
	r := got.Flags["f"].Rules[0]
	if r.Orgs[0] != "acme" || *r.Percent != 50 || r.Attributes["plan"][0] != "pro" ||
		got.Flags["f"].Requires[0].Variants[0] != "on" || got.Flags["f"].Variants["x"].(map[string]any)["a"].([]any)[0] != 1 {
		t.Errorf("document changed through the caller's copy: %+v", got)
	}
	if keys := f.Keys(); fmt.Sprint(keys) != "[f g]" {
		t.Errorf("keys %v", keys)
	}
	if empty := mustNew(t, Document{}, Options{}).Document(); empty.Flags != nil {
		t.Errorf("empty document %+v", empty)
	}
}

func TestPutDelete(t *testing.T) {
	var changes []Change
	f := mustNew(t, Document{}, Options{OnChange: func(c []Change) { changes = append(changes, c...) }})
	ctx := context.Background()
	if err := f.Put("base", Flag{Default: "on"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Put("child", Flag{Default: "off", Requires: []Prerequisite{{Flag: "base"}}, Rules: []Rule{{ID: "all", Serve: "on"}}}); err != nil {
		t.Fatal(err)
	}
	if !f.Bool(ctx, "child", false) {
		t.Error("child")
	}
	if err := f.Put("bad", Flag{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("Put invalid: %v", err)
	}
	if err := f.Delete("base"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Delete of a prerequisite: %v", err)
	}
	if err := f.Delete("nope"); err != nil {
		t.Error(err)
	}
	if err := f.Delete("child"); err != nil {
		t.Error(err)
	}
	if e := f.Evaluate(ctx, "child"); e.Reason != ReasonUnknown {
		t.Errorf("deleted flag: %+v", e)
	}
	want := "[base+ child+ child-]"
	var got []string
	for _, c := range changes {
		switch {
		case c.Old == nil:
			got = append(got, c.Key+"+")
		case c.New == nil:
			got = append(got, c.Key+"-")
		default:
			got = append(got, c.Key+"~")
		}
	}
	if fmt.Sprint(got) != want {
		t.Errorf("changes %v, want %s", got, want)
	}
}

func TestDiff(t *testing.T) {
	old := Document{Flags: map[string]Flag{"a": {Default: "on"}, "b": {Default: "on"}, "c": {Default: "on"}}}
	new := Document{Flags: map[string]Flag{"a": {Default: "on"}, "b": {Default: "off"}, "d": {Default: "on"}, "0": {Default: "on"}}}
	var got []string
	for _, c := range Diff(old, new) {
		got = append(got, fmt.Sprintf("%s:%v:%v", c.Key, c.Old != nil, c.New != nil))
	}
	if fmt.Sprint(got) != "[0:false:true b:true:true c:true:false d:false:true]" {
		t.Errorf("Diff = %v", got)
	}
}

// TestReloadAtomic checks that evaluations racing with updates always see
// one whole document: the two flags of each version agree.
func TestReloadAtomic(t *testing.T) {
	doc := func(v string) Document {
		variants := map[string]any{"v": v}
		return Document{Flags: map[string]Flag{
			"a": {Type: String, Variants: variants, Default: "v"},
			"b": {Type: String, Variants: variants, Default: "v"},
		}}
	}
	f := mustNew(t, doc("0"), Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	var evaluations atomic.Int64
	for range 4 {
		wg.Go(func() {
			for ctx.Err() == nil {
				snap := f.Snapshot(context.Background())
				if snap["a"].Value != snap["b"].Value {
					t.Errorf("torn snapshot %v", snap)
					return
				}
				f.String(context.Background(), "a", "")
				evaluations.Add(1)
			}
		})
	}
	for i := 0; ctx.Err() == nil; i++ {
		if err := f.Update(doc(fmt.Sprint(i))); err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 {
			_ = f.Update(Document{Flags: map[string]Flag{"a": {}}}) // rejected
		}
	}
	wg.Wait()
	if evaluations.Load() == 0 {
		t.Error("no evaluations")
	}
}

func TestWatch(t *testing.T) {
	debounce = time.Millisecond
	t.Cleanup(func() { debounce = 100 * time.Millisecond })
	dir := t.TempDir()
	path := filepath.Join(dir, "flags.json")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"flags":{"f":{"default":"off"}}}`)
	load := File(path, nil)
	doc, err := load()
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 10)
	f := mustNew(t, doc, Options{OnError: func(err error) { errs <- err }})
	ctx, cancel := context.WithCancel(context.Background())
	notify := make(chan func(), 1)
	trigger := func(ctx context.Context, n func()) error {
		notify <- n
		<-ctx.Done()
		return nil
	}
	failing := func(context.Context, func()) error { return errors.New("trigger broke") }
	done := make(chan error, 1)
	go func() { done <- f.Watch(ctx, load, trigger, failing) }()
	n := <-notify
	if err := <-errs; err.Error() != "trigger broke" {
		t.Errorf("trigger error: %v", err)
	}
	if err := f.Watch(ctx, load); err == nil {
		t.Error("a second Watch must fail")
	}

	write(`{"flags":{"f":{"default":"on"}}}`)
	n()
	waitFor(t, func() bool { return f.Bool(context.Background(), "f", false) })

	write(`{"flags":{"f":{"default":"maybe"}}}`)
	n()
	if err := <-errs; !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid update: %v", err)
	}
	write(`not json`)
	n()
	if err := <-errs; !errors.Is(err, ErrInvalid) {
		t.Errorf("undecodable update: %v", err)
	}
	os.Remove(path)
	n()
	if err := <-errs; !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if !f.Bool(context.Background(), "f", false) {
		t.Error("last good document lost")
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestWatchCanceledDuringDebounce(t *testing.T) {
	f := mustNew(t, Document{}, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	loaded := false
	trigger := func(ctx context.Context, n func()) error {
		n()
		cancel()
		return nil
	}
	if err := f.Watch(ctx, func() (Document, error) { loaded = true; return Document{}, nil }, trigger); err != nil {
		t.Fatal(err)
	}
	if loaded {
		t.Error("loaded after cancel")
	}
}

func TestEvery(t *testing.T) {
	debounce = time.Millisecond
	t.Cleanup(func() { debounce = 100 * time.Millisecond })
	f := mustNew(t, Document{}, Options{})
	var loads atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		done <- f.Watch(ctx, func() (Document, error) {
			loads.Add(1)
			return percentDoc(float64(loads.Load())), nil
		}, Every(5*time.Millisecond))
	}()
	waitFor(t, func() bool { return loads.Load() >= 3 })
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestOnChangeMayUpdate(t *testing.T) {
	var f *Flags
	f = mustNew(t, Document{}, Options{OnChange: func(c []Change) {
		if c[0].Key == "a" {
			if err := f.Put("b", Flag{Default: "on"}); err != nil {
				t.Error(err)
			}
		}
	}})
	done := make(chan error, 1)
	go func() { done <- f.Put("a", Flag{Default: "on"}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock: OnChange ran under the update lock")
	}
	if keys := f.Keys(); fmt.Sprint(keys) != "[a b]" {
		t.Errorf("keys %v", keys)
	}
}
