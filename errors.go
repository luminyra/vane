package vane

import (
	"errors"
	"sync"

	"github.com/luminyra/errs"
)

// The errors of vane. Each carries an errs.Code, such as VANE_INVALID.
var (
	// ErrInvalid is wrapped by the errors of a document that does not
	// decode or validate; the validation error is a *veto.Error.
	ErrInvalid = errs.Sentinel("vane: invalid document", errs.Code.Attr("VANE_INVALID"))
	// ErrUnknownFlag is the kind of an evaluation of a key no flag has.
	ErrUnknownFlag = errs.Sentinel("vane: unknown flag", errs.Code.Attr("VANE_UNKNOWN_FLAG"))
	// ErrTypeMismatch is the kind of an evaluation that asks a flag for a
	// type it does not serve.
	ErrTypeMismatch = errs.Sentinel("vane: flag type mismatch", errs.Code.Attr("VANE_TYPE_MISMATCH"))
)

// EvalError is an evaluation that served the code default because of a
// mistake in the program or the document.
type EvalError struct {
	Key    string
	Kind   error // ErrUnknownFlag or ErrTypeMismatch
	Detail string
}

func (e *EvalError) Error() string {
	s := e.Kind.Error() + " " + e.Key
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

// Unwrap returns the kind.
func (e *EvalError) Unwrap() error { return e.Kind }

const maxReported = 256

// reporter reports each evaluation error once per kind and key, for at most
// maxReported of them, so that a hot path cannot flood the log.
type reporter struct {
	report func(error)
	mu     sync.Mutex
	seen   map[reportKey]struct{}
}

type reportKey struct {
	kind error
	key  string
}

func (r *reporter) once(e *EvalError) {
	k := reportKey{e.Kind, e.Key}
	r.mu.Lock()
	_, seen := r.seen[k]
	full := len(r.seen) >= maxReported
	if !seen && !full {
		if r.seen == nil {
			r.seen = make(map[reportKey]struct{})
		}
		r.seen[k] = struct{}{}
	}
	r.mu.Unlock()
	if !seen && !full {
		r.report(e)
	}
}

var errRunning = errors.New("vane: Watch is already running")
