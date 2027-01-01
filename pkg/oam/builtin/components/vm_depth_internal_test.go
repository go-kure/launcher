package components

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
)

// vmSpecTypes are the spec types of the VictoriaMetrics kinds.
var vmSpecTypes = []reflect.Type{
	reflect.TypeFor[vmv1.VLAgentSpec](),
	reflect.TypeFor[vmv1.VLClusterSpec](),
	reflect.TypeFor[vmv1.VLSingleSpec](),
	reflect.TypeFor[vmv1.VTAgentSpec](),
	reflect.TypeFor[vmv1.VTClusterSpec](),
	reflect.TypeFor[vmv1.VTSingleSpec](),
	reflect.TypeFor[vmv1.VMAnomalySpec](),
	reflect.TypeFor[vmv1.VMEstimatorSpec](),
	reflect.TypeFor[vmv1alpha1.VLDistributedSpec](),
	reflect.TypeFor[vmv1alpha1.VMDistributedSpec](),
	reflect.TypeFor[vmv1beta1.VMAgentSpec](),
	reflect.TypeFor[vmv1beta1.VMAlertSpec](),
	reflect.TypeFor[vmv1beta1.VMAlertmanagerSpec](),
	reflect.TypeFor[vmv1beta1.VMAlertmanagerConfigSpec](),
	reflect.TypeFor[vmv1beta1.VMAuthSpec](),
	reflect.TypeFor[vmv1beta1.VMClusterSpec](),
	reflect.TypeFor[vmv1beta1.VMSingleSpec](),
}

// vmSelfDecoded are the types under those specs that read their own JSON, each
// with what the schema publishes for it. apiSchema states the ones a plain
// reading of the Go type would refuse a written form of.
var vmSelfDecoded = map[reflect.Type][]oam.PropertyType{
	reflect.TypeFor[vmv1beta1.BytesString]():   {oam.PropertyTypeString, oam.PropertyTypeInteger},
	reflect.TypeFor[vmv1beta1.StringOrArray](): {oam.PropertyTypeString, oam.PropertyTypeArray},
	reflect.TypeFor[vmv1.FieldsListString]():   {oam.PropertyTypeString},
	// Read as the object their fields say, or refused.
	reflect.TypeFor[vmv1beta1.HTTPConfig]():    {oam.PropertyTypeObject},
	reflect.TypeFor[vmv1beta1.RelabelConfig](): {oam.PropertyTypeObject},
	reflect.TypeFor[vmv1beta1.TLSConfig]():     {oam.PropertyTypeObject},
	// The API machinery's own.
	reflect.TypeFor[intstr.IntOrString](): {oam.PropertyTypeInteger, oam.PropertyTypeString},
	reflect.TypeFor[resource.Quantity]():  {oam.PropertyTypeString, oam.PropertyTypeNumber},
	reflect.TypeFor[metav1.Duration]():    {oam.PropertyTypeString},
	reflect.TypeFor[metav1.Time]():        {oam.PropertyTypeString},
	reflect.TypeFor[metav1.MicroTime]():   {oam.PropertyTypeString},
	// Any value: not published (freeJSON), FieldsV1 aside, which is metadata's.
	reflect.TypeFor[apiextensionsv1.JSON](): nil,
	reflect.TypeFor[runtime.RawExtension](): nil,
	reflect.TypeFor[metav1.FieldsV1]():      nil,
}

// TestVMKinds_SelfDecodedTypesAreStated fails on a type under a VictoriaMetrics
// spec that reads its own JSON and is in no row of vmSelfDecoded, and holds what
// the schema gives for a row to the row.
func TestVMKinds_SelfDecodedTypesAreStated(t *testing.T) {
	unmarshaler := reflect.TypeFor[json.Unmarshaler]()
	seen, found := map[reflect.Type]bool{}, map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			// A named list or map with its own decoder is found as itself.
			if reflect.PointerTo(typ).Implements(unmarshaler) {
				break
			}
			typ = typ.Elem()
		}
		if seen[typ] {
			return
		}
		seen[typ] = true
		if reflect.PointerTo(typ).Implements(unmarshaler) {
			found[typ] = true
			if _, ok := vmSelfDecoded[typ]; !ok {
				t.Errorf("%s reads its own JSON, and vmSelfDecoded has no row for it", typ)
			}
		}
		// A time type holds time.Time, which its own decoder reads.
		isTime := typ == reflect.TypeFor[metav1.Time]() || typ == reflect.TypeFor[metav1.MicroTime]()
		if typ.Kind() == reflect.Struct && !isTime {
			for i := range typ.NumField() {
				if f := typ.Field(i); f.IsExported() {
					walk(f.Type)
				}
			}
		}
	}
	for _, typ := range vmSpecTypes {
		walk(typ)
	}
	for typ, types := range vmSelfDecoded {
		if !found[typ] {
			continue
		}
		if types == nil {
			if !freeJSON(typ) && typ != reflect.TypeFor[metav1.FieldsV1]() {
				t.Errorf("%s: published, and vmSelfDecoded says it is not", typ)
			}
			continue
		}
		node := apiSchema(typ, "A value.")
		got := node.Types
		if len(got) == 0 {
			got = []oam.PropertyType{node.Type}
		}
		if !slices.Equal(got, types) {
			t.Errorf("%s publishes the types %v, want %v", typ, got, types)
		}
	}
	// The two the schema reads apart from their Go kind must still be here.
	for _, typ := range []reflect.Type{reflect.TypeFor[vmv1beta1.BytesString](), reflect.TypeFor[vmv1beta1.StringOrArray]()} {
		if !found[typ] {
			t.Errorf("no spec holds %s: remove its case and its row", typ)
		}
	}
}

// vmMarks reads, by path, the sets and the required marks at and below node.
func vmMarks(path string, node oam.PropertySchema, sets map[string]string, required map[string]bool) {
	if len(node.Enum) > 0 {
		encoded, _ := json.Marshal(node.Enum)
		sets[path] = string(encoded)
	}
	if node.Required {
		required[path] = true
	}
	for name, field := range node.Properties {
		vmMarks(path+"."+name, field, sets, required)
	}
	if node.Items != nil {
		vmMarks(path+"[]", *node.Items, sets, required)
	}
	if node.AdditionalPropertiesSchema != nil {
		vmMarks(path+".*", *node.AdditionalPropertiesSchema, sets, required)
	}
}

// TestVMKinds_MarkWhatTheirOwnListRefuses holds that each field of a kind's own
// required list that its schema publishes is marked required there.
func TestVMKinds_MarkWhatTheirOwnListRefuses(t *testing.T) {
	for kind, kindRequired := range map[string]struct {
		required map[string]string
		handler  oam.PropertySchemaProvider
	}{
		"vl-single":              {vlSingleKindValue.required, &VLSingleHandler{}},
		"vl-agent":               {vlAgentKindValue.required, &VLAgentHandler{}},
		"vt-single":              {vtSingleKindValue.required, &VTSingleHandler{}},
		"vt-agent":               {vtAgentKindValue.required, &VTAgentHandler{}},
		"vm-anomaly":             {vmAnomalyKindValue.required, &VMAnomalyHandler{}},
		"vm-agent":               {vmAgentKindValue.required, &VMAgentHandler{}},
		"vm-alert":               {vmAlertKindValue.required, &VMAlertHandler{}},
		"vm-alertmanager":        {vmAlertmanagerKindValue.required, &VMAlertmanagerHandler{}},
		"vm-alertmanager-config": {vmAlertmanagerConfigKindValue.required, &VMAlertmanagerConfigHandler{}},
		"vm-auth":                {vmAuthKindValue.required, &VMAuthHandler{}},
		"vm-single":              {vmSingleKindValue.required, &VMSingleHandler{}},
		"vm-cluster":             {vmClusterKindValue.required, &VMClusterHandler{}},
		"vl-cluster":             {vlClusterKindValue.required, &VLClusterHandler{}},
		"vt-cluster":             {vtClusterKindValue.required, &VTClusterHandler{}},
		"vm-estimator":           {vmEstimatorKindValue.required, &VMEstimatorHandler{}},
	} {
		schema, published := kindRequired.handler.PropertySchema(), 0
		for _, path := range slices.Sorted(maps.Keys(kindRequired.required)) {
			node, ok := schemaNode(schema, path)
			if !ok {
				continue
			}
			published++
			if !node.Required {
				t.Errorf("%s: %s is refused left out, and is not marked required", kind, path)
			}
		}
		if published == 0 {
			t.Errorf("%s: the schema publishes no path of the kind's required list", kind)
		}
	}
}

// vmSharedSetsBefore and vmOwnSetsBefore are the fixed sets vm-anomaly and the
// log and trace instance kinds published before the fields below a property
// were: those all five published, and those of one kind.
var vmSharedSetsBefore = map[string]string{
	"containers[].imagePullPolicy":                   `["Always","IfNotPresent","Never",""]`,
	"containers[].restartPolicy":                     `["Always","Never","OnFailure",""]`,
	"containers[].terminationMessagePolicy":          `["File","FallbackToLogsOnError",""]`,
	"dnsPolicy":                                      `["ClusterFirstWithHostNet","ClusterFirst","Default","None",""]`,
	"image.pullPolicy":                               `["Always","IfNotPresent","Never",""]`,
	"initContainers[].imagePullPolicy":               `["Always","IfNotPresent","Never",""]`,
	"initContainers[].restartPolicy":                 `["Always","Never","OnFailure",""]`,
	"initContainers[].terminationMessagePolicy":      `["File","FallbackToLogsOnError",""]`,
	"securityContext.fsGroupChangePolicy":            `["OnRootMismatch","Always",""]`,
	"securityContext.procMount":                      `["Default","Unmasked",""]`,
	"securityContext.seLinuxChangePolicy":            `["Recursive","MountOption",""]`,
	"securityContext.supplementalGroupsPolicy":       `["Merge","Strict",""]`,
	"tolerations[].effect":                           `["NoSchedule","PreferNoSchedule","NoExecute",""]`,
	"tolerations[].operator":                         `["Exists","Equal","Lt","Gt",""]`,
	"topologySpreadConstraints[].nodeAffinityPolicy": `["Ignore","Honor",""]`,
	"topologySpreadConstraints[].nodeTaintsPolicy":   `["Ignore","Honor",""]`,
	"topologySpreadConstraints[].whenUnsatisfiable":  `["DoNotSchedule","ScheduleAnyway",""]`,
	"volumeMounts[].mountPropagation":                `["None","HostToContainer","Bidirectional",""]`,
	"volumeMounts[].recursiveReadOnly":               `["Disabled","IfPossible","Enabled",""]`,
}

var vmOwnSetsBefore = map[string]map[string]string{
	"vl-agent":   vmShardedSetsBefore,
	"vl-single":  vmClaimSetsBefore,
	"vm-anomaly": vmShardedSetsBefore,
	"vt-agent":   vmShardedSetsBefore,
	"vt-single":  vmClaimSetsBefore,
}

var vmShardedSetsBefore = map[string]string{
	"persistentVolumeClaimRetentionPolicy.whenDeleted": `["Retain","Delete",""]`,
	"persistentVolumeClaimRetentionPolicy.whenScaled":  `["Retain","Delete",""]`,
	"rollingUpdateStrategy":                            `["RollingUpdate","OnDelete","Recreate",""]`,
}

var vmClaimSetsBefore = map[string]string{
	"storage.accessModes[]": `["ReadWriteOnce","ReadOnlyMany","ReadWriteMany","ReadWriteOncePod",""]`,
	"storage.volumeMode":    `["Filesystem","Block",""]`,
}

// TestVMKinds_KeepSetsPublishedBefore holds that each of those sets is published
// with its values; a set lost from a declaration fails here.
func TestVMKinds_KeepSetsPublishedBefore(t *testing.T) {
	handlers := map[string]oam.PropertySchemaProvider{
		"vl-agent":   &VLAgentHandler{},
		"vl-single":  &VLSingleHandler{},
		"vm-anomaly": &VMAnomalyHandler{},
		"vt-agent":   &VTAgentHandler{},
		"vt-single":  &VTSingleHandler{},
	}
	for _, kind := range slices.Sorted(maps.Keys(vmOwnSetsBefore)) {
		is, required := map[string]string{}, map[string]bool{}
		for name, node := range handlers[kind].PropertySchema() {
			vmMarks(name, node, is, required)
		}
		for _, sets := range []map[string]string{vmSharedSetsBefore, vmOwnSetsBefore[kind]} {
			for _, path := range slices.Sorted(maps.Keys(sets)) {
				if is[path] != sets[path] {
					t.Errorf("%s %s: the set %s is now %q", kind, path, sets[path], is[path])
				}
			}
		}
	}
}

// TestVMKinds_SayAFieldListHoldsAList holds that a field list, a string the
// decode takes only where it holds a JSON list, says so before the operator's
// words.
func TestVMKinds_SayAFieldListHoldsAList(t *testing.T) {
	const path, want = "syslogSpec.tcpListeners[].streamFields", "A JSON list of strings, written as a string. StreamFields "
	for _, handler := range []oam.PropertySchemaProvider{&VLSingleHandler{}, &VLAgentHandler{}} {
		node, ok := schemaNode(handler.PropertySchema(), path)
		if !ok || node.Type != oam.PropertyTypeString || !strings.HasPrefix(node.Description, want) {
			t.Errorf("%T %s: published %t, type %q, description %q", handler, path, ok, node.Type, node.Description)
		}
	}
}

// TestVMKinds_KeepSetsAndMarks holds what publishing the fields below a property
// adds to the declared schema: every declared set and mark stays, a set the
// declaration lacks is one the CRD has at that path, and a mark it lacks is one
// of a path the kind refuses when left out (nestedRequiredPaths). A value outside
// an added set, a logLevel, is newly refused.
func TestVMKinds_KeepSetsAndMarks(t *testing.T) {
	t.Parallel()
	handlers := map[string]interface {
		oam.PropertySchemaProvider
		declaredSchema() map[string]oam.PropertySchema
	}{
		"vl-single":              &VLSingleHandler{},
		"vl-agent":               &VLAgentHandler{},
		"vt-single":              &VTSingleHandler{},
		"vt-agent":               &VTAgentHandler{},
		"vm-anomaly":             &VMAnomalyHandler{},
		"vm-agent":               &VMAgentHandler{},
		"vm-alert":               &VMAlertHandler{},
		"vm-alertmanager":        &VMAlertmanagerHandler{},
		"vm-alertmanager-config": &VMAlertmanagerConfigHandler{},
		"vm-auth":                &VMAuthHandler{},
		"vm-single":              &VMSingleHandler{},
		"vm-cluster":             &VMClusterHandler{},
		"vl-cluster":             &VLClusterHandler{},
		"vt-cluster":             &VTClusterHandler{},
		"vm-estimator":           &VMEstimatorHandler{},
		"vm-distributed":         &VMDistributedHandler{},
		"vl-distributed":         &VLDistributedHandler{},
	}
	for kind, typ := range apiDepthKinds {
		if _, ok := handlers[kind]; !ok && strings.HasPrefix(typ.PkgPath(), vmTypesPrefix) {
			t.Errorf("%s has no handler here", kind)
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(handlers)) {
		handler := handlers[kind]
		was, wasRequired := map[string]string{}, map[string]bool{}
		for name, node := range handler.declaredSchema() {
			vmMarks(name, node, was, wasRequired)
		}
		is, isRequired := map[string]string{}, map[string]bool{}
		published := handler.PropertySchema()
		encoded, err := json.Marshal(published)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		t.Logf("%s: %d bytes of compact JSON", kind, len(encoded))
		for name, node := range published {
			vmMarks(name, node, is, isRequired)
		}
		for path, set := range was {
			if is[path] != set {
				t.Errorf("%s %s: the set %s is now %q", kind, path, set, is[path])
			}
		}
		for path := range is {
			if _, ok := was[path]; ok {
				continue
			}
			if !slices.Contains(crdSetPaths[kind], path) && !slices.Contains(crdSetPaths[kind], strings.TrimSuffix(path, "[]")) {
				t.Errorf("%s %s: a set the CRD does not have: %s", kind, path, is[path])
			}
		}
		sets := 0
		for _, path := range crdSetPaths[kind] {
			node, ok := schemaNode(published, path)
			if !ok {
				continue
			}
			sets++
			if len(node.Enum) == 0 && (node.Items == nil || len(node.Items.Enum) == 0) {
				t.Errorf("%s %s: the CRD has a set, and none is published", kind, path)
			}
		}
		if sets == 0 && len(crdSetPaths[kind]) > 0 {
			t.Errorf("%s: the schema publishes no path the CRD has a set at", kind)
		}
		for path := range wasRequired {
			if !isRequired[path] {
				t.Errorf("%s %s: no longer required", kind, path)
			}
		}
		listed := map[string]bool{}
		for path := range nestedRequiredPaths(kind) {
			// vmMarks writes a map's value as ".*".
			listed[strings.ReplaceAll(path, "{}", ".*")] = true
		}
		for path := range isRequired {
			if !wasRequired[path] && !listed[path] {
				t.Errorf("%s %s: newly required, and nestedRequiredPaths does not list it", kind, path)
			}
		}
	}
}
