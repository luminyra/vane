package vane_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/luminyra/seal/pass"
	"github.com/luminyra/vane"
)

func Example() {
	doc, err := vane.Parse([]byte(`{"flags": {
		"new-editor": {
			"default": "off",
			"rules": [
				{"id": "staff", "roles": ["staff"], "serve": "on"},
				{"id": "ramp", "percent": 10, "serve": "on"}
			]
		}
	}}`), nil)
	if err != nil {
		log.Fatal(err)
	}
	flags, err := vane.New(doc, vane.Options{})
	if err != nil {
		log.Fatal(err)
	}
	ctx := vane.NewContext(context.Background(), vane.Context{Subject: "user-1", Roles: []string{"staff"}})
	fmt.Println(flags.Bool(ctx, "new-editor", false))
	// Output: true
}

func ExampleFlags_Evaluate() {
	flags, _ := vane.New(vane.Document{Flags: map[string]vane.Flag{
		"new-editor": {Default: "off", Rules: []vane.Rule{{ID: "ramp", Percent: new(50.0), Serve: "on"}}},
	}}, vane.Options{})
	for _, user := range []string{"user-1", "user-3", "user-4"} {
		ctx := vane.NewContext(context.Background(), vane.Context{Subject: user})
		e := flags.Evaluate(ctx, "new-editor")
		fmt.Println(user, e.Value, e.Reason, e.Rule, e.Bucket)
	}
	// Output:
	// user-1 false fallthrough  -1
	// user-3 true rule ramp 3514
	// user-4 false fallthrough  -1
}

func ExampleFlags_String() {
	// Choose the connector version a device runs: 10% of the canary
	// channel's devices try the release candidate.
	flags, _ := vane.New(vane.Document{Flags: map[string]vane.Flag{
		"connector-version": {
			Type:     vane.String,
			BucketBy: "device",
			Variants: map[string]any{"stable": "1.4.2", "candidate": "1.5.0-rc.1"},
			Default:  "stable",
			Rules: []vane.Rule{
				{ID: "pinned", Attributes: map[string][]string{"device": {"dev-7"}}, Serve: "candidate"},
				{ID: "canary", Attributes: map[string][]string{"channel": {"canary"}}, Percent: new(10.0), Serve: "candidate"},
			},
		},
	}}, vane.Options{})
	ctx := vane.NewContext(context.Background(), vane.Context{Attrs: map[string]string{"device": "dev-7"}})
	fmt.Println(flags.String(ctx, "connector-version", "1.4.2"))
	// Output: 1.5.0-rc.1
}

func ExampleValue() {
	type Limits struct {
		Requests int `json:"requests"`
	}
	flags, _ := vane.New(vane.Document{Flags: map[string]vane.Flag{
		"limits": {
			Type:     vane.JSON,
			Variants: map[string]any{"free": map[string]any{"requests": 100}, "pro": map[string]any{"requests": 10000}},
			Default:  "free",
			Rules:    []vane.Rule{{ID: "pro", Attributes: map[string][]string{"plan": {"pro"}}, Serve: "pro"}},
		},
	}}, vane.Options{})
	ctx := vane.NewContext(context.Background(), vane.Context{Attrs: map[string]string{"plan": "pro"}})
	fmt.Println(vane.Value(flags, ctx, "limits", Limits{Requests: 10}).Requests)
	// Output: 10000
}

func ExampleFlags_Snapshot() {
	flags, _ := vane.New(vane.Document{Flags: map[string]vane.Flag{
		"dark-mode":  {Default: "on"},
		"billing-v2": {Default: "on", ServerOnly: true},
	}}, vane.Options{})
	data, _ := json.Marshal(flags.Snapshot(context.Background()))
	fmt.Println(string(data))
	// Output: {"dark-mode":{"value":true,"variant":"on"}}
}

func ExampleFromIdentity() {
	flags, _ := vane.New(vane.Document{Flags: map[string]vane.Flag{
		"agent-tools": {Default: "off", Rules: []vane.Rule{{ID: "agents", AuthMethods: []string{"api_key"}, Serve: "on"}}},
	}}, vane.Options{})
	// A service behind the gateway gets the identity from
	// pass.Verifier.AuthenticateRequest; vane reads it from the context.
	ctx := pass.WithIdentity(context.Background(), pass.Identity{Subject: "agent-1", AuthMethod: "api_key"})
	fmt.Println(flags.Bool(ctx, "agent-tools", false))

	// Add what the identity lacks, such as the client version.
	c := vane.FromIdentity(pass.Identity{Subject: "user-1", AuthMethod: "jwt"})
	c.ClientVersion = "2.4.0"
	ctx = vane.NewContext(context.Background(), c)
	fmt.Println(flags.Bool(ctx, "agent-tools", false))
	// Output:
	// true
	// false
}

func ExampleFlags_Update() {
	flags, _ := vane.New(vane.Document{}, vane.Options{
		OnChange: func(changes []vane.Change) {
			for _, c := range changes {
				fmt.Println("changed", c.Key)
			}
		},
	})
	err := flags.Put("checkout-v2", vane.Flag{Default: "maybe"})
	fmt.Println(err)
	_ = flags.Put("checkout-v2", vane.Flag{Default: "on"})
	fmt.Println(flags.Bool(context.Background(), "checkout-v2", false))
	// Output:
	// vane: invalid document: flags.checkout-v2.default names no variant of the flag
	// changed checkout-v2
	// true
}

func ExampleFlags_Watch() {
	flags, err := vane.New(vane.Document{}, vane.Options{})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // in a program, the context of the service
	// Reload flags.json every 30 seconds; conf.Poll or conf.Signal work too.
	err = flags.Watch(ctx, vane.File("flags.json", nil), vane.Every(30*time.Second))
	fmt.Println(err)
	// Output: <nil>
}
