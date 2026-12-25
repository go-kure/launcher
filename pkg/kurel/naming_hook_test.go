package kurel

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// These tests pin the consumer naming hook (go-kure/launcher#787) through
// kurel's own transformer: TransformContext.Naming is asked at least once for each name
// the author did not set, its answer is used as returned or refused, and two
// names that end up naming one object fail the transform.

// namingApp is a document with a name of every role: two ordered groups, and on
// component web the scaler, rbac, networkpolicy and configmap traits. extraWeb
// is appended to web's traits and extraComponents to the components.
func namingApp(extraWeb, extraComponents string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: agent
      type: daemonset
      properties:
        selector:
          matchLabels:
            app: agent
        template:
          metadata:
            labels:
              app: agent
          spec:
            containers:
              - name: agent
                image: ghcr.io/example/agent:v1.0.0
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
      traits:
        - type: scaler
          properties:
            minReplicas: 2
            maxReplicas: 4
            enablePDB: true
        - type: rbac
          properties:
            rules:
              - apiGroups: [""]
                resources: [pods]
                verbs: [get]
        - type: networkpolicy
          properties:
            ingress: []
        - type: configmap
          properties:
            name: config
            data:
              a: "1"
` + extraWeb + extraComponents + `
  policies:
    - name: agent-first
      type: placement
      properties:
        component: agent
        tier: infra
    - name: web-last
      type: placement
      properties:
        component: web
        tier: apps
`
}

// namingContext is a transform context whose egress peers make the synthesis
// generate a NetworkPolicy for web, and whose Naming hook is hook.
func namingContext(hook func(oam.NameRequest) (string, bool)) oam.TransformContext {
	return oam.TransformContext{
		Naming: hook,
		EgressPeers: map[string][]netpol.EgressPeer{"web": {{
			Namespace:   "data",
			PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "db"}},
			Ports:       []intstr.IntOrString{intstr.FromInt32(5432)},
		}}},
	}
}

// namingTransform transforms appYAML under ctx and generates the result.
func namingTransform(t *testing.T, appYAML string, ctx oam.TransformContext) (*stack.Cluster, []oam.GeneratedApplication) {
	t.Helper()
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	validated, err := transformer.ValidateAuthoredProperties(app)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	ctx.Domain = kurelDomain
	cluster, err := transformer.Transform(validated, ctx)
	if err != nil {
		t.Fatalf("transforming: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generating: %v", err)
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		t.Fatalf("collision check: %v", err)
	}
	return cluster, apps
}

// generatedNames lists every bundle of cluster and every generated object as
// "application: Kind namespace/name", in order.
func generatedNames(cluster *stack.Cluster, apps []oam.GeneratedApplication) []string {
	var out []string
	var walk func(b *stack.Bundle)
	walk = func(b *stack.Bundle) {
		out = append(out, "bundle "+b.Name)
		for _, child := range b.Children {
			walk(child)
		}
	}
	walk(cluster.Node.Bundle)
	for _, a := range apps {
		for _, p := range a.Objects {
			if p == nil {
				continue
			}
			obj := *p
			out = append(out, fmt.Sprintf("%s: %s %s/%s", a.Name, obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName()))
		}
	}
	return out
}

// withWebVolume gives component web of doc a `pvc` volume `data` that
// describes its claim, so that the webservice rule generates one; extra is
// appended to the volume's keys. ReadWriteMany keeps the scaler's two replicas.
func withWebVolume(doc, extra string) string {
	return strings.Replace(doc, "        port: 8080\n", `        port: 8080
        volumes:
          - name: data
            type: pvc
            mountPath: /data
            size: 1Gi
            accessModes: [ReadWriteMany]
`+extra, 1)
}

func declineEveryName(requests *[]oam.NameRequest) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		*requests = append(*requests, req)
		return "", false
	}
}

// namingDB is a postgresql component with a pooler and a database: the names a
// lowering rule resolves.
const namingDB = `    - name: db
      type: postgresql
      properties:
        pooler:
          enabled: true
        databases:
          - name: orders
            owner: app
`

// namingDBStore is namingDB with a backup of one schedule, so that the rule
// generates an ObjectStore and a ScheduledBackup as well.
const namingDBStore = namingDB + `        backup:
          objectStore:
            destinationPath: s3://backups/db
            s3Credentials:
              inheritFromIAMRole: true
          schedules:
            - name: nightly
              schedule: "@daily"
`

// namingDBRecovery is namingDBStore recovered from an inline object store, so
// that the rule generates the recovery ObjectStore as well.
const namingDBRecovery = namingDBStore + `        recovery:
          source:
            serverName: origin
            objectStore:
              destinationPath: s3://backups/origin
              s3Credentials:
                inheritFromIAMRole: true
`

// namingMonitoringTrait is a monitoring trait with one rule group, so that it
// writes both of its objects.
const namingMonitoringTrait = `        - type: monitoring
          properties:
            rules:
              - name: availability
                rules:
                  - alert: WebDown
                    expr: up == 0
`

const (
	poolerKindName      = "Pooler.postgresql.cnpg.io"
	databaseKindName    = "Database.postgresql.cnpg.io"
	clusterKindName     = "Cluster.postgresql.cnpg.io"
	objectStoreKindName = "ObjectStore.barmancloud.cnpg.io"
	scheduledBackupKind = "ScheduledBackup.postgresql.cnpg.io"
)

func TestNamingHook_AskedForEveryNameOfEveryRole(t *testing.T) {
	var requests []oam.NameRequest
	jobs := hookComponent("jobs", "helmtemplate", serveHookChart(t), "")
	artifact := ociNamesComponent("artifact", "artifact", "", "")
	// web carries an expose trait with managed TLS, an external-secret trait, an
	// httproute trait and a volsync trait as well: their objects, and the Secrets
	// the first two make other controllers write, have roles of their own. The
	// expose trait's ingress trait stands for the ingress role.
	// The volsync trait authors a restore, so its ReplicationDestination has a role too.
	extra := namingSecretTraits + claimHTTPRouteTrait + claimVolSyncTrait + "            restore:\n              capacity: 10Gi\n" + namingMonitoringTrait
	doc := withWebVolume(namingApp(extra, namingDBRecovery+namingChart+jobs+artifact), "")
	namingTransform(t, doc, withManagedTLS(namingContext(declineEveryName(&requests))))

	const (
		np      = "NetworkPolicy.networking.k8s.io"
		rbac    = ".rbac.authorization.k8s.io"
		subApp  = oam.NameRoleSubApplication
		synthNP = "web-allow-egress-traffic"
	)
	// Each name in the order the transform reaches it. A rule that declares its
	// outputs (webservice, postgresql) is asked for them before it lowers, and
	// that query resolves the names it declares on an allocator of its own, so the
	// hook is asked for each of those names again, by the query and then by the
	// lowering: the hook must be pure (TransformContext.Naming). A name no output
	// declares is asked once. In that order: the names the
	// lowering rules make, the object of each authored kind component, the
	// hook-group prefix of the helmtemplate component, the bundles, each trait's
	// objects and then its sub-application, the synthesized policy last. agent
	// is the one authored kind component: the
	// members the webservice, postgresql and helm rules emit are named by their
	// rule, and the hook is not asked for them under the object role. The helm
	// rule's generated source is the document's, so its request carries no
	// component. The webservice rule asks for the claim of web's `pvc` volume
	// first, then for its Deployment, its Service and its ServiceAccount, the
	// helm rule for its HelmRelease and the oci rule for the two objects it names
	// after its component, each under its own role. The postgresql rule asks for
	// its Cluster first and its ObjectStore next, each named after the component,
	// then the recovery ObjectStore, before the Pooler, the Database and the
	// ScheduledBackup.
	want := []oam.NameRequest{
		// The output query of web, then its lowering.
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadVolumeClaim, Kind: "PersistentVolumeClaim", Default: "web-data"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadDeployment, Kind: "Deployment.apps", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadService, Kind: "Service", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadServiceAccount, Kind: "ServiceAccount", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadVolumeClaim, Kind: "PersistentVolumeClaim", Default: "web-data"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadDeployment, Kind: "Deployment.apps", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadService, Kind: "Service", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleWorkloadServiceAccount, Kind: "ServiceAccount", Default: "web"},
		// The output query of db (its Cluster and ObjectStore), then its lowering.
		{Application: "shop", Component: "db", Role: oam.NameRolePostgresqlCluster, Kind: clusterKindName, Default: "db"},
		{Application: "shop", Component: "db", Role: oam.NameRolePostgresqlObjectStore, Kind: objectStoreKindName, Default: "db"},
		{Application: "shop", Component: "db", Role: oam.NameRolePostgresqlCluster, Kind: clusterKindName, Default: "db"},
		{Application: "shop", Component: "db", Role: oam.NameRolePostgresqlObjectStore, Kind: objectStoreKindName, Default: "db"},
		{Application: "shop", Component: "db", Role: oam.NameRolePostgresqlRecoveryObjectStore, Kind: objectStoreKindName, Default: "db-recovery-source"},
		{Application: "shop", Component: "db", Role: oam.NameRolePooler, Kind: poolerKindName, Default: "db-pooler"},
		{Application: "shop", Component: "db", Role: oam.NameRoleDatabase, Kind: databaseKindName, Default: "db-orders"},
		{Application: "shop", Component: "db", Role: oam.NameRolePostgresqlScheduledBackup, Kind: scheduledBackupKind, Default: "db-nightly"},
		{Application: "shop", Component: "chart", Role: oam.NameRoleValuesSecret, Kind: "Secret", Default: chartSecretDefault},
		{Application: "shop", Component: "chart", Role: oam.NameRoleValuesConfigMap, Kind: "ConfigMap", Default: chartConfigMapDefault},
		{Application: "shop", Role: oam.NameRoleHelmSource, Kind: "HelmRepository.source.toolkit.fluxcd.io", Default: chartSourceDefault},
		{Application: "shop", Component: "chart", Role: oam.NameRoleHelmRelease, Kind: helmReleaseKindName, Default: "chart"},
		{Application: "shop", Component: "artifact", Role: oam.NameRoleOCISource, Kind: ociRepositoryKindName, Default: "artifact"},
		{Application: "shop", Component: "artifact", Role: oam.NameRoleOCIKustomization, Kind: ociKustomizationKindName, Default: "artifact"},
		{Application: "shop", Component: "agent", Role: oam.NameRoleObject, Kind: "DaemonSet.apps", Default: "agent"},
		// The prefix of jobs' hook-group layouts: no object, so no kind.
		{Application: "shop", Component: "jobs", Role: oam.NameRoleHookGroup, Default: "shop-jobs"},
		{Application: "shop", Role: oam.NameRoleBundle, Default: "shop"},
		// db, chart, jobs and artifact are placed in no tier and share the first group with agent,
		// so that group is numbered: a group carries a tier's name only when it is
		// that tier and nothing else.
		{Application: "shop", Role: oam.NameRoleGroup, Default: "shop-00"},
		// The Kustomization of the chart's own layout, asked as that group is built.
		{Application: "shop", Component: "jobs", Role: oam.NameRoleLayout, Default: "shop-00-jobs"},
		// The sub-application of each trait the helm rule added, named as its object.
		{Application: "shop", Component: "chart", Role: subApp, Default: chartConfigMapDefault},
		{Application: "shop", Component: "chart", Role: subApp, Default: chartSecretDefault},
		{Application: "shop", Role: oam.NameRoleGroup, Default: "shop-apps"},
		// The pvc trait the webservice rule synthesized for the claim comes
		// before the authored traits.
		{Application: "shop", Component: "web", Role: subApp, Default: "web-data"},
		{Application: "shop", Component: "web", Role: oam.NameRoleHPA, Kind: "HorizontalPodAutoscaler.autoscaling", Default: "web-hpa"},
		{Application: "shop", Component: "web", Role: oam.NameRolePDB, Kind: "PodDisruptionBudget.policy", Default: "web-pdb"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-scaler"},
		{Application: "shop", Component: "web", Role: oam.NameRoleRBAC, Kind: "Role" + rbac, Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleRBAC, Kind: "RoleBinding" + rbac, Default: "web"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-rbac"},
		{Application: "shop", Component: "web", Role: oam.NameRoleNetworkPolicy, Kind: np, Default: "web-allow"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-networkpolicy"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-config"},
		// The expose trait's ingress trait asks for its Ingress, its managed TLS
		// Secret, then its sub-application: the hook's answer names the object
		// alone. The external-secret trait asks for the
		// Secret its ExternalSecret produces, whose default is the trait's
		// secretName; the httproute and volsync traits for their object, then
		// their sub-application.
		{Application: "shop", Component: "web", Role: oam.NameRoleIngress, Kind: "Ingress.networking.k8s.io", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleTLSSecret, Kind: "Secret", Default: "web-tls"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-ingress"},
		{Application: "shop", Component: "web", Role: oam.NameRoleExternalSecret, Kind: "Secret", Default: "web-creds"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-external-secret-web-creds"},
		{Application: "shop", Component: "web", Role: oam.NameRoleHTTPRoute, Kind: "HTTPRoute.gateway.networking.k8s.io", Default: "web-httproute"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-httproute"},
		{Application: "shop", Component: "web", Role: oam.NameRoleVolSyncReplicationSource, Kind: "ReplicationSource.volsync.backube", Default: "data-backup"},
		{Application: "shop", Component: "web", Role: oam.NameRoleVolSyncReplicationDestination, Kind: "ReplicationDestination.volsync.backube", Default: "data-restore"},
		{Application: "shop", Component: "web", Role: subApp, Default: "data-backup"},
		// The monitoring trait asks for its scrape, then its VMRule, then its sub-application.
		{Application: "shop", Component: "web", Role: oam.NameRoleMonitoringScrape, Kind: "VMServiceScrape.operator.victoriametrics.com", Default: "web"},
		{Application: "shop", Component: "web", Role: oam.NameRoleMonitoringRule, Kind: "VMRule.operator.victoriametrics.com", Default: "web-rules"},
		{Application: "shop", Component: "web", Role: subApp, Default: "web-monitoring"},
		{Application: "shop", Component: "web", Role: oam.NameRoleNetpolSynth, Kind: np, Default: synthNP},
		{Application: "shop", Component: "web", Role: subApp, Default: synthNP},
	}
	if !slices.Equal(requests, want) {
		t.Errorf("the hook was asked\n  %+v\nwant\n  %+v", requests, want)
	}

	// The document has a name of every role, so the list above leaves none out.
	// Role "generated" is the one no builtin asks: it is for a rule or handler
	// outside launcher's own (TestNameRoleGenerated in pkg/oam).
	roles := map[oam.NameRole]bool{oam.NameRoleGenerated: true}
	for _, req := range want {
		roles[req.Role] = true
	}
	for _, role := range oam.NameRoles() {
		if !roles[role] {
			t.Errorf("no request of role %q: the document must carry a name of every role", role)
		}
	}
}

// renameBy answers with names[Role+" "+Default] where the map has one.
func renameBy(names map[string]string) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		name, ok := names[string(req.Role)+" "+req.Default]
		return name, ok
	}
}

func TestNamingHook_AnswerIsUsed(t *testing.T) {
	cluster, apps := namingTransform(t, namingApp("", ""), namingContext(renameBy(map[string]string{
		"bundle shop":                           "site",
		"group shop-apps":                       "site-workloads",
		"hpa web-hpa":                           "web-autoscaler",
		"rbac web":                              "web-reader",
		"networkpolicy web-allow":               "web-ingress",
		"netpol-synth web-allow-egress-traffic": "web-egress",
		// A sub-application's name is not its object's: renaming one leaves the
		// other alone.
		"sub-application web-config": "web-settings",
	})))
	got := generatedNames(cluster, apps)
	want := []string{
		"bundle site",
		"bundle shop-infra",
		"bundle site-workloads",
		"web-scaler: HorizontalPodAutoscaler default/web-autoscaler",
		"web-scaler: PodDisruptionBudget default/web-pdb",
		"web-rbac: Role default/web-reader",
		"web-rbac: RoleBinding default/web-reader",
		"web-networkpolicy: NetworkPolicy default/web-ingress",
		"web-settings: ConfigMap default/web-config",
		"web-allow-egress-traffic: NetworkPolicy default/web-egress",
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("missing %q in\n  %s", line, strings.Join(got, "\n  "))
		}
	}
}

// TestNamingHook_RoutingObjectsRenamedAlone: the hook's answer for the
// ingress and httproute roles names the object, and the sub-application keeps
// launcher's default. An authored `name` is not put to the hook.
func TestNamingHook_RoutingObjectsRenamedAlone(t *testing.T) {
	routing := claimIngressTrait + claimHTTPRouteTrait
	context := func(hook func(oam.NameRequest) (string, bool)) oam.TransformContext {
		ctx := namingContext(hook)
		ctx.Classes = []oam.ClusterClass{nginxIngressClass()}
		return ctx
	}
	cluster, apps := namingTransform(t, namingApp(routing, ""), context(renameBy(map[string]string{
		"ingress web-ingress":     "web-public",
		"httproute web-httproute": "web-route",
	})))
	got := generatedNames(cluster, apps)
	for _, line := range []string{
		"web-ingress: Ingress default/web-public",
		"web-httproute: HTTPRoute default/web-route",
	} {
		if !slices.Contains(got, line) {
			t.Errorf("missing %q in\n  %s", line, strings.Join(got, "\n  "))
		}
	}

	authored := claimIngressTrait + "            name: shop-front\n"
	var requests []oam.NameRequest
	cluster, apps = namingTransform(t, namingApp(authored, ""), context(declineEveryName(&requests)))
	for _, req := range requests {
		if req.Role == oam.NameRoleIngress {
			t.Errorf("the hook was asked for the name the ingress trait's name sets: %+v", req)
		}
	}
	if got := generatedNames(cluster, apps); !slices.Contains(got, "shop-front: Ingress default/shop-front") {
		t.Errorf("the authored name was not used:\n  %s", strings.Join(got, "\n  "))
	}
}

// TestNamingHook_ReplicationSourceRenamedAlone: the hook's answer for the
// volsync-replicationsource role names the ReplicationSource, and the
// sub-application keeps launcher's default. An authored `name` is not put to
// the hook, and its sub-application takes that name.
func TestNamingHook_ReplicationSourceRenamedAlone(t *testing.T) {
	cluster, apps := namingTransform(t, namingApp(claimVolSyncTrait, ""), namingContext(renameBy(map[string]string{
		"volsync-replicationsource data-backup": "data-nightly",
	})))
	if got := generatedNames(cluster, apps); !slices.Contains(got, "data-backup: ReplicationSource default/data-nightly") {
		t.Errorf("the hook's name was not used:\n  %s", strings.Join(got, "\n  "))
	}

	authored := claimVolSyncTrait + "            name: data-offsite\n"
	var requests []oam.NameRequest
	cluster, apps = namingTransform(t, namingApp(authored, ""), namingContext(declineEveryName(&requests)))
	for _, req := range requests {
		if req.Role == oam.NameRoleVolSyncReplicationSource {
			t.Errorf("the hook was asked for the name the volsync trait's name sets: %+v", req)
		}
	}
	if got := generatedNames(cluster, apps); !slices.Contains(got, "data-offsite: ReplicationSource default/data-offsite") {
		t.Errorf("the authored name was not used:\n  %s", strings.Join(got, "\n  "))
	}
}

// TestNamingHook_ReplicationDestinationRenamedAlone: the hook's answer for the
// volsync-replicationdestination role names the ReplicationDestination of
// `restore`, and an authored `restore.name` is not put to the hook.
func TestNamingHook_ReplicationDestinationRenamedAlone(t *testing.T) {
	restore := claimVolSyncTrait + "            restore:\n              capacity: 10Gi\n"
	cluster, apps := namingTransform(t, namingApp(restore, ""), namingContext(renameBy(map[string]string{
		"volsync-replicationdestination data-restore": "data-recover",
	})))
	if got := generatedNames(cluster, apps); !slices.Contains(got, "data-backup: ReplicationDestination default/data-recover") {
		t.Errorf("the hook's name was not used:\n  %s", strings.Join(got, "\n  "))
	}

	authored := claimVolSyncTrait + "            restore:\n              capacity: 10Gi\n              name: data-from-offsite\n"
	var requests []oam.NameRequest
	cluster, apps = namingTransform(t, namingApp(authored, ""), namingContext(declineEveryName(&requests)))
	for _, req := range requests {
		if req.Role == oam.NameRoleVolSyncReplicationDestination {
			t.Errorf("the hook was asked for the name restore.name sets: %+v", req)
		}
	}
	if got := generatedNames(cluster, apps); !slices.Contains(got, "data-backup: ReplicationDestination default/data-from-offsite") {
		t.Errorf("the authored name was not used:\n  %s", strings.Join(got, "\n  "))
	}
}

func TestNamingHook_NotAskedForANameTheAuthorSet(t *testing.T) {
	doc := strings.Replace(namingApp("", ""), "            enablePDB: true\n", "            enablePDB: true\n            hpaName: mine\n", 1)
	var requests []oam.NameRequest
	cluster, apps := namingTransform(t, doc, namingContext(declineEveryName(&requests)))
	for _, req := range requests {
		if req.Role == oam.NameRoleHPA {
			t.Errorf("the hook was asked for the name hpaName sets: %+v", req)
		}
	}
	if !slices.ContainsFunc(requests, func(req oam.NameRequest) bool { return req.Role == oam.NameRolePDB }) {
		t.Error("the hook was not asked for the PodDisruptionBudget, whose name the author left out")
	}
	if got := generatedNames(cluster, apps); !slices.Contains(got, "web-scaler: HorizontalPodAutoscaler default/mine") {
		t.Errorf("the authored hpaName was not used:\n  %s", strings.Join(got, "\n  "))
	}
}

func TestNamingHook_Refusals(t *testing.T) {
	const api = `    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 8080
      traits:
        - type: scaler
          properties:
            minReplicas: 2
            maxReplicas: 4
`
	for _, tc := range []struct {
		name  string
		names map[string]string
		want  string
	}{
		{
			name:  "an answer that is no subdomain",
			names: map[string]string{"hpa web-hpa": "Web_HPA"},
			want:  `component "web" trait "scaler": the Naming hook returned "Web_HPA" for role "hpa" in place of "web-hpa": not a valid DNS-1123 subdomain: `,
		},
		{
			name:  "an empty answer",
			names: map[string]string{"bundle shop": ""},
			want:  `bundle name: the Naming hook returned "" for role "bundle" in place of "shop": it is empty; return a valid name, or false to keep the default`,
		},
		{
			name:  "an answer over 253 characters",
			names: map[string]string{"sub-application web-config": strings.Repeat("a", 254)},
			want:  `for role "sub-application" in place of "web-config": not a valid DNS-1123 subdomain: must be no more than 253`,
		},
		{
			name:  "one object named twice",
			names: map[string]string{"hpa web-hpa": "shared", "hpa api-hpa": "shared"},
			want: `name collision: HorizontalPodAutoscaler.autoscaling "default/shared" is named by ` +
				`component "api" traits[0] "scaler" (role "hpa", returned by the Naming hook in place of "api-hpa") and by ` +
				`component "web" traits[0] "scaler" (role "hpa", returned by the Naming hook in place of "web-hpa"); give one of them another name`,
		},
		{
			name:  "a group named as the bundle",
			names: map[string]string{"group shop-apps": "shop"},
			want: `group name: name collision: bundle "shop" is named by the application (role "bundle", its default) and by ` +
				`the application (role "group", returned by the Naming hook in place of "shop-apps"); give one of them another name`,
		},
		{
			name:  "a synthesized policy named as the trait's",
			names: map[string]string{"netpol-synth web-allow-egress-traffic": "web-allow"},
			want: `synthesized NetworkPolicy "web-allow-egress-traffic": name collision: NetworkPolicy.networking.k8s.io "default/web-allow" is named by ` +
				`component "web" traits[2] "networkpolicy" (role "networkpolicy", its default) and by ` +
				`component "web" (role "netpol-synth", returned by the Naming hook in place of "web-allow-egress-traffic"); give one of them another name`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := transformErr(t, namingApp("", api), namingContext(renameBy(tc.names)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v\nwant one containing %q", err, tc.want)
			}
		})
	}
}

// webClaimRefs lists the claims web's Deployment mounts, by claimName.
func webClaimRefs(t *testing.T, apps []oam.GeneratedApplication) []string {
	t.Helper()
	for _, a := range apps {
		for _, p := range a.Objects {
			if p == nil {
				continue
			}
			if dep, ok := (*p).(*appsv1.Deployment); ok && dep.Name == "web" {
				var refs []string
				for _, v := range dep.Spec.Template.Spec.Volumes {
					if v.PersistentVolumeClaim != nil {
						refs = append(refs, v.PersistentVolumeClaim.ClaimName)
					}
				}
				return refs
			}
		}
	}
	t.Fatal("no Deployment web")
	return nil
}

// The claim a role component's `pvc` volume generates is named like every
// other generated object: the volume's claimObjectName, else the hook's
// answer, else `<component>-<volume>`; the volume mounts it by that name.
func TestNamingHook_VolumeClaim(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		names       map[string]string
		want        string
		asked       bool
	}{
		{name: "the default", want: "web-data", asked: true},
		{name: "the hook's answer", names: map[string]string{"workload-volume-claim web-data": "web-store"}, want: "web-store", asked: true},
		{name: "the author's", extra: "            claimObjectName: store\n", names: map[string]string{"workload-volume-claim web-data": "web-store"}, want: "store"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []oam.NameRequest
			hook := renameBy(tc.names)
			cluster, apps := namingTransform(t, withWebVolume(namingApp("", ""), tc.extra), namingContext(func(req oam.NameRequest) (string, bool) {
				requests = append(requests, req)
				return hook(req)
			}))
			asked := slices.ContainsFunc(requests, func(req oam.NameRequest) bool { return req.Role == oam.NameRoleWorkloadVolumeClaim })
			if asked != tc.asked {
				t.Errorf("hook asked for the claim = %v, want %v", asked, tc.asked)
			}
			got := generatedNames(cluster, apps)
			if !slices.ContainsFunc(got, func(line string) bool { return strings.HasSuffix(line, ": PersistentVolumeClaim default/"+tc.want) }) {
				t.Errorf("no PersistentVolumeClaim %q in\n  %s", tc.want, strings.Join(got, "\n  "))
			}
			if refs := webClaimRefs(t, apps); !slices.Equal(refs, []string{tc.want}) {
				t.Errorf("web mounts %v, want [%s]", refs, tc.want)
			}
		})
	}
}

func TestNamingHook_VolumeClaimRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, doc, want string
	}{
		{
			name: "beside claimName",
			doc: strings.Replace(withWebVolume(namingApp("", ""), "            claimObjectName: store\n"),
				"            size: 1Gi\n", "            claimName: existing\n", 1),
			want: `volume "data": claimObjectName cannot be set with claimName; claimName references an existing claim, so the volume generates none for claimObjectName to name`,
		},
		{
			name: "no subdomain",
			doc:  withWebVolume(namingApp("", ""), "            claimObjectName: Data_1\n"),
			want: `volumes[0].claimObjectName "Data_1" cannot be the name for role "workload-volume-claim": not a valid DNS-1123 subdomain`,
		},
		{
			name: "one claim named twice",
			doc: withWebVolume(namingApp("", ""), `            claimObjectName: store
          - name: logs
            type: pvc
            mountPath: /logs
            size: 1Gi
            accessModes: [ReadWriteMany]
            claimObjectName: store
`),
			want: `volume "logs": naming the PersistentVolumeClaim: name collision: PersistentVolumeClaim "store" is named by ` +
				`component "web" (role "workload-volume-claim", set by volumes[0].claimObjectName) and by ` +
				`component "web" (role "workload-volume-claim", set by volumes[1].claimObjectName); give one of them another name`,
		},
		{
			name: "a claim another component generates",
			doc: withWebVolume(namingApp("", `    - name: store
      type: persistentvolumeclaim
      properties:
        size: 1Gi
`), "            claimObjectName: store\n"),
			want: `name collision: PersistentVolumeClaim "default/store"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := transformErr(t, tc.doc, namingContext(nil))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v\nwant one containing %q", err, tc.want)
			}
		})
	}
}

// Two traits of one type on one component name the same objects. Transform
// refuses them itself, naming both, where it used to leave them to
// CheckInDocumentCollisions (go-kure/launcher#757).
func TestTwoTraitsOfOneType_RefusedByTransform(t *testing.T) {
	const rbacGroup = ".rbac.authorization.k8s.io"
	for _, tc := range []struct {
		name, trait, want string
	}{
		{
			name: "scaler", trait: scalerTrait,
			want: `component "web" trait "scaler": name collision: HorizontalPodAutoscaler.autoscaling "default/web-hpa" is named by ` +
				`component "web" traits[0] "scaler" (role "hpa", its default) and by component "web" traits[1] "scaler" (role "hpa", its default); give one of them another name`,
		},
		{
			name: "rbac", trait: rbacTrait,
			want: `component "web" trait "rbac": rbac: name collision: Role` + rbacGroup + ` "default/web" is named by ` +
				`component "web" traits[0] "rbac" (role "rbac", its default) and by component "web" traits[1] "rbac" (role "rbac", its default); give one of them another name`,
		},
		{
			name: "networkpolicy", trait: networkPolicyTrait,
			want: `component "web" trait "networkpolicy": name collision: NetworkPolicy.networking.k8s.io "default/web-allow" is named by ` +
				`component "web" traits[0] "networkpolicy" (role "networkpolicy", its default) and by component "web" traits[1] "networkpolicy" (role "networkpolicy", its default); give one of them another name`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := duplicateApp(`    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
      traits:
`+tc.trait+tc.trait, "", "")
			err := transformErr(t, doc, oam.TransformContext{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v\nwant one containing %q", err, tc.want)
			}
		})
	}
}

// postgresqlComponent parses appYAML and returns its authored postgresql
// component named db, as a consumer holds it when it asks for endpoints.
func postgresqlComponent(t *testing.T, appYAML string) (*oam.Transformer, *oam.Component) {
	t.Helper()
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	for i := range app.Spec.Components {
		if app.Spec.Components[i].Name == "db" {
			return transformer, &app.Spec.Components[i]
		}
	}
	t.Fatal("the document has no component db")
	return nil, nil
}

// poolerSelector returns the Pooler name the component's pooler endpoint selects.
func poolerSelector(t *testing.T, eps []netpol.Endpoint, err error) string {
	t.Helper()
	if err != nil || len(eps) != 2 {
		t.Fatalf("endpoints = %v, %v; want the cluster's and the pooler's", eps, err)
	}
	return eps[1].PodSelector.MatchLabels["cnpg.io/poolerName"]
}

// The hook names the Pooler and the Database a postgresql component generates,
// and ComponentEndpointsNamed asks it the request the transform asked, so the
// pooler endpoint selects the Pooler under the name it got. ComponentEndpoints
// asks no hook and selects the default.
func TestNamingHook_PostgresqlNames(t *testing.T) {
	doc := namingApp("", namingDB)
	var asked []oam.NameRequest
	hook := func(req oam.NameRequest) (string, bool) {
		if req.Role == oam.NameRolePooler {
			asked = append(asked, req)
		}
		return renameBy(map[string]string{"pooler db-pooler": "edge", "database db-orders": "orders.v2"})(req)
	}

	cluster, apps := namingTransform(t, doc, namingContext(hook))
	got := generatedNames(cluster, apps)
	for _, line := range []string{"edge: Pooler default/edge", "orders.v2: Database default/orders.v2"} {
		if !slices.Contains(got, line) {
			t.Errorf("missing %q in\n  %s", line, strings.Join(got, "\n  "))
		}
	}

	transformer, comp := postgresqlComponent(t, doc)
	eps, err := transformer.ComponentEndpointsNamed("shop", comp, hook)
	if selected := poolerSelector(t, eps, err); selected != "edge" {
		t.Errorf("ComponentEndpointsNamed selects cnpg.io/poolerName=%q, want the name the Pooler got", selected)
	}
	want := oam.NameRequest{Application: "shop", Component: "db", Role: oam.NameRolePooler, Kind: poolerKindName, Default: "db-pooler"}
	if !slices.Equal(asked, []oam.NameRequest{want, want}) {
		t.Errorf("the hook was asked for the Pooler\n  %+v\nwant the transform's request, and the same again for the endpoint:\n  %+v", asked, want)
	}

	eps, err = transformer.ComponentEndpoints(comp)
	if selected := poolerSelector(t, eps, err); selected != "db-pooler" {
		t.Errorf("ComponentEndpoints selects cnpg.io/poolerName=%q, want the default: it asks no hook", selected)
	}
}

// An authored poolerName names the Pooler for every reader: the hook is not
// asked, by the transform or for the endpoint.
func TestNamingHook_NotAskedForAnAuthoredPoolerName(t *testing.T) {
	doc := namingApp("", strings.Replace(namingDB, "        pooler:\n", "        poolerName: mine\n        pooler:\n", 1))
	var requests []oam.NameRequest
	hook := func(req oam.NameRequest) (string, bool) {
		requests = append(requests, req)
		return "theirs", req.Role == oam.NameRolePooler
	}

	cluster, apps := namingTransform(t, doc, namingContext(hook))
	if got := generatedNames(cluster, apps); !slices.Contains(got, "mine: Pooler default/mine") {
		t.Errorf("the authored poolerName was not used:\n  %s", strings.Join(got, "\n  "))
	}
	transformer, comp := postgresqlComponent(t, doc)
	eps, err := transformer.ComponentEndpointsNamed("shop", comp, hook)
	if selected := poolerSelector(t, eps, err); selected != "mine" {
		t.Errorf("ComponentEndpointsNamed selects cnpg.io/poolerName=%q, want the authored name", selected)
	}
	eps, err = transformer.ComponentEndpoints(comp)
	if selected := poolerSelector(t, eps, err); selected != "mine" {
		t.Errorf("ComponentEndpoints selects cnpg.io/poolerName=%q, want the authored name", selected)
	}
	for _, req := range requests {
		if req.Role == oam.NameRolePooler {
			t.Errorf("the hook was asked for the name poolerName sets: %+v", req)
		}
	}
}

func TestNamingHook_PostgresqlRefusals(t *testing.T) {
	const twoDatabases = `          - name: billing
            owner: app
`
	for _, tc := range []struct {
		name  string
		names map[string]string
		want  string
		// endpoint is set when ComponentEndpointsNamed refuses the answer too, in
		// the same words.
		endpoint bool
		// components replaces the postgresql component of two databases.
		components string
	}{
		{
			name:     "a pooler answer that is no DNS-1123 label",
			names:    map[string]string{"pooler db-pooler": "edge.v2"},
			want:     `pooler: the Naming hook returned "edge.v2" for role "pooler" in place of "db-pooler": not a valid DNS-1123 label: `,
			endpoint: true,
		},
		{
			name:  "a database answer that is no subdomain",
			names: map[string]string{"database db-orders": "Orders"},
			want:  `databases[0] "orders": the Naming hook returned "Orders" for role "database" in place of "db-orders": not a valid DNS-1123 subdomain: `,
		},
		{
			name:  "two databases named alike",
			names: map[string]string{"database db-orders": "shared", "database db-billing": "shared"},
			want: `databases[1] "billing": name collision: Database.postgresql.cnpg.io "shared" is named by ` +
				`component "db" (role "database", returned by the Naming hook in place of "db-orders") and by ` +
				`component "db" (role "database", returned by the Naming hook in place of "db-billing"); give one of them another name`,
		},
		{
			// The answer is a valid subdomain, which the role admits; the rule
			// holds it to 63 characters and names the hook, not the
			// component or the schedule, as what to shorten.
			name:       "a scheduledbackup answer over 63 characters",
			names:      map[string]string{"postgresql-scheduledbackup db-nightly": strings.Repeat("b", 64)},
			components: namingDBStore,
			want: `backup.schedules[0] "nightly": ScheduledBackup name "` + strings.Repeat("b", 64) + `" is 64 characters long, ` +
				`and CloudNativePG copies it into a label of each Backup, which holds at most 63; ` +
				`shorten the Naming hook's answer for role "postgresql-scheduledbackup"`,
		},
		{
			name:  "the pooler named as another component",
			names: map[string]string{"pooler db-pooler": "web"},
			want:  `pooler: generates component "web", which is already the name of component "web" (type "webservice") in the document; rename one of them`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			components := tc.components
			if components == "" {
				components = namingDB + twoDatabases
			}
			doc := namingApp("", components)
			hook := renameBy(tc.names)
			err := transformErr(t, doc, namingContext(hook))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v\nwant one containing %q", err, tc.want)
			}
			if !tc.endpoint {
				return
			}
			transformer, comp := postgresqlComponent(t, doc)
			_, err = transformer.ComponentEndpointsNamed("shop", comp, hook)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ComponentEndpointsNamed: err = %v\nwant one containing %q", err, tc.want)
			}
		})
	}
}

// TestNamingHook_KindNameRuleNamesBothSources: a kind that holds its object's
// name to a rule of its own (a Service, a Namespace, the length of a CronJob's
// or a Job's) is handed the resolved name only, so its refusal names both places
// that name can come from. A hook's answer is not reported as the author's
// `objectName`.
func TestNamingHook_KindNameRuleNamesBothSources(t *testing.T) {
	const source = oam.ObjectNameProperty + ` (or the Naming hook's answer for role "object"): `
	app := func(name, typ, props string) string {
		return fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: %s
      type: %s
      properties:
%s`, name, typ, props)
	}
	const servicePorts = "        selector:\n          app: api\n        ports:\n          - port: 80\n"
	// A job and a cronjob take the upstream spec: a pod template with one container.
	const jobPodProps = "        template:\n          spec:\n            restartPolicy: Never\n            containers:\n              - name: main\n                image: busybox:1\n"
	const cronjobPodProps = "        jobTemplate:\n          spec:\n            template:\n              spec:\n                restartPolicy: Never\n                containers:\n                  - name: main\n                    image: busybox:1\n"
	over52, over63 := strings.Repeat("a", 53), strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, component, typ, props, bad, want string
	}{
		{"service", "api", "service", servicePorts, "api.v1", `"api.v1" is not a valid Service name`},
		{"namespace", "tenant", "namespace", "        finalizers: []\n", "tenant.a", `"tenant.a" is not a valid Namespace name`},
		{"cronjob", "nightly", "cronjob", "        schedule: \"0 2 * * *\"\n" + cronjobPodProps, over52,
			`"` + over52 + `" is not a valid CronJob name, which must be at most 52 characters`},
		{"job", "migrate", "job", jobPodProps, over63,
			`"` + over63 + `" is not a valid Job name, which must be at most 63 characters`},
		{"indexed job", "migrate", "job", "        completionMode: Indexed\n        completions: 2\n" + jobPodProps, "migrate.v2",
			`"migrate.v2" is not a valid name for this Job: with completionMode Indexed and completions 2`},
	} {
		t.Run(tc.name+" authored", func(t *testing.T) {
			authored := app(tc.component, tc.typ, tc.props+"        "+oam.ObjectNameProperty+": "+tc.bad+"\n")
			err := transformErr(t, authored, namingContext(nil))
			if err == nil || !strings.Contains(err.Error(), source+tc.want) {
				t.Fatalf("err = %v\nwant one containing %q", err, source+tc.want)
			}
		})
		t.Run(tc.name+" from the hook", func(t *testing.T) {
			hook := renameBy(map[string]string{"object " + tc.component: tc.bad})
			err := transformErr(t, app(tc.component, tc.typ, tc.props), namingContext(hook))
			if err == nil || !strings.Contains(err.Error(), source+tc.want) {
				t.Fatalf("err = %v\nwant one containing %q", err, source+tc.want)
			}
		})
	}

	// A Service name starting with a digit is a DNS-1123 label, a Service name
	// by default from Kubernetes 1.36 (go-kure/launcher#959): the Service takes
	// it, from the author and from the hook alike.
	for _, tc := range []struct {
		name string
		doc  string
		hook func(oam.NameRequest) (string, bool)
	}{
		{"authored", app("api", "service", servicePorts+"        "+oam.ObjectNameProperty+": 1api\n"), nil},
		{"from the hook", app("api", "service", servicePorts), renameBy(map[string]string{"object api": "1api"})},
	} {
		t.Run("service "+tc.name+", starting with a digit", func(t *testing.T) {
			cluster, apps := namingTransform(t, tc.doc, namingContext(tc.hook))
			if got := generatedNames(cluster, apps); !slices.Contains(got, "api: Service default/1api") {
				t.Errorf("generated names:\n  %s\nwant one Service default/1api", strings.Join(got, "\n  "))
			}
		})
	}
}

func TestNamingHook_DecliningHookChangesNothing(t *testing.T) {
	cluster, apps := namingTransform(t, namingApp("", ""), namingContext(nil))
	without := generatedNames(cluster, apps)

	var requests []oam.NameRequest
	cluster, apps = namingTransform(t, namingApp("", ""), namingContext(declineEveryName(&requests)))
	with := generatedNames(cluster, apps)

	if len(requests) == 0 {
		t.Fatal("the hook was never asked")
	}
	if !slices.Equal(without, with) {
		t.Errorf("a hook that declines every name changed the output:\nwithout: %s\nwith:    %s",
			strings.Join(without, "\n         "), strings.Join(with, "\n         "))
	}
}
