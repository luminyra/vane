package vane

import (
	"context"

	"github.com/luminyra/seal/pass"
)

// Context describes the caller a flag is evaluated for. Every field is
// optional: a condition on a missing value does not match.
type Context struct {
	// Subject identifies the caller, such as a user id. It is the default
	// bucketing attribute.
	Subject string
	// App is the application the caller signed in to.
	App string
	// Org is the organization the caller acts in.
	Org string
	// Roles are the caller's roles in App.
	Roles []string
	// OrgRoles are the caller's roles in Org.
	OrgRoles []string
	// Scopes are the caller's granted OAuth scopes.
	Scopes []string
	// AuthMethod is how the caller was authenticated, such as jwt (a
	// person) or api_key (a program or an agent).
	AuthMethod string
	// Platform is the client platform, such as ios, android or web.
	Platform string
	// ClientVersion is the client's semantic version, such as "2.3.1".
	ClientVersion string
	// Attrs holds free attributes, such as "plan" or "device", by name. A
	// built-in name here is ignored.
	Attrs map[string]string
}

// The built-in attribute names, for Flag.BucketBy and Rule.Attributes.
const (
	AttrSubject       = "subject"
	AttrApp           = "app"
	AttrOrg           = "org"
	AttrRoles         = "roles"
	AttrOrgRoles      = "org_roles"
	AttrScopes        = "scopes"
	AttrAuthMethod    = "auth_method"
	AttrPlatform      = "platform"
	AttrClientVersion = "client_version"
)

// attr identifies an attribute of a Context.
type attr struct {
	kind attrKind
	name string // of a free attribute
}

type attrKind uint8

const (
	attrFree attrKind = iota
	attrSubject
	attrApp
	attrOrg
	attrRoles
	attrOrgRoles
	attrScopes
	attrAuthMethod
	attrPlatform
	attrClientVersion
)

var builtinAttrs = map[string]attrKind{
	AttrSubject: attrSubject, AttrApp: attrApp, AttrOrg: attrOrg, AttrRoles: attrRoles,
	AttrOrgRoles: attrOrgRoles, AttrScopes: attrScopes, AttrAuthMethod: attrAuthMethod,
	AttrPlatform: attrPlatform, AttrClientVersion: attrClientVersion,
}

func attrNamed(name string) attr {
	if k, ok := builtinAttrs[name]; ok {
		return attr{kind: k}
	}
	return attr{name: name}
}

func (a attr) list() bool {
	return a.kind == attrRoles || a.kind == attrOrgRoles || a.kind == attrScopes
}

// evalContext is a Context with its client version parsed once.
type evalContext struct {
	Context
	version   version
	versionOK bool
	found     bool // attached to a context, or built from a pass identity
}

func newEvalContext(c Context) evalContext {
	ec := evalContext{Context: c, found: true}
	if c.ClientVersion != "" {
		v, err := parseVersion(c.ClientVersion)
		ec.version, ec.versionOK = v, err == nil
	}
	return ec
}

// value returns a single-valued attribute.
func (ec *evalContext) value(a attr) string {
	switch a.kind {
	case attrSubject:
		return ec.Subject
	case attrApp:
		return ec.App
	case attrOrg:
		return ec.Org
	case attrAuthMethod:
		return ec.AuthMethod
	case attrPlatform:
		return ec.Platform
	case attrClientVersion:
		return ec.ClientVersion
	case attrFree:
		return ec.Attrs[a.name]
	}
	return ""
}

// values returns a list attribute.
func (ec *evalContext) values(a attr) []string {
	switch a.kind {
	case attrRoles:
		return ec.Roles
	case attrOrgRoles:
		return ec.OrgRoles
	default:
		return ec.Scopes
	}
}

type contextKey struct{}

// NewContext returns ctx carrying c, for the evaluations made with it. It
// parses the client version once, so set it before evaluating many flags.
func NewContext(ctx context.Context, c Context) context.Context {
	ec := newEvalContext(c)
	return context.WithValue(ctx, contextKey{}, &ec)
}

// FromContext returns the Context that NewContext attached to ctx. Without
// one, it returns the context built by [FromIdentity] from the identity
// that github.com/luminyra/seal/pass attached, if any.
func FromContext(ctx context.Context) (Context, bool) {
	var local evalContext
	ec := lookup(ctx, &local)
	return ec.Context, ec.found
}

// lookup returns the evaluation context of ctx, using local for one built
// from a pass identity or for an empty one.
func lookup(ctx context.Context, local *evalContext) *evalContext {
	if ec, ok := ctx.Value(contextKey{}).(*evalContext); ok {
		return ec
	}
	if id, ok := pass.FromContext(ctx); ok {
		local.Context = FromIdentity(id)
		local.found = true
	}
	return local
}

// FromIdentity returns the context of a caller that a gateway identified
// with github.com/luminyra/seal/pass, from the Identity-* headers:
//
//	Identity-Subject      Subject
//	Identity-App          App
//	Identity-Org          Org
//	Identity-Roles        Roles
//	Identity-Org-Roles    OrgRoles
//	Identity-Scopes       Scopes
//	Identity-Auth-Method  AuthMethod
//	Identity-Platform     Platform
//
// The client version is not part of the identity: set ClientVersion from
// the request yourself. The slices are shared with id.
func FromIdentity(id pass.Identity) Context {
	return Context{
		Subject:    id.Subject,
		App:        id.App,
		Org:        id.Org,
		Roles:      id.Roles,
		OrgRoles:   id.OrgRoles,
		Scopes:     id.Scopes,
		AuthMethod: id.AuthMethod,
		Platform:   id.Platform,
	}
}
