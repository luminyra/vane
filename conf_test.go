package vane_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/codec/yaml"
	"github.com/luminyra/conf"
	"github.com/luminyra/vane"
)

// TestConfLive follows the README's recipe: the flags are a section of a
// configuration that github.com/luminyra/conf watches.
func TestConfLive(t *testing.T) {
	type Config struct {
		Addr  string        `yaml:"addr" default:":8080"`
		Flags vane.Document `yaml:"features"`
	}
	path := filepath.Join(t.TempDir(), "app.yaml")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("features:\n  flags:\n    beta:\n      default: \"off\"\n")
	live, err := conf.Watch[Config](conf.Reload{Sources: []conf.Source{conf.File(path, yaml.Unmarshal)}})
	if err != nil {
		t.Fatal(err)
	}
	flags, err := vane.New(live.Get().Flags, vane.Options{})
	if err != nil {
		t.Fatal(err)
	}
	live.OnChange(func(_, c *Config) {
		if err := flags.Update(c.Flags); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	if flags.Bool(ctx, "beta", true) {
		t.Fatal("off")
	}
	write("features:\n  flags:\n    beta:\n      default: \"on\"\n")
	if err := live.Reload(); err != nil {
		t.Fatal(err)
	}
	if !flags.Bool(ctx, "beta", false) {
		t.Fatal("reload did not reach the flags")
	}
	// conf validates the document with the rest of the configuration and
	// keeps the last good one.
	write("features:\n  flags:\n    beta:\n      default: maybe\n")
	err = live.Reload()
	if err == nil || !strings.Contains(err.Error(), "flags.beta.default") {
		t.Fatalf("got %v", err)
	}
	if !flags.Bool(ctx, "beta", false) {
		t.Fatal("last good document lost")
	}
}

// The triggers of conf fit Watch as they are.
var _ = func(flags *vane.Flags, ctx context.Context) error {
	return flags.Watch(ctx, vane.File("flags.yaml", yaml.Unmarshal), conf.Poll("flags.yaml", time.Second), conf.Signal(os.Interrupt))
}
