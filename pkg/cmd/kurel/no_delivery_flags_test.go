package kurel

import (
	"bytes"
	"strings"
	"testing"
)

// TestBuildCommand_FluxDeliveryFlagsAreGone: kurel writes plain YAML only, so the
// two flags of the former Flux delivery mode are unknown.
func TestBuildCommand_FluxDeliveryFlagsAreGone(t *testing.T) {
	for _, flag := range []string{"--oci-repository", "--oci-tag"} {
		t.Run(flag, func(t *testing.T) {
			cmd := NewKurelCommand()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"build", "testdata/app.yaml", "--profile", "testdata/cluster.yaml", flag, "oci://registry.example/shop"})
			err := cmd.Execute()
			if err == nil {
				t.Fatalf("build succeeded, want an unknown-flag error\noutput:\n%s", out.String())
			}
			if want := "unknown flag: " + flag; !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want to contain %q", err, want)
			}
		})
	}
}
