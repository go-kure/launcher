package components

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	exactjson "sigs.k8s.io/json"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// This file holds the explicit-secret check of the typed kinds, run on a raw
// object of the kind (go-kure/launcher#1830). A kind launcher has a typed
// component for, whose check refuses a credential written into the object under
// a policy that forbids explicit secrets, is held to that same check when the
// manifests or passthrough component carries it as a raw object. The check is
// the typed kind's own: its decode and its enforce, never a copy of either.

// rawExplicitSecretCheck is the explicit-secret check of one typed kind.
type rawExplicitSecretCheck struct {
	// component is the typed component's type.
	component string
	// version is the API version the typed decode reads, as an apiVersion.
	version schema.GroupVersion
	// kind is the object's kind.
	kind string
	// check holds the spec of a raw object of the kind to the typed kind's
	// explicit-secret check under p: see rawCheck.
	check func(spec map[string]any, p oam.EnvironmentPolicy) error
}

// rawCheck is the row of the kind of a typed component: the strict decode the
// component reads its properties with (decodeKindSpec, under its own upstream
// name) and its own enforce, run under a view of the policy that limits nothing
// but explicit secrets (explicitSecretsOnly). So of what the typed check holds a
// spec to, only a credential in the object is refused here; the other classes
// are the typed component's alone (go-kure/launcher#1830, "Not in scope"), and a
// refusal of one of them is dropped. A spec that does not decode, or whose check
// ends in an error that is no refusal, is refused as unreadable: what it holds
// cannot be told. So is one with an unknown key inside a type of the kind that
// reads its own JSON and has a shape (policyFreeKind.selfDecoded), or with two
// spellings of one field that both set a value, in a type of the kind with
// named fields (a type with none, such as a free-form JSON value, has no
// second spelling to find): the decode drops the key, drops one of the values,
// or, in a type that reads its own JSON, keeps both in one struct, and a raw
// object emitted as written keeps all of it (go-kure/launcher#1975,
// go-kure/launcher#1977). A null beside a set spelling reads as absent, and is
// no pair. Where such a refusal names an unknown key or a pair, it names the path
// under `spec` as builtin.AppendPathKey writes it (go-kure/launcher#1974).
func rawCheck[T any](component, kind string, free *policyFreeKind[T], enforce func(*T, oam.EnvironmentPolicy) error) rawExplicitSecretCheck {
	version, err := schema.ParseGroupVersion(strings.Fields(free.upstream)[0])
	if err != nil {
		panic(fmt.Sprintf("internal: the %s kind's upstream %q names no API version: %v", component, free.upstream, err))
	}
	return rawExplicitSecretCheck{component: component, version: version, kind: kind, check: func(spec map[string]any, p oam.EnvironmentPolicy) error {
		unreadable := func(why, hint string) error {
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: does not decode as the %s component reads it%s, so the credentials it may hold cannot be checked, and the environment policy forbids explicit secrets%s", component, why, hint))
		}
		// secondSpelling is what a refusal says of the first field the walk finds
		// spelled twice, or "". The walk also looks inside a type with a shape,
		// which the strict decode's own check for two spellings skips; after a
		// failed decode the pair it finds first can be one outside such a type.
		secondSpelling := func() string {
			if free.selfDecoded == nil {
				return ""
			}
			later, earlier := builtin.FoldedDuplicateFieldPathIn[T](spec, free.selfDecoded)
			if later == "" {
				return ""
			}
			return fmt.Sprintf(" (%s sets the same field as %s)", specPath(later), specPath(earlier))
		}
		decoded, stripped, err := decodeKindSpec[T](spec, free.upstream)
		if err != nil {
			// The decode error is not carried: it can quote the value it failed on.
			why, hint := unknownSpecKey[T](spec, free.selfDecoded), ""
			if why == "" {
				why = secondSpelling()
			}
			if why == "" {
				why = " (a field it does not know, or a value of another type)"
				hint = fmt.Sprintf("; author it as a %s component to see which field", component)
			}
			return unreadable(why, hint)
		}
		// The strict decode looks for no unknown field and no second spelling
		// inside a type that reads its own JSON; look inside those that have a
		// shape for both.
		if free.selfDecoded != nil {
			why := unknownSpecKey[T](spec, free.selfDecoded)
			if why == "" {
				why = secondSpelling()
			}
			if why != "" {
				return unreadable(why, "")
			}
		}
		// A type that reads its own JSON and has no shape still has its second
		// spelling found, by the comparison the typed component makes of what was
		// authored with what its decoded value encodes (go-kure/launcher#1977).
		// Only that pair refuses here. The empty list switches off the call's
		// defaulted-zero refusals, which are the typed kind's own and which this
		// check, guarding explicit secrets only, does not hold a spec to; what
		// else it can return (a failure to encode the decoded value or to read
		// that encoding back) is not acted on.
		var pair *builtin.FoldedFieldError
		if perr := refuseUncarriedSpecValues(stripped, decoded, defaultedZeroFields{}); errors.As(perr, &pair) {
			return unreadable(fmt.Sprintf(" (%s sets the same field as %s)", specPath(pair.Later), specPath(pair.Earlier)), "")
		}
		err = enforce(decoded, &explicitSecretsOnly{policy: p})
		if err == nil {
			return nil
		}
		var refusal *oam.PolicyRefusal
		if !errors.As(err, &refusal) {
			// The check did not finish, so it fails closed; the error is not
			// carried: it can quote the value it failed on.
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: the %s component's check of it did not finish, so the credentials it may hold cannot be checked, and the environment policy forbids explicit secrets; author it as a %s component to see why", component, component))
		}
		if refusal.Class == oam.RefusalExplicitSecret {
			return errors.Wrap(err, "spec")
		}
		return nil
	}}
}

// unknownSpecKey is what a refusal of a spec that does not decode as T says of
// the first key T does not declare: " (unknown field spec.<path>)", or "" where
// there is none it can find: of the types that decode themselves it looks inside
// those with a shape in shapes only. What it returns holds key names only, never
// a value, and a key that is not a name is not written
// (builtin.UnknownJSONFieldPathIn).
func unknownSpecKey[T any](spec map[string]any, shapes builtin.SelfDecodedShapes) string {
	if path := builtin.UnknownJSONFieldPathIn[T](spec, shapes); path != "" {
		return " (unknown field " + specPath(path) + ")"
	}
	return ""
}

// specPath is path, which builtin.AppendPathKey wrote from the root of a spec,
// under `spec`: spec.retrySettings, and spec["retrySettings.maxRetries"] where
// the first key holds a dot, which takes no dot before its bracket
// (go-kure/launcher#1974). Only a quoted key does: the placeholder of a key that
// could not be read keeps the dot.
func specPath(path string) string {
	if strings.HasPrefix(path, `["`) {
		return "spec" + path
	}
	return "spec." + path
}

// rawExplicitSecretChecks are the typed kinds whose check refuses an explicit
// secret, by group and kind: every component whose published bounds declare
// explicit-secret, other than those that carry no object of one kind
// (TestRawExplicitSecretChecks_CoverEveryTypedKind).
var rawExplicitSecretChecks = rawChecksByKind(
	rawCheck("secretstore", "SecretStore", &secretStoreKind.policyFreeKind, secretStoreKind.enforce),
	rawCheck("clustersecretstore", "ClusterSecretStore", &clusterSecretStoreKind.policyFreeKind, clusterSecretStoreKind.enforce),
	rawCheck("externalsecret", "ExternalSecret", &externalSecretKind.policyFreeKind, externalSecretKind.enforce),
	rawCheck("clusterexternalsecret", "ClusterExternalSecret", &clusterExternalSecretKind.policyFreeKind, clusterExternalSecretKind.enforce),
	rawCheck("certificate", "Certificate", &certificateKind.policyFreeKind, certificateKind.enforce),
	rawCheck("garage-key", "GarageKey", &garageKeyKind.policyFreeKind, garageKeyKind.enforce),
	rawCheck("metallb-bgppeer", "BGPPeer", &metallbBGPPeerKind.policyFreeKind, metallbBGPPeerKind.enforce),
	rawCheck("fluxcd-provider", "Provider", &fluxcdProviderKind.policyFreeKind, fluxcdProviderKind.enforce),
	rawCheck("prometheus", "Prometheus", &prometheusKind.policyFreeKind, prometheusKind.enforce),
	rawCheck("thanosruler", "ThanosRuler", &thanosRulerKind.policyFreeKind, thanosRulerKind.enforce),
	rawCheck("vl-agent", "VLAgent", &vlAgentKindValue.policyFreeKind, vlAgentKindValue.enforce),
	rawCheck("vl-cluster", "VLCluster", &vlClusterKindValue.policyFreeKind, vlClusterKindValue.enforce),
	rawCheck("vl-distributed", "VLDistributed", &vlDistributedKindValue.policyFreeKind, vlDistributedKindValue.enforce),
	rawCheck("vl-single", "VLSingle", &vlSingleKindValue.policyFreeKind, vlSingleKindValue.enforce),
	rawCheck("vt-agent", "VTAgent", &vtAgentKindValue.policyFreeKind, vtAgentKindValue.enforce),
	rawCheck("vt-cluster", "VTCluster", &vtClusterKindValue.policyFreeKind, vtClusterKindValue.enforce),
	rawCheck("vt-single", "VTSingle", &vtSingleKindValue.policyFreeKind, vtSingleKindValue.enforce),
	rawCheck("vm-agent", "VMAgent", &vmAgentKindValue.policyFreeKind, vmAgentKindValue.enforce),
	rawCheck("vm-alert", "VMAlert", &vmAlertKindValue.policyFreeKind, vmAlertKindValue.enforce),
	rawCheck("vm-alertmanager", "VMAlertmanager", &vmAlertmanagerKindValue.policyFreeKind, vmAlertmanagerKindValue.enforce),
	rawCheck("vm-alertmanager-config", "VMAlertmanagerConfig", &vmAlertmanagerConfigKindValue.policyFreeKind, vmAlertmanagerConfigKindValue.enforce),
	rawCheck("vm-anomaly", "VMAnomaly", &vmAnomalyKindValue.policyFreeKind, vmAnomalyKindValue.enforce),
	rawCheck("vm-auth", "VMAuth", &vmAuthKindValue.policyFreeKind, vmAuthKindValue.enforce),
	rawCheck("vm-cluster", "VMCluster", &vmClusterKindValue.policyFreeKind, vmClusterKindValue.enforce),
	rawCheck("vm-distributed", "VMDistributed", &vmDistributedKindValue.policyFreeKind, vmDistributedKindValue.enforce),
	rawCheck("vm-estimator", "VMEstimator", &vmEstimatorKindValue.policyFreeKind, vmEstimatorKindValue.enforce),
	rawCheck("vm-single", "VMSingle", &vmSingleKindValue.policyFreeKind, vmSingleKindValue.enforce),
	rawCheck("alertmanager", "Alertmanager", &alertmanagerKind.policyFreeKind, alertmanagerKind.enforce),
	rawCheck("cnpg-pooler", "Pooler", cnpgPoolerRawKind, enforceCnpgPoolerSpec),
)

// rawChecksByKind keys rows by the group and kind of their object.
func rawChecksByKind(rows ...rawExplicitSecretCheck) map[schema.GroupKind]rawExplicitSecretCheck {
	out := make(map[schema.GroupKind]rawExplicitSecretCheck, len(rows))
	for _, row := range rows {
		out[schema.GroupKind{Group: row.version.Group, Kind: row.kind}] = row
	}
	return out
}

// explicitSecretRow is the explicit-secret check of a group and kind: the row of
// rawExplicitSecretChecks, else the secret check of a Flux source or HelmRelease
// (renderedFluxSourceChecks, go-kure/launcher#2235).
func explicitSecretRow(gk schema.GroupKind) (rawExplicitSecretCheck, bool) {
	if row, ok := rawExplicitSecretChecks[gk]; ok {
		return row, true
	}
	row := renderedFluxSourceChecks[gk].secret
	return row, row.check != nil
}

// enforceTypedExplicitSecret holds a raw object a document carries (the
// passthrough component's object, each object a manifests source yields) to the
// explicit-secret check of the typed kind of its group and kind, under a policy
// that forbids explicit secrets (oam.ExplicitSecretPolicy). The refusal keeps
// the typed check's class and words, below `spec`; the caller names the object.
//
// An object in another version than the one the typed decode reads cannot be
// checked, and neither can one whose spec does not decode into the typed form
// (a field the typed component does not know): each is refused as unreadable,
// not passed. An object of a kind with no row, and every object under a policy
// that allows explicit secrets, pass unread.
//
// A typed object that states no group, version and kind is read as the kind
// kure's scheme registers its Go type as; one whose kind cannot be told that way
// is refused as unreadable, since whether it has a row cannot be told either.
// Neither caller yields such an object: kure's parser sets the kind, and the
// passthrough object states it. The spec is read in its JSON form, whatever Go
// value holds it, as the object is emitted. No refusal quotes a value of the
// spec: a decode error can, so its text is not carried.
func enforceTypedExplicitSecret(obj client.Object, p oam.EnvironmentPolicy) error {
	if oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	gvk := obj.GetObjectKind().GroupVersionKind()
	if gvk.Empty() {
		if err := kubernetes.RegisterSchemes(); err != nil {
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("the object states no apiVersion and kind, and kure's scheme cannot be read to find them, so the credentials it may hold cannot be checked, and the environment policy forbids explicit secrets: %v", err))
		}
		kinds, _, err := kubernetes.Scheme.ObjectKinds(obj)
		if err != nil || len(kinds) == 0 {
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("the object states no apiVersion and kind, and its Go type %T is not registered with one, so the credentials it may hold cannot be checked, and the environment policy forbids explicit secrets", obj))
		}
		gvk = kinds[0]
	}
	row, ok := explicitSecretRow(gvk.GroupKind())
	if !ok {
		return nil
	}
	if gvk.GroupVersion() != row.version {
		return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("apiVersion %s: the %s component reads a %s as %s only, so the credentials this one may hold cannot be checked, and the environment policy forbids explicit secrets", gvk.GroupVersion(), row.component, row.kind, row.version))
	}
	spec, ok := rawObjectSpec(obj)
	if !ok {
		return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: cannot be read as a JSON object, so the credentials it may hold cannot be checked, and the environment policy forbids explicit secrets (the %s component reads one)", row.component))
	}
	return row.check(spec, p)
}

// rawOperatorCheck is the check of one typed kind for what its operator adds to
// a raw object of it and the build never sees.
type rawOperatorCheck struct {
	component string
	version   schema.GroupVersion
	// mounts says the operator can mount a directory of the node for the kind.
	mounts bool
	check  func(spec map[string]any, p oam.EnvironmentPolicy) error
}

// rawOperatorRow is the row of a kind whose operator adds something the policy
// bounds for some of its specs: the typed component's strict decode and its own
// refusals, each of which passes where the policy allows what it refuses
// (go-kure/launcher#1820).
func rawOperatorRow[T any](component, kind string, free *policyFreeKind[T], mounts bool, refuse ...func(*T, oam.EnvironmentPolicy) error) (schema.GroupKind, rawOperatorCheck) {
	version := schema.FromAPIVersionAndKind(strings.Fields(free.upstream)[0], kind).GroupVersion()
	return schema.GroupKind{Group: version.Group, Kind: kind}, rawOperatorCheck{component: component, version: version, mounts: mounts, check: func(spec map[string]any, p oam.EnvironmentPolicy) error {
		// The component's strict decode says whether the spec can be read at all.
		// The refusals then read it as the API server does: it matches field names
		// exactly and drops a name in another case, which that decode accepts.
		_, _, err := decodeKindSpec[T](spec, free.upstream)
		decoded := new(T)
		if err == nil {
			var data []byte
			if data, err = json.Marshal(spec); err == nil {
				err = exactjson.UnmarshalCaseSensitivePreserveInts(data, decoded)
			}
		}
		if err != nil {
			// The decode error is not carried: it can quote the value it failed on.
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: does not decode as the %s component reads it%s, so what the operator adds for it cannot be told, and the environment policy bounds that", component, unknownSpecKey[T](spec, free.selfDecoded)))
		}
		for _, r := range refuse {
			if err := r(decoded, p); err != nil {
				return errors.Wrap(err, "spec")
			}
		}
		return nil
	}}
}

// rawOperatorChecks are the kinds for which an operator creates a ClusterRole,
// or mounts a directory of the node, that the object does not show.
var rawOperatorChecks = func() map[schema.GroupKind]rawOperatorCheck {
	out := map[schema.GroupKind]rawOperatorCheck{}
	add := func(gk schema.GroupKind, row rawOperatorCheck) { out[gk] = row }
	add(rawOperatorRow("vl-agent", "VLAgent", &vlAgentKindValue.policyFreeKind, true,
		refuseVLAgentHostPaths, refuseVLAgentClusterRBAC))
	add(rawOperatorRow("vm-agent", "VMAgent", &vmAgentKindValue.policyFreeKind, false,
		func(spec *vmv1beta1.VMAgentSpec, p oam.EnvironmentPolicy) error {
			return refuseVMClusterRBAC(spec.CreatesClusterRBAC(), p)
		}))
	add(rawOperatorRow("vm-single", "VMSingle", &vmSingleKindValue.policyFreeKind, false,
		func(spec *vmv1beta1.VMSingleSpec, p oam.EnvironmentPolicy) error {
			return refuseVMClusterRBAC(spec.CreatesClusterRBAC(), p)
		}))
	return out
}()

// enforceTypedOperatorAdditions holds a raw object a document carries to what
// the typed kind of its group and kind refuses of its operator's additions: a
// ClusterRole under a policy that allows no cluster-scoped object
// (oam.ObjectKindPolicy), and a mount of a node directory under one that allows
// no host path volume. As in enforceTypedExplicitSecret, an object the typed
// decode cannot read is refused, not passed. Both callers yield objects that
// state their apiVersion and kind.
func enforceTypedOperatorAdditions(obj client.Object, p oam.EnvironmentPolicy) error {
	gvk := obj.GetObjectKind().GroupVersionKind()
	row, ok := rawOperatorChecks[gvk.GroupKind()]
	if !ok {
		return nil
	}
	kp, scoped := p.(oam.ObjectKindPolicy)
	if (!scoped || kp.AllowClusterScopedObjects()) && (!row.mounts || p.AllowHostPathVolumes()) {
		return nil
	}
	spec, ok := rawObjectSpec(obj)
	if !ok || gvk.GroupVersion() != row.version {
		return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("apiVersion %s: the %s component reads a %s as %s with a spec object only, so what the operator adds for this one cannot be told, and the environment policy bounds that", gvk.GroupVersion(), row.component, gvk.Kind, row.version))
	}
	return row.check(spec, p)
}

// rawObjectSpec returns the spec of obj in its JSON form, numbers kept as
// written (json.Number), an empty map where it has none or it is null, and
// false where it is no JSON object or obj cannot be read.
func rawObjectSpec(obj client.Object) (map[string]any, bool) {
	var content map[string]any
	if u, isUnstructured := obj.(*unstructured.Unstructured); isUnstructured {
		content = u.Object
	} else {
		var err error
		if content, err = runtime.DefaultUnstructuredConverter.ToUnstructured(obj); err != nil {
			return nil, false
		}
	}
	raw, present := content["spec"]
	if !present || raw == nil {
		return map[string]any{}, true
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var spec any
	if err := decoder.Decode(&spec); err != nil {
		return nil, false
	}
	if spec == nil {
		return map[string]any{}, true
	}
	m, isMap := spec.(map[string]any)
	return m, isMap
}

// explicitSecretsOnly is a view of an environment policy that limits nothing
// but explicit secrets: no maximum, no allowlist, every security flag allowed,
// and whether the document may carry secret material itself as the policy
// answers it. A typed kind's check run under it refuses only an explicit
// secret, whatever else the policy bounds.
type explicitSecretsOnly struct {
	oam.NoopPolicy
	policy oam.EnvironmentPolicy
}

func (*explicitSecretsOnly) AllowHostNetwork() bool     { return true }
func (*explicitSecretsOnly) AllowPrivileged() bool      { return true }
func (*explicitSecretsOnly) AllowHostPID() bool         { return true }
func (*explicitSecretsOnly) AllowHostIPC() bool         { return true }
func (*explicitSecretsOnly) AllowHostPathVolumes() bool { return true }

// AllowExplicitSecrets implements oam.ExplicitSecretPolicy with the viewed
// policy's answer.
func (v *explicitSecretsOnly) AllowExplicitSecrets() bool {
	return oam.ExplicitSecretsAllowed(v.policy)
}
