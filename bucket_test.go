package vane

import (
	"fmt"
	"math"
	"testing"
)

// The buckets are part of the API: other implementations, such as a web
// client, reproduce them, and changing one would move callers in or out of
// running rollouts. These values must never change.
func TestBucketGolden(t *testing.T) {
	golden := []struct {
		salt, value string
		want        int
	}{
		{"new-editor", "user-1", 9451},
		{"new-editor", "user-2", 6266},
		{"connector", "device-42", 471},
		{"", "", 4436},
		{"checkout-v2", "acme", 3164},
		{"ab/split", "u-7", 9238},
	}
	for _, g := range golden {
		if got := Bucket(g.salt, g.value); got != g.want {
			t.Errorf("Bucket(%q, %q) = %d, want %d", g.salt, g.value, got, g.want)
		}
		if got := referenceBucket(g.salt + "." + g.value); got != g.want {
			t.Errorf("reference(%q, %q) = %d, want %d", g.salt, g.value, got, g.want)
		}
	}
	if bucket("ab", "/split", "u-7") != 9238 {
		t.Error("a split hashes the salt with /split appended")
	}
}

// referenceBucket is the documented algorithm written plainly, with the
// 128-bit product computed by 32-bit halves.
func referenceBucket(input string) int {
	h := uint64(14695981039346656037)
	for _, c := range []byte(input) {
		h ^= uint64(c)
		h *= 1099511628211
	}
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	hi, lo := h>>32, h&0xffffffff
	return int((hi*10000 + (lo*10000)>>32) >> 32)
}

func TestBucketDistribution(t *testing.T) {
	const n = 100000
	var counts [10]int
	for i := range n {
		b := Bucket("flag", fmt.Sprint("user-", i))
		if b < 0 || b >= Buckets {
			t.Fatalf("bucket %d out of range", b)
		}
		counts[b/1000]++
	}
	// Chi-squared over 10 cells; 27.88 is the 0.999 quantile for 9 degrees.
	var chi float64
	for _, c := range counts {
		d := float64(c) - n/10
		chi += d * d / (n / 10)
	}
	if chi > 27.88 {
		t.Errorf("chi-squared %.1f, counts %v", chi, counts)
	}
}

func TestBucketIndependentAcrossFlags(t *testing.T) {
	// Being in the first 10% of one flag says nothing about another.
	both, first := 0, 0
	for i := range 50000 {
		id := fmt.Sprint("u", i)
		if Bucket("a", id) < 1000 {
			first++
			if Bucket("b", id) < 1000 {
				both++
			}
		}
	}
	if share := float64(both) / float64(first); math.Abs(share-0.1) > 0.02 {
		t.Errorf("overlap %.3f, want about 0.1", share)
	}
}

func TestRampKeepsAdmitted(t *testing.T) {
	ramp := func(percent float64) *Flags {
		return mustNew(t, Document{Flags: map[string]Flag{"f": {Default: "off",
			Rules: []Rule{{ID: "ramp", Percent: new(percent), Serve: "on"}}}}}, Options{})
	}
	steps := []float64{0, 1, 5, 10, 12.5, 50, 99.99, 100}
	var prev map[string]bool
	for _, p := range steps {
		f := ramp(p)
		in := map[string]bool{}
		for i := range 20000 {
			id := fmt.Sprint("user-", i)
			if f.Bool(with(Context{Subject: id}), "f", false) {
				in[id] = true
			}
		}
		for id := range prev {
			if !in[id] {
				t.Fatalf("raising to %v%% dropped %s", p, id)
			}
		}
		if share := float64(len(in)) / 20000 * 100; math.Abs(share-p) > 1 {
			t.Errorf("%v%%: admitted %.2f%%", p, share)
		}
		prev = in
	}
}

func BenchmarkBucket(b *testing.B) {
	for b.Loop() {
		Bucket("new-editor", "6f1c9a2e-4b7d-4c1a-9e3f-2a5b8c7d0e1f")
	}
}
