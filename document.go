package vane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

// Document declares a set of flags. Its tags let encoding/json, the TOML
// and TOML decoders of github.com/luminyra/codec and github.com/luminyra/conf
// fill it, and [Document.Validate] reports every problem in it at once. A
// program that keeps its flags in a database builds a Document itself.
type Document struct {
	// Flags holds the flags by key. A key is 1 to 128 ASCII letters, digits,
	// '-', '_', '.' and ':'.
	Flags map[string]Flag `toml:"flags" json:"flags"`
}

// Flag is one feature flag: its possible values, the rules that pick one for
// a caller, and the value served when none matches.
type Flag struct {
	// Description says what the flag controls, for people.
	Description string `toml:"description" json:"description,omitempty"`
	// Type is the type of the flag's values; the default is [Bool].
	Type Type `toml:"type" json:"type,omitempty"`
	// Variants names the flag's values. A Bool flag without variants has
	// "on" (true) and "off" (false); every other flag needs at least one.
	// Values decoded from JSON or TOML are converted to the flag's type: an
	// Int variant may be written 3 or 3.0, but not 3.5.
	Variants map[string]any `toml:"variants" json:"variants,omitempty"`
	// Default names the variant served when no rule matches, when a
	// prerequisite is not met and outside the time window. It is required.
	Default string `toml:"default" json:"default"`
	// Killed turns the flag off for everyone: every caller gets the default
	// value written in its code, as if the flag did not exist. Use it when a
	// feature misbehaves.
	Killed bool `toml:"killed" json:"killed,omitempty"`
	// ServerOnly keeps the flag out of [Flags.Snapshot], so that clients
	// never see it.
	ServerOnly bool `toml:"server_only" json:"server_only,omitempty"`
	// Salt seeds the bucketing hash; the default is the flag's key. Give two
	// flags the same salt to roll them out to the same callers, or change it
	// to reshuffle who is in a rollout.
	Salt string `toml:"salt" json:"salt,omitempty"`
	// BucketBy names the attribute that percentages and splits divide
	// callers by; the default is "subject". Use "org" to roll out to whole
	// organizations, or a free attribute such as "device".
	BucketBy string `toml:"bucket_by" json:"bucket_by,omitempty"`
	// Requires lists the flags that must serve given variants before the
	// rules of this one are evaluated.
	Requires []Prerequisite `toml:"requires" json:"requires,omitempty"`
	// After and Before, when set, limit when the rules apply: from After
	// on, and until just before Before. Outside the window the default
	// variant is served.
	After  time.Time `toml:"after" json:"after,omitzero"`
	Before time.Time `toml:"before" json:"before,omitzero"`
	// Rules are tried in order; the first that matches picks the variant.
	Rules []Rule `toml:"rules" json:"rules,omitempty"`
}

// Prerequisite requires another flag to serve one of the given variants. An
// empty Variants requires a Bool flag to serve true.
type Prerequisite struct {
	Flag     string   `toml:"flag" json:"flag"`
	Variants []string `toml:"variants" json:"variants,omitempty"`
}

// Rule matches callers and serves them a variant. A caller matches when
// every condition that is set matches; a list condition matches when the
// caller has any of its values. A rule without conditions matches everyone.
// Exactly one of Serve and Split is set.
type Rule struct {
	// ID names the rule in evaluations; it is required and unique within
	// its flag.
	ID string `toml:"id" json:"id"`

	Subjects    []string `toml:"subjects" json:"subjects,omitempty"`
	Apps        []string `toml:"apps" json:"apps,omitempty"`
	Orgs        []string `toml:"orgs" json:"orgs,omitempty"`
	Roles       []string `toml:"roles" json:"roles,omitempty"`
	OrgRoles    []string `toml:"org_roles" json:"org_roles,omitempty"`
	Platforms   []string `toml:"platforms" json:"platforms,omitempty"`
	AuthMethods []string `toml:"auth_methods" json:"auth_methods,omitempty"`
	// Version is a semantic-version constraint on the client version, such
	// as ">=2.3.0 <3" or "^1.4 || ^2". A caller without a valid client
	// version does not match.
	Version string `toml:"version" json:"version,omitempty"`
	// Attributes requires each named attribute to equal one of its values.
	// Any attribute name works, built-in or free.
	Attributes map[string][]string `toml:"attributes" json:"attributes,omitempty"`

	// Percent, when set, admits only that share of the matching callers,
	// from 0 to 100 in steps of 0.01, by their bucket. Raising it keeps
	// everyone already admitted. Callers without the bucketing attribute
	// are not admitted.
	Percent *float64 `toml:"percent" json:"percent,omitempty"`
	// Serve names the variant the rule serves.
	Serve string `toml:"serve" json:"serve,omitempty"`
	// Split divides the rule's callers among variants by weight, for A/B
	// tests. Callers without the bucketing attribute do not match.
	Split []Weight `toml:"split" json:"split,omitempty"`
}

// Weight is one variant's share of a split. Shares are relative: 1 and 3
// serve a quarter and three quarters.
type Weight struct {
	Variant string `toml:"variant" json:"variant"`
	Weight  int    `toml:"weight" json:"weight"`
}

// Type is the type of a flag's values.
type Type string

// The flag types. Values are served as bool, string, int, float64 and
// json.RawMessage.
const (
	Bool   Type = "bool"
	String Type = "string"
	Int    Type = "int"
	Float  Type = "float"
	JSON   Type = "json"
)

// Decoder decodes a document, such as json.Unmarshal or the Unmarshal of
// github.com/luminyra/codec/toml.
type Decoder func(data []byte, v any) error

// Parse decodes and validates a document. With a nil decode, it reads JSON
// and rejects unknown fields. A validation error wraps a *veto.Error that
// names every problem by its path, such as "flags.beta.rules[0].percent".
func Parse(data []byte, decode Decoder) (Document, error) {
	var doc Document
	if decode == nil {
		decode = strictJSON
	}
	if err := decode(data, &doc); err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := doc.Validate(); err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return doc, nil
}

func strictJSON(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("unexpected data after the document")
	}
	return nil
}

// File returns a loader that reads and parses the document at path each
// time it is called, for [Flags.Watch].
func File(path string, decode Decoder) func() (Document, error) {
	return func() (Document, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return Document{}, err
		}
		return Parse(data, decode)
	}
}

// Validate reports every problem in the document at once, as a *veto.Error
// whose violations name fields by their keys, such as
// "flags.beta.rules[0].serve". github.com/luminyra/conf calls it when the
// document is part of a configuration.
func (d Document) Validate() error {
	_, err := compile(d)
	return err
}
