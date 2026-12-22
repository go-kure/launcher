package components

import (
	"cmp"
	"fmt"
	"go/ast"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/blang/semver/v4"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// thanosRulerGateFiles are the files of the operator's package pkg/thanos in
// the excerpt, its tests aside.
func thanosRulerGateFiles(t *testing.T, src *vendoredPromOp) []string {
	t.Helper()
	var files []string
	for rel := range src.files {
		if dir, name := path.Split(rel); dir == "pkg/thanos/" && !strings.HasSuffix(name, "_test.go") {
			files = append(files, rel)
		}
	}
	if len(files) == 0 {
		t.Fatal("the excerpt holds no file of pkg/thanos/")
	}
	slices.Sort(files)
	return files
}

// thanosRulerGateRows classify the gates of thanosRulerGateFiles one by one.
func thanosRulerGateRows() []gateRow {
	const (
		op  = "pkg/thanos/operator.go"
		sts = "pkg/thanos/statefulset.go"
		cfg = "(*Operator).createOrUpdateRulerConfigSecret"
		mss = "makeStatefulSetSpec"
	)
	gate := func(file, fn, cond string, paths ...string) gateRow {
		return gateRow{file: file, fn: fn, cond: cond, paths: paths}
	}
	return []gateRow{
		// pkg/thanos/operator.go: the remote write configuration, refused
		// below minRemoteWriteVersion; its fields are read at the Prometheus
		// version equivalent to the Thanos one (thanosRulerRemoteWriteGates).
		gate(op, cfg, `version.LT(minRemoteWriteVersion)`, "remoteWrite"),

		// pkg/thanos/statefulset.go: the flags of the thanos-ruler container
		// and its web configuration.
		gate(sts, mss, `version.GTE(semver.MustParse("0.38.0")) && tr.Spec.RuleQueryOffset != nil && len(*tr.Spec.RuleQueryOffset) > 0`, "ruleQueryOffset"),
		gate(sts, mss, `version.GTE(semver.MustParse("0.37.0")) && tr.Spec.RuleConcurrentEval != nil && *tr.Spec.RuleConcurrentEval > 0`, "ruleConcurrentEval"),
		gate(sts, mss, `version.GTE(semver.MustParse("0.30.0")) && tr.Spec.RuleOutageTolerance != nil && len(*tr.Spec.RuleOutageTolerance) > 0`, "ruleOutageTolerance"),
		gate(sts, mss, `version.GTE(semver.MustParse("0.30.0")) && tr.Spec.RuleGracePeriod != nil && len(*tr.Spec.RuleGracePeriod) > 0`, "ruleGracePeriod"),
		gate(sts, mss, `version.GTE(semver.MustParse("0.39.0")) && len(tr.Spec.EnableFeatures) > 0`, "enableFeatures"),
		gate(sts, mss, `version.GTE(minRemoteWriteVersion) && len(tr.Spec.RemoteWrite) > 0`, "remoteWrite"),
		gate(sts, mss, `tr.Spec.Web != nil && tr.Spec.Web.TLSConfig != nil && version.GTE(semver.MustParse("0.21.0"))`, "web.tlsConfig"),
		gate(sts, mss, `tlsMinVersion != "" && version.GTE(semver.MustParse("0.37.0"))`, "grpcServerTlsConfig.minVersion"),
		gate(sts, mss, `len(tls.CipherSuites) > 0 && version.GTE(semver.MustParse("0.42.0"))`, "grpcServerTlsConfig.cipherSuites"),
		gate(sts, mss, `len(tls.Curves) > 0 && version.GTE(semver.MustParse("0.42.0"))`, "grpcServerTlsConfig.curves"),
		gate(sts, mss, `version.GTE(semver.MustParse("0.21.0"))`, "web.tlsConfig", "web.httpConfig"),
		{
			file: sts, fn: mss, cond: `operator.PrometheusVersionForThanos(version).GTE(semver.MustParse(prompkg.GoogleIAMMinVersion))`,
			not: "mounts the credentials of remoteWrite[].googleIAM from the Prometheus equivalent the configuration names them at; the field's gate is the prometheus kind's, moved to Thanos (thanosRulerRemoteWriteGates)",
		},
	}
}

// TestThanosRulerVersionGates_MatchVendoredSource holds thanosRulerVersionGates
// and the default it judges an unset version at to the operator's source:
// every comparison of a version in pkg/thanos is a row at its bound.
func TestThanosRulerVersionGates_MatchVendoredSource(t *testing.T) {
	src := loadVendoredPromOp(t)
	if got := src.stringConst(t, "pkg/operator/defaults.go", "DefaultThanosVersion"); got != prometheusThanosDefaultVersion {
		t.Errorf("the operator's DefaultThanosVersion is %s, prometheusThanosDefaultVersion %s", got, prometheusThanosDefaultVersion)
	}
	holdVersionGates(t, src.versionGates(t, thanosRulerGateFiles(t, src)...), thanosRulerGateRows(), nil,
		idGateEntriesOf(thanosRulerVersionGates), nil, nil)
}

// thanosRulerAzureADMethods are the authentication methods of azureAd, of
// which validateRemoteWriteSpec (pkg/prometheus/operator.go) requires one.
var thanosRulerAzureADMethods = []string{"managedIdentity", "oauth", "sdk", "workloadIdentity"}

// TestThanosRulerPrometheusEquivalents_MatchVendoredSource holds
// thanosRulerPrometheusEquivalents to the operator's table
// (thanosPrometheusEquivalents, pkg/operator/validations.go), and the lookup
// to the operator's: the first entry, in descending Thanos order, at or below
// the version, and the last entry for one below them all.
func TestThanosRulerPrometheusEquivalents_MatchVendoredSource(t *testing.T) {
	src := loadVendoredPromOp(t)
	const rel = "pkg/operator/validations.go"
	file := src.files[rel]
	if file == nil {
		t.Fatalf("the excerpt holds no %s", rel)
	}
	version := func(e ast.Expr) string {
		call, ok := e.(*ast.CallExpr)
		if !ok || src.text(call.Fun) != "semver.MustParse" || len(call.Args) != 1 {
			t.Fatalf("%s: %s is not a call of semver.MustParse with one literal", rel, src.text(e))
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok {
			t.Fatalf("%s: %s is not a call of semver.MustParse with one literal", rel, src.text(e))
		}
		v, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("%s: %s: %v", rel, lit.Value, err)
		}
		return v
	}
	var got []struct{ thanos, prometheus string }
	ast.Inspect(file, func(n ast.Node) bool {
		list, ok := n.(*ast.CompositeLit)
		if !ok || src.text(list.Type) != "[]thanosPrometheusEquivalence" {
			return true
		}
		for _, e := range list.Elts {
			pair, ok := e.(*ast.CompositeLit)
			if !ok || len(pair.Elts) != 2 {
				t.Fatalf("%s: %s is not a pair of versions", rel, src.text(e))
			}
			got = append(got, struct{ thanos, prometheus string }{version(pair.Elts[0]), version(pair.Elts[1])})
		}
		return false
	})
	// The operator looks the pairs up in descending Thanos order: the
	// comparator its init sorts by is held to that, since the table here is
	// ascending whatever the source's order.
	var comparator string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || src.text(call.Fun) != "slices.SortFunc" || len(call.Args) != 2 {
			return true
		}
		if fn, ok := call.Args[1].(*ast.FuncLit); ok && len(fn.Body.List) == 1 {
			comparator = src.text(fn.Body.List[0])
		}
		return true
	})
	if comparator != "return b.thanos.Compare(a.thanos)" {
		t.Errorf("%s: the operator sorts thanosPrometheusEquivalents by %q, not by descending Thanos version; thanosRulerPrometheusAt and the table here assume it does", rel, comparator)
	}
	slices.SortFunc(got, func(a, b struct{ thanos, prometheus string }) int {
		return semver.MustParse(a.thanos).Compare(semver.MustParse(b.thanos))
	})
	if !slices.Equal(got, thanosRulerPrometheusEquivalents) {
		t.Errorf("the operator's thanosPrometheusEquivalents is %v; thanosRulerPrometheusEquivalents holds %v", got, thanosRulerPrometheusEquivalents)
	}
	var lookup *ast.FuncDecl
	for _, d := range file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && funcName(fd) == "PrometheusVersionForThanos" {
			lookup = fd
		}
	}
	if lookup == nil || len(lookup.Body.List) != 2 {
		t.Fatalf("%s: PrometheusVersionForThanos is not one loop and a return", rel)
	}
	loop, ok := lookup.Body.List[0].(*ast.RangeStmt)
	if !ok || len(loop.Body.List) != 1 {
		t.Fatalf("%s: PrometheusVersionForThanos does not start with a loop of one test", rel)
	}
	test, ok := loop.Body.List[0].(*ast.IfStmt)
	if !ok || src.text(loop.X) != "thanosPrometheusEquivalents" || src.text(test.Cond) != "version.GTE(e.thanos)" ||
		len(test.Body.List) != 1 || src.text(test.Body.List[0]) != "return e.prometheus" {
		t.Errorf("%s: PrometheusVersionForThanos does not return the entry of the first Thanos version at or below its own", rel)
	}
	if got, want := src.text(lookup.Body.List[1]), "return thanosPrometheusEquivalents[len(thanosPrometheusEquivalents)-1].prometheus"; got != want {
		t.Errorf("%s: PrometheusVersionForThanos ends with %s, not %s", rel, got, want)
	}
}

// TestThanosRulerRemoteWriteGates_FollowPrometheus holds the remote write
// gates of the kind to the prometheus kind's table, moved through the
// operator's equivalence of Thanos and Prometheus versions: each gate of a
// remote write field of the prometheus kind is a gate here at the least
// Thanos version whose equivalent reaches its minimum, none where every
// version a remote write is accepted at does, and a row of
// thanosRulerNeverReadFields where no equivalent does; a ceiling of the
// prometheus kind below every equivalent is one too.
func TestThanosRulerRemoteWriteGates_FollowPrometheus(t *testing.T) {
	table := thanosRulerPrometheusEquivalents
	equivalent := func(thanos string) semver.Version {
		out := semver.MustParse(table[0].prometheus)
		for _, e := range table {
			if semver.MustParse(thanos).GTE(semver.MustParse(e.thanos)) {
				out = semver.MustParse(e.prometheus)
			}
		}
		return out
	}
	gates := map[string]idGate[monitoringv1.ThanosRulerSpec]{}
	for _, g := range thanosRulerRemoteWriteGates {
		gates[cmp.Or(g.id, g.gate.path)] = g
	}
	never := map[string]thanosRulerNeverRead{}
	for _, f := range thanosRulerNeverReadFields {
		never[f.path] = f
	}
	checked := 0
	for _, g := range prometheusVersionGates {
		if !strings.HasPrefix(g.gate.path, "remoteWrite[]") {
			continue
		}
		checked++
		id := cmp.Or(g.id, g.gate.path)
		least := ""
		for _, e := range table {
			if equivalent(e.thanos).GTE(semver.MustParse(g.gate.minimum)) {
				least = e.thanos
				break
			}
		}
		own, hasGate := gates[id]
		delete(gates, id)
		switch {
		case least == "":
			f, listed := never[g.gate.path]
			delete(never, g.gate.path)
			want := thanosRulerRemoteWriteDropped
			if g.gate.below == promRefused {
				want = thanosRulerRefused
			}
			switch {
			case hasGate:
				t.Errorf("%s: no Thanos version reaches Prometheus %s, and a gate holds it at %s", id, g.gate.minimum, own.gate.minimum)
			case !listed:
				t.Errorf("%s: no Thanos version reaches Prometheus %s, and thanosRulerNeverReadFields does not list it", id, g.gate.minimum)
			case f.below != want:
				t.Errorf("%s: the prometheus kind says the operator %q; the never-read row says %q, not %q", id, g.gate.below, f.below, want)
			}
		case least == table[0].thanos:
			if hasGate {
				t.Errorf("%s: read at every Thanos version a remote write is accepted at, and a gate holds it at %s", id, own.gate.minimum)
			}
		case !hasGate:
			t.Errorf("%s: read from Prometheus %s, so from Thanos %s, and no gate holds it", id, g.gate.minimum, least)
		default:
			if own.gate.minimum != least {
				t.Errorf("%s: the gate reads it from Thanos %s; Prometheus %s is reached from %s", id, own.gate.minimum, g.gate.minimum, least)
			}
			if own.gate.path != g.gate.path {
				t.Errorf("%s: the gate is of %s, the prometheus kind's of %s", id, own.gate.path, g.gate.path)
			}
			switch g.gate.below {
			case promKeyDropped:
				want := thanosRulerRemoteWriteDropped
				if own.gate.path == "remoteWrite[].azureAd" {
					want = thanosRulerAzureADBelow
				}
				if own.gate.below != want {
					t.Errorf("%s: the gate says the operator %q, not %q", id, own.gate.below, want)
				}
			case promRefused:
				if own.gate.below != thanosRulerRefused {
					t.Errorf("%s: the gate says the operator %q, not %q", id, own.gate.below, thanosRulerRefused)
				}
			default:
				if strings.Contains(own.gate.below, "Prometheus") {
					t.Errorf("%s: the gate says the operator %q, which names Prometheus", id, own.gate.below)
				}
			}
		}
	}
	if checked < 20 {
		t.Errorf("the prometheus kind holds %d remote write gates, want at least 20: the walk no longer reaches them", checked)
	}
	for id := range gates {
		t.Errorf("%s: the kind holds a remote write gate the prometheus kind does not", id)
	}
	for _, c := range prometheusVersionCeilings {
		if !strings.HasPrefix(c.path, "remoteWrite[]") || semver.MustParse(c.maximum).GT(equivalent(table[0].thanos)) {
			continue
		}
		f, listed := never[c.path]
		delete(never, c.path)
		switch {
		case !listed:
			t.Errorf("%s: the prometheus kind reads it only below Prometheus %s, under every equivalent, and thanosRulerNeverReadFields does not list it", c.path, c.maximum)
		case f.below != thanosRulerRemoteWriteDropped:
			t.Errorf("%s: the never-read row says the operator %q, not %q", c.path, f.below, thanosRulerRemoteWriteDropped)
		}
	}
	for p := range never {
		t.Errorf("%s: thanosRulerNeverReadFields lists it, and no gate or ceiling of the prometheus kind does", p)
	}
}

// thanosRulerNeverReadFixtures author each field of
// thanosRulerNeverReadFields in a remote write entry the version gates admit
// at v0.32.0 and later.
func thanosRulerNeverReadFixtures() map[string]map[string]any {
	type m = map[string]any
	rw := func(extra m) m {
		e := m{"url": "https://metrics.example.com/api/v1/write"}
		maps.Copy(e, extra)
		return m{"remoteWrite": []any{e}}
	}
	managed := m{"clientId": "00000000-0000-0000-0000-000000000000"}
	return map[string]map[string]any{
		"remoteWrite[].azureAd.workloadIdentity": rw(m{"azureAd": m{"cloud": "AzurePublic", "workloadIdentity": m{
			"clientId": "00000000-0000-0000-0000-000000000000", "tenantId": "00000000-0000-0000-0000-000000000001",
		}}}),
		"remoteWrite[].azureAd.scope":             rw(m{"azureAd": m{"managedIdentity": managed, "scope": "https://monitor.azure.com/.default"}}),
		"remoteWrite[].queueConfig.maxRetries":    rw(m{"queueConfig": m{"maxRetries": 3}}),
		"remoteWrite[].mode":                      rw(m{"mode": "None"}),
		"remoteWrite[].queueConfig.shardByLabels": rw(m{"queueConfig": m{"shardByLabels": []any{"cluster"}}}),
		"remoteWrite[].sigv4.externalId": rw(m{"sigv4": m{
			"region": "eu-west-1", "roleArn": "arn:aws:iam::123456789012:role/metrics", "externalId": "payments",
		}}),
	}
}

// TestThanosRulerNeverRead_Refused: each field of thanosRulerNeverReadFields
// is refused at every version from v0.32.0 on, where the gates admit its
// fixture, the default included, naming the path and its own text of what the
// operator does; below thanosRulerMinRemoteWrite the gate of remoteWrite is
// refused instead, as the operator refuses the entries before it reads them,
// with azureAd's where the fixture authors one (refuseVersionMisses), and a
// version the operator cannot parse is left to it. Beside an entry the
// operator refuses for a managed identity without a client id, that gate is
// refused instead, as the ruler writes nothing there; beside a field the
// operator drops (enableFeatures below v0.39.0), it is refused itself, as a
// workloadIdentity whose drop leaves no method gets the object refused, where
// the ruler would not run without the flag. The entry without it
// builds, and so does an externalId without a roleArn, which the API server
// refuses (thanosRulerRulesLeft).
func TestThanosRulerNeverRead_Refused(t *testing.T) {
	fixtures := thanosRulerNeverReadFixtures()
	unset := map[string]func(entry map[string]any){
		"remoteWrite[].azureAd.workloadIdentity": func(e map[string]any) {
			e["azureAd"] = map[string]any{"managedIdentity": map[string]any{"clientId": "00000000-0000-0000-0000-000000000000"}}
		},
		"remoteWrite[].azureAd.scope":             func(e map[string]any) { delete(e["azureAd"].(map[string]any), "scope") },
		"remoteWrite[].sigv4.externalId":          func(e map[string]any) { delete(e["sigv4"].(map[string]any), "externalId") },
		"remoteWrite[].queueConfig.maxRetries":    func(e map[string]any) { delete(e, "queueConfig") },
		"remoteWrite[].mode":                      func(e map[string]any) { delete(e, "mode") },
		"remoteWrite[].queueConfig.shardByLabels": func(e map[string]any) { delete(e, "queueConfig") },
	}
	for _, f := range thanosRulerNeverReadFields {
		props, ok := fixtures[f.path]
		delete(fixtures, f.path)
		t.Run(f.path, func(t *testing.T) {
			if !ok || unset[f.path] == nil {
				t.Fatalf("no fixture authors %s", f.path)
			}
			want := fmt.Sprintf("%s: the Prometheus operator does not pass it to Thanos at any version: it %s; leave %s unset", f.path, f.below, f.path)
			if f.path == "remoteWrite[].azureAd.workloadIdentity" {
				// The fixture names no other method, so the remedy depends on
				// the version (TestThanosRulerWorkloadIdentityOnly_Remedy).
				want = fmt.Sprintf("%s: the Prometheus operator does not pass it to Thanos at any version: it %s; ", f.path, f.below)
			}
			for _, version := range []string{"", "v0.32.0", "v0.42.4", "v1.0.0"} {
				if err := trBuild(props, version); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("at %q: err = %v, want one mentioning %q", version, err, want)
				}
			}
			below := "remoteWrite: read by the Prometheus operator only for Thanos 0.24.0 and later"
			if _, azure := props["remoteWrite"].([]any)[0].(map[string]any)["azureAd"]; azure {
				below = "version: refused: fields outside their versions at version v0.23.0: remoteWrite (read from Thanos 0.24.0), remoteWrite[].azureAd (read from Thanos 0.32.0); "
			}
			// An azureAd with workloadIdentity alone is refused first, at every
			// version, since no version clears it.
			if workloadOnly := f.path == "remoteWrite[].azureAd.workloadIdentity"; workloadOnly {
				if err := trBuild(props, "v0.23.0"); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("at v0.23.0: err = %v, want one mentioning %q", err, want)
				}
			} else if err := trBuild(props, "v0.23.0"); err == nil || !strings.HasPrefix(err.Error(), below) {
				t.Errorf("at v0.23.0: err = %v, want the gate of remoteWrite, with azureAd's where it is authored", err)
			}
			if err := trBuild(props, "main"); err != nil {
				t.Errorf("at an unparsable version: err = %v, want it left to the operator", err)
			}
			beside := map[string]any{"remoteWrite": append(slices.Clone(props["remoteWrite"].([]any)), map[string]any{
				"url": "https://metrics.example.com/api/v1/write", "azureAd": map[string]any{"managedIdentity": map[string]any{}},
			})}
			wantBeside := "remoteWrite[].azureAd.managedIdentity: read by the Prometheus operator only for Thanos 0.40.0 and later"
			if f.path == "remoteWrite[].azureAd.workloadIdentity" {
				wantBeside = want // refused first, at every version
			}
			if err := trBuild(beside, "v0.39.0"); err == nil || !strings.Contains(err.Error(), wantBeside) {
				t.Errorf("beside a managed identity without a client id at v0.39.0: err = %v, want %q", err, wantBeside)
			}
			flagged := maps.Clone(props)
			flagged["enableFeatures"] = []any{"promql-experimental-functions"}
			if err := trBuild(flagged, "v0.38.0"); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("with enableFeatures, dropped at v0.38.0: err = %v, want one mentioning %q", err, want)
			}
			entry := maps.Clone(props["remoteWrite"].([]any)[0].(map[string]any))
			for k, v := range entry {
				if inner, isMap := v.(map[string]any); isMap {
					entry[k] = maps.Clone(inner)
				}
			}
			unset[f.path](entry)
			if err := trBuild(map[string]any{"remoteWrite": []any{entry}}, ""); err != nil {
				t.Errorf("without it: err = %v, want it built", err)
			}
		})
	}
	for p := range fixtures {
		t.Errorf("a fixture authors %s, which thanosRulerNeverReadFields does not list", p)
	}
	noRole := map[string]any{"remoteWrite": []any{map[string]any{
		"url": "https://metrics.example.com/api/v1/write", "sigv4": map[string]any{"region": "eu-west-1", "externalId": "payments"},
	}}}
	if err := trBuild(noRole, ""); err != nil {
		t.Errorf("an externalId without a roleArn: err = %v, want it left to the API server", err)
	}
	// A workloadIdentity on one entry is refused ahead of a scope on an
	// earlier one: the operator refuses the object for the workloadIdentity at
	// reconcile, so the ruler does not write, with or without the scope.
	scopeThenWorkload := map[string]any{"remoteWrite": []any{
		map[string]any{"url": "https://metrics.example.com/api/v1/write", "azureAd": map[string]any{
			"cloud": "AzurePublic", "scope": "https://monitor.azure.com/.default",
			"managedIdentity": map[string]any{"clientId": "00000000-0000-0000-0000-000000000000"},
		}},
		map[string]any{"url": "https://metrics.example.com/api/v1/write", "azureAd": map[string]any{
			"cloud": "AzurePublic", "workloadIdentity": map[string]any{
				"clientId": "00000000-0000-0000-0000-000000000000", "tenantId": "00000000-0000-0000-0000-000000000000",
			},
		}},
	}}
	if err := trBuild(scopeThenWorkload, ""); err == nil || !strings.HasPrefix(err.Error(), "remoteWrite[].azureAd.workloadIdentity: ") {
		t.Errorf("a scope ahead of a workloadIdentity-only azureAd: err = %v, want the workloadIdentity refused", err)
	}
}

// TestThanosRulerWorkloadIdentityOnly_Remedy: an azureAd whose only method is
// workloadIdentity is told the methods that take its place, from the version
// that reads azureAd.
func TestThanosRulerWorkloadIdentityOnly_Remedy(t *testing.T) {
	props := thanosRulerNeverReadFixtures()["remoteWrite[].azureAd.workloadIdentity"]
	const unsetAzure = " in its place, or leave remoteWrite[].azureAd unset"
	for version, want := range map[string]string{
		"v0.23.0": "; leave remoteWrite unset",
		"v0.31.0": "; leave remoteWrite[].azureAd unset",
		"v0.32.0": "; set managedIdentity with a clientId or oauth" + unsetAzure,
		"v0.36.0": "; set managedIdentity with a clientId, oauth or sdk" + unsetAzure,
		"":        "; set managedIdentity, oauth or sdk" + unsetAzure,
	} {
		if err := trBuild(props, version); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("at %q: err = %v, want one ending %q", version, err, want)
		}
	}
}

// TestThanosRulerAzureADWithoutMethod_Refused: an azureAd authored with no
// authentication method, which the operator refuses at reconcile whatever it
// drops, is refused as such from v0.32.0 on, naming the methods the operator
// passes to Thanos at the version, ahead of a gate of a field it drops (here
// enableFeatures, below v0.39.0) and of a field it passes to Thanos at no
// version: the scope it would drop, or what is left where the
// workloadIdentity of the fixture is unset. Below v0.32.0 the gate of azureAd
// is refused instead, and below thanosRulerMinRemoteWrite that of
// remoteWrite too, each named with enableFeatures's as fields outside their
// versions (refuseVersionMisses); a version the operator cannot parse is left
// to it.
func TestThanosRulerAzureADWithoutMethod_Refused(t *testing.T) {
	type m = map[string]any
	rw := func(azure m) m {
		return m{"remoteWrite": []any{m{"url": "https://metrics.example.com/api/v1/write", "azureAd": azure}}, "enableFeatures": []any{"promql-experimental-functions"}}
	}
	fixture := thanosRulerNeverReadFixtures()["remoteWrite[].azureAd.workloadIdentity"]["remoteWrite"].([]any)[0].(m)
	withoutWorkload := maps.Clone(fixture["azureAd"].(m))
	delete(withoutWorkload, "workloadIdentity")
	want := func(set string) string {
		return "remoteWrite[0].azureAd: no authentication method: the Prometheus operator requires one of managedIdentity, oauth, sdk and workloadIdentity, and refuses the object at reconcile without one, at every version, wherever it generates the remote write configuration; set " + set + " (the operator does not pass workloadIdentity to Thanos), or leave azureAd unset"
	}
	sets := map[string]string{
		"":        "managedIdentity, oauth or sdk",
		"v0.42.4": "managedIdentity, oauth or sdk",
		"v0.40.0": "managedIdentity, oauth or sdk",
		"v0.38.0": "managedIdentity with a clientId, oauth or sdk",
		"v0.36.0": "managedIdentity with a clientId, oauth or sdk",
		"v0.35.0": "managedIdentity with a clientId or oauth",
		"v0.32.0": "managedIdentity with a clientId or oauth",
	}
	for name, props := range map[string]m{
		"cloud only": rw(m{"cloud": "AzurePublic"}),
		"scope only": rw(m{"scope": "https://monitor.azure.com/.default"}),
		"the workloadIdentity fixture without it": rw(withoutWorkload),
	} {
		for version, set := range sets {
			if err := trBuild(props, version); err == nil || err.Error() != want(set) {
				t.Errorf("%s at %q: err = %v, want %q", name, version, err, want(set))
			}
		}
		if err := trBuild(props, "v0.31.0"); err == nil || !strings.HasPrefix(err.Error(), "version: refused: fields outside their versions at version v0.31.0: enableFeatures (read from Thanos 0.39.0), remoteWrite[].azureAd (read from Thanos 0.32.0); ") {
			t.Errorf("%s at v0.31.0: err = %v, want the gates of enableFeatures and azureAd", name, err)
		}
		if err := trBuild(props, "v0.23.0"); err == nil || !strings.HasPrefix(err.Error(), "version: refused: fields outside their versions at version v0.23.0: enableFeatures (read from Thanos 0.39.0), remoteWrite (read from Thanos 0.24.0), remoteWrite[].azureAd (read from Thanos 0.32.0); ") {
			t.Errorf("%s at v0.23.0: err = %v, want the gates of enableFeatures, remoteWrite and azureAd", name, err)
		}
		if err := trBuild(props, "main"); err != nil {
			t.Errorf("%s at an unparsable version: err = %v, want it left to the operator", name, err)
		}
	}
}

// thanosRulerGateFixtures are the fixtures of thanosRulerVersionGates, by id,
// as promGateFixture describes them.
func thanosRulerGateFixtures() map[string]promGateFixture {
	type m = map[string]any
	ref := func(name, key string) m { return m{"name": name, "key": key} }
	merge := func(base, extra m) m {
		out := maps.Clone(base)
		maps.Copy(out, extra)
		return out
	}
	rw := func(extra m) m {
		return m{"remoteWrite": []any{merge(m{"url": "https://metrics.example.com/api/v1/write"}, extra)}}
	}
	grpc := func(extra m) m { return m{"grpcServerTlsConfig": extra} }
	f := func(props m, below string) promGateFixture { return promGateFixture{props: props, below: below} }
	return map[string]promGateFixture{
		"ruleOutageTolerance":              f(m{"ruleOutageTolerance": "1h"}, "v0.29.0"),
		"ruleGracePeriod":                  f(m{"ruleGracePeriod": "10m"}, "v0.29.0"),
		"ruleConcurrentEval":               f(m{"ruleConcurrentEval": 4}, "v0.36.0"),
		"ruleQueryOffset":                  f(m{"ruleQueryOffset": "30s"}, "v0.37.0"),
		"enableFeatures":                   f(m{"enableFeatures": []any{"promql-experimental-functions"}}, "v0.38.0"),
		"grpcServerTlsConfig.minVersion":   f(grpc(m{"minVersion": "TLS12"}), "v0.36.0"),
		"grpcServerTlsConfig.cipherSuites": f(grpc(m{"cipherSuites": []any{"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}}), "v0.41.0"),
		"grpcServerTlsConfig.curves":       f(grpc(m{"curves": []any{"X25519"}}), "v0.41.0"),
		"web.tlsConfig": f(m{"web": m{"tlsConfig": m{
			"keySecret": ref("thanos-ruler-tls", "tls.key"), "cert": m{"secret": ref("thanos-ruler-tls", "tls.crt")},
		}}}, "v0.20.0"),
		"web.httpConfig": f(m{"web": m{"httpConfig": m{"http2": true}}}, "v0.20.0"),

		"remoteWrite": f(rw(m{}), "v0.23.0"),
	}
}

// trBuild builds props as the thanosruler kind, with version where not
// empty.
func trBuild(props map[string]any, version string) error {
	p := maps.Clone(props)
	if version != "" {
		p["version"] = version
	}
	_, err := (&ThanosRulerHandler{}).ToApplicationConfig(&oam.Component{Name: "main", Type: "thanosruler", Properties: p}, "monitoring")
	return err
}

// thanosRulerDerivedFixture is the fixture of a gate of
// thanosRulerRemoteWriteGates: the prometheus kind's fixture of the same id,
// its remote write alone, at the version of the equivalence table before the
// gate's minimum, with the bound of the field it is authored with, in
// Prometheus versions there, moved to Thanos ones.
func thanosRulerDerivedFixture(g idGate[monitoringv1.ThanosRulerSpec], pf promGateFixture, found bool) (promGateFixture, bool) {
	remoteWrite, has := pf.props["remoteWrite"]
	if !found || !has || len(pf.props) != 1 {
		return promGateFixture{}, false
	}
	fx := promGateFixture{props: map[string]any{"remoteWrite": remoteWrite}, path: pf.path}
	for i, e := range thanosRulerPrometheusEquivalents {
		if e.thanos == g.gate.minimum && i > 0 {
			fx.below = "v" + thanosRulerPrometheusEquivalents[i-1].thanos
		}
	}
	// No Thanos version of the table is under the gate's minimum (it is the
	// first entry, or none): there is nothing to author the fixture at.
	if fx.below == "" {
		return promGateFixture{}, false
	}
	if pf.bound != "" {
		fx.bound, _ = thanosRulerReadsFrom(pf.bound)
	}
	// A field whose Prometheus minimum falls between two Thanos versions of
	// the table is read from the Thanos version of its parent's: no Thanos
	// version admits the parent and refuses the field, so it is refused
	// together with the parent.
	if fx.path == "" {
		below := semver.MustParse(strings.TrimPrefix(fx.below, "v"))
		for _, p := range thanosRulerAllVersionGates {
			if min := semver.MustParse(p.gate.minimum); strings.HasPrefix(g.gate.path, p.gate.path+".") && below.LT(min) {
				fx.path, fx.bound = p.gate.path, p.gate.minimum
			}
		}
	}
	return fx, true
}

// TestThanosRulerDerivedFixture_NoVersionBelow: a gate whose minimum is the
// table's first entry, or none of its entries, has no Thanos version under it
// to author the fixture at, so the helper reports no fixture (and
// TestThanosRulerVersionGates_Refused names the id) where it parsed the empty
// version and panicked (go-kure/launcher#2044).
func TestThanosRulerDerivedFixture_NoVersionBelow(t *testing.T) {
	pf := promGateFixture{props: map[string]any{"remoteWrite": []any{}}}
	for _, minimum := range []string{thanosRulerPrometheusEquivalents[0].thanos, "0.99.0"} {
		t.Run(minimum, func(t *testing.T) {
			g := idGate[monitoringv1.ThanosRulerSpec]{id: "remoteWrite@" + minimum, gate: versionGate[monitoringv1.ThanosRulerSpec]{path: "remoteWrite[].field", minimum: minimum}}
			if fx, ok := thanosRulerDerivedFixture(g, pf, true); ok {
				t.Errorf("fixture %+v, want none: no version of the table is under %s", fx, minimum)
			}
		})
	}
}

// TestThanosRulerVersionGates_Refused: each id of thanosRulerAllVersionGates,
// authored alone with a version under its minimum, is refused naming the
// path, the bound, the version and its own text of what the operator does,
// or, authored with another field below its version, naming both with their
// versions (refuseVersionMisses); at its bound it builds, and with the
// version unset too, where the operator's default is compared. The fixtures
// of the remote write gates are the prometheus kind's.
func TestThanosRulerVersionGates_Refused(t *testing.T) {
	fixtures := thanosRulerGateFixtures()
	promFixtures := prometheusGateFixtures()
	derived := 0
	for _, g := range thanosRulerAllVersionGates {
		id := cmp.Or(g.id, g.gate.path)
		fx, ok := fixtures[id]
		delete(fixtures, id)
		if !ok {
			pf, found := promFixtures[id]
			fx, ok = thanosRulerDerivedFixture(g, pf, found)
			derived++
		}
		t.Run(id, func(t *testing.T) {
			if !ok {
				t.Fatalf("no fixture authors %s", id)
			}
			minimum := semver.MustParse(g.gate.minimum)
			below, err := semver.ParseTolerant(fx.below)
			if err != nil || !below.LT(minimum) {
				t.Fatalf("below %s: want a version that parses and is under %s (err %v)", fx.below, g.gate.minimum, err)
			}
			path, bound := g.gate.path, g.gate.minimum
			want := []string{fmt.Sprintf("%s: read by the Prometheus operator only for Thanos %s and later; at version %s it %s; ", path, bound, fx.below, g.gate.below)}
			if fx.path != "" {
				bound = cmp.Or(fx.bound, bound)
				want = []string{
					fmt.Sprintf("version: refused: fields outside their versions at version %s: ", fx.below),
					fmt.Sprintf("%s (read from Thanos %s)", fx.path, bound),
					fmt.Sprintf("%s (read from Thanos %s)", path, g.gate.minimum),
				}
			}
			err = trBuild(fx.props, fx.below)
			for _, w := range want {
				if err == nil || !strings.Contains(err.Error(), w) {
					t.Errorf("at %s: err = %v, want one mentioning %q", fx.below, err, w)
				}
			}
			if err := trBuild(fx.props, "v"+bound); err != nil {
				t.Errorf("at v%s: err = %v, want it built", bound, err)
			}
			if err := trBuild(fx.props, ""); err != nil {
				t.Errorf("version unset: err = %v, want it built at the default", err)
			}
		})
	}
	if derived < 15 {
		t.Errorf("%d gates took the prometheus kind's fixture, want at least 15", derived)
	}
	for id := range fixtures {
		t.Errorf("a fixture authors %s, which thanosRulerAllVersionGates does not list", id)
	}
}

// TestThanosRulerVersionGates_Cases holds the version check's cases beside
// the table: an unparsable version, the default named where the version is
// unset, and the conditions the operator tests beside the version.
func TestThanosRulerVersionGates_Cases(t *testing.T) {
	type m = map[string]any
	cases := []struct {
		name    string
		props   m
		version string
		want    string // "" builds
	}{
		{"unparsable version admits a gated field", m{"enableFeatures": []any{"promql-experimental-functions"}}, "main", ""},
		{"ruleConcurrentEval of 0 is passed at no version", m{"ruleConcurrentEval": 0}, "v0.36.0", ""},
		{"no remote write below v0.24.0", m{}, "v0.23.0", ""},
		{"a gate one patch below", m{"remoteWrite": []any{m{"url": "https://metrics.example.com/api/v1/write"}}}, "v0.23.9",
			"remoteWrite: read by the Prometheus operator only for Thanos 0.24.0 and later; at version v0.23.9 it refuses the object at reconcile"},
		// The operator validates a remote write's relabelings at the Prometheus
		// version equivalent to the Thanos one (v0.37.0 is 2.55.1, v0.38.0 is 3.1.0).
		{"a non-legacy target label below Thanos 0.38.0", m{"remoteWrite": []any{m{"url": "https://metrics.example.com/api/v1/write",
			"writeRelabelConfigs": []any{m{"action": "replace", "targetLabel": "job.name"}}}}}, "v0.37.0",
			`remoteWrite[0].writeRelabelConfigs[0].targetLabel: "job.name" is not a legacy label name`},
		{"a non-legacy target label from Thanos 0.38.0", m{"remoteWrite": []any{m{"url": "https://metrics.example.com/api/v1/write",
			"writeRelabelConfigs": []any{m{"action": "replace", "targetLabel": "job.name"}}}}}, "v0.38.0", ""},
		{"a relabel action refused beside a field the ruler drops", m{"remoteWrite": []any{m{"url": "https://metrics.example.com/api/v1/write",
			"queueConfig":         m{"maxRetries": 3},
			"writeRelabelConfigs": []any{m{"action": "keepequal", "targetLabel": "job"}}}}}, "v0.30.0",
			"remoteWrite[].writeRelabelConfigs[].action: read by the Prometheus operator only for Thanos 0.31.0 and later; at version v0.30.0 it refuses an action of keepequal or dropequal at reconcile"},
		{"a prerelease below its release", m{"ruleQueryOffset": "30s"}, "v0.38.0-rc.0",
			"ruleQueryOffset: read by the Prometheus operator only for Thanos 0.38.0 and later; at version v0.38.0-rc.0 it does not pass it to Thanos Ruler"},
		// go-kure/launcher#1022: a refused and a dropped field are named
		// together, with no consequence claimed for either.
		{"a refused and a dropped field name both", m{"ruleQueryOffset": "30s", "remoteWrite": []any{m{"url": "https://metrics.example.com/api/v1/write"}}}, "v0.23.0",
			"version: refused: fields outside their versions at version v0.23.0: ruleQueryOffset (read from Thanos 0.38.0), remoteWrite (read from Thanos 0.24.0); the Prometheus operator does not run the object as authored there; raise version to 0.38.0 or later, or leave those fields unset"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := trBuild(c.props, c.version)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("err = %v, want it built", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want one mentioning %q", err, c.want)
			}
		})
	}
}

// TestThanosRulerVersionGates_NoVersionClearsTheRefusal: a refusal no version
// clears does not name a version to raise it to. A label name outside the
// legacy scheme is refused below Thanos 0.38.0 whatever the action gates say,
// and workloadIdentity is passed to Thanos at no version, so the version of
// azureAd's own gate clears nothing.
func TestThanosRulerVersionGates_NoVersionClearsTheRefusal(t *testing.T) {
	type m = map[string]any
	url := "https://metrics.example.com/api/v1/write"
	for _, c := range []struct {
		name, version string
		props         m
		want, notWant string
	}{
		{"a non-legacy label beside an action refused at the version", "v0.30.0",
			m{"remoteWrite": []any{m{"url": url, "writeRelabelConfigs": []any{m{"action": "keepequal", "targetLabel": "job.name"}}}}},
			`"job.name" is not a legacy label name`, "0.31.0"},
		{"an azureAd with only workloadIdentity below the version that reads azureAd", "v0.31.0",
			m{"remoteWrite": []any{m{"url": url, "azureAd": m{"cloud": "AzurePublic", "workloadIdentity": m{
				"clientId": "00000000-0000-0000-0000-000000000000", "tenantId": "00000000-0000-0000-0000-000000000001"}}}}},
			"remoteWrite[].azureAd.workloadIdentity: the Prometheus operator does not pass it to Thanos at any version", "0.32.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := trBuild(c.props, c.version)
			switch {
			case err == nil || !strings.Contains(err.Error(), c.want):
				t.Errorf("err = %v, want one mentioning %q", err, c.want)
			case strings.Contains(err.Error(), c.notWant):
				t.Errorf("err = %v, want none naming %q", err, c.notWant)
			}
		})
	}
}
