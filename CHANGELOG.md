# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.4] - 2026-12-31

Released as `v0.2.4`.

### Fixed

- Flags that share prerequisites are evaluated once for each evaluation or snapshot, not once for each way through the chain. Before, a short document with flags that require each other in several ways could keep an evaluation busy without end. Flags without prerequisites, or with few, allocate nothing as before.
- Compiling a document takes no more memory when many flags require one bool flag with many variants.

## [0.2.3] - 2026-12-29

Released as `v0.2.3`.

### Dependencies

- [`vane`](https://github.com/luminyra/vane/compare/v0.2.2...v0.2.3) updates its Go module dependencies, including `codec v0.7.1`, `conf v0.7.0`, `seal v0.11.0`, `veto v0.4.1`.

## [0.2.2] - 2026-12-23

Released as `v0.2.2`.

### Changed

- `Flags.Watch` runs on `conc.Coalesce`. The behavior is the same. Requires conc v0.6.0.

## [0.2.1] - 2026-12-18

Released as `v0.2.1`.

### Fixed

- `Parse` rejects JSON with trailing data, such as a closing `}` or `]` after the document, which it accepted before.
- `Options.OnChange` runs after the update lock is released, so it may call `Update`, `Put` or `Delete` without deadlocking.

## [0.2.0] - 2026-12-16

Released as `v0.2.0`.

### Changed

- `Document` carries `toml` tags instead of `yaml` tags; flag documents are written in TOML (`vane.Parse(data, toml.Unmarshal)`), and the README examples use TOML. Requires conf v0.5.0 and seal v0.7.0.

## [0.1.0] - 2026-12-15

Released as `v0.1.0`.

### Added

- `Document`, `Flag`, `Rule`, `Weight` and `Prerequisite` declare flags of type bool, string, int, float or JSON, with named variants and a default variant, in JSON, YAML or Go.
- Rules tried in order, first match wins: subjects, orgs, apps, roles, org roles, platforms, auth methods, free and built-in attributes, semantic-version constraints on the client version, percentages and weighted splits.
- Stable bucketing with a documented, pinned algorithm (`Bucket`): raising a percentage keeps everyone admitted; splits use their own bucket.
- Prerequisites with cycle detection, a kill switch and a time window per flag.
- `Parse`, `New` and `Document.Validate` report every problem at once as a `*veto.Error` with document paths.
- `Flags.Bool`, `String`, `Int`, `Float` and `Value[T]` serve the caller's code default on any mistake; `Flags.Evaluate` explains the value with a reason, rule and bucket.
- `Context`, `NewContext`, `FromContext` and `FromIdentity`; a `seal/pass` identity in the context is used when no `Context` is set.
- `Flags.Snapshot` for clients, leaving out server-only and killed flags.
- `Flags.Update`, `Put`, `Delete` and `Watch` with `File` and `Every` swap documents atomically and keep the last good one; `Diff` and `Change`.
- `Options.Observe`, `OnChange` and `OnError` hooks.
