package kurel

import (
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

const examplesDir = "../../../examples"

// Every "$ kurel describe" block of a report of the reference packages is what
// the command writes, run in examples/.
func TestDescribe_ReportsOfTheExamples(t *testing.T) {
	for name, blocks := range map[string]int{"hello-web": 4, "notes": 4} {
		t.Run(name, func(t *testing.T) {
			report := readFile(t, "../../kurel/testdata/reference/"+name+"-report.txt")
			t.Chdir(examplesDir)
			found := 0
			for _, block := range strings.Split(report, "\n$ ")[1:] {
				command, want, _ := strings.Cut(block, "\n")
				args, ok := strings.CutPrefix(command, "kurel describe ")
				if !ok {
					continue
				}
				found++
				stdout, stderr, err := run(t, append([]string{"describe"}, strings.Fields(args)...)...)
				if err != nil {
					t.Fatalf("%s: %v\n%s", command, err, stderr)
				}
				if want = strings.TrimRight(want, "\n") + "\n"; stdout != want {
					t.Errorf("%s wrote:\n%s\nthe report says:\n%s", command, stdout, want)
				}
				if stderr != "" {
					t.Errorf("%s wrote to stderr: %q", command, stderr)
				}
			}
			if found != blocks {
				t.Errorf("%d describe blocks, want %d", found, blocks)
			}
		})
	}
}

func TestDescribe_Refuses(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})

	for name, tc := range map[string]struct {
		args []string
		want []string
	}{
		// The call that reads the profile is the one without values: a profile
		// and the names select no mode.
		"a profile and names are no mode": {[]string{"--profile", "p.yaml", "--name", "x", "-n", "y"}, []string{"reading profile file", "p.yaml"}},
		"an empty name without values":    {[]string{"--name", ""}, []string{"--name needs a name", "{name}"}},
		"an empty -n without values":      {[]string{"-n", ""}, []string{"-n needs a namespace", "{namespace}"}},
		"defaults with a value":           {[]string{"--defaults", "--set", "replicas=2"}, []string{"--defaults", "leave it out"}},
		"an empty namespace":              {[]string{"--defaults", "-n", ""}, []string{"-n needs a namespace"}},
		"a value of no input":             {[]string{"--set", "nothing=1"}, []string{"nothing"}},
		"a values file not there":         {[]string{"--values", dir + "/none.yaml"}, []string{"none.yaml"}},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := run(t, append([]string{"describe", dir}, tc.args...)...)
			requireError(t, err, tc.want...)
			if stdout != "" {
				t.Errorf("stdout = %q", stdout)
			}
		})
	}
}

// A refused build is refused in build's own words.
func TestDescribe_RefusesAsBuildDoes(t *testing.T) {
	args := []string{notesPackage, "--profile", referencePaths + "dev.yaml", "--set", "replicas=2"}

	_, _, built := run(t, append([]string{"build"}, args...)...)
	stdout, _, described := run(t, append([]string{"describe"}, args...)...)

	requireError(t, built, `serves "shared"`)
	requireError(t, described, built.Error())
	if stdout != "" {
		t.Errorf("stdout = %q", stdout)
	}
}

// The sections that neither example reaches.
func TestDescribe_Sections(t *testing.T) {
	class := oam.ClassResolution{Component: "web", Trait: "secret", Path: "store", Kind: "a/v1/Store", How: oam.ClassDefaulted}
	got := describe(&libkurel.BuildResult{
		Objects: []*client.Object{},
		Report: libkurel.BuildReport{
			PackageName:  "shop.example.org",
			ValueSources: []string{"a.yaml", "--set x", "values/hunter2.yaml"},
			Components: []libkurel.BuiltComponent{
				{ID: "web", Name: "shop-a", Type: "webservice@v1", ForEach: "${ inputs.list }", When: "${\n inputs.on }"},
			},
			NotBuilt: []libkurel.SkippedComponent{{ID: "db", When: "${ inputs.db == 'a  b' }"}, {ID: "cache", When: "${ inputs.t == 'hunter2' }"}},
			Classes:  []oam.ClassResolution{class, class},
			Questions: []libkurel.PlatformQuestion{
				{Function: "domain", Args: []string{""}},
				{Function: "hasClass", Args: []string{"a/v1/Store", ""}, Answer: "false"},
				{Function: "fact", Args: []string{"region"}, Answer: "eu", Source: "p.yaml"},
				{Function: "fact", Args: []string{"custom/note"}, Answer: "a\tb\nc", Source: "p.yaml"},
				{Function: "fact", Args: []string{"custom/token"}, Answer: "hunter2", Source: "p.yaml"},
				{Function: "fact", Args: []string{"custom/pad"}, Answer: " eu "},
				{Function: "hasAPI", Args: []string{"a/v1/K\nind"}, Answer: "false"},
			},
			ReadsEachRun: []oam.WorkloadRef{{Kind: "Job", Name: "once"}},
			UnrestartedSecrets: []oam.UnrestartedSecret{
				{SecretName: "shop-db", Workloads: []oam.WorkloadRef{{Kind: "Deployment", Name: "a"}, {Kind: "StatefulSet", Name: "b"}}},
				{SecretName: "x"},
			},
			OmittedPeers: []string{"peer"},
			Warnings:     []libkurel.Warning{{Path: "spec", Text: "one"}, {Text: "two"}},
			Features: []libkurel.BuiltFeature{
				{Name: "cache", Source: "default"},
				{Name: "database", On: true, Source: "--set database.enabled"},
				{Name: "hunter2", Source: "values/hunter2.yaml"},
			},
			APIs: []string{"example.test/v1/Plain", "hunter2.example.test/v1/Widget"},
			Objects: []libkurel.BuiltObject{
				{APIVersion: "example.test/v1", Kind: "Plain", Name: "one"},
				{APIVersion: "v1", Kind: "Hunter2hunter2", Name: "two"},
			},
			Hosts: []oam.RouteHost{
				{Component: "admin"},
				{Component: "web", Host: "a.example.com"},
				{Component: "web", Host: "hunter2.example.com"},
			},
			Secrets: []oam.RequiredSecret{
				{Name: "db", Namespace: "prod", SecretName: "db", ReadBy: []string{"api", "web"}},
				{Name: "key", Namespace: "prod", SecretName: "key", Store: "vault", RemoteKey: "k", ReadBy: []string{"api", "hunter2"}},
			},
		},
	}, []string{"hunter2", "api, web"})

	if strings.Contains(got, "hunter2") || strings.Contains(got, "api, web") {
		t.Errorf("a value of a Secret is printed:\n%s", got)
	}
	requireHolds(t, got,
		"Profile      none given\n",
		"Values       defaults, then a.yaml, --set x, (left out: it holds a value of a Secret)\n",
		// A condition with a line break is quoted; spaces stay as written.
		"  web  webservice@v1  shop-a  forEach ${ inputs.list }, when \"${\\n inputs.on }\"\n",
		"  db     when ${ inputs.db == 'a  b' }\n",
		"  cache  when (left out: it holds a value of a Secret)\n",
		"  platform.domain(the default class)  (none)\n",
		"  platform.hasClass(a/v1/Store)       false\n",
		"eu",
		"\"a\\tb\\nc\"",
		"(left out: it holds a value of a Secret)  (from p.yaml)\n",
		"\" eu \"\n",
		"\"platform.hasAPI(a/v1/K\\nind)\"",
		"A change to these Secrets does not restart the workload named; restart it yourself\n"+
			"  shop-db  read by Deployment a, StatefulSet b\n"+
			"  x        launcher sees no workload to restart\n",
		"Read at each run\n  Job once\n",
		"Left out of the NetworkPolicy rules\n  peer\n",
		"Warnings\n  spec: one\n  two\n",
		"Features\n  cache"+strings.Repeat(" ", 37)+"off  default\n"+
			"  database"+strings.Repeat(" ", 34)+"on   --set database.enabled\n"+
			"  (left out: it holds a value of a Secret)  off  (left out: it holds a value of a Secret)\n",
		"API kinds\n  example.test/v1/Plain\n  (left out: it holds a value of a Secret)\n",
		"Objects (2)\n  Plain one\n  (left out: it holds a value of a Secret) two\n",
		"Hosts\n  admin  every host name\n  web    a.example.com\n  web    (left out: it holds a value of a Secret)\n",
		// Two names that together spell a value.
		"  db with    read by (left out: it holds a value of a Secret)\n",
		"  put  at k in store vault   read by api, (left out: it holds a value of a Secret)\n",
	)
	if rows := strings.Count(got, "web  secret store"); rows != 1 {
		t.Errorf("%d rows for one class said twice:\n%s", rows, got)
	}
}

// Without values --name and -n fill in the names, and a name not given stays as
// its placeholder.
func TestDescribe_PackageNames(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want []string
	}{
		"both": {[]string{"--name", "shop", "-n", "prod"}, []string{
			"Application  shop in namespace prod\n", "  shop-app  Session signing key\n", "    in store vault at apps/prod/shop/app\n",
		}},
		"a name only": {[]string{"--name", "shop"}, []string{
			"Application  shop in namespace {namespace}\n", "apps/{namespace}/shop/app\n",
		}},
		"a namespace only": {[]string{"-n", "prod"}, []string{
			"Application  {name} in namespace prod\n", "  {name}-app  ", "apps/prod/{name}/app\n",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, err := run(t, append([]string{"describe", notesPackage, "--profile", referencePaths + "prod.yaml"}, tc.args...)...)
			if err != nil {
				t.Fatalf("describe: %v\n%s", err, stderr)
			}
			requireHolds(t, stdout, tc.want...)
		})
	}
}

// partsPackage has what neither example has: a group of which at most one is
// switched on, a computed class, an optional key, and classes that a bare
// platform file cannot serve.
const partsPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: parts.example.org
  version: v1.0.0
spec:
  inputs:
    disk:
      type: class
      of:
        - storage.k8s.io/v1/StorageClass
      default: bulk
    cache:
      type: object
      enabledByDefault: false
      properties:
        size:
          type: string
          default: 1Gi
    proxy:
      type: object
      enabledByDefault: false
      properties:
        url:
          type: string
          required: true
  exclusive:
    - keys:
        - cache
        - proxy
  components:
    - id: app
      type: webservice@v1
      properties:
        image: ghcr.io/example/parts:1.0.0
        port: 8080
      traits:
        - type: secret@v1
          properties:
            name: token
            keys:
              - key: token
                env: TOKEN
              - key: ca.crt
                env: CA
                required: false
        - type: pvc@v1
          properties:
            name: data
            size: 1Gi
            mountPath: /data
            class: "${ inputs.disk }"
        - type: pvc@v1
          properties:
            name: spool
            size: 1Gi
            mountPath: /spool
            class: "${ 'fa' + 'st' }"
        - type: expose@v1
          properties:
            class: public
            hostnames:
              - parts.example.com
`

// partsProfile serves one alias and has no default class of any kind.
const partsProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: bare
spec:
  kubernetesVersion: "1.35"
  classes:
    - name: ssd
      type: storage.k8s.io/v1/StorageClass
      serves:
        - fast
    - name: vault
      type: external-secrets.io/v1/ClusterSecretStore
`

func TestDescribe_PartsTheExamplesLack(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": partsPackage})
	// A package may not hold a platform file that no example names.
	profile := writeFiles(t, map[string]string{"bare.yaml": partsProfile}) + "/bare.yaml"

	stdout, stderr, err := run(t, "describe", dir, "--profile", profile)
	if err != nil {
		t.Fatalf("describe: %v\n%s", err, stderr)
	}

	requireHolds(t, stdout,
		"  cache   feature  off by default\n",
		"  At most one of: cache, proxy\n",
		"computed; takes fast, bulk, local, shared, or the cluster's default class  = ${ 'fa' + 'st' }\n",
		// A refusal is a line of its own, under the choice it is about.
		"      shared  -> (none)\n        if needed, a build says: no StorageClass class",
		"      (not set)  -> (none)",
		"      public  -> (none)\n        if needed, a build says: no Gateway or IngressClass class",
		"    keys ca.crt (optional) and token\n",
		"    if needed, a build says: the Cluster Profile has no default ClusterSecretStore class",
	)
}

// The branches that no package above reaches.
func TestDescribe_PackageSections(t *testing.T) {
	got := describePackage(&libkurel.Description{
		PackageName: "shop.example.org",
		Classes: []libkurel.ClassUse{{
			Component: "web", Trait: "expose@v1", Property: "class", Kinds: []string{"a/v1/Gateway"},
			Aliases: []string{"", "public"}, Bounded: true, MayBeUnset: true,
			Choices: []libkurel.ClassChoice{
				{Refusal: "no empty alias"},
				{Alias: "public", Class: "gw", Kind: "a/v1/Gateway", How: oam.ClassServes, Refusal: "no issuer", CertificateZones: []string{"example.com"}},
				{Class: "gw", Kind: "a/v1/Gateway", How: oam.ClassDefaulted},
			},
		}},
		Conditions: []libkurel.Condition{{Component: "db", ForEach: "${ inputs.list }", When: "${ inputs.on }"}},
		Secrets: []libkurel.DescribedSecret{{
			RequiredSecret: oam.RequiredSecret{SecretName: "{name}-a", Optional: true},
			ComputedKeys:   true,
			Uses:           []libkurel.Condition{{Component: "web", When: "${ inputs.on }"}},
		}},
		Questions: []libkurel.DescribedQuestion{
			{Function: "fact", Args: []string{"region"}, Answer: &libkurel.PlatformQuestion{Answer: "eu", Source: "p.yaml"}},
			{Function: "domain", Args: []string{""}, Answer: &libkurel.PlatformQuestion{}, Refusal: "no domain"},
		},
		Warnings: []libkurel.Warning{{Path: "spec", Text: "one"}, {Text: "two"}},
	}, "", "")

	requireHolds(t, got,
		"Profile      none given\n",
		// A written empty alias is not an alias that is not set.
		`"", public, or the cluster's default class`+"\n",
		"      \"\"         -> (none)\n        if needed, a build says: no empty alias\n",
		"certificate zones example.com\n        if needed, a build says: no issuer\n",
		"      (not set)  -> gw",
		"  db  forEach ${ inputs.list }, when ${ inputs.on }\n",
		"  {name}-a (optional)\n",
		"    more keys, or whether one is required, are computed by a build\n",
		"    no secret store in the platform file\n",
		"    read by web, when ${ inputs.on }\n",
		"(from p.yaml)\n",
		"  platform.domain(the default class)  (none)\n        if needed, a build says: no domain\n",
		"Warnings\n  spec: one\n  two\n",
	)
}

// What an item of a list and a value of an open map take, and which input
// chooses what a question asks about.
func TestDescribe_PackageShapes(t *testing.T) {
	port := oam.PropertySchema{Type: oam.PropertyTypeInteger, Required: true}
	mode := oam.PropertySchema{Type: oam.PropertyTypeString, Enum: []any{"a", "b"}, Default: "a"}
	got := describePackage(&libkurel.Description{
		PackageName: "shop.example.org",
		Inputs: map[string]oam.PropertySchema{
			"ports": {Type: oam.PropertyTypeArray, Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"port": port},
			}},
			"labels": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &mode},
		},
		Questions: []libkurel.DescribedQuestion{{Function: "domain", Args: []string{"public"}, Input: "exposure"}},
	}, "", "")

	requireHolds(t, got,
		"  labels    object\n    *       string   default a   one of a, b\n",
		"  ports     array    no default\n    []      object\n      port  integer  required\n",
		"  platform.domain(public)  for inputs.exposure\n",
	)
}

// A union, an object open to other keys, the fields that go together, and a
// default that is more than one value.
func TestDescribe_PackageDeclarations(t *testing.T) {
	text := oam.PropertySchema{Type: oam.PropertyTypeString}
	got := describePackage(&libkurel.Description{
		PackageName: "shop.example.org",
		Inputs: map[string]oam.PropertySchema{
			"port":  {Types: []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeString}},
			"extra": {Type: oam.PropertyTypeObject, AdditionalProperties: true},
			"login": {
				Type:       oam.PropertyTypeObject,
				Properties: map[string]oam.PropertySchema{"a": text, "b": text, "c": {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "a"}}},
				Exclusive:  []oam.ExclusiveGroup{{Keys: []string{"a", "b"}, Required: true}},
				AtLeastOne: []oam.AtLeastOneGroup{{Keys: []string{"b", "c"}}},
			},
			"mode": {Type: oam.PropertyTypeString, Default: "", RequiredWhen: &oam.RequiredWhen{Key: "tls", Equals: true}},
			"one":  {Type: oam.PropertyTypeArray, Default: []any{"a b"}},
			"two":  {Type: oam.PropertyTypeArray, Default: []any{"a", "<b>"}, Enum: []any{[]any{"a", "<b>"}}},
			// Text that reads as a list, or as the word of the presence rule, and a
			// flag that opens only an object.
			"raw":  {Types: []oam.PropertyType{oam.PropertyTypeArray, oam.PropertyTypeString}, Default: `["a b"]`},
			"when": {Type: oam.PropertyTypeString, AdditionalProperties: true, RequiredWhen: &oam.RequiredWhen{Key: "mode", Equals: "set"}},
		},
	}, "", "")

	if n := strings.Count(got, "takes other keys"); n != 1 {
		t.Errorf("takes other keys %d times, want once:\n%s", n, got)
	}

	requireHolds(t, got,
		"integer or string  no default\n",
		"takes other keys\n",
		"exactly one of: a, b; at least one of: b, c\n",
		"required when a is set\n",
		`default ""`,
		"required when tls is true\n",
		`required when mode is "set"`,
		`default "[\"a b\"]"`,
		`default ["a b"]`,
		`default ["a","<b>"]`,
		`one of ["a","<b>"]`,
	)
}

// Text of the package and of the platform file cannot add a line or a column.
func TestDescribe_PackageTextStaysInItsLine(t *testing.T) {
	const bad = "x\ny\tz"
	quoted := `"x\ny\tz"`
	got := describePackage(&libkurel.Description{
		PackageName: bad, PackageVersion: bad, Profile: bad,
		Inputs:    map[string]oam.PropertySchema{bad: {Type: oam.PropertyTypeString}},
		Exclusive: []oam.ExclusiveGroup{{Keys: []string{bad}}},
		Classes: []libkurel.ClassUse{{
			Component: bad, Property: bad, Kinds: []string{bad}, Aliases: []string{bad}, Bounded: true,
			Choices: []libkurel.ClassChoice{{Alias: bad, Class: bad, Kind: bad, Hosts: []string{bad}}},
		}},
		Conditions: []libkurel.Condition{{Component: bad, Trait: bad, When: bad}},
		Secrets: []libkurel.DescribedSecret{{
			RequiredSecret: oam.RequiredSecret{SecretName: bad, Keys: []oam.RequiredSecretKey{{Key: bad, Required: true}}},
			Uses:           []libkurel.Condition{{Component: bad}},
		}},
		Questions: []libkurel.DescribedQuestion{{Function: "fact", Args: []string{bad}, Input: bad}},
		Sources:   []libkurel.Source{{Kind: bad, Name: bad, File: bad}},
	}, "", "")

	requireHolds(t, got, "Profile      "+quoted+"\n", "-> "+quoted)
	if strings.Contains(got, "\ny") || strings.Contains(got, "\t") {
		t.Errorf("text broke a line or a column:\n%s", got)
	}

	// A line separator is no control character, and the table writer takes the
	// byte 0xff for an escape.
	for _, odd := range []string{"a\u2028b", "a\u2029b", "a\xffb"} {
		if got := cell(odd); !strings.HasPrefix(got, `"a\`) {
			t.Errorf("cell(%q) = %q, not quoted", odd, got)
		}
	}
}

func TestBuild_SaysWhichSecretsRestartNothing(t *testing.T) {
	_, stderr, err := run(t, "build", notesPackage, "--profile", referencePaths+"dev.yaml")
	if err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}

	requireHolds(t, stderr,
		"A change to these Secrets does not restart the workload named; restart it yourself\n",
		"  notes-app  read by Deployment notes-app\n",
		"  notes-db   read by Deployment notes-app\n",
	)
}
