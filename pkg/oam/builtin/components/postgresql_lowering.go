package components

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	machineryapi "github.com/cloudnative-pg/machinery/pkg/api"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// LowerComponent validates comp as a postgresql component and emits the CNPG
// kind components that build the same objects (see PostgresqlRule).
func (r PostgresqlRule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	// The Cluster is named first (`clusterObjectName`, else the naming hook, else the
	// component), and the name checked as the Cluster's, before anything else is
	// read: where the component name was refused first, the Cluster's is.
	cluster, err := postgresqlClusterMember(lctx, comp)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	c, err := r.parseAt(comp, lctx.ImageLevel())
	if err != nil {
		return oam.LoweringResult{}, err
	}

	// The ObjectStore is a member of the Cluster's same-name sibling group: it
	// is emitted under the component's own name, and its object named like the
	// component unless `backup.objectStoreObjectName` or the naming hook says
	// otherwise. It is named before the Cluster's spec is built, which names the
	// store.
	var store *oam.Component
	if c.Backup != nil {
		member, err := postgresqlObjectStoreMember(comp, lctx, c.Backup)
		if err != nil {
			return oam.LoweringResult{}, err
		}
		store = &member
	}
	// An inline recovery source is an ObjectStore of its own, a component
	// apart from the backup store, named before the Cluster's spec is built,
	// which names it.
	var recoveryStore *oam.Component
	if c.Recovery != nil && c.Recovery.ObjectStore != nil {
		member, err := postgresqlRecoveryStoreMember(comp, lctx, c.Recovery)
		if err != nil {
			return oam.LoweringResult{}, err
		}
		recoveryStore = &member
	}
	if err := postgresqlArchivesIntoSource(comp, lctx, c, cluster.ObjectName()); err != nil {
		return oam.LoweringResult{}, err
	}

	spec, err := c.clusterSpecAt(lctx.ImageLevel())
	if err != nil {
		return oam.LoweringResult{}, err
	}
	class, ok, err := lctx.ResolveClassProperty("storage.class", []string{postgresqlStorageClassKind}, c.StorageClassAlias)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	if ok {
		spec.StorageConfiguration.StorageClass = &class.Name
	}
	clusterProps, err := specProperties(spec)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	// ClusterSpec.Instances is always encoded. Left out when replicas was not
	// authored, so the Cluster's own default (1, as postgresql's) and the
	// policy default apply exactly as they applied to replicas.
	if !c.explicitReplicas {
		delete(clusterProps, "instances")
	}

	cluster.Properties = clusterProps
	cluster.Traits = slices.Clone(comp.Traits)
	cluster.Annotations = maps.Clone(comp.Annotations)
	out := []oam.Component{cluster}
	// The policy-dependent values are set by a post-policy step: after the
	// policy decided the instance count and storage, and before any authored
	// trait sees the Cluster, as postgresql's Generate did.
	out[0].AfterPolicy(applyPostgresqlDefaults)

	if store != nil {
		out = append(out, *store)
	}
	// The recovering Cluster reads its source store before it can become
	// ready, so the store never waits for the Cluster, as the other members
	// do: under a dependency policy Flux applies a group only once the one
	// before it is ready, and a store ordered after the Cluster would never be
	// applied. Where the document orders its components, the Cluster is
	// ordered after the store instead, and the store waits for what the
	// document's dependency rules make the component wait for, as all of
	// postgresql's objects did, whichever rule says so: one another
	// component's lowering generates too (WaitsAs). Where it does not,
	// nothing is ordered and the store is applied with the Cluster, as the
	// backup store is.
	var prerequisites []string
	if recoveryStore != nil {
		if documentOrdersComponents(lctx.Document) {
			recoveryStore.WaitsAs(comp.Name)
			out[0].OrderAfter(recoveryStore.Name)
		}
		out = append(out, *recoveryStore)
		prerequisites = append(prerequisites, recoveryStore.Name)
	}
	// What the Pooler, the Databases and the ScheduledBackups refer to is the
	// Cluster's object, by its name. Their own default names keep the
	// component's.
	clusterName := cluster.ObjectName()

	var dependents []string
	poolerName := ""
	if c.PoolerEnabled {
		name, err := postgresqlPoolerName(lctx, comp)
		if err != nil {
			return oam.LoweringResult{}, errors.Wrapf(err, "pooler")
		}
		if err := postgresqlReserveMember(lctx, name, "pooler"); err != nil {
			return oam.LoweringResult{}, err
		}
		props, err := specProperties(c.poolerSpec(clusterName))
		if err != nil {
			return oam.LoweringResult{}, err
		}
		out = append(out, oam.Component{Name: name, Type: "cnpg-pooler", Properties: props, Annotations: maps.Clone(comp.Annotations)})
		dependents = append(dependents, name)
		poolerName = name
	}
	for i, db := range c.Databases {
		what := fmt.Sprintf("databases[%d] %q", i, db.Name)
		spec := oam.NameSpec{Role: oam.NameRoleDatabase, Kind: cnpgDatabaseKind}
		if db.explicitObjectName {
			spec.Property, spec.Authored = fmt.Sprintf("databases[%d].objectName", i), db.ObjectName
		}
		lctx.Component = comp
		name, err := lctx.ResolveName(comp.Name, db.Name, spec)
		if err != nil {
			return oam.LoweringResult{}, errors.Wrapf(err, "%s", what)
		}
		// A Database named like the Pooler (by default the one named "pooler") is
		// a different object of the same name, as postgresql emitted it: it joins
		// the Pooler's same-name sibling group, which generates at the Pooler's
		// position. The component name is the Pooler's, reserved already.
		if name != poolerName {
			if err := postgresqlReserveMember(lctx, name, what); err != nil {
				return oam.LoweringResult{}, err
			}
			dependents = append(dependents, name)
		}
		props, err := specProperties(c.databaseSpec(clusterName, db))
		if err != nil {
			return oam.LoweringResult{}, err
		}
		out = append(out, oam.Component{Name: name, Type: "cnpg-database", Properties: props, Annotations: maps.Clone(comp.Annotations)})
	}
	// One ScheduledBackup per backup.schedules entry, of the Cluster's object,
	// waiting for the Cluster as the Pooler and the Databases do.
	if c.Backup != nil {
		for i, s := range c.Backup.Schedules {
			name, err := postgresqlScheduledBackupName(comp, lctx, i, s)
			if err != nil {
				return oam.LoweringResult{}, err
			}
			if err := postgresqlReserveMember(lctx, name, fmt.Sprintf("backup.schedules[%d] %q", i, s.Name)); err != nil {
				return oam.LoweringResult{}, err
			}
			dependents = append(dependents, name)
			props, err := specProperties(s.scheduledBackupSpec(clusterName))
			if err != nil {
				return oam.LoweringResult{}, err
			}
			out = append(out, oam.Component{Name: name, Type: "cnpg-scheduledbackup", Properties: props, Annotations: maps.Clone(comp.Annotations)})
		}
	}

	policies := postgresqlMemberPolicies(lctx, comp.Name, dependents, prerequisites)
	split := slices.ContainsFunc(policies, func(p oam.ApplicationPolicy) bool { return p.Type == "dependency" })
	if err := postgresqlMembersShareBundle(lctx.Document, comp, append(slices.Clone(dependents), prerequisites...)); err != nil {
		return oam.LoweringResult{}, err
	}
	// A prerequisite is in a group before the Cluster's only where the
	// document orders its components; it then needs a bundle trait of its own.
	ownBundle := map[string]bool{}
	if documentOrdersComponents(lctx.Document) {
		for _, name := range prerequisites {
			ownBundle[name] = true
		}
	}
	forwardMemberTraits(out, comp.Traits, split, ownBundle)
	return oam.LoweringResult{Components: out, Policies: policies}, nil
}

// postgresqlObjectTraits are the authored trait types that cover every
// object the component generates (they set a delivery intent on each
// application that generates one), and postgresqlBundleTraits those that
// configure how the component's bundle is delivered (launcher has no handler
// for them; a consumer that delivers through Flux registers its own). Each
// applied to every object or to the bundle of a postgresql component; the
// rule keeps that by forwarding them to the members it emits beside the
// Cluster.
var (
	postgresqlObjectTraits = map[string]bool{"prune-protection": true, "force-replace": true}
	postgresqlBundleTraits = map[string]bool{"fluxcd-patches": true, "fluxcd-postbuild": true}
)

// forwardMemberTraits gives each component after the Cluster (out[0]) the
// authored traits that covered its objects when postgresql generated them
// itself: the object-decorating ones always, since each member's traits apply
// to its own objects only; the bundle ones only when split is set (the rule
// emitted a dependency policy, so the members are ordered after the Cluster
// and land in a later group's bundle than its own) and only to the first
// member that is not a sibling of the Cluster: every member waits for the
// Cluster and for nothing else, and is placed where it is
// (postgresqlMembersShareBundle refuses a document that says otherwise), so
// they share one group, and a bundle trait carried by two of them would
// configure that one bundle twice. Without split nothing separates the
// members from the Cluster, whose bundle already carries them.
//
// A member named in own is in a group of its own, ahead of the Cluster's (the
// inline recovery store under document ordering): it gets the bundle traits
// whatever split says, and is not the members' group.
//
// Each is a by-value copy of the authored element with the same properties
// map, which the engine recognises as forwarded rather than built by the rule
// (oam's isForwardedTrait): it keeps its authored classification and checks.
func forwardMemberTraits(out []oam.Component, authored []oam.Trait, split bool, own map[string]bool) {
	membersBundle := split
	for i := 1; i < len(out); i++ {
		ownBundle := own[out[i].Name]
		if !ownBundle && membersBundle && out[i].Name != out[0].Name {
			ownBundle, membersBundle = true, false
		}
		for _, t := range authored {
			if postgresqlObjectTraits[t.Type] || (ownBundle && postgresqlBundleTraits[t.Type]) {
				out[i].Traits = append(out[i].Traits, t)
			}
		}
	}
}

// postgresqlMembersShareBundle refuses a document that authors a bundle trait
// on the postgresql component and, in a dependency rule or a placement of its
// own, names one of the members (the components the rule emits beside the
// Cluster) as the component to order or place. That member could then be
// applied in another group than the rest, where the one forwarded copy of the
// trait (forwardMemberTraits) does not reach, and its objects would silently
// lose what the trait configures. The rule cannot know the groups: they are
// computed after lowering has settled.
//
// Only the document's own policies are read, at the time the component is
// lowered. A policy that makes another component wait for a member separates
// nothing and is left alone.
func postgresqlMembersShareBundle(doc *oam.Application, comp *oam.Component, members []string) error {
	i := slices.IndexFunc(comp.Traits, func(t oam.Trait) bool { return postgresqlBundleTraits[t.Type] })
	if i < 0 || doc == nil {
		return nil
	}
	for _, p := range doc.Spec.Policies {
		var named []string
		switch p.Type {
		case "placement":
			component, _ := p.Properties["component"].(string)
			named = append(named, component)
		case "dependency":
			rules, _ := p.Properties["rules"].([]any)
			for _, r := range rules {
				rule, _ := r.(map[string]any)
				component, _ := rule["component"].(string)
				named = append(named, component)
			}
		}
		for _, name := range named {
			if slices.Contains(members, name) {
				return errors.Errorf("trait %q configures the bundle of every object this component generates, but %s policy %q names %q, a component generated for it, on its own: that component could be applied in a bundle the trait does not reach; name %q in the policy instead, or remove the trait",
					comp.Traits[i].Type, p.Type, p.Name, name, comp.Name)
			}
		}
	}
	return nil
}

// postgresqlReserveMember reserves name as the name of a component the rule
// emits beside the Cluster. The name is the resolved name of the object the
// component generates (LoweringContext.ResolveName: the author's, the consumer
// hook's, or the default `<cluster>-<suffix>`), already validated. The
// allocator refuses one another rule already generated. A component of the
// document already named so is refused here, by both names: the two components
// would otherwise share a name, which a document cannot hold; that includes the
// postgresql component itself, so a member is never named like its Cluster.
// what names the postgresql property the name came from.
func postgresqlReserveMember(lctx oam.LoweringContext, name, what string) error {
	if err := lctx.Namer.Reserve(name, lctx.Origin); err != nil {
		return errors.Wrapf(err, "%s", what)
	}
	if lctx.Document != nil {
		for _, other := range lctx.Document.Spec.Components {
			if other.Name == name {
				return postgresqlMemberNameTaken(what, name, &other)
			}
		}
	}
	return nil
}

// postgresqlMemberNameTaken is the refusal of a member that would carry the
// name of other, a component of the document. It is one text for the lowering
// (postgresqlReserveMember) and for EndpointsNamed, which repeats it for the
// one component it is given: the postgresql component itself.
func postgresqlMemberNameTaken(what, name string, other *oam.Component) error {
	return errors.Errorf("%s: generates component %q, which is already the name of component %q (type %q) in the document; rename one of them", what, name, other.Name, other.Type)
}

// postgresqlMemberPolicies returns the policies that keep the members (the
// components the rule emits beside the Cluster: the Pooler, the Databases and
// the ScheduledBackups, one per name, and the prerequisites, the inline
// recovery store, which the Cluster waits for instead) where postgresql's own
// objects were. A policy names a component;
// what the document's policies say about the postgresql component by its name
// covered all of its objects, and now reaches only the Cluster's.
//
//   - A placement of the component is repeated for every member, so the members
//     stay in the Cluster's tier (and, without a dependency policy, in its
//     bundle).
//   - Under a dependency policy, the members wait for the Cluster, and every
//     component the document makes wait for the postgresql component waits for
//     the members too (postgresqlDependencyRules). A prerequisite takes no rule:
//     the Cluster is ordered after it (OrderAfter), and what waits for the
//     Cluster waits for it through the Cluster.
//
// The names are implementation details no author refers to, so each takes the
// first of <base>, <base>-1, … that no policy of the document, and none this
// call already named, uses, rather than refusing the document. They are not
// claimed through lctx.Namer: a policy generates no object, and its name must
// be unique only among policies (the settled document's validation refuses a
// duplicate). Sharing the Namer's namespace with generated component names
// would refuse a valid document whose database, or another component's,
// generates the same name, depending on which rule ran first. Two calls cannot
// name the same policy either: each base is the call's own component name
// followed by "-dependencies" or "-placement-<i>".
func postgresqlMemberPolicies(lctx oam.LoweringContext, cluster string, members, prerequisites []string) []oam.ApplicationPolicy {
	if len(members)+len(prerequisites) == 0 || lctx.Document == nil {
		return nil
	}
	used := map[string]bool{}
	for _, p := range lctx.Document.Spec.Policies {
		used[p.Name] = true
	}
	free := func(base string) string {
		name := base
		for i := 1; used[name]; i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		used[name] = true
		return name
	}
	var out []oam.ApplicationPolicy
	if rules := postgresqlDependencyRules(lctx.Document, cluster, members); len(rules) > 0 {
		out = append(out, oam.ApplicationPolicy{Name: free(cluster + "-dependencies"), Type: "dependency", Properties: map[string]any{"rules": rules}})
	}
	// Placements are numbered rather than named after the member: a member's
	// name may already be as long as a policy name can be, the Cluster's cannot.
	n := 0
	placed := append(slices.Clone(members), prerequisites...)
	for _, tier := range postgresqlPlacementTiers(lctx.Document, cluster) {
		for _, m := range placed {
			out = append(out, oam.ApplicationPolicy{Name: free(fmt.Sprintf("%s-placement-%d", cluster, n)), Type: "placement", Properties: map[string]any{"component": m, "tier": tier}})
			n++
		}
	}
	return out
}

// postgresqlDependencyRules returns the dependency rules for the members, or
// nil.
//
// They are emitted only when the document already orders its components with a
// dependency policy that has a rule. A component the author makes wait for the
// postgresql component must then wait for every member, not only the Cluster,
// and the members for the Cluster. Without such a policy nothing orders the
// members: they stay in the Cluster's group, so the objects apply together, as
// postgresql's did. Emitting edges unconditionally would break that: a
// dependency edge splits the application into ordered groups, so a postgresql
// component with a pooler would order a document that never asked for
// ordering.
//
// Each member waits for the Cluster. Each component an authored rule makes wait
// for the postgresql component also waits for every member, as it waited for
// all of postgresql's objects. A prerequisite (the inline recovery store,
// which the Cluster waits for) takes no rule here: it waits as the component
// does (WaitsAs), so it follows what every dependency rule of the settled
// document makes the component follow, not only what an authored one does.
func postgresqlDependencyRules(doc *oam.Application, cluster string, members []string) []any {
	if len(members) == 0 || !documentOrdersComponents(doc) {
		return nil
	}
	var rules []any
	for _, m := range members {
		rules = append(rules, map[string]any{"component": m, "dependsOn": []any{cluster}})
	}
	seen := map[string]bool{}
	for _, p := range doc.Spec.Policies {
		if p.Type != "dependency" {
			continue
		}
		authored, _ := p.Properties["rules"].([]any)
		for _, r := range authored {
			rule, _ := r.(map[string]any)
			component, _ := rule["component"].(string)
			dependsOn, _ := rule["dependsOn"].([]any)
			if component == "" || seen[component] || !slices.Contains(dependsOn, any(cluster)) {
				continue
			}
			seen[component] = true
			onMembers := make([]any, 0, len(members))
			for _, m := range members {
				onMembers = append(onMembers, m)
			}
			rules = append(rules, map[string]any{"component": component, "dependsOn": onMembers})
		}
	}
	return rules
}

// postgresqlPlacementTiers returns the tiers the document's placement policies
// put the postgresql component in, each once, in policy order. A malformed
// placement is skipped: the placement handler refuses the authored policy
// itself.
func postgresqlPlacementTiers(doc *oam.Application, cluster string) []string {
	var tiers []string
	for _, p := range doc.Spec.Policies {
		if p.Type != "placement" {
			continue
		}
		component, _ := p.Properties["component"].(string)
		tier, _ := p.Properties["tier"].(string)
		if component == cluster && tier != "" && !slices.Contains(tiers, tier) {
			tiers = append(tiers, tier)
		}
	}
	return tiers
}

// documentOrdersComponents reports whether doc carries a dependency policy with
// at least one rule.
func documentOrdersComponents(doc *oam.Application) bool {
	if doc == nil {
		return false
	}
	for _, p := range doc.Spec.Policies {
		if p.Type != "dependency" {
			continue
		}
		if rules, ok := p.Properties["rules"].([]any); ok && len(rules) > 0 {
			return true
		}
	}
	return false
}

// specProperties encodes an upstream spec as the property map of the kind
// component that decodes it again: the JSON encoding the kind's strict decode
// reads (jsonProperties), so the component builds the spec it was given.
// Numbers are decoded exactly: an integer stays an int64, so one above 2^53
// (an int64 field such as wal.maxParallel) is not rounded through a float64
// into a value the kind's decode then refuses as overflowing.
func specProperties(spec any) (map[string]any, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, errors.Wrap(err, "internal: encode the emitted spec")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var props map[string]any
	if err := dec.Decode(&props); err != nil {
		return nil, errors.Wrap(err, "internal: decode the emitted spec")
	}
	if err := exactNumbers(props); err != nil {
		return nil, err
	}
	return props, nil
}

// exactNumbers replaces each json.Number in v, in place, by an int64 when it is
// an integer and a float64 otherwise, the types the property validators read.
func exactNumbers(v any) error {
	convert := func(n json.Number) (any, error) {
		if i, err := n.Int64(); err == nil {
			return i, nil
		}
		f, err := n.Float64()
		if err != nil {
			return nil, errors.Wrapf(err, "internal: decode the emitted number %s", n)
		}
		return f, nil
	}
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if n, ok := e.(json.Number); ok {
				c, err := convert(n)
				if err != nil {
					return err
				}
				t[k] = c
				continue
			}
			if err := exactNumbers(e); err != nil {
				return err
			}
		}
	case []any:
		for i, e := range t {
			if n, ok := e.(json.Number); ok {
				c, err := convert(n)
				if err != nil {
					return err
				}
				t[i] = c
				continue
			}
			if err := exactNumbers(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// clusterSpec is the Cluster spec postgresql wrote, without the values the
// environment policy decides: spec.enablePDB (set by the post-policy step) and,
// when storageSize was not authored, spec.storage.size (the policy default, or
// the post-policy step's 1Gi fallback). spec.instances is the authored replicas
// count, or 0 when replicas was not authored (LowerComponent then leaves it
// out).
//
// The checks postgresql made on the Cluster it generated are made here, with
// the same text, on the authored values; the Cluster's kind repeats them on the
// values after the policy.
func (c *PostgresqlConfig) clusterSpec() (cnpgv1.ClusterSpec, error) {
	return c.clusterSpecAt(oam.ImageLevelTagged)
}

// postgresqlImage is the image of a PostgreSQL major version, the one a
// component that names no imageName runs, held to level. It returns the image
// with a refusal too.
func postgresqlImage(version string, level oam.ImageReferenceLevel) (string, error) {
	image := fmt.Sprintf("ghcr.io/cloudnative-pg/postgresql:%s", version)
	return image, ValidateImageRefAt(image, level)
}

// PickedImage implements oam.ImagePicker: the image of the version, and none
// where comp names its own imageName. Only those two properties are read: what
// else the rule refuses can depend on the policy of a build, which a caller of
// this has not got. So the image is held to be a reference and no more.
func (PostgresqlRule) PickedImage(comp *oam.Component) (string, error) {
	imageName, _, err := parseRawStringField(comp.Properties, "imageName", "imageName")
	if err != nil || imageName != "" {
		return "", err
	}
	version, err := parsePostgresqlVersion(comp.Properties)
	if err != nil {
		return "", err
	}
	image, err := postgresqlImage(version, oam.ImageLevelAny)
	if err != nil {
		// The parser's refusal quotes the version, which may be an input's value.
		return "", errors.New("version: is not a tag of the default image")
	}
	return image, nil
}

// clusterSpecAt is clusterSpec holding the Cluster's image to the given level
// (go-kure/launcher#1644).
func (c *PostgresqlConfig) clusterSpecAt(level oam.ImageReferenceLevel) (cnpgv1.ClusterSpec, error) {
	// ClusterSpec.Instances has Minimum=1.
	if c.explicitReplicas && c.Replicas < 1 {
		return cnpgv1.ClusterSpec{}, errors.Errorf("replicas: must be >= 1, got %d", c.Replicas)
	}
	var storage cnpgv1.StorageConfiguration
	if c.explicitStorageSize {
		// An authored "" built a Cluster with no storage size, which
		// CloudNativePG's webhook refuses ("Size not configured").
		if c.StorageSize == "" {
			return cnpgv1.ClusterSpec{}, errors.New("storageSize: must not be empty; omit it to take the policy default or 1Gi")
		}
		// CloudNativePG's webhook parses only the size, so a zero or negative
		// one is admitted and its claims then fail the API server's positive
		// storage-request check (see BuildPVC).
		q, err := builtin.ParseQuantity(c.StorageSize)
		if err != nil {
			return cnpgv1.ClusterSpec{}, errors.Errorf("storageSize: invalid quantity %q: %w", c.StorageSize, err)
		}
		if q.Sign() <= 0 {
			return cnpgv1.ClusterSpec{}, errors.Errorf("storageSize: quantity must be positive, got %q", c.StorageSize)
		}
		storage.Size = c.StorageSize
	}

	// The image is held to ValidateImageRef here, where the property that
	// produced it is known: the cnpg-cluster component this lowers to would
	// refuse the same image under imageName, which the author did not write
	// when the image is the one composed from version.
	imageName := c.ImageName
	if imageName == "" {
		var err error
		if imageName, err = postgresqlImage(c.Version, level); err != nil {
			return cnpgv1.ClusterSpec{}, errors.Wrapf(err, "version: %q is refused as the tag of the default image", c.Version)
		}
	} else if err := ValidateImageRefAt(imageName, level); err != nil {
		return cnpgv1.ClusterSpec{}, errors.Wrap(err, "imageName")
	}

	// primaryUpdateStrategy was injected by kure's retired config-struct layer
	// and is kept explicit so the emitted Cluster is unchanged.
	spec := cnpgv1.ClusterSpec{
		ImageName:             imageName,
		PrimaryUpdateStrategy: cnpgv1.PrimaryUpdateStrategyUnsupervised,
		StorageConfiguration:  storage,
	}
	if c.explicitReplicas {
		spec.Instances = int(c.Replicas)
	}

	// Left nil when both maps are empty: a non-nil empty block renders
	// `inheritedMetadata: {}`.
	if len(c.InheritedLabels) > 0 || len(c.InheritedAnnotations) > 0 {
		spec.InheritedMetadata = &cnpgv1.EmbeddedObjectMetadata{
			Labels:      maps.Clone(c.InheritedLabels),
			Annotations: maps.Clone(c.InheritedAnnotations),
		}
	}

	spec.Resources = corev1.ResourceRequirements{
		Requests: cnpgResourceList(c.Resources.Requests),
		Limits:   cnpgResourceList(c.Resources.Limits),
	}

	if c.MonitoringEnabled {
		mon := &cnpgv1.MonitoringConfiguration{EnablePodMonitor: true} //nolint:staticcheck // SA1019: EnablePodMonitor is still the only upstream opt-in for operator-created PodMonitors
		for _, cq := range c.MonitoringCustomQueries {
			mon.CustomQueriesConfigMap = append(mon.CustomQueriesConfigMap, cnpgv1.ConfigMapKeySelector{
				LocalObjectReference: machineryapi.LocalObjectReference{Name: cq.Name},
				Key:                  cq.Key,
			})
		}
		spec.Monitoring = mon
	}

	// Parse refuses both together; recovery wins here should that guard ever
	// move.
	switch {
	case c.Recovery != nil:
		spec.Bootstrap = &cnpgv1.BootstrapConfiguration{Recovery: c.Recovery.bootstrap(c.Name)}
	case c.BootstrapPgBasebackupSource != "":
		spec.Bootstrap = &cnpgv1.BootstrapConfiguration{
			PgBaseBackup: &cnpgv1.BootstrapPgBaseBackup{Source: c.BootstrapPgBasebackupSource},
		}
	case c.BootstrapInitdbDatabase != "" || c.CredentialsSecret != "":
		// The operator defaults a database and owner left empty here.
		initdb := &cnpgv1.BootstrapInitDB{Database: c.BootstrapInitdbDatabase, Owner: c.BootstrapInitdbOwner}
		if c.CredentialsSecret != "" {
			initdb.Secret = &cnpgv1.LocalObjectReference{Name: c.CredentialsSecret}
		}
		spec.Bootstrap = &cnpgv1.BootstrapConfiguration{InitDB: initdb}
	}

	for _, ec := range c.ExternalClusters {
		spec.ExternalClusters = append(spec.ExternalClusters, cnpgv1.ExternalCluster{
			Name:                 ec.Name,
			ConnectionParameters: ec.ConnectionParameters,
		})
	}
	// The recovery's source is one entry more, which the rule writes.
	if c.Recovery != nil {
		spec.ExternalClusters = append(spec.ExternalClusters, c.Recovery.externalCluster(c.Name))
	}

	if len(c.PostgresqlParameters) > 0 {
		spec.PostgresConfiguration.Parameters = c.PostgresqlParameters
	}
	if c.SynchronousMethod != "" {
		sync := &cnpgv1.SynchronousReplicaConfiguration{
			Method: cnpgv1.SynchronousReplicaConfigurationMethod(c.SynchronousMethod),
			Number: int(c.SynchronousNumber),
		}
		if c.SynchronousDataDurability != "" {
			sync.DataDurability = cnpgv1.DataDurabilityLevel(c.SynchronousDataDurability)
		}
		spec.PostgresConfiguration.Synchronous = sync
	}

	// A component with `backup` archives WAL through the barman-cloud plugin,
	// pointed at the ObjectStore the rule emits; the ObjectStore CRD forbids a
	// serverName of its own. The Cluster carries no in-tree spec.backup: that
	// path is deprecated and goes in CloudNativePG 1.31.
	if c.Backup != nil {
		spec.Plugins = []cnpgv1.PluginConfiguration{c.Backup.pluginEntry(c.Name)}
	}

	if c.AffinityEnabled {
		// Always written, false included: CNPG reads a nil enablePodAntiAffinity
		// as enabled.
		enablePAA := c.AffinityEnablePodAntiAffinity
		spec.Affinity = cnpgv1.AffinityConfiguration{
			EnablePodAntiAffinity: &enablePAA,
			TopologyKey:           c.AffinityTopologyKey,
			PodAntiAffinityType:   c.AffinityPodAntiAffinityType,
			NodeSelector:          c.AffinityNodeSelector,
		}
	}

	for i, role := range c.ManagedRoles {
		// The parse-time refusal is repeated for a config built without
		// Parse: the Cluster would drop the 0 (go-kure/launcher#659).
		if role.ConnectionLimit != nil && *role.ConnectionLimit == 0 {
			return cnpgv1.ClusterSpec{}, postgresqlZeroConnectionLimit(fmt.Sprintf("managedRoles[%d]", i))
		}
		rc := cnpgv1.RoleConfiguration{
			Name:        role.Name,
			Comment:     role.Comment,
			Login:       role.Login,
			Superuser:   role.Superuser,
			CreateDB:    role.CreateDB,
			CreateRole:  role.CreateRole,
			Replication: role.Replication,
			Inherit:     role.Inherit,
			InRoles:     role.InRoles,
		}
		// A nil limit stays 0 (omitempty) so the operator applies its own default.
		if role.ConnectionLimit != nil {
			rc.ConnectionLimit = *role.ConnectionLimit
		}
		// Only "absent" is written; "present" and unset leave the field for the
		// operator to default.
		if role.Ensure == "absent" {
			rc.Ensure = cnpgv1.EnsureAbsent
		}
		if role.PasswordSecret != "" {
			rc.PasswordSecret = &cnpgv1.LocalObjectReference{Name: role.PasswordSecret}
		}
		if spec.Managed == nil {
			spec.Managed = &cnpgv1.ManagedConfiguration{}
		}
		spec.Managed.Roles = append(spec.Managed.Roles, rc)
	}

	return spec, nil
}

// poolerSpec is the Pooler spec postgresql wrote for cluster's pooler.
func (c *PostgresqlConfig) poolerSpec(cluster string) cnpgv1.PoolerSpec {
	// pgbouncer is required upstream (no omitempty), so it is always set, empty
	// when nothing is authored.
	pgBouncer := &cnpgv1.PgBouncerSpec{}
	if c.PoolerPoolMode != "" {
		pgBouncer.PoolMode = cnpgv1.PgBouncerPoolMode(c.PoolerPoolMode)
	}
	if len(c.PoolerParameters) > 0 {
		pgBouncer.Parameters = c.PoolerParameters
	}
	pgBouncer.Image = c.PoolerImage

	// Anything other than "ro" is written as rw, the value launcher has always
	// emitted for an unset type.
	poolerType := cnpgv1.PoolerTypeRW
	if c.PoolerType == "ro" {
		poolerType = cnpgv1.PoolerTypeRO
	}

	spec := cnpgv1.PoolerSpec{
		Cluster:   cnpgv1.LocalObjectReference{Name: cluster},
		Type:      poolerType,
		PgBouncer: pgBouncer,
	}
	// An authored count is written as authored, 0 included: the Pooler CRD
	// gives instances a default of 1 and no minimum, so leaving a 0 out would
	// run the one pod the author switched off. A count nobody authored (a
	// config built without Parse) is omitted when not positive, so the
	// operator default applies.
	if c.PoolerInstances > 0 || c.explicitPoolerInstances {
		instances := c.PoolerInstances
		spec.Instances = &instances
	}
	return spec
}

// databaseSpec is the Database spec postgresql wrote for db in cluster.
func (c *PostgresqlConfig) databaseSpec(cluster string, db DatabaseEntry) cnpgv1.DatabaseSpec {
	spec := cnpgv1.DatabaseSpec{
		ClusterRef: corev1.LocalObjectReference{Name: cluster},
		Name:       db.Name,
		Owner:      db.Owner,
	}
	// Only the non-default values are written; "present"/"retain" and unset leave
	// the field for the operator to default.
	if db.Ensure == "absent" {
		spec.Ensure = cnpgv1.EnsureAbsent
	}
	if db.ReclaimPolicy == "delete" {
		spec.ReclaimPolicy = cnpgv1.DatabaseReclaimDelete
	}
	// An extension's ensure is always written — present unless authored absent —
	// matching what launcher has always emitted.
	for _, ext := range db.Extensions {
		ensure := cnpgv1.EnsurePresent
		if ext.Ensure == "absent" {
			ensure = cnpgv1.EnsureAbsent
		}
		spec.Extensions = append(spec.Extensions, cnpgv1.ExtensionSpec{
			DatabaseObjectSpec: cnpgv1.DatabaseObjectSpec{Name: ext.Name, Ensure: ensure},
		})
	}
	return spec
}
