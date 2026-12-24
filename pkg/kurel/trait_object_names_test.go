package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// An object a configmap, secret, pvc, certificate or cilium-networkpolicy trait
// creates is named `<component>-<trait name>` (go-kure/launcher#2075), and a
// property that refers to an object is written with that whole name.

// traitNamesProfile is testClusterYAML with the issuer class the certificate
// trait needs.
const traitNamesProfile = testClusterYAML + `    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public]}
`

// namedTraits is one trait of each of the five types, under names every
// component can use.
const namedTraits = `        - type: configmap
          properties:
            name: config
            mountPath: /etc/config
            data:
              key: value
        - type: secret
          properties:
            name: db
            stringData:
              key: value
        - type: pvc
          properties:
            name: data
            size: 1Gi
        - type: certificate
          properties:
            name: tls
            dnsNames:
              - shop.example.com
        - type: cilium-networkpolicy
          properties:
            name: allow
            endpointSelector: {}
            ingress:
              - fromEndpoints:
                  - matchLabels:
                      app: frontend
`

// mountingWorkload is a webservice component that mounts its own claim by the
// claim's whole name and carries namedTraits.
func mountingWorkload(name string) string {
	return `    - name: ` + name + `
      type: webservice
      properties:
        image: ghcr.io/example/app:v1.0.0
        port: 8080
        volumes:
          - name: data
            type: pvc
            mountPath: /data
            claimName: ` + name + `-data
      traits:
` + namedTraits
}

// buildTraitNames builds components as the application appName and returns the
// documents of the output.
func buildTraitNames(t *testing.T, appName, components string) []map[string]any {
	t.Helper()
	app := strings.Replace(duplicateApp(components, "", ""), "name: my-app", "name: "+appName, 1)
	docs, _, err := buildPVCDocsWithProfile(t, app, traitNamesProfile)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return docs
}

// objectKeys lists every document as "Kind/name".
func objectKeys(docs []map[string]any) []string {
	var keys []string
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		kind, _ := d["kind"].(string)
		name, _ := meta["name"].(string)
		keys = append(keys, kind+"/"+name)
	}
	slices.Sort(keys)
	return keys
}

// podVolumes returns what each volume of the named Deployment refers to, keyed
// by the volume's name.
func podVolumes(t *testing.T, docs []map[string]any, deployment string) map[string]string {
	t.Helper()
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		if d["kind"] != "Deployment" || meta["name"] != deployment {
			continue
		}
		spec, _ := d["spec"].(map[string]any)
		template, _ := spec["template"].(map[string]any)
		pod, _ := template["spec"].(map[string]any)
		volumes, _ := pod["volumes"].([]any)
		out := map[string]string{}
		for _, raw := range volumes {
			v, _ := raw.(map[string]any)
			name, _ := v["name"].(string)
			for source, field := range map[string]string{"configMap": "name", "secret": "secretName", "persistentVolumeClaim": "claimName"} {
				if ref, ok := v[source].(map[string]any); ok {
					out[name], _ = ref[field].(string)
				}
			}
		}
		return out
	}
	t.Fatalf("no Deployment %q in %v", deployment, objectKeys(docs))
	return nil
}

func TestTraitObjectNames_TwoComponentsOneTraitName(t *testing.T) {
	docs := buildTraitNames(t, "my-app", mountingWorkload("web")+mountingWorkload("api"))
	keys := objectKeys(docs)
	for _, component := range []string{"web", "api"} {
		for _, want := range []string{
			"ConfigMap/" + component + "-config",
			"Secret/" + component + "-db",
			"PersistentVolumeClaim/" + component + "-data",
			"Certificate/" + component + "-tls",
			"CiliumNetworkPolicy/" + component + "-allow",
		} {
			if !slices.Contains(keys, want) {
				t.Errorf("no %s in %v", want, keys)
			}
		}
		// The volume keeps the trait's short name; what it refers to is the
		// component's own object.
		got := podVolumes(t, docs, component)
		if got["config"] != component+"-config" || got["data"] != component+"-data" {
			t.Errorf("volumes of %s = %v, want its own config and data", component, got)
		}
	}
	for _, d := range docs {
		if d["kind"] != "Certificate" {
			continue
		}
		meta, _ := d["metadata"].(map[string]any)
		spec, _ := d["spec"].(map[string]any)
		if spec["secretName"] != meta["name"] {
			t.Errorf("Certificate %v writes Secret %v, want one name for both", meta["name"], spec["secretName"])
		}
	}
}

func TestTraitObjectNames_TwoApplicationsShareNoObject(t *testing.T) {
	shop := objectKeys(buildTraitNames(t, "shop", mountingWorkload("shop-api")))
	blog := objectKeys(buildTraitNames(t, "blog", mountingWorkload("blog-api")))
	for _, key := range shop {
		if slices.Contains(blog, key) {
			t.Errorf("both applications hold %s", key)
		}
	}
}

// A reference is written as it stands: the whole name reaches the trait's
// object, and the trait's short name is not rewritten to it.
func TestTraitObjectNames_ReferencesStayAsWritten(t *testing.T) {
	component := func(prefix string) string {
		return `    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 8080
        volumes:
          - name: data
            type: pvc
            mountPath: /data
            claimName: ` + prefix + `data
        envFrom:
          - secretRef:
              name: ` + prefix + `db
      traits:
        - type: pvc
          properties:
            name: data
            size: 1Gi
        - type: secret
          properties:
            name: db
            stringData:
              key: value
        - type: configmap
          properties:
            name: config
            data:
              key: value
        - type: volume
          properties:
            name: extra
            type: configMap
            configMapName: ` + prefix + `config
            mountPath: /extra
        - type: volsync
          properties:
            sourcePVC: ` + prefix + `data
            schedule: "0 2 * * *"
`
	}
	for _, prefix := range []string{"api-", ""} {
		docs := buildTraitNames(t, "my-app", component(prefix))
		got := podVolumes(t, docs, "api")
		if got["data"] != prefix+"data" || got["extra"] != prefix+"config" {
			t.Errorf("volumes = %v, want the references as written with prefix %q", got, prefix)
		}
		out := objectKeys(docs)
		for _, want := range []string{"PersistentVolumeClaim/api-data", "Secret/api-db", "ConfigMap/api-config", "ReplicationSource/" + prefix + "data-backup"} {
			if !slices.Contains(out, want) {
				t.Errorf("prefix %q: no %s in %v", prefix, want, out)
			}
		}
	}
}

// Under a Flux namespace the ConfigMap a HelmRelease reads follows it, and it
// is read by its whole name.
func TestTraitObjectNames_FluxReadByWholeName(t *testing.T) {
	for reference, want := range map[string]string{"c-vals": fluxNSTarget, "vals": "default"} {
		got := fluxNSObjects(t, fluxNSComponent(t, "c", "helmrelease",
			map[string]any{"valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": reference}}},
			configMapTrait("vals")))
		if got["ConfigMap/c-vals"] != want {
			t.Errorf("valuesFrom %q: ConfigMap/c-vals in %q, want %q (%v)", reference, got["ConfigMap/c-vals"], want, got)
		}
	}
}

// The claim, the helm values ConfigMap and the secretValues Secret are made by
// built-in rules under names of their own, which stay whole.
func TestTraitObjectNames_RuleMadeNamesStayWhole(t *testing.T) {
	docs := buildTraitNames(t, "my-app", `    - name: my-web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
        volumes:
          - name: data
            type: pvc
            mountPath: /data
            size: 1Gi
    - name: pod-info
      type: helm
      properties:
        chart: podinfo
        version: "6.7.1"
        source:
          kind: HelmRepository
          name: podinfo
        valuesMode: configMap
        values:
          replicaCount: 2
        secretValues:
          auth:
            password: example
`)
	keys := objectKeys(docs)
	if !slices.Contains(keys, "PersistentVolumeClaim/my--web-data") {
		t.Errorf("no claim my--web-data in %v", keys)
	}
	if got := podVolumes(t, docs, "my-web")["data"]; got != "my--web-data" {
		t.Errorf("volume data refers to %q, want my--web-data", got)
	}
	var reads []string
	for _, d := range docs {
		if d["kind"] != "HelmRelease" {
			continue
		}
		spec, _ := d["spec"].(map[string]any)
		from, _ := spec["valuesFrom"].([]any)
		for _, raw := range from {
			ref, _ := raw.(map[string]any)
			kind, _ := ref["kind"].(string)
			name, _ := ref["name"].(string)
			reads = append(reads, kind+"/"+name)
		}
	}
	if len(reads) != 2 || !strings.HasPrefix(reads[0], "ConfigMap/pod-info-values-") ||
		!strings.HasPrefix(reads[1], "Secret/pod-info-secret-values-") {
		t.Fatalf("valuesFrom = %v, want the values ConfigMap and the secretValues Secret", reads)
	}
	for _, read := range reads {
		if !slices.Contains(keys, read) {
			t.Errorf("valuesFrom reads %s, which is not in %v", read, keys)
		}
	}
}

func TestTraitObjectNames_Refusals(t *testing.T) {
	one := func(name, traits string) string { return claimWorkload(name, traits) }
	configMap := func(name string) string {
		return "        - type: configmap\n          properties:\n            name: " + name + "\n            data:\n              key: value\n"
	}
	for _, tc := range []struct {
		name, components, want string
	}{
		{
			name:       "secretName is gone from certificate",
			components: one("web", "        - type: certificate\n          properties:\n            name: tls\n            secretName: web-tls\n            dnsNames: [shop.example.com]\n"),
			want:       `secretName`,
		},
		{
			name:       "no document sets a trait's object name",
			components: one("web", configMap("config")+"            objectName: config\n"),
			want:       `objectName`,
		},
		{
			name:       "two traits of one kind and name",
			components: one("web", configMap("config")+configMap("config")),
			want:       `name collision: ConfigMap "default/web-config"`,
		},
		{
			name:       "a component named as the object is",
			components: one("api-config", "        []\n") + one("api", configMap("config")),
			want:       `name collision`,
		},
		{
			name: "a claim the component's own volume made",
			components: `    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 8080
        volumes:
          - name: data
            type: pvc
            mountPath: /data
            size: 1Gi
      traits:
        - type: pvc
          properties:
            name: data
            size: 1Gi
`,
			want: `name collision: PersistentVolumeClaim "default/api-data"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, duplicateApp(tc.components, "", ""), traitNamesProfile)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// A name too long for an object is shortened with a digest, like every name
// launcher composes, and two long names stay two.
func TestTraitObjectNames_LongNameIsShortened(t *testing.T) {
	component := strings.Repeat("a", 240)
	got := fluxNSObjects(t, fluxNSComponent(t, component, "configmap", nil,
		configMapTrait(strings.Repeat("b", 30)), configMapTrait(strings.Repeat("c", 30))))
	var long []string
	for key := range got {
		name, found := strings.CutPrefix(key, "ConfigMap/")
		if found && name != component {
			long = append(long, name)
		}
	}
	if len(long) != 2 {
		t.Fatalf("ConfigMaps of the traits = %v, want two", long)
	}
	for _, name := range long {
		if len(name) > oam.ShortenLimitSubdomain || !strings.HasPrefix(name, "aaaa") {
			t.Errorf("name of %d characters, want the component's name shortened: %s", len(name), name)
		}
	}
}
