package traits

import (
	"strings"

	volsyncv1alpha1 "github.com/backube/volsync/api/v1alpha1"
	ciliumv2 "github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2"
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// checkAuthoredObjectName refuses an authored name that cannot be the name of
// the object it names. A name launcher generates by default is shortened to fit
// (oam.ShortenName); an authored one is used as written or refused, never
// shortened, since only its author can say what it should be instead
// (go-kure/launcher#787). property is the trait property the name was written
// in, object what it names ("the ConfigMap").
//
// Every object these traits name can carry a DNS-1123 subdomain: for most
// built-in kinds among them it is their own validation, for a custom resource
// the API server's default for metadata.name. The cluster's rule for the RBAC
// kinds is looser; the rbac trait's `name` is held to the subdomain all the
// same (see the README for why).
func checkAuthoredObjectName(property, object, name string) error {
	if name == "" {
		return errors.Errorf("%s is empty: write the name of %s, or leave the property out for the default", property, object)
	}
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return errors.Errorf("%s %q cannot name %s: not a valid DNS-1123 subdomain: %s",
			property, name, object, strings.Join(errs, "; "))
	}
	return nil
}

// resolveObjectName resolves the name of an object a trait generates
// (oam.Trait.ResolveName): the authored one, else the consumer hook's, else
// def, launcher's default already shortened to fit. authored is the value of
// property as the handler parsed it, "" when the author left the property out;
// an empty authored string is refused before it gets here
// (checkAuthoredObjectName), so "" never stands for one.
//
// defaulted says that def stood: neither the author nor the hook named the
// object (oam.Trait.ResolveNameDefaulted). The handler then reports property as
// a fill it made (reportFill); a name the hook gave is not launcher's fill.
func resolveObjectName(trait *oam.Trait, role oam.NameRole, kind schema.GroupKind, namespace, property, authored, def string) (name string, defaulted bool, err error) {
	return resolveNameSpec(trait, oam.NameSpec{Role: role, Kind: kind, Namespace: namespace, Default: def}, property, authored)
}

// resolveFluxInputName is resolveObjectName for a ConfigMap or Secret a
// component's Flux object can read by name, which moves with that object to the
// Flux namespace when it does (oam.NameSpec.FluxInput), so it is claimed there.
func resolveFluxInputName(trait *oam.Trait, role oam.NameRole, kind schema.GroupKind, namespace, property, authored, def string) (name string, defaulted bool, err error) {
	return resolveNameSpec(trait, oam.NameSpec{Role: role, Kind: kind, Namespace: namespace, FluxInput: true, Default: def}, property, authored)
}

// resolveClusterObjectName is resolveObjectName for a cluster-scoped object,
// which has no namespace (oam.NameSpec.ClusterScoped).
func resolveClusterObjectName(trait *oam.Trait, role oam.NameRole, kind schema.GroupKind, property, authored, def string) (name string, defaulted bool, err error) {
	return resolveNameSpec(trait, oam.NameSpec{Role: role, Kind: kind, ClusterScoped: true, Default: def}, property, authored)
}

func resolveNameSpec(trait *oam.Trait, spec oam.NameSpec, property, authored string) (string, bool, error) {
	if authored != "" {
		spec.Property, spec.Authored = property, authored
	}
	return trait.ResolveNameDefaulted(spec)
}

// The kinds of the routing and volsync traits' objects, resolved under their
// roles (resolveObjectName) or, the CiliumNetworkPolicy, claimed
// (claimOwnObjectName). A name is claimed by group, kind, namespace and name,
// so these are what another owner of the same object must agree on.
var (
	ingressKind             = schema.GroupKind{Group: networkingv1.GroupName, Kind: "Ingress"}
	httpRouteKind           = schema.GroupKind{Group: gatewayv1.GroupName, Kind: "HTTPRoute"}
	ciliumNetworkPolicyKind = schema.GroupKind{Group: ciliumv2.CustomResourceDefinitionGroup, Kind: ciliumv2.CNPKindDefinition}
	replicationSourceKind   = schema.GroupKind{Group: volsyncv1alpha1.GroupVersion.Group, Kind: "ReplicationSource"}
	// replicationDestinationKind is the ReplicationDestination of the volsync
	// trait's `restore`.
	replicationDestinationKind = schema.GroupKind{Group: volsyncv1alpha1.GroupVersion.Group, Kind: "ReplicationDestination"}
)

// The kinds of the Secret family's objects: a Secret a trait's object makes
// another controller write (the managed TLS Secret, the certificate trait's,
// the external-secret trait's produced Secret), and the external-secret trait's
// ExternalSecret.
var (
	secretKind         = schema.GroupKind{Kind: "Secret"}
	externalSecretKind = schema.GroupKind{Group: esv1.SchemeGroupVersion.Group, Kind: esv1.ExtSecretKind}
)

// traitObjectName is the name of the object a configmap, secret, pvc,
// certificate or cilium-networkpolicy trait creates: `<component>-<name>`, name
// being the trait's `name`, so that two components with different names that
// write one name do not write one object (go-kure/launcher#2075). It is
// composed, so it is shortened with a digest when it is too long, as every
// default is. A lowering rule that set the whole name keeps it
// (oam.Trait.SetObjectName), or is refused when no object can carry it.
func traitObjectName(trait *oam.Trait, component, name string) (string, error) {
	if whole, err := loweredObjectName(trait); whole != "" || err != nil {
		return whole, err
	}
	return oam.GeneratedName(component, name)
}

// loweredObjectName is the whole name a lowering rule set for the trait's object
// (oam.Trait.SetObjectName), "" where none did. A name no object can carry is
// refused.
func loweredObjectName(trait *oam.Trait) (string, error) {
	whole := trait.ObjectName()
	if whole == "" {
		return "", nil
	}
	if errs := validation.IsDNS1123Subdomain(whole); len(errs) > 0 {
		return "", errors.Errorf("the object name %q that a lowering rule set (oam.Trait.SetObjectName) is not a valid DNS-1123 subdomain: %s",
			whole, strings.Join(errs, "; "))
	}
	return whole, nil
}

// The kinds of the configmap and pvc traits' objects, claimed under no role:
// their `name` is required and the object's name follows from it, so no hook is
// asked for it. The secret trait's Secret is secretKind.
var (
	configMapKind = schema.GroupKind{Kind: "ConfigMap"}
	pvcKind       = schema.GroupKind{Kind: "PersistentVolumeClaim"}
)

// claimOwnObjectName claims the name of an object a trait generates and names
// itself, under no name role (oam.Trait.ClaimGeneratedObjectName), in the
// namespace it is generated in: the `cilium-networkpolicy` trait's
// CiliumNetworkPolicy and the pvc trait's claim, whose `name` is required, so
// no hook is asked for it. The name is the one the handler settled
// (traitObjectName) and is not changed; the claim refuses a second owner of it,
// a second trait's object or a kind component's, with both named. authored is
// the value of the trait's `name` as the handler parsed it, "" when the name is
// the trait's default.
func claimOwnObjectName(trait *oam.Trait, kind schema.GroupKind, namespace, name, authored string) error {
	property := ""
	if authored != "" {
		property = "name"
	}
	return trait.ClaimGeneratedObjectName(kind, namespace, name, property, "", "")
}

// resolveSubApplicationName resolves the name of the sub-application a trait
// adds to the bundle: the consumer hook's, else def. No author property names
// a sub-application.
func resolveSubApplicationName(trait *oam.Trait, def string) (string, error) {
	return trait.ResolveName(oam.NameSpec{Role: oam.NameRoleSubApplication, Default: def})
}

// checkAuthoredNamePart refuses an authored value that is one part of a
// generated object name when the name built from it has a character an object
// name cannot hold. Only the syntax is checked: the generated name is shortened
// when it is too long, and shortening would hide an invalid character in the
// part a digest replaces. full is the name as built, before it is shortened.
func checkAuthoredNamePart(property, value, object, full string) error {
	if errs := oam.SubdomainSyntaxErrors(full); len(errs) > 0 {
		return errors.Errorf("%s %q cannot be part of the name of %s (%q): not a valid DNS-1123 subdomain: %s",
			property, value, object, full, strings.Join(errs, "; "))
	}
	return nil
}
