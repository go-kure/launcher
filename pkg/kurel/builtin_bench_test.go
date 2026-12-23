package kurel

import "testing"

// BenchmarkNewBuiltinTransformer measures a build of the registry after the
// first one of the process: a consumer that builds one for each request pays
// this each time.
func BenchmarkNewBuiltinTransformer(b *testing.B) {
	NewBuiltinTransformer()
	b.ReportAllocs()
	for b.Loop() {
		NewBuiltinTransformer()
	}
}
