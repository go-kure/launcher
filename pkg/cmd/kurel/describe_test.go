package kurel

import (
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

const examplesDir = "../../../docs/kurel/examples"

// Every "$ kurel describe" block of a report file of the examples is what the
// command writes.
func TestDescribe_ReportsOfTheExamples(t *testing.T) {
	for name, blocks := range map[string]int{"hello-web": 2, "notes": 2} {
		t.Run(name, func(t *testing.T) {
			report := readFile(t, examplesDir+"/"+name+"/build-report.txt")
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
		"no mode flag":            {nil, []string{"--values", "--set", "--defaults"}},
		"a profile is no mode":    {[]string{"--profile", "p.yaml", "--name", "x", "-n", "y"}, []string{"--values", "--set", "--defaults"}},
		"defaults with a value":   {[]string{"--defaults", "--set", "replicas=2"}, []string{"--defaults", "leave it out"}},
		"an empty namespace":      {[]string{"--defaults", "-n", ""}, []string{"-n needs a namespace"}},
		"a value of no input":     {[]string{"--set", "nothing=1"}, []string{"nothing"}},
		"a values file not there": {[]string{"--values", dir + "/none.yaml"}, []string{"none.yaml"}},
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
			ValueSources: []string{"a.yaml", "--set x"},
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
		},
	}, []string{"hunter2"})

	if strings.Contains(got, "hunter2") {
		t.Errorf("a value of a Secret is printed:\n%s", got)
	}
	requireHolds(t, got,
		"Profile      none given\n",
		"Values       defaults, then a.yaml, --set x\n",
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
		"Objects (0)",
	)
	if rows := strings.Count(got, "secret store"); rows != 1 {
		t.Errorf("%d rows for one class said twice:\n%s", rows, got)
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
