package traits

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	volsyncv1alpha1 "github.com/backube/volsync/api/v1alpha1"
	kurevol "github.com/go-kure/kure/pkg/kubernetes/volsync"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// VolSyncHandler handles OAM volsync traits.
type VolSyncHandler struct{}

// CanHandle returns true for volsync trait type.
func (h *VolSyncHandler) CanHandle(traitType string) bool {
	return traitType == "volsync"
}

// volumeSnapshotClassType is the class type volumeSnapshotClassName names a
// class of.
const volumeSnapshotClassType = "snapshot.storage.k8s.io/v1/VolumeSnapshotClass"

// restoreCopyMethodReason is why `restore` has no copyMethod.
const restoreCopyMethodReason = "always a Snapshot because VolSync's volume populator fills a claim only from a VolumeSnapshot; write a replicationdestination component for any other copy method"

const volsyncScopeHint = "the volsync trait takes its classes from the Cluster Profile: write `volumeSnapshotClassName` to take another snapshot class"

// UnsupportedFieldHint points a written scope at `volumeSnapshotClassName`.
func (h *VolSyncHandler) UnsupportedFieldHint(key string) string {
	if key == "scope" {
		return volsyncScopeHint
	}
	return ""
}

// NestedUnsupportedFieldHint gives the document check the reason restore has no
// copyMethod, which it would otherwise refuse as an undeclared key with no reason.
func (h *VolSyncHandler) NestedUnsupportedFieldHint(parents []string, key string) string {
	if len(parents) == 1 && parents[0] == "restore" && key == "copyMethod" {
		return "restore is " + restoreCopyMethodReason
	}
	return ""
}

// volSyncDerivedNames and volSyncDerivedValues are the derived marks of the trait's properties.
var volSyncDerivedNames = map[string]string{
	"name":         "<sourcePVC>-backup. Shortened past 253 characters.",
	"restore.name": "<sourcePVC>-restore. Shortened past 225 characters.",
}

var volSyncDerivedValues = map[string]string{
	"repository":                      "<component>-volsync-secret. Shortened past 253 characters.",
	"restore.storageClassName":        "The trait's storageClassName.",
	"restore.volumeSnapshotClassName": "The trait's volumeSnapshotClassName.",
}

// PropertySchema declares the volsync trait's user-facing properties.
func (h *VolSyncHandler) PropertySchema() map[string]oam.PropertySchema {
	schema := map[string]oam.PropertySchema{
		"name":             {Type: oam.PropertyTypeString, Description: "Name of the ReplicationSource, used as written or refused; defaults to <sourcePVC>-backup."},
		"sourcePVC":        {Type: oam.PropertyTypeString, Required: true, Description: "Name of the PersistentVolumeClaim to back up."},
		"schedule":         {Type: oam.PropertyTypeString, Required: true, Description: "Cron schedule controlling when backups run."},
		"repository":       {Type: oam.PropertyTypeString, Description: "Name of the Secret holding restic repository credentials (defaults to <component>-volsync-secret)."},
		"copyMethod":       {Type: oam.PropertyTypeString, Default: "Snapshot", Enum: []any{"Snapshot", "Direct", "Clone"}, Description: "How the source volume is captured for backup (Snapshot, Direct, or Clone)."},
		"storageClassName": {Type: oam.PropertyTypeString, Description: "StorageClass of the point-in-time copy of the source volume. Unwritten takes the copyStorageClass of the snapshot class."},
		"volumeSnapshotClassName": {
			Type: oam.PropertyTypeString, Of: []string{volumeSnapshotClassType}, OfOptional: true,
			Description: "Name of a VolumeSnapshotClass class of the Cluster Profile, used when copyMethod is Snapshot. Unwritten takes the one of the claim's storage driver where the profile states it, else the default class; a profile with none names no snapshot class.",
		},
		"pruneIntervalDays": {Type: oam.PropertyTypeInteger, Default: 14, Description: "How often, in days, restic prunes the backup repository."},
		"retain": {
			Type:        oam.PropertyTypeObject,
			Description: "Restic retention policy for backup snapshots.",
			Properties: map[string]oam.PropertySchema{
				"daily":   {Type: oam.PropertyTypeInteger, Default: 7, Description: "Number of daily backups to retain."},
				"weekly":  {Type: oam.PropertyTypeInteger, Default: 4, Description: "Number of weekly backups to retain."},
				"monthly": {Type: oam.PropertyTypeInteger, Default: 3, Description: "Number of monthly backups to retain."},
			},
		},
		"restore": {
			Type: oam.PropertyTypeObject,
			// At most 400 characters (TestTraitPropertyDescriptions_FitCap); the
			// traits README section on the restore carries the detail.
			Description: "Also write a ReplicationDestination that restores, as a Snapshot, from the backup's restic repository and Secret. " +
				"Only a new claim is filled from it, through a dataSourceRef (apiGroup volsync.backube, kind ReplicationDestination, " +
				"name <sourcePVC>-restore unless restore.name is set). " +
				"VolSync adopts an unowned claim volsync-<name>-dest: check it is unused in the namespace before applying.",
			Properties: map[string]oam.PropertySchema{
				"name":                    {Type: oam.PropertyTypeString, Description: "Name of the ReplicationDestination, used as written or refused, at most 225 characters; defaults to <sourcePVC>-restore."},
				"capacity":                {Type: oam.PropertyTypeString, Required: true, Description: "Size of the volume the data is received into, a positive quantity such as 10Gi."},
				"accessModes":             {Type: oam.PropertyTypeArray, Default: []any{"ReadWriteOnce"}, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Enum: []any{"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany", "ReadWriteOncePod"}, Description: "One access mode."}, Description: "Access modes of the volume the data is received into."},
				"storageClassName":        {Type: oam.PropertyTypeString, Description: "StorageClass of the volume the data is received into; defaults to the trait's storageClassName, except where storage drivers keep the two apart."},
				"volumeSnapshotClassName": {Type: oam.PropertyTypeString, Description: "VolumeSnapshotClass of the snapshot the restored data is kept in; defaults to the trait's volumeSnapshotClassName, except where storage drivers keep the two apart."},
				"restoreAsOf":             {Type: oam.PropertyTypeString, Description: "Restore the backup most recent as of this RFC 3339 date-time."},
				"previous":                {Type: oam.PropertyTypeInteger, Description: "Number of backups to skip, newest first, before the one restored."},
				"trigger":                 {Type: oam.PropertyTypeString, Default: "restore-once", Description: "Value of the manual trigger: a restore runs once for each new value."},
			},
		},
	}
	// The restore's capacity sizes a volume the operator provisions.
	return oam.DeclareDerived(oam.DeclareBounds(schema, map[string][]oam.RefusalClass{"restore.capacity": {oam.RefusalStorageMaximum}}), volSyncDerivedNames, volSyncDerivedValues)
}

// Apply creates a VolSync ReplicationSource resource appended to the bundle,
// and a ReplicationDestination beside it when `restore` is authored.
func (h *VolSyncHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, app)
	if err != nil {
		return err
	}

	// The default uses sourcePVC as identifier (not component name) to match
	// the downstream runtime's stable naming. It is the ReplicationSource's
	// name, so one over 253 characters is shortened. Two volsync traits that
	// back up one claim in one namespace name one ReplicationSource, which the
	// transform refuses with both named.
	def := config.Name
	if def == "" {
		def = oam.ShortenNameWithSuffix(config.SourcePVC, "-backup", oam.ShortenLimitSubdomain)
	}
	var defaulted bool
	if config.objectName, defaulted, err = resolveObjectName(trait, oam.NameRoleVolSyncReplicationSource, replicationSourceKind, app.Namespace, "name", config.Name, def); err != nil {
		return err
	}
	if defaulted {
		reportFill(&config.BuiltinDefaultLog, "volsync", "name")
	}
	// The engine names the profile's snapshot class; where the profile lists
	// none, the operator's own default applies, which the author should know.
	// The restore's destination is a Snapshot whatever the backup's method.
	if config.VolumeSnapshotClassName == "" && (config.CopyMethod == "Snapshot" ||
		(config.Restore != nil && config.Restore.VolumeSnapshotClassName == "")) {
		trait.Warnf("no VolumeSnapshotClass class is named, so the snapshot takes the cluster's default VolumeSnapshotClass")
	}
	// The ReplicationDestination's name is its own role: the default is the
	// name a claim's dataSourceRef writes, so it is a function of sourcePVC
	// alone, shortened as the backup's is.
	if r := config.Restore; r != nil {
		restoreDef := oam.ShortenNameWithSuffix(config.SourcePVC, "-restore", restoreNameMax)
		if r.objectName, defaulted, err = resolveObjectName(trait, oam.NameRoleVolSyncReplicationDestination, replicationDestinationKind, app.Namespace, "restore.name", r.Name, restoreDef); err != nil {
			return err
		}
		if defaulted {
			reportFill(&config.BuiltinDefaultLog, "volsync", "restore.name")
		}
		// An authored name and the hook's are not shortened, so one that VolSync
		// could not derive its objects' names from is refused, and so is one that
		// derives the name of the claim being backed up.
		if err := checkRestoreName(r.objectName, config.SourcePVC); err != nil {
			return err
		}
		// VolSync provisions these two claims for the destination, and adopts a
		// claim of the name that has no controller owner: another producer of
		// either name in the build is refused with both named. A claim already in
		// the cluster is not visible here (see the README).
		staging, cache := restoreClaimNames(r.objectName)
		for _, claim := range []string{staging, cache} {
			if err := claimOwnObjectName(trait, pvcKind, app.Namespace, claim, ""); err != nil {
				return err
			}
		}
	}
	// The hook's answer names the ReplicationSource alone: the sub-application
	// keeps the authored name, else launcher's default (go-kure/launcher#787).
	subAppName, err := resolveSubApplicationName(trait, def)
	if err != nil {
		return err
	}
	rsApp := stack.NewApplication(subAppName, app.Namespace, config)
	bundle.Applications = append(bundle.Applications, rsApp)
	return nil
}

func (h *VolSyncHandler) parseProperties(props map[string]any, app *stack.Application) (*VolsyncConfig, error) {
	// `scope` is no property of the trait. The document check refuses it with the
	// same hint; this refusal is for a trait a Go caller built.
	if _, written := props["scope"]; written {
		return nil, errors.New("scope: " + volsyncScopeHint)
	}
	sourcePVC, ok := props["sourcePVC"].(string)
	if !ok || sourcePVC == "" {
		return nil, errors.New("required property 'sourcePVC' missing or not a string")
	}
	// The claim's name, and the base of the ReplicationSource's (<sourcePVC>-backup).
	if err := checkAuthoredObjectName("sourcePVC", "the PersistentVolumeClaim to back up", sourcePVC); err != nil {
		return nil, err
	}

	schedule, ok := props["schedule"].(string)
	if !ok || schedule == "" {
		return nil, errors.New("required property 'schedule' missing or not a string")
	}

	config := &VolsyncConfig{
		componentName:     app.Name,
		SourcePVC:         sourcePVC,
		Schedule:          schedule,
		CopyMethod:        "Snapshot",
		PruneIntervalDays: 14,
		RetainDaily:       7,
		RetainWeekly:      4,
		RetainMonthly:     3,
		Repository:        oam.ShortenNameWithSuffix(app.Name, "-volsync-secret", oam.ShortenLimitSubdomain),
	}

	// An authored name is used as written or refused, the empty string too: it
	// is not a way to ask for the default (go-kure/launcher#787).
	if name, ok := props["name"].(string); ok {
		if err := checkAuthoredObjectName("name", "the ReplicationSource", name); err != nil {
			return nil, err
		}
		config.Name = name
	}

	if repo, ok := props["repository"].(string); ok {
		if err := checkAuthoredObjectName("repository", "the repository Secret", repo); err != nil {
			return nil, err
		}
		config.Repository = repo
	} else {
		reportFill(&config.BuiltinDefaultLog, "volsync", "repository")
	}

	if cm, ok := props["copyMethod"].(string); ok && cm != "" {
		switch cm {
		case "Snapshot", "Direct", "Clone":
			config.CopyMethod = cm
		default:
			return nil, errors.Errorf("unsupported copyMethod %q; supported: Snapshot, Direct, Clone", cm)
		}
	} else {
		reportFill(&config.BuiltinDefaultLog, "volsync", "copyMethod")
	}

	if sc, ok := props["storageClassName"].(string); ok {
		config.StorageClassName = sc
	}
	if vsc, ok := props["volumeSnapshotClassName"].(string); ok {
		config.VolumeSnapshotClassName = vsc
	}

	if v, ok := props["pruneIntervalDays"]; ok {
		pid, err := coerceInt(v)
		if err != nil {
			return nil, errors.Errorf("'pruneIntervalDays': %w", err)
		}
		if pid <= 0 || pid > math.MaxInt32 {
			return nil, errors.Errorf("'pruneIntervalDays' must be between 1 and %d", math.MaxInt32)
		}
		config.PruneIntervalDays = pid
	} else {
		reportFill(&config.BuiltinDefaultLog, "volsync", "pruneIntervalDays")
	}

	// A count the retain block leaves out keeps its default, the whole block
	// left out included (a read of a nil map finds no key).
	retain, _ := props["retain"].(map[string]any)
	for _, field := range []string{"daily", "weekly", "monthly"} {
		if _, ok := retain[field]; !ok {
			reportFill(&config.BuiltinDefaultLog, "volsync", "retain."+field)
		}
	}
	if rawRetain, ok := props["retain"].(map[string]any); ok {
		for field, dst := range map[string]*int{
			"daily":   &config.RetainDaily,
			"weekly":  &config.RetainWeekly,
			"monthly": &config.RetainMonthly,
		} {
			if v, ok := rawRetain[field]; ok {
				n, err := coerceInt(v)
				if err != nil {
					return nil, errors.Errorf("'retain.%s': %w", field, err)
				}
				if n < 0 || n > math.MaxInt32 {
					return nil, errors.Errorf("'retain.%s' must be between 0 and %d", field, math.MaxInt32)
				}
				*dst = n
			}
		}
	}

	if raw, ok := props["restore"]; ok && !oam.IsNullValue(raw) {
		restore, err := parseRestore(raw, &config.BuiltinDefaultLog)
		if err != nil {
			return nil, err
		}
		config.Restore = restore
		// A class the restore leaves out is the trait's, authored or from the
		// profile's classes (generateDestination), so the destination holds a
		// value the author did not write at the restore.
		if restore.StorageClassName == "" && config.StorageClassName != "" {
			reportFill(&config.BuiltinDefaultLog, "volsync", "restore.storageClassName")
		}
		if restore.VolumeSnapshotClassName == "" && config.VolumeSnapshotClassName != "" {
			reportFill(&config.BuiltinDefaultLog, "volsync", "restore.volumeSnapshotClassName")
		}
	}

	return config, nil
}

// BackedUpClaim implements oam.TraitClaimBackup: a Snapshot backup, the
// unwritten method, copies the claim's volume from a snapshot of it, a Clone
// backup copies it without one, and a Direct backup does neither.
func (h *VolSyncHandler) BackedUpClaim(props map[string]any) (string, bool, bool) {
	claim, _ := props["sourcePVC"].(string)
	copyMethod, _ := props["copyMethod"].(string)
	snapshots := copyMethod == "" || copyMethod == "Snapshot"
	return claim, snapshots || copyMethod == "Clone", snapshots
}

// RestoreObject implements oam.TraitClaimRestore: a restore takes each of the
// trait's two classes for which it writes no non-empty value
// (generateDestination). A nil map is no restore (oam.IsNullValue).
func (h *VolSyncHandler) RestoreObject(props map[string]any) (string, map[string]any) {
	restore, _ := props["restore"].(map[string]any)
	if restore == nil {
		return "", nil
	}
	return "restore", restore
}

// UsesClass says whether an object takes the class of property, so that the
// build report lists no other (go-kure/launcher#2131): a Direct backup has no
// copy volume, only a Snapshot one takes a snapshot class, and a restore takes
// each of the two for which it writes no non-empty value (Generate,
// generateDestination).
func (h *VolSyncHandler) UsesClass(property string, props map[string]any) bool {
	copyMethod, _ := props["copyMethod"].(string)
	var backup bool
	switch property {
	case "storageClassName":
		backup = copyMethod != "Direct"
	case "volumeSnapshotClassName":
		backup = copyMethod == "" || copyMethod == "Snapshot"
	default:
		return true
	}
	raw, ok := props["restore"]
	if backup || !ok || oam.IsNullValue(raw) {
		return backup
	}
	restore, _ := raw.(map[string]any)
	own, _ := restore[property].(string)
	return own == ""
}

// restoreAccessModes are the access modes a volume the data is received into
// may ask for.
var restoreAccessModes = []corev1.PersistentVolumeAccessMode{
	corev1.ReadWriteOnce, corev1.ReadOnlyMany, corev1.ReadWriteMany, corev1.ReadWriteOncePod,
}

// parseRestore reads the volsync trait's `restore` object. Every refusal names
// the property it is about, as restore.<key>.
func parseRestore(raw any, log *oam.BuiltinDefaultLog) (*VolsyncRestore, error) {
	given, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.Errorf("restore: must be an object, got %T", raw)
	}
	// A key written as null takes its default, as one left out does.
	props := maps.Clone(given)
	maps.DeleteFunc(props, func(_ string, v any) bool { return oam.IsNullValue(v) })
	r := &VolsyncRestore{AccessModes: defaultRestoreAccessModes(), Trigger: restoreDefaultTrigger}

	// An authored name is used as written or refused, the empty string too.
	if name, ok := props["name"].(string); ok {
		if err := checkAuthoredObjectName("restore.name", "the ReplicationDestination", name); err != nil {
			return nil, err
		}
		r.Name = name
	}

	capacity, ok := props["capacity"]
	if !ok {
		return nil, errors.New("restore.capacity: required: the size of the volume the data is received into, such as 10Gi")
	}
	text, ok := capacity.(string)
	if !ok {
		return nil, errors.Errorf("restore.capacity must be a quantity written as a string such as \"10Gi\", got %T", capacity)
	}
	quantity, err := builtin.ParseQuantity(text)
	if err != nil {
		return nil, errors.Errorf("restore.capacity %q is not a quantity: %w", text, err)
	}
	if err := checkRestoreCapacity(quantity); err != nil {
		return nil, err
	}
	r.Capacity = quantity

	if v, ok := props["accessModes"]; ok {
		modes, err := parseRestoreAccessModes(v)
		if err != nil {
			return nil, err
		}
		r.AccessModes = modes
	} else {
		reportFill(log, "volsync", "restore.accessModes")
	}

	// VolSync v0.16.0's volume populator fills a claim only from a
	// VolumeSnapshot (internal/controller/volumepopulator_controller.go), so the
	// restore is always a Snapshot and there is no copy method to choose.
	// The key is refused whatever its value, null included, so it is read from
	// what was given and not from props, which has no null keys.
	if _, ok := given["copyMethod"]; ok {
		return nil, errors.New("restore.copyMethod: not a property of restore, which is " + restoreCopyMethodReason)
	}

	if sc, ok := props["storageClassName"].(string); ok {
		r.StorageClassName = sc
	}
	if vsc, ok := props["volumeSnapshotClassName"].(string); ok {
		r.VolumeSnapshotClassName = vsc
	}

	if v, ok := props["restoreAsOf"]; ok {
		text, ok := v.(string)
		if !ok {
			return nil, errors.Errorf("restore.restoreAsOf must be a string, got %T", v)
		}
		if err := checkRestoreAsOf(text); err != nil {
			return nil, err
		}
		r.RestoreAsOf = text
	}

	if v, ok := props["previous"]; ok {
		n, err := coerceInt(v)
		if err != nil {
			return nil, errors.Errorf("'restore.previous': %w", err)
		}
		if err := checkRestorePrevious(n); err != nil {
			return nil, err
		}
		r.Previous = &n
	}

	if v, ok := props["trigger"]; ok {
		text, ok := v.(string)
		if !ok || text == "" {
			return nil, errors.New("restore.trigger is empty or not a string: write the value of the manual trigger, or leave the property out for restore-once")
		}
		r.Trigger = text
	} else {
		reportFill(log, "volsync", "restore.trigger")
	}
	return r, nil
}

// checkRestorePrevious refuses an offset VolSync's int32 field cannot hold,
// which would wrap to another backup: parseRestore applies it to a document and
// Generate to a config built directly.
func checkRestorePrevious(n int) error {
	if n < 0 || n > math.MaxInt32 {
		return errors.Errorf("'restore.previous' must be between 0 and %d, got %d", math.MaxInt32, n)
	}
	return nil
}

// restoreClaimNames are the claims VolSync v0.16.0 provisions for a destination
// of this name: the staging claim and the restic cache claim.
func restoreClaimNames(name string) (staging, cache string) {
	return "volsync-" + name + "-dest", "volsync-dst-" + name + "-cache"
}

// checkRestoreName refuses a destination name VolSync could not derive its
// objects' names from (the snapshot name is 28 characters longer), and one that
// derives the claim sourcePVC names: VolSync adopts a claim of the name it
// derives and writes into it, so the restore would write into the volume being
// backed up. Apply holds the resolved name to it and Generate a config built
// directly.
func checkRestoreName(name, sourcePVC string) error {
	if len(name) > restoreNameMax {
		return errors.Errorf("restore.name %q is %d characters, over the %d VolSync can derive the names of its staging claim, cache claim and snapshot from", name, len(name), restoreNameMax)
	}
	staging, cache := restoreClaimNames(name)
	for claim, what := range map[string]string{staging: "staging claim", cache: "cache claim"} {
		if claim == sourcePVC {
			return errors.Errorf("restore.name %q makes VolSync's %s %q, the claim sourcePVC names: VolSync adopts a claim of that name that has no controller owner and would write the restored data into the volume being backed up", name, what, claim)
		}
	}
	return nil
}

// checkRestoreCapacity refuses a capacity that is no size.
func checkRestoreCapacity(q resource.Quantity) error {
	if q.Sign() <= 0 {
		return errors.Errorf("restore.capacity must be positive, got %q", q.String())
	}
	return nil
}

// checkRestoreAsOf refuses a restoreAsOf that is no RFC 3339 date-time.
func checkRestoreAsOf(text string) error {
	if _, err := time.Parse(time.RFC3339, text); err != nil {
		return errors.Errorf("restore.restoreAsOf %q is not an RFC 3339 date-time: %w", text, err)
	}
	return nil
}

// checkRestoreModes refuses access modes the volume the data is received into
// cannot have: one that is none of the four, and ReadWriteOncePod beside another
// mode, which the API server refuses once VolSync copies the modes into the
// volume it provisions.
func checkRestoreModes(modes []corev1.PersistentVolumeAccessMode) error {
	for i, mode := range modes {
		if !slices.Contains(restoreAccessModes, mode) {
			return errors.Errorf("restore.accessModes[%d]: unsupported access mode %q; supported: %v", i, mode, restoreAccessModes)
		}
	}
	if len(modes) > 1 && slices.Contains(modes, corev1.ReadWriteOncePod) {
		return errors.New("restore.accessModes: ReadWriteOncePod must be the only mode")
	}
	return nil
}

// defaultRestoreAccessModes are the access modes of a restore that names none.
func defaultRestoreAccessModes() []corev1.PersistentVolumeAccessMode {
	return []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
}

const (
	// restoreDefaultTrigger is the manual trigger a restore runs once for.
	restoreDefaultTrigger = "restore-once"
	// restoreNameMax is the longest name a ReplicationDestination can have.
	// VolSync v0.16.0 derives the names of the objects it makes from it: the
	// staging claim volsync-<name>-dest, the cache claim volsync-dst-<name>-cache
	// and the snapshot <staging claim>-<YYYYMMDDHHMMSS>, which is the longest, 28
	// characters over the name, against a 253-character limit.
	restoreNameMax = 225
)

// parseRestoreAccessModes reads restore.accessModes: a non-empty list of the
// four access modes.
func parseRestoreAccessModes(v any) ([]corev1.PersistentVolumeAccessMode, error) {
	var items []any
	switch list := v.(type) {
	case []any:
		items = list
	case []string:
		for _, s := range list {
			items = append(items, s)
		}
	default:
		return nil, errors.Errorf("restore.accessModes must be a list of access modes, got %T", v)
	}
	if len(items) == 0 {
		return nil, errors.New("restore.accessModes must list at least one access mode, or be left out for ReadWriteOnce")
	}
	modes := make([]corev1.PersistentVolumeAccessMode, 0, len(items))
	for i, item := range items {
		text, _ := item.(string)
		mode := corev1.PersistentVolumeAccessMode(text)
		if !slices.Contains(restoreAccessModes, mode) {
			return nil, errors.Errorf("restore.accessModes[%d]: unsupported access mode %v; supported: %v", i, item, restoreAccessModes)
		}
		modes = append(modes, mode)
	}
	if err := checkRestoreModes(modes); err != nil {
		return nil, err
	}
	return modes, nil
}

// VolsyncRestore is the volsync trait's `restore`: the ReplicationDestination
// that fills a new volume from the restic repository the backup writes to.
type VolsyncRestore struct {
	// Name is the authored restore.name, "" when the author left it out.
	Name string
	// objectName is the ReplicationDestination's name as Apply resolved it.
	objectName              string
	Capacity                resource.Quantity
	AccessModes             []corev1.PersistentVolumeAccessMode
	StorageClassName        string
	VolumeSnapshotClassName string
	RestoreAsOf             string
	Previous                *int
	// Trigger is the manual trigger; "" (a config built directly) is written as
	// restoreDefaultTrigger, since an object with no trigger restores continuously.
	Trigger string
}

// VolsyncConfig implements stack.ApplicationConfig for volsync traits.
type VolsyncConfig struct {
	componentName string
	// Name is the authored `name`, "" when the author left it out.
	Name string
	// objectName is the ReplicationSource's name as Apply resolved it: Name,
	// else the naming hook's, else <sourcePVC>-backup shortened to fit. "" on
	// a config built directly (routingObjectNameOr).
	objectName              string
	SourcePVC               string
	Schedule                string
	Repository              string
	CopyMethod              string
	StorageClassName        string
	VolumeSnapshotClassName string
	PruneIntervalDays       int
	RetainDaily             int
	RetainWeekly            int
	RetainMonthly           int
	// Restore is the authored `restore`, nil when the trait writes the backup
	// alone.
	Restore *VolsyncRestore

	// BuiltinDefaultLog holds the values parseProperties filled
	// (oam.BuiltinDefaultReporter).
	oam.BuiltinDefaultLog
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *VolsyncConfig) ComponentName() string { return c.componentName }

// ApplyPolicy holds the restore's capacity, which sizes a volume the operator
// provisions, to the policy's storage maximum. A nil policy means no cap, and
// a trait with no restore has nothing to hold.
func (c *VolsyncConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if c.Restore == nil || p == nil || p.MaxStorageSize() == "" {
		return nil
	}
	maximum, err := resource.ParseQuantity(p.MaxStorageSize())
	if err != nil {
		return errors.Wrapf(err, "restore.capacity cannot be compared: the maximum storage size %q does not parse", p.MaxStorageSize())
	}
	if c.Restore.Capacity.Cmp(maximum) > 0 {
		return oam.NewPolicyRefusal(oam.RefusalStorageMaximum,
			fmt.Sprintf("restore.capacity %q exceeds enforced maximum %q", c.Restore.Capacity.String(), p.MaxStorageSize()))
	}
	return nil
}

// Generate creates a VolSync ReplicationSource resource, and the
// ReplicationDestination of `restore` after it when one is authored.
func (c *VolsyncConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	pruneInterval := int32(c.PruneIntervalDays) //nolint:gosec
	daily := int32(c.RetainDaily)               //nolint:gosec
	weekly := int32(c.RetainWeekly)             //nolint:gosec
	monthly := int32(c.RetainMonthly)           //nolint:gosec

	mover := &volsyncv1alpha1.ReplicationSourceResticSpec{
		Repository:        c.Repository,
		PruneIntervalDays: &pruneInterval,
		ReplicationSourceVolumeOptions: volsyncv1alpha1.ReplicationSourceVolumeOptions{
			CopyMethod: volsyncv1alpha1.CopyMethodType(c.CopyMethod),
		},
		Retain: &volsyncv1alpha1.ResticRetainPolicy{
			Daily:   &daily,
			Weekly:  &weekly,
			Monthly: &monthly,
		},
	}
	// StorageClassName applies to the copy volume (Snapshot + Clone); Direct writes
	// the source PVC and has no copy volume. VolumeSnapshotClassName only means
	// anything for Snapshot; Clone/Direct never snapshot. The guard is source-blind:
	// on Direct the class is dropped whether the engine filled it or the author
	// wrote it.
	if c.CopyMethod != "Direct" && c.StorageClassName != "" {
		sc := c.StorageClassName
		mover.StorageClassName = &sc
	}
	if c.CopyMethod == "Snapshot" && c.VolumeSnapshotClassName != "" {
		vsc := c.VolumeSnapshotClassName
		mover.VolumeSnapshotClassName = &vsc
	}

	schedule := c.Schedule
	rs := kurevol.CreateReplicationSource(routingObjectNameOr(c.objectName, app), app.Namespace)
	rs.Spec.SourcePVC = c.SourcePVC
	rs.Spec.Trigger = &volsyncv1alpha1.ReplicationSourceTriggerSpec{Schedule: &schedule}
	rs.Spec.Restic = mover

	obj := client.Object(rs)
	objs := []*client.Object{&obj}
	if c.Restore != nil {
		dest, err := c.generateDestination(app)
		if err != nil {
			return nil, err
		}
		rd := client.Object(dest)
		objs = append(objs, &rd)
	}
	return objs, nil
}

// generateDestination builds the ReplicationDestination of `restore`: a restic
// restore from the repository the ReplicationSource writes to, run once for
// each value of the manual trigger, always as a Snapshot: VolSync's volume
// populator fills a claim only from a VolumeSnapshot. It names no
// destinationPVC, so it writes into no claim of the document: a new claim is
// filled from it through its dataSourceRef. (VolSync's own staging claim,
// volsync-<name>-dest, is a name Apply claims.)
//
// Generate is exported and a config built directly is not parsed, so what
// parseRestore and Apply guarantee is held here: the name Apply resolves, else
// the restore's own, else <sourcePVC>-restore (never the application's), an
// offset VolSync's int32 field can hold, a positive capacity, access modes the
// API server accepts (none default to ReadWriteOnce, as VolSync refuses a
// staging claim with none) and an RFC 3339 restoreAsOf.
func (c *VolsyncConfig) generateDestination(app *stack.Application) (*volsyncv1alpha1.ReplicationDestination, error) {
	r := c.Restore
	name, err := c.destinationName()
	if err != nil {
		return nil, err
	}
	if r.Previous != nil {
		if err := checkRestorePrevious(*r.Previous); err != nil {
			return nil, err
		}
	}
	if err := checkRestoreCapacity(r.Capacity); err != nil {
		return nil, err
	}
	if r.RestoreAsOf != "" {
		if err := checkRestoreAsOf(r.RestoreAsOf); err != nil {
			return nil, err
		}
	}
	capacity := r.Capacity.DeepCopy()
	modes := slices.Clone(r.AccessModes)
	if len(modes) == 0 {
		modes = defaultRestoreAccessModes()
	}
	if err := checkRestoreModes(modes); err != nil {
		return nil, err
	}
	mover := &volsyncv1alpha1.ReplicationDestinationResticSpec{
		Repository: c.Repository,
		ReplicationDestinationVolumeOptions: volsyncv1alpha1.ReplicationDestinationVolumeOptions{
			CopyMethod:  volsyncv1alpha1.CopyMethodSnapshot,
			Capacity:    &capacity,
			AccessModes: modes,
		},
	}
	// Each class defaults to the trait's, authored or from the profile's classes.
	if sc := cmp.Or(r.StorageClassName, c.StorageClassName); sc != "" {
		mover.StorageClassName = &sc
	}
	if vsc := cmp.Or(r.VolumeSnapshotClassName, c.VolumeSnapshotClassName); vsc != "" {
		mover.VolumeSnapshotClassName = &vsc
	}
	if r.RestoreAsOf != "" {
		asOf := r.RestoreAsOf
		mover.RestoreAsOf = &asOf
	}
	if r.Previous != nil {
		previous := int32(*r.Previous) //nolint:gosec // bounded by checkRestorePrevious above
		mover.Previous = &previous
	}

	rd := kurevol.CreateReplicationDestination(name, app.Namespace)
	rd.Spec.Trigger = &volsyncv1alpha1.ReplicationDestinationTriggerSpec{Manual: cmp.Or(r.Trigger, restoreDefaultTrigger)}
	rd.Spec.Restic = mover
	return rd, nil
}

// destinationName is the ReplicationDestination's name: the one Apply resolved
// and checked, else, for a config built directly, the restore's Name or
// <sourcePVC>-restore shortened to fit, held to the same checks.
func (c *VolsyncConfig) destinationName() (string, error) {
	r := c.Restore
	if r.objectName != "" {
		return r.objectName, nil
	}
	// The computed name is checked as the restore's own is: a sourcePVC that
	// cannot be part of a name makes one the API server refuses.
	name := cmp.Or(r.Name, oam.ShortenNameWithSuffix(c.SourcePVC, "-restore", restoreNameMax))
	if err := checkAuthoredObjectName("restore.name", "the ReplicationDestination", name); err != nil {
		return "", err
	}
	if err := checkRestoreName(name, c.SourcePVC); err != nil {
		return "", err
	}
	return name, nil
}
