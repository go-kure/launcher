package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

func TestSplitImageReference(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for ref, want := range map[string]oam.ImageParts{
		"nginx":                  {Repository: "nginx"},
		"nginx:1.27":             {Repository: "nginx", Tag: "1.27"},
		"example/hello:1":        {Repository: "example/hello", Tag: "1"},
		"ghcr.io/example/a:1":    {Registry: "ghcr.io", Repository: "example/a", Tag: "1"},
		"localhost/x:1":          {Registry: "localhost", Repository: "x", Tag: "1"},
		"localhost:5000/app":     {Registry: "localhost:5000", Repository: "app"},
		"a@" + digest:            {Repository: "a", Digest: digest},
		"r.io/a:1@" + digest:     {Registry: "r.io", Repository: "a", Tag: "1", Digest: digest},
		"host.example:5000":      {Repository: "host.example", Tag: "5000"},
		"r.io:443/a/b:v2-alpine": {Registry: "r.io:443", Repository: "a/b", Tag: "v2-alpine"},
	} {
		got := oam.SplitImageReference(ref)
		if got != want {
			t.Errorf("SplitImageReference(%q) = %+v, want %+v", ref, got, want)
		}
		if got.String() != ref {
			t.Errorf("%+v.String() = %q, want %q", got, got.String(), ref)
		}
	}
}
