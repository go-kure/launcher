package components_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// A kind launcher has a typed component for, whose check refuses a credential
// written into the object under a policy that forbids explicit secrets, is held
// to that same check when a manifests source or a passthrough component carries
// it as a raw object (go-kure/launcher#1830).

// rawSecretCase is one typed kind with an explicit-secret check: the typed
// component that projects it, the group, version and kind of its object, and a
// spec that writes a credential where the typed check reads one.
type rawSecretCase struct {
	component  string
	handler    oam.ComponentHandler
	apiVersion string
	kind       string
	spec       func() map[string]any
}

// rawSecretCases are the typed kinds whose bounds declare explicit-secret
// and that a raw object can be, each with the issue's reproduction for it.
func rawSecretCases() []rawSecretCase {
	fakeStore := func() map[string]any {
		return storeProvider("fake", map[string]any{"data": []any{map[string]any{"key": "prod/app", "value": esSentinel}}})
	}
	secretTarget := func() map[string]any {
		return map[string]any{"target": map[string]any{"manifest": map[string]any{"apiVersion": "v1", "kind": "Secret"}}}
	}
	remoteWrite := func() map[string]any {
		return map[string]any{"remoteWrite": []any{map[string]any{"url": "https://metrics.example.com/api/v1/write", "bearerToken": esSentinel}}}
	}
	return []rawSecretCase{
		{"secretstore", &components.SecretStoreHandler{}, "external-secrets.io/v1", "SecretStore", fakeStore},
		{"clustersecretstore", &components.ClusterSecretStoreHandler{}, "external-secrets.io/v1", "ClusterSecretStore", fakeStore},
		{"externalsecret", &components.ExternalSecretHandler{}, "external-secrets.io/v1", "ExternalSecret", secretTarget},
		{"clusterexternalsecret", &components.ClusterExternalSecretHandler{}, "external-secrets.io/v1", "ClusterExternalSecret", func() map[string]any {
			return externalSecretIn("externalSecretSpec.", secretTarget())
		}},
		{"certificate", &components.CertificateHandler{}, "cert-manager.io/v1", "Certificate", func() map[string]any {
			return certificateWith("keystores", map[string]any{"pkcs12": map[string]any{"create": true, "password": esSentinel}})
		}},
		{"garage-key", &components.GarageKeyHandler{}, "garage.rajsingh.info/v1beta1", "GarageKey", func() map[string]any {
			return map[string]any{
				"clusterRef": map[string]any{"name": "garage"},
				"importKey":  map[string]any{"accessKeyId": "GK0123456789", "secretAccessKey": esSentinel},
			}
		}},
		{"metallb-bgppeer", &components.MetalLBBGPPeerHandler{}, "metallb.io/v1beta2", "BGPPeer", func() map[string]any {
			return withProperty(withProperty(metallbPeerOf("password", esSentinel), "peerASN", 64513), "peerAddress", "192.0.2.1")
		}},
		{"fluxcd-provider", &components.FluxcdProviderHandler{}, "notification.toolkit.fluxcd.io/v1", "Provider", func() map[string]any {
			return map[string]any{"type": "msteams", "address": "https://hooks.example/" + esSentinel}
		}},
		{"prometheus", &components.PrometheusHandler{}, "monitoring.coreos.com/v1", "Prometheus", remoteWrite},
		{"thanosruler", &components.ThanosRulerHandler{}, "monitoring.coreos.com/v1", "ThanosRuler", remoteWrite},
		{"vl-agent", &components.VLAgentHandler{}, "operator.victoriametrics.com/v1", "VLAgent", func() map[string]any {
			return map[string]any{"remoteWrite": []any{map[string]any{"url": "https://logs.example.com/insert", "headers": []any{"Authorization: Bearer " + esSentinel}}}}
		}},
		{"vl-single", &components.VLSingleHandler{}, "operator.victoriametrics.com/v1", "VLSingle", func() map[string]any {
			return map[string]any{"license": map[string]any{"key": esSentinel}}
		}},
		{"vt-agent", &components.VTAgentHandler{}, "operator.victoriametrics.com/v1", "VTAgent", func() map[string]any {
			return map[string]any{"remoteWrite": []any{map[string]any{"url": "https://traces.example.com/insert", "headers": []any{"Authorization: Bearer " + esSentinel}}}}
		}},
		{"vt-single", &components.VTSingleHandler{}, "operator.victoriametrics.com/v1", "VTSingle", func() map[string]any {
			return map[string]any{"extraArgs": map[string]any{"remoteWrite.url": "https://u:" + esSentinel + "@traces.example.com"}}
		}},
		{"vm-agent", &components.VMAgentHandler{}, "operator.victoriametrics.com/v1beta1", "VMAgent", func() map[string]any {
			return map[string]any{"remoteWrite": []any{map[string]any{"url": "https://metrics.example.com/api/v1/write", "headers": []any{"Authorization: Bearer " + esSentinel}}}}
		}},
		{"vm-alert", &components.VMAlertHandler{}, "operator.victoriametrics.com/v1beta1", "VMAlert", func() map[string]any {
			return map[string]any{"datasource": map[string]any{"url": "https://metrics.example.com", "headers": []any{"Authorization: Bearer " + esSentinel}}}
		}},
		{"vm-alertmanager", &components.VMAlertmanagerHandler{}, "operator.victoriametrics.com/v1beta1", "VMAlertmanager", func() map[string]any {
			return map[string]any{"configRawYaml": "global:\n  smtp_auth_password: " + esSentinel}
		}},
		{"vm-alertmanager-config", &components.VMAlertmanagerConfigHandler{}, "operator.victoriametrics.com/v1beta1", "VMAlertmanagerConfig", func() map[string]any {
			return map[string]any{
				"route":     map[string]any{"receiver": "team"},
				"receivers": []any{map[string]any{"name": "team", "discord_configs": []any{map[string]any{"webhook_url": "https://hooks.example/" + esSentinel}}}},
			}
		}},
		{"vm-auth", &components.VMAuthHandler{}, "operator.victoriametrics.com/v1beta1", "VMAuth", func() map[string]any {
			return map[string]any{"headers": []any{"Authorization: Bearer " + esSentinel}}
		}},
		{"vl-cluster", &components.VLClusterHandler{}, "operator.victoriametrics.com/v1", "VLCluster", func() map[string]any {
			return map[string]any{"license": map[string]any{"key": esSentinel}}
		}},
		{"vt-cluster", &components.VTClusterHandler{}, "operator.victoriametrics.com/v1", "VTCluster", func() map[string]any {
			return map[string]any{"select": map[string]any{"extraStorageNodes": []any{map[string]any{"addr": "https://u:" + esSentinel + "@traces.example.com"}}}}
		}},
		{"vm-cluster", &components.VMClusterHandler{}, "operator.victoriametrics.com/v1beta1", "VMCluster", func() map[string]any {
			return map[string]any{"license": map[string]any{"key": esSentinel}}
		}},
		{"vl-distributed", &components.VLDistributedHandler{}, "operator.victoriametrics.com/v1alpha1", "VLDistributed", func() map[string]any {
			return map[string]any{"zoneCommon": map[string]any{"remoteWrite": map[string]any{"proxyURL": "https://u:" + esSentinel + "@proxy.example.com"}}}
		}},
		{"vm-distributed", &components.VMDistributedHandler{}, "operator.victoriametrics.com/v1alpha1", "VMDistributed", func() map[string]any {
			return map[string]any{"license": map[string]any{"key": esSentinel}}
		}},
		{"vm-anomaly", &components.VMAnomalyHandler{}, "operator.victoriametrics.com/v1", "VMAnomaly", func() map[string]any {
			return map[string]any{
				"reader": map[string]any{"datasourceURL": "https://u:" + esSentinel + "@metrics.example.com", "samplingPeriod": "1m"},
				"writer": map[string]any{"datasourceURL": "https://metrics.example.com"},
			}
		}},
		{"vm-estimator", &components.VMEstimatorHandler{}, "operator.victoriametrics.com/v1", "VMEstimator", func() map[string]any {
			return map[string]any{"storage": map[string]any{"extraArgs": map[string]any{"remoteWrite.url": "https://u:" + esSentinel + "@metrics.example.com"}}}
		}},
		{"vm-single", &components.VMSingleHandler{}, "operator.victoriametrics.com/v1beta1", "VMSingle", func() map[string]any {
			return map[string]any{"license": map[string]any{"key": esSentinel}}
		}},
		{"alertmanager", &components.AlertmanagerHandler{}, "monitoring.coreos.com/v1", "Alertmanager", func() map[string]any {
			return map[string]any{"containers": []any{map[string]any{"name": "alertmanager", "readinessProbe": phHeader("Authorization")}}}
		}},
		{"cnpg-pooler", &components.CnpgPoolerHandler{}, "postgresql.cnpg.io/v1", "Pooler", func() map[string]any {
			spec := minimalPooler()
			spec["template"] = poolerTemplate("containers", map[string]any{"name": "pgbouncer", "readinessProbe": phHeader("Authorization")})
			return spec
		}},
	}
}

// rawRoute builds an object through one of the two components that carry raw
// objects: passthrough, or a manifests source written inline.
type rawRoute struct {
	name   string
	prefix string
	build  func(t *testing.T, object map[string]any, policy oam.EnvironmentPolicy) ([]client.Object, error)
}

var rawRoutes = []rawRoute{
	{"passthrough", "passthrough", func(_ *testing.T, object map[string]any, policy oam.EnvironmentPolicy) ([]client.Object, error) {
		return ptTransform(object, policy)
	}},
	{"manifests", "manifest source", func(t *testing.T, object map[string]any, policy oam.EnvironmentPolicy) ([]client.Object, error) {
		t.Helper()
		doc, err := yaml.Marshal(object)
		if err != nil {
			t.Fatalf("encoding the test object: %v", err)
		}
		return mfTransform("manifests", mfInline(string(doc)), policy)
	}},
}

// rawClusterScoped says whether the test kind is cluster-scoped: of the kinds
// here, exactly those whose name starts with Cluster.
func rawClusterScoped(kind string) bool { return strings.HasPrefix(kind, "Cluster") }

// rawObject is the object of the given group, version and kind named thing,
// in namespace demo unless the kind is cluster-scoped, with spec.
func rawObject(apiVersion, kind string, spec map[string]any) map[string]any {
	metadata := map[string]any{"name": "thing"}
	if !rawClusterScoped(kind) {
		metadata["namespace"] = "demo"
	}
	return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": metadata, "spec": spec}
}

// rawRef is how a refusal names the object rawObject builds of kind.
func rawRef(kind string) string {
	if rawClusterScoped(kind) {
		return kind + ` "thing"`
	}
	return kind + ` "demo/thing"`
}

// rawWantBuilt fails unless the build succeeded with one object.
func rawWantBuilt(t *testing.T, objs []client.Object, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("the build failed: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("built %d objects, want 1", len(objs))
	}
}

// policyRefusalText is the text of the refusal by the policy err carries.
func policyRefusalText(t *testing.T, err error) string {
	t.Helper()
	var r *oam.PolicyRefusal
	if !errors.As(err, &r) {
		t.Fatalf("error carries no refusal by the policy: %v", err)
	}
	return r.Message
}

// rawSecretNoKind are the registered components whose schema declares
// explicit-secret and that project no single kind a raw object can be, so they
// have no row, each with the reason.
var rawSecretNoKind = map[string]string{
	"manifests":    "carries raw objects: the route this check runs on",
	"passthrough":  "carries a raw object: the route this check runs on",
	"helmtemplate": "secretValues is a property of the component, written into no object of a kind of its own",
	// The workload and pod kinds: a raw object of one has its pod spec's
	// credential headers held already, by the check both routes run first.
	"cronjob":               rawHeldByExplicitSecretObject,
	"daemonset":             rawHeldByExplicitSecretObject,
	"deployment":            rawHeldByExplicitSecretObject,
	"job":                   rawHeldByExplicitSecretObject,
	"pod":                   rawHeldByExplicitSecretObject,
	"podtemplate":           rawHeldByExplicitSecretObject,
	"replicaset":            rawHeldByExplicitSecretObject,
	"replicationcontroller": rawHeldByExplicitSecretObject,
	"role-deployment":       rawHeldByExplicitSecretObject,
	"statefulset":           rawHeldByExplicitSecretObject,
}

// rawHeldByExplicitSecretObject is the reason a workload or pod kind has no row.
const rawHeldByExplicitSecretObject = "held by enforceExplicitSecretObject (go-kure/launcher#1860)"

// TestRawExplicitSecretChecks_CoverEveryTypedKind: every component handler the
// registry lists whose published bounds declare explicit-secret has a row (a
// lowering rule, helm among them, projects no kind of its own), or is in
// rawSecretNoKind; every row names such a component, once; and every row is a
// case of TestRawObjects_TypedExplicitSecretCheck. A typed kind that gains an
// explicit-secret check fails here until its row is added.
func TestRawExplicitSecretChecks_CoverEveryTypedKind(t *testing.T) {
	declares := map[string]bool{}
	var walk func(typ string, s oam.PropertySchema)
	walk = func(typ string, s oam.PropertySchema) {
		if slices.Contains(s.BoundedBy, oam.RefusalExplicitSecret) {
			declares[typ] = true
		}
		for _, child := range s.Properties {
			walk(typ, child)
		}
		if s.Items != nil {
			walk(typ, *s.Items)
		}
	}
	for typ, props := range oam.NewTransformer(registry.ComponentHandlers(), nil).HandlerSchemas().Components {
		for _, s := range props {
			walk(typ, s)
		}
	}

	rows := map[string]bool{}
	for _, c := range components.RawExplicitSecretComponents() {
		if rows[c] {
			t.Errorf("component %q has two rows", c)
		}
		rows[c] = true
		if !declares[c] {
			t.Errorf("row %q names a component whose schema declares no explicit-secret bound", c)
		}
	}
	for typ := range declares {
		_, excluded := rawSecretNoKind[typ]
		if !rows[typ] && !excluded {
			t.Errorf("component %q declares explicit-secret and has no row in rawExplicitSecretChecks: add one, or a reason in rawSecretNoKind", typ)
		}
		if rows[typ] && excluded {
			t.Errorf("component %q has a row and is in rawSecretNoKind", typ)
		}
	}
	for typ := range rawSecretNoKind {
		if !declares[typ] {
			t.Errorf("rawSecretNoKind lists %q, whose schema declares no explicit-secret bound", typ)
		}
	}
	cased := map[string]bool{}
	for _, c := range rawSecretCases() {
		cased[c.component] = true
	}
	for c := range rows {
		if !cased[c] {
			t.Errorf("row %q has no case in rawSecretCases", c)
		}
	}
}

// TestRawObjects_TypedExplicitSecretCheck: a raw object of a kind launcher has a
// typed component for, carried by passthrough or a manifests source, is refused
// under a policy that forbids explicit secrets where the typed component would
// refuse its spec, with the same class and the typed check's own words, naming
// the object and quoting none of the value. Under a policy that allows explicit
// secrets, or does not answer the question, or under none, it is built.
func TestRawObjects_TypedExplicitSecretCheck(t *testing.T) {
	t.Parallel()
	for _, c := range rawSecretCases() {
		for _, route := range rawRoutes {
			t.Run(c.component+"/"+route.name, func(t *testing.T) {
				_, typedErr := pvTransform(c.component, c.handler, c.spec(), esForbidding())
				rcWantClass(t, typedErr, oam.RefusalExplicitSecret)
				typed := policyRefusalText(t, typedErr)

				_, err := route.build(t, rawObject(c.apiVersion, c.kind, c.spec()), esForbidding())
				rcWantClass(t, err, oam.RefusalExplicitSecret)
				htWantViolation(t, err, route.prefix+": object "+rawRef(c.kind), typed)
				if strings.Contains(err.Error(), esSentinel) {
					t.Errorf("the refusal carries the value: %v", err)
				}

				for name, policy := range map[string]oam.EnvironmentPolicy{
					"allowing":         esPolicy{stubPolicy: &stubPolicy{}, allow: true},
					"no answer":        &stubPolicy{},
					"no policy passed": nil,
				} {
					objs, err := route.build(t, rawObject(c.apiVersion, c.kind, c.spec()), policy)
					if err != nil || len(objs) != 1 {
						t.Errorf("under the %s policy: %d objects, err %v; want the object", name, len(objs), err)
					}
				}
			})
		}
	}
}

// TestRawObjects_TypedExplicitSecretCheck_OtherVersion: an object of a typed
// kind in a version the typed decode does not read cannot be checked, so under a
// policy that forbids explicit secrets it is refused as unreadable, not passed;
// under one that allows them it is built as before.
func TestRawObjects_TypedExplicitSecretCheck_OtherVersion(t *testing.T) {
	spec := func() map[string]any {
		return withProperty(withProperty(metallbPeerOf("password", esSentinel), "peerASN", 64513), "peerAddress", "192.0.2.1")
	}
	for _, route := range rawRoutes {
		t.Run(route.name, func(t *testing.T) {
			_, err := route.build(t, rawObject("metallb.io/v1beta1", "BGPPeer", spec()), esForbidding())
			rcWantClass(t, err, oam.RefusalUnreadableObject)
			htWantViolation(t, err, route.prefix+": object "+rawRef("BGPPeer"))
			if strings.Contains(err.Error(), esSentinel) {
				t.Errorf("the refusal carries the value: %v", err)
			}
			objs, err := route.build(t, rawObject("metallb.io/v1beta1", "BGPPeer", spec()), esPolicy{stubPolicy: &stubPolicy{}, allow: true})
			rawWantBuilt(t, objs, err)
		})
	}
}

// TestRawObjects_TypedExplicitSecretCheck_Unreadable: an object of a typed kind
// whose spec does not decode into the typed component's form (a field the typed
// component does not know) is refused as unreadable under a policy that forbids
// explicit secrets, quoting none of what it holds, and built under one that
// allows them, which reads nothing. A value the kind's Go type cannot hold fails
// earlier, at the parse (TestRawObjects_TypedKindValueFailsAtTheParse).
func TestRawObjects_TypedExplicitSecretCheck_Unreadable(t *testing.T) {
	cases := []struct {
		name, apiVersion, kind string
		spec                   func() map[string]any
		value                  string
	}{
		{"an unknown field", "external-secrets.io/v1", "ClusterSecretStore", func() map[string]any {
			return withProperty(secretStoreMinimal(), "futureField", true)
		}, esSentinel},
	}
	for _, tc := range cases {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				_, err := route.build(t, rawObject(tc.apiVersion, tc.kind, tc.spec()), esForbidding())
				rcWantClass(t, err, oam.RefusalUnreadableObject)
				htWantViolation(t, err, route.prefix+": object "+rawRef(tc.kind), "spec: does not decode as the ")
				if strings.Contains(err.Error(), tc.value) {
					t.Errorf("the refusal carries the value: %v", err)
				}
				objs, err := route.build(t, rawObject(tc.apiVersion, tc.kind, tc.spec()), esPolicy{stubPolicy: &stubPolicy{}, allow: true})
				rawWantBuilt(t, objs, err)
			})
		}
	}
}

// TestRawObjects_UnknownSpecKeyIsNamed: a spec key the typed component does not
// know is refused by its path, never with a value of the object, by the
// explicit-secret check and by the check of what the operator adds
// (go-kure/launcher#1973). A key that is not a name is not written either.
func TestRawObjects_UnknownSpecKeyIsNamed(t *testing.T) {
	remoteWrite := []any{map[string]any{"url": "http://metrics.example.com/api/v1/write"}}
	for _, tc := range []struct {
		name, apiVersion, kind string
		spec                   map[string]any
		policy                 oam.EnvironmentPolicy
		want                   string
	}{
		{"explicit secrets, top level", "external-secrets.io/v1", "ClusterSecretStore",
			withProperty(secretStoreMinimal(), "futureField", esSentinel),
			esForbidding(), "(unknown field spec.futureField)"},
		{"explicit secrets, nested", "external-secrets.io/v1", "ClusterSecretStore",
			withProperty(secretStoreMinimal(), "retrySettings", map[string]any{"futureField": esSentinel}),
			esForbidding(), "(unknown field spec.retrySettings.futureField)"},
		{"explicit secrets, a key that is no name", "external-secrets.io/v1", "ClusterSecretStore",
			withProperty(secretStoreMinimal(), "https://user:"+esSentinel+"@backend.example", true),
			esForbidding(), "(unknown field spec.[a key that could not be read])"},
		// A Readable key that holds a dot is quoted in brackets, so that its dot reads as
		// part of the key and no boundary (go-kure/launcher#1974).
		{"explicit secrets, a top-level key that holds a dot", "external-secrets.io/v1", "ClusterSecretStore",
			withProperty(secretStoreMinimal(), "retrySettings.maxRetries", esSentinel),
			esForbidding(), `(unknown field spec["retrySettings.maxRetries"])`},
		{"explicit secrets, a nested key that holds a dot", "external-secrets.io/v1", "ClusterSecretStore",
			withProperty(secretStoreMinimal(), "retrySettings", map[string]any{"max.retries": esSentinel}),
			esForbidding(), `(unknown field spec.retrySettings["max.retries"])`},
		{"operator additions", "operator.victoriametrics.com/v1beta1", "VMAgent",
			map[string]any{"remoteWrite": remoteWrite, "futureField": esSentinel},
			&rawScopePolicy{}, "(unknown field spec.futureField)"},
		{"operator additions, a key that holds a dot", "operator.victoriametrics.com/v1beta1", "VMAgent",
			map[string]any{"remoteWrite": remoteWrite, "future.field": esSentinel},
			&rawScopePolicy{}, `(unknown field spec["future.field"])`},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				_, err := route.build(t, rawObject(tc.apiVersion, tc.kind, tc.spec), tc.policy)
				rcWantClass(t, err, oam.RefusalUnreadableObject)
				htWantViolation(t, err, route.prefix+": object "+rawRef(tc.kind), "spec: does not decode as the ", tc.want)
				if err != nil && strings.Contains(err.Error(), esSentinel) {
					t.Errorf("the refusal carries the value: %v", err)
				}
			})
		}
	}
}

// TestRawObjects_UnknownKeyInSelfDecodedTypeIsRefused: a GarageKey's bucketRef
// reads its own JSON, so the strict decode succeeds and drops a key bucketRef
// does not declare, while the raw object is emitted with it. The raw check
// refuses it by its path, never with its value, as the garage-key component does
// (go-kure/launcher#1975). A manifests source emits a document as written only
// where kure's parser drops a field the strict decode reports; otherwise it
// emits the Go type, which holds no such key. Both forms bucketRef declares are
// built, and so is the key under a policy that allows explicit secrets.
func TestRawObjects_UnknownKeyInSelfDecodedTypeIsRefused(t *testing.T) {
	const apiVersion, kind = "garage.rajsingh.info/v1beta1", "GarageKey"
	// spec is a GarageKey whose second grant names its bucket with ref.
	spec := func(ref any) map[string]any {
		return map[string]any{
			"clusterRef": map[string]any{"name": "garage"},
			"bucketPermissions": []any{
				map[string]any{"bucketRef": map[string]any{"name": "a"}, "read": true},
				map[string]any{"bucketRef": ref, "read": true},
			},
		}
	}
	unknown := func() map[string]any {
		return spec(map[string]any{"name": "b", "futureField": esSentinel})
	}
	const path = "(unknown field spec.bucketPermissions[1].bucketRef.futureField)"
	// object is a GarageKey with spec that every route emits as written: it
	// sets a field outside spec that the kind does not declare.
	object := func(spec map[string]any) map[string]any {
		o := rawObject(apiVersion, kind, spec)
		o["undeclared"] = true
		return o
	}
	for _, route := range rawRoutes {
		t.Run(route.name, func(t *testing.T) {
			_, err := route.build(t, object(unknown()), esForbidding())
			rcWantClass(t, err, oam.RefusalUnreadableObject)
			htWantViolation(t, err, route.prefix+": object "+rawRef(kind), "spec: does not decode as the garage-key component reads it", path)
			if err != nil && strings.Contains(err.Error(), esSentinel) {
				t.Errorf("the refusal carries the value: %v", err)
			}

			objs, err := route.build(t, object(unknown()), esPolicy{stubPolicy: &stubPolicy{}, allow: true})
			rawWantBuilt(t, objs, err)
			for name, ref := range map[string]any{
				"object": map[string]any{"name": "b", "namespace": "other"},
				"string": "b",
			} {
				t.Run(name, func(t *testing.T) {
					objs, err := route.build(t, object(spec(ref)), esForbidding())
					rawWantBuilt(t, objs, err)
				})
			}
		})
	}
	// Without the field outside spec, a manifests source emits the Go type,
	// which dropped the key at the parse: there is nothing left to refuse.
	t.Run("manifests, parsed into the Go type", func(t *testing.T) {
		objs, err := rawRoutes[1].build(t, rawObject(apiVersion, kind, unknown()), esForbidding())
		rawWantBuilt(t, objs, err)
		if len(objs) != 1 {
			return
		}
		out, err := yaml.Marshal(objs[0])
		if err != nil {
			t.Fatalf("encoding the built object: %v", err)
		}
		if strings.Contains(string(out), esSentinel) {
			t.Errorf("the built object carries the value:\n%s", out)
		}
	})
}

// TestRawObjects_SecondSpellingInSelfDecodedTypeIsRefused: bucketRef reads its
// own JSON, so the decode's own refusal of two spellings of one field does not
// look inside it, while the raw object is emitted with both. The raw check
// refuses them by their paths, never with a value (go-kure/launcher#1975).
func TestRawObjects_SecondSpellingInSelfDecodedTypeIsRefused(t *testing.T) {
	const apiVersion, kind = "garage.rajsingh.info/v1beta1", "GarageKey"
	object := func() map[string]any {
		o := rawObject(apiVersion, kind, map[string]any{
			"clusterRef": map[string]any{"name": "garage"},
			"bucketPermissions": []any{
				map[string]any{"bucketRef": map[string]any{"name": "b", "Name": esSentinel}, "read": true},
			},
		})
		// Kept as written by a manifests source too.
		o["undeclared"] = true
		return o
	}
	const paths = "(spec.bucketPermissions[0].bucketRef.name sets the same field as spec.bucketPermissions[0].bucketRef.Name)"
	for _, route := range rawRoutes {
		t.Run(route.name, func(t *testing.T) {
			_, err := route.build(t, object(), esForbidding())
			rcWantClass(t, err, oam.RefusalUnreadableObject)
			htWantViolation(t, err, route.prefix+": object "+rawRef(kind), "spec: does not decode as the garage-key component reads it", paths)
			if err != nil && strings.Contains(err.Error(), esSentinel) {
				t.Errorf("the refusal carries the value: %v", err)
			}

			objs, err := route.build(t, object(), esPolicy{stubPolicy: &stubPolicy{}, allow: true})
			rawWantBuilt(t, objs, err)

			// A value of another type fails the decode itself; the paths are
			// still named. A manifests source fails it earlier, at the parse.
			if route.name != "passthrough" {
				return
			}
			broken := object()
			broken["spec"].(map[string]any)["neverExpires"] = "yes"
			_, err = route.build(t, broken, esForbidding())
			rcWantClass(t, err, oam.RefusalUnreadableObject)
			htWantViolation(t, err, route.prefix+": object "+rawRef(kind), "spec: does not decode as the garage-key component reads it", paths)
			if err != nil && strings.Contains(err.Error(), esSentinel) {
				t.Errorf("the refusal carries the value: %v", err)
			}
		})
	}
}

// vmSecondSpellingCase is one VictoriaMetrics object whose spec holds a field
// of a type that reads its own JSON (TLSConfig, RelabelConfig, HTTPConfig).
type vmSecondSpellingCase struct {
	name      string
	component string
	kind      string
	spec      func(inner map[string]any) map[string]any
	// paths is what the refusal says of the pair, from the spec down.
	paths string
}

// vmSecondSpellingCases are the three types of go-kure/launcher#1977 on the rows
// that carry them. spec puts inner, the object of the type, where it sits.
func vmSecondSpellingCases() []vmSecondSpellingCase {
	remoteWrite := func(extra map[string]any) []any {
		w := map[string]any{"url": "https://metrics.example.com/api/v1/write"}
		for k, v := range extra {
			w[k] = v
		}
		return []any{w}
	}
	return []vmSecondSpellingCase{
		{"TLSConfig", "vm-agent", "VMAgent", func(inner map[string]any) map[string]any {
			return map[string]any{"remoteWrite": remoteWrite(map[string]any{"tlsConfig": inner})}
		}, "(spec.remoteWrite[0].tlsConfig.serverName sets the same field as spec.remoteWrite[0].tlsConfig.ServerName)"},
		{"RelabelConfig", "vm-agent", "VMAgent", func(inner map[string]any) map[string]any {
			return map[string]any{"remoteWrite": remoteWrite(nil), "inlineRelabelConfig": []any{inner}}
		}, "(spec.inlineRelabelConfig[0].action sets the same field as spec.inlineRelabelConfig[0].Action)"},
		{"HTTPConfig", "vm-alertmanager-config", "VMAlertmanagerConfig", func(inner map[string]any) map[string]any {
			return map[string]any{
				"route": map[string]any{"receiver": "r"},
				"receivers": []any{map[string]any{"name": "r", "webhook_configs": []any{
					map[string]any{"url": "https://hooks.example.com/alert", "http_config": inner},
				}}},
			}
		}, "(spec.receivers[0].webhook_configs[0].http_config.bearer_token_file sets the same field as spec.receivers[0].webhook_configs[0].http_config.Bearer_token_file)"},
	}
}

// vmSecondSpellingInner is the object of c's type that sets one field under two
// spellings, the second holding value; the same field once under its own
// spelling when value is nil.
func vmSecondSpellingInner(c vmSecondSpellingCase, value any) map[string]any {
	first, second, firstValue := "", "", any(nil)
	switch c.name {
	case "TLSConfig":
		first, second, firstValue = "serverName", "ServerName", "a"
	case "RelabelConfig":
		first, second, firstValue = "action", "Action", "drop"
	default:
		first, second, firstValue = "bearer_token_file", "Bearer_token_file", "a"
	}
	inner := map[string]any{first: firstValue}
	if value != nil {
		inner[second] = value
	}
	return inner
}

// TestRawObjects_SecondSpellingInSelfDecodingTypesIsRefused: TLSConfig,
// RelabelConfig and HTTPConfig read their own JSON and match field names
// ignoring case, so the strict decode does not look inside them and the raw
// object is emitted with both spellings. The raw check holds them to the same
// comparison the typed component makes, and refuses by the paths, never with a
// value (go-kure/launcher#1977).
func TestRawObjects_SecondSpellingInSelfDecodingTypesIsRefused(t *testing.T) {
	const apiVersion = "operator.victoriametrics.com/v1beta1"
	for _, c := range vmSecondSpellingCases() {
		object := func(inner map[string]any) map[string]any {
			o := rawObject(apiVersion, c.kind, c.spec(inner))
			// Kept as written by a manifests source too.
			o["undeclared"] = true
			return o
		}
		for _, route := range rawRoutes {
			t.Run(c.name+"/"+route.name, func(t *testing.T) {
				_, err := route.build(t, object(vmSecondSpellingInner(c, esSentinel)), esForbidding())
				rcWantClass(t, err, oam.RefusalUnreadableObject)
				htWantViolation(t, err, route.prefix+": object "+rawRef(c.kind), "spec: does not decode as the "+c.component+" component reads it", c.paths)
				if err != nil && strings.Contains(err.Error(), esSentinel) {
					t.Errorf("the refusal carries the value: %v", err)
				}

				objs, err := route.build(t, object(vmSecondSpellingInner(c, esSentinel)), esPolicy{stubPolicy: &stubPolicy{}, allow: true})
				rawWantBuilt(t, objs, err)

				// One spelling builds, and so does a null beside a set one: the
				// package reads a null as absent.
				objs, err = route.build(t, object(vmSecondSpellingInner(c, nil)), esForbidding())
				rawWantBuilt(t, objs, err)
				withNull := vmSecondSpellingInner(c, nil)
				for k := range vmSecondSpellingInner(c, esSentinel) {
					if _, set := withNull[k]; !set {
						withNull[k] = nil
					}
				}
				objs, err = route.build(t, object(withNull), esForbidding())
				rawWantBuilt(t, objs, err)
			})
		}
	}
}

// TestRawObjects_SecondSpellingBelowAMapEntry_WritesTheKeyAsAPath: the refusal
// of two spellings below an entry of a map (an HTTPConfig's http_headers) writes
// the entry's key as every printed path does (go-kure/launcher#1878,
// go-kure/launcher#1974). A key that is not Readable is a URL with a password in
// this case, and is never written; a Readable key that holds a dot is quoted in
// brackets, so that its dot is not read as a field boundary; a plain key is
// written as it is. The pair is found by the comparison of the authored object
// with what the decode kept (compareCarriedIn), because HTTPConfig reads its own
// JSON, so the raw check reaches it through that path and no other.
func TestRawObjects_SecondSpellingBelowAMapEntry_WritesTheKeyAsAPath(t *testing.T) {
	const apiVersion = "operator.victoriametrics.com/v1beta1"
	const entrySentinel = "entry-sentinel-1974"
	const unread = "[a key that could not be read]"
	var httpConfig vmSecondSpellingCase
	for _, c := range vmSecondSpellingCases() {
		if c.name == "HTTPConfig" {
			httpConfig = c
		}
	}
	const headers = "(spec.receivers[0].webhook_configs[0].http_config.http_headers"
	for _, tc := range []struct {
		name, key, segment string
	}{
		{"a key that is no name", "https://u:" + entrySentinel + "@h", "." + unread},
		{"a name that holds a dot", "x-y.z", `["x-y.z"]`},
		{"a plain name", "x-y", ".x-y"},
	} {
		want := headers + tc.segment + ".values sets the same field as spec.receivers[0].webhook_configs[0].http_config.http_headers" + tc.segment + ".Values)"
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				inner := map[string]any{"http_headers": map[string]any{
					tc.key: map[string]any{"values": []any{"a"}, "Values": []any{"b"}},
				}}
				o := rawObject(apiVersion, httpConfig.kind, httpConfig.spec(inner))
				o["undeclared"] = true
				_, err := route.build(t, o, esForbidding())
				rcWantClass(t, err, oam.RefusalUnreadableObject)
				htWantViolation(t, err, route.prefix+": object "+rawRef(httpConfig.kind), "spec: does not decode as the "+httpConfig.component+" component reads it", want)
				if err != nil && strings.Contains(err.Error(), entrySentinel) {
					t.Errorf("the refusal writes the key: %v", err)
				}
			})
		}
	}
}

// TestRawObjects_HeaderValueRefusalWritesTheHeaderNameAsAPath: the refusal of a
// header value that is a URL with a password, in a raw VMAlertmanagerConfig,
// writes the header's name as every path does: a name that is not Readable is
// never written, a Readable one that holds a dot is quoted in brackets, a plain
// one is written as it is (go-kure/launcher#1878, go-kure/launcher#1974). This
// is the typed component's own refusal, reached by the raw check's enforce.
func TestRawObjects_HeaderValueRefusalWritesTheHeaderNameAsAPath(t *testing.T) {
	const apiVersion = "operator.victoriametrics.com/v1beta1"
	const unread = "[a key that could not be read]"
	var httpConfig vmSecondSpellingCase
	for _, c := range vmSecondSpellingCases() {
		if c.name == "HTTPConfig" {
			httpConfig = c
		}
	}
	for _, tc := range []struct {
		name, header, segment string
	}{
		{"a name that is not Readable", "X private", "." + unread},
		{"a name that holds a dot", "X.Forward", `["X.Forward"]`},
		{"a plain name", "X-Forward", ".X-Forward"},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				inner := map[string]any{"http_headers": map[string]any{
					tc.header: map[string]any{"values": []any{"http://user:" + esSentinel + "@vm.example:8428"}},
				}}
				o := rawObject(apiVersion, httpConfig.kind, httpConfig.spec(inner))
				o["undeclared"] = true
				_, err := route.build(t, o, esForbidding())
				rcWantClass(t, err, oam.RefusalExplicitSecret)
				htWantViolation(t, err, route.prefix+": object "+rawRef(httpConfig.kind), "http_headers"+tc.segment+".values[0]")
				if err != nil && (strings.Contains(err.Error(), esSentinel) || strings.Contains(err.Error(), "X private")) {
					t.Errorf("the refusal writes what it must not: %v", err)
				}
			})
		}
	}
}

// TestRawObjects_VMRefusalsWriteNoUnreadableKey: the refusals of vm_common.go
// that name a map key or a header name the author wrote (a Jira custom field, an
// HTTP client header, a tracing header, the key of a map of strings) are the
// typed component's own, reached by the raw check's enforce. They never write a
// key that is not Readable, and write a Readable one in the form of its label
// (go-kure/launcher#1878, go-kure/launcher#1982). The rows are the ones the typed
// component is held to (components.VMKeyRows).
func TestRawObjects_VMRefusalsWriteNoUnreadableKey(t *testing.T) {
	const apiVersion = "operator.victoriametrics.com/v1beta1"
	for _, row := range components.VMKeyRows() {
		for _, route := range rawRoutes {
			t.Run(row.Name+"/"+route.name, func(t *testing.T) {
				_, err := route.build(t, rawObject(apiVersion, row.Kind, row.Spec), esForbidding())
				rcWantClass(t, err, oam.RefusalExplicitSecret)
				htWantViolation(t, err, route.prefix+": object "+rawRef(row.Kind), row.Want)
				for _, absent := range row.Absent {
					if strings.Contains(err.Error(), absent) {
						t.Errorf("the refusal holds %q: %v", absent, err)
					}
				}
			})
		}
	}
}

// TestRawObjects_SecondSpellingControls_Build: what the comparison must leave
// alone. RelabelConfig declares source_labels and sourceLabels as two fields, and
// an authored zero in an omitempty field is no pair: the typed kind's own
// defaulted-zero list is not this check's (go-kure/launcher#1977).
func TestRawObjects_SecondSpellingControls_Build(t *testing.T) {
	const apiVersion = "operator.victoriametrics.com/v1beta1"
	cases := vmSecondSpellingCases()
	byName := map[string]vmSecondSpellingCase{}
	for _, c := range cases {
		byName[c.name] = c
	}
	controls := []struct {
		name  string
		typ   string
		inner map[string]any
	}{
		{"two declared fields of RelabelConfig", "RelabelConfig", map[string]any{"action": "drop", "source_labels": []any{"a"}, "sourceLabels": []any{"b"}}},
		{"TLSConfig insecureSkipVerify false", "TLSConfig", map[string]any{"serverName": "a", "insecureSkipVerify": false}},
		{"TLSConfig caFile empty", "TLSConfig", map[string]any{"serverName": "a", "caFile": ""}},
		{"RelabelConfig modulus 0", "RelabelConfig", map[string]any{"action": "drop", "modulus": 0}},
		{"HTTPConfig bearer_token_file empty", "HTTPConfig", map[string]any{"bearer_token_file": ""}},
	}
	for _, ctl := range controls {
		c := byName[ctl.typ]
		for _, route := range rawRoutes {
			t.Run(ctl.name+"/"+route.name, func(t *testing.T) {
				o := rawObject(apiVersion, c.kind, c.spec(ctl.inner))
				o["undeclared"] = true
				objs, err := route.build(t, o, esForbidding())
				rawWantBuilt(t, objs, err)
			})
		}
	}
}

// TestRawObjects_TypedKindValueFailsAtTheParse: a VictoriaMetrics operator
// object is decoded into its Go type, which kure's scheme registers, so a value
// the type cannot hold is refused under any policy, one that allows explicit
// secrets included. The refusal is the parse's, but for passthrough under a
// policy that forbids explicit secrets, whose own check of the object runs first
// and quotes no value.
func TestRawObjects_TypedKindValueFailsAtTheParse(t *testing.T) {
	object := func() map[string]any {
		return rawObject("operator.victoriametrics.com/v1beta1", "VMSingle", map[string]any{"replicaCount": 98765432109876})
	}
	for _, route := range rawRoutes {
		for name, policy := range map[string]oam.EnvironmentPolicy{"forbidding": esForbidding(), "allowing": esPolicy{stubPolicy: &stubPolicy{}, allow: true}} {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				_, err := route.build(t, object(), policy)
				if route.name == "passthrough" && name == "forbidding" {
					rcWantClass(t, err, oam.RefusalUnreadableObject)
					if strings.Contains(err.Error(), "98765432109876") {
						t.Errorf("the refusal carries the value: %v", err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "cannot unmarshal number") {
					t.Errorf("err = %v, want the parse refusing the number", err)
				}
			})
		}
	}
}

// TestRawObjects_VMAuthAuthorizationMatches (go-kure/launcher#1881): a raw VMAuth
// is held to the same reading as the typed component. A header element that
// names Authorization only after "^^" holds no credential and is built; a match
// on the Authorization header or a query parameter of that name is refused
// whatever its type (a pattern may hold the credential), without quoting it.
func TestRawObjects_VMAuthAuthorizationMatches(t *testing.T) {
	rule := func(list, typ, value string) map[string]any {
		entry := map[string]any{"name": "Authorization", "value": value}
		if typ != "" {
			entry["type"] = typ
		}
		return map[string]any{"httpRoute": map[string]any{"extraRules": []any{
			map[string]any{"matches": []any{map[string]any{list: []any{entry}}}}}}}
	}
	literal := "Bearer " + esSentinel
	for _, tc := range []struct {
		name    string
		spec    map[string]any
		refused bool
	}{
		{"a regex header match", rule("headers", "RegularExpression", "^Bearer .+"), true},
		{"a regex query match", rule("queryParams", "RegularExpression", "^[a-z]{8}$"), true},
		{"a header element that names it after the list separator", map[string]any{"headers": []any{"X-Note: ^^Authorization:"}}, false},
		{"an Exact header match", rule("headers", "Exact", literal), true},
		{"an Exact query match", rule("queryParams", "", literal), true},
		{"a regex header match that is a plain literal", rule("headers", "RegularExpression", literal), true},
		{"a regex header match that is an anchored literal", rule("headers", "RegularExpression", "^"+literal+"$"), true},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				objs, err := route.build(t, rawObject("operator.victoriametrics.com/v1beta1", "VMAuth", tc.spec), esForbidding())
				if !tc.refused {
					rawWantBuilt(t, objs, err)
					return
				}
				rcWantClass(t, err, oam.RefusalExplicitSecret)
				htWantViolation(t, err, route.prefix+": object "+rawRef("VMAuth"))
				if strings.Contains(err.Error(), esSentinel) {
					t.Errorf("the refusal carries the value: %v", err)
				}
			})
		}
	}
}

// TestRawObjects_TypedExplicitSecretCheck_GoMapSpec: a passthrough object built
// in Go may hold its spec in another map type than a decoded document does. It
// is read in its JSON form, as it is emitted: one with no credential is built
// under a policy that forbids explicit secrets, and one with a credential is
// refused as the decoded form is.
func TestRawObjects_TypedExplicitSecretCheck_GoMapSpec(t *testing.T) {
	object := func(spec map[string]string) map[string]any {
		return map[string]any{
			"apiVersion": "notification.toolkit.fluxcd.io/v1", "kind": "Provider",
			"metadata": map[string]any{"name": "thing", "namespace": "demo"}, "spec": spec,
		}
	}
	objs, err := ptTransform(object(map[string]string{"type": "generic"}), esForbidding())
	rawWantBuilt(t, objs, err)

	_, err = ptTransform(object(map[string]string{"type": "generic", "address": "https://hooks.example/" + esSentinel}), esForbidding())
	rcWantClass(t, err, oam.RefusalExplicitSecret)
}

// TestRawObjects_TypedExplicitSecretCheck_Passes: what the check does not
// refuse is built. A typed kind holding no credential passes under a policy that
// forbids explicit secrets and restricts the rest too: the typed check runs only
// for explicit secrets, so the other classes it holds a typed component to (here
// the image a Prometheus leaves to its operator under a registry allowlist) are
// not asked of the raw object. A refusal of another class the typed check makes
// (the workload an ExternalSecret would write) is not this check's either. A
// kind with no typed check (an Alertmanager, a custom resource) passes as before.
func TestRawObjects_TypedExplicitSecretCheck_Passes(t *testing.T) {
	strict := esPolicy{stubPolicy: ptStrictPolicy()}
	cases := []struct {
		name   string
		object map[string]any
		policy oam.EnvironmentPolicy
	}{
		{"a store with no credential", rawObject("external-secrets.io/v1", "SecretStore", secretStoreMinimal()), esForbidding()},
		{"a Prometheus with no credential under a strict policy", rawObject("monitoring.coreos.com/v1", "Prometheus", map[string]any{"replicas": 1}), strict},
		{"an ExternalSecret writing a Deployment", rawObject("external-secrets.io/v1", "ExternalSecret", map[string]any{
			"target": map[string]any{"manifest": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment"}},
		}), esForbidding()},
		{"an Alertmanager", rawObject("monitoring.coreos.com/v1", "Alertmanager", map[string]any{"replicas": 1}), esForbidding()},
		{"a custom resource holding a password", rawObject("example.com/v1", "Widget", map[string]any{"password": esSentinel}), esForbidding()},
	}
	for _, tc := range cases {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				objs, err := route.build(t, tc.object, tc.policy)
				rawWantBuilt(t, objs, err)
			})
		}
	}
}

// TestRawObjects_FreeTextCredentials (go-kure/launcher#1877): a raw object of a
// VictoriaMetrics kind with a credential in a free-text channel (a flag or an
// OAuth2 parameter named for one, a URL with a password in an environment
// value, a vmauth query argument named for one) is refused as the typed
// component refuses it, under a policy that forbids explicit secrets, quoting
// none of the value; it is built under one that allows them.
func TestRawObjects_FreeTextCredentials(t *testing.T) {
	const v1beta1, v1 = "operator.victoriametrics.com/v1beta1", "operator.victoriametrics.com/v1"
	proxy := []any{map[string]any{"name": "HTTPS_PROXY", "value": "https://user:" + esSentinel + "@proxy.example:3128"}}
	sidecar := []any{map[string]any{"name": "side", "image": "registry.example/side:v1", "env": proxy}}
	target := func(extra map[string]any) map[string]any {
		ref := map[string]any{"static": map[string]any{"url": "http://vm.example:8428"}, "paths": []any{"/select/.*"}}
		for k, v := range extra {
			ref[k] = v
		}
		return map[string]any{"defaultTargetRefs": []any{ref}}
	}
	for _, tc := range []struct {
		name, apiVersion, kind string
		spec                   map[string]any
	}{
		{"a flag", v1beta1, "VMSingle", map[string]any{"extraArgs": map[string]any{"httpAuth.password": esSentinel}}},
		{"a reloader flag", v1beta1, "VMSingle", map[string]any{"configReloaderExtraArgs": map[string]any{"reload-url-auth-key": esSentinel}}},
		{"an environment value", v1beta1, "VMSingle", map[string]any{"extraEnvs": proxy}},
		{"a container's environment value", v1beta1, "VMSingle", map[string]any{"containers": sidecar}},
		{"an init container's environment value", v1beta1, "VMSingle", map[string]any{"initContainers": sidecar}},
		{"an OAuth2 parameter", v1beta1, "VMAgent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "https://metrics.example.com/api/v1/write", "oauth2": map[string]any{
				"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"client_secret": esSentinel}}}}}},
		{"an OAuth2 parameter of an operator/v1 agent", v1, "VLAgent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "https://logs.example.com/insert", "oauth2": map[string]any{"tokenURL": "https://idp.example/token", "clientIDFile": "/id",
				"endpointParams": map[string]any{"password": esSentinel}}}}}},
		{"a source query argument", v1beta1, "VMAuth", target(map[string]any{"src_query_args": []any{"authKey=" + esSentinel}})},
		{"a query argument vmauth adds", v1beta1, "VMAuth", target(map[string]any{
			"query_args": []any{map[string]any{"name": "api_key", "values": []any{esSentinel}}}})},
		{"a flag whose name cannot be read", v1beta1, "VMSingle", map[string]any{"extraArgs": map[string]any{"httpAuth.pass%77ord": esSentinel}}},
		{"an OAuth2 parameter whose name cannot be read", v1beta1, "VMAgent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "https://metrics.example.com/api/v1/write", "oauth2": map[string]any{
				"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"client%5Fsecret": esSentinel}}}}}},
		{"a query argument whose name cannot be read", v1beta1, "VMAuth", target(map[string]any{"src_query_args": []any{"api%5Fkey=" + esSentinel}})},
		{"a query argument vmauth adds whose name cannot be read", v1beta1, "VMAuth", target(map[string]any{
			"query_args": []any{map[string]any{"name": "%74oken", "values": []any{esSentinel}}}})},
		{"a URL flag whose name cannot be read", v1beta1, "VMSingle", map[string]any{"extraArgs": map[string]any{
			"api%5Fkey": "https://user:" + esSentinel + "@proxy.example:3128"}}},
		{"a credential URL in a source query argument", v1beta1, "VMAuth", target(map[string]any{
			"src_query_args": []any{"db=https://user:" + esSentinel + "@proxy.example:3128"}})},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				_, err := route.build(t, rawObject(tc.apiVersion, tc.kind, tc.spec), esForbidding())
				rcWantClass(t, err, oam.RefusalExplicitSecret)
				if strings.Contains(err.Error(), esSentinel) || strings.Contains(err.Error(), "%") {
					t.Errorf("the refusal carries the value or a name that could not be read: %v", err)
				}
				objs, err := route.build(t, rawObject(tc.apiVersion, tc.kind, tc.spec), esPolicy{stubPolicy: &stubPolicy{}, allow: true})
				rawWantBuilt(t, objs, err)
			})
		}
	}
	// Ordinary values of the same channels are built under the forbidding policy:
	// the forms that name a file or a Secret, an empty value, a name the list does
	// not hold, a URL with no password and a bare token in an environment value.
	plainEnv := []any{map[string]any{"name": "HTTPS_PROXY", "value": "https://proxy.example:3128"},
		map[string]any{"name": "API_TOKEN", "value": "plain-text"},
		map[string]any{"name": "PASSWORD", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "s", "key": "p"}}}}
	plainSide := []any{map[string]any{"name": "side", "image": "registry.example/side:v1", "env": plainEnv}}
	for _, tc := range []struct {
		name, apiVersion, kind string
		spec                   map[string]any
	}{
		{"flags", v1beta1, "VMSingle", map[string]any{
			"extraArgs":               map[string]any{"loggerFormat": "json", "httpAuth.passwordFile": "/etc/vm/secrets/p/password", "httpAuth.password": ""},
			"configReloaderExtraArgs": map[string]any{"log.level": "info", "reload-url-auth-keyFile": "/etc/vm/secrets/r/key"}}},
		{"environments", v1beta1, "VMSingle", map[string]any{"extraEnvs": plainEnv, "containers": plainSide, "initContainers": plainSide}},
		{"OAuth2 parameters", v1beta1, "VMAgent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "https://metrics.example.com/api/v1/write", "oauth2": map[string]any{
				"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"audience": "vm", "scope": "read"}}}}}},
		{"OAuth2 parameters of an operator/v1 agent", v1, "VLAgent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "https://logs.example.com/insert", "oauth2": map[string]any{"tokenURL": "https://idp.example/token", "clientIDFile": "/id",
				"endpointParams": map[string]any{"audience": "vl", "password": ""}}}}}},
		{"query arguments", v1beta1, "VMAuth", target(map[string]any{"src_query_args": []any{"db=prod", "authKey="},
			"query_args": []any{map[string]any{"name": "extra_label", "values": []any{"team=a"}}}})},
	} {
		for _, route := range rawRoutes {
			t.Run("plain "+tc.name+"/"+route.name, func(t *testing.T) {
				objs, err := route.build(t, rawObject(tc.apiVersion, tc.kind, tc.spec), esForbidding())
				rawWantBuilt(t, objs, err)
			})
		}
	}
}
