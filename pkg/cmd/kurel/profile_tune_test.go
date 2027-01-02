package kurel

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// tunedProfile has two open points, each with a "#" line: its class serves no
// word (line 14) and has no trafficFrom (line 16).
const tunedProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: checked}
spec:
  # Written by hand.
  apis: [networking.k8s.io/v1/NetworkPolicy]
  metrics: {trafficFrom: [{namespace: monitoring}]}
  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}
  classes:
    - {name: disk, type: storage.k8s.io/v1/StorageClass, default: true, serves: [fast, bulk, shared]}
    - name: web
      type: networking.k8s.io/v1/IngressClass
      default: true
      #serves: [public, internal]
      hostnames: ['*.apps.example.com']
      #trafficFrom: [{namespace: traefik}]
    - {name: ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public, internal]}
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}
    - {name: snap, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true}
`

// switched is text with the "#" of each line that starts, after its indent, with
// one of starts removed.
func switched(text string, starts ...string) string {
	for _, start := range starts {
		text = strings.Replace(text, "#"+start, start, 1)
	}
	return text
}

// typed gives the session one line for each read, and runs before ahead of the
// line of that number.
type typed struct {
	lines  []string
	before map[int]func()
	read   int
}

func (r *typed) Read(p []byte) (int, error) {
	if r.read == len(r.lines) {
		return 0, io.EOF
	}
	if do := r.before[r.read]; do != nil {
		do()
	}
	n := copy(p, r.lines[r.read]+"\n")
	r.read++
	return n, nil
}

// tune runs a session on text with the answers typed, and returns what it
// printed, its exit status, what the file holds then, and its error.
func tune(t *testing.T, text string, answers ...string) (string, int, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runProfileTune(&typed{lines: answers}, &out, path)
	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	entries, readErr := os.ReadDir(filepath.Dir(path))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 1 {
		t.Errorf("the directory holds %d files, want the platform file alone", len(entries))
	}
	printed := strings.ReplaceAll(out.String(), path, "platform.yaml")
	var status exitStatus
	switch {
	case err == nil:
		return printed, 0, string(after), nil
	case errors.As(err, &status):
		return printed, int(status), string(after), nil
	default:
		return printed, 1, string(after), err
	}
}

func TestProfileTune(t *testing.T) {
	both := switched(tunedProfile, "serves", "trafficFrom")
	tests := []struct {
		name    string
		answers []string
		want    string
		status  int
		says    []string
		never   []string
	}{
		{name: "accept all", answers: []string{"y", "y", "y"}, want: both, says: []string{"platform.yaml written."}},
		{
			name: "an answer that is none is asked again", answers: []string{"x", "", "yes", "y", "y", "maybe", "7", "y"},
			want: both,
		},
		{
			name: "skip all", answers: []string{"s", "s"}, want: tunedProfile, status: 2,
			says: []string{"Skipped\n", "Nothing written."}, never: []string{"Write platform.yaml?", "Changes"},
		},
		{name: "no at the end", answers: []string{"y", "y", "n"}, want: tunedProfile, status: 2, says: []string{"Nothing written."}},
		{name: "end of input at a point", answers: []string{"y"}, want: tunedProfile, status: 2, says: []string{"Nothing written."}},
		{name: "end of input at the last question", answers: []string{"y", "y"}, want: tunedProfile, status: 2},
		{name: "quit", answers: []string{"q"}, want: tunedProfile, status: 2, says: []string{"Nothing written."}},
		{
			name: "take a change back", answers: []string{"y", "y", "1", "s", "y"},
			want: switched(tunedProfile, "trafficFrom"), says: []string{"Skipped\n  1  IngressClass web: serves no word"},
		},
		{name: "take up a skipped one", answers: []string{"s", "y", "1", "y", "y"}, want: both},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, status, after, err := tune(t, tunedProfile, tt.answers...)
			if err != nil {
				t.Fatal(err)
			}
			if status != tt.status {
				t.Errorf("exit status %d, want %d:\n%s", status, tt.status, got)
			}
			if after != tt.want {
				t.Errorf("the file is:\n%s\nwant:\n%s", after, tt.want)
			}
			for _, part := range tt.says {
				if !strings.Contains(got, part) {
					t.Errorf("missing %q in:\n%s", part, got)
				}
			}
			for _, part := range tt.never {
				if strings.Contains(got, part) {
					t.Errorf("unwanted %q in:\n%s", part, got)
				}
			}
		})
	}
}

// The whole of one session, as the user reads it.
func TestProfileTuneSession(t *testing.T) {
	got, _, _, err := tune(t, tunedProfile, "y", "s", "n")
	if err != nil {
		t.Fatal(err)
	}
	const want = `platform.yaml: 2 open points

1 of 2 · line 11, IngressClass web
  serves no word: a route that asks for "public" or "internal" cannot use it.
  Remove the "#" on line 14 and keep the words that are true.

  - #serves: [public, internal]
  + serves: [public, internal]
[y] accept  [e] edit  [s] skip  [q] quit >
2 of 2 · line 11, IngressClass web
  no trafficFrom: kurel writes no NetworkPolicy rule that lets the router in to a route through this class, so allow it yourself where a NetworkPolicy closes the pods.
  Remove the "#" on line 16 if it is right.

  - #trafficFrom: [{namespace: traefik}]
  + trafficFrom: [{namespace: traefik}]
[y] accept  [e] edit  [s] skip  [q] quit >
Changes
  1  IngressClass web
     - #serves: [public, internal]
     + serves: [public, internal]

Skipped
  2  IngressClass web: no trafficFrom

Write platform.yaml? [y] yes  [n] no  [1-2] change that one > Nothing written.
`
	// A terminal shows the typed answer and its line end after a prompt; here
	// the next text follows the prompt's space.
	if expected := strings.ReplaceAll(want, "quit >\n", "quit > \n"); got != expected {
		t.Errorf("printed:\n%q\nwant:\n%q", got, expected)
	}
}

// Line ends and a missing last one stay.
func TestProfileTuneKeepsEveryByte(t *testing.T) {
	text := strings.TrimSuffix(strings.ReplaceAll(tunedProfile, "\n", "\r\n"), "\r\n")
	_, _, after, err := tune(t, text, "y", "y", "y")
	if err != nil {
		t.Fatal(err)
	}
	if want := switched(text, "serves", "trafficFrom"); after != want {
		t.Errorf("the file is %q, want %q", after, want)
	}
}

// A point with no "#" line is shown with what to write, and the user types the
// value. One that is refused is asked again.
func TestProfileTuneWithoutALine(t *testing.T) {
	text := without(t, ", "+hosts, "")
	got, status, after, err := tune(t, text, "s")
	if err != nil || status != 2 || after != text {
		t.Errorf("status %d, error %v, file changed: %t", status, err, after != text)
	}
	if !strings.Contains(got, "hostnames: ['*.apps.example.com']\n\nyour value, or [s] skip  [q] quit\nhostnames > ") {
		t.Errorf("printed:\n%s", got)
	}

	got, status, after, err = tune(t, text, "", "[x", "a, b: c", "['*.shop.example.com']", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	if want := "hostnames: ['*.shop.example.com']"; !strings.Contains(after, want) {
		t.Errorf("missing %q in:\n%s", want, after)
	}
	if n := strings.Count(got, "refused: "); n != 2 {
		t.Errorf("%d refusals, want 2:\n%s", n, got)
	}
}

// "e" writes the user's value on the "#" line in place of the one it says.
func TestProfileTuneEdit(t *testing.T) {
	got, status, after, err := tune(t, tunedProfile, "e", "[pubic]", "[public]", "s", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	if want := strings.Replace(tunedProfile, "#serves: [public, internal]", "serves: [public]", 1); after != want {
		t.Errorf("the file is:\n%s\nwant:\n%s", after, want)
	}
	for _, part := range []string{"serves > refused: ", "serves >   + serves: [public]\n", "     + serves: [public]\n"} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in:\n%s", part, got)
		}
	}
}

// A place that cannot be written safely is named, and left to the user.
func TestProfileTuneByHand(t *testing.T) {
	// The class of the ingress is written once and used through an alias.
	text := strings.NewReplacer(
		"      hostnames: ['*.apps.example.com']\n", "      hostnames: &names ['*.apps.example.com']\n",
		"      #serves: [public, internal]\n", "",
		"    - name: web\n", "    - &web\n      name: web\n",
	).Replace(tunedProfile)
	got, status, after, err := tune(t, text, "[public]", "s")
	if err != nil || status != 2 || after != text {
		t.Errorf("status %d, error %v, file changed: %t", status, err, after != text)
	}
	if want := "not done: that part of the file is not one this can write\nAdd it yourself:\n  serves: [public]\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// failing takes no text once a prompt for an answer is printed.
type failing struct{}

func (failing) Write(p []byte) (int, error) {
	if strings.HasSuffix(string(p), " > ") {
		return 0, errors.New("the terminal is gone")
	}
	return len(p), nil
}

// A question that did not reach the user is not answered.
func TestProfileTuneWithoutAPrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte(tunedProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runProfileTune(&typed{lines: []string{"y", "y", "y"}}, failing{}, path)
	if err == nil || !strings.Contains(err.Error(), "the terminal is gone") {
		t.Errorf("error %v", err)
	}
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != tunedProfile {
		t.Errorf("error %v, the file is:\n%s", readErr, data)
	}
}

// "q" after a change goes to the list of changes, where the file can still be
// written. Nothing is asked after it but what is taken up by number.
func TestProfileTuneQuitWithAChange(t *testing.T) {
	one := switched(tunedProfile, "serves")
	for name, tt := range map[string]struct {
		answers []string
		want    string
	}{
		"written":       {[]string{"y", "q", "y"}, one},
		"dropped":       {[]string{"y", "q", "n"}, tunedProfile},
		"taken up":      {[]string{"y", "q", "2", "y", "y"}, switched(one, "trafficFrom")},
		"quit again":    {[]string{"y", "q", "2", "q", "y"}, one},
		"end of input":  {[]string{"y", "q"}, tunedProfile},
		"none accepted": {[]string{"s", "q", "y"}, tunedProfile},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, after, err := tune(t, tunedProfile, tt.answers...)
			if err != nil {
				t.Fatal(err)
			}
			if after != tt.want {
				t.Errorf("the file is:\n%s\nwant:\n%s\n%s", after, tt.want, got)
			}
		})
	}
}

// An answer that a prompt does not take is answered with the ones it takes.
func TestProfileTuneSaysWhatItTakes(t *testing.T) {
	text := strings.Replace(tunedProfile, "  apis: [networking.k8s.io/v1/NetworkPolicy]\n", "", 1)
	got, _, _, err := tune(t, text, "x", "y", "y", "y", "s", "y")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Answer y, e, s or q.\n", "Answer 1, 2, s or q.\n"} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in:\n%s", part, got)
		}
	}
	got, _, _, err = tune(t, tunedProfile, "y", "y", "x", "y")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Answer y, n or a listed number.\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// A habit from the other prompts is no value.
func TestProfileTuneNoKeyForAValue(t *testing.T) {
	text := without(t, ", "+hosts, "")
	got, status, after, err := tune(t, text, "y", "n", "e", "s")
	if err != nil || status != 2 || after != text {
		t.Errorf("status %d, error %v, file changed: %t", status, err, after != text)
	}
	if n := strings.Count(got, "is no value here: type the value itself"); n != 3 {
		t.Errorf("%d of 3 refused:\n%s", n, got)
	}
}

// A value of the wrong form is answered with the form the field takes.
func TestProfileTuneWrongForm(t *testing.T) {
	got, _, after, err := tune(t, tunedProfile, "e", "public", "[x", "s", "s")
	if err != nil || after != tunedProfile {
		t.Fatalf("error %v, file changed: %t", err, after != tunedProfile)
	}
	want := "refused: serves takes a list, such as [public, internal]\n"
	if n := strings.Count(got, want); n != 2 || strings.Contains(got, "unmarshal") {
		t.Errorf("%d times %q in:\n%s", n, want, got)
	}
}

// A value that leaves the point open is not a change.
func TestProfileTuneValueThatLeavesItOpen(t *testing.T) {
	text := without(t, vaultLine, "    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore}\n")
	got, status, after, err := tune(t, text, "e", "false", "s")
	if err != nil || status != 2 || after != text {
		t.Errorf("status %d, error %v, file changed: %t", status, err, after != text)
	}
	if want := "refused: that leaves the point open\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// A value that changes the place of a fix and leaves the point is no change
// either.
func TestProfileTuneStillNoWildcard(t *testing.T) {
	text := without(t, ", "+hosts, "")
	got, status, after, err := tune(t, text, "y", "[shop.example.com]", "s")
	if err != nil || status != 2 || after != text {
		t.Errorf("status %d, error %v, file changed: %t\n%s", status, err, after != text, got)
	}
	if want := "refused: that leaves the point open\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// An empty fact states nothing.
func TestProfileTuneEmptyFact(t *testing.T) {
	text := strings.Replace(tunedProfile,
		"  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
		"  #facts:\n    #region: r1\n", 1)
	got, _, after, err := tune(t, text, "s", "s", "e", "''", "s")
	if err != nil || after != text {
		t.Errorf("error %v, file changed: %t\n%s", err, after != text, got)
	}
	if want := "refused: that leaves the point open\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// Where one line of a group is an example, each line of it is the user's to
// type: the others may not fit the typed one.
func TestProfileTuneExampleBesideAGuess(t *testing.T) {
	text := strings.Replace(tunedProfile, "      hostnames: ['*.apps.example.com']\n",
		"      ## Router (example).\n      #hostnames: ['*.a.example.com', '*.b.example.com']\n"+
			"      #preferred: '*.a.example.com'\n", 1)
	got, _, after, err := tune(t, text, "s", "['*.c.example.com']", "'*.c.example.com'", "s", "y")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hostnames: ['*.c.example.com']", "preferred: '*.c.example.com'"} {
		if !strings.Contains(after, want) {
			t.Errorf("missing %q in:\n%s\n%s", want, after, got)
		}
	}
}

// A character that is no space to YAML is part of the typed value, and is shown.
func TestProfileTuneTypedNoBreakSpace(t *testing.T) {
	got, _, after, err := tune(t, tunedProfile, "e", "[public]\u00a0x", "s", "s")
	if err != nil || after != tunedProfile {
		t.Fatalf("error %v, file changed: %t\n%s", err, after != tunedProfile, got)
	}
	text := strings.Replace(tunedProfile,
		"  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
		"  #facts:\n    #clusterName: c1\n", 1)
	got, _, after, err = tune(t, text, "s", "s", "e", "prod\u00a0", "y")
	if err != nil {
		t.Fatal(err)
	}
	if want := "clusterName: prod\u00a0\n"; !strings.Contains(after, want) || !strings.Contains(got, "+ "+want) {
		t.Errorf("missing %q in the file or the session:\n%s\n%s", want, after, got)
	}
}

// A change stays taken back after a line was added above it: the lines below
// moved, and the later change is still where it was written.
func TestProfileTuneTakeBackAfterAnAddedLine(t *testing.T) {
	text := strings.NewReplacer(
		"  apis: [networking.k8s.io/v1/NetworkPolicy]\n", "",
		"      #serves: [public, internal]\n", "",
	).Replace(tunedProfile)
	// serves is typed, which adds a line; then apis, then trafficFrom.
	for name, tt := range map[string]struct {
		takeBack string
		want     func(all string) string
	}{
		"the added line": {"1", func(all string) string {
			return strings.Replace(all, "      serves: [public]\n", "", 1)
		}},
		"a change below it": {"2", func(all string) string {
			return strings.Replace(all, "      trafficFrom:", "      #trafficFrom:", 1)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, all, err := tune(t, text, "[public]", "y", "1", "y", "y")
			if err != nil {
				t.Fatal(err)
			}
			got, _, after, err := tune(t, text, "[public]", "y", "1", "y", tt.takeBack, "s", "y")
			if err != nil {
				t.Fatalf("%v:\n%s", err, got)
			}
			if want := tt.want(all); after != want || want == all {
				t.Errorf("the file is:\n%s\nwant:\n%s\n%s", after, want, got)
			}
		})
	}
}

func TestProfileTuneNothingOpen(t *testing.T) {
	got, status, _, err := tune(t, checkedProfile)
	if err != nil || status != 0 || got != "platform.yaml: no open points\n" {
		t.Errorf("status %d, error %v, printed %q", status, err, got)
	}
}

// Of two "#" lines that exclude each other one is picked, by what is true of the
// cluster or by the class.
func TestProfileTuneChoice(t *testing.T) {
	text := without(t,
		apisLine, "  #apis: [networking.k8s.io/v1/NetworkPolicy]\n  #networkPolicies: unenforced\n",
		vaultLine, "    - name: a\n      type: external-secrets.io/v1/ClusterSecretStore\n      #default: true\n"+
			"    - name: b\n      type: external-secrets.io/v1/ClusterSecretStore\n      #default: true\n")
	got, status, after, err := tune(t, text, "3", "2", "y", "1", "y", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	for _, part := range []string{
		"(ClusterSecretStore a)", "(ClusterSecretStore b)",
		"(if the cluster enforces NetworkPolicies)", "(if the cluster does not enforce NetworkPolicies)",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in:\n%s", part, got)
		}
	}
	profile, err := oam.ParseClusterProfile([]byte(after))
	if err != nil {
		t.Fatal(err)
	}
	var defaults []string
	for _, c := range profile.Spec.Classes {
		if c.Type == "external-secrets.io/v1/ClusterSecretStore" && c.Default {
			defaults = append(defaults, c.Name)
		}
	}
	if len(defaults) != 1 {
		t.Errorf("default stores %v, want one:\n%s", defaults, after)
	}
}

// A suggested block of facts is opened with the first fact taken, and the fact
// that opened it cannot be taken back while another stands in the block.
func TestProfileTuneFacts(t *testing.T) {
	text := without(t, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
		"  #facts:\n    #clusterName: c1\n    #region: r1\n")
	got, status, after, err := tune(t, text, "y", "y", "1", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	if want := switched(text, "facts", "clusterName", "region"); after != want {
		t.Errorf("the file is:\n%s\nwant:\n%s", after, want)
	}
	for _, part := range []string{"not in this file, facts", "not taken back: change 2 needs 1, so take 2 back first."} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in:\n%s", part, got)
		}
	}
}

// A "#" line that the file calls an example takes no "y": it is shown, and the
// user types their own value. A guess beside it is taken with "y".
func TestProfileTuneExamples(t *testing.T) {
	const (
		wildcard = "      ## No Ingress with a host name uses this class (example).\n      #hostnames: ['*.apps.example.com']\n"
		name     = "    ## The cluster's own name (example).\n    #clusterName: prod-eu-1\n"
		region   = "    ## guess: check it\n    #region: r1\n"
		by       = "    ## Who runs the machines (example).\n    #provider: hetzner\n"
		head     = "  ## Each value is a guess or an example.\n  #facts:\n"
	)
	// tunedProfile with the facts and the hostnames of its class to be set.
	profile := func(facts, hostnames string) string {
		return strings.NewReplacer(
			"  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n", facts,
			"      hostnames: ['*.apps.example.com']\n", hostnames,
		).Replace(tunedProfile)
	}

	text := profile(head+name+region+by, wildcard)
	got, status, after, err := tune(t, text, "y", "s", "y", "s", "y", "hcloud", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	want := strings.Replace(switched(text, "serves", "trafficFrom", "facts", "region"),
		"#provider: hetzner", "provider: hcloud", 1)
	if after != want {
		t.Errorf("the file is:\n%s\nwant:\n%s", after, want)
	}
	for _, part := range []string{
		"platform.yaml: 3 open points, and 3 more to look at\n",
		": #hostnames: ['*.apps.example.com']\n",
		": #clusterName: prod-eu-1\n",
		": #provider: hetzner\n",
		"An example is not taken as it is: write your own value.\nyour value, or [s] skip  [q] quit\nhostnames > ",
		"provider >   + provider: hcloud\n",
		"  2  IngressClass web: no wildcard in hostnames\n",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in:\n%s", part, got)
		}
	}
	if n := strings.Count(got, "a package that reads one does not build"); n != 1 {
		t.Errorf("the entry of the facts is printed %d times:\n%s", n, got)
	}

	// The first fact taken opens the block, also where it is an example.
	text = profile(head+name, "      hostnames: ['*.apps.example.com']\n")
	got, _, after, err = tune(t, text, "s", "s", "prod", "y")
	if err != nil {
		t.Fatal(err)
	}
	want = strings.Replace(switched(text, "facts"), "#clusterName: prod-eu-1", "clusterName: prod", 1)
	if after != want {
		t.Errorf("the file is:\n%s\nwant:\n%s\n%s", after, want, got)
	}
}

// A link is followed, and the file keeps its permissions.
func TestProfileTuneThroughALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	link := filepath.Join(dir, "platform.yaml")
	if err := os.WriteFile(target, []byte(tunedProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runProfileTune(&typed{lines: []string{"y", "y", "y"}}, &out, link); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("platform.yaml is no link any more: %v, %v", info.Mode(), err)
	}
	info, err = os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("permissions %v, error %v", info.Mode().Perm(), err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != switched(tunedProfile, "serves", "trafficFrom") {
		t.Errorf("error %v, the file is:\n%s", err, data)
	}
}

// A skipped fact stays the question it was when another one is accepted: it is
// not asked again.
func TestProfileTuneSkippedFact(t *testing.T) {
	text := strings.Replace(tunedProfile,
		"  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
		"  #facts:\n    #clusterName: c1\n    #region: r1\n", 1)
	got, status, after, err := tune(t, text, "s", "s", "s", "y", "y", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	if want := switched(text, "facts", "region"); after != want {
		t.Errorf("the file is:\n%s\nwant:\n%s", after, want)
	}
	if strings.Contains(got, "5 of ") {
		t.Errorf("a skipped fact was asked again:\n%s", got)
	}
}

// A character that is a space to Unicode and none to YAML belongs to the line: a
// skipped fact stays its question, and the value is taken with it.
func TestProfileTuneNoBreakSpace(t *testing.T) {
	for name, line := range map[string]string{
		"in a comment": "#clusterName: c1 # ours\u00a0",
		"in the value": "#clusterName: c1\u00a0",
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(tunedProfile,
				"  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
				"  #facts:\n    "+line+"\n    #region: r1\n", 1)
			// The skipped cluster name must not come back after the region.
			got, _, after, err := tune(t, text, "s", "s", "s", "y", "y")
			if err != nil {
				t.Fatal(err)
			}
			if want := switched(text, "facts", "region"); after != want {
				t.Errorf("the file is %q, want %q:\n%s", after, want, got)
			}
			got, _, after, err = tune(t, text, "s", "s", "y", "s", "y")
			if err != nil {
				t.Fatal(err)
			}
			if want := switched(text, "facts", "clusterName"); after != want {
				t.Errorf("the file is %q, want %q:\n%s", after, want, got)
			}
		})
	}
}

// YAML ends a line at more than a line feed. The "#" lines are counted by line
// feeds, so a file with another line end is refused before anything is asked.
func TestProfileTuneOtherLineEnds(t *testing.T) {
	for _, end := range []string{"\r", "\u0085", "\u2028", "\u2029"} {
		text := strings.Replace(tunedProfile, "['*.apps.example.com']\n",
			"['*.apps.example.com']"+end+"      ## Router (example).\n", 1)
		got, status, after, err := tune(t, text, "s", "y", "y")
		if err == nil || status != 1 || after != text || got != "" {
			t.Errorf("%q: status %d, error %v, file changed: %t\n%s", end, status, err, after != text, got)
		}
	}
}

// The last question offers the numbers it takes, where one of them is gone.
func TestProfileTuneNumbersWithAGap(t *testing.T) {
	text := strings.Replace(tunedProfile, "  apis: [networking.k8s.io/v1/NetworkPolicy]\n",
		"  #apis: [networking.k8s.io/v1/NetworkPolicy]\n  #networkPolicies: unenforced\n", 1)
	// The skipped trafficFrom is settled by saying that nothing is enforced.
	got, status, _, err := tune(t, text, "y", "s", "2", "y", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	if !strings.Contains(got, "[1, 3] change that one") {
		t.Errorf("printed:\n%s", got)
	}
}

// A file that may not be written is not replaced by another one.
func TestProfileTuneReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only file")
	}
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte(tunedProfile), 0o400); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runProfileTune(&typed{lines: []string{"y", "y", "y"}}, &out, path)
	if err == nil {
		t.Errorf("no error:\n%s", out.String())
	}
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != tunedProfile {
		t.Errorf("error %v, the file is:\n%s", readErr, data)
	}
}

// A link that points elsewhere by the end writes neither file.
func TestProfileTuneLinkMovedMeanwhile(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	link := filepath.Join(dir, "platform.yaml")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte(tunedProfile), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(first, link); err != nil {
		t.Fatal(err)
	}
	answers := &typed{lines: []string{"y", "y", "y"}, before: map[int]func(){2: func() {
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(second, link); err != nil {
			t.Fatal(err)
		}
	}}}
	var out bytes.Buffer
	err := runProfileTune(answers, &out, link)
	if err == nil || !strings.Contains(err.Error(), "changed since it was read") {
		t.Errorf("error %v", err)
	}
	for _, path := range []string{first, second} {
		if data, readErr := os.ReadFile(path); readErr != nil || string(data) != tunedProfile {
			t.Errorf("error %v, %s is:\n%s", readErr, path, data)
		}
	}
}

// The permissions that stay include the ones beside read, write and run.
func TestProfileTuneKeepsTheWholeMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte(tunedProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, os.ModeSetgid|0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode()&os.ModeSetgid == 0 {
		t.Skip("this file system takes no set-group-ID bit")
	}
	var out bytes.Buffer
	if err := runProfileTune(&typed{lines: []string{"y", "y", "y"}}, &out, path); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(path); err != nil || after.Mode() != before.Mode() {
		t.Errorf("mode %v, want %v, error %v", after.Mode(), before.Mode(), err)
	}
}

// A file that somebody else changed meanwhile is left as they made it.
func TestProfileTuneFileChangedMeanwhile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte(tunedProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	theirs := tunedProfile + "# theirs\n"
	answers := &typed{lines: []string{"y", "y", "y"}, before: map[int]func(){2: func() {
		if err := os.WriteFile(path, []byte(theirs), 0o600); err != nil {
			t.Fatal(err)
		}
	}}}
	var out bytes.Buffer
	err := runProfileTune(answers, &out, path)
	if err == nil || !strings.Contains(err.Error(), "changed since it was read") {
		t.Errorf("error %v", err)
	}
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != theirs {
		t.Errorf("error %v, the file is:\n%s", readErr, data)
	}
}

func TestProfileTuneRefuses(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"open.yaml":    tunedProfile,
		"refused.yaml": without(t, "serves: [fast, bulk, shared]", "serves: [fast, quick]"),
	})
	path := filepath.Join(dir, "open.yaml")

	// Without a terminal it asks nothing and names the command that does not ask.
	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetIn(strings.NewReader("y\ny\ny\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"profile", "tune", path})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "kurel profile check "+path) {
		t.Errorf("error %v", err)
	}
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != tunedProfile {
		t.Errorf("the file changed: %v", readErr)
	}

	var out bytes.Buffer
	err = runProfileTune(strings.NewReader(""), &out, filepath.Join(dir, "refused.yaml"))
	if err == nil || !strings.Contains(err.Error(), "(line 9)") || out.Len() > 0 {
		t.Errorf("error %v, printed %q", err, out.String())
	}
}

// Two Gateways of one name are one subject with two points: a value settles
// where one point of the two is gone.
func TestProfileTuneTwoGatewaysOfOneName(t *testing.T) {
	const (
		one = "    - {name: web, type: gateway.networking.k8s.io/v1/Gateway, namespace: one, tls: gateway, " +
			"default: true, serves: [public], trafficFrom: [{namespace: r}]}\n"
		two = "    - {name: web, type: gateway.networking.k8s.io/v1/Gateway, namespace: two, tls: gateway, " +
			"serves: [internal], trafficFrom: [{namespace: r}]}\n"
	)
	text := without(t, webLine, one+two)

	got, status, after, err := tune(t, text, "['*.one.example.com']", "['*.two.example.com']", "y")
	want := strings.NewReplacer(
		one, strings.Replace(one, "]}\n", "], hostnames: ['*.one.example.com']}\n", 1),
		two, strings.Replace(two, "]}\n", "], hostnames: ['*.two.example.com']}\n", 1),
	).Replace(text)
	if err != nil || status != 0 || after != want {
		t.Errorf("status %d, error %v, the file is:\n%s\nwant:\n%s\n%s", status, err, after, want, got)
	}

	// A host name with no wildcard leaves both points open.
	got, status, after, err = tune(t, text, "['shop.example.com']", "s", "s")
	if err != nil || status != 2 || after != text {
		t.Errorf("status %d, error %v, file changed: %t\n%s", status, err, after != text, got)
	}
	if want := "refused: that leaves the point open\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// specless is a platform file with no "spec" key.
const specless = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: checked}
`

// A "spec" that the file does not have is added with the first line under it,
// and goes with it again.
func TestProfileTuneWithoutSpec(t *testing.T) {
	const added = "spec:\n  apis: [networking.k8s.io/v1/NetworkPolicy]\n"
	crlf := func(text string) string { return strings.ReplaceAll(text, "\n", "\r\n") }
	noEnd := strings.TrimSuffix(crlf(specless), "\r\n")
	for name, tt := range map[string]struct {
		text    string
		answers []string
		want    string
		status  int
	}{
		"written": {specless, []string{"1", "y", "y"}, specless + added, 0},
		"no last line end": {
			noEnd, []string{"1", "y", "y"}, crlf(specless) + strings.TrimSuffix(crlf(added), "\r\n"), 0,
		},
		"taken back": {specless, []string{"1", "y", "1", "s"}, specless, 2},
	} {
		t.Run(name, func(t *testing.T) {
			got, status, after, err := tune(t, tt.text, tt.answers...)
			if err != nil || status != tt.status || after != tt.want {
				t.Errorf("status %d, error %v, the file is %q, want %q:\n%s", status, err, after, tt.want, got)
			}
		})
	}
}

// A "spec" goes to the indentation of the first key, and not into a file that
// merges keys into its root or has a document marker below that key.
func TestProfileTuneWhereSpecGoes(t *testing.T) {
	const added = "spec:\n  apis: [networking.k8s.io/v1/NetworkPolicy]\n"
	indented := "  " + strings.ReplaceAll(strings.TrimSuffix(specless, "\n"), "\n", "\n  ") + "\n"

	got, _, after, err := tune(t, "--- !!map\n"+specless, "1", "y", "y")
	if want := "--- !!map\n" + specless + added; err != nil || after != want {
		t.Errorf("error %v, the file is %q, want %q:\n%s", err, after, want, got)
	}

	for name, text := range map[string]string{
		"a merged spec":        specless + "<<: {spec: {}}\n",
		"an end marker":        indented + "...\n",
		"a second empty start": specless + "---\n",
	} {
		t.Run(name, func(t *testing.T) {
			got, status, after, err := tune(t, text, "1", "y", "s")
			if err != nil || status != 2 || after != text {
				t.Errorf("status %d, error %v, the file is %q:\n%s", status, err, after, got)
			}
			if want := "Add it yourself:"; !strings.Contains(got, want) {
				t.Errorf("missing %q in:\n%s", want, got)
			}
		})
	}
}

// A second change below the "spec:" that the first one added stands on it.
func TestProfileTuneAddedSpecHoldsMore(t *testing.T) {
	const metrics = "metrics: {trafficFrom: [{namespace: monitoring}]}\n"
	got, status, after, err := tune(t, specless+"  #"+metrics, "1", "y", "y", "1", "y")
	if err != nil || status != 0 {
		t.Fatalf("status %d, error %v:\n%s", status, err, got)
	}
	want := specless + "spec:\n  apis: [networking.k8s.io/v1/NetworkPolicy]\n  " + metrics
	if after != want {
		t.Errorf("the file is:\n%s\nwant:\n%s\n%s", after, want, got)
	}
	if want := "not taken back: change 2 needs 1, so take 2 back first.\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// A field that takes a boolean says so, also where the line offers it as "yes".
func TestProfileTuneWrongBoolean(t *testing.T) {
	text := without(t, vaultLine,
		"    - name: vault\n      type: external-secrets.io/v1/ClusterSecretStore\n      #default: yes\n")
	// "null" parses and is no boolean either.
	for _, value := range []string{"maybe", "null"} {
		got, status, after, err := tune(t, text, "e", value, "s")
		if err != nil || status != 2 || after != text {
			t.Errorf("%s: status %d, error %v, file changed: %t\n%s", value, status, err, after != text, got)
		}
		if want := "refused: default takes true or false\n"; !strings.Contains(got, want) {
			t.Errorf("%s: missing %q in:\n%s", value, want, got)
		}
	}
}

// The list of changes shows each line as the file will hold it, also where a
// later answer wrote the line again.
func TestProfileTuneListsTheLinesAsTheyStand(t *testing.T) {
	const (
		found   = "- {name: web, type: networking.k8s.io/v1/IngressClass, default: true, hostnames: ['*.apps.example.com']}"
		allowed = "- {name: web, type: networking.k8s.io/v1/IngressClass, default: true, " +
			"hostnames: ['*.apps.example.com'], trafficFrom: [{namespace: traefik}]}"
		both = "- {name: web, type: networking.k8s.io/v1/IngressClass, default: true, " +
			"hostnames: ['*.apps.example.com'], trafficFrom: [{namespace: traefik}], serves: [public]}"
	)
	text := without(t, webLine, "    "+found+"\n")
	// serves is skipped, trafficFrom typed, then serves taken up.
	got, status, after, err := tune(t, text, "s", "[{namespace: traefik}]", "1", "[public]", "y")
	if err != nil || status != 0 || after != strings.Replace(text, found, both, 1) {
		t.Fatalf("status %d, error %v, the file is:\n%s\n%s", status, err, after, got)
	}
	want := "Changes\n" +
		"  1  IngressClass web\n     - " + allowed + "\n     + " + both + "\n" +
		"  2  IngressClass web\n     - " + found + "\n     + " + both + "\n"
	if !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// yes accepts every question of a session, takes the first of a choice and
// skips where it is asked for a value. It stops answering after a while, so that
// a session that asks for ever ends.
type yes struct {
	out   *bytes.Buffer
	reads *int
}

func (r yes) Read(p []byte) (int, error) {
	if *r.reads++; *r.reads > 200 {
		return 0, io.EOF
	}
	printed := r.out.String()
	last := printed[strings.LastIndex(printed, "\n")+1:]
	answer := "s\n"
	switch {
	case strings.HasPrefix(last, "[y] accept"), strings.HasPrefix(last, "Write "):
		answer = "y\n"
	case strings.HasPrefix(last, "[1-"):
		answer = "1\n"
	}
	return copy(p, answer), nil
}

// Every "#" line a session offers for the draft of a full cluster switches on to
// a file a build takes.
func TestProfileTuneDiscoveredDraft(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "discover", "testdata", "full-cluster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runProfileTune(yes{&out, new(int)}, &out, path); err != nil {
		t.Fatalf("%v:\n%s", err, out.String())
	}
	for _, part := range []string{"refused:", "not done:"} {
		if strings.Contains(out.String(), part) {
			t.Errorf("unwanted %q in:\n%s", part, out.String())
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	points, err := oam.OpenProfilePoints(after)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range tuneQuestions(points) {
		takes := slices.ContainsFunc(q.choices, func(set []oam.ProfileFix) bool {
			return set[0].Line > 0 && !slices.ContainsFunc(set, needsValue)
		})
		if takes && !q.point.NotOffered {
			t.Errorf("%s: %s still has a \"#\" line to take", q.point.Subject, q.point.Missing)
		}
	}
	// Yes to everything writes no example for the cluster's, and does write what
	// the draft guessed.
	for _, line := range []string{
		"#hostnames: ['*.apps.example.com']", "#metrics:", "#clusterName:", "#provider:",
		" region: eu-west", " baseDomain: example.com",
	} {
		if !strings.Contains(string(after), line) {
			t.Errorf("missing %q in:\n%s", line, after)
		}
	}
}
