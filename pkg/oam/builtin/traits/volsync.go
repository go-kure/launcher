package traits

import (
	"cmp"
	"fmt"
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

// ValidateAndApplyDefaults accepts the volsync class-default rendering keys
// (storageClassName, volumeSnapshotClassName) and rejects any other key.
func (h *VolSyncHandler) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	if _, err := builtin.DecodeStrict[builtin.VolSyncRendering](rendering); err != nil {
		return nil, errors.Wrap(err, "volsync rendering")
	}
	return rendering, nil
}

// PropertySchema declares the volsync trait's user-facing properties.
func (h *VolSyncHandler) PropertySchema() map[string]oam.PropertySchema {
	schema := map[string]oam.PropertySchema{
		"name":                    {Type: oam.PropertyTypeString, Description: "Name of the ReplicationSource, used as written or refused; defaults to <sourcePVC>-backup."},
		"sourcePVC":               {Type: oam.PropertyTypeString, Required: true, Description: "Name of the PersistentVolumeClaim to back up."},
		"schedule":                {Type: oam.PropertyTypeString, Required: true, Description: "Cron schedule controlling when backups run."},
		"repository":              {Type: oam.PropertyTypeString, Description: "Name of the Secret holding restic repository credentials (defaults to <component>-volsync-secret)."},
		"copyMethod":              {Type: oam.PropertyTypeString, Default: "Snapshot", Enum: []any{"Snapshot", "Direct", "Clone"}, Description: "How the source volume is captured for backup (Snapshot, Direct, or Clone)."},
		"storageClassName":        {Type: oam.PropertyTypeString, Description: "StorageClass used for the point-in-time copy of the source volume."},
		"volumeSnapshotClassName": {Type: oam.PropertyTypeString, Description: "VolumeSnapshotClass used when copyMethod is Snapshot."},
		"pruneIntervalDays":       {Type: oam.PropertyTypeInteger, Default: 14, Description: "How often, in days, restic prunes the backup repository."},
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
			Description: "Also write a ReplicationDestination that restores from the restic repository the backup writes to, " +
				"reading the same repository Secret. It fills no existing claim: a new claim is filled from it through its dataSourceRef " +
				"(apiGroup volsync.backube, kind ReplicationDestination, name <sourcePVC>-restore unless restore.name says otherwise).",
			Properties: map[string]oam.PropertySchema{
				"name":                    {Type: oam.PropertyTypeString, Description: "Name of the ReplicationDestination, used as written or refused; defaults to <sourcePVC>-restore."},
				"capacity":                {Type: oam.PropertyTypeString, Required: true, Description: "Size of the volume the data is received into, a positive quantity such as 10Gi."},
				"accessModes":             {Type: oam.PropertyTypeArray, Default: []any{"ReadWriteOnce"}, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Enum: []any{"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany", "ReadWriteOncePod"}, Description: "One access mode."}, Description: "Access modes of the volume the data is received into."},
				"copyMethod":              {Type: oam.PropertyTypeString, Default: "Snapshot", Enum: []any{"Snapshot", "Direct"}, Description: "How the restored image is kept: Snapshot (a VolumeSnapshot a claim can be filled from) or Direct."},
				"storageClassName":        {Type: oam.PropertyTypeString, Description: "StorageClass of the volume the data is received into; defaults to the backup's."},
				"volumeSnapshotClassName": {Type: oam.PropertyTypeString, Description: "VolumeSnapshotClass used when copyMethod is Snapshot; defaults to the backup's."},
				"restoreAsOf":             {Type: oam.PropertyTypeString, Description: "Restore the backup most recent as of this RFC 3339 date-time."},
				"previous":                {Type: oam.PropertyTypeInteger, Description: "Number of backups to skip, newest first, before the one restored."},
				"trigger":                 {Type: oam.PropertyTypeString, Default: "restore-once", Description: "Value of the manual trigger: a restore runs once for each new value."},
			},
		},
	}
	// The restore's capacity sizes a volume the operator provisions.
	return oam.DeclareBounds(schema, map[string][]oam.RefusalClass{"restore.capacity": {oam.RefusalStorageMaximum}})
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
	// The ReplicationDestination's name is its own role: the default is the
	// name a claim's dataSourceRef writes, so it is a function of sourcePVC
	// alone, shortened as the backup's is.
	if r := config.Restore; r != nil {
		restoreDef := oam.ShortenNameWithSuffix(config.SourcePVC, "-restore", oam.ShortenLimitSubdomain)
		if r.objectName, defaulted, err = resolveObjectName(trait, oam.NameRoleVolSyncReplicationDestination, replicationDestinationKind, app.Namespace, "restore.name", r.Name, restoreDef); err != nil {
			return err
		}
		if defaulted {
			reportFill(&config.BuiltinDefaultLog, "volsync", "restore.name")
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

	if raw, ok := props["restore"]; ok && raw != nil {
		restore, err := parseRestore(raw, &config.BuiltinDefaultLog)
		if err != nil {
			return nil, err
		}
		config.Restore = restore
	}

	return config, nil
}

// restoreAccessModes are the access modes a volume the data is received into
// may ask for.
var restoreAccessModes = []corev1.PersistentVolumeAccessMode{
	corev1.ReadWriteOnce, corev1.ReadOnlyMany, corev1.ReadWriteMany, corev1.ReadWriteOncePod,
}

// parseRestore reads the volsync trait's `restore` object. Every refusal names
// the property it is about, as restore.<key>.
func parseRestore(raw any, log *oam.BuiltinDefaultLog) (*VolsyncRestore, error) {
	props, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.Errorf("restore: must be an object, got %T", raw)
	}
	r := &VolsyncRestore{CopyMethod: "Snapshot", AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Trigger: "restore-once"}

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
	quantity, err := resource.ParseQuantity(text)
	if err != nil {
		return nil, errors.Errorf("restore.capacity %q is not a quantity: %w", text, err)
	}
	if quantity.Sign() <= 0 {
		return nil, errors.Errorf("restore.capacity must be positive, got %q", text)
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

	if cm, ok := props["copyMethod"].(string); ok && cm != "" {
		if cm != "Snapshot" && cm != "Direct" {
			return nil, errors.Errorf("unsupported restore.copyMethod %q; supported: Snapshot, Direct", cm)
		}
		r.CopyMethod = cm
	} else {
		reportFill(log, "volsync", "restore.copyMethod")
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
		if _, err := time.Parse(time.RFC3339, text); err != nil {
			return nil, errors.Errorf("restore.restoreAsOf %q is not an RFC 3339 date-time: %w", text, err)
		}
		r.RestoreAsOf = text
	}

	if v, ok := props["previous"]; ok {
		n, err := coerceInt(v)
		if err != nil {
			return nil, errors.Errorf("'restore.previous': %w", err)
		}
		if n < 0 || n > math.MaxInt32 {
			return nil, errors.Errorf("'restore.previous' must be between 0 and %d", math.MaxInt32)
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
	// VolSync copies the modes into the volume it provisions, and the API
	// server refuses ReadWriteOncePod beside another mode.
	if len(modes) > 1 && slices.Contains(modes, corev1.ReadWriteOncePod) {
		return nil, errors.New("restore.accessModes: ReadWriteOncePod must be the only mode")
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
	CopyMethod              string
	StorageClassName        string
	VolumeSnapshotClassName string
	RestoreAsOf             string
	Previous                *int
	Trigger                 string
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
func (c *VolsyncConfig) ApplyPolicy(p oam.Policy) error {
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
	// on Direct the class is dropped whether it was rendered or authored inline,
	// because the capability merge precedes this handler and cannot tell them apart.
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
		rd := client.Object(c.generateDestination(app))
		objs = append(objs, &rd)
	}
	return objs, nil
}

// generateDestination builds the ReplicationDestination of `restore`: a restic
// restore from the repository the ReplicationSource writes to, run once for
// each value of the manual trigger. It never names a destinationPVC, so no
// existing claim is written to: a new claim is filled from it through its
// dataSourceRef.
func (c *VolsyncConfig) generateDestination(app *stack.Application) *volsyncv1alpha1.ReplicationDestination {
	r := c.Restore
	capacity := r.Capacity.DeepCopy()
	mover := &volsyncv1alpha1.ReplicationDestinationResticSpec{
		Repository: c.Repository,
		ReplicationDestinationVolumeOptions: volsyncv1alpha1.ReplicationDestinationVolumeOptions{
			CopyMethod:  volsyncv1alpha1.CopyMethodType(r.CopyMethod),
			Capacity:    &capacity,
			AccessModes: slices.Clone(r.AccessModes),
		},
	}
	// The storage class is the class of the volume the data is received into,
	// so it applies to Direct too; only the snapshot class needs a snapshot.
	// Each defaults to the backup's, authored or rendered.
	if sc := cmp.Or(r.StorageClassName, c.StorageClassName); sc != "" {
		mover.StorageClassName = &sc
	}
	if vsc := cmp.Or(r.VolumeSnapshotClassName, c.VolumeSnapshotClassName); r.CopyMethod == "Snapshot" && vsc != "" {
		mover.VolumeSnapshotClassName = &vsc
	}
	if r.RestoreAsOf != "" {
		asOf := r.RestoreAsOf
		mover.RestoreAsOf = &asOf
	}
	if r.Previous != nil {
		previous := int32(*r.Previous) //nolint:gosec // bounded by parseRestore
		mover.Previous = &previous
	}

	rd := kurevol.CreateReplicationDestination(routingObjectNameOr(r.objectName, app), app.Namespace)
	rd.Spec.Trigger = &volsyncv1alpha1.ReplicationDestinationTriggerSpec{Manual: r.Trigger}
	rd.Spec.Restic = mover
	return rd
}
