package components

import (
	"slices"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// DeploymentSpecConfig holds the DeploymentSpec-level properties of the
// deployment component (go-kure/launcher#343; ADR-036 L1, the stratified-levels
// decision: one PodSpec/Container projection shared by every kind, with
// kind-named components projecting their own API kind). appsv1.DeploymentSpec
// has eight fields; Replicas is the component's own `replicas` property,
// Selector is builder-managed and Template is the pod projection
// (parsePodSpec), which leaves the five here. Each is nil when not authored so
// apply leaves the constructor's value in place.
type DeploymentSpecConfig struct {
	Strategy                *appsv1.DeploymentStrategy
	MinReadySeconds         *int32
	RevisionHistoryLimit    *int32
	Paused                  *bool
	ProgressDeadlineSeconds *int32
}

// deploymentSpecPropertyKeys lists every DeploymentSpec-level property the
// deployment component publishes and parses. TestDeploymentSpecSchemaMatchesParser
// pins schemaDeploymentSpec to this list.
var deploymentSpecPropertyKeys = []string{
	"strategy", "minReadySeconds", "revisionHistoryLimit", "paused", "progressDeadlineSeconds",
}

// The nested key sets each parser below accepts, declared here rather than
// inline at the rejectUnknownKeys call so the schema fragment can be pinned to
// them (TestDeploymentSpecSchemaMatchesParser walks both). An inline literal
// drifts silently: a key added to the schema and not to the parser, or the
// reverse, reads as correct at both halves.
var (
	deploymentStrategyKeys      = []string{"type", "rollingUpdate"}
	deploymentRollingUpdateKeys = []string{"maxUnavailable", "maxSurge"}
)

// deploymentSpecRejectedKeys are DeploymentSpec fields an author may not set;
// each maps to the error explaining why.
var deploymentSpecRejectedKeys = map[string]string{
	"selector": "selector: not authorable; the Deployment selector is builder-managed (the application, component and part labels), must equal the generated template labels and is immutable once created",
	"template": "template: not authorable as a whole; the pod template is projected from the component's own container and pod-level properties",
}

// parseDeploymentSpec reads the DeploymentSpec-level properties. Validation
// mirrors apps/v1 ValidateDeploymentSpec where it is deterministic from the
// document alone: the strategy enum and its rolling-update rules, non-negative
// minReadySeconds, revisionHistoryLimit and progressDeadlineSeconds, and
// upstream's requirement that progressDeadlineSeconds exceed minReadySeconds.
//
// It is deliberately STRICTER than upstream in exactly one place:
// strategy.type is required whenever `strategy` is authored at all. Upstream
// defaults it to RollingUpdate and acts on that, so `strategy: {}` is a legal
// document there whose entire meaning comes from defaulting rather than from
// anything written. That strictness is additive: `strategy` is a new property
// on a new component, so no existing document can carry the bare shape.
func parseDeploymentSpec(props map[string]any) (DeploymentSpecConfig, error) {
	var cfg DeploymentSpecConfig

	rejected := make([]string, 0, len(deploymentSpecRejectedKeys))
	for key := range deploymentSpecRejectedKeys {
		rejected = append(rejected, key)
	}
	slices.Sort(rejected)
	for _, key := range rejected {
		if _, present := props[key]; present {
			return DeploymentSpecConfig{}, errors.New(deploymentSpecRejectedKeys[key])
		}
	}

	// Deliberately after the rejected-key loop, not before: `selector: null` is
	// an author naming a key that must not appear at all, and the explanatory
	// refusal is more useful there than silence. Null-as-absence is a rule about
	// OPTIONAL properties, which the rejected keys are not.
	props = withoutExplicitNulls(props)

	if raw, present, err := parseObjectField(props, "strategy", "strategy"); err != nil {
		return DeploymentSpecConfig{}, err
	} else if present {
		s, err := parseDeploymentStrategy(raw)
		if err != nil {
			return DeploymentSpecConfig{}, err
		}
		cfg.Strategy = s
	}

	if v, present, err := parseInt32Field(props, "minReadySeconds", "minReadySeconds"); err != nil {
		return DeploymentSpecConfig{}, err
	} else if present {
		if v < 0 {
			return DeploymentSpecConfig{}, errors.Errorf("minReadySeconds: must be >= 0, got %d", v)
		}
		cfg.MinReadySeconds = &v
	}

	if v, present, err := parseInt32Field(props, "revisionHistoryLimit", "revisionHistoryLimit"); err != nil {
		return DeploymentSpecConfig{}, err
	} else if present {
		if v < 0 {
			return DeploymentSpecConfig{}, errors.Errorf("revisionHistoryLimit: must be >= 0, got %d", v)
		}
		cfg.RevisionHistoryLimit = &v
	}

	paused, err := parseBoolField(props, "paused", "paused")
	if err != nil {
		return DeploymentSpecConfig{}, err
	}
	cfg.Paused = paused

	if v, present, err := parseInt32Field(props, "progressDeadlineSeconds", "progressDeadlineSeconds"); err != nil {
		return DeploymentSpecConfig{}, err
	} else if present {
		if v < 0 {
			return DeploymentSpecConfig{}, errors.Errorf("progressDeadlineSeconds: must be >= 0, got %d", v)
		}
		cfg.ProgressDeadlineSeconds = &v
	}

	// ValidateDeploymentSpec compares the two as EFFECTIVE values, and BOTH
	// halves have an API default the document may be leaving it to:
	// DeploymentSpec.MinReadySeconds is a plain int32, so an omitted one is 0
	// with no unset state at the API, and ProgressDeadlineSeconds is a pointer
	// the apiserver defaults to 600 (k8s.io/api/apps/v1/types.go, the
	// ProgressDeadlineSeconds field doc: "Defaults to 600s.").
	//
	// Comparing the effective pair turns an apply-time rejection into a
	// build-time one in both directions, which is why this check sits outside
	// the `present` branch above rather than inside it. `progressDeadlineSeconds: 0`
	// alone is an error against the defaulted minReadySeconds 0, and
	// `minReadySeconds: 600` alone is equally an error — against the defaulted
	// deadline 600 — even though that document mentions no deadline at all.
	// Checking only the authored half would accept the second and let the
	// apiserver refuse it later.
	if effectiveProgressDeadlineSeconds(cfg.ProgressDeadlineSeconds) <= effectiveMinReadySeconds(cfg.MinReadySeconds) {
		return DeploymentSpecConfig{}, errors.Errorf(
			"progressDeadlineSeconds (%s) must be greater than minReadySeconds (%s)",
			describeProgressDeadlineSeconds(cfg.ProgressDeadlineSeconds),
			describeMinReadySeconds(cfg.MinReadySeconds))
	}

	return cfg, nil
}

// defaultProgressDeadlineSeconds is what the apiserver writes when the document
// omits progressDeadlineSeconds — see the field doc quoted above. Named rather
// than inlined because it is upstream's number, not launcher's, and a reader
// checking it needs to know which.
const defaultProgressDeadlineSeconds = 600

func effectiveMinReadySeconds(v *int32) int32 {
	if v == nil {
		return 0
	}
	return *v
}

func effectiveProgressDeadlineSeconds(v *int32) int32 {
	if v == nil {
		return defaultProgressDeadlineSeconds
	}
	return *v
}

// describeMinReadySeconds and describeProgressDeadlineSeconds render the two
// halves of the comparison, saying explicitly when a value came from the API
// default rather than from the document. An unauthored half is the one the
// author cannot see in their own YAML, and naming it is the difference between
// "why is this rejected" and a fix.
func describeMinReadySeconds(v *int32) string {
	if v == nil {
		return "unset, so the API default 0 applies"
	}
	return "authored as " + strconv.FormatInt(int64(*v), 10)
}

func describeProgressDeadlineSeconds(v *int32) string {
	if v == nil {
		return "unset, so the API default " + strconv.Itoa(defaultProgressDeadlineSeconds) + " applies"
	}
	return "authored as " + strconv.FormatInt(int64(*v), 10)
}

// parseDeploymentStrategy decodes `strategy`, applying the one deliberate
// strictness documented on parseDeploymentSpec: `type` is required.
//
// In the other direction it is deliberately LAXER in one place:
// ValidateDeploymentStrategy requires a non-nil rollingUpdate under
// RollingUpdate — its own comment says "this should be defaulted and never be
// nil" — but that requirement is satisfied by apiserver defaulting rather than
// by the author, so `type: RollingUpdate` alone is accepted here.
//
// `rollingUpdate` under `type: Recreate` is refused, which is not extra
// strictness: ValidateDeploymentStrategy's Recreate branch reports the field
// as Forbidden, so the apiserver refuses the same document.
func parseDeploymentStrategy(raw map[string]any) (*appsv1.DeploymentStrategy, error) {
	if err := rejectUnknownKeys(raw, deploymentStrategyKeys, "strategy"); err != nil {
		return nil, err
	}
	// Unknown keys are rejected against the authored map, null-as-absence
	// applies to what is read out of it. `type: null` therefore surfaces as
	// "strategy.type: required" rather than as a type error — the same thing an
	// absent key produces, which is the point.
	raw = withoutExplicitNulls(raw)
	typ, present, err := parseStringField(raw, "type", "strategy.type")
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, errors.New("strategy.type: required")
	}
	s := &appsv1.DeploymentStrategy{}
	switch appsv1.DeploymentStrategyType(typ) {
	case appsv1.RecreateDeploymentStrategyType, appsv1.RollingUpdateDeploymentStrategyType:
		s.Type = appsv1.DeploymentStrategyType(typ)
	default:
		return nil, errors.Errorf("strategy.type: invalid value %q, must be %s or %s", typ, appsv1.RecreateDeploymentStrategyType, appsv1.RollingUpdateDeploymentStrategyType)
	}

	ru, present, err := parseObjectField(raw, "rollingUpdate", "strategy.rollingUpdate")
	if err != nil {
		return nil, err
	}
	if !present {
		return s, nil
	}
	if s.Type != appsv1.RollingUpdateDeploymentStrategyType {
		return nil, errors.Errorf("strategy.rollingUpdate: only allowed for strategy.type %s", appsv1.RollingUpdateDeploymentStrategyType)
	}
	if err := rejectUnknownKeys(ru, deploymentRollingUpdateKeys, "strategy.rollingUpdate"); err != nil {
		return nil, err
	}
	ru = withoutExplicitNulls(ru)

	s.RollingUpdate = &appsv1.RollingUpdateDeployment{}
	// maxUnavailable is capped at 100%, maxSurge is NOT.
	// ValidateRollingUpdateDeployment calls IsNotMoreThan100Percent on
	// maxUnavailable only; surging past the desired count is meaningful
	// ("maxSurge: 200%" triples the pods mid-update) while making more than
	// 100% of them unavailable is not. This is the reverse of Kubernetes' rule
	// for a DaemonSet, which caps both knobs.
	maxUnavailable, unavailableAuthored, err := parseDeploymentIntOrPercent(ru, "maxUnavailable", "strategy.rollingUpdate.maxUnavailable", true)
	if err != nil {
		return nil, err
	}
	if unavailableAuthored {
		s.RollingUpdate.MaxUnavailable = &maxUnavailable
	}
	maxSurge, surgeAuthored, err := parseDeploymentIntOrPercent(ru, "maxSurge", "strategy.rollingUpdate.maxSurge", false)
	if err != nil {
		return nil, err
	}
	if surgeAuthored {
		s.RollingUpdate.MaxSurge = &maxSurge
	}

	// ValidateRollingUpdateDeployment rejects only the case where BOTH
	// effective values are zero — unlike the DaemonSet rule, which rejects
	// both-non-zero as well. Both fields are pointers the apiserver defaults
	// to 25% when the document omits them (k8s.io/api/apps/v1/types.go, the
	// RollingUpdateDeployment field docs: "Defaults to 25%." on each), and
	// SetDefaults_Deployment guards each with its own `== nil` check rather
	// than one covering the pair, so authoring one knob does NOT suppress the
	// other's default. That is why a single authored zero is always fine and
	// only two authored zeroes can trip this. Counting the defaults keeps the
	// rule stated the way upstream states it rather than as a special case of
	// "both authored" — the two happen to coincide here, but they do not in
	// Kubernetes' DaemonSet rule, which this must not be conflated with.
	unavailableZero := unavailableAuthored && intOrPercentIsZero(maxUnavailable)
	surgeZero := surgeAuthored && intOrPercentIsZero(maxSurge)
	if unavailableZero && surgeZero {
		return nil, errors.New("strategy.rollingUpdate.maxUnavailable: may not be 0 when maxSurge is 0; the update would never make progress")
	}

	return s, nil
}

// withoutExplicitNulls returns a copy of raw with every key whose value is an
// explicit null removed, so the typed parse helpers read `field: null` as
// omission instead of as a present-but-wrong type.
//
// Without it the two halves of the pipeline disagree about the same byte.
// pkg/oam's property validator treats a null under an optional property as
// absent — it returns early rather than type-checking it, and reads a null as
// unset when deciding requiredness (property_validate.go) — while
// parseObjectField, parseStringField, parseInt32Field, parseBoolField and
// parseDeploymentIntOrPercent all answer "present?" with a bare map lookup, so
// the nil reaches their type check and comes back as "must be an object, got
// <nil>". A lowering rule that emits an unset optional as an explicit null
// therefore produces a component that satisfies the published schema and then
// fails during handler conversion.
//
// A typed nil (map[string]any(nil) or []any(nil) inside an `any`) is not
// `== nil`, so isExplicitNull (common.go) mirrors the validator's own
// isNullValue and the two agree on that shape too.
//
// go-kure/launcher#394 has since folded null-as-omission into the shared field
// helpers (authoredValue, common.go), so for every field read through one of
// them this pre-strip is now redundant — it removes a null the helper would
// have read as absence anyway, which is the same answer either way.
//
// It is kept because it is NOT redundant for the fields read by a bare
// `props[key]` comma-ok, and because removing it would change one thing that is
// not this ticket's to change: the strip runs before this kind's top-level
// unknown-key rejection, so `bogusKey: null` is dropped here rather than
// refused by name. That is pre-existing behaviour, deliberately left alone —
// note it is the opposite of the NESTED rule, where the fix sits after
// rejectUnknownKeys precisely so an unknown key stays named.
func withoutExplicitNulls(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if isExplicitNull(v) {
			continue
		}
		out[k] = v
	}
	return out
}

// parseDeploymentIntOrPercent reads one of the two rolling-update knobs,
// mirroring ValidatePositiveIntOrPercent: a non-negative integer, or a "N%"
// string whose digits the rollout controller's own conversion can read back.
// capPercent additionally applies IsNotMoreThan100Percent, which upstream runs
// on maxUnavailable and not on maxSurge — the representability check applies to
// both, since a percentage nothing can convert is unusable whether or not it
// has a ceiling.
//
// This is not the rule Kubernetes applies to a DaemonSet:
// ValidateRollingUpdateDaemonSet calls IsNotMoreThan100Percent on both knobs,
// so a ceiling copied from there would wrongly cap maxSurge.
func parseDeploymentIntOrPercent(raw map[string]any, key, label string, capPercent bool) (intstr.IntOrString, bool, error) {
	v, present := raw[key]
	if !present {
		return intstr.IntOrString{}, false, nil
	}
	if s, ok := v.(string); ok {
		// IsValidPercent is upstream's own form check (^[0-9]+%$), used here
		// rather than a CutSuffix/Atoi pair: Atoi accepts a leading sign, so
		// "+50%" would parse cleanly and be carried through to a document
		// ValidatePositiveIntOrPercent then rejects at admission.
		if errs := validation.IsValidPercent(s); len(errs) > 0 {
			return intstr.IntOrString{}, false, errors.Errorf("%s: string value must be a percentage such as \"25%%\", got %q", label, s)
		}
		// The form check leaves only digits, so the sole Atoi failure is an
		// overflowing one. Checked for BOTH knobs, not just the capped one:
		// maxSurge has no ceiling, but a percentage nothing can convert is not
		// a number the rollout can act on either — intstr carries the string
		// verbatim and ResolveFenceposts is the first thing to look at it, long
		// after this component is out of the message. strconv.Atoi is
		// deliberately the very conversion it performs there
		// (getIntOrPercentValueSafely, apimachinery intstr.go:252), so the
		// boundary refused here is exactly the boundary the controller hits —
		// no strictness beyond it. The 100% cap stays on maxUnavailable alone.
		n, err := strconv.Atoi(strings.TrimSuffix(s, "%"))
		if err != nil {
			return intstr.IntOrString{}, false, errors.Errorf("%s: percentage is too large to be represented, got %q", label, s)
		}
		if capPercent && n > 100 {
			return intstr.IntOrString{}, false, errors.Errorf("%s: percentage must not be greater than 100%%, got %q", label, s)
		}
		return intstr.FromString(s), true, nil
	}
	n, ok := toInt32(v)
	if !ok {
		return intstr.IntOrString{}, false, errors.Errorf("%s: must be a non-negative integer or a percentage string, got %T", label, v)
	}
	if n < 0 {
		return intstr.IntOrString{}, false, errors.Errorf("%s: must be >= 0, got %d", label, n)
	}
	// No 100 cap on the integer form even when capPercent is set: an integer
	// here is a pod count, not a percentage, and IsNotMoreThan100Percent only
	// inspects percentages.
	return intstr.FromInt32(n), true, nil
}

// intOrPercentIsZero reports whether an int-or-percent carries the value zero
// in whichever form it was authored, matching upstream's getIntOrPercentValue:
// the integer 0, or the percentage "0%". intstr.IntValue() alone is not enough
// — it returns 0 for any string it cannot Atoi, "25%" included, which would
// make every percentage read as zero.
func intOrPercentIsZero(v intstr.IntOrString) bool {
	if v.Type == intstr.String {
		n, err := strconv.ParseUint(strings.TrimSuffix(v.StrVal, "%"), 10, 32)
		return err == nil && n == 0
	}
	return v.IntValue() == 0
}

// apply writes the authored DeploymentSpec-level fields directly onto the
// Deployment. Unauthored fields keep whatever the constructor set.
// Deep-copied on the way out for the reason spelled out on
// ClaimSpecFields.apply: this kind projects the same two shapes the
// others do — a strategy whose struct holds a *RollingUpdateDeployment, so
// dereferencing alone still shares that block, and two bare *int32.
func (c DeploymentSpecConfig) apply(dep *appsv1.Deployment) {
	if c.Strategy != nil {
		dep.Spec.Strategy = *c.Strategy.DeepCopy()
	}
	if c.MinReadySeconds != nil {
		dep.Spec.MinReadySeconds = *c.MinReadySeconds
	}
	if c.RevisionHistoryLimit != nil {
		limit := *c.RevisionHistoryLimit
		dep.Spec.RevisionHistoryLimit = &limit
	}
	if c.Paused != nil {
		dep.Spec.Paused = *c.Paused
	}
	if c.ProgressDeadlineSeconds != nil {
		deadline := *c.ProgressDeadlineSeconds
		dep.Spec.ProgressDeadlineSeconds = &deadline
	}
}

// applyNonRWXConstraint enforces what a ReadWriteOnce claim implies for a
// Deployment: at most one pod may hold it, and a rolling update must not try
// to start a replacement pod while the old one still has it mounted.
//
// "At most one" is the rule, not "exactly one": `replicas: 0` is a deliberate
// scale-to-zero and holds the claim in no pod at all, so the replica count is
// accepted rather than coerced to 1.
//
// That exemption is the count's alone — the strategy half of the guard still
// applies at zero replicas. Scale-to-zero is a state the document can leave by
// editing one number, and a `strategy.type: RollingUpdate` that survived the
// guard while at zero would be wrong the moment the first pod starts, in a
// later edit that touches nothing this function reads. Forcing `Recreate` onto
// a Deployment running no pods costs nothing until then.
//
// Kubernetes does not reject either combination — the Deployment is created
// and the second pod simply hangs unschedulable or stuck attaching — so this
// is a build-time guard rather than a mirror of an apiserver rule. A
// deliberately authored `strategy` that contradicts it is reported instead of
// being overwritten; that reporting is why every kind projecting a Deployment
// shares this one function rather than each carrying the substitution inline.
// The strategy argument is the authored value, so a kind that publishes no
// `strategy` property passes nil and gets the silent substitution it had
// before (go-kure/launcher#341 gave webservice and worker the property, so
// today all three pass a real value).
func applyNonRWXConstraint(dep *appsv1.Deployment, name string, pvcs []PVCConfig, replicas int32, strategy *appsv1.DeploymentStrategy) error {
	if !hasNonRWXPVC(pvcs) {
		return nil
	}
	if replicas > 1 {
		return errors.Errorf("deployment %q: a non-RWX PVC allows at most one replica, got %d", name, replicas)
	}
	if !nonRWXFillsStrategy(pvcs, strategy) && strategy.Type != appsv1.RecreateDeploymentStrategyType {
		return errors.Errorf("deployment %q: strategy.type must be %s when a non-RWX PVC is attached, got %s; a rolling update would start the replacement pod before the old one released the volume", name, appsv1.RecreateDeploymentStrategyType, strategy.Type)
	}
	dep.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
	return nil
}

// nonRWXFillsStrategy decides whether the library, and not the author, sets the
// Deployment's strategy to Recreate: a non-RWX claim is attached and the author
// wrote no `strategy`. applyNonRWXConstraint takes this decision when it builds the
// object, and RoleDeploymentConfig.BuiltinDefaults reports the same one at
// `strategy.type`, so the two cannot drift (go-kure/launcher#1580).
func nonRWXFillsStrategy(pvcs []PVCConfig, strategy *appsv1.DeploymentStrategy) bool {
	return hasNonRWXPVC(pvcs) && strategy == nil
}

// NonRWXClaim reports whether claim holds the Deployment that mounts it to one
// pod: it asks for ReadWriteOnce or ReadWriteOncePod and not for ReadWriteMany.
// The claim has to be named (Name or ClaimName), here and in
// ApplyNonRWXConstraint: a nameless claim counts as none.
func NonRWXClaim(claim PVCConfig) bool { return hasNonRWXPVC([]PVCConfig{claim}) }

// ApplyNonRWXConstraint is the rule a component's own claim meets, for a claim
// mounted into dep after it was built (the pvc trait's mountPath). The object's
// replica count and strategy stand for the authored ones: an unset count is one
// replica and a zero strategy is none written. filled reports that the rule set
// strategy.type.
func ApplyNonRWXConstraint(dep *appsv1.Deployment, claim PVCConfig) (filled bool, err error) {
	replicas := int32(1)
	if dep.Spec.Replicas != nil {
		replicas = *dep.Spec.Replicas
	}
	var strategy *appsv1.DeploymentStrategy
	if dep.Spec.Strategy != (appsv1.DeploymentStrategy{}) {
		written := dep.Spec.Strategy
		strategy = &written
	}
	claims := []PVCConfig{claim}
	// The component parser refuses a rollingUpdate block beside Recreate; an
	// object that was not parsed can hold one, and setting the strategy would
	// drop it.
	if NonRWXClaim(claim) && strategy != nil && strategy.Type == appsv1.RecreateDeploymentStrategyType && strategy.RollingUpdate != nil {
		return false, errors.Errorf("deployment %q: strategy.rollingUpdate is written beside strategy.type %s, which takes none; remove it", dep.Name, strategy.Type)
	}
	filled = nonRWXFillsStrategy(claims, strategy)
	if err := applyNonRWXConstraint(dep, dep.Name, claims, replicas, strategy); err != nil {
		return false, err
	}
	return filled, nil
}

// schemaDeploymentSpec describes the DeploymentSpec-level properties (see
// parseDeploymentSpec). The key set is pinned to deploymentSpecPropertyKeys.
func schemaDeploymentSpec() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"strategy": {
			Type:        oam.PropertyTypeObject,
			Description: "How pods are replaced when the pod template changes. Unset leaves the API default (RollingUpdate with maxUnavailable and maxSurge both 25%).",
			Properties: map[string]oam.PropertySchema{
				"type": {
					Type:        oam.PropertyTypeString,
					Required:    true,
					Enum:        []any{string(appsv1.RecreateDeploymentStrategyType), string(appsv1.RollingUpdateDeploymentStrategyType)},
					Description: "RollingUpdate replaces pods gradually; Recreate kills every existing pod before creating new ones. Required whenever strategy is authored at all — the API would default it to RollingUpdate, but a strategy object whose only meaning comes from defaulting is not worth writing.",
				},
				"rollingUpdate": {
					Type:        oam.PropertyTypeObject,
					Description: "RollingUpdate parameters. Only allowed when type is RollingUpdate — the API forbids it under Recreate, so this matches rather than tightens. May be omitted under RollingUpdate, leaving the API defaults. Both knobs may be non-zero at once; only both being zero is refused, since the update would never make progress.",
					Properties: map[string]oam.PropertySchema{
						"maxUnavailable": {Types: intOrStringTypes(), Description: `Maximum pods that may be unavailable during the update: a percentage string such as "25%" (at most 100%), or a non-negative integer such as 2. The API default is 25%.`},
						"maxSurge":       {Types: intOrStringTypes(), Description: `Maximum pods that may be scheduled above the desired count during the update: a percentage string such as "25%", or a non-negative integer such as 2. The API default is 25%. Deliberately NOT capped at 100% — unlike maxUnavailable, the API permits surging past the desired count.`},
					},
				},
			},
		},
		"minReadySeconds": {
			Type:        oam.PropertyTypeInteger,
			Description: "Seconds a new pod must be ready without any container crashing before it counts as available. Must be >= 0; the API default is 0. Must stay below the effective progressDeadlineSeconds, whose own API default is 600.",
		},
		"revisionHistoryLimit": {
			Type:        oam.PropertyTypeInteger,
			Description: "Number of superseded ReplicaSets kept for rollback. Must be >= 0; the API default is 10.",
		},
		"paused": {
			Type:        oam.PropertyTypeBoolean,
			Description: "Whether the deployment controller stops acting on template changes. Progress is not estimated while paused, which the API's own progressDeadlineSeconds documentation states. The API default is false.",
		},
		"progressDeadlineSeconds": {
			Type:        oam.PropertyTypeInteger,
			Description: "Seconds the deployment may make no progress before it is marked failed with ProgressDeadlineExceeded. Must be >= 0 and strictly greater than the effective minReadySeconds. The API default is 600, and that default takes part in the comparison: authoring minReadySeconds >= 600 without also raising this is refused, because the apiserver would refuse the defaulted pair.",
		},
	}
}
