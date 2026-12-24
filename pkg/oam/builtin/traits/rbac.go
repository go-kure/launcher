package traits

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// RBACHandler handles OAM rbac traits, generating a Role + RoleBinding scoped
// to the component's namespace, with an optional ClusterRole + ClusterRoleBinding
// for cluster-wide permissions.
type RBACHandler struct{}

// CanHandle returns true for the rbac trait type.
func (h *RBACHandler) CanHandle(traitType string) bool {
	return traitType == "rbac"
}

// rbacDerivedNames holds the derived marks of the trait's properties.
var rbacDerivedNames = map[string]string{
	"name": "The component name.",
}

// PropertySchema declares the rbac trait's user-facing properties. Each rule is a
// closed K8s-PolicyRule-shaped object: only the enumerated fields are accepted and
// unknown keys are rejected. `resources` and `verbs` are required.
func (h *RBACHandler) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareDerived(map[string]oam.PropertySchema{
		"rules": {
			Type:        oam.PropertyTypeArray,
			Required:    true,
			Description: "Policy rules granted to the component's ServiceAccount.",
			Items: &oam.PropertySchema{
				Type:                 oam.PropertyTypeObject,
				AdditionalProperties: false,
				Description:          "A single RBAC policy rule.",
				Properties: map[string]oam.PropertySchema{
					"apiGroups": {Type: oam.PropertyTypeArray, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "An API group the rule applies to."}, Description: "API groups the rule applies to."},
					"resources": {Type: oam.PropertyTypeArray, Required: true, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A resource type the rule applies to."}, Description: "Resource types the rule applies to."},
					"verbs":     {Type: oam.PropertyTypeArray, Required: true, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A verb the rule permits."}, Description: "Verbs the rule permits on the listed resources."},
				},
			},
		},
		"clusterWide": {Type: oam.PropertyTypeBoolean, Description: "When true, also generate a ClusterRole and ClusterRoleBinding for cluster-wide permissions."},
		"serviceAccountName": {
			Type:        oam.PropertyTypeString,
			Description: "An existing ServiceAccount of the application's namespace to grant the rules to, on a component that states none itself: refused on one that runs pods or names its account. Left out, it is the account the component or its rendered pods name, and the component name on a component that runs no pods.",
			DerivedKind: oam.DerivedValue,
			Derived:     "The account the component states, the one its rendered manifests or helmtemplate pods name, or the component name where it runs no pods.",
		},
		"name": {Type: oam.PropertyTypeString, Description: "Name of every object the trait generates (Role, RoleBinding and, with clusterWide, ClusterRole and ClusterRoleBinding), used as written or refused; defaults to the component name."},
	}, rbacDerivedNames, nil)
}

// Apply parses the trait properties and appends a new stack.Application carrying
// an rbacTraitConfig to the bundle.
func (h *RBACHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, app)
	if err != nil {
		return err
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	if err := config.resolveNames(trait); err != nil {
		return errors.Wrap(err, "rbac")
	}
	subAppName, err := resolveSubApplicationName(trait, app.Name+"-rbac")
	if err != nil {
		return errors.Wrap(err, "rbac")
	}
	rbacApp := stack.NewApplication(subAppName, app.Namespace, config)
	bundle.Applications = append(bundle.Applications, rbacApp)
	return nil
}

func (h *RBACHandler) parseProperties(props map[string]any, app *stack.Application) (*rbacTraitConfig, error) {
	rawRules, ok := props["rules"].([]any)
	if !ok || len(rawRules) == 0 {
		return nil, errors.New("rbac: required property 'rules' missing or empty")
	}

	rules := make([]rbacRule, 0, len(rawRules))
	for i, raw := range rawRules {
		ruleMap, ok := raw.(map[string]any)
		if !ok || ruleMap == nil {
			return nil, errors.Errorf("rbac: rules[%d]: expected object", i)
		}
		rule, err := parseRBACRule(ruleMap, i)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}

	var clusterWide bool
	if v, ok := props["clusterWide"].(bool); ok {
		clusterWide = v
	}

	// The binding subject is the ServiceAccount the component's pods actually
	// run as: the authored serviceAccountName (see oam.ServiceAccountNamer).
	// A pod kind without one runs as the namespace's `default` account, which
	// no kind generates (go-kure/launcher#702), so binding rules to it is
	// refused rather than granted to every pod in the namespace. A config
	// that runs no pods keeps the account named after the component.
	// The trait's `serviceAccountName` names an existing account where the
	// component states none: written on a component that states one or runs
	// pods, the account belongs on the component.
	authored, accountAuthored := props["serviceAccountName"].(string)
	if accountAuthored {
		if err := checkAuthoredObjectName("serviceAccountName", "the ServiceAccount the rules are granted to", authored); err != nil {
			return nil, errors.Wrap(err, "rbac")
		}
	}
	serviceAccountName := app.Name
	if namer, ok := app.Config.(oam.ServiceAccountNamer); ok {
		name, runsPods := namer.ServiceAccountName()
		switch {
		case accountAuthored && (name != "" || runsPods):
			return nil, errors.Errorf("rbac: component %q states the ServiceAccount itself; leave serviceAccountName out of the trait and write it on the component", app.Name)
		case name != "":
			serviceAccountName = name
		case runsPods:
			return nil, errors.Errorf("rbac: component %q runs as no ServiceAccount of its own; set serviceAccountName to the existing ServiceAccount the rules are granted to", app.Name)
		}
	}
	if accountAuthored {
		serviceAccountName = authored
	}

	// One authored name for all four objects, used as written or refused
	// (go-kure/launcher#787). The check is the DNS-1123 subdomain rule, as for
	// every other authored name: stricter than the cluster's rule for the RBAC
	// kinds, on purpose (see the README).
	var objectName string
	if name, ok := props["name"].(string); ok {
		if err := checkAuthoredObjectName("name", "the Role, RoleBinding, ClusterRole and ClusterRoleBinding", name); err != nil {
			return nil, errors.Wrap(err, "rbac")
		}
		objectName = name
	}

	return &rbacTraitConfig{
		componentName:      app.Name,
		objectName:         objectName,
		serviceAccountName: serviceAccountName,
		accountAuthored:    accountAuthored,
		component:          app,
		Namespace:          app.Namespace,
		Rules:              rules,
		ClusterWide:        clusterWide,
	}, nil
}

func parseRBACRule(m map[string]any, idx int) (rbacRule, error) {
	apiGroups, err := parseRBACStringSlice(m, "apiGroups", idx)
	if err != nil {
		return rbacRule{}, err
	}
	resources, err := parseRBACStringSlice(m, "resources", idx)
	if err != nil {
		return rbacRule{}, err
	}
	if len(resources) == 0 {
		return rbacRule{}, errors.Errorf("rbac: rules[%d].resources must not be empty", idx)
	}
	verbs, err := parseRBACStringSlice(m, "verbs", idx)
	if err != nil {
		return rbacRule{}, err
	}
	if len(verbs) == 0 {
		return rbacRule{}, errors.Errorf("rbac: rules[%d].verbs must not be empty", idx)
	}
	return rbacRule{APIGroups: apiGroups, Resources: resources, Verbs: verbs}, nil
}

func parseRBACStringSlice(m map[string]any, field string, ruleIdx int) ([]string, error) {
	raw, ok := m[field]
	if !ok {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok || list == nil {
		return nil, errors.Errorf("rbac: rules[%d].%s: expected array", ruleIdx, field)
	}
	result := make([]string, 0, len(list))
	for j, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, errors.Errorf("rbac: rules[%d].%s[%d]: expected string", ruleIdx, field, j)
		}
		result = append(result, s)
	}
	return result, nil
}

type rbacRule struct {
	APIGroups []string
	Resources []string
	Verbs     []string
}

// policyRule builds a PolicyRule that owns its slices. The result leaves the
// package on objects a caller edits, so it must not alias the config, nor the
// rule another object was built from (the Role and the ClusterRole read the
// same rbacRule).
func (r rbacRule) policyRule() rbacv1.PolicyRule {
	return rbacv1.PolicyRule{
		APIGroups: slices.Clone(r.APIGroups),
		Resources: slices.Clone(r.Resources),
		Verbs:     slices.Clone(r.Verbs),
	}
}

type rbacTraitConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	componentName  string
	// objectName is the authored name of every object the trait generates and
	// of both bindings' roleRef; "" leaves them named after the component.
	objectName string
	// resolved holds each object's name as Apply resolved it (resolveNames), by
	// kind: the authored one, else the consumer hook's, else the component's. A
	// kind with no entry (a config built directly) is named by name().
	resolved map[string]string
	// nameFilled says that every object kept launcher's default name: the author
	// wrote no `name` and the Naming hook named none of them (BuiltinDefaults).
	// The one property names them all, so a hook's name for any one of them
	// leaves it unreported.
	nameFilled bool
	// serviceAccountName is the RoleBinding/ClusterRoleBinding subject; it never
	// names the Role/RoleBinding objects themselves. Over an oam.ObjectRenderer
	// with no account authored on the trait, subject reads the rendered one.
	serviceAccountName string
	// accountAuthored says the trait's `serviceAccountName` wrote it.
	accountAuthored bool
	// component is the application the trait is on, whose rendered workloads and
	// accounts subject reads; nil on a config built directly.
	component   *stack.Application
	Namespace   string
	Rules       []rbacRule
	ClusterWide bool
}

// subject is the ServiceAccount the bindings grant to. On a component whose
// objects are the author's own (oam.ObjectRenderer) it is read from the
// rendered pods, which the binding, of the application's namespace, must reach:
// an authored account is refused only where the pods that run as it are all
// elsewhere; without one, every workload must be there, and all must run as one
// account that at least one of them names.
func (c *rbacTraitConfig) subject() (string, error) {
	rendered, ok, err := renderedObjects(c.component)
	if err != nil {
		return "", err
	}
	if !ok {
		return c.subjectName(), nil
	}
	check := reachCheck{
		trait: "rbac", object: "RoleBinding", component: c.componentName,
		namespace: c.Namespace, sensitive: rendered.Sensitive,
	}
	refs := workloadRefs(rendered.Objects)

	if c.accountAuthored {
		var elsewhere *workloadRef
		for i, w := range refs {
			if cmp.Or(podAccount(w.podSpec), defaultServiceAccount) != c.serviceAccountName {
				continue
			}
			if cmp.Or(w.namespace, c.Namespace) == c.Namespace {
				return c.serviceAccountName, nil
			}
			if elsewhere == nil {
				elsewhere = &refs[i]
			}
		}
		if elsewhere == nil {
			return c.serviceAccountName, nil
		}
		return "", check.refuse("workload", elsewhere.kind, elsewhere.name, elsewhere.namespace,
			fmt.Sprintf("it grants to ServiceAccount %q of its own namespace, which no pod there runs as; move the workload to that namespace, or leave the trait out", c.serviceAccountName))
	}

	var accounts []string
	named := false
	for _, w := range refs {
		if err := check.refuse("workload", w.kind, w.name, w.namespace,
			"it grants to a ServiceAccount of its own namespace; move the workload to that namespace, or leave the trait out"); err != nil {
			return "", err
		}
		account := podAccount(w.podSpec)
		named = named || account != ""
		if account = cmp.Or(account, defaultServiceAccount); !slices.Contains(accounts, account) {
			accounts = append(accounts, account)
		}
	}
	switch {
	case len(refs) == 0:
		return c.subjectName(), nil
	case len(accounts) > 1:
		which := "several ServiceAccounts"
		if !rendered.Sensitive {
			quoted := make([]string, len(accounts))
			for i, a := range accounts {
				quoted[i] = strconv.Quote(a)
			}
			which = "the ServiceAccounts " + strings.Join(quoted, ", ")
		}
		return "", errors.Errorf("rbac: component %q renders pods that run as %s; write serviceAccountName on the trait to name the one the rules are granted to", c.componentName, which)
	case !named:
		return "", errors.Errorf("rbac: component %q runs as no ServiceAccount of its own; write serviceAccountName on the trait, and have the pods name that account in the source or the chart values", c.componentName)
	}
	return accounts[0], nil
}

// defaultServiceAccount is the account a pod that names none runs as.
const defaultServiceAccount = "default"

// podAccount is the ServiceAccount spec names, "" when it names none:
// serviceAccountName, else the deprecated serviceAccount.
func podAccount(spec *corev1.PodSpec) string {
	return cmp.Or(spec.ServiceAccountName, spec.DeprecatedServiceAccount)
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *rbacTraitConfig) ComponentName() string { return c.componentName }

// subjectName is the ServiceAccount the bindings grant to; a config built
// directly (tests, older callers) without serviceAccountName falls back to the
// component name, the behaviour before go-kure/launcher#342.
func (c *rbacTraitConfig) subjectName() string {
	if c.serviceAccountName != "" {
		return c.serviceAccountName
	}
	return c.componentName
}

// name is the name of every object the trait generates: the authored one, or
// the component's.
func (c *rbacTraitConfig) name() string {
	if c.objectName != "" {
		return c.objectName
	}
	return c.componentName
}

// rbacKinds are the kinds the trait generates, in generation order; the last
// two only with clusterWide, and cluster-scoped.
var rbacKinds = []string{"Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding"}

// resolveNames resolves the name of each object the trait generates
// (go-kure/launcher#787). The one authored `name` names them all; the consumer
// hook is asked once per object, so it may name each apart. A binding's roleRef
// follows the name its role resolved to.
func (c *rbacTraitConfig) resolveNames(trait *oam.Trait) error {
	c.resolved = make(map[string]string, len(rbacKinds))
	allDefaulted := true
	for _, kind := range rbacKinds {
		clusterScoped := strings.HasPrefix(kind, "Cluster")
		if clusterScoped && !c.ClusterWide {
			continue
		}
		groupKind := schema.GroupKind{Group: rbacv1.GroupName, Kind: kind}
		var name string
		var defaulted bool
		var err error
		if clusterScoped {
			name, defaulted, err = resolveClusterObjectName(trait, oam.NameRoleRBAC, groupKind, "name", c.objectName, c.componentName)
		} else {
			name, defaulted, err = resolveObjectName(trait, oam.NameRoleRBAC, groupKind, c.Namespace, "name", c.objectName, c.componentName)
		}
		if err != nil {
			return err
		}
		c.resolved[kind] = name
		allDefaulted = allDefaulted && defaulted
	}
	c.nameFilled = allDefaulted
	return nil
}

// nameOf is the name of the trait's object of kind: the resolved one, or name()
// on a config Apply did not build.
func (c *rbacTraitConfig) nameOf(kind string) string {
	if name, ok := c.resolved[kind]; ok {
		return name
	}
	return c.name()
}

func (c *rbacTraitConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	subject, err := c.subject()
	if err != nil {
		return nil, err
	}

	// A label map per object, never one map shared between them: these leave
	// the package on objects a caller owns and edits, and a shared map turns a
	// label added to the Role into a label on the RoleBinding as well.
	role := kubernetes.CreateRole(c.nameOf("Role"), c.Namespace)
	role.Labels = componentLabels(c.selectorLabels, c.componentName)
	role.Annotations = nil
	for _, r := range c.Rules {
		kubernetes.AddRoleRule(role, r.policyRule())
	}

	rb := kubernetes.CreateRoleBinding(c.nameOf("RoleBinding"), c.Namespace)
	rb.Labels = componentLabels(c.selectorLabels, c.componentName)
	rb.Annotations = nil
	rb.RoleRef = rbacv1.RoleRef{
		APIGroup: rbacv1.GroupName,
		Kind:     "Role",
		Name:     c.nameOf("Role"),
	}
	kubernetes.AddRoleBindingSubject(rb, rbacv1.Subject{
		Kind:      rbacv1.ServiceAccountKind,
		Name:      subject,
		Namespace: c.Namespace,
	})

	roleObj := client.Object(role)
	rbObj := client.Object(rb)
	objects := []*client.Object{&roleObj, &rbObj}

	if !c.ClusterWide {
		return objects, nil
	}

	cr := kubernetes.CreateClusterRole(c.nameOf("ClusterRole"))
	cr.Labels = componentLabels(c.selectorLabels, c.componentName)
	cr.Annotations = nil
	for _, r := range c.Rules {
		kubernetes.AddClusterRoleRule(cr, r.policyRule())
	}

	crb := kubernetes.CreateClusterRoleBinding(c.nameOf("ClusterRoleBinding"))
	crb.Labels = componentLabels(c.selectorLabels, c.componentName)
	crb.Annotations = nil
	crb.RoleRef = rbacv1.RoleRef{
		APIGroup: rbacv1.GroupName,
		Kind:     "ClusterRole",
		Name:     c.nameOf("ClusterRole"),
	}
	kubernetes.AddClusterRoleBindingSubject(crb, rbacv1.Subject{
		Kind:      rbacv1.ServiceAccountKind,
		Name:      subject,
		Namespace: c.Namespace,
	})

	crObj := client.Object(cr)
	crbObj := client.Object(crb)
	return append(objects, &crObj, &crbObj), nil
}
