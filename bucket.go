package vane

import "math/bits"

// Buckets is the number of buckets callers are divided into. A percentage
// of p admits the callers in buckets below p×100.
const Buckets = 10000

const (
	fnvOffset = 14695981039346656037
	fnvPrime  = 1099511628211
)

// Bucket returns the bucket, from 0 to 9999, of a caller whose bucketing
// attribute is value, for a flag salted with salt (by default its key):
//
//	h := FNV-1a 64 of the bytes of salt, then ".", then value
//	h ^= h >> 30; h *= 0xbf58476d1ce4e5b9
//	h ^= h >> 27; h *= 0x94d049bb133111eb
//	h ^= h >> 31
//	bucket = (h × 10000) >> 64   // the high 64 bits of the 128-bit product
//
// The mixing steps are SplitMix64's finalizer; they spread FNV's weak low
// bits over the whole range. A split uses the salt with "/split" appended,
// so that the variant a caller gets does not depend on whether a percentage
// admitted them. The same inputs give the same bucket on every platform and
// in every version of vane.
func Bucket(salt, value string) int {
	return bucket(salt, "", value)
}

func bucket(salt, suffix, value string) int {
	h := uint64(fnvOffset)
	h = fnv(h, salt)
	h = fnv(h, suffix)
	h = (h ^ '.') * fnvPrime
	h = fnv(h, value)
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	hi, _ := bits.Mul64(h, Buckets)
	return int(hi)
}

func fnv(h uint64, s string) uint64 {
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * fnvPrime
	}
	return h
}
