package components

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file holds what the kind components of the mariadb-operator API
// (k8s.mariadb.com/v1alpha1, operator release 26.10.2) share
// (go-kure/launcher#1819): mariadb, mariadb-backup, mariadb-physicalbackup,
// mariadb-restore and mariadb-sqljob. Each is a policyHeldKind, since each is
// a pod the operator starts: the MariaDB's instances, and the Job a backup, a
// restore or a SQL job runs.
//
// The operator's API types hold the pod fields flat on the spec, and some of
// them nested (the sub-objects that run a Job of their own, a volume claim
// template, a host path volume). The environment policy is therefore applied
// by one walk of the decoded value (mariadbWalk), which holds every place of
// a type the policy has a dimension for, wherever it sits, so a field the
// operator adds below an existing object is held without an edit here:
//
//   - every ResourceRequirements: the cpu and memory limits and requests;
//   - every SecurityContext: privileged, and the capabilities it adds;
//   - every HostPathVolumeSource: refused unless the policy allows host paths;
//   - every PersistentVolumeClaimSpec: its storage request, and the size of
//     a Storage;
//   - the image of the MariaDB, of each init and sidecar container, of the
//     metrics exporter and of the agent and init container of replication
//     and of galera (mariadbImages), and the replica count of the MariaDB.
//
// The bounds the schema declares are derived from the same types
// (mariadbBounds), so a class is declared where, and only where, the walk can
// raise it. TestMariadbKinds_WalkPlaces pins the places the walk reaches per
// kind, so that a dependency bump that adds one shows as a failing test and
// is read, not missed.
//
// Not held, since the policy has no dimension for it or the type has no field
// that carries it: the PodSecurityContext (the operator's type has no
// windowsOptions, so no hostProcess switch; the rest has no dimension);
// emptyDir sizeLimit (node ephemeral storage, as for the pod kinds); the images
// a job pod runs, which are the operator's own, chosen in the operator's
// configuration, and the referenced MariaDB's, so launcher's registry policy
// does not see them (as it does not see the VolSync movers'); and the
// operator's admission webhooks and controller code, which were not read.
// Whether a field reaches a pod is judged from the CRD and the operator's
// builder source.

// mariadbGroupName and mariadbVersionName are the group and version of every
// kind of this file.
const (
	mariadbGroupName   = "k8s.mariadb.com"
	mariadbVersionName = "v1alpha1"
)

// mariadbKind is the GroupKind of one of the operator's kinds.
func mariadbKind(kind string) schema.GroupKind {
	return schema.GroupKind{Group: mariadbGroupName, Kind: kind}
}

// mariadbNamespaced is the declaration (oam.KindScopeDeclarer) of the kind a
// handler emits: all five are namespaced in the operator's CRDs. kure's scope
// table does not hold them, so without the declaration the object kind check
// takes them as of unknown scope and refuses them under a policy that forbids
// cluster-scoped objects. The registry marks the declaration trusted
// (registry.DeclareTypes).
func mariadbNamespaced(kind string) (schema.GroupKind, apiextv1.ResourceScope) {
	return mariadbKind(kind), apiextv1.NamespaceScoped
}

// The label selectors of the operator's types, which the generated required
// lists hold to a key and an operator per expression
// (TestLabelSelectorKinds_CoverEverySelector reads the types for them). The
// persistent volume claim a job names is a claim spec, whose selector is one;
// the MariaDB holds the same in its claims and in its spread constraints.
var (
	mariadbRequiredText = labelSelectorRequired(
		"bootstrapFrom.stagingStorage.persistentVolumeClaim.selector",
		"galera.config.volumeClaimTemplate.selector",
		"storage.volumeClaimTemplate.selector",
		"topologySpreadConstraints[].labelSelector",
		"volumes[].ephemeral.volumeClaimTemplate.selector")
	mariadbBackupRequiredText = labelSelectorRequired(
		"stagingStorage.persistentVolumeClaim.selector",
		"storage.persistentVolumeClaim.selector")
	mariadbRestoreRequiredText = labelSelectorRequired("stagingStorage.persistentVolumeClaim.selector")
)

// mariadbJobNotes say what the policy does to the properties the four job kinds
// (backup, physicalbackup, restore, sqljob) share.
var mariadbJobNotes = map[string]string{
	"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
	"securityContext": "privileged and the capabilities it adds are held to the policy.",
	"storage":         "The storage request of a persistentVolumeClaim is held to the policy's storage maximum; a hostPath volume is refused unless the policy allows host paths.",
	"stagingStorage":  "The storage request of a persistentVolumeClaim is held to the policy's storage maximum; a hostPath volume is refused unless the policy allows host paths.",
	"volume":          "A hostPath volume is refused unless the policy allows host paths.",
}

// mariadbJobZeros is the defaulted-zero list of the job kinds. Each field
// below is omitted by the operator's type when zero or empty, and a default
// then takes its place: backoffLimit 5, which would run a SqlJob again that its
// author meant to run once (the operator's own SetDefaults), restartPolicy
// OnFailure and logLevel info (the CRD), and a compression of none (the
// operator's own SetDefaults, for a Backup and a PhysicalBackup that is not of
// volume snapshots). An authored 0 or "" cannot be carried, so it is refused.
// A kind lists only the fields its spec has.
func mariadbJobZeros(fields ...string) defaultedZeroFields {
	all := map[string]string{"backoffLimit": "5", "restartPolicy": "OnFailure", "logLevel": "info", "compression": "none"}
	out := make(map[string]string, len(fields))
	for _, f := range fields {
		out[f] = all[f]
	}
	return defaultedZeroFields{api: "mariadb-operator", defaulter: "operator", fields: out}
}

// mariadbInstanceZeros is the defaulted-zero list of a MariaDB: the operator's
// type omits a zero replica count, port and maintenance drain grace period, and
// the CRD then gives 1 instance, port 3306 and a drain after 30 seconds, which
// would delay a drain its author asked to be immediate. With the job kinds'
// backoffLimit (the operator's own defaulting fills it on a Backup and a
// PhysicalBackup) these are every integer the CRDs of the five kinds default to a
// non-zero value.
var mariadbInstanceZeros = defaultedZeroFields{
	api: "mariadb-operator", defaulter: "operator",
	fields: map[string]string{
		"replicas": "1", "port": "3306", "maintenance.drainGracePeriodSeconds": "30",
		"image": "the image the operator is configured with",
		// The CRD's defaults of three service types, the update strategy and the
		// log level of a bootstrap, and the content type the operator derives from
		// the bootstrap's references.
		"service.type": `"ClusterIP"`, "primaryService.type": `"ClusterIP"`, "secondaryService.type": `"ClusterIP"`,
		"updateStrategy.type":    `"ReplicasFirstPrimaryLast"`,
		"bootstrapFrom.logLevel": `"info"`,
	},
}

// mariadbZerosOf is the defaulted-zero list for a decoded MariaDB: the instance
// list, and the values the operator fills only where a section is enabled: the
// metrics exporter's port (9104), the agent's port and probePort (5555, 5566) of
// an enabled Galera or replication, and an enabled Galera's replicaThreads (1)
// (MariaDB.SetDefaults, Galera.SetDefaults, operator 26.10.2). These are every
// integer a SetDefaults of the MariaDB chain fills over a zero; a pointer field
// is not one, since a zero behind a pointer is carried.
func mariadbZerosOf(spec *mdbv1.MariaDBSpec) defaultedZeroFields {
	fields := maps.Clone(mariadbInstanceZeros.fields)
	const operatorUsername = `"mariadb-operator"`
	const operatorImage = "the image the operator is configured with"
	// A bootstrap from a point in time recovery is returned from before the content
	// type is derived (BootstrapFrom.SetDefaults), so only the others are held.
	if b := spec.BootstrapFrom; b != nil && b.PointInTimeRecoveryRef == nil {
		fields["bootstrapFrom.backupContentType"] = "Logical or Physical, from the bootstrap's reference"
	}
	if m := spec.Metrics; m != nil && m.Enabled {
		fields["metrics.exporter.port"] = "9104"
		fields["metrics.exporter.image"] = operatorImage
		fields["metrics.username"] = "the metrics user the operator names"
	}
	if g := spec.Galera; g != nil && g.Enabled {
		fields["galera.agent.image"] = operatorImage
		fields["galera.agent.port"] = "5555"
		fields["galera.agent.probePort"] = "5566"
		fields["galera.replicaThreads"] = "1"
		fields["galera.sst"] = `"mariabackup"`
		fields["galera.galeraLibPath"] = "the library path the operator is configured with"
		if b := g.Agent.BasicAuth; b != nil && b.Enabled {
			fields["galera.agent.basicAuth.username"] = operatorUsername
		}
	}
	if r := spec.Replication; r != nil && r.Enabled {
		fields["replication.agent.image"] = operatorImage
		fields["replication.agent.port"] = "5555"
		fields["replication.agent.probePort"] = "5566"
		if b := r.Agent.BasicAuth; b != nil && b.Enabled {
			fields["replication.agent.basicAuth.username"] = operatorUsername
		}
	}
	return defaultedZeroFields{api: mariadbInstanceZeros.api, defaulter: mariadbInstanceZeros.defaulter, fields: fields}
}

// withMariadbRefDefault returns component with `mariaDbRef.waitForIt` set to the
// CRD's default, true, where the document leaves it out or writes null. The
// operator's MariaDBRef encodes waitForIt whatever it holds (no omitempty), so a
// reference that left it out would reach the API server as false, over the
// default the API server would have applied. An authored value, false included,
// is carried as written.
//
// The properties are read as the JSON the strict decode reads (jsonProperties),
// so a typed map or collection is seen as it will be decoded, and a value that
// does not serialize is left for the decode to refuse. Where a key is spelled
// twice the component is returned as it is, for the decode to refuse the pair.
// The document is not changed: the component and the reference are copied.
//
// The second result says whether a value was filled, which the job kinds report
// as a built-in default (mariadbJobConfig).
func withMariadbRefDefault(component *oam.Component) (*oam.Component, bool) {
	_, raw, err := jsonProperties(component.Properties)
	if err != nil {
		return component, false
	}
	// The decode drops a null and finds no pair among nulls, so the reference is
	// the one spelling that holds a value; two that do are the decode's to refuse.
	var refKey string
	var ref map[string]any
	for key, value := range raw {
		if !strings.EqualFold(key, "mariaDbRef") || value == nil {
			continue
		}
		if ref != nil {
			return component, false
		}
		var ok bool
		if ref, ok = value.(map[string]any); !ok {
			return component, false
		}
		refKey = key
	}
	if ref == nil {
		return component, false
	}
	filled := maps.Clone(ref)
	for key, value := range ref {
		if !strings.EqualFold(key, "waitForIt") {
			continue
		}
		if value != nil {
			// An authored value, or two spellings one of which holds one: the
			// strict decode carries the value or refuses the pair.
			return component, false
		}
		// A null is absence at every depth (the package's null contract), a
		// pair of them included: the decode finds no ambiguity in nulls.
		delete(filled, key)
	}
	filled["waitForIt"] = true
	copied := *component
	copied.Properties = maps.Clone(raw)
	copied.Properties[refKey] = filled
	return &copied, true
}

// refuseZeroMaxRetention refuses an authored zero `maxRetention` on a Backup or
// a PhysicalBackup. Unlike the omitted fields, a zero duration is encoded, but the
// operator's SetDefaults reads the zero metav1.Duration as unset and gives it 30
// days (Backup.SetDefaults and PhysicalBackup.SetDefaults, operator 26.10.2), so
// an author who wrote 0s gets a retention of a month. The properties are read as
// the JSON the strict decode reads (jsonProperties); a value that is not a
// duration is the decode's to refuse.
func refuseZeroMaxRetention(component *oam.Component) error {
	if _, raw, err := jsonProperties(component.Properties); err == nil {
		for key, value := range raw {
			if !strings.EqualFold(key, "maxRetention") {
				continue
			}
			if s, ok := value.(string); ok {
				if d, perr := time.ParseDuration(s); perr == nil && d == 0 {
					return errors.Errorf("%s: %q cannot be carried by the mariadb-operator API types (the operator reads a zero duration as unset, so it would apply its default of 30 days); name a duration above zero", key, s)
				}
			}
		}
	}
	return nil
}

// refuseEmptyInitContainerImages refuses an authored empty `image` of the init
// container of an enabled Galera or replication. The operator's InitContainer
// encodes its image whatever it holds, so the empty string is carried, and the
// operator's SetDefaults then fills the whole init container with its own image
// when it is zero (Galera.SetDefaults, Replication.SetDefaults, operator
// 26.10.2) and leaves an empty image in a pod when it is not. The properties are
// read as the JSON the strict decode reads (jsonProperties).
func refuseEmptyInitContainerImages(component *oam.Component) error {
	_, raw, err := jsonProperties(component.Properties)
	if err != nil {
		// A value that does not serialize is the strict decode's to refuse.
		raw = nil
	}
	// The strict decode finds no pair among nulls and drops a null, so the key
	// is read through the one spelling that holds a value, as withMariadbRefDefault
	// reads it; two that hold values are the decode's to refuse.
	valueOf := func(m map[string]any, name string) any {
		for key, value := range m {
			if strings.EqualFold(key, name) && value != nil {
				return value
			}
		}
		return nil
	}
	section := func(name string) map[string]any {
		m, _ := valueOf(raw, name).(map[string]any)
		return m
	}
	child := valueOf
	for _, name := range []string{"galera", "replication"} {
		s := section(name)
		if enabled, _ := child(s, "enabled").(bool); !enabled {
			continue
		}
		init, _ := child(s, "initContainer").(map[string]any)
		if image, isString := child(init, "image").(string); isString && image == "" {
			return errors.Errorf("%s.initContainer.image: \"\" cannot be carried by the mariadb-operator API types (it names no image, and the operator fills the image it is configured with only when the whole init container is empty); leave it out or name an image", name)
		}
	}
	return nil
}

// mariadbJobConfig decodes a job kind's component into its config, after
// withMariadbRefDefault, and records the waitForIt fill, where one was made, on
// the config as a built-in default: launcher supplied the value, so provenance
// names it (oam.BuiltinDefaultReporter). An authored value is never reported.
func mariadbJobConfig(kind string, config func(*oam.Component) (stack.ApplicationConfig, error), component *oam.Component) (stack.ApplicationConfig, error) {
	if kind == "mariadb-backup" || kind == "mariadb-physicalbackup" {
		if err := refuseZeroMaxRetention(component); err != nil {
			return nil, err
		}
	}
	filled, didFill := withMariadbRefDefault(component)
	cfg, err := config(filled)
	if err != nil || !didFill {
		return cfg, err
	}
	rec, ok := cfg.(interface{ addBuiltin(oam.BuiltinDefault) })
	if !ok {
		return nil, errors.Errorf("internal: a %s config cannot record a built-in default (%T)", kind, cfg)
	}
	rec.addBuiltin(oam.BuiltinDefault{Path: "mariaDbRef.waitForIt", Ref: kind + ".mariaDbRef.waitForIt"})
	return cfg, nil
}

// mariadbGaleraConfigClaim is the claim the operator gives the configuration of
// an enabled Galera that reuses no storage volume, when the document names none
// (GaleraConfig.SetDefaults in operator 26.10.2). The storage maximum is held
// against it as against an authored claim.
const mariadbGaleraConfigClaim = "100Mi"

// mariadbTypeMeta is the type of an object of the operator's API.
func mariadbTypeMeta(kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: mariadbGroupName + "/" + mariadbVersionName, Kind: kind}
}

// mariadbProp is one top-level property of a spec as the CRD declares it: its
// name, its type ("string", "integer", "boolean", "number", "object",
// "intorstring", or "array:<item type>") and the first sentence of its
// description. The tables are read from the release's CRD bundle by the
// command in mariadb_schema_table.go.
type mariadbProp struct {
	name, typ, desc string
	// required says the CRD lists the property as required of the spec.
	required bool
}

// mariadbSchema returns the properties of one kind, each by its json name. notes
// adds the sentence that says what the environment policy does to a property.
func mariadbSchema(kind string, props []mariadbProp, notes map[string]string) map[string]oam.PropertySchema {
	const decoded = " Decoded strictly into the mariadb-operator API type: see the %s reference of the operator."
	out := make(map[string]oam.PropertySchema, len(props))
	for _, p := range props {
		desc := fmt.Sprintf("%s spec.%s: %s", kind, p.name, p.desc)
		if note := notes[p.name]; note != "" {
			desc += " " + note
		}
		var s oam.PropertySchema
		switch {
		case p.typ == "intorstring":
			s = oam.PropertySchema{Types: intOrStringTypes()}
		case p.typ == "object":
			s = oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true}
			desc += fmt.Sprintf(decoded, kind+"Spec")
		case strings.HasPrefix(p.typ, "array:"):
			item := oam.PropertySchema{Type: oam.PropertyType(strings.TrimPrefix(p.typ, "array:")), Description: "One element."}
			if item.Type == oam.PropertyTypeObject {
				item.AdditionalProperties = true
			}
			s = oam.PropertySchema{Type: oam.PropertyTypeArray, Items: &item}
			if item.Type == oam.PropertyTypeObject {
				desc += fmt.Sprintf(decoded, kind+"Spec")
			}
		default:
			s = oam.PropertySchema{Type: oam.PropertyType(p.typ)}
		}
		s.Description = desc
		s.Required = p.required
		out[p.name] = s
	}
	return out
}

// mariadbPkg is the package path of the operator's API types: the walk
// descends only into types of it.
var mariadbPkg = reflect.TypeFor[mdbv1.MariaDB]().PkgPath()

var (
	mariadbResourcesType = reflect.TypeFor[mdbv1.ResourceRequirements]()
	mariadbSecurityType  = reflect.TypeFor[mdbv1.SecurityContext]()
	mariadbHostPathType  = reflect.TypeFor[mdbv1.HostPathVolumeSource]()
	mariadbClaimType     = reflect.TypeFor[mdbv1.PersistentVolumeClaimSpec]()
	mariadbStorageType   = reflect.TypeFor[mdbv1.Storage]()
)

// mariadbFields calls visit for each field of the struct type t that the walk
// reads, with the json name of the field ("" for an inline one, whose fields
// are the struct's own), the field and its value in v when v is valid.
func mariadbFields(t reflect.Type, v reflect.Value, visit func(name string, f reflect.StructField, fv reflect.Value) error) error {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" && !slices.Contains(strings.Split(opts, ","), "inline") && !f.Anonymous {
			name = f.Name
		}
		var fv reflect.Value
		if v.IsValid() {
			fv = v.Field(i)
		}
		if err := visit(name, f, fv); err != nil {
			return err
		}
	}
	return nil
}

// mariadbOwned reports whether the walk descends into t: a struct of the
// operator's API package.
func mariadbOwned(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.PkgPath() == mariadbPkg
}

// mariadbJoin appends a field name to a path.
func mariadbJoin(path, name string) string {
	switch {
	case name == "":
		return path
	case path == "":
		return name
	}
	return path + "." + name
}

// mariadbPlace is one place of a spec the walk holds to the policy.
type mariadbPlace struct {
	// path is the place's path below the spec, with [] for a list element.
	path string
	// class is what the policy refuses there.
	class oam.RefusalClass
}

// mariadbWalk walks the value v of a spec type, calling place for each place
// the policy holds, with its path and a function that holds it. A nil value
// walks the type alone (the places it can reach), for the bounds and the
// inventory test.
func mariadbWalk(p oam.Policy, t reflect.Type, v reflect.Value, path string, place func(p mariadbPlace, hold func() error) error) error {
	switch t.Kind() {
	case reflect.Pointer:
		if v.IsValid() {
			if v.IsNil() {
				return nil
			}
			v = v.Elem()
		}
		return mariadbWalk(p, t.Elem(), v, path, place)
	case reflect.Slice:
		if !v.IsValid() {
			return mariadbWalk(p, t.Elem(), v, path+"[]", place)
		}
		for i := range v.Len() {
			if err := mariadbWalk(p, t.Elem(), v.Index(i), fmt.Sprintf("%s[%d]", path, i), place); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
		if !mariadbOwned(t) {
			return nil
		}
	default:
		return nil
	}
	val := func() any {
		if v.IsValid() {
			return v.Interface()
		}
		return nil
	}
	switch t {
	case mariadbResourcesType:
		return place(mariadbPlace{path, oam.RefusalResourceMaximum}, func() error {
			r := val().(mdbv1.ResourceRequirements)
			return enforceMaxContainerResources(corev1.ResourceRequirements{Limits: r.Limits, Requests: r.Requests}, p)
		})
	case mariadbSecurityType:
		if err := place(mariadbPlace{path, oam.RefusalPrivileged}, func() error {
			sc := val().(mdbv1.SecurityContext)
			return enforcePrivileged(&corev1.SecurityContext{Privileged: sc.Privileged}, p.AllowPrivileged())
		}); err != nil {
			return err
		}
		return place(mariadbPlace{path, oam.RefusalContainerCapability}, func() error {
			sc := val().(mdbv1.SecurityContext)
			return enforceContainerCapabilities(&corev1.SecurityContext{Capabilities: sc.Capabilities},
				p.AllowedContainerCapabilities(), p.ForbiddenContainerCapabilities())
		})
	case mariadbHostPathType:
		return place(mariadbPlace{path, oam.RefusalHostPath}, func() error {
			h := val().(mdbv1.HostPathVolumeSource)
			volume := corev1.Volume{Name: "host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: h.Path}}}
			return enforceHostPathVolumes([]corev1.Volume{volume}, p.AllowHostPathVolumes())
		})
	case mariadbClaimType:
		return place(mariadbPlace{path, oam.RefusalStorageMaximum}, func() error {
			c := val().(mdbv1.PersistentVolumeClaimSpec)
			q, ok := c.Resources.Requests[corev1.ResourceStorage]
			if !ok {
				return nil
			}
			return enforceMaxStorageAt(q.String(), p.MaxStorageSize(), "resources.requests.storage")
		})
	case mariadbStorageType:
		if err := place(mariadbPlace{path, oam.RefusalStorageMaximum}, func() error {
			s := val().(mdbv1.Storage)
			if s.Size == nil {
				return nil
			}
			return enforceMaxStorageAt(s.Size.String(), p.MaxStorageSize(), "size")
		}); err != nil {
			return err
		}
	}
	return mariadbFields(t, v, func(name string, f reflect.StructField, fv reflect.Value) error {
		return mariadbWalk(p, f.Type, fv, mariadbJoin(path, name), place)
	})
}

// enforceMariadbWalk holds every place of spec (a pointer to a spec type) to
// p, in the order of the type's fields, and returns the first refusal.
func enforceMariadbWalk(spec any, p oam.Policy) error {
	v := reflect.ValueOf(spec)
	return mariadbWalk(p, v.Type(), v, "", func(pl mariadbPlace, hold func() error) error {
		if err := hold(); err != nil {
			return errors.Wrap(err, strings.TrimPrefix(pl.path, "."))
		}
		return nil
	})
}

// mariadbWalkPlaces returns the places the walk reaches below the spec type of
// t, by path, each with the classes it can raise, sorted.
func mariadbWalkPlaces(t reflect.Type) []string {
	byPath := map[string][]string{}
	_ = mariadbWalk(nil, reflect.PointerTo(t), reflect.Value{}, "", func(pl mariadbPlace, _ func() error) error {
		byPath[pl.path] = append(byPath[pl.path], string(pl.class))
		return nil
	})
	var out []string
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		out = append(out, path+": "+strings.Join(slices.Sorted(slices.Values(byPath[path])), ","))
	}
	return out
}

// mariadbBounds returns the bounds of a kind whose spec type is t: for each
// top-level property, the classes the walk can raise below it, plus the
// classes of the images and the replica count (extra, by property).
func mariadbBounds(t reflect.Type, extra map[string][]oam.RefusalClass) map[string][]oam.RefusalClass {
	classes := map[string]map[oam.RefusalClass]bool{}
	add := func(prop string, class oam.RefusalClass) {
		if classes[prop] == nil {
			classes[prop] = map[oam.RefusalClass]bool{}
		}
		classes[prop][class] = true
	}
	_ = mariadbFields(t, reflect.Value{}, func(name string, f reflect.StructField, _ reflect.Value) error {
		if name == "" {
			// An inline struct: its fields are top-level properties.
			return mariadbFields(f.Type, reflect.Value{}, func(inner string, g reflect.StructField, _ reflect.Value) error {
				return mariadbTop(inner, g.Type, add)
			})
		}
		return mariadbTop(name, f.Type, add)
	})
	for prop, list := range extra {
		for _, class := range list {
			add(prop, class)
		}
	}
	out := make(map[string][]oam.RefusalClass, len(classes))
	for prop, set := range classes {
		out[prop] = slices.Sorted(maps.Keys(set))
	}
	return out
}

// mariadbTop adds the classes the walk can raise below one top-level property.
func mariadbTop(prop string, t reflect.Type, add func(prop string, class oam.RefusalClass)) error {
	return mariadbWalk(nil, t, reflect.Value{}, prop, func(pl mariadbPlace, _ func() error) error {
		add(prop, pl.class)
		return nil
	})
}

// mariadbImage is one place that names an image the kubelet pulls.
type mariadbImage struct {
	field string
	ref   string
	// chosen says the operator chooses the image when ref is empty: the
	// section that runs it is enabled and the document names no image for it.
	chosen bool
	// required says the field must name an image whatever else is set: a
	// container the document lists runs the image it names, and the operator
	// chooses none for it.
	required bool
}

// mariadbImages returns the images a MariaDB names, or leaves to the operator:
// the instance image, each init and sidecar container, the metrics exporter
// when metrics are enabled, and the agent and init container of replication
// and of galera when either is enabled.
func mariadbImages(spec *mdbv1.MariaDBSpec) []mariadbImage {
	images := []mariadbImage{{"image", spec.Image, true, false}}
	for i, c := range spec.InitContainers {
		images = append(images, mariadbImage{fmt.Sprintf("initContainers[%d].image", i), c.Image, false, true})
	}
	for i, c := range spec.SidecarContainers {
		images = append(images, mariadbImage{fmt.Sprintf("sidecarContainers[%d].image", i), c.Image, false, true})
	}
	if m := spec.Metrics; m != nil {
		images = append(images, mariadbImage{"metrics.exporter.image", m.Exporter.Image, m.Enabled, false})
	}
	if r := spec.Replication; r != nil {
		images = append(images,
			mariadbImage{"replication.agent.image", r.Agent.Image, r.Enabled, false},
			mariadbImage{"replication.initContainer.image", r.InitContainer.Image, r.Enabled, false})
	}
	if g := spec.Galera; g != nil {
		images = append(images,
			mariadbImage{"galera.agent.image", g.Agent.Image, g.Enabled, false},
			mariadbImage{"galera.initContainer.image", g.InitContainer.Image, g.Enabled, false})
	}
	return images
}

// mariadbImageReferences lists the images a MariaDB names, for the
// Transformer's reading of them at the policy's level.
func mariadbImageReferences(spec *mdbv1.MariaDBSpec) []oam.ImageReference {
	var refs []oam.ImageReference
	for _, im := range mariadbImages(spec) {
		if im.ref != "" {
			refs = append(refs, oam.ImageReference{Field: im.field, Reference: im.ref})
		}
	}
	return refs
}

// refuseAutoUpdatedDigests refuses, at the digest level, an enabled Galera or
// replication whose images the operator rewrites: with updateStrategy
// autoUpdateDataPlane true it sets the agent and init container images to the
// tag or digest of its own configured image (docker.SetTagOrDigest, operator
// 26.10.2), which the build never sees, so a pinned digest can come out as a tag.
func refuseAutoUpdatedDigests(spec *mdbv1.MariaDBSpec, level oam.ImageReferenceLevel) error {
	if level != oam.ImageLevelDigest || spec.UpdateStrategy.AutoUpdateDataPlane == nil || !*spec.UpdateStrategy.AutoUpdateDataPlane {
		return nil
	}
	for _, section := range []struct {
		name    string
		enabled bool
	}{
		{"galera", spec.Galera != nil && spec.Galera.Enabled},
		{"replication", spec.Replication != nil && spec.Replication.Enabled},
	} {
		if section.enabled {
			return errors.Errorf("updateStrategy.autoUpdateDataPlane: true with %s.enabled: true, which the image policy requires digests for, but the mariadb-operator then sets the %s agent and init container images to the tag or digest of its own configured image, so a pinned digest can become a tag; leave autoUpdateDataPlane off", section.name, section.name)
		}
	}
	return nil
}

// validateMariadbImages holds each named image to level, and refuses a listed
// container that names none: an authored empty image passes the required-field
// check, since the key is there, and would otherwise reach no later check.
func validateMariadbImages(spec *mdbv1.MariaDBSpec, level oam.ImageReferenceLevel) error {
	if err := refuseAutoUpdatedDigests(spec, level); err != nil {
		return err
	}
	for _, im := range mariadbImages(spec) {
		if im.ref == "" {
			if im.required {
				// The words of the generated required list, which refuses a container
				// that leaves the key out: the operator chooses no image for a
				// container the document lists.
				return errors.Errorf("%s: required (%s)", im.field, fmt.Sprintf(generatedRequiresField, kindRequiredAPI["mariadb"]))
			}
			continue
		}
		if err := ValidateImageRefAt(im.ref, level); err != nil {
			return errors.Wrap(err, im.field)
		}
	}
	return nil
}

// refuseMariadbOperatorImage refuses, under a non-empty registry allowlist, an
// image the document leaves to the operator: the build never sees the image
// the operator then chooses, so no allowlist can hold it.
func refuseMariadbOperatorImage(path string, allowed []string) error {
	return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("%s: unset, so the mariadb-operator chooses the image the pods run, which the allowed registries %v cannot hold; name an image from one of them", path, allowed))
}

// enforceMariadbGaleraConfigClaim holds the claim the operator gives the
// configuration of an enabled Galera to the storage maximum where the document
// names none (mariadbGaleraConfigClaim). The walk sees only a claim the
// document writes, and the default is the operator's, applied after the build;
// it is checked from a constant, so the emitted spec is not changed.
func enforceMariadbGaleraConfigClaim(spec *mdbv1.MariaDBSpec, p oam.Policy) error {
	g := spec.Galera
	if g == nil || !g.Enabled || g.Config.VolumeClaimTemplate != nil || (g.Config.ReuseStorageVolume != nil && *g.Config.ReuseStorageVolume) {
		return nil
	}
	err := enforceMaxStorageAt(mariadbGaleraConfigClaim, p.MaxStorageSize(), "resources.requests.storage (the operator's default claim)")
	return errors.Wrap(err, "galera.config.volumeClaimTemplate")
}

// enforceMariadb holds a MariaDB to the policy: its replica count, its images
// and every place of the walk.
func enforceMariadb(spec *mdbv1.MariaDBSpec, p oam.Policy) error {
	// A left-out count is the operator's default of 1 (an authored 0 is refused
	// at the decode, mariadbInstanceZeros), which the maximum is held against.
	replicas := spec.Replicas
	if replicas == 0 {
		replicas = 1
	}
	if err := enforceMaxReplicas(replicas, p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "replicas")
	}
	if err := enforceMariadbGaleraConfigClaim(spec, p); err != nil {
		return err
	}
	allowed := p.AllowedRegistries()
	for _, im := range mariadbImages(spec) {
		switch {
		case im.ref != "":
			if err := enforceAllowedRegistries(im.ref, allowed); err != nil {
				return errors.Wrap(err, im.field)
			}
		case im.chosen && len(allowed) > 0:
			return refuseMariadbOperatorImage(im.field, allowed)
		}
	}
	return enforceMariadbWalk(spec, p)
}
