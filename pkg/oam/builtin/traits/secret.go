package traits

import (
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	"github.com/go-kure/kure/pkg/kubernetes/externalsecrets"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// secretTraitType is the secret trait type.
const secretTraitType = "secret"

const (
	// maxSecretTraitName keeps the volume names secret-<name> and
	// secret-<name>-optional within a DNS label.
	maxSecretTraitName = 47
	// secretRefreshInterval is how often the operator reads the store again.
	secretRefreshInterval = time.Hour
	secretStoreType       = "external-secrets.io/v1/ClusterSecretStore"
)

// SecretHandler handles OAM secret traits (go-kure/launcher#2078): which secret
// a component reads, and how. The trait holds no value.
//
// The Secret is named `secretName`, else `<application>-<name>`. Where the
// Cluster Profile has a secret store, the trait writes one ExternalSecret of
// that name, which the External Secrets operator fills the Secret from; where
// it has none, the trait writes nothing for the Secret and whoever runs the
// application creates it. Either way each key with `env` or `file` is read from
// that Secret by the workload the trait targets (target.go).
//
// Several components may declare one secret: what defines the Secret must be
// equal in every declaration, and how each reads it may differ. They share one
// ExternalSecret, which belongs to the application and goes in the bundle of the
// first declaration.
//
// The one other form is the Secret of a helm component's secretValues, whose
// values a lowering rule gives the trait beside its properties
// (oam.Trait.SetLiteralSecretData, secret_literal.go).
type SecretHandler struct{}

// CanHandle returns true for the secret trait type.
func (h *SecretHandler) CanHandle(traitType string) bool {
	return traitType == secretTraitType
}

// UnsupportedFieldHint points a document that writes a Secret's own content at
// the component that does that.
func (h *SecretHandler) UnsupportedFieldHint(key string) string {
	switch key {
	case "stringData", "data", "type", "immutable":
		return "the secret trait names a secret a component reads and holds no value; to write a Secret from values in the document, use a component of type secret"
	}
	return ""
}

// PropertySchema declares the secret trait's user-facing properties.
func (h *SecretHandler) PropertySchema() map[string]oam.PropertySchema {
	str := func(description string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeString, Description: description}
	}
	props := map[string]oam.PropertySchema{
		"name":        {Type: oam.PropertyTypeString, Required: true, Description: "The secret's name in this application: a DNS-1123 label of at most 47 characters. Traits of several components with one name declare one secret."},
		"description": str("What the secret is, for whoever has to provide it."),
		"optional":    {Type: oam.PropertyTypeBoolean, Description: "Whether the application works without this secret. It is part of what defines the secret and changes nothing the build writes."},
		"keys": {
			Type:     oam.PropertyTypeArray,
			Required: true,
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject,
				Properties: map[string]oam.PropertySchema{
					"key":      {Type: oam.PropertyTypeString, Required: true, Description: "The key in the Secret."},
					"env":      str("The environment variable the key is read into. At most one of env and file; with neither, the key is part of the Secret and is not delivered."),
					"file":     str("The absolute path the key is mounted at, as a file."),
					"required": {Type: oam.PropertyTypeBoolean, Description: "Whether the pod may not start without the key. Default true."},
				},
				Exclusive:   []oam.ExclusiveGroup{{Keys: []string{"env", "file"}}},
				Description: "One key of the Secret.",
			},
			Description: "The keys the Secret holds, at least one.",
		},
		"store": {
			Type: oam.PropertyTypeString, Of: []string{secretStoreType}, OfOptional: true,
			Description: "The secret store of the Cluster Profile. Unwritten takes its default ClusterSecretStore class; a profile with none builds no ExternalSecret.",
		},
		"secretName": str("The Secret the workload reads. Default <application>-<name>."),
		"remoteKey":  str("The key in the secret store. Default: the store class's keyPattern filled in, else <application>/<name>. Only with a store."),
		"properties": {
			Type:                       oam.PropertyTypeObject,
			AdditionalPropertiesSchema: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "The store's property."},
			Description:                "The store's property for a key, by key. A key left out uses its own name. Only with a store.",
		},
	}
	maps.Copy(props, targetProperties(true))
	return props
}

// ValidateAndApplyDefaults rejects any rendering key for this no-rendering trait.
func (h *SecretHandler) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	if _, err := builtin.DecodeStrict[builtin.SecretRendering](rendering); err != nil {
		return nil, errors.Wrap(err, "secret rendering")
	}
	return rendering, nil
}

// secretSource is one secret of an application: what defines it, and where its
// values come from. Every declaration of one name resolves to an equal one.
type secretSource struct {
	name, description  string
	optional           bool
	secretName         string
	secretNameAuthored bool
	store, remoteKey   string // "" without a store
	keys               []secretSourceKey
}

// secretSourceKey is one key of a secret, in key order.
type secretSourceKey struct {
	key, property string
	required      bool
}

// secretDelivery is how one trait's component reads one key.
type secretDelivery struct {
	key, env, file string
	required       bool
}

// Apply reads the declaration, writes the ExternalSecret for the first
// declaration of a secret on a profile with a store, and wraps app.Config with a
// decorator that delivers the keys at Generate.
func (h *SecretHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	if data, ok := trait.LiteralSecretData(); ok {
		return h.applyLiteral(trait, app, bundle, data)
	}
	for _, key := range slices.Sorted(maps.Keys(trait.Properties)) {
		if hint := h.UnsupportedFieldHint(key); hint != "" {
			return errors.Errorf("secret: unknown property %q: %s", key, hint)
		}
	}
	spec, props, err := readEntryTrait(secretTraitType, h, trait, true)
	if err != nil {
		return err
	}
	application := trait.ApplicationName()
	if application == "" {
		application = app.Name
	}
	source, deliveries, err := readSecret(trait, application, app.Namespace, props)
	if err != nil {
		return err
	}
	if len(deliveries) == 0 {
		if err := refuseIdleTarget(secretTraitType, spec, "a key with env or file"); err != nil {
			return err
		}
	}

	shared := trait.RunState(sharedSecretsKey{}, func() any { return newSharedSecrets() }).(*sharedSecrets)
	first, err := shared.declare(app.Name, source)
	if err != nil {
		return err
	}
	if first && source.store != "" {
		if err := addExternalSecret(trait, app, bundle, application, source); err != nil {
			return err
		}
	}
	if len(deliveries) > 0 {
		app.Config = wrapIfAugmenter(&secretDeliveryConfig{
			decoratorBase: decoratorBase{Inner: app.Config},
			spec:          spec, componentType: trait.ComponentType(),
			name: source.name, secretName: source.secretName, deliveries: deliveries,
		}, app.Config)
	}
	return nil
}

// readSecret reads the properties of one declaration. namespace and application
// fill the store's key pattern.
func readSecret(trait *oam.Trait, application, namespace string, props map[string]any) (secretSource, []secretDelivery, error) {
	var source secretSource
	source.name, _ = props["name"].(string)
	if errs := validation.IsDNS1123Label(source.name); len(errs) > 0 || len(source.name) > maxSecretTraitName {
		return source, nil, errors.Errorf("secret: name %q must be a DNS-1123 label of at most %d characters", source.name, maxSecretTraitName)
	}
	refuse := func(format string, args ...any) (secretSource, []secretDelivery, error) {
		return source, nil, errors.Errorf("secret %q: "+format, append([]any{source.name}, args...)...)
	}
	source.description, _ = props["description"].(string)
	source.optional, _ = props["optional"].(bool)

	entries, _ := props["keys"].([]any)
	if len(entries) == 0 {
		return refuse("keys is empty: name at least one key the Secret holds")
	}
	var deliveries []secretDelivery
	seenKeys, seenEnv, seenFile := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, raw := range entries {
		entry, _ := raw.(map[string]any)
		key, _ := entry["key"].(string)
		if err := components.ValidateSecretKey("keys", key); err != nil {
			return refuse("%w", err)
		}
		if seenKeys[key] {
			return refuse("key %q is listed twice", key)
		}
		seenKeys[key] = true
		required := true
		if v, ok := entry["required"].(bool); ok {
			required = v
		}
		source.keys = append(source.keys, secretSourceKey{key: key, property: key, required: required})

		env, hasEnv := entry["env"].(string)
		file, hasFile := entry["file"].(string)
		switch {
		case hasEnv && hasFile:
			return refuse("keys[%d] (%q) has both env and file; a key is delivered one way, so use two secret traits for both", i, key)
		case hasEnv:
			if errs := validation.IsRelaxedEnvVarName(env); len(errs) > 0 {
				return refuse("keys[%d]: env %q is not a variable name: %s", i, env, strings.Join(errs, "; "))
			}
			if seenEnv[env] {
				return refuse("env %q is set by two keys", env)
			}
			seenEnv[env] = true
		case hasFile:
			if !path.IsAbs(file) || path.Clean(file) != file || file == "/" || strings.Contains(file, ":") {
				return refuse("keys[%d]: file %q must be a clean absolute path of a file, with no colon", i, file)
			}
			if seenFile[file] {
				return refuse("file %q is mounted by two keys", file)
			}
			seenFile[file] = true
		default:
			continue
		}
		deliveries = append(deliveries, secretDelivery{key: key, env: env, file: file, required: required})
	}
	slices.SortFunc(source.keys, func(a, b secretSourceKey) int { return strings.Compare(a.key, b.key) })

	if v, ok := props["secretName"].(string); ok {
		if err := checkAuthoredObjectName("secretName", "the Secret", v); err != nil {
			return refuse("%w", err)
		}
		source.secretName, source.secretNameAuthored = v, true
	} else {
		name, err := oam.GeneratedName(application, source.name)
		if err != nil {
			return refuse("%w", err)
		}
		source.secretName = name
	}

	class, hasStore := trait.Class("store")
	if !hasStore {
		for _, property := range []string{"store", "remoteKey", "properties"} {
			if _, ok := props[property]; ok {
				return refuse("%s is set, but the Cluster Profile has no secret store (no class of type %s), so nothing reads it: leave it out, or add a store to the profile", property, secretStoreType)
			}
		}
		return source, deliveries, nil
	}
	source.store = class.Name
	if v, ok := props["remoteKey"].(string); ok {
		if v == "" {
			return refuse("remoteKey is empty: write the key in the store, or leave the property out")
		}
		source.remoteKey = v
	} else if class.KeyPattern != "" {
		source.remoteKey = strings.NewReplacer("{namespace}", namespace, "{name}", application, "{secret}", source.name).Replace(class.KeyPattern)
	} else {
		source.remoteKey = application + "/" + source.name
	}
	properties, _ := props["properties"].(map[string]any)
	for _, key := range slices.Sorted(maps.Keys(properties)) {
		i := slices.IndexFunc(source.keys, func(k secretSourceKey) bool { return k.key == key })
		if i < 0 {
			return refuse("properties names %q, which is not one of keys", key)
		}
		if properties[key] == nil {
			continue // a null entry is left out, as the property check drops it
		}
		property, _ := properties[key].(string)
		if property == "" {
			return refuse("properties.%s is empty: write the store's property, or leave the key out", key)
		}
		source.keys[i].property = property
	}
	return source, deliveries, nil
}

// sharedSecretsKey is the oam.Trait.RunState key of sharedSecrets.
type sharedSecretsKey struct{}

// sharedSecrets is what the secret traits of one transform have declared.
type sharedSecrets struct {
	byName map[string]declaredSecret
	// bySecretName maps a Secret's name to the secret that names it.
	bySecretName map[string]string
}

type declaredSecret struct {
	component string
	source    secretSource
}

func newSharedSecrets() *sharedSecrets {
	return &sharedSecrets{byName: map[string]declaredSecret{}, bySecretName: map[string]string{}}
}

// declare records a declaration of component and reports whether it is the first
// of its name. It refuses one that differs from the first in what defines the
// secret, and two secrets that are one Secret.
func (s *sharedSecrets) declare(component string, source secretSource) (bool, error) {
	if earlier, ok := s.byName[source.name]; ok {
		if field := earlier.source.differs(source); field != "" {
			return false, errors.Errorf("secret %q: component %q and component %q declare it with a different %s; every declaration of a secret is equal in name, description, optional, keys and their required, store, secretName, remoteKey and properties, and only env and file differ",
				source.name, earlier.component, component, field)
		}
		return false, nil
	}
	if other, ok := s.bySecretName[source.secretName]; ok {
		return false, errors.Errorf("secret: component %q declares secret %q and component %q declares secret %q, and both are Secret %q; give them different secretName values",
			s.byName[other].component, other, component, source.name, source.secretName)
	}
	s.byName[source.name] = declaredSecret{component: component, source: source}
	s.bySecretName[source.secretName] = source.name
	return true, nil
}

// differs names the first property in which two declarations of one name differ,
// "" when they are equal.
func (a secretSource) differs(b secretSource) string {
	sameKey := func(x, y secretSourceKey) bool { return x.key == y.key }
	switch {
	case a.description != b.description:
		return "description"
	case a.optional != b.optional:
		return "optional"
	case !slices.EqualFunc(a.keys, b.keys, sameKey):
		return "list of keys"
	case !slices.EqualFunc(a.keys, b.keys, func(x, y secretSourceKey) bool { return x.required == y.required }):
		return "required on a key"
	case a.store != b.store:
		return "store"
	case a.secretName != b.secretName:
		return "secretName"
	case a.remoteKey != b.remoteKey:
		return "remoteKey"
	case !slices.Equal(a.keys, b.keys):
		return "properties"
	}
	return ""
}

// addExternalSecret claims the ExternalSecret and the Secret it makes, and
// appends the ExternalSecret's sub-application to the bundle.
func addExternalSecret(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle, application string, source secretSource) error {
	property := ""
	if source.secretNameAuthored {
		property = "secretName"
	}
	if err := trait.ClaimGeneratedObjectName(externalSecretKind, app.Namespace, source.secretName, property, "", ""); err != nil {
		return err
	}
	// The operator writes the Secret, so no rule's claim of its name is this
	// trait's own object.
	if err := trait.ClaimObjectName(secretKind, app.Namespace, source.secretName, property); err != nil {
		return err
	}
	def, err := oam.GeneratedName(application, "secret-"+source.name)
	if err != nil {
		return errors.Errorf("secret %q: %w", source.name, err)
	}
	subAppName, err := resolveSubApplicationName(trait, def)
	if err != nil {
		return err
	}
	bundle.Applications = append(bundle.Applications, stack.NewApplication(subAppName, app.Namespace, &sharedSecretConfig{source: source}))
	return nil
}

// sharedSecretConfig generates the ExternalSecret of one secret.
type sharedSecretConfig struct{ source secretSource }

// ApplicationScoped states that the ExternalSecret belongs to the application
// and to no component: several components read the Secret it makes.
func (c *sharedSecretConfig) ApplicationScoped() bool { return true }

// Generate creates the ExternalSecret.
func (c *sharedSecretConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	es := externalsecrets.CreateExternalSecret(c.source.secretName, app.Namespace)
	es.Spec.SecretStoreRef = esv1.SecretStoreRef{Name: c.source.store, Kind: esv1.ClusterSecretStoreKind}
	externalsecrets.SetRefreshInterval(es, metav1.Duration{Duration: secretRefreshInterval})
	es.Spec.Target = esv1.ExternalSecretTarget{Name: c.source.secretName}
	for _, k := range c.source.keys {
		externalsecrets.AddExternalSecretData(es, esv1.ExternalSecretData{
			SecretKey: k.key,
			RemoteRef: esv1.ExternalSecretDataRemoteRef{Key: c.source.remoteKey, Property: k.property},
		})
	}
	obj := client.Object(es)
	return []*client.Object{&obj}, nil
}

// secretDeliveryConfig wraps an ApplicationConfig and reads the keys of one
// Secret into the pods its target names, after the inner config generated.
type secretDeliveryConfig struct {
	decoratorBase
	spec             targetSpec
	componentType    string
	name, secretName string
	deliveries       []secretDelivery
}

// EnvWriters adds this trait's variables to what the configs inside it report.
func (c *secretDeliveryConfig) EnvWriters() []envWriter {
	writers := slices.Clone(c.decoratorBase.EnvWriters())
	for _, d := range c.deliveries {
		if d.env != "" {
			writers = append(writers, envWriter{variable: d.env, spec: c.spec, trait: secretTraitType})
		}
	}
	return writers
}

// secretVolume is one pod volume of a delivery, and the mounts of it.
type secretVolume struct {
	volume corev1.Volume
	mounts []corev1.VolumeMount
}

// volumes builds the volumes of the keys delivered as files. A volume is
// optional as a whole, so optional keys beside required ones get their own.
func (c *secretDeliveryConfig) volumes() []secretVolume {
	var required, optional []secretDelivery
	for _, d := range c.deliveries {
		switch {
		case d.file == "":
		case d.required:
			required = append(required, d)
		default:
			optional = append(optional, d)
		}
	}
	var out []secretVolume
	add := func(name string, deliveries []secretDelivery, isOptional bool) {
		if len(deliveries) == 0 {
			return
		}
		source := &corev1.SecretVolumeSource{SecretName: c.secretName}
		if isOptional {
			source.Optional = &isOptional
		}
		v := secretVolume{volume: corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{Secret: source}}}
		for _, d := range deliveries {
			source.Items = append(source.Items, corev1.KeyToPath{Key: d.key, Path: d.key})
			v.mounts = append(v.mounts, corev1.VolumeMount{Name: name, MountPath: d.file, SubPath: d.key})
		}
		out = append(out, v)
	}
	add("secret-"+c.name, required, false)
	optionalName := "secret-" + c.name
	if len(required) > 0 {
		optionalName += "-optional"
	}
	add(optionalName, optional, true)
	return out
}

// envVar is the variable of a key delivered as one.
func (c *secretDeliveryConfig) envVar(d secretDelivery) corev1.EnvVar {
	ref := &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: c.secretName}, Key: d.key}
	if !d.required {
		optional := true
		ref.Optional = &optional
	}
	return corev1.EnvVar{Name: d.env, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: ref}}
}

// Generate resolves the target among the objects the inner config generated,
// checks every workload and container the keys go to, and only then writes: a
// refusal leaves no pod half changed.
func (c *secretDeliveryConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	var what []string
	if slices.ContainsFunc(c.deliveries, func(d secretDelivery) bool { return d.env != "" }) {
		what = append(what, "env")
	}
	if slices.ContainsFunc(c.deliveries, func(d secretDelivery) bool { return d.file != "" }) {
		what = append(what, "file")
	}
	ctx := targetContext{
		trait: secretTraitType, component: decoratedComponent(c.decoratorBase, app), componentType: c.componentType,
		mainContainer: app.Name, what: what,
	}
	targets, err := c.spec.resolve(ctx, objs)
	if err != nil {
		return nil, err
	}
	volumes := c.volumes()
	for _, t := range targets {
		if err := c.check(ctx, objs, t, app.Namespace, volumes); err != nil {
			return nil, err
		}
	}
	for _, t := range targets {
		for _, v := range volumes {
			t.workload.podSpec.Volumes = append(t.workload.podSpec.Volumes, *v.volume.DeepCopy())
		}
		for _, container := range t.containers {
			for _, d := range c.deliveries {
				if d.env != "" {
					container.Env = append(container.Env, c.envVar(d))
				}
			}
			for _, v := range volumes {
				container.VolumeMounts = append(container.VolumeMounts, v.mounts...)
			}
		}
	}
	return objs, nil
}

// CheckFinishedPods refuses a mount below a file where one of the two mounts is
// this trait's (oam.FinishedPodCheck). It reads the finished pods, so a trait
// that runs after this one is seen too.
func (c *secretDeliveryConfig) CheckFinishedPods(objs []*client.Object) error {
	var own []corev1.VolumeMount
	for _, v := range c.volumes() {
		own = append(own, v.mounts...)
	}
	isOwn := func(m corev1.VolumeMount) bool {
		return slices.ContainsFunc(own, func(o corev1.VolumeMount) bool {
			return o.Name == m.Name && o.MountPath == m.MountPath && o.SubPath == m.SubPath
		})
	}
	for _, w := range workloadRefs(objs) {
		for _, containers := range [][]corev1.Container{w.podSpec.InitContainers, w.podSpec.Containers} {
			for _, container := range containers {
				for _, upper := range container.VolumeMounts {
					if !mountsAFile(w.podSpec, upper) {
						continue
					}
					for _, lower := range container.VolumeMounts {
						if isBelow(lower.MountPath, upper.MountPath) && (isOwn(lower) || isOwn(upper)) {
							return errors.Errorf("secret %q: mountPath %q is below %q, which is a file, in container %q of %s/%s; nothing is mounted below a file, so change one of the two",
								c.name, lower.MountPath, upper.MountPath, container.Name, w.kind, w.name)
						}
					}
				}
			}
		}
	}
	return nil
}

// isBelow reports whether the path p is below dir.
func isBelow(p, dir string) bool {
	return strings.HasPrefix(path.Clean(p), strings.TrimSuffix(path.Clean(dir), "/")+"/")
}

// mountsAFile reports whether the mount path of m is a file, which the volume
// says and not who mounted it. A subPath is a file where the volume lists that
// path. It is one too where it holds no "/", as a key does not, the volume takes
// a Secret or ConfigMap without items, and lists nothing under it. A
// subPathExpr with a $(VAR) reference, and a volume of another source, are not
// judged.
func mountsAFile(pod *corev1.PodSpec, m corev1.VolumeMount) bool {
	sub := m.SubPath
	if sub == "" && !strings.Contains(m.SubPathExpr, "$(") {
		sub = m.SubPathExpr
	}
	i := slices.IndexFunc(pod.Volumes, func(v corev1.Volume) bool { return v.Name == m.Name })
	if sub == "" || i < 0 {
		return false
	}
	sub = path.Clean(sub)
	paths, whole := volumeFiles(pod.Volumes[i].VolumeSource)
	switch {
	case slices.Contains(paths, sub):
		return true
	case slices.ContainsFunc(paths, func(p string) bool { return isBelow(p, sub) }):
		return false
	}
	return whole && !strings.Contains(sub, "/")
}

// volumeFiles returns the file paths a Secret, ConfigMap, downwardAPI or
// projected volume lists, and whether it also takes a Secret or ConfigMap
// without items, each key of which is a file under its own name.
func volumeFiles(v corev1.VolumeSource) (paths []string, whole bool) {
	keys := func(items []corev1.KeyToPath) {
		whole = whole || len(items) == 0
		for _, item := range items {
			paths = append(paths, item.Path)
		}
	}
	fields := func(items []corev1.DownwardAPIVolumeFile) {
		for _, item := range items {
			paths = append(paths, item.Path)
		}
	}
	switch {
	case v.Secret != nil:
		keys(v.Secret.Items)
	case v.ConfigMap != nil:
		keys(v.ConfigMap.Items)
	case v.DownwardAPI != nil:
		fields(v.DownwardAPI.Items)
	case v.Projected != nil:
		for _, s := range v.Projected.Sources {
			switch {
			case s.Secret != nil:
				keys(s.Secret.Items)
			case s.ConfigMap != nil:
				keys(s.ConfigMap.Items)
			case s.DownwardAPI != nil:
				fields(s.DownwardAPI.Items)
			case s.ServiceAccountToken != nil:
				paths = append(paths, s.ServiceAccountToken.Path)
			case s.ClusterTrustBundle != nil:
				paths = append(paths, s.ClusterTrustBundle.Path)
			case s.PodCertificate != nil:
				paths = append(paths, s.PodCertificate.CredentialBundlePath, s.PodCertificate.KeyPath, s.PodCertificate.CertificateChainPath)
			}
		}
	}
	return paths, whole
}

// check refuses what the pod cannot take: a Secret of another namespace, a
// volume name or a mount path it already uses, and a variable a container
// already has. A mount below a file is refused once every trait has run
// (CheckFinishedPods).
func (c *secretDeliveryConfig) check(ctx targetContext, objs []*client.Object, t resolvedTarget, namespace string, volumes []secretVolume) error {
	if err := checkPodNamespace(t, namespace, namespace, secretTraitType, "reads", "Secret", c.secretName,
		"put the workload in the application's namespace"); err != nil {
		return err
	}
	for _, v := range volumes {
		hint := "rename this secret, or drop what else adds the volume"
		if err := checkVolumeCollision(t.workload.podSpec, v.volume.Name, secretTraitType, hint); err != nil {
			return err
		}
		if t.workload.object != nil {
			if err := checkStatefulSetClaimTemplate(t.workload.object, v.volume.Name, secretTraitType, hint); err != nil {
				return err
			}
		}
	}
	for _, container := range t.containers {
		for _, v := range volumes {
			for _, m := range v.mounts {
				if err := checkContainerMountPath(container, m.MountPath, secretTraitType, "change the file of this secret trait, or drop one of the two"); err != nil {
					return errors.Errorf("%w (container %q of %s/%s)", err, container.Name, t.workload.kind, t.workload.name)
				}
			}
		}
		for _, d := range c.deliveries {
			if d.env != "" && setsVariable(container, d.env) {
				first := firstWriter(ctx, objs, c.decoratorBase.EnvWriters(), d.env, container)
				return errors.Errorf("secret %q: variable %s is set by %s and by this secret trait in container %q of %s/%s; a variable is set once, so rename one of them or drop one",
					c.name, d.env, first, container.Name, t.workload.kind, t.workload.name)
			}
		}
	}
	return nil
}
