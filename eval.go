package vane

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Flags evaluates a document's flags. It is safe for concurrent use;
// [Flags.Update] replaces the document atomically.
type Flags struct {
	opts    Options
	current atomic.Pointer[state]
	mu      sync.Mutex // serializes updates
	running atomic.Bool
	errors  reporter
}

// Options configures [New]. Every field is optional.
type Options struct {
	// Observe receives every evaluation made by Bool, String, Int, Float,
	// [Value] and Evaluate, after it is made, for exposure metrics or
	// analytics. It runs on the caller's goroutine, so keep it fast.
	// Prerequisites and snapshots are not observed.
	Observe func(context.Context, Evaluation)
	// OnChange receives the flags that an update added, changed or
	// removed, after the new document is in place, for an audit log. It
	// runs on the updating goroutine and may update the flags itself.
	OnChange func([]Change)
	// OnError receives a rejected update from Watch, a trigger that failed,
	// and evaluation errors: an unknown flag or a type that does not match.
	// Each evaluation error is reported once per flag and kind, for at most
	// 256 of them. The default logs a warning with log/slog.
	OnError func(error)
	// Now returns the current time, for time windows; the default is
	// time.Now.
	Now func() time.Time
}

// New returns flags evaluating doc, or the validation error of doc.
func New(doc Document, opts Options) (*Flags, error) {
	st, err := compile(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	f := &Flags{opts: opts}
	f.errors.report = f.report
	f.current.Store(st)
	return f, nil
}

func (f *Flags) report(err error) {
	if f.opts.OnError != nil {
		f.opts.OnError(err)
		return
	}
	slog.Default().Warn("vane", "error", err)
}

// Reason says why an evaluation served its value. Its text is a
// lower-case name such as "rule".
type Reason uint8

// The reasons. With ReasonKilled, ReasonUnknown and ReasonError, the
// caller's code default is served; with the others, a variant of the flag.
const (
	// ReasonFallthrough: no rule matched; the default variant serves.
	ReasonFallthrough Reason = iota
	// ReasonRule: the rule Evaluation.Rule matched.
	ReasonRule
	// ReasonKilled: the flag's kill switch is on.
	ReasonKilled
	// ReasonInactive: the time is outside the flag's window; the default
	// variant serves.
	ReasonInactive
	// ReasonPrerequisite: a prerequisite is not met; the default variant
	// serves.
	ReasonPrerequisite
	// ReasonUnknown: no flag has the key.
	ReasonUnknown
	// ReasonError: the flag cannot serve the type asked for.
	ReasonError
)

var reasonNames = [...]string{"fallthrough", "rule", "killed", "inactive", "prerequisite", "unknown", "error"}

// String returns a lower-case name, such as "rule".
func (r Reason) String() string {
	if int(r) < len(reasonNames) {
		return reasonNames[r]
	}
	return "reason(" + fmt.Sprint(uint8(r)) + ")"
}

// MarshalText returns the name of the reason.
func (r Reason) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// CodeDefault reports whether the caller's code default serves.
func (r Reason) CodeDefault() bool {
	return r == ReasonKilled || r == ReasonUnknown || r == ReasonError
}

// Evaluation explains a flag's value for a caller.
type Evaluation struct {
	// Key is the flag's key.
	Key string `json:"key"`
	// Value is the value served: a bool, string, int, float64 or
	// json.RawMessage. From [Flags.Evaluate] it is nil when the reason is
	// one that serves the code default; from the typed methods it is the
	// code default then. Do not modify a json.RawMessage: it is shared.
	Value any `json:"value"`
	// Variant names the variant served, or is empty for the code default.
	Variant string `json:"variant,omitempty"`
	// Reason says why.
	Reason Reason `json:"reason"`
	// Rule is the ID of the rule that matched, with Reason Matched.
	Rule string `json:"rule,omitempty"`
	// Bucket is the caller's bucket, from 0 to 9999, when the matching rule
	// has a percentage or a split, and -1 otherwise.
	Bucket int `json:"bucket"`
	// Err is the error with ReasonUnknown and ReasonError.
	Err error `json:"-"`
}

// result is an evaluation before it is shown.
type result struct {
	variant int // -1 for the code default
	reason  Reason
	rule    string
	bucket  int
}

// results are those of the prerequisites that an evaluation has looked at. A
// nil map keeps none.
type results map[*flag]result

// eval evaluates the flag for ec. It takes the results of prerequisites from
// seen, and adds those that it is missing.
func (fl *flag) eval(ec *evalContext, now func() time.Time, seen results) result {
	if fl.killed {
		return result{variant: -1, reason: ReasonKilled, bucket: -1}
	}
	if !fl.after.IsZero() || !fl.before.IsZero() {
		t := now()
		if (!fl.after.IsZero() && t.Before(fl.after)) || (!fl.before.IsZero() && !t.Before(fl.before)) {
			return result{variant: fl.def, reason: ReasonInactive, bucket: -1}
		}
	}
	for i := range fl.requires {
		p := &fl.requires[i]
		r, ok := seen[p.flag]
		if !ok {
			r = p.flag.eval(ec, now, seen)
			if seen != nil {
				seen[p.flag] = r
			}
		}
		if _, met := slices.BinarySearch(p.variants, r.variant); !met {
			return result{variant: fl.def, reason: ReasonPrerequisite, bucket: -1}
		}
	}
	for i := range fl.rules {
		r := &fl.rules[i]
		if !r.matches(ec) {
			continue
		}
		b := -1
		if r.percent || r.split != nil {
			key := ec.value(fl.bucketBy)
			if key == "" {
				continue
			}
			b = bucket(fl.salt, "", key)
			if b >= r.threshold {
				continue
			}
			if r.split != nil {
				return result{variant: r.pick(bucket(fl.salt, "/split", key)), reason: ReasonRule, rule: r.id, bucket: b}
			}
		}
		return result{variant: r.serve, reason: ReasonRule, rule: r.id, bucket: b}
	}
	return result{variant: fl.def, reason: ReasonFallthrough, bucket: -1}
}

func (r *rule) matches(ec *evalContext) bool {
	for i := range r.conds {
		c := &r.conds[i]
		switch {
		case c.version != nil:
			if !ec.versionOK || !c.version.matches(ec.version) {
				return false
			}
		case c.attr.list():
			if !c.anyOf(ec.values(c.attr)) {
				return false
			}
		default:
			v := ec.value(c.attr)
			if v == "" || !c.set.has(v) {
				return false
			}
		}
	}
	return true
}

func (c *cond) anyOf(values []string) bool {
	return slices.ContainsFunc(values, c.set.has)
}

// pick returns the variant of the split bucket b.
func (r *rule) pick(b int) int {
	total := r.split[len(r.split)-1].upto
	at := int64(b) * total
	for _, s := range r.split {
		if at < s.upto*Buckets {
			return s.variant
		}
	}
	return r.split[len(r.split)-1].variant // unreachable: b < Buckets
}

// evaluate looks the flag up and evaluates it for the context in ctx. The
// flag is nil when the key is unknown.
func (f *Flags) evaluate(ctx context.Context, key string) (*flag, result) {
	fl := f.current.Load().flags[key]
	if fl == nil {
		return nil, result{variant: -1, reason: ReasonUnknown, bucket: -1}
	}
	var seen results
	if fl.steps > maxSteps {
		seen = results{}
	}
	var local evalContext
	return fl, fl.eval(lookup(ctx, &local), f.opts.Now, seen)
}

// typed evaluates a flag of type t, serving def for the code default.
func typed[T any](f *Flags, ctx context.Context, key string, t Type, def T) T {
	fl, r := f.evaluate(ctx, key)
	var err error
	switch {
	case fl == nil:
		err = f.problem(ErrUnknownFlag, key, "")
	case fl.typ != t:
		r = result{variant: -1, reason: ReasonError, bucket: -1}
		err = f.problem(ErrTypeMismatch, key, "is "+string(fl.typ)+", not "+string(t))
	}
	v := def
	if r.variant >= 0 {
		v = fl.variants[r.variant].value.(T)
	}
	if f.opts.Observe != nil {
		f.observe(ctx, key, fl, r, v, err)
	}
	return v
}

func (f *Flags) observe(ctx context.Context, key string, fl *flag, r result, v any, err error) {
	e := Evaluation{Key: key, Value: v, Reason: r.reason, Rule: r.rule, Bucket: r.bucket, Err: err}
	if r.variant >= 0 {
		e.Variant = fl.variants[r.variant].name
	}
	f.opts.Observe(ctx, e)
}

// problem returns an evaluation error and reports it, once per kind and key.
func (f *Flags) problem(kind error, key, detail string) error {
	err := &EvalError{Key: key, Kind: kind, Detail: detail}
	f.errors.once(err)
	return err
}

// Bool returns the value of a bool flag for the caller in ctx (see
// [NewContext]), or def when the flag is killed, unknown or not a bool.
func (f *Flags) Bool(ctx context.Context, key string, def bool) bool {
	return typed(f, ctx, key, Bool, def)
}

// String returns the value of a string flag, or def.
func (f *Flags) String(ctx context.Context, key string, def string) string {
	return typed(f, ctx, key, String, def)
}

// Int returns the value of an int flag, or def.
func (f *Flags) Int(ctx context.Context, key string, def int) int {
	return typed(f, ctx, key, Int, def)
}

// Float returns the value of a float flag, or def.
func (f *Flags) Float(ctx context.Context, key string, def float64) float64 {
	return typed(f, ctx, key, Float, def)
}

// Value returns the value of a flag as a T, or def. A JSON flag's value is
// decoded into a new T on each call; any other flag's value must be a T,
// such as a string for a string flag.
func Value[T any](f *Flags, ctx context.Context, key string, def T) T {
	fl, r := f.evaluate(ctx, key)
	var err error
	v := def
	switch {
	case fl == nil:
		err = f.problem(ErrUnknownFlag, key, "")
	case r.variant >= 0:
		raw := fl.variants[r.variant].value
		if t, ok := raw.(T); ok {
			v = t
			break
		}
		var t T
		if fl.typ != JSON {
			err = f.problem(ErrTypeMismatch, key, fmt.Sprintf("is %s, not %T", fl.typ, t))
		} else if derr := json.Unmarshal(raw.(json.RawMessage), &t); derr != nil {
			err = f.problem(ErrTypeMismatch, key, derr.Error())
		} else {
			v = t
		}
		if err != nil {
			r = result{variant: -1, reason: ReasonError, bucket: -1}
		}
	}
	if f.opts.Observe != nil {
		f.observe(ctx, key, fl, r, v, err)
	}
	return v
}

// Evaluate returns the value of any flag for the caller in ctx with the
// reason it was chosen, for debugging and admin pages. Value is nil when the
// code default would serve.
func (f *Flags) Evaluate(ctx context.Context, key string) Evaluation {
	fl, r := f.evaluate(ctx, key)
	var err error
	var v any
	if fl == nil {
		err = f.problem(ErrUnknownFlag, key, "")
	} else if r.variant >= 0 {
		v = fl.variants[r.variant].value
	}
	if f.opts.Observe != nil {
		f.observe(ctx, key, fl, r, v, err)
	}
	e := Evaluation{Key: key, Value: v, Reason: r.reason, Rule: r.rule, Bucket: r.bucket, Err: err}
	if r.variant >= 0 {
		e.Variant = fl.variants[r.variant].name
	}
	return e
}

// ClientFlag is a flag's value in a snapshot.
type ClientFlag struct {
	Value   any    `json:"value"`
	Variant string `json:"variant"`
}

// Snapshot evaluates every flag that is not server-only for the caller in
// ctx, for a backend to hand to its web or mobile clients, which then need
// no rules of their own. Killed flags are left out, so that a client serves
// its own code default for them as for flags it does not know. The map
// marshals to JSON such as {"new-editor":{"value":true,"variant":"on"}}.
// Snapshots are not observed: count exposures where the client uses a flag.
func (f *Flags) Snapshot(ctx context.Context) map[string]ClientFlag {
	st := f.current.Load()
	var local evalContext
	ec := lookup(ctx, &local)
	var seen results // of all flags together
	if st.chained {
		seen = results{}
	}
	out := make(map[string]ClientFlag, len(st.flags))
	for _, key := range st.keys {
		fl := st.flags[key]
		if fl.serverOnly {
			continue
		}
		r := fl.eval(ec, f.opts.Now, seen)
		if r.variant < 0 {
			continue
		}
		v := fl.variants[r.variant]
		out[key] = ClientFlag{Value: v.value, Variant: v.name}
	}
	return out
}
