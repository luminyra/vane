<img align="right" src="https://images.luminyra.dev/luminyra/github/vane/logo-v6.webp" alt="A brass weather vane with a red pennant." width="96" height="96">

# vane

[![Go Reference](https://pkg.go.dev/badge/github.com/luminyra/vane.svg)](https://pkg.go.dev/github.com/luminyra/vane)
[![CI](https://github.com/luminyra/vane/actions/workflows/ci.yml/badge.svg)](https://github.com/luminyra/vane/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/luminyra/vane)](https://goreportcard.com/report/github.com/luminyra/vane)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/doc/devel/release)

vane decides, for each caller, whether a feature is on, which variant of an experiment they see, or which version of a component they run. Like a weather vane, it turns to where the wind blows: you change a file, and the next request goes the new way.

- **Typed, and never failing.** `Bool`, `String`, `Int`, `Float` and `Value[T]` take the value your code uses when the flag cannot answer. A missing flag, a killed one or a type mistake serves that default and is reported, never returned as an error.
- **Rules you can read.** Lists of users, organizations, apps, roles and platforms, attribute values, client-version ranges, percentages and weighted A/B splits, tried in order; the first that matches wins.
- **Stable rollouts.** A caller's bucket is a documented hash of the flag and their id, so raising a rollout from 5% to 10% keeps the first 5% in, and a web client can compute the same bucket.
- **Explained.** `Evaluate` says which rule served a value, the caller's bucket, or why the code default served, for debugging and admin pages.
- **Chained and guarded.** Prerequisites (a flag only for callers who have another), checked for cycles; a kill switch per flag; a time window.
- **Checked at load.** A document is validated with [veto](https://github.com/luminyra/veto): every problem at once, each with its path. A bad update keeps the last good document.
- **Reloads.** Swap the whole document atomically from a file, a database or a [conf](https://github.com/luminyra/conf) `Live` configuration, or change one flag at a time.
- **For clients too.** `Snapshot` evaluates every client-visible flag for a caller, for a backend to hand to its web and mobile apps.
- **Fast.** In memory, no I/O on the hot path: about 70 ns and no allocation for a flag with four rules. Standard library and Luminyra libraries only.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/vane/cover-v6.webp" alt="A red pennant streams from a brass weather vane pointing up and to the right." width="640"></p>

## Contents

- [When to use it](#when-to-use-it) · [Install](#install) · [Getting started](#getting-started)
- [Writing flags](#writing-flags) · [Evaluating flags](#evaluating-flags) · [Gradual rollout recipes](#gradual-rollout-recipes)
- [Reloading](#reloading) · [Observing](#observing) · [How it works](#how-it-works) · [Performance](#performance) · [API at a glance](#api-at-a-glance)

## When to use it

Use vane in a Go service that needs to turn features on for some callers before others, run A/B tests, or pick per caller which version of something to use, and that wants its flags in a file or its own database rather than in a hosted service.

| | vane | A hosted service (LaunchDarkly, Unleash, Flagsmith) | OpenFeature SDK |
| --- | --- | --- | --- |
| Where flags live | Your file, your database, or a conf section | The vendor's servers, streamed to an SDK | Whatever provider you plug in |
| Evaluation | In process, in memory | In process, after a sync | Provider-dependent |
| Targeting | Lists, roles, attributes, semver, percentages, splits, prerequisites, time windows | Similar, plus segments and a UI | Provider-dependent |
| Dashboards, approvals, experiment statistics | No: hooks for your own | Yes | No |
| Dependencies | Standard library, Luminyra libraries | Vendor SDK | SDK and provider |

vane does not keep an audit trail, compute experiment results or serve a UI. It gives you the hooks for each: `OnChange` for audit, `Observe` for exposures, `Evaluate` for an admin page.

## Install

```sh
go get github.com/luminyra/vane
```

vane requires Go 1.27 or later. It depends on the standard library and the Luminyra libraries [veto](https://github.com/luminyra/veto), [errs](https://github.com/luminyra/errs) and [seal](https://github.com/luminyra/seal) (for `seal/pass` identities).

## Getting started

Write the flags in a file, here `flags.yaml`:

```yaml
flags:
  new-editor:
    description: The rewritten document editor.
    default: "off"
    rules:
      - id: blocked
        orgs: [globex]
        serve: "off"
      - id: staff
        roles: [staff]
        serve: "on"
      - id: ramp
        percent: 10
        serve: "on"
```

Load them and ask:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/luminyra/codec/yaml"
	"github.com/luminyra/vane"
)

func main() {
	data, err := os.ReadFile("flags.yaml")
	if err != nil {
		log.Fatal(err)
	}
	doc, err := vane.Parse(data, yaml.Unmarshal)
	if err != nil {
		log.Fatal(err) // every problem in the file, each with its path
	}
	flags, err := vane.New(doc, vane.Options{})
	if err != nil {
		log.Fatal(err)
	}

	ctx := vane.NewContext(context.Background(), vane.Context{Subject: "user-1", Roles: []string{"staff"}})
	if flags.Bool(ctx, "new-editor", false) {
		fmt.Println("new editor")
	}
}
```

Staff get the new editor, Globex never does, and 10% of everyone else do. To give it to 25%, change `percent` to 25: the 10% who had it keep it.

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/vane/demo.webp"><img src="https://images.luminyra.dev/luminyra/github/vane/demo.webp" alt="As the new-editor rollout grows from 10% to 25%, user-58 (bucket 829) stays on, user-5 (1928) joins and user-3 (3514) stays off." width="760"></a></p>

## Writing flags

A document holds flags by key. A key is 1 to 128 ASCII letters, digits, `-`, `_`, `.` and `:`.

```yaml
flags:
  checkout-v2:
    description: What the flag is for.   # optional, for people
    type: bool                           # bool (the default), string, int, float or json
    variants: {"on": true, "off": false} # a bool flag without variants has exactly these
    default: "off"                       # required: served when no rule matches
    killed: false                        # the kill switch
    server_only: false                   # keep out of Snapshot
    salt: checkout-v2                    # seeds the buckets; the default is the key
    bucket_by: subject                   # the attribute percentages and splits divide by
    requires:                            # prerequisites
      - flag: new-cart
    after: 2027-01-01T00:00:00Z          # rules apply from this time...
    before: 2027-02-01T00:00:00Z         # ...until just before this one
    rules:
      - id: beta
        roles: [beta]
        serve: "on"
```

Quote `"on"` and `"off"` in YAML: some YAML 1.1 parsers read them as booleans. The YAML decoder of [codec](https://github.com/luminyra/codec) reads them as strings either way.

### Variants

Variants name the values a flag can serve, so that analytics and the `Evaluate` explanation can say `canary` rather than `1.5.0-rc.1`. Values written in JSON or YAML are converted to the flag's type when the document loads: an `int` variant may be written `3` or `3.0` but not `3.5`; a `json` variant may be any JSON value and is served as a `json.RawMessage`.

```yaml
  connector-version:
    type: string
    variants: {stable: 1.4.2, candidate: 1.5.0-rc.1}
    default: stable
  limits:
    type: json
    variants:
      free: {requests: 100, models: [small]}
      pro: {requests: 10000, models: [small, large]}
    default: free
```

### Rules

Rules are tried in order. A rule matches a caller when every condition it sets matches; a list matches when the caller has any of its values. A rule without conditions matches everyone. The first rule that matches serves its variant; when none does, the flag's `default` serves.

| Condition | Matches when |
| --- | --- |
| `subjects: [u1, u2]` | the caller's subject is listed |
| `orgs: [acme]` | the caller's organization is listed |
| `apps: [web, console]` | the caller's app is listed |
| `roles: [beta]` | the caller holds one of the roles |
| `org_roles: [owner]` | the caller holds one of the roles in their organization |
| `platforms: [ios, android]` | the caller's platform is listed |
| `auth_methods: [api_key]` | the caller was authenticated so, such as by an API key rather than as a person |
| `version: ">=2.3.0 <3"` | the client version satisfies the constraint |
| `attributes: {plan: [pro, team]}` | each named attribute equals one of its values |
| `percent: 12.5` | the caller's bucket is below 1250 (see [Buckets](#buckets)) |

A value the caller lacks never matches, so `orgs: [acme]` does not match a caller without an organization, and a percentage does not admit a caller without the bucketing attribute.

A rule serves one variant with `serve`, or divides its callers among variants with `split`:

```yaml
      - id: experiment
        split:
          - {variant: control, weight: 50}
          - {variant: treatment, weight: 50}
```

Weights are relative: 1 and 3 serve a quarter and three quarters. A rule with both `percent` and `split` admits that share of its callers and splits them.

There is no "not" condition: write deny lists as an earlier rule that serves the variant you want for them, as `blocked` does above.

**Attributes.** `attributes` can name a built-in attribute (`subject`, `app`, `org`, `roles`, `org_roles`, `scopes`, `auth_method`, `platform`, `client_version`) or any free attribute of the caller's `Context.Attrs`, such as `plan`, `country` or `device`. A free attribute with a built-in name is ignored, so a caller cannot override their organization through `Attrs`.

**Versions.** A constraint is comparisons separated by spaces or commas, all of which must hold, with alternatives separated by `||`: `>=2.3.0 <3`, `^1.4 || ^2`, `~2.3`, `!=2.0.1`. Operators are `=` (or none), `!=`, `>`, `>=`, `<`, `<=`, `^` (the same major version, or the same minor version below 1.0) and `~` (the same minor version, or the same major version when only the major is written). Versions follow [Semantic Versioning 2.0.0](https://semver.org): a leading `v` is allowed, missing minor and patch numbers are 0, prereleases order before their release and build metadata is ignored. `<3` excludes the prereleases of 3.0.0, such as `3.0.0-beta`, as `^2` does. A client version that is missing or not a valid version matches no constraint.

### Prerequisites

```yaml
  editor-comments:
    default: "off"
    requires:
      - flag: new-editor              # a bool flag that must serve true
      - flag: theme
        variants: [dark, high-contrast]
    rules:
      - {id: everyone, serve: "on"}
```

A flag's rules apply only to callers for whom every prerequisite serves one of the listed variants, or `true` for a bool prerequisite without a list. Otherwise the flag's default serves. A killed prerequisite is not met. Prerequisites that form a cycle are rejected when the document loads.

### The kill switch and time windows

`killed: true` serves every caller the default written in their code, as if the flag did not exist: the quickest way to turn off a feature that misbehaves, even one whose `default` is `on`. Snapshots leave killed flags out, so clients use their own defaults too.

`after` and `before` (RFC 3339 times) limit when the rules and prerequisites apply. Outside the window the flag's default serves. Use them to launch at a given time, or to end a promotion without another change.

### Validation

`Parse`, `New`, `Update` and `Document.Validate` report every problem at once, as a `*veto.Error` whose fields are paths into the document:

```text
vane: invalid document: flags.new-editor.rules[2].percent must be between 0 and 100; flags.editor-comments.requires[0].flag names no flag; flags.a.requires forms a cycle: a -> b -> a
```

They check the keys and types, that every variant converts to the flag's type, that `default`, `serve`, `split` and prerequisites name variants and flags that exist, that rule ids are unique within a flag, percentages, weights, version constraints, the time window, `bucket_by`, and cycles.

## Evaluating flags

### Describe the caller

```go
ctx = vane.NewContext(ctx, vane.Context{
	Subject:       user.ID,
	App:           "console",
	Org:           user.OrgID,
	Roles:         user.Roles,
	OrgRoles:      user.OrgRoles,
	AuthMethod:    "jwt",
	Platform:      "ios",
	ClientVersion: r.Header.Get("X-Client-Version"),
	Attrs:         map[string]string{"plan": "pro", "country": "DE"},
})
```

Every field is optional. `NewContext` parses the client version once, so set the context once per request and evaluate as many flags as you like with it.

**Behind the gateway.** A service behind [quay](https://github.com/luminyra/quay) receives the caller's identity in signed `Identity-*` headers, which `pass.Verifier` from [seal](https://github.com/luminyra/seal) checks and puts in the request's context. vane reads that identity when the context has no `vane.Context`, so such a service needs no code of its own to target by user, organization, role or auth method:

| Header | `Context` field |
| --- | --- |
| `Identity-Subject` | `Subject` |
| `Identity-App` | `App` |
| `Identity-Org` | `Org` |
| `Identity-Roles` | `Roles` |
| `Identity-Org-Roles` | `OrgRoles` |
| `Identity-Scopes` | `Scopes` |
| `Identity-Auth-Method` | `AuthMethod` |
| `Identity-Platform` | `Platform` |

The client version and free attributes are not part of the identity. Add them with `FromIdentity`:

```go
id, _ := pass.FromContext(r.Context())
c := vane.FromIdentity(id)
c.ClientVersion = r.Header.Get("X-Client-Version")
c.Attrs = map[string]string{"plan": account.Plan}
ctx := vane.NewContext(r.Context(), c)
```

### Ask for a value

```go
on := flags.Bool(ctx, "new-editor", false)
version := flags.String(ctx, "connector-version", "1.4.2")
retries := flags.Int(ctx, "upload-retries", 3)
ratio := flags.Float(ctx, "sampling-ratio", 0.01)
limits := vane.Value(flags, ctx, "limits", Limits{Requests: 100}) // a json flag, decoded into Limits
```

The last argument is the code default: the value served when the flag is killed, does not exist, or has another type. Your program must work with it, since it is also what runs if the document never loads the flag. A JSON flag is decoded into a new `T` on each call; for a hot path, evaluate it once per request.

### Explain a value

```go
e := flags.Evaluate(ctx, "new-editor")
fmt.Println(e.Value, e.Variant, e.Reason, e.Rule, e.Bucket)
// true on rule ramp 812
```

| Reason | Served | When |
| --- | --- | --- |
| `rule` | the rule's variant | rule `Rule` matched; `Bucket` is the caller's bucket if it has a percentage or split, else -1 |
| `fallthrough` | the default variant | no rule matched |
| `prerequisite` | the default variant | a prerequisite was not met |
| `inactive` | the default variant | the time is outside the flag's window |
| `killed` | the code default | the kill switch is on |
| `unknown` | the code default | no flag has the key; `Err` wraps `ErrUnknownFlag` |
| `error` | the code default | the flag cannot serve the type asked for; `Err` wraps `ErrTypeMismatch` |

`Evaluate` returns a `nil` value when the code default would serve. An `Evaluation` marshals to JSON for an admin page: `{"key":"new-editor","value":true,"variant":"on","reason":"rule","rule":"ramp","bucket":812}`.

### Hand flags to clients

```go
func flagsHandler(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(flags.Snapshot(r.Context()))
}
```

```json
{"new-editor":{"value":true,"variant":"on"},"limits":{"value":{"requests":100},"variant":"free"}}
```

`Snapshot` evaluates every flag that is not `server_only` for the caller in the context. Killed flags are left out, so a client treats them as flags it does not know and uses its own default. Mark `server_only` any flag whose rules or values a client should not see, such as internal versions or limits enforced on the server.

## Gradual rollout recipes

### Ramp up by percentage

```yaml
  new-editor:
    default: "off"
    rules:
      - {id: ramp, percent: 1, serve: "on"}
```

Raise `percent` step by step: 1, 5, 25, 50, 100. A caller is admitted while their bucket is below `percent × 100`, so each step keeps everyone already in and adds new callers; lowering it removes the most recently added first. Watch your error rates between steps. To roll out to whole organizations rather than users, set `bucket_by: org`; to roll out by device, set `bucket_by: device` and put the device id in `Attrs`.

Two flags with the same `salt` admit the same callers at the same percentage, for features that must arrive together. Changing a flag's `salt` reshuffles who is in.

### Beta testers first

```yaml
  new-editor:
    default: "off"
    rules:
      - {id: beta, roles: [beta, staff], serve: "on"}
      - {id: ramp, percent: 5, serve: "on"}
```

Testers always have the feature; everyone else joins by percentage. Roles come from the gateway's identity, so granting the `beta` role in your identity service is all it takes.

### Allow and deny organizations

```yaml
  bulk-export:
    default: "off"
    rules:
      - {id: denied, orgs: [globex], serve: "off"}            # never, whatever comes after
      - {id: design-partners, orgs: [acme, initech], serve: "on"}
      - {id: enterprise, attributes: {plan: [enterprise]}, serve: "on"}
```

Order is the policy: the first matching rule wins, so a deny list goes first.

### Gate by client version

```yaml
  voice-input:
    default: "off"
    rules:
      - {id: mobile, platforms: [ios, android], version: ">=3.2.0", serve: "on"}
      - {id: web, platforms: [web], serve: "on"}
```

Old app versions that cannot handle the feature never get it, while new ones do as soon as they ship. Use `!=3.2.1` to skip a broken release, and `version: ">=3.2.0 <3.4"` with `percent` to try a feature on one release line first.

### Kill a feature

```yaml
  new-editor:
    killed: true          # add this line; leave the rest as it is
    default: "off"
    rules:
      - {id: ramp, percent: 50, serve: "on"}
```

Every caller, client snapshots included, gets the default written in the code. Unlike setting `default: "off"`, it overrides every rule. Remove `killed` to restore the rules as they were.

### Choose a version for remote executors

Remote executors, such as agent connectors running on users' devices, ask the backend which version to run. A string flag picks it per device:

```yaml
  connector-version:
    type: string
    server_only: true
    bucket_by: device
    variants:
      stable: 1.4.2
      candidate: 1.5.0-rc.1
      rollback: 1.4.1
    default: stable
    rules:
      - id: pinned                        # devices under investigation
        attributes: {device: [dev-7f3a]}
        serve: candidate
      - id: old-os                        # cannot run 1.5
        attributes: {os_version: ["10"]}
        serve: stable
      - id: canary
        percent: 5
        serve: candidate
```

```go
ctx := vane.NewContext(ctx, vane.Context{
	Subject: device.OwnerID,
	Org:     device.OrgID,
	Attrs:   map[string]string{"device": device.ID, "os_version": device.OSMajor},
})
version := flags.String(ctx, "connector-version", "1.4.2")
```

Promote the candidate by raising `percent`, then by changing the `stable` variant's value and removing the rule. To roll back everyone at once, set `default: rollback` and remove the canary rule; the change reaches each device at its next check-in. Bucketing by device keeps a device on one version between check-ins.

### Run an A/B test

```yaml
  checkout-layout:
    type: string
    variants: {control: classic, treatment: single-page}
    default: control
    rules:
      - id: experiment
        percent: 20                     # 20% of callers take part
        split:
          - {variant: control, weight: 1}
          - {variant: treatment, weight: 1}
```

Count exposures with `Options.Observe`, keyed by `Variant`, and join them with your conversion events. Splits use their own bucket, so raising `percent` does not move anyone who is already in the experiment to the other arm.

## Reloading

Every way of changing the flags validates the whole new document first and swaps it in atomically: an evaluation sees either the old document or the new one, never a mix. An invalid document changes nothing, and the last good one keeps serving.

**From a file.** `Watch` loads the document each time a trigger fires. `File` reads and parses a path; the triggers of conf fit as they are:

```go
flags, err := vane.New(doc, vane.Options{})
app.Add(srv.Worker("flags", func(ctx context.Context) error {
	return flags.Watch(ctx, vane.File("flags.yaml", yaml.Unmarshal),
		conf.Poll("flags.yaml", time.Second), conf.Signal(syscall.SIGHUP))
}))
```

**From a database, or any source.** Pass a `func() (vane.Document, error)` and poll it with `Every`:

```go
load := func() (vane.Document, error) { return store.LoadFlags(ctx) }
go flags.Watch(ctx, load, vane.Every(30*time.Second))
```

A load or update that fails is reported to `Options.OnError`. Notifications within 100 ms of each other cause one load.

**As part of a conf configuration.** A `vane.Document` can be a section of a configuration that conf watches. conf calls `Document.Validate`, so a broken flag rejects the reload with the rest of the configuration:

```go
type Config struct {
	Addr     string        `yaml:"addr" reload:"restart"`
	Features vane.Document `yaml:"features"`
}

live, err := conf.Watch[Config](conf.Reload{
	Sources:  []conf.Source{conf.File("app.yaml", yaml.Unmarshal)},
	Triggers: []conf.Trigger{conf.Poll("app.yaml", time.Second)},
})
flags, err := vane.New(live.Get().Features, vane.Options{})
live.OnChange(func(_, c *Config) { _ = flags.Update(c.Features) })
app.Add(srv.Worker("conf", live.Run))
```

**One flag at a time.** An admin API that stores flags row by row calls `Put` and `Delete`, which validate the document they produce: deleting a flag that another requires fails. `Document` returns a copy of the document in use, and `Keys` its flag keys.

```go
err := flags.Put("checkout-v2", vane.Flag{
	Default: "off",
	Rules:   []vane.Rule{{ID: "ramp", Percent: new(10.0), Serve: "on"}},
})
```

When several replicas serve the same flags, keep the source of truth in one place (a file in the deployment, a database table, a Consul key through conf) and have each replica load it; `Put` changes only the replica it runs in.

## Observing

```go
flags, err := vane.New(doc, vane.Options{
	Observe: func(ctx context.Context, e vane.Evaluation) {
		exposures.Add(ctx, 1, metric.WithAttributes(
			attribute.String("flag", e.Key), attribute.String("variant", e.Variant), attribute.String("reason", e.Reason.String())))
	},
	OnChange: func(changes []vane.Change) {
		for _, c := range changes {
			audit.Record(ctx, "flag.changed", c.Key, c.Old, c.New) // Old is nil when added, New when removed
		}
	},
	OnError: func(err error) { logger.Warn("flags", "error", err) },
})
```

- `Observe` receives every evaluation made by `Bool`, `String`, `Int`, `Float`, `Value` and `Evaluate`, on the caller's goroutine, for metrics with [obs](https://github.com/luminyra/obs) or exposure events for analytics. Prerequisites and snapshots are not observed; count exposures where the client uses a flag.
- `OnChange` receives the flags an update added, changed or removed, after the update is in place, for an audit log such as [wake](https://github.com/luminyra/wake)'s. `Diff` computes the same list for any two documents, for a preview before saving.
- `OnError` receives rejected updates from `Watch`, failed triggers, and evaluation errors: an unknown flag or a type mismatch, once per flag and kind, for at most 256 of them. The default logs a warning with `log/slog`.

## How it works

**Evaluation.** A flag is evaluated in this order:

1. No flag has the key: the code default (`unknown`).
2. The flag has another type than asked for: the code default (`error`).
3. The kill switch is on: the code default (`killed`).
4. The time is outside the window: the default variant (`inactive`).
5. A prerequisite does not serve a required variant: the default variant (`prerequisite`).
6. The rules in order: the first whose conditions match, and whose percentage admits the caller, serves (`rule`).
7. Otherwise the default variant (`fallthrough`).

### Buckets

A caller's bucket for a flag is a number from 0 to 9999 computed from the flag's salt (its key unless `salt` is set) and the caller's bucketing attribute (`subject` unless `bucket_by` is set):

```text
h := FNV-1a 64 of the bytes of salt, then ".", then value
h ^= h >> 30; h *= 0xbf58476d1ce4e5b9
h ^= h >> 27; h *= 0x94d049bb133111eb
h ^= h >> 31
bucket = (h × 10000) >> 64          // the high 64 bits of the 128-bit product
```

FNV-1a is cheap; SplitMix64's finalizer spreads its weak low bits over the whole range, and the multiply-shift maps the hash to a bucket without modulo bias. `vane.Bucket(salt, value)` computes it; the tests pin its values, which will not change, so another implementation (a web client, a data pipeline) can reproduce them. For example `Bucket("new-editor", "user-1")` is 9451.

A `percent` of p admits the buckets below `round(p × 100)`. Raising p only adds buckets, so nobody admitted is dropped; two flags with different salts admit independent sets of callers.

A `split` uses a second bucket, computed the same way from the salt with `/split` appended (`new-editor/split.user-1`), so that the arm a caller is in does not depend on the percentage that admitted them. With weights w₁…wₙ summing to W, bucket b falls in the first arm i with `b × W < (w₁ + … + wᵢ) × 10000`.

**Documents.** `New` and every update compile the document into an immutable structure: variants converted to their types, version constraints parsed, long lists turned into sets, prerequisites linked. Flags hold it in an `atomic.Pointer`; an evaluation loads it once, so it sees one document from start to finish. Updates are serialized; evaluations never wait for them. The compiled structure keeps a deep copy of the document, so changing the document you passed in has no effect.

**Decoding.** vane decodes nothing itself beyond JSON: `Parse` takes the decoder, `nil` for `encoding/json` with unknown fields rejected, or the `Unmarshal` of `codec/yaml` or `codec/toml`. The types carry `json` and `yaml` tags, so conf and other decoders fill them too.

**Guarantees and limits.**

- Evaluation never panics on a valid document and never returns an error; mistakes serve the code default.
- An evaluation makes no I/O, takes no lock (except to report an error, once), and allocates nothing for bool, string, int and float flags without an `Observe` hook that keeps the evaluation.
- Bucket values are stable across platforms and versions of vane.
- Attribute values are compared exactly, case-sensitive. There is no regular expression, numeric comparison or negation in conditions; order rules for deny lists.
- A document is held in memory; tens of thousands of flags and lists of tens of thousands of ids are fine.

## Performance

Measured with the benchmarks in this repository (`make bench`; Go 1.27, darwin/arm64, Apple M4).

| Operation | Time | Allocations |
| --- | --- | --- |
| `Bool`, four rules, the last a 25% rollout | 67 ns | 0 |
| `Bool`, caller from a `pass` identity | 49 ns | 0 |
| `String`, a 50/50 split | 70 ns | 0 |
| `Evaluate`, four rules | 71 ns | 0 |
| `Snapshot`, two flags | 182 ns | 2 |
| `NewContext`, with a client version | 65 ns | 2 |
| `Bucket` | 21 ns | 0 |
| `Parse`, one flag (JSON) | 1.9 µs | 43 |

## API at a glance

| | API |
| --- | --- |
| Document | `Document`, `Flag`, `Rule`, `Weight`, `Prerequisite`, `Type` (`Bool`, `String`, `Int`, `Float`, `JSON`), `Parse`, `File`, `Decoder`, `Document.Validate` |
| Flags | `New`, `Options`, `Flags.Bool`, `String`, `Int`, `Float`, `Value`, `Evaluate`, `Snapshot`, `ClientFlag` |
| Explaining | `Evaluation`, `Reason` and its constants, `Bucket`, `Buckets` |
| Caller | `Context`, `NewContext`, `FromContext`, `FromIdentity`, the `Attr…` names |
| Changing | `Flags.Update`, `Put`, `Delete`, `Document`, `Keys`, `Watch`, `Every`, `Change`, `Diff` |
| Errors | `ErrInvalid`, `ErrUnknownFlag`, `ErrTypeMismatch`, `EvalError` |

Run `go doc -all .` to view the API.

## Works with

- [seal](https://github.com/luminyra/seal): `seal/pass` identities become the evaluation context without code.
- [veto](https://github.com/luminyra/veto): validation errors are `*veto.Error`, which [trans](https://github.com/luminyra/trans) maps to a 400 response with field violations for an admin API.
- [conf](https://github.com/luminyra/conf): a `Document` is a configuration section, and conf's triggers drive `Watch`.
- [codec](https://github.com/luminyra/codec): YAML and TOML documents.
- [obs](https://github.com/luminyra/obs) and [wake](https://github.com/luminyra/wake): exposures and audit records through the hooks; vane imports neither.

## Versioning

vane follows [Semantic Versioning](https://semver.org). Before 1.0, minor versions may change the API; [CHANGELOG.md](CHANGELOG.md) says what changed. The bucket algorithm is fixed regardless of version.

## Contributing

Issues and pull requests are welcome. Run `make check` before sending a change; `make fuzz` fuzzes the document decoder and the version parser.
