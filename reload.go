package vane

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// Update validates doc and makes it the document evaluations use, at once
// for every caller. An invalid document changes nothing and returns an
// error that wraps [ErrInvalid] and a *veto.Error. When flags changed, the
// OnChange function receives them.
func (f *Flags) Update(doc Document) error {
	return f.change(func(Document) (Document, bool) { return doc, true })
}

// change replaces the document with next's result while holding f.mu, and
// then, without it, passes the changes to OnChange, so that OnChange may
// update the flags itself. next reports false to change nothing.
func (f *Flags) change(next func(Document) (Document, bool)) error {
	f.mu.Lock()
	changes, err := f.update(next)
	f.mu.Unlock()
	if len(changes) > 0 && f.opts.OnChange != nil {
		f.opts.OnChange(changes)
	}
	return err
}

func (f *Flags) update(next func(Document) (Document, bool)) ([]Change, error) {
	old := f.current.Load()
	doc, ok := next(old.doc)
	if !ok {
		return nil, nil
	}
	st, err := compile(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	changes := Diff(old.doc, st.doc)
	if len(changes) > 0 {
		f.current.Store(st)
	}
	return changes, nil
}

// Put adds or replaces one flag, for programs that store flags one by one,
// such as in a database. The resulting document must be valid.
func (f *Flags) Put(key string, flag Flag) error {
	return f.change(func(doc Document) (Document, bool) {
		next := Document{Flags: maps.Clone(doc.Flags)}
		if next.Flags == nil {
			next.Flags = map[string]Flag{}
		}
		next.Flags[key] = flag
		return next, true
	})
}

// Delete removes a flag. Deleting a flag that another requires fails, and
// deleting one that does not exist does nothing.
func (f *Flags) Delete(key string) error {
	return f.change(func(doc Document) (Document, bool) {
		if _, ok := doc.Flags[key]; !ok {
			return Document{}, false
		}
		next := Document{Flags: maps.Clone(doc.Flags)}
		delete(next.Flags, key)
		return next, true
	})
}

// Document returns a copy of the document in use.
func (f *Flags) Document() Document {
	return cloneDocument(f.current.Load().doc)
}

// Keys returns the keys of the flags in use, sorted.
func (f *Flags) Keys() []string {
	return slices.Clone(f.current.Load().keys)
}

// Change is one flag that an update added (Old is nil), removed (New is
// nil) or changed.
type Change struct {
	Key string
	Old *Flag
	New *Flag
}

// Diff returns the flags that differ between two documents, by key.
func Diff(old, new Document) []Change {
	var changes []Change
	for _, key := range sortedKeys(old.Flags) {
		o := old.Flags[key]
		n, ok := new.Flags[key]
		switch {
		case !ok:
			changes = append(changes, Change{Key: key, Old: &o})
		case !reflect.DeepEqual(o, n):
			changes = append(changes, Change{Key: key, Old: &o, New: &n})
		}
	}
	for _, key := range sortedKeys(new.Flags) {
		if _, ok := old.Flags[key]; !ok {
			n := new.Flags[key]
			changes = append(changes, Change{Key: key, New: &n})
		}
	}
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Key, b.Key) })
	return changes
}

// Watch runs the triggers and, each time one calls notify, loads a document
// and updates the flags with it, until ctx is done; then it waits for the
// triggers and returns nil. Notifications within 100ms of each other cause
// one load. A load or update that fails keeps the current document and is
// reported to OnError, as is a trigger that returns an error. load may be
// [File] or read a database; the triggers of github.com/luminyra/conf, such
// as conf.Poll and conf.Signal, fit as they are, and [Every] polls. Watch
// returns an error at once if another Watch is running.
func (f *Flags) Watch(ctx context.Context, load func() (Document, error), triggers ...func(context.Context, func()) error) error {
	if !f.running.CompareAndSwap(false, true) {
		return errRunning
	}
	defer f.running.Store(false)
	kick := make(chan struct{}, 1)
	notify := func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	for _, trigger := range triggers {
		wg.Go(func() {
			if err := trigger(ctx, notify); err != nil && ctx.Err() == nil {
				f.report(err)
			}
		})
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-kick:
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(debounce):
		}
		select {
		case <-kick:
		default:
		}
		doc, err := load()
		if err == nil {
			err = f.Update(doc)
		}
		if err != nil {
			f.report(err)
		}
	}
}

var debounce = 100 * time.Millisecond

// Every returns a trigger for [Flags.Watch] that fires when it starts and
// then every interval, for a source that cannot announce changes, such as a
// database table.
func Every(interval time.Duration) func(context.Context, func()) error {
	return func(ctx context.Context, notify func()) error {
		notify()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
				notify()
			}
		}
	}
}

// cloneDocument copies the flags deeply, so that a caller's later changes
// cannot reach a document in use.
func cloneDocument(d Document) Document {
	if d.Flags == nil {
		return Document{}
	}
	out := Document{Flags: make(map[string]Flag, len(d.Flags))}
	for k, f := range d.Flags {
		out.Flags[k] = cloneFlag(f)
	}
	return out
}

func cloneFlag(f Flag) Flag {
	if f.Variants != nil {
		vs := make(map[string]any, len(f.Variants))
		for k, v := range f.Variants {
			vs[k] = cloneValue(v)
		}
		f.Variants = vs
	}
	f.Requires = slices.Clone(f.Requires)
	for i := range f.Requires {
		f.Requires[i].Variants = slices.Clone(f.Requires[i].Variants)
	}
	f.Rules = slices.Clone(f.Rules)
	for i := range f.Rules {
		r := &f.Rules[i]
		for _, s := range []*[]string{&r.Subjects, &r.Apps, &r.Orgs, &r.Roles, &r.OrgRoles, &r.Platforms, &r.AuthMethods} {
			*s = slices.Clone(*s)
		}
		if r.Attributes != nil {
			attrs := make(map[string][]string, len(r.Attributes))
			for k, v := range r.Attributes {
				attrs[k] = slices.Clone(v)
			}
			r.Attributes = attrs
		}
		if r.Percent != nil {
			r.Percent = new(*r.Percent)
		}
		r.Split = slices.Clone(r.Split)
	}
	return f
}

// cloneValue copies the maps and slices that decoders produce.
func cloneValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[k] = cloneValue(e)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = cloneValue(e)
		}
		return out
	}
	return v
}
