package kurel

import (
	"strings"
	"testing"
)

// The `ingress`, `httproute` and `volsync` traits resolve their one object's
// name under their roles (`ingress`, `httproute`,
// `volsync-replicationsource`); the `cilium-networkpolicy` trait names
// its object itself, under no role, and claims the name
// (oam.Trait.ClaimObjectName). Either way a second owner of that object is
// refused with both named.

const (
	claimIngressTrait = `        - type: ingress
          properties:
            rules:
              - host: shop.example.com
                paths:
                  - path: /
`
	claimHTTPRouteTrait = `        - type: httproute
          properties:
            parentRefs:
              - name: gw
            rules:
              - backendRefs:
                  - port: 8080
`
	// claimVolSyncTrait backs up claim "data": its ReplicationSource's default
	// name is "data-backup", whichever component carries it.
	claimVolSyncTrait = `        - type: volsync
          properties:
            sourcePVC: data
            schedule: "0 2 * * *"
`
	// claimMonitoringTrait scrapes the component's Service: its VMServiceScrape's
	// default name is the component's own.
	claimMonitoringTrait = `        - type: monitoring
          properties:
            interval: 30s
`
)

// onHost returns the route trait on a host name of its own, so that two routes
// of an application do not claim one address.
func onHost(trait, host string) string {
	if strings.Contains(trait, "- type: httproute") {
		return trait + "            hostnames: [" + host + "]\n"
	}
	return strings.Replace(trait, "shop.example.com", host, 1)
}

// claimCiliumTrait is a cilium-networkpolicy trait, whose `name` is required.
func claimCiliumTrait(name string) string {
	return `        - type: cilium-networkpolicy
          properties:
            name: ` + name + `
            endpointSelector: {}
            ingress:
              - fromEndpoints:
                  - matchLabels:
                      app: frontend
`
}

// claimWorkload is a webservice component carrying traits.
func claimWorkload(name, traits string) string {
	return `    - name: ` + name + `
      type: webservice
      properties:
        image: ghcr.io/example/` + name + `:v1.0.0
        port: 8080
      traits:
` + traits
}

// buildErr builds components with the test cluster profile and returns the
// build's own verdict.
func buildErr(t *testing.T, components string) error {
	t.Helper()
	_, err := buildWithProfile(t, duplicateApp(components, "", ""), testClusterYAML)
	return err
}

func TestTraitObjectClaim_TwoTraitsNameOneObject(t *testing.T) {
	for _, tc := range []struct {
		name          string
		web, api, off string // web's trait, api's trait, and web's trait under a name of its own
		want          string
	}{
		{
			name: "ingress",
			web:  onHost(claimIngressTrait, "web.example.com") + "            name: api-ingress\n", api: claimIngressTrait,
			off: onHost(claimIngressTrait, "web.example.com"),
			want: `name collision: Ingress.networking.k8s.io "default/api-ingress" is named by ` +
				`component "web" traits[0] "ingress" (role "ingress", set by name) and by ` +
				`component "api" traits[0] "ingress" (role "ingress", its default); give one of them another name`,
		},
		{
			name: "httproute",
			web:  onHost(claimHTTPRouteTrait, "web.example.com") + "            name: api-httproute\n", api: claimHTTPRouteTrait,
			off: onHost(claimHTTPRouteTrait, "web.example.com"),
			want: `name collision: HTTPRoute.gateway.networking.k8s.io "default/api-httproute" is named by ` +
				`component "web" traits[0] "httproute" (role "httproute", set by name) and by ` +
				`component "api" traits[0] "httproute" (role "httproute", its default); give one of them another name`,
		},
		{
			// The default is the claim's, not the component's: two components
			// backing up one claim name one ReplicationSource unless one sets `name`.
			name: "volsync",
			web:  claimVolSyncTrait, api: claimVolSyncTrait,
			off: claimVolSyncTrait + "            name: web-data-backup\n",
			want: `name collision: ReplicationSource.volsync.backube "default/data-backup" is named by ` +
				`component "web" traits[0] "volsync" (role "volsync-replicationsource", its default) and by ` +
				`component "api" traits[0] "volsync" (role "volsync-replicationsource", its default); give one of them another name`,
		},
		{
			name: "monitoring",
			web:  claimMonitoringTrait + "            scrapeName: api\n", api: claimMonitoringTrait,
			off: claimMonitoringTrait,
			want: `name collision: VMServiceScrape.operator.victoriametrics.com "default/api" is named by ` +
				`component "web" traits[0] "monitoring" (role "monitoring-scrape", set by scrapeName) and by ` +
				`component "api" traits[0] "monitoring" (role "monitoring-scrape", its default); give one of them another name`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := buildErr(t, claimWorkload("web", tc.off)+claimWorkload("api", tc.api)); err != nil {
				t.Fatalf("two names: %v, want two components with the same trait accepted", err)
			}
			err := buildErr(t, claimWorkload("web", tc.web)+claimWorkload("api", tc.api))
			if err == nil {
				t.Fatalf("two traits naming one object were accepted, want %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v\nwant it to contain %q", err, tc.want)
			}
		})
	}
}

// TestTraitObjectClaim_SameCiliumNameTwiceOnOneComponent: a
// `cilium-networkpolicy` trait's object is named after its component, so only
// two traits of one component can ask for one name.
func TestTraitObjectClaim_SameCiliumNameTwiceOnOneComponent(t *testing.T) {
	err := buildErr(t, claimWorkload("web", claimCiliumTrait("allow-frontend")+claimCiliumTrait("allow-frontend")))
	const want = `name collision: CiliumNetworkPolicy.cilium.io "default/web-allow-frontend" is named by ` +
		`component "web" traits[0] "cilium-networkpolicy" (its own object, set by name) and by ` +
		`component "web" traits[1] "cilium-networkpolicy" (its own object, set by name); give one of them another name`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v\nwant it to contain %q", err, want)
	}
}

// TestTraitObjectClaim_SameTraitTwiceOnOneComponent: the two default names of
// two traits of one type on one component are one name, and the claim says
// which two traits, where the generated objects alone say only that there are
// two.
func TestTraitObjectClaim_SameTraitTwiceOnOneComponent(t *testing.T) {
	err := buildErr(t, claimWorkload("web", claimIngressTrait+claimIngressTrait))
	const want = `name collision: Ingress.networking.k8s.io "default/web-ingress" is named by ` +
		`component "web" traits[0] "ingress" (role "ingress", its default) and by ` +
		`component "web" traits[1] "ingress" (role "ingress", its default); give one of them another name`
	if err == nil {
		t.Fatalf("two ingress traits under one default name were accepted, want %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v\nwant it to contain %q", err, want)
	}
	// A `name` sets them apart.
	named := onHost(claimIngressTrait, "internal.example.com") + "            name: web-internal\n"
	if err := buildErr(t, claimWorkload("web", claimIngressTrait+named)); err != nil {
		t.Errorf("a named second ingress trait: %v, want it accepted", err)
	}
}
