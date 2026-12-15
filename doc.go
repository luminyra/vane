// Package vane evaluates feature flags and gradual rollouts in memory: per
// caller, whether a feature is on, which variant of an experiment applies,
// or which version of a component to run.
//
// A [Document] declares the flags, usually in a JSON or YAML file. Each
// [Flag] has named variants, a default variant and rules tried in order:
// lists of subjects, organizations, applications, roles and platforms,
// attribute values, client-version constraints, percentages with stable
// bucketing ([Bucket]) and weighted splits. Prerequisites chain flags, a
// kill switch turns one off for everyone, and a time window limits when its
// rules apply.
//
// [New] validates a document, reporting every problem at once with
// github.com/luminyra/veto, and returns [Flags]. Evaluation never fails:
// [Flags.Bool], [Flags.String], [Flags.Int], [Flags.Float] and [Value] take
// the value the code uses when the flag cannot answer, and
// [Flags.Evaluate] explains why a value was served. The caller is described
// by a [Context] put in a context.Context with [NewContext], or derived
// from the identity that github.com/luminyra/seal/pass verified.
//
// [Flags.Update], [Flags.Put] and [Flags.Watch] replace the document while
// the program runs; an invalid one keeps the last good document.
// [Flags.Snapshot] evaluates the client-visible flags for web and mobile
// clients. Options.Observe and Options.OnChange report evaluations and
// changes, for metrics and audit logs.
package vane
