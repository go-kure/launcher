package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"cel.dev/cel-go/common/types"
	kcel "github.com/google/cel-go/cel"
	"k8s.io/apiserver/pkg/cel/library"
)

// The address functions are those of cel-go's network library. It says it mirrors the
// Kubernetes CEL library, and these tests hold it to that: each expression is evaluated by the
// environment of a model and by the Kubernetes library, over the same text, and the two give
// the same value or both fail. %[1]s stands for the variable that holds the text.

// kubernetesResult evaluates expr over text with the Kubernetes library.
func kubernetesResult(t *testing.T, env *kcel.Env, expr, text string) (any, error) {
	t.Helper()
	ast, iss := env.Compile(fmt.Sprintf(expr, "x"))
	if iss.Err() != nil {
		t.Fatalf("test bug: %s: %v", expr, iss.Err())
	}
	prog, err := env.Program(ast)
	if err != nil {
		t.Fatalf("test bug: %s: %v", expr, err)
	}
	out, _, err := prog.Eval(map[string]any{"x": text})
	if err != nil {
		return nil, err
	}
	return out.Value(), nil
}

func sameAsKubernetes(t *testing.T, exprs, texts []string) {
	t.Helper()
	env, err := kcel.NewEnv(library.IP(), library.CIDR(), kcel.Variable("x", kcel.StringType))
	if err != nil {
		t.Fatalf("test bug: the Kubernetes environment: %v", err)
	}
	gave, failed := 0, 0
	for _, expr := range exprs {
		for _, text := range texts {
			want, wantErr := kubernetesResult(t, env, expr, text)
			got, gotErr := evalText(t, fmt.Sprintf(expr, "inputs.image"), text)
			switch {
			case wantErr != nil:
				failed++
				if gotErr == nil {
					t.Errorf("%s of %q gave %v, Kubernetes refuses it: %v", expr, text, got, wantErr)
				}
			case gotErr != nil:
				t.Errorf("%s of %q failed: %v, Kubernetes gives %v", expr, text, gotErr, want)
			default:
				gave++
				if got != want {
					t.Errorf("%s of %q gave %#v, Kubernetes gives %#v", expr, text, got, want)
				}
			}
		}
	}
	// control: the texts hold both kinds
	if gave == 0 || failed == 0 {
		t.Fatalf("test bug: %d values and %d failures", gave, failed)
	}
}

func TestAddressFunctionsAgreeWithKubernetes(t *testing.T) {
	sameAsKubernetes(t, []string{
		"isIP(%[1]s)",
		"ip.isCanonical(%[1]s)",
		"string(ip(%[1]s))",
		"ip(%[1]s).family()",
		"ip(%[1]s).isUnspecified()",
		"ip(%[1]s).isLoopback()",
		"ip(%[1]s).isLinkLocalMulticast()",
		"ip(%[1]s).isLinkLocalUnicast()",
		"ip(%[1]s).isGlobalUnicast()",
		"ip(%[1]s) == ip('2001:db8::1')",
	}, []string{
		"10.0.0.1", "127.0.0.1", "0.0.0.0", "255.255.255.255", "224.0.0.1", "169.254.169.254",
		"::", "::1", "ff02::1", "fe80::1", "2001:db8::1", "2001:DB8:0:0:0:0:0:1",
		"64:ff9b::192.0.2.1",                // IPv6 with a dotted ending
		"::ffff:1.2.3.4", "::ffff:c000:201", // IPv4-mapped
		"fe80::1%eth0", "010.0.0.1", "127.0.0.256", "10.0.0.0/8", "",
	})
}

func TestCIDRFunctionsAgreeWithKubernetes(t *testing.T) {
	sameAsKubernetes(t, []string{
		"isCIDR(%[1]s)",
		"string(cidr(%[1]s))",
		"string(cidr(%[1]s).ip())",
		"string(cidr(%[1]s).masked())",
		"cidr(%[1]s).prefixLength()",
		"cidr(%[1]s).containsIP('10.1.2.3')",
		"cidr(%[1]s).containsIP(ip('192.168.1.7'))",
		"cidr(%[1]s).containsCIDR('10.1.0.0/16')",
		"cidr(%[1]s).containsCIDR(cidr('192.168.1.0/28'))",
		"cidr('10.0.0.0/8').containsIP(%[1]s)",
		"cidr('10.0.0.0/8').containsCIDR(%[1]s)",
		"cidr(%[1]s) == cidr('2001:db8::/32')",
		"cidr(%[1]s) == cidr(%[1]s).masked()",
	}, []string{
		"10.0.0.0/8", "192.168.1.5/24", "192.168.1.0/24", "10.1.0.0/16", "0.0.0.0/0",
		"::1/128", "2001:db8::/32", "2001:DB8:0::/32", "64:ff9b::192.0.2.0/120",
		"::ffff:1.2.3.4/120", "fe80::%eth0/64", "010.0.0.0/8", "10.0.0.0/33",
		"10.0.0.0", "10.1.2.3", "",
	})
}

// isMask is cel-go's and Kubernetes 0.37 has no such function.
func TestCIDRIsMask(t *testing.T) {
	for text, want := range map[string]bool{"192.168.1.0/24": true, "192.168.1.5/24": false} {
		if got, err := evalText(t, "cidr(inputs.image).isMask()", text); err != nil || got != want {
			t.Errorf("isMask of %s gave %v, %v, want %v", text, got, err, want)
		}
	}
}

// cel-go's errors quote the text. A failure names its reason and never a value of an input.
func TestAddressRefusalQuotesNoInput(t *testing.T) {
	const notIP, zone, mapped, notCIDR = "not an IP address", "with a zone is not allowed", "an IPv4-mapped IPv6 address is not allowed", "not a CIDR"
	for _, tc := range []struct{ expr, input, secret, reason string }{
		{"string(ip(inputs.image))", "sentinel", "sentinel", notIP},
		{"ip.isCanonical(inputs.image)", "sentinel", "sentinel", notIP},
		{"cidr('10.0.0.0/8').containsIP(inputs.image)", "sentinel", "sentinel", notIP},
		{"string(ip(inputs.image))", "fe80::1%sentinel", "sentinel", zone},
		{"string(ip(inputs.image))", "::ffff:10.11.12.13", "10.11.12.13", mapped},
		{"string(cidr(inputs.image))", "::ffff:10.11.12.0/120", "10.11.12", mapped},
		{"string(cidr(inputs.image))", "sentinel", "sentinel", notCIDR},
		{"cidr('10.0.0.0/8').containsCIDR(inputs.image)", "sentinel/8", "sentinel", notCIDR},
		// a wrong type that only the run sees: cel-go's guard, not a panic
		{"[inputs.image, 1][0].isLoopback()", "sentinel", "sentinel", "no such overload"},
		{"cidr('10.0.0.0/8').containsIP([size(inputs.image), ''][0])", "sentinel", "sentinel", "no such overload"},
	} {
		got, err := evalText(t, tc.expr, tc.input)
		if err == nil {
			t.Errorf("%s gave %v, want a failure", tc.expr, got)
			continue
		}
		if strings.Contains(err.Error(), tc.secret) {
			t.Errorf("%s: error = %q, want the input value left out", tc.expr, err)
		}
		for _, want := range []string{"spec.locals[0].expr", tc.reason} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %q, want %q in it", tc.expr, err, want)
			}
		}
	}
}

// A literal is the author's own text: it is refused when the model loads.
func TestAddressLiteralIsRefusedAtLoad(t *testing.T) {
	for expr, cause := range map[string]string{
		"isIP(string(ip('nope')))":   "invalid ip argument",
		"isIP(string(cidr('nope')))": "invalid cidr argument",
	} {
		wantCompileRefusal(t, oneValue(t, "${"+expr+"}"), "spec.locals[0].expr", cause)
	}
}

// As a quantity, an address lives inside one expression: a document holds its string.
func TestAddressStaysInItsExpression(t *testing.T) {
	for _, value := range []string{"ip('10.0.0.1')", "cidr('10.0.0.0/8')"} {
		for _, expr := range []string{
			"${" + value + "}",
			"${[" + value + "]}",
			"${{'a': " + value + "}}",
			"${{" + value + ": 'a'}}",
		} {
			wantCompileRefusal(t, oneValue(t, expr), "spec.locals[0].expr", "write string(value)")
		}
		for _, tmpl := range []string{"${" + value + "}", "a-${" + value + "}"} {
			wantCompileRefusal(t, propModel(t, tmpl), propSite, "write string(value)")
		}
		for _, expr := range []string{
			"[" + value + ", 1]",
			"[" + value + ", 1][0]",
			"{'a': " + value + ", 'b': 1}",
			"json.encode(" + value + ")",
			"json.encode({'a': " + value + "})",
			"yaml.encode([" + value + "])",
			"'%s'.format([[" + value + ", 1][0]])",
			"'%s'.format([[{'a': " + value + "}, 1][0]])",
		} {
			got, err := evalValue(t, expr)
			if err == nil || !strings.Contains(err.Error(), "write string(value)") {
				t.Errorf("%s gave %#v, %v, want a refusal that names string(value)", expr, got, err)
			}
		}
	}
}

// format names one of the values it cannot print, and the same one in every run.
func TestFormatOfAddressAndQuantityGivesOneError(t *testing.T) {
	const expr = "'%s'.format([[{'a': quantity('1'), 'b': ip('10.0.0.1'), 'c': cidr('10.0.0.0/8')}, 1][0]])"
	first := ""
	for range 50 {
		_, err := evalValue(t, expr)
		if err == nil {
			t.Fatal("want a refusal")
		}
		if first == "" {
			first = err.Error()
		}
		if err.Error() != first {
			t.Fatalf("two runs gave %q and %q", first, err)
		}
	}
}

// The library adds functions and types named ip, cidr and net.IP. A variable of that name
// that a model has today reads as before.
func TestVariablesNamedAsTheAddressFunctions(t *testing.T) {
	for expr, want := range map[string]any{
		"cel.bind(ip, 'abc', ip.size())":                         int64(3),
		"cel.bind(cidr, {'prefixLength': 4}, cidr.prefixLength)": int64(4),
		"cel.bind(ip, {'family': 'x'}, ip.family)":               "x",
		"cel.bind(ip, 'a', cel.bind(cidr, 'b', ip + cidr))":      "ab",
		"['a'].map(ip, ip + '!')[0]":                             "a!",
		"[1, 2].all(cidr, cidr > 0)":                             true,
		"cel.bind(net, {'IP': 7}, net.IP)":                       int64(7),
		"[{'CIDR': 8}].map(net, net.CIDR)[0]":                    int64(8),
		"cel.bind(ip, '::1', isIP(ip) && ip(ip).isLoopback())":   true,
		// the one function whose name begins with ip and a dot
		"cel.bind(ip, '::1', ip.isCanonical(ip))": true,
	} {
		if got, err := evalValue(t, expr); err != nil || got != want {
			t.Errorf("%s gave %#v, %v, want %#v", expr, got, err, want)
		}
	}
	m := oneValue(t, "${ip.isCanonical(locals.ip) && locals.cidr == 'c'}")
	m.Spec.Locals = append([]Local{{Name: "ip", Expr: "${'::1'}"}, {Name: "cidr", Expr: "${'c'}"}}, m.Spec.Locals...)
	sc := stdScope()
	sc.Locals = map[string]any{"ip": "::1", "cidr": "c"}
	got, _, err := mustCompile(t, m).Eval("spec.locals[2].expr", sc)
	if err != nil || got != true {
		t.Errorf("locals named ip and cidr gave %#v, %v, want true", got, err)
	}
}

// A time that a Go program puts in an input is read at its own offset, also with the type
// adapter of the network library around offsetAdapter.
func TestEnvironmentReadsATimeAtItsOffset(t *testing.T) {
	env, err := newEnv()
	if err != nil {
		t.Fatalf("newEnv: %v", err)
	}
	at := time.Date(2026, 3, 28, 0, 0, 0, 0, time.FixedZone("one", 3600))
	read, ok := env.CELTypeAdapter().NativeToValue(at).(types.Timestamp)
	if !ok || read.Location() == at.Location() {
		t.Fatalf("got %v, want the time in the zone of its offset", read)
	}
}

// A parse is priced by the length of the text, also where it fails and || drops the failure.
func TestAddressParsesSpendTheBudget(t *testing.T) {
	for _, expr := range []string{
		"cel.bind(s, " + long100k + ", lists.range(100000).all(i, !isIP(s)))",
		"cel.bind(s, " + long100k + ", lists.range(100000).all(i, !isCIDR(s)))",
		"cel.bind(s, " + long100k + ", lists.range(100000).all(i, ip(s).family() == 4 || true))",
		"cel.bind(s, " + long100k + ", lists.range(100000).all(i, cidr(s).prefixLength() == 4 || true))",
		"cel.bind(s, " + long100k + ", lists.range(100000).all(i, cidr('10.0.0.0/8').containsIP(s) || true))",
	} {
		got, err := evalValue(t, expr)
		wantCostLimit(t, got, err)
	}
}
