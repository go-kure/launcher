package components_test

import (
	"maps"
	"strings"
	"testing"

	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The kind components of the mariadb-operator API (go-kure/launcher#1819). The
// bounds of the five kinds are tested row by row in the registry package
// (bounded_by_test.go, mariadb_bounds_test.go); this file holds what those rows
// do not show: the defaults a kind writes, the refusals of the image rules and
// of a value the object would not carry.

// mariadbJob returns the properties of a job kind that build.
func mariadbJob(extra map[string]any) map[string]any {
	props := map[string]any{"mariaDbRef": map[string]any{"name": "db"}, "backupRef": map[string]any{"name": "backup"}}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

// TestMariadbRestore_WritesWaitForItDefault: the operator's reference type
// encodes waitForIt whatever it holds and the CRD defaults it to true, so the
// kind writes true for a reference that leaves it out, as the API server would.
func TestMariadbRestore_WritesWaitForItDefault(t *testing.T) {
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(nil), ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	restore := restoreOf(t, objs)
	if !restore.Spec.MariaDBRef.WaitForIt {
		t.Errorf("waitForIt = false, want the API's default true")
	}
	objs, err = pvTransform("mariadb-restore", &components.MariadbRestoreHandler{},
		mariadbJob(map[string]any{"mariaDbRef": map[string]any{"name": "db", "waitForIt": true}}), ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform with waitForIt true: %v", err)
	}
	if !restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("an authored waitForIt: true is not carried")
	}
}

// TestMariadbRestore_NullWaitForItIsAbsent: a null is absence at every depth, so
// it takes the default as a left-out field does.
func TestMariadbRestore_NullWaitForItIsAbsent(t *testing.T) {
	ref := map[string]any{"name": "db", "waitForIt": nil}
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(map[string]any{"mariaDbRef": ref}), ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if !restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("a null waitForIt was written as false, want the API's default true")
	}
	if v, kept := ref["waitForIt"]; !kept || v != nil {
		t.Errorf("the caller's document was changed: %v", ref)
	}
}

// TestMariadb_EmptyContainerImageRefused: a listed container runs the image it
// names and the operator chooses none, so an authored empty image is refused,
// with or without a policy, though the key is there.
func TestMariadb_EmptyContainerImageRefused(t *testing.T) {
	for _, list := range []string{"initContainers", "sidecarContainers"} {
		props := map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": "registry.example/team/mariadb:11.8.5",
			list: []any{map[string]any{"name": "extra", "image": ""}}}
		for name, policy := range map[string]oam.EnvironmentPolicy{"strict": ptStrictPolicy(), "none": &stubPolicy{}} {
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, policy)
			if err == nil || !strings.Contains(err.Error(), list+"[0].image: required") {
				t.Errorf("%s under the %s policy: an empty image gave %v, want a refusal that names it", list, name, err)
			}
		}
	}
}

// TestMariadb_ZeroTheOperatorDefaultsIsRefused: the operator's types omit a zero
// replica count and a zero backoff limit, and the operator then applies its
// default (1 replica, 5 attempts), so an authored zero cannot be carried and is
// refused, naming the default.
func TestMariadb_ZeroTheOperatorDefaultsIsRefused(t *testing.T) {
	jobs := map[string]struct {
		handler oam.ComponentHandler
		props   map[string]any
	}{
		"mariadb-backup": {&components.MariadbBackupHandler{}, map[string]any{"mariaDbRef": map[string]any{"name": "db"},
			"storage": map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}}}},
		"mariadb-physicalbackup": {&components.MariadbPhysicalBackupHandler{}, map[string]any{"mariaDbRef": map[string]any{"name": "db"},
			"storage": map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}}}},
		"mariadb-restore": {&components.MariadbRestoreHandler{}, map[string]any{"mariaDbRef": map[string]any{"name": "db"},
			"backupRef": map[string]any{"name": "backup"}}},
		"mariadb-sqljob": {&components.MariadbSqlJobHandler{}, map[string]any{"mariaDbRef": map[string]any{"name": "db"}, "username": "app",
			"passwordSecretKeyRef": map[string]any{"name": "creds", "key": "password"}, "sql": "SELECT 1"}},
	}
	for typ, job := range jobs {
		t.Run(typ+" backoffLimit", func(t *testing.T) {
			props := maps.Clone(job.props)
			props["backoffLimit"] = 0
			_, err := pvTransform(typ, job.handler, props, ptStrictPolicy())
			if err == nil || !strings.Contains(err.Error(), "backoffLimit") || !strings.Contains(err.Error(), "default 5") {
				t.Fatalf("an authored backoffLimit 0 gave %v, want a refusal that names the field and the default 5", err)
			}
			props["backoffLimit"] = 1
			if _, err := pvTransform(typ, job.handler, props, ptStrictPolicy()); err != nil {
				t.Fatalf("backoffLimit 1: %v", err)
			}
		})
	}
	t.Run("mariadb replicas", func(t *testing.T) {
		props := map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": "registry.example/team/mariadb:11.8.5", "replicas": 0}
		_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy())
		if err == nil || !strings.Contains(err.Error(), "replicas") || !strings.Contains(err.Error(), "default 1") {
			t.Fatalf("an authored replicas 0 gave %v, want a refusal that names the field and the default 1", err)
		}
	})
	t.Run("a PhysicalBackup of volume snapshots", func(t *testing.T) {
		// The operator skips the rest of its defaults for snapshot storage, so a
		// zero backoffLimit changes nothing there.
		props := map[string]any{"mariaDbRef": map[string]any{"name": "db"}, "backoffLimit": 0,
			"storage": map[string]any{"volumeSnapshot": map[string]any{"volumeSnapshotClassName": "csi"}}}
		if _, err := pvTransform("mariadb-physicalbackup", &components.MariadbPhysicalBackupHandler{}, props, ptStrictPolicy()); err != nil {
			t.Fatalf("a zero backoffLimit with snapshot storage: %v", err)
		}
	})
}

// TestMariadbRestore_WaitForItInputShapes: the default is applied to the JSON
// the strict decode reads, so a typed string map takes it, a typed nil map is
// the decode's to refuse and does not panic, and two spellings of the field
// stay for the decode to refuse.
func TestMariadbRestore_WaitForItInputShapes(t *testing.T) {
	build := func(ref any) (*mdbv1.Restore, error) {
		objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(map[string]any{"mariaDbRef": ref}), ptStrictPolicy())
		if err != nil {
			return nil, err
		}
		return restoreOf(t, objs), nil
	}
	restore, err := build(map[string]string{"name": "db"})
	if err != nil || !restore.Spec.MariaDBRef.WaitForIt {
		t.Errorf("a map[string]string reference: err %v, want the default true", err)
	}
	if _, err := build(map[string]any(nil)); err == nil || !strings.Contains(err.Error(), "mariaDbRef") {
		t.Errorf("a typed nil reference gave %v, want the decode's refusal that names mariaDbRef", err)
	}
	// Two spellings that hold values are the decode's to refuse. Two that hold
	// nulls are absence twice, which the decode does not refuse for any kind.
	if _, err := build(map[string]any{"name": "db", "waitForIt": true, "WaitForIt": false}); err == nil {
		t.Errorf("two spellings of waitForIt with values built, want the decode's refusal")
	}
	restore, err = build(map[string]any{"name": "db", "waitForIt": nil, "WaitForIt": nil})
	if err != nil || !restore.Spec.MariaDBRef.WaitForIt {
		t.Errorf("two null spellings: err %v, want the default true, as one null takes it", err)
	}
	if _, err := build(map[string]any{"name": "db", "waitForIt": nil}); err != nil {
		t.Errorf("one null spelling: %v", err)
	}
	// A null alias of the reference itself is absence, as the decode reads it.
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, map[string]any{
		"mariaDbRef": map[string]any{"name": "db"}, "MariaDbRef": nil, "backupRef": map[string]any{"name": "backup"}}, ptStrictPolicy())
	if err != nil || !restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("a reference with a null alias: err %v, want the default true", err)
	}
}

// TestMariadb_OmittedReplicasAreHeldAsTheDefault: a document that leaves
// replicas out gets the operator's default of 1, which the replica maximum
// must see, a maximum of 0 included.
func TestMariadb_OmittedReplicasAreHeldAsTheDefault(t *testing.T) {
	props := map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": "registry.example/team/mariadb:11.8.5"}
	zero := int32(0)
	_, err := pvTransform("mariadb", &components.MariadbHandler{}, props,
		&stubPolicy{allowedRegistries: []string{"registry.example"}, maxReplicas: &zero})
	if err == nil || !strings.Contains(err.Error(), "replicas") {
		t.Fatalf("omitted replicas under a maximum of 0 gave %v, want a refusal of the default 1", err)
	}
	if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy()); err != nil {
		t.Fatalf("omitted replicas under a maximum of 3: %v", err)
	}
}

// TestMariadb_AutoUpdateDataPlaneUnderADigestPolicy: with updateStrategy
// autoUpdateDataPlane true the operator rewrites the agent and init container
// images of an enabled Galera or replication to the tag or digest of its own
// configured image (docker.SetTagOrDigest, operator 26.10.2), so a digest the
// document pins can come out as a tag, which a policy that requires digests
// must not let through. The refusal names both fields and is raised only at the
// digest level, for an enabled section with the flag set.
func TestMariadb_AutoUpdateDataPlaneUnderADigestPolicy(t *testing.T) {
	const pinned = "registry.example/team/mariadb@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	section := func(name string, enabled bool) map[string]any {
		return map[string]any{name: map[string]any{"enabled": enabled,
			"agent":         map[string]any{"image": pinned},
			"initContainer": map[string]any{"image": pinned}}}
	}
	build := func(name string, enabled bool, auto any, level oam.ImageReferenceLevel) error {
		props := map[string]any{"image": pinned, "storage": map[string]any{"size": "1Gi"}}
		for k, v := range section(name, enabled) {
			props[k] = v
		}
		if auto != nil {
			props["updateStrategy"] = map[string]any{"autoUpdateDataPlane": auto}
		}
		_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ilPolicy{&oam.NoopPolicy{}, level})
		return err
	}
	for _, name := range []string{"galera", "replication"} {
		t.Run(name, func(t *testing.T) {
			err := build(name, true, true, oam.ImageLevelDigest)
			if err == nil || !strings.Contains(err.Error(), "autoUpdateDataPlane") || !strings.Contains(err.Error(), name+".enabled") {
				t.Fatalf("an enabled %s with autoUpdateDataPlane under a digest policy gave %v, want a refusal naming both fields", name, err)
			}
			for what, err := range map[string]error{
				"the flag left out":       build(name, true, nil, oam.ImageLevelDigest),
				"the flag false":          build(name, true, false, oam.ImageLevelDigest),
				"the section not enabled": build(name, false, true, oam.ImageLevelDigest),
				"a tagged-level policy":   build(name, true, true, oam.ImageLevelTagged),
			} {
				if err != nil {
					t.Errorf("%s: %v, want it to build", what, err)
				}
			}
		})
	}
}

// mdbDeepCopy copies the maps and lists of a properties tree at every depth, so
// a case that writes into its props leaves the table's own maps as they were.
func mdbDeepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = mdbDeepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = mdbDeepCopy(e)
		}
		return out
	}
	return v
}

// mdbSetPath sets the dotted path in props, making each map on the way.
func mdbSetPath(props map[string]any, path string, value any) {
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := props[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			props[p] = next
		}
		props = next
	}
	props[parts[len(parts)-1]] = value
}

// TestMariadb_EmptyAndZeroDefaultsOfTheWholeClass: every other scalar the
// operator or the CRD fills over an empty or zero value. The operator's types
// omit an empty string, and a zero duration is read by its SetDefaults as unset,
// so an authored "" or 0s cannot be carried and is refused, naming the default;
// a value that is not empty builds, and a field of a section that is not enabled
// (or of a PhysicalBackup of volume snapshots, where the operator skips its
// defaults) is left alone.
func TestMariadb_EmptyAndZeroDefaultsOfTheWholeClass(t *testing.T) {
	const img = "registry.example/team/mariadb:11.8.5"
	db := map[string]any{"name": "db"}
	volume := map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}}
	galera := map[string]any{"enabled": true, "agent": map[string]any{"image": img}, "initContainer": map[string]any{"image": img}}
	replication := map[string]any{"enabled": true, "agent": map[string]any{"image": img}, "initContainer": map[string]any{"image": img}}
	instance := func(extra map[string]any) map[string]any {
		p := map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": img}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	job := func(extra map[string]any) map[string]any {
		p := map[string]any{"mariaDbRef": db, "storage": volume}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	cases := []struct {
		name, typ    string
		props        map[string]any
		path, def    string
		empty, valid any
	}{
		{"galera sst", "mariadb", instance(map[string]any{"galera": maps.Clone(galera)}), "galera.sst", "mariabackup", "", "rsync"},
		{"galera galeraLibPath", "mariadb", instance(map[string]any{"galera": maps.Clone(galera)}), "galera.galeraLibPath", "library path", "", "/usr/lib/libgalera.so"},
		{"galera basicAuth username", "mariadb", instance(map[string]any{"galera": maps.Clone(galera)}), "galera.agent.basicAuth", "mariadb-operator", "", "agent"},
		{"replication basicAuth username", "mariadb", instance(map[string]any{"replication": maps.Clone(replication)}), "replication.agent.basicAuth", "mariadb-operator", "", "agent"},
		{"metrics username", "mariadb", instance(map[string]any{"metrics": map[string]any{"enabled": true, "exporter": map[string]any{"image": img}}}), "metrics.username", "metrics user", "", "exporter"},
		{"service type", "mariadb", instance(nil), "service.type", "ClusterIP", "", "ClusterIP"},
		{"primaryService type", "mariadb", instance(nil), "primaryService.type", "ClusterIP", "", "ClusterIP"},
		{"secondaryService type", "mariadb", instance(nil), "secondaryService.type", "ClusterIP", "", "ClusterIP"},
		{"updateStrategy type", "mariadb", instance(nil), "updateStrategy.type", "ReplicasFirstPrimaryLast", "", "OnDelete"},
		{"backup restartPolicy", "mariadb-backup", job(nil), "restartPolicy", "OnFailure", "", "Never"},
		{"backup logLevel", "mariadb-backup", job(nil), "logLevel", "info", "", "debug"},
		{"backup compression", "mariadb-backup", job(nil), "compression", "none", "", "gzip"},
		{"backup maxRetention", "mariadb-backup", job(nil), "maxRetention", "30 days", "0s", "24h"},
		{"physicalbackup compression", "mariadb-physicalbackup", job(nil), "compression", "none", "", "gzip"},
		{"physicalbackup maxRetention", "mariadb-physicalbackup", job(nil), "maxRetention", "30 days", "0s", "24h"},
		{"restore logLevel", "mariadb-restore", map[string]any{"mariaDbRef": db, "backupRef": map[string]any{"name": "b"}}, "logLevel", "info", "", "debug"},
		{"restore restartPolicy", "mariadb-restore", map[string]any{"mariaDbRef": db, "backupRef": map[string]any{"name": "b"}}, "restartPolicy", "OnFailure", "", "Never"},
		{"sqljob restartPolicy", "mariadb-sqljob", map[string]any{"mariaDbRef": db, "username": "app", "sql": "SELECT 1",
			"passwordSecretKeyRef": map[string]any{"name": "creds", "key": "password"}}, "restartPolicy", "OnFailure", "", "Never"},
	}
	handlers := map[string]oam.ComponentHandler{
		"mariadb": &components.MariadbHandler{}, "mariadb-backup": &components.MariadbBackupHandler{},
		"mariadb-physicalbackup": &components.MariadbPhysicalBackupHandler{}, "mariadb-restore": &components.MariadbRestoreHandler{},
		"mariadb-sqljob": &components.MariadbSqlJobHandler{},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			build := func(value any) error {
				props := mdbDeepCopy(c.props).(map[string]any)
				if c.path == "galera.agent.basicAuth" || c.path == "replication.agent.basicAuth" {
					section := strings.SplitN(c.path, ".", 2)[0]
					mdbSetPath(props, section+".agent.basicAuth.enabled", true)
					mdbSetPath(props, section+".agent.basicAuth.username", value)
					mdbSetPath(props, section+".agent.basicAuth.passwordSecretKeyRef", map[string]any{"name": "s", "key": "k"})
				} else {
					mdbSetPath(props, c.path, value)
				}
				_, err := pvTransform(c.typ, handlers[c.typ], props, ptStrictPolicy())
				return err
			}
			leaf := c.path[strings.LastIndex(c.path, ".")+1:]
			if c.path == "galera.agent.basicAuth" || c.path == "replication.agent.basicAuth" {
				leaf = "username"
			}
			if err := build(c.empty); err == nil || !strings.Contains(err.Error(), leaf) || !strings.Contains(err.Error(), c.def) {
				t.Fatalf("an authored empty %s gave %v, want a refusal naming the field and %q", c.path, err, c.def)
			}
			if err := build(c.valid); err != nil {
				t.Fatalf("%s %v: %v, want it to build", c.path, c.valid, err)
			}
		})
	}
	t.Run("a PhysicalBackup of volume snapshots keeps its compression and retention", func(t *testing.T) {
		props := map[string]any{"mariaDbRef": db, "compression": "",
			"storage": map[string]any{"volumeSnapshot": map[string]any{"volumeSnapshotClassName": "csi"}}}
		if _, err := pvTransform("mariadb-physicalbackup", &components.MariadbPhysicalBackupHandler{}, props, ptStrictPolicy()); err != nil {
			t.Fatalf("an empty compression with volume snapshots: %v, want it to build: the operator skips that default", err)
		}
	})
	t.Run("empty images, with no registry allowlist to refuse them first", func(t *testing.T) {
		const named = "registry.example/team/mariadb:11.8.5"
		for path, extra := range map[string]map[string]any{
			"image":                           nil,
			"metrics.exporter.image":          {"metrics": map[string]any{"enabled": true}},
			"galera.agent.image":              {"galera": map[string]any{"enabled": true, "initContainer": map[string]any{"image": named}}},
			"galera.initContainer.image":      {"galera": map[string]any{"enabled": true, "agent": map[string]any{"image": named}}},
			"replication.agent.image":         {"replication": map[string]any{"enabled": true, "initContainer": map[string]any{"image": named}}},
			"replication.initContainer.image": {"replication": map[string]any{"enabled": true, "agent": map[string]any{"image": named}}},
		} {
			props := instance(extra)
			mdbSetPath(props, path, "")
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, &stubPolicy{})
			if err == nil || !strings.Contains(err.Error(), "image") || !strings.Contains(err.Error(), "configured with") {
				t.Errorf("an authored empty %s gave %v, want a refusal naming the field and the operator's image", path, err)
			}
		}
	})
	t.Run("a section spelled twice, one of them null, is still checked", func(t *testing.T) {
		// The strict decode finds no pair among nulls, so the document builds; the
		// check for an empty init container image reads the spelling that holds a
		// value, whatever the order the map is walked in.
		for i := range 100 {
			props := instance(nil)
			props["galera"] = nil
			props["Galera"] = map[string]any{"enabled": true, "agent": map[string]any{"image": img},
				"initContainer": map[string]any{"image": ""}}
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, &stubPolicy{})
			if err == nil || !strings.Contains(err.Error(), "initContainer.image") {
				t.Fatalf("run %d: galera null beside Galera with an empty init container image gave %v, want a refusal", i, err)
			}
		}
	})
	t.Run("a bootstrap from a point in time recovery derives no content type", func(t *testing.T) {
		bootstrap := func(contentType any) map[string]any {
			return map[string]any{"pointInTimeRecoveryRef": map[string]any{"name": "recovery"}, "backupContentType": contentType}
		}
		props := instance(map[string]any{"bootstrapFrom": bootstrap("")})
		if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy()); err != nil {
			t.Fatalf("an empty backupContentType beside pointInTimeRecoveryRef: %v, want it to build: the operator returns before deriving it", err)
		}
		props = instance(map[string]any{"bootstrapFrom": map[string]any{"backupRef": map[string]any{"name": "b"}, "backupContentType": ""}})
		if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy()); err == nil || !strings.Contains(err.Error(), "backupContentType") {
			t.Fatalf("an empty backupContentType beside backupRef gave %v, want a refusal", err)
		}
	})
	t.Run("sections that are not enabled", func(t *testing.T) {
		props := instance(map[string]any{
			"galera":  map[string]any{"enabled": false, "sst": "", "galeraLibPath": ""},
			"metrics": map[string]any{"enabled": false, "username": ""}})
		if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy()); err != nil {
			t.Fatalf("empty strings in sections that are not enabled: %v, want it to build", err)
		}
	})
}

// TestMariadbJobs_ReportTheWaitForItFill: the parse-time fill of
// mariaDbRef.waitForIt is a value launcher supplied, so the config reports it
// as a built-in default (oam.BuiltinDefaultReporter) and TransformWithProvenance
// can name its source; a value the author wrote, false included, or a document
// that leaves no fill to make, is reported by nobody.
func TestMariadbJobs_ReportTheWaitForItFill(t *testing.T) {
	jobs := map[string]oam.ComponentHandler{
		"mariadb-backup":         &components.MariadbBackupHandler{},
		"mariadb-physicalbackup": &components.MariadbPhysicalBackupHandler{},
		"mariadb-restore":        &components.MariadbRestoreHandler{},
		"mariadb-sqljob":         &components.MariadbSqlJobHandler{},
	}
	props := map[string]map[string]any{
		"mariadb-backup":         {"storage": map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}}},
		"mariadb-physicalbackup": {"storage": map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}}},
		"mariadb-restore":        {"backupRef": map[string]any{"name": "backup"}},
		"mariadb-sqljob": {"username": "app", "sql": "SELECT 1",
			"passwordSecretKeyRef": map[string]any{"name": "creds", "key": "password"}},
	}
	for typ, h := range jobs {
		t.Run(typ, func(t *testing.T) {
			report := func(ref map[string]any) map[string]string {
				p := maps.Clone(props[typ])
				p["mariaDbRef"] = ref
				cfg, err := h.ToApplicationConfig(&oam.Component{Name: "j", Type: typ, Properties: p}, "demo")
				if err != nil {
					t.Fatalf("ToApplicationConfig: %v", err)
				}
				return reportedBuiltin(cfg)
			}
			want := map[string]string{"mariaDbRef.waitForIt": typ + ".mariaDbRef.waitForIt"}
			if got := report(map[string]any{"name": "db"}); !maps.Equal(got, want) {
				t.Errorf("a reference without waitForIt reported %v, want %v", got, want)
			}
			if got := report(map[string]any{"name": "db", "waitForIt": nil}); !maps.Equal(got, want) {
				t.Errorf("a null waitForIt reported %v, want %v", got, want)
			}
			for _, v := range []bool{true, false} {
				if got := report(map[string]any{"name": "db", "waitForIt": v}); len(got) != 0 {
					t.Errorf("an authored waitForIt %v reported %v, want nothing", v, got)
				}
			}
		})
	}
}

// TestMariadb_ZeroPortOfAnEnabledSectionIsRefused: the operator fills the port of
// the metrics exporter (9104) and the port and probePort of the Galera and
// replication agents (5555, 5566) when its section is enabled and the field is
// zero, and the type omits a zero, so an authored 0 there cannot be carried. It
// is refused only where the section is enabled; a section that is not enabled
// gets no defaults, so a zero there changes nothing.
func TestMariadb_ZeroPortOfAnEnabledSectionIsRefused(t *testing.T) {
	const img = "registry.example/team/mariadb:11.8.5"
	cases := []struct {
		name, field, def string
		set              func(props map[string]any, enabled bool)
	}{
		{"exporter", "metrics.exporter.port", "9104", func(p map[string]any, on bool) {
			p["metrics"] = map[string]any{"enabled": on, "exporter": map[string]any{"image": img, "port": 0}}
		}},
		{"galera agent port", "galera.agent.port", "5555", func(p map[string]any, on bool) {
			p["galera"] = map[string]any{"enabled": on, "agent": map[string]any{"image": img, "port": 0}, "initContainer": map[string]any{"image": img}}
		}},
		{"galera agent probePort", "galera.agent.probePort", "5566", func(p map[string]any, on bool) {
			p["galera"] = map[string]any{"enabled": on, "agent": map[string]any{"image": img, "probePort": 0}, "initContainer": map[string]any{"image": img}}
		}},
		{"galera replicaThreads", "galera.replicaThreads", "1", func(p map[string]any, on bool) {
			p["galera"] = map[string]any{"enabled": on, "replicaThreads": 0, "agent": map[string]any{"image": img}, "initContainer": map[string]any{"image": img}}
		}},
		{"replication agent port", "replication.agent.port", "5555", func(p map[string]any, on bool) {
			p["replication"] = map[string]any{"enabled": on, "agent": map[string]any{"image": img, "port": 0}, "initContainer": map[string]any{"image": img}}
		}},
		{"replication agent probePort", "replication.agent.probePort", "5566", func(p map[string]any, on bool) {
			p["replication"] = map[string]any{"enabled": on, "agent": map[string]any{"image": img, "probePort": 0}, "initContainer": map[string]any{"image": img}}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			build := func(enabled bool) error {
				props := map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": img}
				c.set(props, enabled)
				_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy())
				return err
			}
			if err := build(true); err == nil || !strings.Contains(err.Error(), c.field) || !strings.Contains(err.Error(), "default "+c.def) {
				t.Fatalf("an authored %s 0 in an enabled section gave %v, want a refusal that names the field and the default %s", c.field, err, c.def)
			}
			if err := build(false); err != nil {
				t.Fatalf("an authored %s 0 in a section that is not enabled: %v, want it to build", c.field, err)
			}
		})
	}
}

// TestMariadb_ZeroPortAndDrainGraceAreRefused: the operator's MariaDB spec omits
// a zero port and a zero maintenance drain grace period, and the CRD then gives
// 3306 and 30. Like a zero replica count, an authored zero cannot be carried, so
// each is refused, naming the field and its default; a non-zero value builds.
// Together with replicas and the job kinds' backoffLimit (which the operator's
// own defaulting fills on a Backup and a PhysicalBackup) these are every integer
// the CRDs of the five kinds default to a non-zero value.
func TestMariadb_ZeroPortAndDrainGraceAreRefused(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{"storage": map[string]any{"size": "1Gi"}, "image": "registry.example/team/mariadb:11.8.5"}
	}
	cases := []struct {
		field, def string
		set        func(map[string]any, int)
	}{
		{"port", "3306", func(p map[string]any, v int) { p["port"] = v }},
		{"drainGracePeriodSeconds", "30", func(p map[string]any, v int) {
			p["maintenance"] = map[string]any{"drainGracePeriodSeconds": v}
		}},
	}
	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			props := base()
			c.set(props, 0)
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy())
			if err == nil || !strings.Contains(err.Error(), c.field) || !strings.Contains(err.Error(), "default "+c.def) {
				t.Fatalf("an authored %s 0 gave %v, want a refusal that names the field and the default %s", c.field, err, c.def)
			}
			props = base()
			c.set(props, 1)
			if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, ptStrictPolicy()); err != nil {
				t.Fatalf("%s 1: %v", c.field, err)
			}
		})
	}
}

// TestMariadb_GaleraDefaultClaimIsHeldToTheStorageMaximum: the operator gives an
// enabled Galera that reuses no storage volume a 100Mi claim for its
// configuration when the document names none, which the storage maximum must
// see.
func TestMariadb_GaleraDefaultClaimIsHeldToTheStorageMaximum(t *testing.T) {
	galera := func(config map[string]any) map[string]any {
		g := map[string]any{"enabled": true, "agent": map[string]any{"image": "registry.example/team/agent:1.0.0"},
			"initContainer": map[string]any{"image": "registry.example/team/agent:1.0.0"}}
		if config != nil {
			g["config"] = config
		}
		return map[string]any{"storage": map[string]any{"size": "10Mi"}, "image": "registry.example/team/mariadb:11.8.5", "galera": g}
	}
	small := &stubPolicy{allowedRegistries: []string{"registry.example"}, maxStorageSize: "50Mi"}
	for name, tc := range map[string]struct {
		props map[string]any
		want  string // "" when it builds
	}{
		"no config claim":        {galera(nil), "galera.config.volumeClaimTemplate: resources.requests.storage"},
		"an empty config":        {galera(map[string]any{}), "galera.config.volumeClaimTemplate: resources.requests.storage"},
		"storage volume reused":  {galera(map[string]any{"reuseStorageVolume": true}), ""},
		"a claim within the max": {galera(map[string]any{"volumeClaimTemplate": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "40Mi"}}}}), ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, tc.props, small)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("transform: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "100Mi") {
				t.Fatalf("got %v, want a refusal of the 100Mi default with %q", err, tc.want)
			}
		})
	}
	// Galera that is not enabled provisions no claim.
	off := galera(nil)
	off["galera"].(map[string]any)["enabled"] = false
	if _, err := pvTransform("mariadb", &components.MariadbHandler{}, off, small); err != nil {
		t.Errorf("a Galera that is not enabled: %v", err)
	}
}

// TestMariadbRestore_CarriesAuthoredWaitForItFalse: the default is filled only
// where the document leaves the field out, so an author's false is the false
// the operator receives, and the document the caller holds is not changed.
func TestMariadbRestore_CarriesAuthoredWaitForItFalse(t *testing.T) {
	ref := map[string]any{"name": "db", "waitForIt": false}
	props := mariadbJob(map[string]any{"mariaDbRef": ref})
	objs, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, props, ptStrictPolicy())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if restoreOf(t, objs).Spec.MariaDBRef.WaitForIt {
		t.Errorf("an authored waitForIt: false was written as true")
	}
	left := map[string]any{"name": "db"}
	if _, err := pvTransform("mariadb-restore", &components.MariadbRestoreHandler{}, mariadbJob(map[string]any{"mariaDbRef": left}), ptStrictPolicy()); err != nil {
		t.Fatalf("transform: %v", err)
	}
	if _, filled := left["waitForIt"]; filled {
		t.Errorf("the default was written into the caller's document")
	}
}

func restoreOf(t *testing.T, objs []client.Object) *mdbv1.Restore {
	t.Helper()
	if len(objs) != 1 {
		t.Fatalf("generated %d objects, want one Restore", len(objs))
	}
	restore, ok := objs[0].(*mdbv1.Restore)
	if !ok {
		t.Fatalf("generated a %T, want a Restore", objs[0])
	}
	return restore
}

// TestMariadb_ImageRules: under a registry allowlist the instance image, and the
// image of an enabled section, may not be left to the operator, and an image
// outside the list is refused wherever it stands.
func TestMariadb_ImageRules(t *testing.T) {
	const listed = "registry.example/team/mariadb:11.8.5"
	storage := map[string]any{"size": "1Gi"}
	for name, tc := range map[string]struct {
		props  map[string]any
		policy oam.EnvironmentPolicy
		want   string // "" when the component builds
	}{
		"no image under an allowlist": {map[string]any{"storage": storage}, ptStrictPolicy(),
			"image: unset, so the mariadb-operator chooses the image"},
		"no image without an allowlist": {map[string]any{"storage": storage}, &stubPolicy{}, ""},
		"an image from the list":        {map[string]any{"storage": storage, "image": listed}, ptStrictPolicy(), ""},
		"an enabled section without an image": {map[string]any{"storage": storage, "image": listed,
			"galera": map[string]any{"enabled": true}}, ptStrictPolicy(), "galera.agent.image: unset"},
		"a section that is not enabled": {map[string]any{"storage": storage, "image": listed,
			"galera": map[string]any{"enabled": false}}, ptStrictPolicy(), ""},
		"a sidecar outside the list": {map[string]any{"storage": storage, "image": listed,
			"sidecarContainers": []any{map[string]any{"name": "s", "image": "elsewhere.example/s:1.0.0"}}}, ptStrictPolicy(),
			"sidecarContainers[0].image"},
		"an image with no tag": {map[string]any{"storage": storage, "image": "registry.example/team/mariadb"}, ptStrictPolicy(),
			"rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform("mariadb", &components.MariadbHandler{}, tc.props, tc.policy)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("transform: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// TestMariadb_NoPolicyHoldsNothing: with no policy given the transform applies
// the one that allows nothing privileged, and the kinds raise no refusal of a
// limit that is not set.
func TestMariadb_NoPolicyHoldsNothing(t *testing.T) {
	props := map[string]any{"storage": map[string]any{"size": "10Ti"}, "replicas": 99, "resources": map[string]any{"limits": map[string]any{"cpu": "64"}}}
	if _, err := pvTransform("mariadb", &components.MariadbHandler{}, props, &stubPolicy{}); err != nil {
		t.Fatalf("a policy that sets no limit refused: %v", err)
	}
}
