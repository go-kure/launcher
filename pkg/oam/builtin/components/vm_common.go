package components

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/requiredfields"
)

// This file holds what the kind components of the VictoriaMetrics operator
// share (go-kure/launcher#1820): the group, the schema read from the spec type,
// the one walk that holds every place of a decoded spec to the environment
// policy, and the images the operator starts. The spec types and the
// constructors are the base library's (kure's pkg/kubernetes/victoriametrics),
// which holds the types to the operator's CRD.

// vmGroupName is the group of the kinds of operator/v1beta1.
const vmGroupName = "operator.victoriametrics.com"

// vmKind is the GroupKind of one of the operator's kinds.
func vmKind(kind string) schema.GroupKind {
	return schema.GroupKind{Group: vmGroupName, Kind: kind}
}

// vmJSONName is the json name of a struct field and whether the field is
// flattened into its parent (an embedded struct whose tag gives no name),
// as encoding/json reads it. A field tagged "-" is not read: name "-".
func vmJSONName(f reflect.StructField) (name string, inline bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "-", false
	}
	name, _, _ = strings.Cut(tag, ",")
	if name == "" && f.Anonymous {
		t := f.Type
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			return "", true
		}
	}
	if name == "" {
		name = f.Name
	}
	return name, false
}

// vmFields calls visit for each field of the struct type t that encoding/json
// reads, flattening an inline struct, with the json name, the field and its
// value in v when v is valid.
func vmFields(t reflect.Type, v reflect.Value, visit func(name string, f reflect.StructField, fv reflect.Value) error) error {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, inline := vmJSONName(f)
		if name == "-" {
			continue
		}
		var fv reflect.Value
		if v.IsValid() {
			fv = v.Field(i)
		}
		if inline {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
				if fv.IsValid() {
					if fv.IsNil() {
						fv = reflect.Value{}
					} else {
						fv = fv.Elem()
					}
				}
			}
			if err := vmFields(ft, fv, visit); err != nil {
				return err
			}
			continue
		}
		if err := visit(name, f, fv); err != nil {
			return err
		}
	}
	return nil
}

// vmSchema returns the properties of a kind, one for each top-level field of its
// spec type, by json name, as the type declares them. notes adds the sentence
// that says what the environment policy does to a property.
func vmSchema(kind string, spec reflect.Type, notes map[string]string) map[string]oam.PropertySchema {
	out := map[string]oam.PropertySchema{}
	_ = vmFields(spec, reflect.Value{}, func(name string, f reflect.StructField, _ reflect.Value) error {
		s := vmPropertySchema(f.Type)
		s.Description = fmt.Sprintf("%s spec.%s, decoded strictly into the operator's API type (see the %sSpec reference of the VictoriaMetrics operator).", kind, name, kind)
		if note := notes[name]; note != "" {
			s.Description += " " + note
		}
		out[name] = s
		return nil
	})
	return out
}

func vmPropertySchema(t reflect.Type) oam.PropertySchema {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case reflect.TypeFor[resource.Quantity](), reflect.TypeFor[intstr.IntOrString]():
		return oam.PropertySchema{Types: intOrStringTypes()}
	}
	switch t.Kind() {
	case reflect.String:
		return oam.PropertySchema{Type: oam.PropertyTypeString}
	case reflect.Bool:
		return oam.PropertySchema{Type: oam.PropertyTypeBoolean}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return oam.PropertySchema{Type: oam.PropertyTypeInteger}
	case reflect.Float32, reflect.Float64:
		return oam.PropertySchema{Type: oam.PropertyTypeNumber}
	case reflect.Slice:
		item := vmPropertySchema(t.Elem())
		item.Description = "One element."
		return oam.PropertySchema{Type: oam.PropertyTypeArray, Items: &item}
	default:
		// A struct, a map or an interface: an object the strict decode checks.
		return oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true}
	}
}

// The types the walk holds to the environment policy, by the place each is.
var (
	vmPkg           = reflect.TypeFor[vmv1beta1.Image]().PkgPath()
	vmPkgV1         = reflect.TypeFor[vmv1.VLSingleSpec]().PkgPath()
	vmResourcesType = reflect.TypeFor[corev1.ResourceRequirements]()
	vmContainerType = reflect.TypeFor[corev1.Container]()
	vmProbeType     = reflect.TypeFor[corev1.Probe]()
	vmEnvVarType    = reflect.TypeFor[corev1.EnvVar]()
	vmVolumeType    = reflect.TypeFor[corev1.Volume]()
	vmClaimType     = reflect.TypeFor[corev1.PersistentVolumeClaimSpec]()
	vmPVCType       = reflect.TypeFor[corev1.PersistentVolumeClaim]()
	vmSecurityType  = reflect.TypeFor[vmv1beta1.SecurityContext]()
	vmAPIServerType = reflect.TypeFor[vmv1beta1.APIServerConfig]()
	vmLicenseType   = reflect.TypeFor[vmv1beta1.License]()
	vmHTTPType      = reflect.TypeFor[vmv1beta1.HTTPConfig]()
	vmTracingType   = reflect.TypeFor[vmv1beta1.VMAlertmanagerTracingConfig]()
	vmWebType       = reflect.TypeFor[vmv1beta1.VMAlertmanagerWebConfig]()
	vmDiscordType   = reflect.TypeFor[vmv1beta1.DiscordConfig]()
	vmTeamsType     = reflect.TypeFor[vmv1beta1.MSTeamsConfig]()
	vmTeamsV2Type   = reflect.TypeFor[vmv1beta1.MSTeamsV2Config]()
	vmRouteType     = reflect.TypeFor[vmv1beta1.Route]()
	vmJiraType      = reflect.TypeFor[vmv1beta1.JiraConfig]()
	vmHTTPRouteType = reflect.TypeFor[vmv1beta1.EmbeddedHTTPRoute]()
	vmAccessLogType = reflect.TypeFor[vmv1beta1.VMUserAccessLog]()
	vmBalancerType  = reflect.TypeFor[vmv1beta1.VMAuthLoadBalancer]()
)

// refuseVMLiteralCredential refuses a credential written in the object where the
// environment policy forbids explicit secrets, without quoting it. field names the
// literal and ref the field that refers to a Secret instead.
func refuseVMLiteralCredential(field, ref string, p oam.Policy) error {
	if oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf("%s: holds a credential in the object, and the environment policy forbids explicit secrets; name the key of a Secret created out of band instead (%s)", field, ref))
}

// vmPlace is one place of a spec the walk holds to the policy.
type vmPlace struct {
	// path is the place's path below the spec, with [] for a list element.
	path string
	// class is what the policy refuses there.
	class oam.RefusalClass
}

// vmWalk walks the value v of a spec type, calling place for each place the
// policy holds, with its path and a function that holds it. A nil value walks
// the type alone (the places it can reach), for the bounds and the inventory
// test. It descends into the structs of the operator's types and into a
// container, whose resources and security context it holds, and no further: a
// pod field of another Kubernetes type names no resource, image, storage or
// privilege.
func vmWalk(p oam.Policy, t reflect.Type, v reflect.Value, path string, place func(vmPlace, func() error) error) error {
	switch t.Kind() {
	case reflect.Pointer:
		if v.IsValid() {
			if v.IsNil() {
				return nil
			}
			v = v.Elem()
		}
		return vmWalk(p, t.Elem(), v, path, place)
	case reflect.Slice:
		if !v.IsValid() {
			return vmWalk(p, t.Elem(), v, path+"[]", place)
		}
		for i := range v.Len() {
			if err := vmWalk(p, t.Elem(), v.Index(i), fmt.Sprintf("%s[%d]", path, i), place); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
	default:
		return nil
	}
	val := func() any {
		if v.IsValid() {
			return v.Interface()
		}
		return nil
	}
	// A load balancer that is not enabled starts no pod: only the credentials
	// written in its spec are held.
	if t == vmBalancerType && v.IsValid() && !val().(vmv1beta1.VMAuthLoadBalancer).Enabled {
		p = &explicitSecretsOnly{policy: p}
	}
	switch t {
	case vmResourcesType:
		return place(vmPlace{path, oam.RefusalResourceMaximum}, func() error {
			return enforceMaxContainerResources(val().(corev1.ResourceRequirements), p)
		})
	case vmContainerType:
		// The image, the privilege and the capabilities of a listed container,
		// then its resources below.
		if err := place(vmPlace{path, oam.RefusalRegistry}, func() error {
			c := val().(corev1.Container)
			if c.Image == "" {
				return nil
			}
			return enforceAllowedRegistries(c.Image, p.AllowedRegistries())
		}); err != nil {
			return err
		}
		if err := place(vmPlace{path, oam.RefusalPrivileged}, func() error {
			return enforcePrivileged(val().(corev1.Container).SecurityContext, p.AllowPrivileged())
		}); err != nil {
			return err
		}
		if err := place(vmPlace{path, oam.RefusalContainerCapability}, func() error {
			return enforceContainerCapabilities(val().(corev1.Container).SecurityContext, p.AllowedContainerCapabilities(), p.ForbiddenContainerCapabilities())
		}); err != nil {
			return err
		}
		// A credential header in a probe or lifecycle hook of the container
		// (go-kure/launcher#1860), and a URL with a password in a literal
		// environment value (go-kure/launcher#1877).
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			c := val().(corev1.Container)
			if err := enforceHeaderCredentials(p, containerHandlers("", &c)...); err != nil {
				return err
			}
			return enforceVMEnv(c.Env, "env", p)
		}); err != nil {
			return err
		}
		return vmWalk(p, vmResourcesType, vmField(v, "Resources"), path+".resources", place)
	case vmEnvVarType:
		// An environment variable the operator sets on the container it builds
		// (extraEnvs): a URL with a password in its literal value
		// (go-kure/launcher#1877).
		return place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if seen := vmURLSee(reflect.ValueOf(val().(corev1.EnvVar).Value)); seen != vmSeenNothing {
				return errors.Wrap(vmURLRefusalFor(seen, "valueFrom.secretKeyRef", p), "value")
			}
			return nil
		})
	case vmProbeType:
		// A probe the operator sets on the container it builds (livenessProbe,
		// readinessProbe, startupProbe of the spec): a credential header in its
		// httpGet (go-kure/launcher#1860).
		return place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			probe := val().(corev1.Probe)
			return enforceHeaderCredentials(p, probeHandler("", &probe))
		})
	case vmVolumeType:
		for _, class := range []oam.RefusalClass{oam.RefusalHostPath, oam.RefusalStorageMaximum, oam.RefusalRegistry} {
			if err := place(vmPlace{path, class}, func() error {
				return enforceVolumeSourcePolicy("", []corev1.Volume{val().(corev1.Volume)}, p)
			}); err != nil {
				return err
			}
		}
		return nil
	case vmPVCType:
		// A claim template (VMAgent claimTemplates) is the Kubernetes type: its
		// spec carries the storage request.
		return vmWalk(p, vmClaimType, vmField(v, "Spec"), path+".spec", place)
	case vmClaimType:
		return place(vmPlace{path, oam.RefusalStorageMaximum}, func() error {
			q, ok := val().(corev1.PersistentVolumeClaimSpec).Resources.Requests[corev1.ResourceStorage]
			if !ok {
				return nil
			}
			return enforceMaxStorageAt(q.String(), p.MaxStorageSize(), "resources.requests.storage")
		})
	case vmSecurityType:
		// The operator copies this block onto every container it builds (the
		// container half) and onto the pod (the pod half).
		if err := place(vmPlace{path, oam.RefusalPrivileged}, func() error {
			sc := val().(vmv1beta1.SecurityContext)
			if sc.ContainerSecurityContext != nil {
				if err := enforcePrivileged(&corev1.SecurityContext{Privileged: sc.Privileged}, p.AllowPrivileged()); err != nil {
					return err
				}
			}
			if sc.PodSecurityContext != nil {
				return enforcePodHostProcess(PodSpecConfig{PodSpec: corev1.PodSpec{SecurityContext: sc.PodSecurityContext}}, p.AllowPrivileged())
			}
			return nil
		}); err != nil {
			return err
		}
		return place(vmPlace{path, oam.RefusalContainerCapability}, func() error {
			sc := val().(vmv1beta1.SecurityContext)
			if sc.ContainerSecurityContext == nil {
				return nil
			}
			return enforceContainerCapabilities(&corev1.SecurityContext{Capabilities: sc.Capabilities}, p.AllowedContainerCapabilities(), p.ForbiddenContainerCapabilities())
		})
	case vmAPIServerType:
		// The bearer token is a literal; the fields below it that name a Secret
		// are held to nothing, and the walk goes on into them.
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if val().(vmv1beta1.APIServerConfig).BearerToken == "" {
				return nil
			}
			return refuseVMLiteralCredential("bearerToken", "authorization.credentials", p)
		}); err != nil {
			return err
		}
	case vmLicenseType:
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if val().(vmv1beta1.License).Key == nil {
				return nil
			}
			return refuseVMLiteralCredential("key", "keyRef", p)
		}); err != nil {
			return err
		}
	case vmHTTPType:
		// The header map is not reached by the walk below, which reads no map
		// of structs.
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			return enforceVMHeaderMap(val().(vmv1beta1.HTTPConfig).HTTPHeaders, p)
		}); err != nil {
			return err
		}
	case vmTracingType:
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			headers := val().(vmv1beta1.VMAlertmanagerTracingConfig).Headers
			for _, name := range slices.Sorted(maps.Keys(headers)) {
				if vmCredentialHeader(name) && headers[name] != "" {
					return refuseVMLiteralCredential("headers: "+strings.TrimSpace(name), "the Secret fields of the same block", p)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	case vmWebType:
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if len(val().(vmv1beta1.VMAlertmanagerWebConfig).BasicAuthUsers) == 0 {
				return nil
			}
			return refuseVMLiteralCredential("basic_auth_users", "a web config kept out of band", p)
		}); err != nil {
			return err
		}
	case vmDiscordType, vmTeamsType, vmTeamsV2Type:
		// The incoming webhook URL of these services is itself the credential:
		// whoever holds it can post.
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if url := vmField(v, "URL"); url.IsNil() || url.Elem().String() == "" {
				return nil
			}
			return refuseVMLiteralCredential("webhook_url", "webhook_url_secret", p)
		}); err != nil {
			return err
		}
	case vmJiraType:
		// The custom fields are free JSON too, one value per field name; the
		// names are map keys, which the walk below reads.
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			fields := val().(vmv1beta1.JiraConfig).Fields
			for _, name := range slices.Sorted(maps.Keys(fields)) {
				seen, err := vmURLInRaw(fields[name].Raw)
				if err != nil {
					// The name is not written: it is not checked yet.
					return errors.Wrap(err, "custom_fields")
				}
				// A name that is itself such a URL is refused by the walk below,
				// which never writes it into the refusal.
				if seen != vmSeenNothing && vmURLSee(reflect.ValueOf(name)) == vmSeenNothing {
					return errors.Wrapf(vmURLRefusal(seen, p), "custom_fields.%s", name)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	case vmHTTPRouteType:
		// The extra rules of the HTTPRoute the operator creates are free JSON:
		// a URL with a password anywhere in one, and a credential header a
		// filter sets or a match names (go-kure/launcher#1881: a match of type
		// RegularExpression whose value is a pattern names none).
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			for i, rule := range val().(vmv1beta1.EmbeddedHTTPRoute).ExtraRules {
				node, err := vmDecodeRaw(rule.Raw)
				if err != nil {
					return errors.Wrapf(err, "extraRules[%d]", i)
				}
				if seen := vmURLInNode(node); seen != vmSeenNothing {
					return errors.Wrapf(vmURLRefusal(seen, p), "extraRules[%d]", i)
				}
				vmDropPatternMatches(node)
				if header := vmHeaderInNode(node); header != "" {
					if err := refuseVMLiteralCredential("header "+header, "a header the gateway adds from a Secret", p); err != nil {
						return errors.Wrapf(err, "extraRules[%d]", i)
					}
				}
			}
			return nil
		}); err != nil {
			return err
		}
	case vmRouteType:
		// The child routes are nodes the operator leaves open: no type says what
		// their keys are, so every string of one is read for a URL with a
		// password.
		if err := place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			for i, route := range val().(vmv1beta1.Route).RawRoutes {
				seen, err := vmURLInRaw(route.Raw)
				if err != nil {
					return errors.Wrapf(err, "routes[%d]", i)
				}
				if seen != vmSeenNothing {
					return errors.Wrapf(vmURLRefusal(seen, p), "routes[%d]", i)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if t.PkgPath() != vmPkg && t.PkgPath() != vmPkgV1 {
		return nil
	}
	return vmFields(t, v, func(name string, f reflect.StructField, fv reflect.Value) error {
		// access_log.headers lists header names to log: no value sits there.
		if t == vmAccessLogType && name == "headers" {
			return nil
		}
		if err := vmTextCredential(p, name, f.Type, fv, vmJoin(path, name), vmRemovesEmptyHeaders[t], place); err != nil {
			return err
		}
		return vmWalk(p, f.Type, fv, vmJoin(path, name), place)
	})
}

// vmURLField says a string field of the operator's types is named for a URL
// the operator passes on (one ending in url, endpoint or host). Every string
// field is checked by its value (vmTextCredential); these are the places the
// kind's bounds declare and its walk inventory pins, since a property's
// declared classes each need a tested row.
func vmURLField(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, "url") || strings.HasSuffix(name, "endpoint") || strings.HasSuffix(name, "host")
}

// vmCredentialHeaders are the request headers whose value is a credential.
var vmCredentialHeaders = []string{"Authorization", "Proxy-Authorization"}

// vmCredentialHeader reports whether name is one of vmCredentialHeaders.
func vmCredentialHeader(name string) bool {
	return slices.ContainsFunc(vmCredentialHeaders, func(c string) bool {
		return strings.EqualFold(strings.TrimSpace(name), c)
	})
}

// vmCredentialNames are the last name segments (after the last ".", lower case,
// without "-" and "_") of a flag, an OAuth2 parameter or a query argument whose
// value is a credential (go-kure/launcher#1877): the forms VictoriaMetrics, OAuth2
// and the usual HTTP APIs give one. A segment that ends in authkey is one too.
// The forms that name a file or a Secret (passwordFile, bearerTokenFile,
// configReloadAuthKeySecret) are not in the list, and pass.
var vmCredentialNames = []string{
	"password", "bearertoken", "token", "accesstoken", "refreshtoken", "apikey", "license",
	"clientsecret", "clientassertion", "assertion", "subjecttoken", "actortoken",
}

// vmNameReadable reports whether name is made of ASCII letters, digits, ".", "-"
// and "_" only: a name the credential rule can read, and a refusal can write
// without writing a URL or a value. It is requiredfields.Readable, the one test
// every refusal that writes an author's key or name holds it to
// (go-kure/launcher#1878).
func vmNameReadable(name string) bool { return requiredfields.Readable(name) }

// vmCredentialName reports whether the readable name (vmNameReadable) names a
// credential (vmCredentialNames).
func vmCredentialName(name string) bool {
	segment := strings.ToLower(name[strings.LastIndex(name, ".")+1:])
	segment = strings.NewReplacer("-", "", "_", "").Replace(segment)
	return slices.Contains(vmCredentialNames, segment) || strings.HasSuffix(segment, "authkey")
}

// refuseVMNamedValue refuses, where the policy forbids explicit secrets, a value
// under name that names a credential, or under a name the rule cannot read (a
// percent-encoded one can name a credential), at the field label returns for it;
// unread says the name could not be read, and the label then does not write it.
// It never quotes the value. ref names where a credential goes instead.
func refuseVMNamedValue(name string, label func(unread bool) string, ref string, p oam.Policy) error {
	if !vmNameReadable(name) {
		if oam.ExplicitSecretsAllowed(p) {
			return nil
		}
		return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf("%s: has a character other than ASCII letters, digits, \".\", \"-\" and \"_\", so whether it names a credential cannot be read, and the environment policy forbids explicit secrets; write the name in those characters, or %s", label(true), ref))
	}
	if vmCredentialName(name) {
		return refuseVMLiteralCredential(label(false), ref, p)
	}
	return nil
}

// vmNamedValueMaps are the maps of strings whose keys name what their values are:
// the flags the operator passes on, and the OAuth2 parameters of a token request.
// Each names where a credential goes instead.
var vmNamedValueMaps = map[string]string{
	"extraArgs":               "a flag that reads it from a file, with the Secret mounted through secrets",
	"configReloaderExtraArgs": "a flag that reads it from a file, with the Secret mounted through secrets",
	"endpoint_params":         "the Secret fields of the same block",
	"endpointParams":          "the Secret fields of the same block",
}

// vmQueryArgRef is where a credential in a vmauth query argument goes instead.
const vmQueryArgRef = "a credential the backend reads from a Secret, or a header vmauth is given out of band"

// vmQueryArgLabel labels the query argument at index i of the list at path by its
// name, or, where the name could not be read, without it.
func vmQueryArgLabel(path string, i int, name string) func(unread bool) string {
	return func(unread bool) string {
		if unread {
			return fmt.Sprintf("%s[%d] (a name that could not be read)", path, i)
		}
		return fmt.Sprintf("%s[%d] (%s)", path, i, name)
	}
}

// enforceVMEnv refuses a literal environment value of env that is a URL with a
// password in its user info (go-kure/launcher#1877), at at[i].value. A variable's
// name says nothing launcher can rely on, so only the value is read, and a value
// taken from a Secret (valueFrom) passes.
func enforceVMEnv(env []corev1.EnvVar, at string, p oam.Policy) error {
	for i, e := range env {
		if seen := vmURLSee(reflect.ValueOf(e.Value)); seen != vmSeenNothing {
			return errors.Wrap(vmURLRefusalFor(seen, "valueFrom.secretKeyRef", p), fmt.Sprintf("%s[%d].value", at, i))
		}
	}
	return nil
}

// enforceVMHeaderMap holds the `http_headers` map of an HTTP client config: a
// literal value of a credential header, and a URL with a password in any value or
// header name.
func enforceVMHeaderMap(headers map[string]vmv1beta1.HTTPHeaderConfig, p oam.Policy) error {
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if seen := vmURLSee(reflect.ValueOf(name)); seen != vmSeenNothing {
			return errors.Wrap(vmURLRefusal(seen, p), "http_headers"+vmKeyLabel(seen))
		}
		values := headers[name].Values
		if vmCredentialHeader(name) && len(values) > 0 {
			return refuseVMLiteralCredential("http_headers."+strings.TrimSpace(name)+".values", "secrets", p)
		}
		for i, value := range values {
			if seen := vmURLSee(reflect.ValueOf(value)); seen != vmSeenNothing {
				return errors.Wrap(vmURLRefusal(seen, p), fmt.Sprintf("http_headers.%s.values[%d]", name, i))
			}
		}
	}
	return nil
}

// vmURLInRaw is vmURLInNode on a free JSON value. The error of one that does not
// decode never quotes it.
func vmURLInRaw(raw []byte) (vmURLSeen, error) {
	node, err := vmDecodeRaw(raw)
	if err != nil {
		return vmSeenNothing, err
	}
	return vmURLInNode(node), nil
}

// vmDecodeRaw decodes a free JSON value. The error never quotes it.
func vmDecodeRaw(raw []byte) (any, error) {
	var node any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	// A number no float64 holds is still a value of the document.
	decoder.UseNumber()
	if err := decoder.Decode(&node); err != nil {
		return nil, errors.New("does not decode as JSON")
	}
	return node, nil
}

// vmHeaderInNode returns the credential header an object of a decoded JSON node
// gives a value, as {name, value}, or "" for none.
func vmHeaderInNode(node any) string {
	switch n := node.(type) {
	case []any:
		for _, element := range n {
			if header := vmHeaderInNode(element); header != "" {
				return header
			}
		}
	case map[string]any:
		// The operator may decode the rule with encoding/json, which matches the
		// keys of an object in any case, so name and value are read in any case.
		header, valued := "", false
		for _, key := range slices.Sorted(maps.Keys(n)) {
			text, _ := n[key].(string)
			switch {
			case strings.EqualFold(key, "name") && vmCredentialHeader(text):
				header = strings.TrimSpace(text)
			case strings.EqualFold(key, "value") && text != "":
				valued = true
			}
		}
		if header != "" && valued {
			return header
		}
		for _, key := range slices.Sorted(maps.Keys(n)) {
			if header := vmHeaderInNode(n[key]); header != "" {
				return header
			}
		}
	}
	return ""
}

// vmDropPatternMatches removes from a decoded rule of an HTTPRoute the value of
// each header and query match (rule.matches[].headers and .queryParams) of type
// RegularExpression whose value is a pattern with an open-ended part
// (vmRegexOpenEnded). Such a value is what the gateway matches a request
// against, so it holds no credential. A match of type Exact, one with no type
// (Exact is the default), one of any other type, and a pattern that matches a
// finite set of written texts are left, so vmHeaderInNode reads them. The same
// match anywhere else in the rule is not a match of the route and is left too.
// Only the match's own value goes: what its entry holds below stays read.
func vmDropPatternMatches(rule any) {
	r, _ := rule.(map[string]any)
	matches, _ := r["matches"].([]any)
	for _, m := range matches {
		match, _ := m.(map[string]any)
		for _, list := range []string{"headers", "queryParams"} {
			entries, _ := match[list].([]any)
			for _, entry := range entries {
				e, _ := entry.(map[string]any)
				if value, isString := e["value"].(string); isString && e["type"] == "RegularExpression" && vmRegexOpenEnded(value) {
					delete(e, "value")
				}
			}
		}
	}
}

// vmPatternTexts is the most texts a pattern may match for a person to have
// written them out: a pattern that matches more has an open-ended part, and its
// value is no credential.
const vmPatternTexts = 256

// vmRegexOpenEnded says a regular expression matches more than vmPatternTexts
// distinct texts (the upper- and lower-case forms of a letter count as one, so a
// case-insensitive literal is one text): it holds a part that matches any
// character, a star or a plus
// (a repeat with no maximum is simplified to one), or a choice wide enough (a
// class like [a-z] repeated). A literal (anchored or not, escaped characters
// included), a finite alternation, an optional part or a bounded repeat matches
// only the few texts written in it, so its value is as much those texts as an
// Exact match's is. The parser merges an alternation of single characters into
// a class, which is why the texts are enumerated. A value the Go regexp syntax
// cannot read is not open-ended: another dialect may read it as one text, so it
// is refused (a PCRE-only pattern with a real open part is refused too).
func vmRegexOpenEnded(pattern string) bool {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return false
	}
	work := vmPatternWork
	_, state := vmRegexTexts(re.Simplify(), &work)
	return state == vmTextsOpen
}

// vmPatternBytes is the most bytes the texts of one step of the enumeration may
// hold together. A short pattern can stand for very long texts (a repeat of
// 1000), and a step rebuilds them all: past the budget the enumeration stops
// and the pattern is refused, as a pattern that cannot be read is.
const vmPatternBytes = 64 << 10

// vmPatternWork is the work the whole enumeration of one pattern may do, in
// bytes built plus a fixed charge per node visited and per text pair joined. A
// part under a repeat is enumerated again for every copy, so a bound on a step
// is no bound on the pattern: the budget is shared by every call.
const vmPatternWork = 4 << 20

// vmCharge takes n from the work left, and says whether any is left.
func vmCharge(work *int, n int) bool {
	*work -= n
	return *work >= 0
}

// What vmRegexTexts found: a few texts written out, a part that matches more
// than vmPatternTexts of them or has no maximum, or texts too long to enumerate.
const (
	vmTextsFew = iota
	vmTextsOpen
	vmTextsTooLong
)

// vmRegexTexts returns the distinct texts a parsed expression matches, where it
// matches few enough (vmTextsFew); else no texts and why. Every node it visits
// is charged to work (vmPatternWork).
func vmRegexTexts(re *syntax.Regexp, work *int) ([]string, int) {
	if !vmCharge(work, 64) {
		return nil, vmTextsTooLong
	}
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL, syntax.OpStar, syntax.OpPlus:
		return nil, vmTextsOpen
	case syntax.OpLiteral:
		return []string{string(re.Rune)}, vmTextsFew
	case syntax.OpCharClass:
		var texts []string
		for i := 0; i+1 < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if len(texts) == vmPatternTexts {
					return nil, vmTextsOpen
				}
				texts = append(texts, string(r))
			}
		}
		return texts, vmTextsFew
	case syntax.OpQuest:
		texts, state := vmRegexTexts(re.Sub[0], work)
		if state != vmTextsFew {
			return nil, state
		}
		return vmDistinctTexts(append(texts, ""), work)
	case syntax.OpAlternate:
		var all []string
		size := 0
		for _, sub := range re.Sub {
			texts, state := vmRegexTexts(sub, work)
			if state != vmTextsFew {
				return nil, state
			}
			if size += vmTextsSize(texts); size > vmPatternBytes {
				return nil, vmTextsTooLong
			}
			all = append(all, texts...)
		}
		return vmDistinctTexts(all, work)
	case syntax.OpConcat:
		product := []string{""}
		for _, sub := range re.Sub {
			texts, state := vmRegexTexts(sub, work)
			if state != vmTextsFew {
				return nil, state
			}
			if len(texts) == 0 || len(product) == 0 {
				return nil, vmTextsFew
			}
			// A concatenation of two sets of texts holds at least as many
			// distinct texts as the two hold together, less one.
			if len(product)+len(texts)-1 > vmPatternTexts {
				return nil, vmTextsOpen
			}
			joined := len(texts)*vmTextsSize(product) + len(product)*vmTextsSize(texts)
			if joined > vmPatternBytes || !vmCharge(work, joined+64*len(product)*len(texts)) {
				return nil, vmTextsTooLong
			}
			var next []string
			for _, head := range product {
				for _, tail := range texts {
					next = append(next, head+tail)
				}
			}
			if product, state = vmDistinctTexts(next, work); state != vmTextsFew {
				return nil, state
			}
		}
		return product, vmTextsFew
	case syntax.OpCapture:
		return vmRegexTexts(re.Sub[0], work)
	case syntax.OpNoMatch, syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine,
		syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary,
		syntax.OpRepeat: // a repeat is simplified away before this
	}
	return []string{""}, vmTextsFew
}

// vmDistinctTexts is texts with the repeats taken out, or why there are too many.
// Sorting them is charged to work.
func vmDistinctTexts(texts []string, work *int) ([]string, int) {
	if !vmCharge(work, vmTextsSize(texts)+64*len(texts)) {
		return nil, vmTextsTooLong
	}
	distinct := slices.Compact(slices.Sorted(slices.Values(texts)))
	switch {
	case len(distinct) > vmPatternTexts:
		return nil, vmTextsOpen
	case vmTextsSize(distinct) > vmPatternBytes:
		return nil, vmTextsTooLong
	}
	return distinct, vmTextsFew
}

// vmTextsSize is the bytes of texts together.
func vmTextsSize(texts []string) int {
	size := 0
	for _, text := range texts {
		size += len(text)
	}
	return size
}

// vmURLInNode finds a URL with a password in any string or key of a decoded
// JSON node.
func vmURLInNode(node any) vmURLSeen {
	switch n := node.(type) {
	case string:
		return vmURLSee(reflect.ValueOf(n))
	case []any:
		for _, element := range n {
			if seen := vmURLInNode(element); seen != vmSeenNothing {
				return seen
			}
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(n)) {
			if seen := vmURLSee(reflect.ValueOf(key)); seen != vmSeenNothing {
				return seen
			}
			if seen := vmURLInNode(n[key]); seen != vmSeenNothing {
				return seen
			}
		}
	}
	return vmSeenNothing
}

// vmKeyLabel locates a map key that is itself a URL with user info, which is
// never written into the refusal, in words that say what the check saw.
func vmKeyLabel(seen vmURLSeen) string {
	if seen == vmSeenUnparsed {
		return "[a key with user info]"
	}
	return "[a key with a password]"
}

// vmHeaderLists are the fields that list headers as "name: value": `headers`,
// and the response headers and source-header matches of vmauth.
var vmHeaderLists = []string{"headers", "response_headers", "src_headers"}

// vmRemovesEmptyHeaders are the types whose header lists are vmauth's, where a
// header written with no value removes it: it holds no credential.
var vmRemovesEmptyHeaders = map[reflect.Type]bool{
	reflect.TypeFor[vmv1beta1.VMAuthSpec]():                       true,
	reflect.TypeFor[vmv1beta1.VMAuthUnauthorizedUserAccessSpec](): true,
	reflect.TypeFor[vmv1beta1.TargetRef]():                        true,
	reflect.TypeFor[vmv1beta1.UnauthorizedAccessConfigURLMap]():   true,
}

// vmTextCredential holds a free-text field that can carry a credential in the
// clear: a header list (vmHeaderLists; the operator joins several in one element
// with "^^", except in a vmauth list, where an element is one header) naming a
// credential header, and any string field whose value is a
// URL with a password in its user info, whatever the field is named (a ...File
// field can name a URL VictoriaMetrics fetches). name is the field's json name, t
// its type; removal says a header with no value is not read as a credential.
func vmTextCredential(p oam.Policy, name string, t reflect.Type, v reflect.Value, path string, removal bool, place func(vmPlace, func() error) error) error {
	switch {
	case name == "url_prefix" && t == reflect.TypeFor[vmv1beta1.StringOrArray]():
		// A vmauth backend URL. The type is that of a relabel pattern too, so
		// it is the field name that says this one holds URLs.
		return place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if !v.IsValid() {
				return nil
			}
			for _, prefix := range v.Interface().(vmv1beta1.StringOrArray) {
				if seen := vmURLSee(reflect.ValueOf(prefix)); seen != vmSeenNothing {
					return vmURLRefusal(seen, p)
				}
			}
			return nil
		})
	case slices.Contains(vmHeaderLists, name) && t == reflect.TypeFor[[]string]():
		return place(vmPlace{path, oam.RefusalExplicitSecret}, func() error {
			if !v.IsValid() {
				return nil
			}
			for i, element := range v.Interface().([]string) {
				// vmauth takes all after the first colon as the value, "^^" and
				// all: its element is one header, and one with no value removes it.
				// The other kinds' lists are joined with "^^" by the operator, so
				// there an element holds as many headers as it has parts.
				headers := []string{element}
				if !removal {
					headers = strings.Split(element, "^^")
				}
				for _, header := range headers {
					key, value, _ := strings.Cut(header, ":")
					if vmCredentialHeader(key) && (!removal || strings.TrimSpace(value) != "") {
						return refuseVMLiteralCredential(fmt.Sprintf("[%d]", i), "the Secret fields of the same block", p)
					}
				}
			}
			// A header list is a list of strings too: a URL with a password in it
			// is a credential whatever header it sits in.
			if at, seen := vmURLPasswordIn(v); seen != vmSeenNothing {
				return errors.Wrap(vmURLRefusal(seen, p), at)
			}
			return nil
		})
	case vmNamedValueMaps[name] != "" && t == reflect.TypeFor[map[string]string]() && v.IsValid():
		// Key by key: a key that is itself a URL with user info (vmKeyLabel), a value
		// that is a URL with a password, then a flag or an OAuth2 parameter named
		// for a credential or by a name that cannot be read (go-kure/launcher#1877).
		// A key that cannot be read is never written, whichever refuses it.
		m := v.Interface().(map[string]string)
		for _, key := range slices.Sorted(maps.Keys(m)) {
			if seen := vmURLSee(reflect.ValueOf(key)); seen != vmSeenNothing {
				return errors.Wrap(vmURLRefusal(seen, p), path+vmKeyLabel(seen))
			}
			if m[key] == "" {
				continue
			}
			label := func(unread bool) string {
				if unread {
					return path + requiredfields.UnreadableKey
				}
				return path + "[" + key + "]"
			}
			if seen := vmURLSee(reflect.ValueOf(m[key])); seen != vmSeenNothing {
				return errors.Wrap(vmURLRefusal(seen, p), label(!vmNameReadable(key)))
			}
			if err := refuseVMNamedValue(key, label, vmNamedValueMaps[name], p); err != nil {
				return err
			}
		}
	case name == "src_query_args" && t == reflect.TypeFor[[]string]() && v.IsValid():
		// The query arguments a request must match, each name=value: one named for
		// a credential holds it. The refusal names the argument, never its value.
		if err := vmURLLeaves(v, path, p); err != nil {
			return err
		}
		for i, arg := range v.Interface().([]string) {
			argName, value, _ := strings.Cut(arg, "=")
			if value == "" {
				continue
			}
			label := vmQueryArgLabel(path, i, argName)
			// The value after the name: a URL with a password there is a
			// credential whatever the name, which the whole-element read above
			// does not see.
			if seen := vmURLSee(reflect.ValueOf(value)); seen != vmSeenNothing {
				return errors.Wrap(vmURLRefusal(seen, p), label(!vmNameReadable(argName)))
			}
			if err := refuseVMNamedValue(argName, label, vmQueryArgRef, p); err != nil {
				return err
			}
		}
	case name == "query_args" && t == reflect.TypeFor[[]vmv1beta1.QueryArg]() && v.IsValid():
		// The query arguments vmauth adds to the backend request; the walk reads
		// their values for a URL below.
		for i, arg := range v.Interface().([]vmv1beta1.QueryArg) {
			if !slices.ContainsFunc(arg.Values, func(s string) bool { return s != "" }) {
				continue
			}
			if err := refuseVMNamedValue(arg.Name, vmQueryArgLabel(path, i, arg.Name), vmQueryArgRef, p); err != nil {
				return err
			}
		}
	case t == reflect.TypeFor[string]() || t == reflect.TypeFor[*string]():
		hold := func() error {
			seen := vmURLSee(v)
			if seen == vmSeenNothing {
				return nil
			}
			return vmURLRefusal(seen, p)
		}
		if vmURLField(name) {
			return place(vmPlace{path, oam.RefusalExplicitSecret}, hold)
		}
		if !v.IsValid() {
			// The inventory of the type (a nil value): not a declared place.
			return nil
		}
		if err := hold(); err != nil {
			return errors.Wrap(err, path)
		}
	case v.IsValid():
		// Every other string leaf: each element of a list of strings (a VMAlert's
		// rulePath, which vmalert reads over HTTP) and each value of a map of
		// strings or of lists of strings (extraArgs, where a flag such as
		// -remoteWrite.url can be passed). StringOrArray, the type of a relabel
		// regex and if and of a stream-aggregation match, holds patterns and
		// series selectors, which no flag reads as a URL, and is left out.
		return vmURLLeaves(v, path, p)
	}
	return nil
}

// vmURLLeaves refuses a URL with a password in the string leaves of v
// (vmURLPasswordIn), at path and the index or key where it sits.
func vmURLLeaves(v reflect.Value, path string, p oam.Policy) error {
	if at, seen := vmURLPasswordIn(v); seen != vmSeenNothing {
		return errors.Wrap(vmURLRefusal(seen, p), path+at)
	}
	return nil
}

// vmURLSeen is what the check saw in a string.
type vmURLSeen int

const (
	// vmSeenNothing: no URL with user info.
	vmSeenNothing vmURLSeen = iota
	// vmSeenPassword: a URL that parses, with a password in its user info.
	vmSeenPassword
	// vmSeenUnparsed: a URL that does not parse, whose raw text has user info
	// that may hold a password.
	vmSeenUnparsed
)

// vmURLRefusal refuses what the check saw where the policy forbids explicit
// secrets, in words that say what it saw: a password, or user info it could
// not read that may hold one. It never quotes the value.
func vmURLRefusal(seen vmURLSeen, p oam.Policy) error {
	return vmURLRefusalFor(seen, "the Secret fields of the same block", p)
}

// vmURLRefusalFor is vmURLRefusal naming ref as the field that refers to a
// Secret instead.
func vmURLRefusalFor(seen vmURLSeen, ref string, p oam.Policy) error {
	if seen != vmSeenUnparsed {
		return refuseVMLiteralCredential("password in the user info", ref, p)
	}
	if oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf("a URL that does not parse and has user info that may hold a password: the environment policy forbids explicit secrets; name the key of a Secret created out of band instead (%s)", ref))
}

// vmURLPasswordIn finds a URL with a password in the string leaves of v: a
// string of a named type, a pointer to one, the elements of a list of strings,
// the values of a map of strings or of lists of strings (vmURLSee). It returns
// where, as an index or a key, empty for v itself, and what it saw.
func vmURLPasswordIn(v reflect.Value) (string, vmURLSeen) {
	if v.Type() == reflect.TypeFor[vmv1beta1.StringOrArray]() {
		return "", vmSeenNothing
	}
	switch v.Kind() {
	case reflect.String:
		// A named string type (BytesString, an enum).
		return "", vmURLSee(v)
	case reflect.Pointer:
		// A pointer to a string or to a list of strings (a stream-aggregation
		// rule's drop_input_labels); a pointer to a struct holds no leaf of its
		// own, since the walk reaches the struct's fields itself.
		if v.IsNil() || v.Type().Elem().Kind() == reflect.Struct {
			return "", vmSeenNothing
		}
		return vmURLPasswordIn(v.Elem())
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.String {
			return "", vmSeenNothing
		}
		for i := range v.Len() {
			if seen := vmURLSee(v.Index(i)); seen != vmSeenNothing {
				return fmt.Sprintf("[%d]", i), seen
			}
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return "", vmSeenNothing
		}
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
		for _, k := range keys {
			// A key that is itself a URL with a password is refused, and never
			// written into the refusal.
			if seen := vmURLSee(k); seen != vmSeenNothing {
				return vmKeyLabel(seen), seen
			}
			value := v.MapIndex(k)
			if at, seen := vmURLPasswordIn(value); seen != vmSeenNothing {
				return "[" + k.String() + "]" + at, seen
			}
		}
	default:
		// A number, a boolean or a struct holds no string leaf of its own; the
		// walk reaches a struct's fields itself.
	}
	return "", vmSeenNothing
}

// vmURLSee says what the string (or *string) value v holds: a URL with a scheme
// and a password in its user info (vmSeenPassword), or, where url.Parse
// rejects it, a raw text whose user info may hold one (vmSeenUnparsed). A value
// that is neither (a path, a host:port, a relabel pattern) holds nothing.
func vmURLSee(v reflect.Value) vmURLSeen {
	if !v.IsValid() {
		return vmSeenNothing
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return vmSeenNothing
		}
		v = v.Elem()
	}
	s := v.String()
	u, err := url.Parse(s)
	if err != nil {
		// url.Parse rejects a password holding a / or a bad escape, which the
		// program reading the value may still send: read the raw text then, a
		// scheme, "://", and a ':' in the part before the last '@'.
		m := vmURLPrefix.FindStringIndex(s)
		if m == nil {
			return vmSeenNothing
		}
		rest := s[m[1]:]
		if at := strings.LastIndex(rest, "@"); at > 0 && strings.Contains(rest[:at], ":") {
			return vmSeenUnparsed
		}
		return vmSeenNothing
	}
	if u.Scheme == "" || u.User == nil {
		return vmSeenNothing
	}
	if _, ok := u.User.Password(); ok {
		return vmSeenPassword
	}
	return vmSeenNothing
}

// vmURLPrefix is a URL's scheme and "://" at the start of a value.
var vmURLPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// refuseVMClusterRBAC refuses a spec for which the operator creates a
// ClusterRole and a ClusterRoleBinding (creates: the kind's own predicate)
// under a policy that forbids cluster-scoped objects: the build never sees
// those objects, so no object kind check holds them.
func refuseVMClusterRBAC(creates bool, p oam.Policy) error {
	kp, ok := p.(oam.ObjectKindPolicy)
	if !creates || !ok || kp.AllowClusterScopedObjects() {
		return nil
	}
	return oam.NewPolicyRefusal(oam.RefusalObjectKind, "serviceAccountName: unset, so the VictoriaMetrics operator creates the service account and, for the scraping or the remote-write Secrets it reads, a ClusterRole and a ClusterRoleBinding, which the environment policy forbids (it allows no cluster-scoped object); name a service account whose permissions are granted outside the build, or set ingestOnlyMode to true with no remote-write Secret")
}

// vmField returns the named field of the struct value v, or the zero Value
// where v is not valid.
func vmField(v reflect.Value, name string) reflect.Value {
	if !v.IsValid() {
		return reflect.Value{}
	}
	return v.FieldByName(name)
}

func vmJoin(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// enforceVMWalk holds every place of spec (a pointer to a spec type) to p, in
// the order of the type's fields, and returns the first refusal.
func enforceVMWalk(spec any, p oam.Policy) error {
	v := reflect.ValueOf(spec)
	return vmWalk(p, v.Type(), v, "", func(pl vmPlace, hold func() error) error {
		if err := hold(); err != nil {
			return errors.Wrap(err, strings.TrimPrefix(pl.path, "."))
		}
		return nil
	})
}

// vmWalkPlaces returns the places the walk reaches below the spec type t, by
// path, each with the classes it can raise, sorted: the inventory the kind's test
// pins, so a field a version bump adds that the walk would reach fails a test.
func vmWalkPlaces(t reflect.Type) []string {
	byPath := map[string][]string{}
	_ = vmWalk(nil, reflect.PointerTo(t), reflect.Value{}, "", func(pl vmPlace, _ func() error) error {
		byPath[pl.path] = append(byPath[pl.path], string(pl.class))
		return nil
	})
	var out []string
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		out = append(out, path+": "+strings.Join(slices.Sorted(slices.Values(byPath[path])), ","))
	}
	return out
}

// vmBounds returns the bounds of a kind whose spec type is t: for each
// top-level property, the classes the walk can raise below it, plus the classes
// of the places the walk does not read (extra, by property).
func vmBounds(t reflect.Type, extra map[string][]oam.RefusalClass) map[string][]oam.RefusalClass {
	classes := map[string]map[oam.RefusalClass]bool{}
	add := func(prop string, class oam.RefusalClass) {
		if classes[prop] == nil {
			classes[prop] = map[oam.RefusalClass]bool{}
		}
		classes[prop][class] = true
	}
	_ = vmFields(t, reflect.Value{}, func(name string, f reflect.StructField, _ reflect.Value) error {
		return vmWalk(nil, f.Type, reflect.Value{}, name, func(pl vmPlace, _ func() error) error {
			add(name, pl.class)
			return nil
		})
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

// vmImage is one place that names an image the kubelet pulls.
type vmImage struct {
	field string
	ref   string
	// chosen says the operator chooses the image when ref is empty and the
	// section that runs it is on: a field the author can set that the document
	// left empty.
	chosen bool
	// levelOnly says the registry allowlist is held elsewhere (by the walk), so
	// only the image level and the image references read it.
	levelOnly bool
}

// vmImageField is the image the operator composes from an image object, the
// string the kubelet pulls (Image.Reference). An object that names no
// repository names no image.
func vmImageField(field string, im vmv1beta1.Image, chosen bool) vmImage {
	if im.Repository == "" {
		return vmImage{field: field + ".repository", chosen: chosen}
	}
	return vmImage{field: field, ref: im.Reference()}
}

// vmCommonImages are the images every instance kind names or leaves to the
// operator: the image object, the config reloader's image (its `Tag` field is
// used as the whole image when `configReloaderImage` is empty, operator
// build/defaults.go addDefaultsToConfigReloader) and each listed init and
// regular container. An empty reloader image is the operator's choice only
// where it starts a reloader (reloaderStarts: the kind's own predicate, as
// VMSingle.HasConfigReloader); where it starts none, the image is never pulled.
//
// componentVersion is the spec's `componentVersion`: the operator uses it as the
// tag of `image` when `image.tag` is empty (build/defaults.go
// addDefaultsToCommonParams, v0.76.0), so the reference is read with it, and
// with the enterprise suffix the operator then adds where the spec provides a
// licence (license: vmv1beta1.EnterpriseTag).
func vmCommonImages(c *vmv1beta1.CommonAppsParams, r *vmv1beta1.CommonConfigReloaderParams, componentVersion string, license *vmv1beta1.License, reloaderStarts bool) []vmImage {
	main := c.Image
	if main.Tag == "" && componentVersion != "" {
		main.Tag = componentVersion
		if license.IsProvided() {
			main.Tag = vmv1beta1.EnterpriseTag(main.Tag)
		}
	}
	images := []vmImage{vmImageField("image", main, true)}
	if r != nil {
		images = append(images, vmReloaderImage(r, reloaderStarts))
	}
	for i, ctr := range c.InitContainers {
		if ctr.Image != "" {
			images = append(images, vmImage{field: fmt.Sprintf("initContainers[%d].image", i), ref: ctr.Image})
		}
	}
	for i, ctr := range c.Containers {
		if ctr.Image != "" {
			images = append(images, vmImage{field: fmt.Sprintf("containers[%d].image", i), ref: ctr.Image})
		}
	}
	// An image volume is pulled by the kubelet as a container's image is, so its
	// reference is held to the same level (the registry allowlist is held by the
	// walk, enforceVolumeSourcePolicy).
	for i, v := range c.Volumes {
		if v.Image != nil && v.Image.Reference != "" {
			images = append(images, vmImage{field: fmt.Sprintf("volumes[%d].image.reference", i), ref: v.Image.Reference, levelOnly: true})
		}
	}
	return images
}

// vmReloaderImage is the config reloader's image: configReloaderImage, else
// configReloaderImageTag as the whole image, else the operator's choice where it
// starts a reloader (reloaderStarts).
func vmReloaderImage(r *vmv1beta1.CommonConfigReloaderParams, reloaderStarts bool) vmImage {
	switch {
	case r.ConfigReloaderImage != "":
		return vmImage{field: "configReloaderImage", ref: r.ConfigReloaderImage}
	case r.ConfigReloaderImageTag != "":
		return vmImage{field: "configReloaderImageTag", ref: r.ConfigReloaderImageTag}
	default:
		return vmImage{field: "configReloaderImage", chosen: reloaderStarts}
	}
}

// vmImageReferences lists the images a kind names, for the Transformer's
// reading of them at the policy's level.
func vmImageReferences(images []vmImage) []oam.ImageReference {
	var refs []oam.ImageReference
	for _, im := range images {
		if im.ref != "" {
			refs = append(refs, oam.ImageReference{Field: im.field, Reference: im.ref})
		}
	}
	return refs
}

// validateVMImages holds each named image to level.
func validateVMImages(images []vmImage, level oam.ImageReferenceLevel) error {
	for _, im := range images {
		if im.ref == "" {
			continue
		}
		if err := ValidateImageRefAt(im.ref, level); err != nil {
			return errors.Wrap(err, im.field)
		}
	}
	return nil
}

// enforceVMImages holds each named image to the registry allowlist, and, under
// a non-empty list, refuses an image the document leaves to the operator where
// the document has a field to name it (the operator's own choice is one the
// build never sees, so no allowlist can hold it).
func enforceVMImages(images []vmImage, p oam.Policy) error {
	allowed := p.AllowedRegistries()
	for _, im := range images {
		switch {
		case im.levelOnly:
			// The walk holds the registry of this one.
		case im.ref != "":
			if err := enforceAllowedRegistries(im.ref, allowed); err != nil {
				return errors.Wrap(err, im.field)
			}
		case im.chosen && len(allowed) > 0:
			return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("%s: unset, so the VictoriaMetrics operator chooses the image the pods run, which the allowed registries %v cannot hold; name an image from one of them", im.field, allowed))
		}
	}
	return nil
}

// refuseVMVPA refuses a `vpa` section where the policy bounds cpu or memory: the
// operator makes a VerticalPodAutoscaler of it, which changes the pods'
// resources after admission, past any maximum. Without such a bound the
// section passes as authored (it is held as the JSON written, vmv1beta1.EmbeddedVPA).
func refuseVMVPA(vpa *vmv1beta1.EmbeddedVPA, p oam.Policy) error {
	if vpa == nil || (p.MaxCPU() == "" && p.MaxMemory() == "") {
		return nil
	}
	return oam.NewPolicyRefusal(oam.RefusalResourceMaximum, "vpa: the operator creates a VerticalPodAutoscaler from it, which sets the pods' resources after admission and so past the policy's cpu and memory maximum; remove the section or lift the maximum")
}

// vmResources is the resources block of one container the operator builds, by
// its path in the spec, and the useDefaultResources that governs it.
type vmResources struct {
	field      string
	r          corev1.ResourceRequirements
	useDefault *bool
}

// vmCommonResources are the blocks of a section's main container and, where
// the operator starts one (reloaderStarts, as for vmCommonImages), its config
// reloader. useDefaultResources governs both (operator v0.76.0,
// build/defaults.go addDefaultsToConfigReloader).
func vmCommonResources(c *vmv1beta1.CommonAppsParams, r *vmv1beta1.CommonConfigReloaderParams, reloaderStarts bool) []vmResources {
	out := []vmResources{{"resources", c.Resources, c.UseDefaultResources}}
	if r != nil && reloaderStarts {
		out = append(out, vmResources{"configReloaderResources", r.ConfigReloaderResources, c.UseDefaultResources})
	}
	return out
}

// vmBackupResources adds the backup manager's block where the spec runs one;
// the spec's useDefaultResources governs it too (build/defaults.go
// addVMSingleDefaults).
func vmBackupResources(out []vmResources, field string, b *vmv1beta1.VMBackup, useDefault *bool) []vmResources {
	if b == nil {
		return out
	}
	return append(out, vmResources{field, b.Resources, useDefault})
}

// refuseVMDefaultResources refuses, under a cpu (memory) maximum, a block that
// writes neither the request nor the limit of cpu (memory) while
// useDefaultResources is not false: the operator then sets its own default
// request and limit of that resource (build/container.go Resources, per
// resource name), whose values its own configuration chooses, so no maximum can
// hold them (go-kure/launcher#1883).
func refuseVMDefaultResources(blocks []vmResources, p oam.Policy) error {
	for _, b := range blocks {
		if b.useDefault != nil && !*b.useDefault {
			continue
		}
		for _, dim := range []struct {
			name corev1.ResourceName
			max  string
		}{{corev1.ResourceCPU, p.MaxCPU()}, {corev1.ResourceMemory, p.MaxMemory()}} {
			if dim.max == "" {
				continue
			}
			if _, ok := b.r.Requests[dim.name]; ok {
				continue
			}
			if _, ok := b.r.Limits[dim.name]; ok {
				continue
			}
			return oam.NewPolicyRefusal(oam.RefusalResourceMaximum, fmt.Sprintf("%s: %s unset, so the VictoriaMetrics operator sets its own default %s request and limit, which its configuration chooses and the %s maximum %q cannot hold; name a %s request or limit, or set useDefaultResources to false", b.field, dim.name, dim.name, dim.name, dim.max, dim.name))
		}
	}
	return nil
}

// vmReplicaCount is the number of pods an unset replicaCount runs: one, the
// API server's default for the Deployment or StatefulSet the operator builds
// with it (build/deployment.go, build/statefulset.go), and the operator's own
// default for a VMAlertmanager.
func vmReplicaCount(n *int32) int32 {
	if n == nil {
		return 1
	}
	return *n
}
