package traits

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/kubernetes/externalsecrets"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// ExternalSecretHandler handles OAM external-secret traits.
type ExternalSecretHandler struct{}

// CanHandle returns true for external-secret trait type.
func (h *ExternalSecretHandler) CanHandle(traitType string) bool {
	return traitType == "external-secret"
}

// The class type the trait takes its store from.
const secretStoreClassType = "external-secrets.io/v1/ClusterSecretStore"

const storeClassHint = "the external-secret trait takes its store from the Cluster Profile's classes: write `store` (the name of a ClusterSecretStore class) or leave it out for the default; for a namespaced SecretStore or a store the profile does not list, write an `externalsecret` component"

// UnsupportedFieldHint points a written secretStoreRef, provider or scope at
// `store`.
func (h *ExternalSecretHandler) UnsupportedFieldHint(key string) string {
	if key == "secretStoreRef" || key == "provider" || key == "scope" {
		return storeClassHint
	}
	return ""
}

// dataFromUnsupported are the fields External Secrets has in a `dataFrom` entry
// that the trait does not support, by the object that takes them.
var dataFromUnsupported = map[string][]string{
	"dataFrom":         {"rewrite", "sourceRef"},
	"dataFrom.extract": {"nullBytePolicy", "property", "version"},
	"dataFrom.find":    {"conversionStrategy", "decodingStrategy", "nullBytePolicy", "path"},
}

// NestedUnsupportedFieldHint tells a refused field External Secrets has apart
// from a misspelt one (go-kure/launcher#2131).
func (h *ExternalSecretHandler) NestedUnsupportedFieldHint(parents []string, key string) string {
	if !slices.Contains(dataFromUnsupported[strings.Join(parents, ".")], key) {
		return ""
	}
	hint := "External Secrets has it and this trait does not support it: write an `externalsecret` component"
	if key == "sourceRef" {
		// `store` is the trait's: it moves every read, not this entry's alone.
		hint += ", or, where every value of this trait comes from one other ClusterSecretStore of the profile, write `store`"
	}
	return hint
}

// Apply creates an ExternalSecret resource appended to the bundle.
func (h *ExternalSecretHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, app)
	if err != nil {
		return err
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	// The produced Secret, before anything reads its name: the ExternalSecret's
	// target.name and the decorator's envFrom and volume below. A Flux object of
	// the component that reads it moves it to the Flux namespace, so it is
	// claimed where it lands.
	if config.createsTarget() {
		var defaulted bool
		config.TargetSecretName, defaulted, err = resolveFluxInputName(trait, oam.NameRoleExternalSecret, secretKind,
			app.Namespace, "targetSecretName", config.targetSecretAuthored, config.SecretName)
		if err != nil {
			return err
		}
		if defaulted {
			reportFill(&config.BuiltinDefaultLog, "external-secret", "targetSecretName")
		}
	}
	// The ExternalSecret is named by the required secretName, so no hook could be
	// asked for it: its name is claimed as written, in the namespace it lands in,
	// which follows its target (FluxNamespaceInput) under every creationPolicy.
	// The trait generates it; the produced Secret, which the operator writes, is
	// resolved above.
	if err := trait.ClaimGeneratedObjectName(externalSecretKind, app.Namespace, config.SecretName, "secretName",
		"Secret", config.TargetSecretName); err != nil {
		return err
	}
	if err := config.checkMountedSecretName(); err != nil {
		return err
	}

	// The target is read and held to the trait's properties before the ExternalSecret is
	// registered, so a refused trait leaves the bundle as it was.
	spec, err := parseTargets("external-secret", trait.Properties, true)
	if err != nil {
		return err
	}
	pod := config.envFrom || config.mountPath != ""
	if !pod {
		if err := refuseIdleTarget("external-secret", spec, "envFrom or mountPath"); err != nil {
			return err
		}
	}

	subAppName, err := resolveSubApplicationName(trait, app.Name+"-external-secret-"+config.SecretName)
	if err != nil {
		return err
	}
	esApp := stack.NewApplication(
		subAppName,
		app.Namespace,
		config,
	)
	bundle.Applications = append(bundle.Applications, esApp)

	if pod {
		app.Config = newExternalSecretDecorator(
			app.Config, esApp, config.TargetSecretName, config.mountPath, config.envFrom, spec, trait.ComponentType(), nil)
	}
	return nil
}

// externalSecretDerivedNames and externalSecretDerivedValues are the derived marks of the trait's properties.
var externalSecretDerivedNames = map[string]string{
	"targetSecretName": "secretName. With target.creationPolicy Merge or None the operator creates no Secret.",
}

var externalSecretDerivedValues = map[string]string{
	"data":                      "From the remoteRef shorthand: one entry whose secretKey is secretName.",
	"data[].remoteRef":          "key <namespace>/<secretName> and property the entry's secretKey.",
	"data[].remoteRef.key":      "<namespace>/<secretName>.",
	"data[].remoteRef.property": "The entry's secretKey.",
}

// PropertySchema declares the external-secret trait's user-facing properties.
func (h *ExternalSecretHandler) PropertySchema() map[string]oam.PropertySchema {
	remoteRef := oam.PropertySchema{
		Type:        oam.PropertyTypeObject,
		Description: "Reference to a key in the external secret store.",
		Properties: map[string]oam.PropertySchema{
			"key":              {Type: oam.PropertyTypeString, Required: true, Description: "Key or path of the secret in the remote store."},
			"property":         {Type: oam.PropertyTypeString, Description: "Specific property within the remote secret to extract."},
			"version":          {Type: oam.PropertyTypeString, Description: "Version of the remote secret to fetch."},
			"decodingStrategy": {Type: oam.PropertyTypeString, Description: "How the fetched value is decoded (e.g. Base64, None)."},
		},
	}
	// dataRemoteRef is the per-entry remoteRef: optional, and its key/property are
	// derivable (key ← "<namespace>/<secretName>", property ← secretKey) when absent.
	dataRemoteRef := oam.PropertySchema{
		Type:        oam.PropertyTypeObject,
		Description: "Reference to a key in the external secret store. Optional: when omitted, key defaults to \"<namespace>/<secretName>\" and property to secretKey.",
		Properties: map[string]oam.PropertySchema{
			"key":              {Type: oam.PropertyTypeString, Description: "Key or path of the secret in the remote store. Defaults to \"<namespace>/<secretName>\" when omitted."},
			"property":         {Type: oam.PropertyTypeString, Description: "Specific property within the remote secret to extract. Defaults to secretKey when omitted."},
			"version":          {Type: oam.PropertyTypeString, Description: "Version of the remote secret to fetch."},
			"decodingStrategy": {Type: oam.PropertyTypeString, Description: "How the fetched value is decoded (e.g. Base64, None)."},
		},
	}
	// dataFromEntry declares what parseProperties reads and no more, so a field it
	// would drop is refused by the document check.
	text := func(description string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeString, Description: description}
	}
	dataFromEntry := oam.PropertySchema{
		Type:        oam.PropertyTypeObject,
		Description: "A single query pulling multiple keys: it takes extract or find.",
		Properties: map[string]oam.PropertySchema{
			"extract": {
				Type:        oam.PropertyTypeObject,
				Description: "Takes every property of one remote secret.",
				Properties: map[string]oam.PropertySchema{
					"key":                {Type: oam.PropertyTypeString, Required: true, Description: "Key or path of the secret in the remote store."},
					"decodingStrategy":   text("How the fetched values are decoded (e.g. Base64, None)."),
					"conversionStrategy": text("How the fetched keys are converted to Secret keys."),
					"metadataPolicy":     text("Whether the provider's metadata is fetched (Fetch or None)."),
				},
			},
			"find": {
				Type:        oam.PropertyTypeObject,
				Description: "Takes the remote secrets that a name or tags match; it needs name or tags.",
				Properties: map[string]oam.PropertySchema{
					"name": {
						Type:        oam.PropertyTypeObject,
						Description: "Matches secrets by name.",
						// Required: a name without it would be dropped, and External
						// Secrets searches by name where one is written.
						Properties: map[string]oam.PropertySchema{"regexp": {Type: oam.PropertyTypeString, Required: true, Description: "Regular expression the name matches."}},
					},
					"tags": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Tags the secrets have."},
				},
			},
		},
	}
	schema := map[string]oam.PropertySchema{
		"secretName": {Type: oam.PropertyTypeString, Required: true, Description: "Name of the generated ExternalSecret and the default target Secret."},
		"store": {
			Type: oam.PropertyTypeString, Of: []string{secretStoreClassType},
			Description: "Name of a ClusterSecretStore class, as the Cluster Profile lists it under spec.classes. Unwritten takes the default class. The build fails on a name the profile does not list, and where there is no default to take.",
		},
		"refreshInterval":  {Type: oam.PropertyTypeString, Default: "1h", Description: "How often the secret is re-fetched from the store (e.g. 1h)."},
		"targetSecretName": {Type: oam.PropertyTypeString, Description: "Overrides the name of the produced Kubernetes Secret (defaults to secretName)."},
		"envFrom":          {Type: oam.PropertyTypeBoolean, Description: "When true, the produced Secret is injected wholesale into the named containers via envFrom.secretRef. workload and container say which; they apply only with envFrom or mountPath."},
		"mountPath":        {Type: oam.PropertyTypeString, Description: "Path at which the produced Secret is mounted as a volume; when set, the named containers of the named workloads get the volume mount. workload and container say which."},
		"target": {
			Type:        oam.PropertyTypeObject,
			Description: "Configuration for the Kubernetes Secret this ExternalSecret produces.",
			Properties: map[string]oam.PropertySchema{
				"creationPolicy": {Type: oam.PropertyTypeString, Enum: []any{"Owner", "Orphan", "Merge", "None"}, Description: "Controls how the target Secret is created and owned."},
				"deletionPolicy": {Type: oam.PropertyTypeString, Enum: []any{"Delete", "Merge", "Retain"}, Description: "Controls what happens to the target Secret when source data is removed."},
				"template": {
					Type:        oam.PropertyTypeObject,
					Description: "Template shaping the generated Secret's type and data.",
					Properties: map[string]oam.PropertySchema{
						"type": {Type: oam.PropertyTypeString, Description: "Type of the generated Kubernetes Secret (e.g. Opaque)."},
						"data": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Templated key/value entries rendered into the Secret."},
					},
				},
			},
		},
		"data": {
			Type:        oam.PropertyTypeArray,
			Description: "Mappings from remote store keys to entries in the target Secret. A fully-derivable entry is just {secretKey}: remoteRef.key defaults to \"<namespace>/<secretName>\" and remoteRef.property to secretKey; author remoteRef fields to override.",
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: "A single mapping of a remote reference to a target Secret key.",
				Properties: map[string]oam.PropertySchema{
					"secretKey": {Type: oam.PropertyTypeString, Required: true, Description: "Key in the target Secret to populate."},
					"remoteRef": dataRemoteRef,
				},
			},
		},
		"dataFrom": {
			Type:        oam.PropertyTypeArray,
			Description: "Bulk imports of secret data via extract or find queries.",
			Items:       &dataFromEntry,
		},
		"remoteRef": remoteRef,
	}
	maps.Copy(schema, targetProperties(true))
	return oam.DeclareDerived(schema, externalSecretDerivedNames, externalSecretDerivedValues)
}

func (h *ExternalSecretHandler) parseProperties(props map[string]any, app *stack.Application) (*ExternalSecretConfig, error) {
	config := &ExternalSecretConfig{
		componentName:   app.Name,
		RefreshInterval: "1h",
	}

	secretName, ok := props["secretName"].(string)
	if !ok || secretName == "" {
		return nil, errors.New("required property 'secretName' missing or not a string")
	}
	if err := checkAuthoredObjectName("secretName", "the ExternalSecret", secretName); err != nil {
		return nil, err
	}
	config.SecretName = secretName

	for _, key := range []string{"secretStoreRef", "provider", "scope"} {
		if _, written := props[key]; written {
			return nil, errors.Errorf("%s: %s", key, storeClassHint)
		}
	}
	// The engine has checked `store` against the classes, and filled it with
	// the default where it was not written.
	store, _ := props["store"].(string)
	if store == "" {
		return nil, missingClass(props["store"], secretStoreClassType, "",
			errors.New("no ClusterSecretStore for the ExternalSecret: list the cluster's stores under spec.classes of the Cluster Profile, as entries of type external-secrets.io/v1/ClusterSecretStore"))
	}
	config.StoreName = store

	if ri, ok := props["refreshInterval"].(string); ok && ri != "" {
		config.RefreshInterval = ri
	} else {
		reportFill(&config.BuiltinDefaultLog, "external-secret", "refreshInterval")
	}

	config.TargetSecretName = secretName
	if tsn, ok := props["targetSecretName"].(string); ok {
		if err := checkAuthoredObjectName("targetSecretName", "the produced Secret", tsn); err != nil {
			return nil, err
		}
		config.TargetSecretName, config.targetSecretAuthored = tsn, tsn
	}

	// A present-but-wrong-typed field must error, not fall through silently —
	// else an authored `envFrom: yes` (which go-yaml v3 parses as the string
	// "yes", not a bool) is silently dropped and the ExternalSecret is emitted
	// but never wired into the workload.
	if raw, present := props["envFrom"]; present {
		ef, ok := raw.(bool)
		if !ok {
			return nil, errors.Errorf("external-secret: 'envFrom' must be a boolean, got %T", raw)
		}
		config.envFrom = ef
	}
	if raw, present := props["mountPath"]; present {
		mp, ok := raw.(string)
		if !ok {
			return nil, errors.Errorf("external-secret: 'mountPath' must be a string, got %T", raw)
		}
		config.mountPath = mp
	}

	if rawTarget, ok := props["target"].(map[string]any); ok {
		if cp, ok := rawTarget["creationPolicy"].(string); ok && cp != "" {
			validCreationPolicies := map[creationPolicy]bool{
				creationPolicyOwner:  true,
				creationPolicyOrphan: true,
				creationPolicyMerge:  true,
				creationPolicyNone:   true,
			}
			if !validCreationPolicies[creationPolicy(cp)] {
				return nil, errors.Errorf("target.creationPolicy %q is invalid; must be one of Owner, Orphan, Merge, None", cp)
			}
			config.CreationPolicy = creationPolicy(cp)
		}
		if dp, ok := rawTarget["deletionPolicy"].(string); ok && dp != "" {
			validDeletionPolicies := map[deletionPolicy]bool{
				deletionPolicyDelete: true,
				deletionPolicyMerge:  true,
				deletionPolicyRetain: true,
			}
			if !validDeletionPolicies[deletionPolicy(dp)] {
				return nil, errors.Errorf("target.deletionPolicy %q is invalid; must be one of Delete, Merge, Retain", dp)
			}
			config.DeletionPolicy = deletionPolicy(dp)
		}
		if rawTemplate, ok := rawTarget["template"].(map[string]any); ok && rawTemplate != nil {
			tmpl := &esTemplate{}
			if t, ok := rawTemplate["type"].(string); ok {
				tmpl.Type = t
			}
			if rawData, ok := rawTemplate["data"].(map[string]any); ok && rawData != nil {
				tmpl.Data = make(map[string]string, len(rawData))
				for k, v := range rawData {
					// A null value is absent, not the text "<nil>".
					if oam.IsNullValue(v) {
						continue
					}
					tmpl.Data[k] = fmt.Sprintf("%v", v)
				}
			}
			config.Template = tmpl
		}
	}

	if rawData, ok := props["data"].([]any); ok {
		for i, item := range rawData {
			entry, ok := item.(map[string]any)
			if !ok || entry == nil {
				return nil, errors.Errorf("data[%d]: expected object", i)
			}
			if bad := unsupportedKeys(entry, "secretKey", "remoteRef"); len(bad) > 0 {
				return nil, errors.Errorf("data[%d]: unsupported field %q (supported: secretKey, remoteRef)", i, bad[0])
			}
			secretKey, _ := entry["secretKey"].(string)
			if secretKey == "" {
				return nil, errors.Errorf("data[%d]: required field 'secretKey' missing or empty", i)
			}
			// remoteRef is optional. When a field is absent the value is derived:
			// key ← "<namespace>/<secretName>", property ← secretKey. Absence is
			// meaningful, so unknown keys are rejected rather than silently ignored
			// (a typo would otherwise derive a wrong remote path).
			var ref esRemoteRef
			if raw, present := entry["remoteRef"]; present {
				rawRef, ok := raw.(map[string]any)
				if !ok || rawRef == nil {
					return nil, errors.Errorf("data[%d].remoteRef: must be an object", i)
				}
				if bad := unsupportedKeys(rawRef, "key", "property", "version", "decodingStrategy"); len(bad) > 0 {
					return nil, errors.Errorf("data[%d].remoteRef: unsupported field %q (supported: key, property, version, decodingStrategy)", i, bad[0])
				}
				// A present-but-wrong-typed field must error, not fall through to
				// derivation — else an authored `key: 12345` (YAML int) is silently
				// discarded and the entry derives the wrong remote path.
				for _, f := range []struct {
					name string
					dst  *string
				}{
					{"key", &ref.Key},
					{"property", &ref.Property},
					{"version", &ref.Version},
					{"decodingStrategy", &ref.DecodingStrategy},
				} {
					raw, present := rawRef[f.name]
					if !present {
						continue
					}
					s, ok := raw.(string)
					if !ok {
						return nil, errors.Errorf("data[%d].remoteRef.%s: must be a string", i, f.name)
					}
					*f.dst = s
				}
			}
			if ref.Key == "" {
				ref.Key = app.Namespace + "/" + config.SecretName
				reportFill(&config.BuiltinDefaultLog, "external-secret", fmt.Sprintf("data[%d].remoteRef.key", i))
			}
			if ref.Property == "" {
				ref.Property = secretKey
				reportFill(&config.BuiltinDefaultLog, "external-secret", fmt.Sprintf("data[%d].remoteRef.property", i))
			}
			config.Data = append(config.Data, esDataEntry{
				SecretKey: secretKey,
				RemoteRef: ref,
			})
		}
	}

	if rawDataFrom, ok := props["dataFrom"].([]any); ok {
		for i, item := range rawDataFrom {
			entry, ok := item.(map[string]any)
			if !ok || entry == nil {
				return nil, errors.Errorf("dataFrom[%d]: expected object", i)
			}
			dfEntry := esDataFromEntry{}
			if rawExtract, ok := entry["extract"].(map[string]any); ok && rawExtract != nil {
				key, _ := rawExtract["key"].(string)
				if key == "" {
					return nil, errors.Errorf("dataFrom[%d].extract: required field 'key' missing or empty", i)
				}
				ref := &esExtractRef{Key: key}
				if ds, ok := rawExtract["decodingStrategy"].(string); ok {
					ref.DecodingStrategy = ds
				}
				if cs, ok := rawExtract["conversionStrategy"].(string); ok {
					ref.ConversionStrategy = cs
				}
				if mp, ok := rawExtract["metadataPolicy"].(string); ok {
					ref.MetadataPolicy = mp
				}
				dfEntry.Extract = ref
			}
			if rawFind, ok := entry["find"].(map[string]any); ok && rawFind != nil {
				find := &esFind{}
				if rawName, ok := rawFind["name"].(map[string]any); ok {
					if re, ok := rawName["regexp"].(string); ok {
						find.Name = &esFindName{RegExp: re}
					}
				}
				if rawTags, ok := rawFind["tags"].(map[string]any); ok && rawTags != nil {
					find.Tags = make(map[string]string, len(rawTags))
					for k, v := range rawTags {
						// A null value is absent, not the text "<nil>".
						if oam.IsNullValue(v) {
							continue
						}
						find.Tags[k] = fmt.Sprintf("%v", v)
					}
				}
				dfEntry.Find = find
				if find.Name == nil && len(find.Tags) == 0 {
					return nil, errors.Errorf("dataFrom[%d].find: must have at least 'name' or 'tags'", i)
				}
			}
			if dfEntry.Extract == nil && dfEntry.Find == nil {
				return nil, errors.Errorf("dataFrom[%d]: must have 'extract' or 'find'", i)
			}
			config.DataFrom = append(config.DataFrom, dfEntry)
		}
	}

	// Shorthand: top-level remoteRef maps to a single data entry where secretKey=secretName.
	// Matches the shape used in the Application documents
	// (e.g. pkg/kurel/testdata/applications/04-webservice-full.yaml).
	if rawRef, ok := props["remoteRef"].(map[string]any); ok && rawRef != nil {
		if len(config.Data) > 0 || len(config.DataFrom) > 0 {
			return nil, errors.New("external-secret: 'remoteRef' cannot be combined with 'data' or 'dataFrom'")
		}
		key, _ := rawRef["key"].(string)
		if key == "" {
			return nil, errors.New("external-secret: remoteRef.key is required")
		}
		ref := esRemoteRef{Key: key}
		if p, ok := rawRef["property"].(string); ok {
			ref.Property = p
		}
		if v, ok := rawRef["version"].(string); ok {
			ref.Version = v
		}
		if ds, ok := rawRef["decodingStrategy"].(string); ok {
			ref.DecodingStrategy = ds
		}
		config.Data = append(config.Data, esDataEntry{
			SecretKey: config.SecretName,
			RemoteRef: ref,
		})
	}

	if config.envFrom {
		if _, hasShorthand := props["remoteRef"]; hasShorthand {
			return nil, errors.New(
				"external-secret: 'envFrom' cannot be combined with the 'remoteRef' shorthand; " +
					"the shorthand derives its secretKey from secretName, which is a Secret name and " +
					"not an environment variable name — author 'data' entries with explicit secretKey values instead")
		}
		for i, entry := range config.Data {
			if msgs := validation.IsEnvVarName(entry.SecretKey); len(msgs) > 0 {
				return nil, errors.Errorf("data[%d].secretKey %q is not a valid environment variable name (required by envFrom): %s",
					i, entry.SecretKey, strings.Join(msgs, "; "))
			}
		}
		if config.Template != nil {
			for _, k := range sortedKeys(config.Template.Data) {
				if msgs := validation.IsEnvVarName(k); len(msgs) > 0 {
					return nil, errors.Errorf("target.template.data key %q is not a valid environment variable name (required by envFrom): %s",
						k, strings.Join(msgs, "; "))
				}
			}
		}
	}

	return config, nil
}

// createsTarget reports whether the External Secrets Operator creates the
// produced Secret: under creationPolicy Owner (the default) and Orphan it does,
// so its name is the trait's to resolve (NameRoleExternalSecret). Under Merge
// it writes into a Secret that exists apart from the trait, and under None it
// writes no Secret at all; either way the name refers to a Secret the trait
// does not make: it is used as written, neither resolved nor claimed.
func (c *ExternalSecretConfig) createsTarget() bool {
	return c.CreationPolicy != creationPolicyMerge && c.CreationPolicy != creationPolicyNone
}

// checkMountedSecretName refuses a produced Secret name that cannot be the name
// of the volume mountPath mounts it as. Apply calls it on the name it resolved,
// the hook's included.
func (c *ExternalSecretConfig) checkMountedSecretName() error {
	if c.mountPath == "" {
		return nil
	}
	if msgs := validation.IsDNS1123Label(c.TargetSecretName); len(msgs) > 0 {
		return errors.Errorf(
			"external-secret mountPath: the produced Secret name %q cannot be used as a volume name (%s); set targetSecretName to a DNS-1123 label",
			c.TargetSecretName, strings.Join(msgs, "; "))
	}
	return nil
}

type creationPolicy string

const (
	creationPolicyOwner  creationPolicy = "Owner"
	creationPolicyOrphan creationPolicy = "Orphan"
	creationPolicyMerge  creationPolicy = "Merge"
	creationPolicyNone   creationPolicy = "None"
)

type deletionPolicy string

const (
	deletionPolicyDelete deletionPolicy = "Delete"
	deletionPolicyMerge  deletionPolicy = "Merge"
	deletionPolicyRetain deletionPolicy = "Retain"
)

// unsupportedKeys returns the keys of m not in allowed, sorted for a deterministic
// error message.
func unsupportedKeys(m map[string]any, allowed ...string) []string {
	ok := make(map[string]struct{}, len(allowed))
	for _, a := range allowed {
		ok[a] = struct{}{}
	}
	var bad []string
	for k := range m {
		if _, found := ok[k]; !found {
			bad = append(bad, k)
		}
	}
	slices.Sort(bad)
	return bad
}

// sortedKeys returns m's keys sorted, for deterministic iteration order in
// error messages.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

type esDataEntry struct {
	SecretKey string
	RemoteRef esRemoteRef
}

type esRemoteRef struct {
	Key              string
	Property         string
	Version          string
	DecodingStrategy string
}

type esExtractRef struct {
	Key                string
	DecodingStrategy   string
	ConversionStrategy string
	MetadataPolicy     string
}

type esDataFromEntry struct {
	Extract *esExtractRef
	Find    *esFind
}

type esFind struct {
	Name *esFindName
	Tags map[string]string
}

type esFindName struct {
	RegExp string
}

type esTemplate struct {
	Type string
	Data map[string]string
}

// ExternalSecretConfig implements stack.ApplicationConfig for external-secret traits.
type ExternalSecretConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels   map[string]string
	SecretName       string
	componentName    string
	StoreName        string
	RefreshInterval  string
	TargetSecretName string
	// targetSecretAuthored is the authored targetSecretName, "" when the author
	// left it out and the produced Secret takes the default, SecretName.
	targetSecretAuthored string
	CreationPolicy       creationPolicy
	DeletionPolicy       deletionPolicy
	Template             *esTemplate
	Data                 []esDataEntry
	DataFrom             []esDataFromEntry
	envFrom              bool
	mountPath            string

	// BuiltinDefaultLog holds the values parseProperties filled
	// (oam.BuiltinDefaultReporter).
	oam.BuiltinDefaultLog
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *ExternalSecretConfig) ComponentName() string { return c.componentName }

// FluxNamespaceInput names the Secret the ExternalSecret produces in its own
// namespace, so it follows its component's Flux object to the Flux namespace
// when that object reads the Secret (a helmrepository's secretRef). The remote
// key it defaults from the application namespace does not change. Its store is
// a cluster-scoped ClusterSecretStore, so the reference stays; whether the store
// admits that namespace (spec.conditions) is not checked. Satisfies
// pkg/oam.fluxNamespaceInput.
func (c *ExternalSecretConfig) FluxNamespaceInput() (kind, name string) {
	return "Secret", c.TargetSecretName
}

// ProducesFluxNamespaceInput reports whether the trait makes the Secret it
// names (createsTarget): under Merge and None the Secret exists apart from it.
// Satisfies pkg/oam.fluxNamespaceProducer.
func (c *ExternalSecretConfig) ProducesFluxNamespaceInput() bool { return c.createsTarget() }

// Generate creates an ExternalSecret CRD resource.
func (c *ExternalSecretConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	dur, err := time.ParseDuration(c.RefreshInterval)
	if err != nil {
		return nil, errors.Errorf("invalid refreshInterval %q: %w", c.RefreshInterval, err)
	}

	es := externalsecrets.CreateExternalSecret(c.SecretName, app.Namespace)
	es.Spec.SecretStoreRef = esv1.SecretStoreRef{
		Name: c.StoreName,
		Kind: esv1.ClusterSecretStoreKind,
	}
	for key, value := range componentLabels(c.selectorLabels, c.componentName) {
		kubernetes.AddLabel(es, key, value)
	}
	externalsecrets.SetRefreshInterval(es, metav1.Duration{Duration: dur})

	target := esv1.ExternalSecretTarget{Name: c.TargetSecretName}
	if c.CreationPolicy != "" {
		target.CreationPolicy = esv1.ExternalSecretCreationPolicy(c.CreationPolicy)
	}
	if c.DeletionPolicy != "" {
		target.DeletionPolicy = esv1.ExternalSecretDeletionPolicy(c.DeletionPolicy)
	}
	if c.Template != nil {
		target.Template = &esv1.ExternalSecretTemplate{
			Type: corev1.SecretType(c.Template.Type),
			Data: maps.Clone(c.Template.Data),
		}
	}
	es.Spec.Target = target

	for _, d := range c.Data {
		ref := esv1.ExternalSecretDataRemoteRef{Key: d.RemoteRef.Key}
		if d.RemoteRef.Property != "" {
			ref.Property = d.RemoteRef.Property
		}
		if d.RemoteRef.Version != "" {
			ref.Version = d.RemoteRef.Version
		}
		if d.RemoteRef.DecodingStrategy != "" {
			ref.DecodingStrategy = esv1.ExternalSecretDecodingStrategy(d.RemoteRef.DecodingStrategy)
		}
		externalsecrets.AddExternalSecretData(es, esv1.ExternalSecretData{
			SecretKey: d.SecretKey,
			RemoteRef: ref,
		})
	}

	for _, df := range c.DataFrom {
		entry := esv1.ExternalSecretDataFromRemoteRef{}
		if df.Extract != nil {
			extract := &esv1.ExternalSecretDataRemoteRef{Key: df.Extract.Key}
			if df.Extract.DecodingStrategy != "" {
				extract.DecodingStrategy = esv1.ExternalSecretDecodingStrategy(df.Extract.DecodingStrategy)
			}
			if df.Extract.ConversionStrategy != "" {
				extract.ConversionStrategy = esv1.ExternalSecretConversionStrategy(df.Extract.ConversionStrategy)
			}
			if df.Extract.MetadataPolicy != "" {
				extract.MetadataPolicy = esv1.ExternalSecretMetadataPolicy(df.Extract.MetadataPolicy)
			}
			entry.Extract = extract
		}
		if df.Find != nil {
			find := &esv1.ExternalSecretFind{Tags: maps.Clone(df.Find.Tags)}
			if df.Find.Name != nil {
				find.Name = &esv1.FindName{RegExp: df.Find.Name.RegExp}
			}
			entry.Find = find
		}
		externalsecrets.AddDataFrom(es, entry)
	}

	obj := client.Object(es)
	return []*client.Object{&obj}, nil
}

// ExternalSecretDecorator wraps an ApplicationConfig to inject the Secret produced
// by the External Secrets Operator into any supported workload — as envFrom and/or
// as a mounted volume.
type ExternalSecretDecorator struct {
	decoratorBase
	SecretName    string
	MountPath     string
	EnvFrom       bool
	spec          targetSpec
	componentType string
	// specErr is a Target the constructor refused; Generate returns it.
	specErr error
	// objectApp is the trait's sub-application, whose namespace at Generate is
	// the Secret's. nil on a decorator built by hand, which injects a Secret of
	// a namespace it does not know.
	objectApp *stack.Application
}

// NewExternalSecretDecorator wraps inner so the named Secret reaches the containers of the
// workloads target names. No target names none, which the omit rule accepts only for the one
// workload of a component and the main container of a webservice or worker
// (Target.ComponentType); several are read as one holding all their names. A target is held to
// the rules of a document's properties, and refused by Generate: a name used twice, or one with
// neither envFrom nor mountPath to write. The namespace of the Secret is not known here, so it
// is not compared with the workload's: a pod reads a Secret of its own namespace only.
func NewExternalSecretDecorator(inner stack.ApplicationConfig, secretName, mountPath string, envFrom bool, target ...Target) stack.ApplicationConfig {
	t := mergeTargets(target)
	spec, err := t.spec("external-secret", true)
	return newExternalSecretDecorator(inner, nil, secretName, mountPath, envFrom, spec, t.ComponentType, err)
}

func newExternalSecretDecorator(inner stack.ApplicationConfig, objectApp *stack.Application, secretName, mountPath string, envFrom bool, spec targetSpec, componentType string, specErr error) stack.ApplicationConfig {
	dec := &ExternalSecretDecorator{
		decoratorBase: decoratorBase{Inner: inner},
		objectApp:     objectApp,
		SecretName:    secretName,
		MountPath:     mountPath,
		EnvFrom:       envFrom,
		spec:          spec,
		componentType: componentType,
		specErr:       specErr,
	}
	return wrapIfAugmenter(dec, inner)
}

// Generate calls the inner config's Generate, resolves the workloads and containers the
// target names among its objects, checks every one of them, and only then writes: a refusal
// leaves no pod half changed. A component that generates no workload is refused, naming the
// properties that asked for the injection: it would otherwise apply to nothing.
func (d *ExternalSecretDecorator) Generate(app *stack.Application) ([]*client.Object, error) {
	if d.specErr != nil {
		return nil, d.specErr
	}
	// Read now, not at construction: MountPath and EnvFrom are public fields.
	if d.MountPath == "" && !d.EnvFrom {
		if err := refuseIdleTarget("external-secret", d.spec, "envFrom or mountPath"); err != nil {
			return nil, err
		}
	}
	objects, err := d.Inner.Generate(app)
	if err != nil {
		return nil, err
	}

	var props []string
	if d.EnvFrom {
		props = append(props, "envFrom")
	}
	if d.MountPath != "" {
		props = append(props, "mountPath")
	}
	ctx := targetContext{
		trait: "external-secret", component: decoratedComponent(d.decoratorBase, app), componentType: d.componentType,
		mainContainer: app.Name, what: props,
	}
	targets, err := d.spec.resolve(ctx, objects)
	if err != nil {
		return nil, err
	}
	// envFrom and mountPath both write the Secret's name into the pod.
	if d.objectApp != nil && len(props) > 0 {
		use := strings.Join(props, " and ")
		for _, t := range targets {
			if err := checkPodNamespace(t, app.Namespace, d.objectApp.Namespace, "external-secret "+use, "reads", "Secret", d.SecretName,
				"leave "+use+" out (with any workload and container), or write the ExternalSecret and the reference in the workload's own manifests"); err != nil {
				return nil, err
			}
		}
	}
	if d.MountPath != "" {
		for _, t := range targets {
			if err := d.check(t); err != nil {
				return nil, err
			}
		}
	}
	for _, t := range targets {
		d.injectInto(t)
	}
	return objects, nil
}

// check refuses what would make the pod invalid or the volume silently not the one written,
// for one workload and the containers of it the mount goes to.
func (d *ExternalSecretDecorator) check(t resolvedTarget) error {
	hint := "rename the secret via targetSecretName"
	if err := checkStatefulSetClaimTemplate(t.workload.object, d.SecretName, "external-secret mountPath", hint); err != nil {
		return err
	}
	if err := checkVolumeCollision(t.workload.podSpec, d.SecretName, "external-secret mountPath", hint); err != nil {
		return err
	}
	for _, container := range t.containers {
		if err := checkContainerMountPath(container, d.MountPath,
			"external-secret mountPath", "change the mountPath or the colliding volume's mount"); err != nil {
			return errors.Errorf("%w (container %q of %s/%s)", err, container.Name, t.workload.kind, t.workload.name)
		}
	}
	return nil
}

// injectInto writes the configured envFrom into each named container, and the volume once into
// the pod with its mount in each named container.
func (d *ExternalSecretDecorator) injectInto(t resolvedTarget) {
	if d.EnvFrom {
		for _, container := range t.containers {
			container.EnvFrom = append(container.EnvFrom, corev1.EnvFromSource{
				SecretRef: &corev1.SecretEnvSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: d.SecretName},
				},
			})
		}
	}
	if d.MountPath == "" {
		return
	}
	t.workload.podSpec.Volumes = append(t.workload.podSpec.Volumes, corev1.Volume{
		Name: d.SecretName,
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{SecretName: d.SecretName},
		},
	})
	for _, container := range t.containers {
		container.VolumeMounts = append(container.VolumeMounts,
			corev1.VolumeMount{Name: d.SecretName, MountPath: d.MountPath})
	}
}
