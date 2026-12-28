package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

func TestParseClusterProfile_Policy(t *testing.T) {
	profile, err := parseProfileSpec("policy: {allowHostNetwork: true, allowPrivileged: true, allowHostPID: true, allowHostIPC: true, allowHostPathVolumes: false}")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := oam.ProfilePolicy{AllowHostNetwork: true, AllowPrivileged: true, AllowHostPID: true, AllowHostIPC: true}
	if got := profile.Spec.Policy; got == nil || *got != want {
		t.Errorf("policy = %+v, want %+v", got, want)
	}

	// A null would read as "not allowed" where the writer may have meant to
	// write a value, and the other settings of the design's table are not built.
	for spec, say := range map[string]string{
		"policy:":                          "null",
		"policy: {allowHostNetwork: }":     "null",
		"policy: {maxReplicas: 3}":         "maxReplicas",
		"policy: {allowHostNetwork: nope}": "into bool",
	} {
		if _, err := parseProfileSpec(spec); err == nil || !strings.Contains(err.Error(), say) {
			t.Errorf("%q: err = %v, want one holding %q", spec, err, say)
		}
	}
}
