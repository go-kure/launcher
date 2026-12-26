package traits_test

import (
	stderrors "errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pkgerrors "github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// These tests pin how the annotations the platform sets on an Ingress stay apart
// from the authored ones (go-kure/launcher#790): the expose rule writes its own
// on the ingress trait's platform-reserved platformAnnotations property, and the
// check of the consumer's reserved metadata keys passes exactly those pairs.

const (
	kClusterIssuer    = "cert-manager.io/cluster-issuer"
	kSSLRedirect      = "nginx.ingress.kubernetes.io/ssl-redirect"
	kForceSSLRedirect = "nginx.ingress.kubernetes.io/force-ssl-redirect"
	kAuthURL          = "nginx.ingress.kubernetes.io/auth-url"
	kAuthSignin       = "nginx.ingress.kubernetes.io/auth-signin"
	kAuthRespHdrs     = "nginx.ingress.kubernetes.io/auth-response-headers"
)

// exposeClasses are classes that offer everything the rule writes an annotation
// from.
func exposeClasses() []oam.ClusterClass {
	return []oam.ClusterClass{
		{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Controller: oam.IngressControllerNginx, Default: true, Serves: []string{"public"}, Auth: &oam.ClusterAuth{
			URL:             "http://oauth2-proxy.oauth2-proxy.svc.cluster.local:4180/oauth2/auth",
			SigninURL:       "https://auth-proxy.example.net/oauth2/start",
			ResponseHeaders: []string{"X-Auth-Request-User"},
		}},
		{Name: "letsencrypt-prod", Type: "cert-manager.io/v1/ClusterIssuer", Default: true, Serves: []string{"public"}},
	}
}

func platformAnnotationsTransformer() *oam.Transformer {
	tr := oam.NewTransformer(nil, nil)
	registerWebservice(tr)
	tr.RegisterBuiltinTraitLowering(traits.ExposeRule{})
	tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
	tr.RegisterBuiltinTrait("httproute", &traits.HTTPRouteHandler{})
	return tr
}

func webWithTrait(trait oam.Trait) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name:       "web",
			Type:       "webservice",
			Properties: map[string]any{"image": "nginx:1.25", "port": 8080},
			Traits:     []oam.Trait{trait},
		}}},
	}
}

// exposeEveryAnnotation is an expose trait whose properties make the rule write
// all six of its annotations; annotations are the authored ones beside them.
func exposeEveryAnnotation(annotations map[string]any) oam.Trait {
	props := map[string]any{
		"hostnames":     []any{"shop.example.com"},
		"allowedGroups": []any{"admins"},
	}
	if annotations != nil {
		props["annotations"] = annotations
	}
	return oam.Trait{Type: "expose", Properties: props}
}

// generatedIngress transforms app under ctx, generates it, and returns the one
// Ingress, or the first error.
func generatedIngress(t *testing.T, app *oam.Application, ctx oam.TransformContext) (*networkingv1.Ingress, error) {
	t.Helper()
	cluster, err := platformAnnotationsTransformer().Transform(app, ctx)
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		for _, p := range a.Objects {
			if ing, ok := (*p).(*networkingv1.Ingress); ok {
				return ing, nil
			}
		}
	}
	t.Fatal("no Ingress generated")
	return nil, nil
}

var exposeWritten = map[string]string{
	kClusterIssuer:    "letsencrypt-prod",
	kSSLRedirect:      "true",
	kForceSSLRedirect: "true",
	kAuthURL:          "http://oauth2-proxy.oauth2-proxy.svc.cluster.local:4180/oauth2/auth?allowed_groups=admins",
	kAuthSignin:       "https://auth-proxy.example.net/oauth2/start",
	kAuthRespHdrs:     "X-Auth-Request-User",
}

// A group name's ":" and "/" reach the sign-in as written, so the annotation holds
// no "%" for them; a character that would change the name or the query stays escaped.
func TestExposeRule_GroupNamesInTheAuthURL(t *testing.T) {
	trait := oam.Trait{Type: "expose", Properties: map[string]any{
		"hostnames":     []any{"shop.example.com"},
		"allowedGroups": []any{"org:team", "/admins", "a&b+c d", "literal%3A%2F"},
	}}
	ing, err := generatedIngress(t, webWithTrait(trait),
		oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	if err != nil {
		t.Fatalf("transform and generate: %v", err)
	}
	want := "http://oauth2-proxy.oauth2-proxy.svc.cluster.local:4180/oauth2/auth" +
		"?allowed_groups=org:team,/admins,a%26b%2Bc+d,literal%253A%252F"
	if got := ing.Annotations[kAuthURL]; got != want {
		t.Errorf("auth-url = %q, want %q", got, want)
	}
}

// reservedIngressPrefixes reserves the two prefixes the expose rule writes
// under, as a consumer that keeps ingress behaviour to its platform would.
var reservedIngressPrefixes = []string{"nginx.ingress.kubernetes.io/", "cert-manager.io/"}

// TestExposeRule_WritesPlatformAnnotations: the rule's six annotations reach the
// ingress trait as platformAnnotations, the authored ones as annotations, and
// the authored map is left as written.
func TestExposeRule_WritesPlatformAnnotations(t *testing.T) {
	authored := map[string]any{"example.com/owner": "team-a"}
	ing, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(authored)),
		oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	if err != nil {
		t.Fatalf("transform and generate: %v", err)
	}
	for k, want := range exposeWritten {
		if got := ing.Annotations[k]; got != want {
			t.Errorf("annotation %s = %q, want %q", k, got, want)
		}
	}
	if len(ing.Annotations) != len(exposeWritten)+1 || ing.Annotations["example.com/owner"] != "team-a" {
		t.Errorf("annotations = %v, want the rule's and the authored one", ing.Annotations)
	}
	if len(authored) != 1 {
		t.Errorf("authored annotations = %v, want them as written", authored)
	}
}

// exposeCarrierRule is a ComponentLoweringRule without a schema that emits a
// webservice with an expose trait nested on it. The engine seals that trait
// without marking it synthesized, since nothing checked the rule's input, so
// the ingress trait the expose rule then emits is not synthesized either: its
// platform-reserved keys pass only where a rule recorded them as rendered.
type exposeCarrierRule struct{}

func (exposeCarrierRule) ComponentType() string { return "expose-carrier" }

func (exposeCarrierRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	expose := oam.Trait{Type: "expose", Properties: map[string]any{
		"hostnames":     []any{"shop.example.com"},
		"httpsRedirect": true,
	}}
	return oam.LoweringResult{Components: []oam.Component{{
		Name:       comp.Name,
		Type:       "webservice",
		Properties: map[string]any{"image": "nginx:1.25", "port": 8080},
		Traits:     []oam.Trait{expose},
	}}}, nil
}

// TestExposeRule_PlatformAnnotationsOnAnUnsynthesizedTrait: the expose rule
// records the annotations it writes as rendered, so the ingress trait takes
// them also where the engine does not mark the rule's output synthesized. Here
// the expose trait comes from a rule whose input nothing checked.
func TestExposeRule_PlatformAnnotationsOnAnUnsynthesizedTrait(t *testing.T) {
	tr := platformAnnotationsTransformer()
	tr.RegisterComponentLowering(exposeCarrierRule{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "expose-carrier", Properties: map[string]any{},
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Classes: exposeClasses(), ReservedMetadataKeys: reservedIngressPrefixes})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var ing *networkingv1.Ingress
	for _, a := range apps {
		for _, p := range a.Objects {
			if found, ok := (*p).(*networkingv1.Ingress); ok {
				ing = found
			}
		}
	}
	if ing == nil {
		t.Fatal("no Ingress generated")
	}
	for key, want := range map[string]string{kClusterIssuer: "letsencrypt-prod", kSSLRedirect: "true"} {
		if got := ing.Annotations[key]; got != want {
			t.Errorf("annotation %s = %q, want %q", key, got, want)
		}
	}
}

// TestExposeRule_PlatformAnnotationsPassReservedKeys: with both prefixes the
// rule writes under reserved, an expose trait still builds and its Ingress
// carries all six annotations, also beside an authored annotation that says
// the same. A hand-written annotation under a reserved prefix is
// refused, naming the component, the Ingress, the key and the prefix.
func TestExposeRule_PlatformAnnotationsPassReservedKeys(t *testing.T) {
	ctx := oam.TransformContext{Namespace: "default", Classes: exposeClasses(), ReservedMetadataKeys: reservedIngressPrefixes}

	for name, annotations := range map[string]map[string]any{
		"the rule's annotations alone":           nil,
		"beside an authored unreserved one":      {"example.com/owner": "team-a"},
		"beside an authored one saying the same": {kSSLRedirect: "true", kClusterIssuer: "letsencrypt-prod"},
	} {
		t.Run(name, func(t *testing.T) {
			ing, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(annotations)), ctx)
			if err != nil {
				t.Fatalf("transform and generate: %v", err)
			}
			for k, want := range exposeWritten {
				if got := ing.Annotations[k]; got != want {
					t.Errorf("annotation %s = %q, want %q", k, got, want)
				}
			}
			if want := len(exposeWritten) + len(annotations) - countShared(annotations, exposeWritten); len(ing.Annotations) != want {
				t.Errorf("annotations = %v, want %d of them", ing.Annotations, want)
			}
		})
	}

	_, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(map[string]any{"nginx.ingress.kubernetes.io/proxy-body-size": "1g"})), ctx)
	if !stderrors.Is(err, oam.ErrReservedMetadataKey) {
		t.Fatalf("a hand-written reserved annotation: %v, want ErrReservedMetadataKey", err)
	}
	for _, want := range []string{`component "web"`, `Ingress "`, `annotation "nginx.ingress.kubernetes.io/proxy-body-size"`, `the prefix "nginx.ingress.kubernetes.io/" is reserved`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not say %s", err, want)
		}
	}

	// Without an issuer there is no TLS and the rule writes no ssl-redirect, so
	// the same annotation written by hand is an authored one, and refused.
	handWritten := oam.Trait{Type: "expose", Properties: map[string]any{
		"hostnames":   []any{"shop.example.com"},
		"annotations": map[string]any{kSSLRedirect: "true"},
	}}
	noIssuer := ctx
	noIssuer.Classes = exposeClasses()[:1]
	_, err = generatedIngress(t, webWithTrait(handWritten), noIssuer)
	if !stderrors.Is(err, oam.ErrReservedMetadataKey) || !strings.Contains(err.Error(), `annotation "`+kSSLRedirect+`"`) {
		t.Fatalf("a hand-written ssl-redirect: %v, want ErrReservedMetadataKey naming it", err)
	}
}

// ingressSubApplication returns the application of cluster whose config is the
// ingress trait's, under whatever says it wraps it.
func ingressSubApplication(t *testing.T, cluster *stack.Cluster) *stack.Application {
	t.Helper()
	var found *stack.Application
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		if n.Bundle != nil {
			for _, a := range n.Bundle.Applications {
				if _, ok := oam.UnwrapConfig(a.Config).(*traits.IngressConfig); ok {
					found = a
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)
	if found == nil {
		t.Fatal("no application holds an IngressConfig under its wrappers")
	}
	return found
}

// subApplicationWrapper is a trait of a consumer's own that covers a component's
// sub-applications and wraps the config of the Ingress one, saying so
// (oam.ConfigWrapper). No built-in trait does that.
type subApplicationWrapper struct{}

func (subApplicationWrapper) CanHandle(traitType string) bool { return traitType == "wrap" }

func (subApplicationWrapper) DecoratesSubApplications() bool { return true }

func (subApplicationWrapper) Apply(_ *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	if _, ok := app.Config.(*traits.IngressConfig); ok {
		app.Config = &wrappedIngressConfig{inner: app.Config}
	}
	return nil
}

type wrappedIngressConfig struct{ inner stack.ApplicationConfig }

func (w *wrappedIngressConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	return w.inner.Generate(app)
}

func (w *wrappedIngressConfig) WrappedApplicationConfig() stack.ApplicationConfig { return w.inner }

// TestExposeRule_PlatformAnnotationsOnADecoratedSubApplication: the traits that
// cover a component's sub-applications reach the Ingress an expose trait
// generates, and the platform's annotations on it still pass a reserved prefix.
// The two built-in ones (prune-protection, force-replace) set a delivery intent
// and leave the sub-application's config as the ingress trait made it. A trait
// of a consumer's own that wraps that config, saying so, does not hide the
// platform's pairs from the check either.
func TestExposeRule_PlatformAnnotationsOnADecoratedSubApplication(t *testing.T) {
	ctx := oam.TransformContext{Namespace: "default", Classes: exposeClasses(), ReservedMetadataKeys: reservedIngressPrefixes}
	build := func(t *testing.T, decorators ...string) *stack.Application {
		t.Helper()
		tr := platformAnnotationsTransformer()
		tr.RegisterBuiltinTrait("prune-protection", &traits.PruneProtectionHandler{})
		tr.RegisterBuiltinTrait("force-replace", &traits.ForceReplaceHandler{})
		tr.RegisterTrait("wrap", subApplicationWrapper{})
		app := webWithTrait(exposeEveryAnnotation(nil))
		for _, d := range decorators {
			app.Spec.Components[0].Traits = append(app.Spec.Components[0].Traits, oam.Trait{Type: d})
		}
		cluster, err := tr.Transform(app, ctx)
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		generated, err := oam.GenerateApplications(cluster)
		if err != nil {
			t.Fatalf("GenerateApplications: %v", err)
		}
		sub := ingressSubApplication(t, cluster)
		read := false
		for _, g := range generated {
			if g.Name != sub.Name {
				continue
			}
			read = true
			ing, ok := (*g.Objects[0]).(*networkingv1.Ingress)
			if !ok {
				t.Fatalf("application %q generated %T, want the Ingress", g.Name, *g.Objects[0])
			}
			for k, want := range exposeWritten {
				if got := ing.Annotations[k]; got != want {
					t.Errorf("annotation %s = %q, want %q", k, got, want)
				}
			}
		}
		if !read {
			t.Fatalf("no generated application is named %q: the Ingress was not read", sub.Name)
		}
		return sub
	}

	t.Run("the built-in decorators", func(t *testing.T) {
		sub := build(t, "prune-protection", "force-replace")
		if !sub.Delivery.PruneProtection || !sub.Delivery.ForceReplace {
			t.Errorf("delivery intent = %+v, want both traits to have reached the Ingress sub-application", sub.Delivery)
		}
		// The ownership wrapper holds the ingress trait's config itself: neither
		// trait put a config of its own around it.
		wrapper, ok := sub.Config.(oam.ConfigWrapper)
		if !ok {
			t.Fatalf("config = %T, want the ownership wrapper", sub.Config)
		}
		if _, ok := wrapper.WrappedApplicationConfig().(*traits.IngressConfig); !ok {
			t.Errorf("the ownership wrapper holds %T, want *IngressConfig", wrapper.WrappedApplicationConfig())
		}
	})

	t.Run("a consumer's trait that wraps the config", func(t *testing.T) {
		sub := build(t, "wrap")
		wrapper, ok := sub.Config.(oam.ConfigWrapper)
		if !ok {
			t.Fatalf("config = %T, want the ownership wrapper", sub.Config)
		}
		if _, ok := wrapper.WrappedApplicationConfig().(*wrappedIngressConfig); !ok {
			t.Fatalf("the ownership wrapper holds %T, want the trait's wrapper: the case is not the one under test", wrapper.WrappedApplicationConfig())
		}
	})
}

func countShared(a map[string]any, b map[string]string) int {
	n := 0
	for k := range a {
		if _, ok := b[k]; ok {
			n++
		}
	}
	return n
}

// TestExposeRule_AuthoredAnnotationAgainstThePlatform: an authored annotation of
// a key the rule writes, with another value, is refused for each of the six,
// naming the annotation and where the rule's value comes from.
func TestExposeRule_AuthoredAnnotationAgainstThePlatform(t *testing.T) {
	for key, source := range map[string]string{
		kClusterIssuer:    "ClusterIssuer",
		kSSLRedirect:      "httpsRedirect",
		kForceSSLRedirect: "httpsRedirect",
		kAuthURL:          "allowedGroups",
		kAuthSignin:       "auth.signinURL",
		kAuthRespHdrs:     "auth.responseHeaders",
	} {
		t.Run(key, func(t *testing.T) {
			ctx := oam.TransformContext{Namespace: "default", Classes: exposeClasses()}
			_, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(map[string]any{key: "authored"})), ctx)
			var ve *pkgerrors.ValidationError
			if !stderrors.As(err, &ve) {
				t.Fatalf("want *ValidationError, got %v", err)
			}
			if ve.Field != "annotations."+key || ve.Component != "web" {
				t.Errorf("refusal names field %q of component %q, want annotations.%s of web", ve.Field, ve.Component, key)
			}
			for _, want := range []string{source, exposeWritten[key], "cannot be overridden"} {
				if !strings.Contains(ve.Message, want) {
					t.Errorf("refusal %q does not say %s", ve.Message, want)
				}
			}
		})
	}
}

// TestExposeRule_AuthoredNonStringAgainstThePlatform: an authored annotation
// that is no string is compared by its text, as the ingress trait reads it. One
// that differs is refused, the cluster-issuer too, which used to be overridden
// silently when it was no string; one whose text is the rule's value stays, and
// a null is not compared at all.
func TestExposeRule_AuthoredNonStringAgainstThePlatform(t *testing.T) {
	ctx := oam.TransformContext{Namespace: "default", Classes: exposeClasses()}

	for key, authored := range map[string]any{
		kClusterIssuer:    123,
		kSSLRedirect:      false,
		kForceSSLRedirect: false,
		kAuthRespHdrs:     42,
	} {
		t.Run("differs/"+key, func(t *testing.T) {
			_, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(map[string]any{key: authored})), ctx)
			var ve *pkgerrors.ValidationError
			if !stderrors.As(err, &ve) || ve.Field != "annotations."+key {
				t.Fatalf("want *ValidationError on annotations.%s, got %v", key, err)
			}
			if !strings.Contains(ve.Message, exposeWritten[key]) || !strings.Contains(ve.Message, "cannot be overridden") {
				t.Errorf("refusal %q does not name the rule's value %q", ve.Message, exposeWritten[key])
			}
		})
	}

	for key, authored := range map[string]any{
		kSSLRedirect:      true,
		kForceSSLRedirect: true,
	} {
		t.Run("same text/"+key, func(t *testing.T) {
			ing, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(map[string]any{key: authored})), ctx)
			if err != nil {
				t.Fatalf("transform and generate: %v", err)
			}
			if got := ing.Annotations[key]; got != exposeWritten[key] {
				t.Errorf("annotation %s = %q, want %q", key, got, exposeWritten[key])
			}
		})
	}

	// A null states no value: it is not refused, and the rule's value is written.
	for key, want := range exposeWritten {
		t.Run("null/"+key, func(t *testing.T) {
			ing, err := generatedIngress(t, webWithTrait(exposeEveryAnnotation(map[string]any{key: nil})), ctx)
			if err != nil {
				t.Fatalf("transform and generate: %v", err)
			}
			if got := ing.Annotations[key]; got != want {
				t.Errorf("annotation %s = %q, want the rule's %q", key, got, want)
			}
		})
	}
}

func ingressTraitWith(extra map[string]any) oam.Trait {
	props := map[string]any{"rules": []any{map[string]any{
		"host":  "example.com",
		"paths": []any{map[string]any{"path": "/"}},
	}}}
	maps.Copy(props, extra)
	return oam.Trait{Type: "ingress", Properties: props}
}

// TestIngressHandler_PlatformAnnotations_InlineAuthoringRejected: an author
// cannot vouch for an annotation as the platform's, which would pass a reserved
// key through the check.
func TestIngressHandler_PlatformAnnotations_InlineAuthoringRejected(t *testing.T) {
	app := webWithTrait(ingressTraitWith(map[string]any{"platformAnnotations": map[string]any{kSSLRedirect: "false"}}))
	_, err := platformAnnotationsTransformer().Transform(app, oam.TransformContext{Namespace: "default", ReservedMetadataKeys: reservedIngressPrefixes})
	if !stderrors.Is(err, oam.ErrPlatformReserved) || !strings.Contains(err.Error(), "platformAnnotations") {
		t.Fatalf("Transform = %v, want ErrPlatformReserved naming platformAnnotations", err)
	}
	if schema := (&traits.IngressHandler{}).PropertySchema()["platformAnnotations"]; !schema.PlatformReserved {
		t.Error("the ingress trait does not declare platformAnnotations platform-reserved")
	}
	if _, declared := (traits.ExposeRule{}).PropertySchema()["platformAnnotations"]; declared {
		t.Error("the expose trait declares platformAnnotations: it is the ingress trait's alone")
	}
}

// appliedIngress runs the ingress handler on a webservice with the trait and
// returns the Ingress it generates, or the first error.
func appliedIngress(t *testing.T, trait oam.Trait) (*networkingv1.Ingress, error) {
	t.Helper()
	bundle := &stack.Bundle{}
	if err := (&traits.IngressHandler{}).Apply(&trait, newWebApp("web", "default"), bundle); err != nil {
		return nil, err
	}
	objs, err := bundle.Applications[0].Config.Generate(bundle.Applications[0])
	if err != nil {
		return nil, err
	}
	for _, p := range objs {
		if ing, ok := (*p).(*networkingv1.Ingress); ok {
			return ing, nil
		}
	}
	t.Fatal("no Ingress generated")
	return nil, nil
}

// TestIngressHandler_PlatformAnnotations_BesideAuthored: they land on the Ingress
// beside the authored ones, and an authored annotation of the same key must hold
// the same value.
func TestIngressHandler_PlatformAnnotations_BesideAuthored(t *testing.T) {
	platform := map[string]any{kSSLRedirect: "true"}
	for name, annotations := range map[string]map[string]any{
		"no authored annotation":          nil,
		"an authored unreserved one":      {"example.com/owner": "team-a"},
		"an authored one saying the same": {kSSLRedirect: "true"},
		// A null states no value: the platform's is written.
		"an authored null": {kSSLRedirect: nil},
	} {
		t.Run(name, func(t *testing.T) {
			extra := map[string]any{"platformAnnotations": platform}
			if annotations != nil {
				extra["annotations"] = annotations
			}
			ing, err := appliedIngress(t, ingressTraitWith(extra))
			if err != nil {
				t.Fatalf("apply and generate: %v", err)
			}
			if got := ing.Annotations[kSSLRedirect]; got != "true" {
				t.Errorf("annotation %s = %q, want the platform's true", kSSLRedirect, got)
			}
			if owner, authored := annotations["example.com/owner"]; authored && ing.Annotations["example.com/owner"] != owner {
				t.Errorf("annotations = %v, want the authored one kept", ing.Annotations)
			}
		})
	}

	_, err := appliedIngress(t, ingressTraitWith(map[string]any{
		"platformAnnotations": platform, "annotations": map[string]any{kSSLRedirect: "false"},
	}))
	if err == nil || !strings.Contains(err.Error(), "annotations."+kSSLRedirect) || !strings.Contains(err.Error(), "cannot override it") {
		t.Fatalf("an authored value against the platform's: %v, want it refused by key", err)
	}

	// An authored key under a reserved prefix is refused as any authored one.
	_, err = generatedIngress(t, webWithTrait(ingressTraitWith(map[string]any{"annotations": map[string]any{kForceSSLRedirect: "true"}})),
		oam.TransformContext{Namespace: "default", ReservedMetadataKeys: reservedIngressPrefixes, Classes: exposeClasses()})
	if !stderrors.Is(err, oam.ErrReservedMetadataKey) || !strings.Contains(err.Error(), `annotation "`+kForceSSLRedirect+`"`) {
		t.Fatalf("an authored reserved annotation: %v, want ErrReservedMetadataKey naming it", err)
	}
}

// TestIngressHandler_PlatformAnnotations_TypedMap: the platform's value is a Go
// value, so its annotations may arrive in a typed map. They are read like the
// map[string]any a decoder gives, and an authored annotation is still held to
// them.
func TestIngressHandler_PlatformAnnotations_TypedMap(t *testing.T) {
	type annotationValue string
	for name, rendered := range map[string]any{
		"map[string]string":         map[string]string{kSSLRedirect: "true"},
		"a named map type":          labelsLike{kSSLRedirect: "true"},
		"a map of a named string":   map[string]annotationValue{kSSLRedirect: "true"},
		"map[string]any, as before": map[string]any{kSSLRedirect: "true"},
	} {
		t.Run(name, func(t *testing.T) {
			ing, err := appliedIngress(t, ingressTraitWith(map[string]any{"platformAnnotations": rendered}))
			if err != nil {
				t.Fatalf("apply and generate: %v", err)
			}
			if got := ing.Annotations[kSSLRedirect]; got != "true" {
				t.Errorf("annotation %s = %q, want the platform's true", kSSLRedirect, got)
			}

			_, err = appliedIngress(t, ingressTraitWith(map[string]any{
				"platformAnnotations": rendered, "annotations": map[string]any{kSSLRedirect: "false"},
			}))
			if err == nil || !strings.Contains(err.Error(), "annotations."+kSSLRedirect) || !strings.Contains(err.Error(), "cannot override it") {
				t.Fatalf("an authored value against the platform's: %v, want it refused by key", err)
			}
		})
	}
}

// TestIngressHandler_ManagedTLS_AfterAuthored: managedTLS is the platform's
// input too, so it may be any string-keyed map. Its entry comes after the
// authored ones, under the component's TLS Secret name.
func TestIngressHandler_ManagedTLS_AfterAuthored(t *testing.T) {
	for name, managed := range map[string]any{
		"a typed map":               map[string][]string{"hosts": {"shop.example.com"}},
		"map[string]any, as before": map[string]any{"hosts": []any{"shop.example.com"}},
	} {
		t.Run(name, func(t *testing.T) {
			ing, err := appliedIngress(t, ingressTraitWith(map[string]any{
				"tls":        []any{map[string]any{"hosts": []any{"own.example.com"}, "secretName": "own-tls"}},
				"managedTLS": managed,
			}))
			if err != nil {
				t.Fatalf("apply and generate: %v", err)
			}
			tls := ing.Spec.TLS
			if len(tls) != 2 || tls[0].SecretName != "own-tls" || tls[1].SecretName != "web-tls" ||
				!slices.Equal(tls[1].Hosts, []string{"shop.example.com"}) {
				t.Errorf("Ingress TLS = %+v, want own-tls, then web-tls for shop.example.com", tls)
			}
		})
	}
}

// labelsLike is a named string map, as a consumer's own type for annotations.
type labelsLike map[string]string

// TestIngressHandler_PlatformAnnotations_Malformed: a value the platform's input
// cannot hold is refused, not written.
func TestIngressHandler_PlatformAnnotations_Malformed(t *testing.T) {
	for name, tc := range map[string]struct {
		value any
		want  string
	}{
		"a list":                  {[]any{kSSLRedirect}, "platformAnnotations: expected object"},
		"a value that is a bool":  {map[string]any{kSSLRedirect: true}, "platformAnnotations." + kSSLRedirect + ": expected a string"},
		"a value that is nothing": {map[string]any{kSSLRedirect: nil}, "platformAnnotations." + kSSLRedirect + ": expected a string"},
	} {
		t.Run(name, func(t *testing.T) {
			trait := ingressTraitWith(map[string]any{"platformAnnotations": tc.value})
			err := (&traits.IngressHandler{}).Apply(&trait, newWebApp("web", "default"), &stack.Bundle{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Apply = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestIngressConfig_PlatformAnnotations: the config answers the platform's
// annotations in a map of its own, and none when the trait held none.
func TestIngressConfig_PlatformAnnotations(t *testing.T) {
	configOf := func(extra map[string]any) *traits.IngressConfig {
		t.Helper()
		bundle := &stack.Bundle{}
		trait := ingressTraitWith(extra)
		if err := (&traits.IngressHandler{}).Apply(&trait, newWebApp("web", "default"), bundle); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		cfg, ok := bundle.Applications[0].Config.(*traits.IngressConfig)
		if !ok {
			t.Fatalf("sub-application config = %T, want *IngressConfig", bundle.Applications[0].Config)
		}
		return cfg
	}

	if got := configOf(nil).PlatformAnnotations(); got != nil {
		t.Errorf("PlatformAnnotations = %v, want none", got)
	}

	cfg := configOf(map[string]any{
		"annotations":         map[string]any{"example.com/owner": "team-a"},
		"platformAnnotations": map[string]any{kSSLRedirect: "true"},
	})
	got := cfg.PlatformAnnotations()
	if len(got) != 1 || got[kSSLRedirect] != "true" {
		t.Fatalf("PlatformAnnotations = %v, want the platform's one", got)
	}
	got[kSSLRedirect] = "edited"
	got["example.com/owner"] = "vouched"
	if again := cfg.PlatformAnnotations(); len(again) != 1 || again[kSSLRedirect] != "true" {
		t.Errorf("PlatformAnnotations after the caller's edit = %v, want the config's own unchanged", again)
	}
	if len(cfg.Annotations) != 1 || cfg.Annotations["example.com/owner"] != "team-a" {
		t.Errorf("Annotations = %v, want the authored one alone", cfg.Annotations)
	}
}
