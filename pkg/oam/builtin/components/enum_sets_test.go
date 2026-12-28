package components_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	garagev1beta1 "github.com/rajsinghtech/garage-operator/api/v1beta1"
	"golang.org/x/tools/go/packages"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The tests below hold every property of a component kind whose Kubernetes type
// is a fixed set to declaring it as `enum` (go-kure/launcher#1945). An enum value
// is one the API server's validation accepts for that field: the
// +kubebuilder:validation:Enum marker of the field, else of its type, else the
// string constants of its type. A Gateway API field with an experimental
// channel marker takes that one: the kinds are held to the experimental CRDs.
// The validation code itself is in
// k8s.io/kubernetes, which launcher does not link, so a difference between the
// constants and the validation is written down in enumOverrides.

// enumOtherKindTypes names the Kubernetes types of the component kinds that
// coreKindSchemas and cnpgKindSchemas do not hold.
var enumOtherKindTypes = map[string][]reflect.Type{
	"bucket":                {reflect.TypeFor[sourcev1.BucketSpec]()},
	"cnpg-cluster":          {reflect.TypeFor[cnpgv1.ClusterSpec]()},
	"configmap":             {reflect.TypeFor[corev1.ConfigMap]()},
	"fluxcd-kustomization":  {reflect.TypeFor[kustv1.KustomizationSpec]()},
	"garage-bucket":         {reflect.TypeFor[garagev1beta1.GarageBucketSpec]()},
	"garage-key":            {reflect.TypeFor[garagev1beta1.GarageKeySpec]()},
	"gitrepository":         {reflect.TypeFor[sourcev1.GitRepositorySpec]()},
	"helmchart":             {reflect.TypeFor[sourcev1.HelmChartSpec]()},
	"helmrelease":           {reflect.TypeFor[helmv2.HelmReleaseSpec]()},
	"helmrepository":        {reflect.TypeFor[sourcev1.HelmRepositorySpec]()},
	"ocirepository":         {reflect.TypeFor[sourcev1.OCIRepositorySpec]()},
	"persistentvolumeclaim": {reflect.TypeFor[corev1.PersistentVolumeClaimSpec]()},
	"role-deployment":       {reflect.TypeFor[appsv1.DeploymentSpec](), reflect.TypeFor[corev1.PodSpec](), reflect.TypeFor[corev1.Container]()},
	"secret":                {reflect.TypeFor[corev1.Secret]()},
	"service":               {reflect.TypeFor[corev1.ServiceSpec]()},
	"serviceaccount":        {reflect.TypeFor[corev1.ServiceAccount]()},
}

// enumNoKindType names the component kinds that project no Kubernetes type:
// their properties are whole objects, or launcher's own.
var enumNoKindType = []string{"crd", "helmtemplate", "manifests", "passthrough"}

// enumOpenSets names the types that have constants and accept other values too.
var enumOpenSets = map[string]string{
	"k8s.io/api/core/v1.SecretType":                "any string is a Secret type",
	"k8s.io/api/core/v1.FinalizerName":             "a finalizer is any domain-qualified name",
	"k8s.io/api/core/v1.PodConditionType":          "a readiness gate names a condition of the author's own",
	"sigs.k8s.io/gateway-api/apis/v1.ProtocolType": "a listener protocol may be a domain-prefixed name",
	"k8s.io/api/core/v1.StorageMedium":             "HugePages-<size> is a prefix, completed by the page size",

	"sigs.k8s.io/gateway-api/apis/v1.AddressType":                   "a Gateway address type may be a domain-prefixed name",
	"sigs.k8s.io/gateway-api/apis/v1.GatewayAddressRoutabilityType": "a routability may be a domain-prefixed name",
	"sigs.k8s.io/gateway-api/apis/v1.WellKnownCACertificatesType":   "a set of CA certificates may be a domain-prefixed name",
	"k8s.io/api/core/v1.LimitType":                                  "a limit type may be a fully qualified name",
	"k8s.io/api/core/v1.ResourceName":                               "a resource name may be a domain-prefixed extended resource",
}

// enumMemberNeedsMore lists the published values the build refuses in the
// document the test writes them into, keyed by the end of
// "<component>.<path>=<value>", each with what the value needs beside it.
var enumMemberNeedsMore = map[string]string{
	"dnsPolicy=None": "dnsConfig.nameservers",
	"volumeMounts[].mountPropagation=Bidirectional":                        "a privileged container",
	"volumeMounts[].recursiveReadOnly=IfPossible":                          "readOnly: true",
	"volumeMounts[].recursiveReadOnly=Enabled":                             "readOnly: true",
	"matchExpressions[].operator=Exists":                                   "no values",
	"matchExpressions[].operator=DoesNotExist":                             "no values",
	"cilium-bgpadvertisement.advertisements[].advertisementType=Service":   "service",
	"cilium-bgpadvertisement.advertisements[].advertisementType=Interface": "interface",
	"cnpg-databaserole.password.mode=secret":                               "password.secret",
	"fluxcd-receiver.resources[].kind=Kustomization":                       "apiVersion",
	"fluxcd-receiver.resources[].kind=HelmRelease":                         "apiVersion",
	"fluxcd-receiver.resources[].kind=ImagePolicy":                         "apiVersion",
	"fluxcd-receiver.resources[].kind=ImageUpdateAutomation":               "apiVersion",
	"fluxcd-receiver.resources[].kind=ExternalArtifact":                    "apiVersion",
	"helmrepository.type=oci":                                              "an oci:// url",
	"helmtemplate.source.kind=OCIRepository":                               "an oci:// url",
	"mutatingadmissionpolicy.mutations[].patchType=JSONPatch":              "jsonPatch",
	"role-deployment.tolerations[].operator=Equal":                         "a key",
	"role-deployment.tolerations[].operator=Lt":                            "a key",
	"role-deployment.tolerations[].operator=Gt":                            "a key",
	"service.type=ExternalName":                                            "externalName",
}

// enumMemberException returns the entry of enumMemberNeedsMore that key, a
// "<component>.<path>=<value>", ends with.
func enumMemberException(key string) (string, bool) {
	for end := range enumMemberNeedsMore {
		if key == end || strings.HasSuffix(key, "."+end) {
			return end, true
		}
	}
	return "", false
}

// enumOpenFields lists, per "<component>.<path>", a field whose type has a fixed
// set and that publishes none: its CRD puts no set on it
// (TestCRDSchemas_SetsTakeWhatTheCRDTakes holds that), or the reason stands
// beside the entry.
var enumOpenFields = map[string]bool{
	"imageupdateautomation.policySelector.matchExpressions[].operator":                      true,
	"resourcesetinputprovider.selectors[].matchExpressions[].operator":                      true,
	"resourcesetinputprovider.selectors[].namespaceSelector.matchExpressions[].operator":    true,
	"gateway.allowedListeners.namespaces.selector.matchExpressions[].operator":              true,
	"gateway.listeners[].allowedRoutes.namespaces.selector.matchExpressions[].operator":     true,
	"listenerset.listeners[].allowedRoutes.namespaces.selector.matchExpressions[].operator": true,

	"cilium-nodeconfig.nodeSelector.matchExpressions[].operator":                               true,
	"metallb-bgpadvertisement.ipAddressPoolSelectors[].matchExpressions[].operator":            true,
	"metallb-bgpadvertisement.nodeSelectors[].matchExpressions[].operator":                     true,
	"metallb-bgpadvertisement.serviceSelectors[].matchExpressions[].operator":                  true,
	"metallb-bgppeer.nodeSelectors[].matchExpressions[].operator":                              true,
	"metallb-ipaddresspool.serviceAllocation.namespaceSelectors[].matchExpressions[].operator": true,
	"metallb-ipaddresspool.serviceAllocation.serviceSelectors[].matchExpressions[].operator":   true,
	"metallb-l2advertisement.ipAddressPoolSelectors[].matchExpressions[].operator":             true,
	"metallb-l2advertisement.nodeSelectors[].matchExpressions[].operator":                      true,
	"metallb-l2advertisement.preferredNodeSelectors[].preference.matchExpressions[].operator":  true,
	"metallb-l2advertisement.serviceSelectors[].matchExpressions[].operator":                   true,

	// Not published: the operator passes it to Thanos at no version.
	"thanosruler.remoteWrite[].mode": true,

	// The hook parser takes HTTP or HTTPS in any letter case, which a fixed set
	// would refuse, so none is published (go-kure/launcher#2069).
	"role-deployment.lifecycle.postStart.httpGet.scheme":                  true,
	"role-deployment.lifecycle.preStop.httpGet.scheme":                    true,
	"role-deployment.initContainers[].lifecycle.postStart.httpGet.scheme": true,
	"role-deployment.initContainers[].lifecycle.preStop.httpGet.scheme":   true,
}

// enumOpenBelow lists, per "<component>.<path>", a node at and below which every
// field takes any value: its CRD puts no set there
// (TestCRDSchemas_SetsTakeWhatTheCRDTakes holds that). The code that drops the
// sets holds the same nodes (issuerUnsetPaths), and
// TestKindEnums_OpenNodesAreTheDroppedOnes holds the two together.
var enumOpenBelow = []string{
	"clusterissuer.acme.solvers[].http01.gatewayHTTPRoute.podTemplate",
	"clusterissuer.acme.solvers[].http01.gatewayHTTPRoute.serviceType",
	"clusterissuer.acme.solvers[].http01.ingress.podTemplate",
	"clusterissuer.acme.solvers[].http01.ingress.serviceType",
	"issuer.acme.solvers[].http01.gatewayHTTPRoute.podTemplate",
	"issuer.acme.solvers[].http01.gatewayHTTPRoute.serviceType",
	"issuer.acme.solvers[].http01.ingress.podTemplate",
	"issuer.acme.solvers[].http01.ingress.serviceType",
}

// enumOverrides lists, per "<component>.<path>", a field that accepts fewer values
// than its type has constants: the values it accepts, and who refuses the others.
var enumOverrides = map[string]struct {
	accepted []string
	cite     string
}{
	"alertmanager.alertmanagerConfigFileSystemMode": {
		[]string{"DenyAll", "FromAlertmanagerConfigMatcherStrategy"},
		"the alertmanager kind refuses AllowAll (go-kure/launcher#1300)",
	},

	"cnpg-databaserole.ensure": {[]string{"present"}, "the DatabaseRole CRD refuses absent"},

	"storageclass.reclaimPolicy": {[]string{"Delete", "Retain"}, storageClassReclaim},

	"mutatingwebhookconfiguration.webhooks[].sideEffects":   {[]string{"None", "NoneOnDryRun"}, webhookSideEffects},
	"validatingwebhookconfiguration.webhooks[].sideEffects": {[]string{"None", "NoneOnDryRun"}, webhookSideEffects},
	"validatingadmissionpolicy.validations[].reason":        {[]string{"Forbidden", "Invalid", "RequestEntityTooLarge"}, validationReasons},

	// launcher's own refusal (restartRuleActions, container_fields.go).
	"role-deployment.initContainers[].restartPolicyRules[].action": {[]string{"Restart"}, "role-deployment leaves RestartAllContainers out"},
}

// enumSuffixOverrides is enumOverrides for a field every kind that publishes it
// holds alike, keyed by the end of its path.
var enumSuffixOverrides = map[string]struct {
	accepted []string
	cite     string
}{
	"resizePolicy[].resourceName": {[]string{"cpu", "memory"}, resizeCPUAndMemory},
	"matchFields[].operator":      {[]string{"In", "NotIn"}, matchFieldOperators},
}

const (
	webhookSideEffects = "kubernetes v1.37 pkg/apis/admissionregistration/validation/validation.go, requireNoSideEffects and noSideEffectClasses"
	validationReasons  = "kubernetes v1.37 pkg/apis/admissionregistration/validation/validation.go, supportedValidationPolicyReason"

	storageClassReclaim = "kubernetes v1.37 pkg/apis/storage/validation/validation.go, supportedReclaimPolicy"
	resizeCPUAndMemory  = "kubernetes v1.37 pkg/apis/core/validation/validation.go, supportedResizeResources"
	matchFieldOperators = "kubernetes v1.37 pkg/apis/core/validation/validation.go, a node field selector takes In or NotIn"
)

// enumSchemaStricter lists the enums that lack "" although the handler accepts it:
// the published schema refused "" there before the test existed.
var enumSchemaStricter = map[string]bool{
	"helmtemplate.source.kind":                                    true,
	"persistentvolumeclaim.volumeMode":                            true,
	"service.ports[].protocol":                                    true,
	"service.type":                                                true,
	"role-deployment.dnsPolicy":                                   true,
	"role-deployment.podSecurityContext.fsGroupChangePolicy":      true,
	"role-deployment.podSecurityContext.seLinuxChangePolicy":      true,
	"role-deployment.podSecurityContext.supplementalGroupsPolicy": true,
	"role-deployment.preemptionPolicy":                            true,
	"role-deployment.securityContext.procMount":                   true,
}

// enumGatedConstants answers every constant of a published set that its source
// marks with a feature gate. A gated value the API accepts with the gate on
// stays in the enum.
var enumGatedConstants = map[string]string{
	"k8s.io/api/apps/v1.RecreateStatefulSetStrategyType": "alpha behind StatefulSetRecreateStrategy; accepted with the gate on",
}

// enumOpenBelow is the list the schemas are built from, for both issuer kinds.
func TestKindEnums_OpenNodesAreTheDroppedOnes(t *testing.T) {
	var dropped []string
	for _, kind := range []string{"clusterissuer", "issuer"} {
		for _, path := range components.IssuerUnsetPaths {
			dropped = append(dropped, kind+"."+path)
		}
	}
	if got, want := slices.Sorted(slices.Values(enumOpenBelow)), slices.Sorted(slices.Values(dropped)); !slices.Equal(got, want) {
		t.Errorf("enumOpenBelow = %v, and the schemas drop the sets below %v", got, want)
	}
}

func TestKindEnums_DeclareEveryFixedSet(t *testing.T) {
	typesOf := enumKindTypes(t)
	src := newEnumSource(t)
	handlers := registry.ComponentHandlers()
	checked := 0
	used := map[string]bool{}
	for _, kind := range slices.Sorted(maps.Keys(handlers)) {
		p, ok := handlers[kind].(oam.PropertySchemaProvider)
		if !ok {
			continue
		}
		if len(typesOf[kind]) == 0 {
			if !slices.Contains(enumNoKindType, kind) {
				t.Errorf("%s: no Kubernetes type is named for it: add it to enumOtherKindTypes, or to enumNoKindType", kind)
			}
			continue
		}
		schema := p.PropertySchema()
		for _, typ := range typesOf[kind] {
			w := &enumWalk{t: t, src: src, kind: kind, used: used}
			w.object("", typ, schema, map[reflect.Type]bool{})
			checked += w.checked
			for _, defect := range w.defects {
				t.Errorf("%s: %s", kind, defect)
			}
		}
	}
	if checked < 150 {
		t.Errorf("the walk found %d fixed-set fields, want at least 150: it no longer reaches the schemas", checked)
	}
	for _, name := range slices.Sorted(maps.Keys(enumOpenSets)) {
		if !used[name] {
			t.Errorf("enumOpenSets names %s, which no published field has", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(enumOpenFields)) {
		if !used[name] {
			t.Errorf("enumOpenFields names %s, which the walk did not reach", name)
		}
	}
	for _, name := range enumOpenBelow {
		if !used[name] {
			t.Errorf("enumOpenBelow names %s, below which the walk met no fixed set", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(enumOverrides)) {
		if !used[name] {
			t.Errorf("enumOverrides names %s, which the walk did not reach", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(enumSuffixOverrides)) {
		if !used[name] {
			t.Errorf("enumSuffixOverrides names %s, which the walk did not reach", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(enumGatedConstants)) {
		if !used[name] {
			t.Errorf("enumGatedConstants names %s, which no published set holds", name)
		}
	}
}

// TestKindEnums_ASchemaOwnsItsSets holds that a set a caller writes into is its
// own, at the top level and below it: the next schema lists the same values.
func TestKindEnums_ASchemaOwnsItsSets(t *testing.T) {
	sets := func() [][]any {
		schema := registry.ComponentHandlers()["vl-single"].(oam.PropertySchemaProvider).PropertySchema()
		return [][]any{schema["dnsPolicy"].Enum, schema["volumeMounts"].Items.Properties["mountPropagation"].Enum}
	}
	for i, set := range sets() {
		want := set[0]
		set[0] = "written by the caller"
		if got := sets()[i][0]; got != want {
			t.Errorf("set %d: the next schema lists %v, want %v", i, got, want)
		}
	}
}

// The walk reports a fixed set without an enum, in an open object and in an open
// list item: the control of TestKindEnums_DeclareEveryFixedSet.
func TestKindEnums_WalkReportsAMissingEnum(t *testing.T) {
	open := oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true}
	for _, c := range []struct {
		typ    reflect.Type
		schema map[string]oam.PropertySchema
		want   string
	}{
		{
			reflect.TypeFor[appsv1.DeploymentSpec](),
			map[string]oam.PropertySchema{"strategy": open},
			"strategy.type: declares no enum, want [Recreate RollingUpdate]",
		},
		{
			reflect.TypeFor[appsv1.StatefulSetSpec](),
			map[string]oam.PropertySchema{"volumeClaimTemplates": {Type: oam.PropertyTypeArray, Items: &open}},
			"",
		},
		{
			reflect.TypeFor[certv1.CertificateSpec](),
			map[string]oam.PropertySchema{"additionalOutputFormats": {Type: oam.PropertyTypeArray, Items: &open}},
			"additionalOutputFormats[].type: declares no enum, want [CombinedPEM DER]",
		},
	} {
		w := &enumWalk{src: newEnumSource(t), kind: "control", used: map[string]bool{}}
		w.object("", c.typ, c.schema, map[reflect.Type]bool{})
		var want []string
		if c.want != "" {
			want = []string{c.want}
		}
		if !slices.Equal(w.defects, want) {
			t.Errorf("%s: defects = %q, want %q", c.typ, w.defects, want)
		}
	}
}

// An enum holds "" only where the handler accepts "" for the property, and every
// such enum holds it, so publishing a set refuses no document that built before.
// The exception is a "" the object would carry to a CRD set that lacks it: the
// schema check refuses that one, which built before and failed on the cluster
// (go-kure/launcher#2131).
func TestKindEnums_EmptyStringMatchesTheHandler(t *testing.T) {
	t.Parallel()
	handlers := registry.ComponentHandlers()
	typesOf := enumKindTypes(t)
	stricter := map[string]bool{}
	needed := map[string]bool{}
	defer func() {
		for _, end := range slices.Sorted(maps.Keys(enumMemberNeedsMore)) {
			if !needed[end] {
				t.Errorf("enumMemberNeedsMore names %s, which every kind builds by itself", end)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(enumSchemaStricter)) {
			if !stricter[name] {
				t.Errorf("enumSchemaStricter names %s, whose enum and handler agree", name)
			}
		}
	}()
	for _, kind := range slices.Sorted(maps.Keys(handlers)) {
		p, ok := handlers[kind].(oam.PropertySchemaProvider)
		if !ok {
			continue
		}
		var fields []enumField
		collectEnumFields(nil, p.PropertySchema(), &fields)
		if len(fields) == 0 {
			continue
		}
		build := func(props map[string]any) error {
			_, err := handlers[kind].ToApplicationConfig(&oam.Component{Name: "fast", Type: kind, Properties: props}, "data")
			return err
		}
		// A refusal below counts only where the same properties build without "".
		if err := build(enumBase(kind)); err != nil {
			t.Errorf("%s: its enumFixtures properties do not build: %v", kind, err)
			continue
		}
		for _, f := range fields {
			var value any = ""
			if f.list {
				value = []any{""}
			}
			base := func() map[string]any { return enumFieldBase(kind, f.path) }
			props := base()
			setAtPath(props, f.path, value)
			err := build(props)
			holds := slices.Contains(f.enum, any(""))
			name := kind + "." + strings.Join(f.path, ".")
			seen := map[any]bool{}
			for _, v := range f.enum {
				if seen[v] {
					t.Errorf("%s: the enum %q lists %q twice", name, f.enum, v)
				}
				seen[v] = true
			}
			member := f.enum[slices.IndexFunc(f.enum, func(v any) bool { return v != "" })]
			if f.list {
				member = []any{member}
			}
			listed := base()
			setAtPath(listed, f.path, member)
			// A refusal of "" says nothing where a listed value is refused too.
			// The External Secrets kinds hold every field to that.
			// The build refuses a generator in a data entry whatever it holds.
			refusedWhole := strings.Contains(name, "data[].sourceRef.generatorRef.")
			if controlErr := build(listed); controlErr != nil && slices.Contains(completedKinds, kind) && !refusedWhole {
				t.Errorf("%s: no document builds with a listed value: %v", name, controlErr)
				continue
			}
			// No value of a published set is refused by itself: where the
			// first builds, each does, or enumMemberNeedsMore says why not.
			if build(listed) == nil {
				for _, v := range f.enum {
					if v == "" || v == f.enum[slices.IndexFunc(f.enum, func(v any) bool { return v != "" })] {
						continue
					}
					value := v
					if f.list {
						value = []any{v}
					}
					alone := base()
					setAtPath(alone, f.path, value)
					key := fmt.Sprintf("%s=%v", name, v)
					memberErr := build(alone)
					if memberErr == nil {
						continue
					}
					// An exception covers a refusal that names the field or the
					// value, so that another failure of the document does not
					// pass under it.
					field := strings.TrimSuffix(f.path[len(f.path)-1], "[]")
					names := strings.Contains(memberErr.Error(), field) || strings.Contains(memberErr.Error(), fmt.Sprint(v))
					if end, excepted := enumMemberException(key); excepted && names {
						needed[end] = true
					} else {
						t.Errorf("%s: published, and refused by itself: %v", key, memberErr)
					}
				}
			}
			// Every published set of these kinds refuses a value outside it.
			if slices.Contains(completedKinds, kind) {
				var outside any = "outside-the-set"
				at := strings.ReplaceAll(strings.Join(f.path, "."), "[]", "[0]")
				if f.list {
					outside = []any{outside}
					at += "[0]"
				}
				refused := base()
				setAtPath(refused, f.path, outside)
				want := at + ": value outside-the-set not in allowed set"
				if checkErr, _ := buildDocument(kind, refused); checkErr == nil || !saysAt(checkErr.Error(), want) {
					t.Errorf("%s: the schema check of a value outside %q: %v", name, f.enum, checkErr)
				}
			}
			// Where the handler's answer depends on another property, "" is
			// accepted when one of the branches accepts it.
			if branch, ok := enumBranches[name]; ok {
				if buildErr := build(branch()); buildErr != nil {
					t.Errorf("%s: its enumBranches properties do not build: %v", name, buildErr)
				}
				branched := branch()
				setAtPath(branched, f.path, value)
				if branchErr := build(branched); branchErr == nil {
					if err == nil {
						t.Errorf("%s: its enumBranches row changes nothing: the enumFixtures properties accept \"\" too", name)
					}
					err = nil
				}
			}
			switch {
			case err == nil && !holds && crdRefuses(typesOf[kind], f.path):
				// The handler takes "", the object carries it, and the CRD's set
				// lacks it: the schema check alone refuses it.
			case err == nil && !holds && enumSchemaStricter[name]:
				stricter[name] = true
			case err == nil && !holds:
				t.Errorf("%s: the handler accepts \"\" and the enum %v lacks it", name, f.enum)
			case err != nil && holds:
				// The refusal is of "" only where a listed value builds in its
				// place: a bare nested item may lack a key the kind asks for.
				if build(listed) == nil {
					t.Errorf("%s: the enum holds \"\" and the handler refuses it: %v", name, err)
				}
			}
		}
	}
}

// enumFieldBase is the fixture the field of kind at path is written into. For an
// External Secrets or CloudNativePG kind it holds what each parent of the field
// requires, and for a secret store that one provider alone.
func enumFieldBase(kind string, path []string) map[string]any {
	if !slices.Contains(completedKinds, kind) {
		return enumBase(kind)
	}
	props := completedDocument(kind, path)
	// The build asks a Vault store for the version the API would default.
	if provider, ok := props["provider"].(map[string]any); ok {
		for _, name := range []string{"vault", "openBao"} {
			if vault, ok := provider[name].(map[string]any); ok {
				vault["version"] = "v2"
			}
		}
	}
	return props
}

// enumField is one published property with an enum: its path, "[]" after the key
// of an array whose items are walked, and whether the enum is on a list's items.
type enumField struct {
	path []string
	enum []any
	list bool
}

func collectEnumFields(prefix []string, schema map[string]oam.PropertySchema, out *[]enumField) {
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		node := schema[key]
		path := append(slices.Clone(prefix), key)
		if len(node.Enum) > 0 {
			*out = append(*out, enumField{path: path, enum: node.Enum})
		}
		collectEnumFields(path, node.Properties, out)
		if items := node.Items; items != nil {
			if len(items.Enum) > 0 {
				*out = append(*out, enumField{path: path, enum: items.Enum, list: true})
			}
			listPath := append(slices.Clone(prefix), key+"[]")
			collectEnumFields(listPath, items.Properties, out)
		}
	}
}

// setAtPath sets value at path under props, keeping what is there; a list on the
// way takes it in its first element.
func setAtPath(props map[string]any, path []string, value any) {
	name, isList := strings.CutSuffix(path[0], "[]")
	if len(path) == 1 {
		props[name] = value
		return
	}
	if isList {
		list, _ := props[name].([]any)
		if len(list) == 0 {
			list = []any{map[string]any{}}
		}
		item, ok := list[0].(map[string]any)
		if !ok {
			item = map[string]any{}
			list[0] = item
		}
		setAtPath(item, path[1:], value)
		props[name] = list
		return
	}
	next, ok := props[name].(map[string]any)
	if !ok {
		next = map[string]any{}
		props[name] = next
	}
	setAtPath(next, path[1:], value)
}

func enumKindTypes(t *testing.T) map[string][]reflect.Type {
	t.Helper()
	out := maps.Clone(enumOtherKindTypes)
	for _, row := range coreKindSchemas {
		out[row.component] = []reflect.Type{row.typ}
	}
	for _, row := range cnpgKindSchemas {
		out[row.component] = []reflect.Type{row.typ}
	}
	return out
}

// enumWalk compares one kind's schema with its Go type.
type enumWalk struct {
	t       *testing.T // reads the CRD of an External Secrets kind
	src     *enumSource
	kind    string
	used    map[string]bool
	checked int
	defects []string
}

// object walks the fields of typ that schema declares.
func (w *enumWalk) object(prefix string, typ reflect.Type, schema map[string]oam.PropertySchema, seen map[reflect.Type]bool) {
	if typ.Kind() != reflect.Struct || seen[typ] {
		return
	}
	seen[typ] = true
	defer delete(seen, typ)
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && name == "" {
			w.object(prefix, deref(f.Type), schema, seen)
			continue
		}
		node, declared := schema[name]
		if !declared || !f.IsExported() || name == "-" {
			continue
		}
		w.field(prefix+name, typ, f, node, seen)
	}
}

// field holds one declared node to the field it is published for.
func (w *enumWalk) field(path string, owner reflect.Type, f reflect.StructField, node oam.PropertySchema, seen map[reflect.Type]bool) {
	typ := deref(f.Type)
	list := false
	if (typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array) && node.Items != nil {
		typ, node, list = deref(typ.Elem()), *node.Items, true
	}
	switch {
	case typ.Kind() == reflect.String:
		w.set(path, owner, f.Name, typ, node.Enum)
	case typ.Kind() == reflect.Struct:
		if list {
			path += "[]"
		}
		w.object(path+".", typ, node.Properties, seen)
		// The open objects of role-deployment are its container and pod fields
		// (go-kure/launcher#1946).
		if w.kind != "role-deployment" && node.Type == oam.PropertyTypeObject && node.AdditionalProperties {
			w.undeclared(path+".", typ, node.Properties)
		}
	}
}

// undeclared holds the fields one level inside an open object (or open list
// item) that its schema does not declare: one with a fixed set needs to be
// declared, with its enum (go-kure/launcher#1948).
func (w *enumWalk) undeclared(prefix string, typ reflect.Type, schema map[string]oam.PropertySchema) {
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && name == "" {
			if embedded := deref(f.Type); embedded.Kind() == reflect.Struct {
				w.undeclared(prefix, embedded, schema)
			}
			continue
		}
		if _, declared := schema[name]; declared || !f.IsExported() || name == "-" {
			continue
		}
		ft := deref(f.Type)
		if ft.Kind() == reflect.Slice || ft.Kind() == reflect.Array {
			ft = deref(ft.Elem())
		}
		if ft.Kind() == reflect.String {
			w.set(prefix+name, typ, f.Name, ft, nil)
		}
	}
}

// set holds enum to the fixed set of the field, where it has one.
func (w *enumWalk) set(path string, owner reflect.Type, field string, typ reflect.Type, enum []any) {
	typeName := typ.PkgPath() + "." + typ.Name()
	values := w.src.fieldMarker(owner, field)
	if values == nil && typ.PkgPath() != "" {
		values = w.src.typeMarker(typ)
		if values == nil {
			values = w.src.constants(typ, w.used)
		}
	}
	if len(values) == 0 {
		return
	}
	// The CRD of an External Secrets, CloudNativePG, Prometheus operator,
	// MariaDB or VolSync kind decides:
	// where it has the field and puts no set on it, none has to be published.
	crdDecides := slices.Contains(completedKinds, w.kind) || strings.HasPrefix(w.kind, "mariadb") ||
		w.kind == "replicationsource" || w.kind == "replicationdestination"
	if len(enum) == 0 && crdDecides && components.CRDHoldsNoSet(w.t, w.kind, path) {
		return
	}
	// A VictoriaMetrics kind gains no set below a property but its CRD's. The
	// sets it declares besides are rows of setsWithoutCRD, which fails on a
	// row that publishes none.
	if len(enum) == 0 && components.VMCRDPutsNoSet(w.kind, path) {
		return
	}
	key := w.kind + "." + path
	open := enumOpenFields[key]
	for _, below := range enumOpenBelow {
		if key == below || strings.HasPrefix(key, below+".") {
			w.used[below], open = true, true
		}
	}
	if open {
		w.used[key] = true
		if len(enum) > 0 {
			w.defects = append(w.defects, fmt.Sprintf("%s: declares an enum, but its CRD takes any value", path))
		}
		return
	}
	o, ok := enumOverrides[key]
	if !ok {
		for suffix, s := range enumSuffixOverrides {
			if strings.HasSuffix(path, suffix) {
				key, o, ok = suffix, s, true
			}
		}
	}
	// An override narrows even an open type: one field of it takes a fixed set.
	if _, open := enumOpenSets[typeName]; open {
		w.used[typeName] = true
		if !ok {
			if len(enum) > 0 {
				w.defects = append(w.defects, fmt.Sprintf("%s: declares an enum, but %s is an open set", path, typeName))
			}
			return
		}
	}
	w.checked++
	if ok {
		w.used[key] = true
		for _, v := range o.accepted {
			if !slices.Contains(values, v) {
				w.defects = append(w.defects, fmt.Sprintf("%s: the override accepts %q, which the set does not hold", path, v))
			}
		}
		if len(o.accepted) >= len(withoutEmpty(values)) {
			w.defects = append(w.defects, path+": the override drops nothing; remove it")
		}
		values = o.accepted
	}
	want := withoutEmpty(values)
	var got []string
	for _, v := range enum {
		s, ok := v.(string)
		if !ok {
			w.defects = append(w.defects, fmt.Sprintf("%s: the enum member %v is not a string", path, v))
		}
		got = append(got, s)
	}
	got = withoutEmpty(got)
	switch {
	case len(got) == 0:
		w.defects = append(w.defects, fmt.Sprintf("%s: declares no enum, want %v", path, want))
	case !slices.Equal(got, want):
		w.defects = append(w.defects, fmt.Sprintf("%s: declares the enum %v, want %v", path, got, want))
	}
}

func withoutEmpty(values []string) []string {
	out := slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
	slices.Sort(out)
	return slices.Compact(out)
}

func deref(typ reflect.Type) reflect.Type {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ
}

// enumSource reads the markers and string constants of Go packages from their
// source. It lists files and parses them; it compiles nothing.
type enumSource struct {
	t        *testing.T
	packages map[string]*enumPackage
}

type enumPackage struct {
	typeMarkers  map[string][]string // type
	fieldMarkers map[string][]string // type.Field
	consts       map[string]enumConst
	byType       map[string][]string // type: constant names
}

type enumConst struct {
	expr    ast.Expr
	imports map[string]string
	gated   bool
}

func newEnumSource(t *testing.T) *enumSource {
	return &enumSource{t: t, packages: map[string]*enumPackage{}}
}

func (s *enumSource) fieldMarker(owner reflect.Type, field string) []string {
	if owner.PkgPath() == "" {
		return nil
	}
	return s.load(owner.PkgPath()).fieldMarkers[owner.Name()+"."+field]
}

func (s *enumSource) typeMarker(typ reflect.Type) []string {
	return s.load(typ.PkgPath()).typeMarkers[typ.Name()]
}

func (s *enumSource) constants(typ reflect.Type, used map[string]bool) []string {
	pkg := s.load(typ.PkgPath())
	var out []string
	for _, name := range pkg.byType[typ.Name()] {
		if pkg.consts[name].gated {
			full := typ.PkgPath() + "." + name
			if _, ok := enumGatedConstants[full]; !ok {
				s.t.Errorf("%s is behind a feature gate: say in enumGatedConstants whether the enum holds it", full)
			}
			used[full] = true
		}
		out = append(out, s.value(typ.PkgPath(), name))
	}
	return out
}

// value is the string a constant holds: a literal, a conversion of one, or
// another constant.
func (s *enumSource) value(path, name string) string {
	c, ok := s.load(path).consts[name]
	if !ok {
		s.t.Fatalf("%s.%s: no such constant", path, name)
	}
	expr := c.expr
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 {
		expr = call.Args[0]
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			v, err := strconv.Unquote(e.Value)
			if err != nil {
				s.t.Fatal(err)
			}
			return v
		}
	case *ast.Ident:
		return s.value(path, e.Name)
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok && c.imports[x.Name] != "" {
			return s.value(c.imports[x.Name], e.Sel.Name)
		}
	}
	s.t.Fatalf("%s.%s: a constant this test cannot read", path, name)
	return ""
}

func (s *enumSource) load(path string) *enumPackage {
	if p, ok := s.packages[path]; ok {
		return p
	}
	loaded, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedFiles}, path)
	if err != nil || len(loaded) != 1 || len(loaded[0].GoFiles) == 0 {
		s.t.Fatalf("load the source of %s: %v", path, err)
	}
	p := &enumPackage{
		typeMarkers: map[string][]string{}, fieldMarkers: map[string][]string{},
		consts: map[string]enumConst{}, byType: map[string][]string{},
	}
	fset := token.NewFileSet()
	for _, file := range loaded[0].GoFiles {
		f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			s.t.Fatal(err)
		}
		p.add(f)
	}
	s.packages[path] = p
	return p
}

func (p *enumPackage) add(f *ast.File) {
	imports := map[string]string{}
	for _, spec := range f.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = path
	}
	for _, decl := range f.Decls {
		g, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range g.Specs {
			switch spec := spec.(type) {
			case *ast.TypeSpec:
				for _, doc := range []*ast.CommentGroup{g.Doc, spec.Doc} {
					if values := markedValues(doc); values != nil {
						p.typeMarkers[spec.Name.Name] = values
					}
				}
				if st, ok := spec.Type.(*ast.StructType); ok {
					for _, field := range st.Fields.List {
						values := markedValues(field.Doc)
						for _, name := range field.Names {
							if values != nil {
								p.fieldMarkers[spec.Name.Name+"."+name.Name] = values
							}
						}
					}
				}
			case *ast.ValueSpec:
				if g.Tok == token.CONST {
					p.addConsts(g, spec, imports)
				}
			}
		}
	}
}

func (p *enumPackage) addConsts(g *ast.GenDecl, spec *ast.ValueSpec, imports map[string]string) {
	for i, name := range spec.Names {
		if i >= len(spec.Values) {
			continue
		}
		expr := spec.Values[i]
		typ := spec.Type
		if call, ok := expr.(*ast.CallExpr); ok && typ == nil && len(call.Args) == 1 {
			typ = call.Fun
		}
		gated := hasMarker(spec.Doc, "+featureGate=") || (len(g.Specs) == 1 && hasMarker(g.Doc, "+featureGate="))
		p.consts[name.Name] = enumConst{expr: expr, imports: imports, gated: gated}
		if id, ok := typ.(*ast.Ident); ok && name.IsExported() {
			p.byType[id.Name] = append(p.byType[id.Name], name.Name)
		}
	}
}

func markerLines(doc *ast.CommentGroup) []string {
	if doc == nil {
		return nil
	}
	out := make([]string, 0, len(doc.List))
	for _, c := range doc.List {
		out = append(out, strings.TrimSpace(strings.TrimPrefix(c.Text, "//")))
	}
	return out
}

func hasMarker(doc *ast.CommentGroup, prefix string) bool {
	return slices.ContainsFunc(markerLines(doc), func(line string) bool { return strings.HasPrefix(line, prefix) })
}

// markedValues is the set a kubebuilder Enum marker lists, written `a;b` or
// `{"a","b"}`, or nil where doc holds none.
func markedValues(doc *ast.CommentGroup) []string {
	lines := markerLines(doc)
	for i, line := range lines {
		// Ahead of the standard channel's marker, which stands before it.
		if inner, ok := strings.CutPrefix(line, "<gateway:experimental:validation:Enum="); ok {
			lines = append([]string{"+kubebuilder:validation:Enum=" + strings.TrimSuffix(inner, ">")}, lines[:i]...)
			break
		}
	}
	for _, line := range lines {
		rest, ok := strings.CutPrefix(line, "+kubebuilder:validation:")
		if !ok {
			continue
		}
		rest = strings.TrimPrefix(rest, "items:")
		rest, ok = strings.CutPrefix(rest, "Enum")
		if !ok {
			continue
		}
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, ":"), "=")
		separator := ";"
		if inner, ok := strings.CutPrefix(rest, "{"); ok {
			rest, separator = strings.TrimSuffix(inner, "}"), ","
		}
		var out []string
		for _, v := range strings.Split(rest, separator) {
			out = append(out, strings.Trim(strings.TrimSpace(v), "\"`'"))
		}
		return out
	}
	return nil
}
