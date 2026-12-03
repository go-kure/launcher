package components_test

import (
	"strings"
	"testing"

	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The kind components of the mariadb-operator API (go-kure/launcher#1819). The
// bounds of the five kinds are tested row by row in the registry package
// (bounded_by_test.go, mariadb_bounds_test.go); this file holds what those rows
// do not show: the defaults a kind writes, the refusals of the image rules and
// of a value the object would not carry.

// mariadbJob returns the properties of a job kind that build.
func mariadbJob(extra map[string]any) map[string]any {
	props := map[string]any{"mariaDbRef": map[string]any{"name": "db"}, "backupRef": map[string]any{"name": "backup"}}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

// TestMariadbRestore_WritesWaitForItDefault: the operator's reference type
// encodes waitForIt whatever it holds and the CRD defaults it to true, so the
// kind writes true for a reference that leaves it out, as the API server would.
func TestMariadbRestore_WritesWaitForItDefault(t *testing.T) {
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(nil), ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	restore := restoreOf(t, objs)
	if !restore.Spec.MariaDBRef.WaitForIt {
		t.Errorf("waitForIt = false, want the API's default true")
	}
	objs, err = pvTransform("mariadb-restore", &components.MariadbRestoreHandler{},
		mariadbJob(map[string]any{"mariaDbRef": map[string]any{"name": "db", "waitForIt": true}}), ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform with waitForIt true: %v", err)
	}
	if !restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("an authored waitForIt: true is not carried")
	}
}

// TestMariadbRestore_NullWaitForItIsAbsent: a null is absence at every depth, so
// it takes the default as a left-out field does.
func TestMariadbRestore_NullWaitForItIsAbsent(t *testing.T) {
	ref := map[string]any{"name": "db", "waitForIt": nil}
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(map[string]any{"mariaDbRef": ref}), ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if !restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("a null waitForIt was written as false, want the API's default true")
	}
	if v, kept := ref["waitForIt"]; !kept || v != nil {
		t.Errorf("the caller's document was changed: %v", ref)
	}
}

// TestMariadb_EmptyContainerImageRefused: a listed container runs the image it
// names and the operator chooses none, so an authored empty image is refused,
// with or without a policy, though the key is there.
func TestMariadb_EmptyContainerImageRefused(t *testing.T) {
	for _, list := range []string{"initContainers", "sidecarContainers"} {
		props := map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": "registry.example/team/mariadb:11.8.5",
			list: []any{map[string]any{"name": "extra", "image": ""}}}
		for name, policy := range map[string]oam.Policy{"strict": ptStrictPolicy(), "none": &stubPolicy{}} {
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, policy)
			if err == nil || !strings.Contains(err.Error(), list+"[0].image: required") {
				t.Errorf("%s under the %s policy: an empty image gave %v, want a refusal that names it", list, name, err)
			}
		}
	}
}

// TestMariadbRestore_CarriesAuthoredWaitForItFalse: the default is filled only
// where the document leaves the field out, so an author's false is the false
// the operator receives, and the document the caller holds is not changed.
func TestMariadbRestore_CarriesAuthoredWaitForItFalse(t *testing.T) {
	ref := map[string]any{"name": "db", "waitForIt": false}
	props := mariadbJob(map[string]any{"mariaDbRef": ref})
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, props, ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("an authored waitForIt: false was written as true")
	}
	left := map[string]any{"name": "db"}
	if _, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(map[string]any{"mariaDbRef": left}), ptStrictPolicy()); err != nil {
		t.Fatalf("transform: %v", err)
	}
	if _, filled := left["waitForIt"]; filled {
		t.Errorf("the default was written into the caller's document")
	}
}

func restoreOf(t *testing.T, objs []client.Object) *mdbv1.Restore {
	t.Helper()
	if len(objs) != 1 {
		t.Fatalf("generated %d objects, want one Restore", len(objs))
	}
	restore, ok := objs[0].(*mdbv1.Restore)
	if !ok {
		t.Fatalf("generated a %T, want a Restore", objs[0])
	}
	return restore
}

// TestMariadb_ImageRules: under a registry allowlist the instance image, and the
// image of an enabled section, may not be left to the operator, and an image
// outside the list is refused wherever it stands.
func TestMariadb_ImageRules(t *testing.T) {
	const listed = "registry.example/team/mariadb:11.8.5"
	storage := map[string]any{"size": "1Gi"}
	for name, tc := range map[string]struct {
		props  map[string]any
		policy oam.Policy
		want   string // "" when the component builds
	}{
		"no image under an allowlist": {map[string]any{"storage": storage}, ptStrictPolicy(),
			"image: unset, so the mariadb-operator chooses the image"},
		"no image without an allowlist": {map[string]any{"storage": storage}, &stubPolicy{}, ""},
		"an image from the list":        {map[string]any{"storage": storage, "image": listed}, ptStrictPolicy(), ""},
		"an enabled section without an image": {map[string]any{"storage": storage, "image": listed,
			"galera": map[string]any{"enabled": true}}, ptStrictPolicy(), "galera.agent.image: unset"},
		"a section that is not enabled": {map[string]any{"storage": storage, "image": listed,
			"galera": map[string]any{"enabled": false}}, ptStrictPolicy(), ""},
		"a sidecar outside the list": {map[string]any{"storage": storage, "image": listed,
			"sidecarContainers": []any{map[string]any{"name": "s", "image": "elsewhere.example/s:1.0.0"}}}, ptStrictPolicy(),
			"sidecarContainers[0].image"},
		"an image with no tag": {map[string]any{"storage": storage, "image": "registry.example/team/mariadb"}, ptStrictPolicy(),
			"rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, tc.props, tc.policy)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("transform: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// TestMariadb_NoPolicyHoldsNothing: with no policy given the transform applies
// the one that allows nothing privileged, and the kinds raise no refusal of a
// limit that is not set.
func TestMariadb_NoPolicyHoldsNothing(t *testing.T) {
	props := map[string]any{"storage": map[string]any{"size": "10Ti"}, "replicas": 99, "resources": map[string]any{"limits": map[string]any{"cpu": "64"}}}
	if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, &stubPolicy{}); err != nil {
		t.Fatalf("a policy that sets no limit refused: %v", err)
	}
}
