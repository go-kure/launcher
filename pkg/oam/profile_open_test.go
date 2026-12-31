package oam_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// profileFields says for each field of a Cluster Profile what OpenProfilePoints
// makes of its absence: an "open" point, an entry "not offered", both, or
// "none" and why. A new field is not listed, which fails the test below until
// somebody has decided.
var profileFields = map[string]string{
	"kubernetesVersion": "none: nothing changes without it",
	"featureGates":      "none: every gate follows kubernetesVersion",
	"apis":              "open: NetworkPolicies not stated. None for the other APIs, which the file cannot know",
	"classes":           "open and not offered, per class below",
	"metrics":           "not offered",
	"networkPolicies":   "open: NetworkPolicies not stated",
	"facts":             "not offered, per fact below",
	"policy":            "none: absent allows nothing, which is the safe statement",

	"classes.name":             "none: required",
	"classes.type":             "none: required",
	"classes.serves":           "open: no class of the type serves a word. Not offered: a word no class serves",
	"classes.default":          "open: none of the classes has it",
	"classes.namespace":        "none: required on a Gateway",
	"classes.tls":              "none: required on a Gateway",
	"classes.hostnames":        "open: no wildcard",
	"classes.preferred":        "open: several wildcards",
	"classes.trafficFrom":      "open",
	"classes.zones":            "none: an issuer without zones signs any name",
	"classes.keyPattern":       "none: a package then writes keys as they are",
	"classes.auth":             "none: a cluster may have no sign-in",
	"classes.controller":       "none: another controller has no value to write",
	"classes.copyStorageClass": "none: a copy then takes the claim's class",

	"facts.clusterName": "not offered",
	"facts.environment": "none: leaving it out says the cluster serves several stages",
	"facts.region":      "not offered",
	"facts.baseDomain":  "not offered",
	"facts.provider":    "not offered",
	"facts.custom":      "none: only a package names them",
}

func TestOpenProfilePoints_EveryFieldIsDecided(t *testing.T) {
	seen := map[string]bool{}
	for prefix, typ := range map[string]reflect.Type{
		"":         reflect.TypeFor[oam.ClusterProfileSpec](),
		"classes.": reflect.TypeFor[oam.ClusterClass](),
		"facts.":   reflect.TypeFor[oam.ClusterFacts](),
	} {
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
			seen[prefix+name] = true
			if _, ok := profileFields[prefix+name]; !ok {
				t.Errorf("%s: say in profileFields what OpenProfilePoints makes of its absence", prefix+name)
			}
		}
	}
	for name := range profileFields {
		if !seen[name] {
			t.Errorf("%s is listed and is no field", name)
		}
	}
}
