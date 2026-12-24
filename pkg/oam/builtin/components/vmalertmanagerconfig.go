package components

import (
	"reflect"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// VMAlertmanagerConfigHandler handles OAM vm-alertmanager-config components: the
// kind-named projection of an operator.victoriametrics.com/v1beta1
// VMAlertmanagerConfig, the routes and receivers a VMAlertmanager reads
// (go-kure/launcher#1820). It starts no pod, and is a Go type rather than a
// definition because a secret can sit in nodes its CRD leaves open.
//
// Its properties are exactly the top-level fields of VMAlertmanagerConfigSpec.
// The environment policy holds the credentials written into it, through the walk
// in vm_common.go.
type VMAlertmanagerConfigHandler struct{}

// CanHandle returns true for the vm-alertmanager-config component type.
func (h *VMAlertmanagerConfigHandler) CanHandle(componentType string) bool {
	return componentType == "vm-alertmanager-config"
}

// PropertySchema declares every top-level VMAlertmanagerConfigSpec field by its
// json name, and every field below it.
func (h *VMAlertmanagerConfigHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-alertmanager-config", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMAlertmanagerConfigHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"receivers": "Under a policy that forbids explicit secrets, a literal Discord or Microsoft Teams webhook_url, a literal credential header and a URL with a password are refused.",
		"route":     "Under a policy that forbids explicit secrets, a URL with a password anywhere in a child route is refused.",
	}
	return publishNestedRequired("vm-alertmanager-config", oam.DeclareBounds(
		vmSchema("VMAlertmanagerConfig", reflect.TypeFor[vmv1beta1.VMAlertmanagerConfigSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMAlertmanagerConfigSpec](), nil)))
}

// enforceVMAlertmanagerConfig holds a VMAlertmanagerConfig to the policy.
func enforceVMAlertmanagerConfig(spec *vmv1beta1.VMAlertmanagerConfigSpec, p oam.EnvironmentPolicy) error {
	return enforceVMWalk(spec, p)
}

// vmAlertmanagerConfigRequired is the kind's required list: the CRD requires
// these two and the type leaves an unauthored one out.
var vmAlertmanagerConfigRequired = map[string]string{
	"receivers[].webex_configs[].room_id": "the Webex room the notification is sent to",
	"time_intervals[].name":               "the name a route refers to the time intervals by",
}

// vmAlertmanagerConfigKindValue is the vm-alertmanager-config kind: see
// policyHeldKind.
var vmAlertmanagerConfigKindValue = &policyHeldKind[vmv1beta1.VMAlertmanagerConfigSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMAlertmanagerConfigSpec]{
		upstream:          "operator.victoriametrics.com/v1beta1 VMAlertmanagerConfigSpec",
		required:          vmAlertmanagerConfigRequired,
		generatedRequired: generatedKindRequired("vm-alertmanager-config"),
		build: func(name, namespace string, spec *vmv1beta1.VMAlertmanagerConfigSpec) client.Object {
			obj := victoriametrics.CreateVMAlertmanagerConfig(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMAlertmanagerConfig,
}

// ToApplicationConfig decodes an OAM vm-alertmanager-config component into its
// config.
func (h *VMAlertmanagerConfigHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmAlertmanagerConfigKindValue.config(component)
}

// ContractMetadata declares the vm-alertmanager-config kind's contract.
func (h *VMAlertmanagerConfigHandler) ContractMetadata() oam.ContractMetadata {
	return contract("vm-alertmanager-config")
}

// ComponentObject declares the vm-alertmanager-config kind's
// VMAlertmanagerConfig.
func (h *VMAlertmanagerConfigHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMAlertmanagerConfig"), oam.ObjectScopeNamespaced
}
