package oam

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// A refusal by the ownership wrapper of an object that can repeat a sensitive
// value (go-kure/launcher#1784): it is reported as it came only when the objects
// without the value are refused in the same words.

// wrToken stands for a sensitive value, in an object name or a label.
const wrToken = "s3cr3t-token"

// wrReserved is the reserved key prefix of the cases.
const wrReserved = "platform.example/"

// sensitiveObjects is a component config whose objects are built from a value:
// Generate from the sensitive one, RenderWithoutSensitiveValues from plain.
type sensitiveObjects struct {
	build     func(token string) client.Object
	token     string
	plain     string
	sensitive bool
	// fails says the render without the values yields nothing.
	fails bool
}

func (c *sensitiveObjects) Generate(*stack.Application) ([]*client.Object, error) {
	obj := c.build(c.token)
	return []*client.Object{&obj}, nil
}

func (c *sensitiveObjects) RenderWithoutSensitiveValues() ([]client.Object, bool) {
	if !c.sensitive || c.fails {
		return nil, c.sensitive
	}
	return []client.Object{c.build(c.plain)}, true
}

// wrSite is one check of the wrapper, with an object it refuses.
type wrSite struct {
	name  string
	build func(token string) client.Object
	// kind and check are what the withheld text names.
	kind, check string
	// same is a value that gets the same refusal with and without the secret:
	// the object is refused for something the value is no part of.
	same     func(token string) client.Object
	kinds    *objectKindRules
	reserved bool
	target   *KubernetesVersion
}

func wrDeployment(name string) *appsv1.Deployment {
	return &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}
}

func wrConfigMap(name string, labels map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
	}
}

func wrService(name string) *corev1.Service {
	return &corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}
}

func wrSites(t *testing.T) []wrSite {
	t.Helper()
	forbidConfigMaps, err := parseObjectKinds("test", []schema.GroupKind{{Kind: "ConfigMap"}})
	if err != nil {
		t.Fatalf("parseObjectKinds: %v", err)
	}
	selecting := func(name string, selector *metav1.LabelSelector) client.Object {
		d := wrDeployment(name)
		d.Spec.Selector = selector
		return d
	}
	// fixed ignores the value: the object is the same with and without it.
	fixed := func(build func(string) client.Object) func(string) client.Object {
		return func(string) client.Object { return build("fixed") }
	}
	sites := []wrSite{
		{
			name: "object kind", kind: "ConfigMap", check: "object kind",
			build: func(v string) client.Object { return wrConfigMap(v, nil) },
			kinds: &objectKindRules{forbidden: forbidConfigMaps, allowCluster: true},
		},
		{
			name: "service name", kind: "Service", check: "service name",
			build:  func(v string) client.Object { return wrService("1" + v) },
			target: &KubernetesVersion{Major: 1, Minor: 35},
		},
		{
			name: "reserved key", kind: "ConfigMap", check: "reserved metadata keys",
			build: func(v string) client.Object {
				return wrConfigMap("cfg-"+v, map[string]string{wrReserved + v: "x"})
			},
			reserved: true,
		},
		{
			// A key in a Helm values tree (go-kure/launcher#1857): the holder
			// whose text names the path is withheld like every other. A chart
			// renders an unstructured object, of no type the decode knows, so
			// the withheld text names no kind.
			name: "reserved key in Helm values", kind: "object", check: "reserved metadata keys",
			build: func(v string) client.Object {
				return &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
					"metadata": map[string]any{"name": "web-" + v},
					"spec": map[string]any{"values": map[string]any{
						"podLabels": map[string]any{wrReserved + v: "x"},
					}},
				}}
			},
			reserved: true,
		},
		{
			name: "component label value", kind: "ConfigMap", check: "component label",
			build: func(v string) client.Object { return wrConfigMap(v, map[string]string{ownershipKey: v}) },
		},
		{
			name: "selector requires another value", kind: "Deployment", check: "component label",
			build: func(v string) client.Object {
				return selecting(v, &metav1.LabelSelector{MatchLabels: map[string]string{ownershipKey: v}})
			},
		},
		{
			name: "selector rules the label out", kind: "Deployment", check: "component label",
			build: func(v string) client.Object {
				return selecting(v, &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
					{Key: ownershipKey, Operator: metav1.LabelSelectorOpDoesNotExist},
				}})
			},
		},
		{
			// The stamp's own refusal, of an object the decode has no type for.
			name: "a label that is no string", kind: "object", check: "metadata",
			build: func(v string) client.Object {
				return &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": "example.io/v1", "kind": "Widget",
					"metadata": map[string]any{"name": v, "labels": map[string]any{"tier-" + v: int64(5)}},
				}}
			},
		},
	}
	for i := range sites {
		sites[i].same = fixed(sites[i].build)
	}
	return sites
}

// wrap returns the wrapper of the component "web" over cfg, under s's rules.
func (s wrSite) wrap(t *testing.T, cfg stack.ApplicationConfig, sensitive SensitiveRenderer) stack.ApplicationConfig {
	t.Helper()
	var reserved *reservedMetadataKeys
	if s.reserved {
		parsed, err := parseReservedMetadataKeys([]string{wrReserved})
		if err != nil {
			t.Fatalf("parseReservedMetadataKeys: %v", err)
		}
		reserved = parsed
	}
	return wrapOwnedEntryConfigSensitive(cfg, "web", "web", ownershipScope, reserved, s.kinds, s.target, nil, sensitive)
}

func (s wrSite) generate(t *testing.T, cfg *sensitiveObjects, sensitive SensitiveRenderer) error {
	t.Helper()
	_, err := s.wrap(t, cfg, sensitive).Generate(nil)
	if err == nil {
		t.Fatal("Generate: no refusal")
	}
	return err
}

func wrWithheld(kind, check string) string {
	return `component "web": a rendered ` + kind + " is refused by the " + check + " check with secretValues, and not the same way without them; " +
		"the object's name and the cause are withheld because they can repeat a sensitive value"
}

func TestOwnedConfig_WithholdsSensitiveRefusal(t *testing.T) {
	for _, s := range wrSites(t) {
		t.Run(s.name, func(t *testing.T) {
			// What the wrapper says of the object when no value is sensitive.
			asItCame := s.generate(t, &sensitiveObjects{build: s.build, token: wrToken}, nil).Error()
			if !strings.Contains(asItCame, wrToken) {
				t.Fatalf("the case does not quote the value, so it shows nothing: %s", asItCame)
			}

			t.Run("withheld", func(t *testing.T) {
				cfg := &sensitiveObjects{build: s.build, token: wrToken, plain: "plain", sensitive: true}
				got := s.generate(t, cfg, cfg).Error()
				if want := wrWithheld(s.kind, s.check); got != want {
					t.Errorf("err = %q, want %q", got, want)
				}
			})

			t.Run("the render without the values yields nothing", func(t *testing.T) {
				cfg := &sensitiveObjects{build: s.build, token: wrToken, sensitive: true, fails: true}
				got := s.generate(t, cfg, cfg).Error()
				if want := wrWithheld(s.kind, s.check); got != want {
					t.Errorf("err = %q, want %q", got, want)
				}
			})

			t.Run("the same refusal without the values", func(t *testing.T) {
				want := s.generate(t, &sensitiveObjects{build: s.same, token: wrToken}, nil).Error()
				cfg := &sensitiveObjects{build: s.same, token: wrToken, plain: "plain", sensitive: true}
				if got := s.generate(t, cfg, cfg).Error(); got != want {
					t.Errorf("err = %q, want it as it came: %q", got, want)
				}
			})

			t.Run("no sensitive value", func(t *testing.T) {
				cfg := &sensitiveObjects{build: s.build, token: wrToken}
				if got := s.generate(t, cfg, cfg).Error(); got != asItCame {
					t.Errorf("err = %q, want it byte for byte: %q", got, asItCame)
				}
			})
		})
	}
}

// carries returns the paths of the strings under v that hold wrToken, walking
// every field, so a field added to a refusal later is read too.
func carries(v reflect.Value, path string) []string {
	var found []string
	// A number or a flag holds no text.
	switch kind := v.Kind(); {
	case kind == reflect.String:
		if strings.Contains(v.String(), wrToken) {
			found = append(found, path)
		}
	case kind == reflect.Pointer || kind == reflect.Interface:
		if !v.IsNil() {
			found = append(found, carries(v.Elem(), path)...)
		}
	case kind == reflect.Struct:
		for i := range v.NumField() {
			found = append(found, carries(v.Field(i), path+"."+v.Type().Field(i).Name)...)
		}
	case kind == reflect.Slice || kind == reflect.Array:
		for i := range v.Len() {
			found = append(found, carries(v.Index(i), path+"[]")...)
		}
	case kind == reflect.Map:
		for _, k := range v.MapKeys() {
			found = append(found, carries(k, path+"{key}")...)
			found = append(found, carries(v.MapIndex(k), path+"{}")...)
		}
	}
	return found
}

func wrSiteNamed(t *testing.T, name string) wrSite {
	t.Helper()
	for _, s := range wrSites(t) {
		if s.name == name {
			return s
		}
	}
	t.Fatalf("no site %q", name)
	return wrSite{}
}

func TestOwnedConfig_WithheldRefusalKeepsItsClass(t *testing.T) {
	withheld := func(t *testing.T, name string) error {
		t.Helper()
		s := wrSiteNamed(t, name)
		cfg := &sensitiveObjects{build: s.build, token: wrToken, plain: "plain", sensitive: true}
		err := s.generate(t, cfg, cfg)
		if strings.Contains(err.Error(), wrToken) {
			t.Errorf("the text carries the value: %v", err)
		}
		return err
	}

	t.Run("object kind policy", func(t *testing.T) {
		err := withheld(t, "object kind")
		var violation *ViolationError
		if !errors.As(err, &violation) || violation.Component != "web" || violation.Class != RefusalObjectKind {
			t.Errorf("violation = %+v, want component web, class %q", violation, RefusalObjectKind)
		}
		var refusal *PolicyRefusal
		if !errors.As(err, &refusal) || refusal.Class != RefusalObjectKind {
			t.Errorf("policy refusal = %+v, want class %q", refusal, RefusalObjectKind)
		}
		if found := carries(reflect.ValueOf(err), "err"); found != nil {
			t.Errorf("fields carry the value: %v", found)
		}
	})

	t.Run("service name", func(t *testing.T) {
		var violation *ViolationError
		if err := withheld(t, "service name"); !errors.As(err, &violation) || violation.Component != "web" || violation.Class != RefusalUnclassified {
			t.Errorf("violation = %+v, want component web, unclassified", violation)
		}
	})

	t.Run("reserved metadata key", func(t *testing.T) {
		err := withheld(t, "reserved key")
		var refusal *ReservedMetadataKeyError
		if !errors.As(err, &refusal) {
			t.Fatalf("err = %T %v, want a *ReservedMetadataKeyError", err, err)
		}
		if !errors.Is(err, ErrReservedMetadataKey) {
			t.Error("errors.Is(err, ErrReservedMetadataKey) = false")
		}
		want := ReservedMetadataKeyError{Component: "web", Entry: wrReserved, Kind: schema.GroupKind{Kind: "ConfigMap"}, withheld: err.Error()}
		if *refusal != want {
			t.Errorf("refusal = %+v, want %+v", *refusal, want)
		}
		if found := carries(reflect.ValueOf(refusal), "refusal"); found != nil {
			t.Errorf("fields carry the value: %v", found)
		}
	})

	t.Run("component label", func(t *testing.T) {
		for _, name := range []string{"component label value", "selector requires another value", "selector rules the label out"} {
			t.Run(name, func(t *testing.T) {
				err := withheld(t, name)
				var refusal *ComponentLabelError
				if !errors.As(err, &refusal) {
					t.Fatalf("err = %T %v, want a *ComponentLabelError", err, err)
				}
				if !errors.Is(err, ErrComponentLabelValue) {
					t.Error("errors.Is(err, ErrComponentLabelValue) = false")
				}
				if refusal.Refused == "" || refusal.Component != "web" || refusal.Key != ownershipKey || refusal.Want != "web" {
					t.Errorf("refusal = %+v, want what is refused, the component, the key and its value kept", *refusal)
				}
				if refusal.Name != "" || refusal.Namespace != "" || refusal.Object != "" || refusal.Path != "" || refusal.Value != "" || refusal.Required != nil {
					t.Errorf("refusal = %+v, want what the object holds cleared", *refusal)
				}
				if found := carries(reflect.ValueOf(refusal), "refusal"); found != nil {
					t.Errorf("fields carry the value: %v", found)
				}
			})
		}
	})
}

// ownUnstructured is a consumer's own type over an unstructured object: the
// scheme takes the kind it states, as it does the plain type's.
type ownUnstructured struct{ *unstructured.Unstructured }

// A kind is shown, and kept on the typed refusal, only for an object of a
// registered Go type: an unstructured object's kind is whatever was rendered.
func TestOwnedConfig_WithheldRefusalHidesAnUntypedKind(t *testing.T) {
	untyped := func(v string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "example.io/v1", "kind": "Kind-" + v,
			"metadata": map[string]any{"name": v, "labels": map[string]any{ownershipKey: v}},
		}}
	}
	for name, build := range map[string]func(string) client.Object{
		"unstructured":          func(v string) client.Object { return untyped(v) },
		"a type that embeds it": func(v string) client.Object { return ownUnstructured{untyped(v)} },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &sensitiveObjects{build: build, token: wrToken, plain: "plain", sensitive: true}
			err := wrSite{}.generate(t, cfg, cfg)
			if want := wrWithheld("object", "component label"); err.Error() != want {
				t.Errorf("err = %q, want %q", err, want)
			}
			if found := carries(reflect.ValueOf(err), "err"); found != nil {
				t.Errorf("fields carry the value: %v", found)
			}
		})
	}
}

// A typed object states its own kind, which a decorator can write: the kind
// shown and kept is the one its Go type is registered under.
func TestOwnedConfig_WithheldRefusalTakesATypedKindFromItsType(t *testing.T) {
	for _, name := range []string{"component label value", "reserved key"} {
		t.Run(name, func(t *testing.T) {
			s := wrSiteNamed(t, name)
			build := func(v string) client.Object {
				obj := s.build(v).(*corev1.ConfigMap)
				obj.Kind = "Kind-" + v
				return obj
			}
			cfg := &sensitiveObjects{build: build, token: wrToken, plain: "plain", sensitive: true}
			err := s.generate(t, cfg, cfg)
			if want := wrWithheld("ConfigMap", s.check); err.Error() != want {
				t.Errorf("err = %q, want %q", err, want)
			}
			if found := carries(reflect.ValueOf(err), "err"); found != nil {
				t.Errorf("fields carry the value: %v", found)
			}
		})
	}
}

// sensitiveGeneratorAugmenter adds a configMapGenerator named after a value when
// it augments the layout, which the wrapper holds to the object kind policy.
type sensitiveGeneratorAugmenter struct {
	sensitiveObjects
	generator string
}

func (c *sensitiveGeneratorAugmenter) AugmentLayout(l *layout.ManifestLayout) error {
	l.ConfigMapGenerators = append(l.ConfigMapGenerators, layout.ConfigMapGeneratorSpec{Name: c.generator})
	return nil
}

func TestOwnedConfig_WithholdsSensitiveGenerator(t *testing.T) {
	forbidden, err := parseObjectKinds("test", []schema.GroupKind{{Kind: "ConfigMap"}})
	if err != nil {
		t.Fatalf("parseObjectKinds: %v", err)
	}
	s := wrSite{kinds: &objectKindRules{forbidden: forbidden, allowCluster: true}}
	augment := func(t *testing.T, sensitive bool) error {
		t.Helper()
		cfg := &sensitiveGeneratorAugmenter{
			sensitiveObjects: sensitiveObjects{
				build: func(v string) client.Object { return wrService(v) }, token: "api", plain: "api", sensitive: sensitive,
			},
			generator: "gen-" + wrToken,
		}
		wrapped := s.wrap(t, cfg, cfg)
		if _, err := wrapped.Generate(nil); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		return wrapped.(layout.LayoutAugmenter).AugmentLayout(&layout.ManifestLayout{})
	}
	if err, want := augment(t, true), wrWithheld("object", "object kind"); err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if err := augment(t, false); err == nil || !strings.Contains(err.Error(), wrToken) {
		t.Errorf("err = %v, want the refusal as it came", err)
	}
}

// sensitiveAugmenter renames the Service its Generate returned when it augments
// the layout: the wrapper reads it again there (recheckEmitted).
type sensitiveAugmenter struct {
	sensitiveObjects
	rename string
}

func (c *sensitiveAugmenter) AugmentLayout(l *layout.ManifestLayout) error {
	for _, r := range l.Resources {
		r.SetName(c.rename)
	}
	return nil
}

func TestOwnedConfig_WithholdsSensitiveRecheck(t *testing.T) {
	s := wrSite{target: &KubernetesVersion{Major: 1, Minor: 35}}
	augment := func(t *testing.T, sensitive bool) error {
		t.Helper()
		cfg := &sensitiveAugmenter{
			sensitiveObjects: sensitiveObjects{
				build: func(string) client.Object { return wrService("api") }, plain: "plain", sensitive: sensitive,
			},
			rename: "1" + wrToken,
		}
		wrapped := s.wrap(t, cfg, cfg)
		objects, err := wrapped.Generate(nil)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		return wrapped.(layout.LayoutAugmenter).AugmentLayout(&layout.ManifestLayout{Resources: []client.Object{*objects[0]}})
	}
	if err, want := augment(t, true), wrWithheld("Service", "service name"); err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if err := augment(t, false); err == nil || !strings.Contains(err.Error(), wrToken) {
		t.Errorf("err = %v, want the refusal as it came", err)
	}
}

// The transform hands the component's own application the config's answer, and
// a trait's sub-application none: its objects are the trait's.
func TestMarkComponentOwnership_SensitiveRenderer(t *testing.T) {
	cfg := &sensitiveObjects{build: func(v string) client.Object { return wrConfigMap(v, nil) }, sensitive: true}
	own := stack.NewApplication("web", "ns", cfg)
	sub := stack.NewApplication("web-claim", "ns", &ownershipObjectsConfig{})
	order := &componentOrder{groups: [][]componentEntry{{{component: Component{Name: "web"}, app: own, sensitive: cfg}}}}
	cluster := &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{Applications: []*stack.Application{own, sub}}}}
	subApps := []traitSubApps{{owner: own, subApps: []*stack.Application{sub}}}
	if err := markComponentOwnership(cluster, order, subApps, ownershipScope, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("markComponentOwnership: %v", err)
	}
	if got := own.Config.(*ownedConfig).sensitive; got != SensitiveRenderer(cfg) {
		t.Errorf("the component's application: sensitive = %v, want its config", got)
	}
	if got := sub.Config.(*ownedConfig).sensitive; got != nil {
		t.Errorf("the sub-application: sensitive = %v, want none", got)
	}
}

// labelMergingDecorator stands for a trait that merges an authored label over one
// the rendered object holds, under the component label's key.
type labelMergingDecorator struct{ inner stack.ApplicationConfig }

func (d labelMergingDecorator) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := d.inner.Generate(app)
	if err != nil {
		return nil, err
	}
	obj := *objs[0]
	key := ComponentLabelKeyForDomain(ownershipScope.domain)
	_, err = MergeAuthoredMetadata(obj, map[string]string{key: obj.GetName()}, map[string]string{key: "other"}, ObjectLabelsProperty, false)
	return objs, err
}

// A merge's refusal that is withheld stays withheld: it is not typed, so nothing
// brings the object's name back.
func TestOwnedConfig_WithheldLabelMergeIsNotTyped(t *testing.T) {
	refuse := func(t *testing.T, sensitive bool) error {
		t.Helper()
		cfg := &sensitiveObjects{build: func(v string) client.Object { return wrConfigMap(v, nil) }, token: wrToken, plain: "plain", sensitive: sensitive}
		owned := &ownedConfig{inner: labelMergingDecorator{cfg}, component: "web", entry: "web", selectors: ownershipScope, sensitive: cfg}
		_, err := owned.Generate(nil)
		if err == nil {
			t.Fatal("Generate: no refusal")
		}
		return err
	}

	// The control: with no value set, the same refusal is typed.
	var label *ComponentLabelError
	if err := refuse(t, false); !errors.As(err, &label) || label.Name != wrToken || label.Value != "other" {
		t.Fatalf("err = %v, label = %+v, want the typed refusal of the object", err, label)
	}

	err := refuse(t, true)
	if strings.Contains(err.Error(), wrToken) || !strings.Contains(err.Error(), "withheld") {
		t.Errorf("err = %q, want the withheld text", err)
	}
	label = nil
	if errors.As(err, &label) || errors.Is(err, ErrComponentLabelValue) {
		t.Errorf("the withheld refusal is typed: %+v", label)
	}
}

// labelMergingConfig is a consumer's own config that renders a sensitive value
// and merges a label itself, so the refusal is in its own words.
type labelMergingConfig struct{ *sensitiveObjects }

func (c labelMergingConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	return labelMergingDecorator{c.sensitiveObjects}.Generate(app)
}

// wrMergingConfig is a labelMergingConfig whose value is set where sensitive is.
func wrMergingConfig(sensitive bool) labelMergingConfig {
	return labelMergingConfig{&sensitiveObjects{build: func(v string) client.Object { return wrConfigMap(v, nil) }, token: wrToken, plain: "plain", sensitive: sensitive}}
}

// wantMergeRefusal checks err, a merge's refusal: typed and holding the merged
// object, or, where the refusing config renders a value, its text alone.
func wantMergeRefusal(t *testing.T, err error, sensitive bool) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "is not the value the component sets") {
		t.Fatalf("sensitive = %v: err = %v, want the merge's refusal", sensitive, err)
	}
	var label *ComponentLabelError
	var conflict *metadataConflict
	if typed := errors.As(err, &label); typed == sensitive {
		t.Errorf("sensitive = %v: typed = %v", sensitive, typed)
	}
	if held := errors.As(err, &conflict); held == sensitive {
		t.Errorf("sensitive = %v: the error holds the object = %v", sensitive, held)
	}
}

// Such a refusal keeps its words and nothing else: the object's name, which the
// merge's text does not add, can repeat the value.
func TestOwnedConfig_SensitiveConfigsOwnLabelMergeIsNotTyped(t *testing.T) {
	for _, sensitive := range []bool{false, true} {
		cfg := wrMergingConfig(sensitive)
		owned := &ownedConfig{inner: cfg, component: "web", entry: "web", selectors: ownershipScope, sensitive: cfg}
		_, err := owned.Generate(nil)
		wantMergeRefusal(t, err, sensitive)
	}
}

// In a sibling group the refusing member decides: another member's value takes
// nothing from its refusal.
func TestSiblingGroup_LabelMergeIsTypedByTheRefusingMember(t *testing.T) {
	for _, sensitive := range []bool{false, true} {
		group := &siblingGroupConfig{
			members: []*stack.Application{
				stack.NewApplication("web", "ns", wrMergingConfig(sensitive)),
				stack.NewApplication("web", "ns", wrMergingConfig(true)),
			},
			types: []string{"deployment", "service"},
		}
		owned := &ownedConfig{inner: group, component: "web", entry: "web", selectors: ownershipScope, sensitive: group}
		_, err := owned.Generate(nil)
		wantMergeRefusal(t, err, sensitive)
	}
}

// The over-long hook-group refusal keeps its type when it is withheld: what the
// author wrote stays, the name and its length go.
func TestHookGroupNameError_Withheld(t *testing.T) {
	refusal := &HookGroupNameError{
		ComponentType: "helmtemplate", Component: "web", Role: NameRoleHookGroup,
		Name: "prefix-00-" + wrToken, Length: 70, Limit: 63, Prefix: "prefix",
	}
	before := *refusal
	var err error = refusal.Withheld("the name is withheld")
	if err.Error() != "the name is withheld" {
		t.Errorf("err = %q, want the withheld text alone", err)
	}
	var found *HookGroupNameError
	if !errors.As(err, &found) || !errors.Is(err, ErrHookGroupNameTooLong) {
		t.Fatalf("err = %T %v, want a *HookGroupNameError that answers to ErrHookGroupNameTooLong", err, err)
	}
	want := HookGroupNameError{ComponentType: "helmtemplate", Component: "web", Role: NameRoleHookGroup, Limit: 63, Prefix: "prefix", withheld: "the name is withheld"}
	if *found != want {
		t.Errorf("refusal = %+v, want %+v", *found, want)
	}
	if fields := carries(reflect.ValueOf(found), "refusal"); fields != nil {
		t.Errorf("fields carry the value: %v", fields)
	}
	if *refusal != before {
		t.Errorf("the refusal given was changed: %+v", *refusal)
	}
}
