package kurel

import (
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestSecretKind_PolicyForbids: a policy that forbids explicit secrets refuses
// the secret component with a violation naming it and no value; a policy that
// does not implement the optional interface, and no policy, build it.
func TestSecretKind_PolicyForbids(t *testing.T) {
	comp := oam.Component{Name: "owner-creds", Type: "secret", Properties: map[string]any{"stringData": map[string]any{"password": secretSentinel}}}
	_, err := generateSecretApp("", noExplicitSecrets{&oam.NoopPolicy{}}, comp)
	assertNoSentinel(t, err)
	assertViolation(t, err, comp.Name)

	for name, policy := range map[string]oam.EnvironmentPolicy{"a policy without the optional interface": permissivePolicy{&oam.NoopPolicy{}}, "no policy": nil} {
		apps, err := generateSecretApp("", policy, comp)
		if err != nil {
			t.Errorf("%s refused it: %v", name, err)
			continue
		}
		var secrets []string
		for _, a := range apps {
			for _, o := range a.Objects {
				if s, ok := (*o).(*corev1.Secret); ok {
					secrets = append(secrets, s.Namespace+"/"+s.Name)
				}
			}
		}
		if !reflect.DeepEqual(secrets, []string{"default/owner-creds"}) {
			t.Errorf("%s: built Secrets %v, want default/owner-creds alone", name, secrets)
		}
	}
}

// TestSecretKind_HeldAgainstAHelmValuesSecret: the Secret a helm component
// generates for secretValues is named under role "values-secret", as a Secret,
// so a secret component under that name is refused with both named, whichever
// the document lists first.
func TestSecretKind_HeldAgainstAHelmValuesSecret(t *testing.T) {
	kind := claimKind(chartSecretDefault, "secret", "        stringData:\n          k: v\n")
	if err := transformErr(t, helmNamesApp(namingChart+claimKind("other", "secret", "        stringData:\n          k: v\n")), oam.TransformContext{}); err != nil {
		t.Fatalf("a secret component under a name of its own: %v, want it accepted beside the chart", err)
	}
	for order, components := range map[string]string{"kind first": kind + namingChart, "chart first": namingChart + kind} {
		err := transformErr(t, helmNamesApp(components), oam.TransformContext{})
		for _, want := range []string{
			`name collision: Secret "default/` + chartSecretDefault + `" is named by `,
			`component "` + chartSecretDefault + `" (role "object", its default)`,
			`component "chart" (role "values-secret", its default)`,
		} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: err = %v\nwant it to contain %q", order, err, want)
			}
		}
	}
}
