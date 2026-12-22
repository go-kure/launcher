package components_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/policies"
)

// A refusal by the environment policy carries a class a consumer reads from the
// violation, without matching its text (go-kure/launcher#849). These tests hold
// each class on every path its refusal can come from: a component's own
// ApplyPolicy, the rendered-object check of template delivery, passthrough at
// the transform and at generation, and a manifests source, inline at the
// transform and fetched at generation. A trait sub-application's path is held
// in the traits package, the trait-capability class in pkg/oam.

// rcPolicy builds the policy of a case; extra is the hosts a path needs listed
// beside the policy's own registries, the address of its test server.
type rcPolicy func(extra ...string) oam.EnvironmentPolicy

// rcStrict is ptStrictPolicy with extra added to its registries.
func rcStrict(extra ...string) oam.EnvironmentPolicy {
	p := ptStrictPolicy()
	p.allowedRegistries = append(p.allowedRegistries, extra...)
	return p
}

// rcNoSecrets forbids explicit secrets and restricts nothing else.
func rcNoSecrets(...string) oam.EnvironmentPolicy { return esForbidding() }

// rcWith is rcStrict changed by set.
func rcWith(set func(p *stubPolicy)) rcPolicy {
	return func(extra ...string) oam.EnvironmentPolicy {
		p := ptStrictPolicy()
		p.allowedRegistries = append(p.allowedRegistries, extra...)
		set(p)
		return p
	}
}

// rcWantClass fails unless err is the violation of component web with the
// given class, and, for a class other than the unclassified value, unless the
// cause chain holds the refusal of that class with its text in the error.
func rcWantClass(t *testing.T, err error, class oam.RefusalClass) {
	t.Helper()
	htWantViolation(t, err)
	var v *oam.ViolationError
	if !errors.As(err, &v) {
		return
	}
	if v.Class != class {
		t.Errorf("violation has class %q, want %q: %v", v.Class, class, err)
	}
	var r *oam.PolicyRefusal
	switch found := errors.As(err, &r); {
	case class == oam.RefusalUnclassified && found:
		t.Errorf("an error that is no refusal by the policy carries a refusal of class %q: %v", r.Class, err)
	case class != oam.RefusalUnclassified && !found:
		t.Errorf("the cause chain holds no *oam.PolicyRefusal: %v", err)
	case found && !strings.Contains(err.Error(), r.Message):
		t.Errorf("the refusal's message %q is not in the error %q", r.Message, err)
	}
}

// rcObjectPaths are the five ways a build meets an object written elsewhere.
// Each builds the object of doc under the policy and returns the error.
var rcObjectPaths = []struct {
	name string
	// rendered marks template delivery, which does not refuse a Secret a chart
	// renders (enforceExplicitSecretObject).
	rendered bool
	build    func(t *testing.T, doc string, policy rcPolicy) error
}{
	{
		name: "template delivery", rendered: true,
		build: func(t *testing.T, doc string, policy rcPolicy) error {
			srvURL := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"object.yaml": doc})
			_, err := htTransform(srvURL, policy(htServerHost(t, srvURL)))
			return err
		},
	},
	{
		name: "passthrough at the transform",
		build: func(t *testing.T, doc string, policy rcPolicy) error {
			_, err := ptTransform(ptObject(t, doc), policy())
			return err
		},
	},
	{
		// Object is exported: the object is replaced after the policy passed
		// another, and Generate holds what it emits to the policy again.
		name: "passthrough at generation",
		build: func(t *testing.T, doc string, policy rcPolicy) error {
			cfg, err := (&components.PassthroughHandler{}).ToApplicationConfig(&oam.Component{
				Name: "web", Type: "passthrough",
				Properties: map[string]any{"object": ptObject(t, ptDeployment(htPlainPod))},
			}, "demo")
			if err != nil {
				t.Fatalf("ToApplicationConfig: %v", err)
			}
			if err := cfg.(oam.Enforceable).ApplyPolicy(policy()); err != nil {
				t.Fatalf("ApplyPolicy on the allowed object: %v", err)
			}
			cfg.(*components.PassthroughConfig).Object = ptObject(t, doc)
			_, err = cfg.Generate(nil)
			return err
		},
	},
	{
		name: "manifests, inline at the transform",
		build: func(_ *testing.T, doc string, policy rcPolicy) error {
			_, err := mfTransformer().Transform(mfApp("manifests", mfInline(mfNamespaced(doc))),
				oam.TransformContext{Namespace: "demo", Policy: policy()})
			return err
		},
	},
	{
		name: "manifests, a url source at generation",
		build: func(t *testing.T, doc string, policy rcPolicy) error {
			srv, _ := mfServe(t, mfNamespaced(doc))
			cluster, err := mfTransformer().Transform(mfApp("manifests", map[string]any{"url": srv.URL + "/manifests.yaml"}),
				oam.TransformContext{Namespace: "demo", Policy: policy(htServerHost(t, srv.URL))})
			if err != nil {
				t.Fatalf("the transform of a url source failed, want the refusal left to generation: %v", err)
			}
			_, err = oam.GenerateApplications(cluster)
			return err
		},
	},
}

const (
	rcPrivileged = "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    securityContext:\n      privileged: true\n"
	rcHostPath   = "volumes:\n  - name: host\n    hostPath:\n      path: /etc\n" + htPlainPod
	rcNetAdmin   = "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    securityContext:\n      capabilities:\n        add: [NET_ADMIN]\n"
	rcOtherImage = "containers:\n  - name: app\n    image: other.example/team/app:1.2.3\n"
	rcCPULimit   = "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    resources:\n      limits:\n        cpu: \"8\"\n"
	rcClaim      = "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: thing\nspec:\n  resources:\n    requests:\n      storage: 1Ti\n"
	rcHPAv1      = "apiVersion: autoscaling/v1\nkind: HorizontalPodAutoscaler\nmetadata:\n  name: thing\nspec:\n" +
		"  scaleTargetRef:\n    apiVersion: apps/v1\n    kind: Deployment\n    name: web\n"
)

// rcReplicas is doc with spec.replicas set to n.
func rcReplicas(doc, n string) string {
	return strings.Replace(doc, "spec:\n", "spec:\n  replicas: "+n+"\n", 1)
}

// TestPolicyRefusalClass_ObjectPaths: an object written elsewhere that the
// policy refuses yields the component's violation with the class of the
// refusal, whichever of the five paths the object arrives on.
func TestPolicyRefusalClass_ObjectPaths(t *testing.T) {
	cases := []struct {
		class  oam.RefusalClass
		object string
		policy rcPolicy
		// notRendered marks a refusal template delivery does not raise.
		notRendered bool
	}{
		{class: oam.RefusalHostNamespace, object: ptDeployment("hostNetwork: true\n" + htPlainPod)},
		{class: oam.RefusalPrivileged, object: ptDeployment(rcPrivileged)},
		{class: oam.RefusalHostPath, object: ptDeployment(rcHostPath)},
		{class: oam.RefusalContainerCapability, object: ptDeployment(rcNetAdmin)},
		{class: oam.RefusalRegistry, object: ptDeployment(rcOtherImage)},
		{class: oam.RefusalResourceMaximum, object: ptDeployment(rcCPULimit)},
		{class: oam.RefusalStorageMaximum, object: rcClaim},
		{class: oam.RefusalReplicaMaximum, object: rcReplicas(ptDeployment(htPlainPod), "5")},
		{class: oam.RefusalUnreadableObject, object: ptWorkload("CronJob", "batch/v1beta1", "spec.jobTemplate.spec.template.spec", "restartPolicy: Never\n"+htPlainPod)},
		{class: oam.RefusalExplicitSecret, object: esSecret("stringData:\n  password: " + esSentinel + "\n"), policy: rcNoSecrets, notRendered: true},
	}
	covered := map[oam.RefusalClass]bool{}
	for _, tc := range cases {
		covered[tc.class] = true
		policy := tc.policy
		if policy == nil {
			policy = rcStrict
		}
		for _, path := range rcObjectPaths {
			if path.rendered && tc.notRendered {
				continue
			}
			t.Run(string(tc.class)+"/"+path.name, func(t *testing.T) {
				rcWantClass(t, path.build(t, tc.object, policy), tc.class)
			})
		}
	}
	// The trait-capability class is the transform's own (pkg/oam): no object
	// raises it. The object-kind class is the ownership wrapper's (pkg/oam),
	// held on every path in object_kind_policy_test.go. The
	// resource-default-limit class needs a limit the policy defaulted, and the
	// policy defaults nothing on an object written elsewhere: it is held on the
	// component's own policy step in TestPolicyRefusalClass_ComponentApplyPolicy.
	notAnObjectClass := map[oam.RefusalClass]bool{
		oam.RefusalTraitCapability:      true,
		oam.RefusalObjectKind:           true,
		oam.RefusalResourceDefaultLimit: true,
		// A component definition's own class: held in pkg/oam/definition.
		oam.RefusalMarkerClassUnstated: true,
	}
	for _, class := range oam.RefusalClasses() {
		if !covered[class] && !notAnObjectClass[class] {
			t.Errorf("no object case holds the class %q", class)
		}
	}
}

// TestPolicyRefusalClass_ObjectLeaves: the refusals of the shared object check
// that the per-path cases do not reach, each through an inline manifests
// source.
func TestPolicyRefusalClass_ObjectLeaves(t *testing.T) {
	cases := []struct {
		name   string
		class  oam.RefusalClass
		object string
		policy rcPolicy
	}{
		{name: "host PID namespace", class: oam.RefusalHostNamespace, object: ptDeployment("hostPID: true\n" + htPlainPod)},
		{name: "host IPC namespace", class: oam.RefusalHostNamespace, object: ptDeployment("hostIPC: true\n" + htPlainPod)},
		{
			name: "HostProcess container", class: oam.RefusalPrivileged,
			object: ptDeployment("containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    securityContext:\n      windowsOptions:\n        hostProcess: true\n"),
		},
		{name: "HostProcess pod", class: oam.RefusalPrivileged, object: ptDeployment("securityContext:\n  windowsOptions:\n    hostProcess: true\n" + htPlainPod)},
		{name: "PersistentVolume with a hostPath source", class: oam.RefusalHostPath, object: pvDoc("v1", pvHostPath)},
		{name: "PersistentVolume with a local source", class: oam.RefusalHostPath, object: pvDoc("v1", pvLocal)},
		{
			name: "capability outside the allowed list", class: oam.RefusalContainerCapability, object: ptDeployment(rcNetAdmin),
			policy: rcWith(func(p *stubPolicy) { p.forbiddenContainerCaps, p.allowedContainerCaps = nil, []string{"CHOWN"} }),
		},
		{
			name: "capability under a forbidden ALL", class: oam.RefusalContainerCapability, object: ptDeployment(rcNetAdmin),
			policy: rcWith(func(p *stubPolicy) { p.forbiddenContainerCaps = []string{"ALL"} }),
		},
		{
			name: "image of an init container", class: oam.RefusalRegistry,
			object: ptDeployment("initContainers:\n  - name: setup\n    image: other.example/team/setup:1.0.0\n" + htPlainPod),
		},
		{
			name: "memory limit", class: oam.RefusalResourceMaximum,
			object: ptDeployment("containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    resources:\n      limits:\n        memory: 8Gi\n"),
		},
		{
			name: "pod-level resources", class: oam.RefusalResourceMaximum,
			object: ptDeployment("resources:\n  limits:\n    cpu: \"8\"\n" + htPlainPod),
		},
		{
			name: "StatefulSet claim template", class: oam.RefusalStorageMaximum,
			object: "apiVersion: apps/v1\nkind: StatefulSet\nmetadata:\n  name: thing\nspec:\n" +
				"  volumeClaimTemplates:\n    - metadata:\n        name: data\n      spec:\n        resources:\n          requests:\n            storage: 1Ti\n" +
				"  template:\n    spec:\n" + htIndent(htPlainPod, "      "),
		},
		{
			name: "generic ephemeral volume", class: oam.RefusalStorageMaximum,
			object: ptDeployment("volumes:\n  - name: scratch\n    ephemeral:\n      volumeClaimTemplate:\n        spec:\n          resources:\n            requests:\n              storage: 1Ti\n" + htPlainPod),
		},
		{name: "PersistentVolume capacity", class: oam.RefusalStorageMaximum, object: pvDoc("v1", pvOverMax)},
		{
			name: "HorizontalPodAutoscaler", class: oam.RefusalReplicaMaximum,
			object: strings.Replace(rcHPAv1, "autoscaling/v1", "autoscaling/v2", 1) + "  minReplicas: 1\n  maxReplicas: 9\n",
		},
		{
			name: "HorizontalPodAutoscaler in an unregistered API version", class: oam.RefusalReplicaMaximum,
			object: mfNamespaced(rcHPAv1 + "  maxReplicas: 9\n"),
		},
		{
			name: "HorizontalPodAutoscaler with a maximum that is no integer", class: oam.RefusalUnreadableObject,
			object: mfNamespaced(rcHPAv1 + "  maxReplicas: \"9\"\n"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := tc.policy
			if policy == nil {
				policy = rcStrict
			}
			_, err := mfTransform("manifests", mfInline(tc.object), policy())
			rcWantClass(t, err, tc.class)
		})
	}
}

// TestPolicyRefusalClass_PassthroughUnreadable: an object of a registered kind
// that does not decode as its kind is refused as unreadable, at the transform
// and at generation; only passthrough carries an object as a map. A MetalLB
// BGPPeer at metallb.io/v1beta2 is such a kind since kure's scheme registers
// that version (go-kure/kure#1007): one whose field has the wrong type carries
// the class as a Deployment's does.
func TestPolicyRefusalClass_PassthroughUnreadable(t *testing.T) {
	docs := map[string]string{
		"Deployment with replicas that are no integer": rcReplicas(ptDeployment(htPlainPod), "three"),
		"BGPPeer at v1beta2 with a holdTime that is no duration": "apiVersion: metallb.io/v1beta2\nkind: BGPPeer\nmetadata:\n  name: thing\n" +
			"spec:\n  myASN: 64512\n  peerASN: 64513\n  peerAddress: 10.0.0.1\n  holdTime: [1]\n",
	}
	for name, doc := range docs {
		for _, path := range rcObjectPaths {
			if !strings.HasPrefix(path.name, "passthrough") {
				continue
			}
			t.Run(name+"/"+path.name, func(t *testing.T) {
				err := path.build(t, doc, rcStrict)
				rcWantClass(t, err, oam.RefusalUnreadableObject)
				if err != nil && !strings.Contains(err.Error(), "the object cannot be read, so it cannot be checked against environment policy: ") {
					t.Errorf("the refusal lost the text of what failed to decode: %v", err)
				}
			})
		}
	}
}

// TestPolicyRefusalClass_ComponentApplyPolicy: a component whose own
// ApplyPolicy refuses yields its violation with the class of the refusal.
func TestPolicyRefusalClass_ComponentApplyPolicy(t *testing.T) {
	pod := func(spec string) func(*testing.T) map[string]any {
		return func(t *testing.T) map[string]any { return ptObject(t, spec) }
	}
	props := func(p map[string]any) func(*testing.T) map[string]any {
		return func(*testing.T) map[string]any { return p }
	}
	type componentCase struct {
		name    string
		class   oam.RefusalClass
		typ     string
		handler oam.ComponentHandler
		props   func(t *testing.T) map[string]any
		policy  rcPolicy
	}
	cases := []componentCase{
		{name: "pod, host network", class: oam.RefusalHostNamespace, typ: "pod", handler: &components.PodHandler{}, props: pod("hostNetwork: true\n" + htPlainPod)},
		{name: "pod, privileged container", class: oam.RefusalPrivileged, typ: "pod", handler: &components.PodHandler{}, props: pod(rcPrivileged)},
		{name: "pod, hostPath volume", class: oam.RefusalHostPath, typ: "pod", handler: &components.PodHandler{}, props: pod(rcHostPath)},
		{name: "persistentvolume, hostPath source", class: oam.RefusalHostPath, typ: "persistentvolume", handler: &components.PersistentVolumeHandler{}, props: pod(pvHostPath)},
		{name: "pod, forbidden capability", class: oam.RefusalContainerCapability, typ: "pod", handler: &components.PodHandler{}, props: pod(rcNetAdmin)},
		{name: "pod, image registry", class: oam.RefusalRegistry, typ: "pod", handler: &components.PodHandler{}, props: pod(rcOtherImage)},
		{
			name: "manifests, source host", class: oam.RefusalRegistry, typ: "manifests", handler: &components.ManifestsHandler{},
			props: props(map[string]any{"url": "https://other.example/manifests.yaml"}),
		},
		{
			name: "gitrepository, source host", class: oam.RefusalRegistry, typ: "gitrepository", handler: &components.GitRepositoryHandler{},
			props: props(map[string]any{"url": "https://git.other.example/org/repo"}),
		},
		{
			name: "helmrepository, source host", class: oam.RefusalRegistry, typ: "helmrepository", handler: &components.HelmRepositoryHandler{},
			props: props(map[string]any{"url": "https://charts.other.example/stable"}),
		},
		{
			name: "ocirepository, registry not named explicitly", class: oam.RefusalRegistry, typ: "ocirepository", handler: &components.OCIRepositoryHandler{},
			props: props(map[string]any{"url": "oci://registry/app"}),
		},
		{
			name: "helmrelease, OCI chart registry", class: oam.RefusalRegistry, typ: "helmrelease", handler: &components.HelmReleaseHandler{},
			props: props(map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://registry.other.example/charts/app"}}}),
		},
		{
			name: "helmrelease, OCI chart registry not named explicitly", class: oam.RefusalRegistry, typ: "helmrelease", handler: &components.HelmReleaseHandler{},
			props: props(map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://registry/app"}}}),
		},
		{
			name: "bucket, source host", class: oam.RefusalRegistry, typ: "bucket", handler: &components.BucketHandler{},
			props: props(map[string]any{"bucketName": "manifests", "endpoint": "minio.other.example:9000"}),
		},
		{
			name: "bucket, Amazon S3 endpoint", class: oam.RefusalRegistry, typ: "bucket", handler: &components.BucketHandler{},
			props: props(map[string]any{"bucketName": "manifests", "endpoint": "s3.amazonaws.com", "provider": "aws"}),
		},
		{
			name: "helmtemplate, chart source host", class: oam.RefusalRegistry, typ: "helmtemplate", handler: &components.HelmTemplateHandler{},
			props: props(map[string]any{"chart": "testchart", "version": "0.1.0", "source": map[string]any{"url": "https://charts.other.example"}}),
		},
		{
			name: "imagerepository, image registry", class: oam.RefusalRegistry, typ: "imagerepository", handler: &components.ImageRepositoryHandler{},
			props: props(map[string]any{"image": "registry.other.example/shop/web", "interval": "10m"}),
		},
		{
			name: "resourcesetinputprovider, url host", class: oam.RefusalRegistry, typ: "resourcesetinputprovider", handler: &components.ResourceSetInputProviderHandler{},
			props: props(map[string]any{"type": "GitHubPullRequest", "url": "https://git.other.example/shop/fleet"}),
		},
		{name: "pod, cpu limit", class: oam.RefusalResourceMaximum, typ: "pod", handler: &components.PodHandler{}, props: pod(rcCPULimit)},
		{
			name: "role-deployment, request above the policy default limit", class: oam.RefusalResourceDefaultLimit, typ: roleMemberType, handler: &components.RoleDeploymentHandler{},
			props:  props(map[string]any{"image": "registry.example/team/app:1.0.0", "resources": map[string]any{"requests": map[string]any{"cpu": "1"}}}),
			policy: rcWith(func(p *stubPolicy) { p.defaultCPULimit = "500m" }),
		},
		{
			name: "role-deployment, init container request above the policy default limit", class: oam.RefusalResourceDefaultLimit, typ: roleMemberType, handler: &components.RoleDeploymentHandler{},
			props: props(map[string]any{"image": "registry.example/team/app:1.0.0", "initContainers": []any{map[string]any{
				"name": "setup", "image": "registry.example/team/setup:1.0.0", "resources": map[string]any{"requests": map[string]any{"memory": "512Mi"}},
			}}}),
			policy: rcWith(func(p *stubPolicy) { p.defaultMemoryLimit = "256Mi" }),
		},
		{name: "persistentvolume, capacity", class: oam.RefusalStorageMaximum, typ: "persistentvolume", handler: &components.PersistentVolumeHandler{}, props: pod(pvOverMax)},
		{
			name: "persistentvolumeclaim, size", class: oam.RefusalStorageMaximum, typ: "persistentvolumeclaim", handler: &components.PersistentVolumeClaimHandler{},
			props: props(map[string]any{"size": "1Ti"}),
		},
		{
			name: "replicaset, replicas", class: oam.RefusalReplicaMaximum, typ: "replicaset", handler: &components.ReplicaSetHandler{},
			props: func(t *testing.T) map[string]any {
				p := ptObject(t, rsPlain(htPlainPod))
				p["replicas"] = 4
				return p
			},
		},
		{
			name: "cnpg-cluster, instances", class: oam.RefusalReplicaMaximum, typ: "cnpg-cluster", handler: &components.CnpgClusterHandler{},
			props: props(map[string]any{"instances": 5, "storage": map[string]any{"size": "1Gi"}}),
		},
		{
			name: "cnpg-cluster, storage size", class: oam.RefusalStorageMaximum, typ: "cnpg-cluster", handler: &components.CnpgClusterHandler{},
			props: props(map[string]any{"instances": 1, "storage": map[string]any{"size": "1Ti"}}),
		},
		{
			name: "secret", class: oam.RefusalExplicitSecret, typ: "secret", handler: &components.SecretHandler{},
			props: props(map[string]any{"stringData": map[string]any{"password": esSentinel}}), policy: rcNoSecrets,
		},
		{
			name: "helmtemplate, secretValues", class: oam.RefusalExplicitSecret, typ: "helmtemplate", handler: &components.HelmTemplateHandler{},
			props: props(map[string]any{
				"chart": "testchart", "version": "0.1.0", "source": map[string]any{"url": "https://charts.other.example"},
				"secretValues": map[string]any{"password": esSentinel},
			}),
			policy: rcNoSecrets,
		},
		{
			name: "certificate, keystore password", class: oam.RefusalExplicitSecret, typ: "certificate", handler: &components.CertificateHandler{},
			props:  props(certificateWith("keystores", map[string]any{"pkcs12": map[string]any{"create": true, "password": esSentinel}})),
			policy: rcNoSecrets,
		},
		{
			name: "metallb-bgppeer, session password", class: oam.RefusalExplicitSecret, typ: "metallb-bgppeer", handler: &components.MetalLBBGPPeerHandler{},
			props:  props(metallbPeerOf("password", esSentinel)),
			policy: rcNoSecrets,
		},
		{
			name: "fluxcd-provider, webhook address", class: oam.RefusalExplicitSecret, typ: "fluxcd-provider", handler: &components.FluxcdProviderHandler{},
			props:  props(map[string]any{"type": "msteams", "address": "https://hooks.example/" + esSentinel}),
			policy: rcNoSecrets,
		},
	}
	// The pod of an ACME HTTP01 solver is held to the workload maxima on both
	// kinds an Issuer's spec builds and on both ways a solver answers.
	for _, kind := range certManagerIssuers {
		for _, way := range []string{"ingress", "gatewayHTTPRoute"} {
			cases = append(cases, componentCase{
				name: kind.component + ", solver pod over the cpu maximum, " + way, class: oam.RefusalResourceMaximum, typ: kind.component, handler: kind.handler,
				props: props(acmeIssuer(http01Solver(way, map[string]any{"limits": map[string]any{"cpu": "4"}}))),
			})
		}
	}
	// A credential written into a store, and the data of its fake provider, are
	// explicit secrets on both kinds a SecretStore's spec builds.
	for _, kind := range secretStores {
		cases = append(cases,
			componentCase{
				name: kind.component + ", credential in the object", class: oam.RefusalExplicitSecret, typ: kind.component, handler: kind.handler,
				props: props(storeProvider("delinea", map[string]any{
					"tenant":       "acme",
					"clientId":     map[string]any{"value": "client-0000"},
					"clientSecret": map[string]any{"value": esSentinel},
				})),
				policy: rcNoSecrets,
			},
			componentCase{
				name: kind.component + ", fake provider data", class: oam.RefusalExplicitSecret, typ: kind.component, handler: kind.handler,
				props: props(storeProvider("fake", map[string]any{
					"data": []any{map[string]any{"key": "prod/app", "value": esSentinel}},
				})),
				policy: rcNoSecrets,
			},
		)
	}
	// A VolSync mover is held on both kinds: the volume a capacity sizes to the
	// storage maximum, its container to the workload maxima, its pod-level
	// hostProcess switch to the privileged rule, and the capabilities the
	// operator adds to an rsync-over-SSH mover's container to the class a pod
	// kind's container gets for them.
	for _, kind := range volsyncMoverKinds {
		cases = append(cases,
			componentCase{
				name: kind.component + ", rsync mover's capability forbidden", class: oam.RefusalContainerCapability, typ: kind.component, handler: kind.handler,
				props:  props(moverWith("rsync", "sshKeys", "rsync-keys")),
				policy: rcWith(func(p *stubPolicy) { p.forbiddenContainerCaps = []string{"DAC_OVERRIDE"} }),
			},
			componentCase{
				name: kind.component + ", capacity over the maximum", class: oam.RefusalStorageMaximum, typ: kind.component, handler: kind.handler,
				props: props(moverWith("restic", "capacity", "20Gi")),
			},
			componentCase{
				name: kind.component + ", cache capacity over the maximum", class: oam.RefusalStorageMaximum, typ: kind.component, handler: kind.handler,
				props: props(moverWith("restic", "cacheCapacity", "20Gi")),
			},
			componentCase{
				name: kind.component + ", mover over the memory maximum", class: oam.RefusalResourceMaximum, typ: kind.component, handler: kind.handler,
				props: props(moverWith("rsync", "moverResources", map[string]any{"requests": map[string]any{"memory": "2Gi"}})),
			},
			componentCase{
				name: kind.component + ", mover hostProcess", class: oam.RefusalPrivileged, typ: kind.component, handler: kind.handler,
				props: props(moverWith("rclone", "moverSecurityContext", map[string]any{"windowsOptions": map[string]any{"hostProcess": true}})),
			},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := tc.policy
			if policy == nil {
				policy = rcStrict
			}
			_, err := pvTransform(tc.typ, tc.handler, tc.props(t), policy())
			rcWantClass(t, err, tc.class)
		})
	}
}

// TestPolicyRefusalClass_PostgresqlStorageFallback: postgresql's 1Gi storage
// fallback is held to the policy maximum by the post-policy step its rule
// attaches, after ApplyPolicy. Its refusal is the component's violation with
// the storage class, in the text it had as a transform error.
func TestPolicyRefusalClass_PostgresqlStorageFallback(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterBuiltinComponentLowering(components.PostgresqlRule{})
	tr.RegisterComponent("cnpg-cluster", &components.CnpgClusterHandler{})
	tr.RegisterComponent("cnpg-objectstore", &components.CnpgObjectStoreHandler{})
	tr.RegisterComponent("cnpg-pooler", &components.CnpgPoolerHandler{})
	tr.RegisterComponent("cnpg-database", &components.CnpgDatabaseHandler{})
	tr.RegisterComponent("cnpg-scheduledbackup", &components.CnpgScheduledBackupHandler{})
	tr.RegisterPolicy("dependency", &policies.DependencyHandler{})
	tr.RegisterPolicy("placement", &policies.PlacementHandler{})
	build := func(props map[string]any) error {
		_, err := tr.Transform(&oam.Application{
			APIVersion: oam.SupportedAPIVersion,
			Kind:       "Application",
			Metadata:   oam.Metadata{Name: "myapp", Namespace: "demo"},
			Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: "postgresql", Properties: props}}},
		}, oam.TransformContext{Namespace: "demo", Policy: &stubPolicy{maxStorageSize: "512Mi"}})
		return err
	}

	err := build(map[string]any{})
	rcWantClass(t, err, oam.RefusalStorageMaximum)
	if want := `component "web": storageSize "1Gi" exceeds enforced maximum "512Mi"`; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	// The control: with a size under the maximum authored, the same document
	// builds, so the refusal above is the fallback's.
	if err := build(map[string]any{"storageSize": "256Mi"}); err != nil {
		t.Errorf("an authored size under the maximum: %v, want the document to build", err)
	}
}

// TestPolicyRefusalClass_Unclassified: an ApplyPolicy error that is no refusal
// by the policy is the component's violation with the unclassified value, and
// its cause chain holds no refusal: the library's own rules on an object, and
// a maximum of the policy that does not parse.
func TestPolicyRefusalClass_Unclassified(t *testing.T) {
	cases := []struct {
		name   string
		object string
		policy rcPolicy
		want   string
	}{
		{
			name:   "ephemeral container",
			object: ptDeployment(htPlainPod + "ephemeralContainers:\n  - name: debug\n    image: registry.example/team/debug:1.0.0\n"),
			want:   "ephemeralContainers: not supported",
		},
		{
			name:   "image without a tag or digest",
			object: ptDeployment("containers:\n  - name: app\n    image: registry.example/team/app\n"),
			want:   "no tag or digest specified",
		},
		{
			name:   "a maximum of the policy that does not parse",
			object: ptDeployment(rcCPULimit),
			policy: rcWith(func(p *stubPolicy) { p.maxCPU = "plenty" }),
			want:   `invalid enforced max cpu limit value "plenty"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := tc.policy
			if policy == nil {
				policy = rcStrict
			}
			_, err := mfTransform("manifests", mfInline(tc.object), policy())
			rcWantClass(t, err, oam.RefusalUnclassified)
			if err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q lacks %q: the case did not reach the failure it names", err, tc.want)
			}
		})
	}
}

// TestPolicyRefusalClass_PolicyDefaultsThatDisagree: a policy whose default
// request is above its own default limit is a defect of the policy, as a
// maximum that does not parse is. The document authors neither value, so no
// authored value caused it: the violation is unclassified and holds no refusal.
func TestPolicyRefusalClass_PolicyDefaultsThatDisagree(t *testing.T) {
	policy := rcWith(func(p *stubPolicy) { p.defaultCPURequest, p.defaultCPULimit = "1", "500m" })
	_, err := pvTransform(roleMemberType, &components.RoleDeploymentHandler{},
		map[string]any{"image": "registry.example/team/app:1.0.0"}, policy())
	rcWantClass(t, err, oam.RefusalUnclassified)
	if want := "the policy's default cpu request"; err != nil && !strings.Contains(err.Error(), want) {
		t.Errorf("error %q lacks %q: the case did not reach the failure it names", err, want)
	}
}
