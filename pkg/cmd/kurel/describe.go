package kurel

import (
	"bytes"
	"cmp"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

type describeOptions struct {
	buildOptions
	defaults bool
}

func newDescribeCommand() *cobra.Command {
	opts := &describeOptions{}

	cmd := &cobra.Command{
		Use:   "describe <package>",
		Short: "Say what a package can do, or what one install of it produces",
		Long: `Without --values, --set or --defaults, describe says what a package can do: its
settings and features, the class aliases it uses, the Secrets it wants and what
it asks the platform, and with --profile what each alias gets on that cluster.

With one of them it says what one install produces: it builds as build does and
lists the components and what decided each condition, the checks that passed,
the class each class property got, the platform's answers, the Secrets or store
keys to fill and the objects by name. --defaults is the install with the
package's defaults only.

It writes no manifests, and a refusal writes nothing to stdout.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDescribe(cmd, args[0], opts)
		},
	}

	addInstallFlags(cmd, &opts.buildOptions)
	// What a flag left out means depends on the mode.
	for flag, usage := range map[string]string{
		"name":      "application name (default: with values the first label of the package name, without them {name})",
		"namespace": `namespace (default: with values "default", without them {namespace})`,
		"profile":   "platform file, a ClusterProfile (default: with values the empty profile, without them none)",
	} {
		cmd.Flags().Lookup(flag).Usage = usage
	}
	cmd.Flags().BoolVar(&opts.defaults, "defaults", false, "describe the install with the package's defaults only")

	return cmd
}

func runDescribe(cmd *cobra.Command, dir string, opts *describeOptions) error {
	given := len(opts.values) > 0 || len(opts.set) > 0
	// The three flags of values choose the mode, and no other flag does.
	switch {
	case !given && !opts.defaults:
		return runDescribePackage(cmd, dir, opts)
	case given && opts.defaults:
		return errors.New("--defaults is the install with no values: leave it out with --values or --set")
	}
	if err := checkNamespace(cmd, opts.namespace); err != nil {
		return err
	}

	pkg, err := loadPackage(cmd.Context(), cmd.CommandPath(), dir)
	if err != nil {
		return err
	}
	in, err := buildInput(cmd, pkg, &opts.buildOptions)
	if err != nil {
		return err
	}
	res, err := libkurel.Build(cmd.Context(), in)
	if err != nil {
		return err
	}
	secrets, err := secretValues(res.YAML)
	if err != nil {
		return err
	}

	if _, err := io.WriteString(cmd.OutOrStdout(), describe(res, secrets)); err != nil {
		return errors.Wrap(err, "writing to stdout")
	}
	return nil
}

// describe renders the report of a build and the names of its objects, a section
// after another. It takes all it says from them. secrets is as for printReport.
func describe(res *libkurel.BuildResult, secrets []string) string {
	report := res.Report
	sections := []string{
		describeHead(report, secrets),
		section("Features", featureRows(report.Features, secrets)),
		section("Components", componentRows(report.Components, secrets)),
		section("Not built", notBuiltRows(report.NotBuilt, secrets)),
		section("Checks", checkRows(report.Checks, secrets)),
		section("Classes", classRows(report)),
		section("Platform questions", questionRows(report.Questions, secrets)),
		section("Hosts", hostRows(report.Hosts, secrets)),
	}

	var filled, unrestarted bytes.Buffer
	printSecrets(&filled, report.Secrets, secrets, true)
	printUnrestarted(&unrestarted, report.UnrestartedSecrets)

	var each, objects []string
	for _, w := range report.ReadsEachRun {
		each = append(each, w.Kind+" "+w.Name)
	}
	for _, o := range report.Objects {
		objects = append(objects, shown(o.Kind, secrets)+" "+shown(o.Name, secrets))
	}
	var apis []string
	for _, api := range report.APIs {
		apis = append(apis, shown(api, secrets))
	}

	sections = append(sections,
		filled.String(),
		unrestarted.String(),
		section("Read at each run", each),
		section("Left out of the NetworkPolicy rules", report.OmittedPeers),
		section("Warnings", warningRows(report.Warnings)),
		section("API kinds", apis),
		// The count is said also where there is no object to list.
		cmp.Or(section(sprintf("Objects (%d)", len(objects)), objects), "Objects (0)\n"),
	)
	return strings.Join(slices.DeleteFunc(sections, func(s string) bool { return s == "" }), "\n")
}

func describeHead(report libkurel.BuildReport, secrets []string) string {
	namespace := report.Namespace
	if report.NamespaceDefaulted {
		namespace += " (no -n given)"
	}
	profile := report.Profile
	if profile == "" {
		profile = "none given"
	}
	values := "defaults"
	if len(report.ValueSources) > 0 {
		for i, source := range report.ValueSources {
			separator := ", "
			if i == 0 {
				separator = ", then "
			}
			values += separator + shown(source, secrets)
		}
	}
	return sprintf("Package      %s %s\nApplication  %s in namespace %s\nProfile      %s\nValues       %s\n",
		report.PackageName, report.PackageVersion, report.Name, namespace, profile, values)
}

// section is heading over the rows, each indented and its tab-separated cells in
// columns, or "" where there are no rows.
func section(heading string, rows []string) string {
	if len(rows) == 0 {
		return ""
	}
	var out bytes.Buffer
	out.WriteString(heading + "\n")
	table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		printf(table, "  %s\n", row)
	}
	// A buffer takes every write.
	_ = table.Flush()
	return out.String()
}

// featureRows say of each feature whether it is on, and who decided it.
func featureRows(features []libkurel.BuiltFeature, secrets []string) []string {
	var rows []string
	for _, f := range features {
		state := "off"
		if f.On {
			state = "on"
		}
		rows = append(rows, shown(f.Name, secrets)+"\t"+state+"\t"+shown(f.Source, secrets))
	}
	return rows
}

// hostRows are the host names by component, one row each.
func hostRows(hosts []oam.RouteHost, secrets []string) []string {
	var rows []string
	for _, h := range hosts {
		host := "every host name"
		if h.Host != "" {
			host = shown(h.Host, secrets)
		}
		rows = append(rows, shown(h.Component, secrets)+"\t"+host)
	}
	return rows
}

// componentRows are each component, and under it the traits of its entry that
// have a condition, added or left out.
func componentRows(components []libkurel.BuiltComponent, secrets []string) []string {
	var rows []string
	for _, c := range components {
		row := c.ID + "\t" + c.Type + "\t" + c.Name
		if explained := explained(c.When, c.ForEach, c.Reads, secrets); explained != "" {
			row += "\t" + explained
		}
		rows = append(rows, row)
		for _, t := range c.Traits {
			name := t.Type
			if t.Nth > 0 {
				name += " #" + strconv.Itoa(t.Nth)
			}
			state := "left out"
			if t.Added {
				state = "added"
			}
			rows = append(rows, "\t"+shown(name, secrets)+"\t"+state+"\t"+explained(t.When, "", t.Reads, secrets))
		}
	}
	return rows
}

func notBuiltRows(skipped []libkurel.SkippedComponent, secrets []string) []string {
	var rows []string
	for _, c := range skipped {
		rows = append(rows, c.ID+"\t"+explained(c.When, c.ForEach, c.Reads, secrets))
	}
	return rows
}

// checkRows are the checks of the package: a report holds those that passed.
func checkRows(checks []libkurel.PassedCheck, secrets []string) []string {
	var rows []string
	for _, c := range checks {
		rows = append(rows, shown(c.Message, secrets)+"\tpassed")
	}
	return rows
}

// explained is the condition of an entry or a trait and what it read, as one cell:
// the two together can spell a value.
func explained(when, forEach string, reads []libkurel.ConditionRead, secrets []string) string {
	return shown(condition(when, forEach, secrets)+because(reads, secrets), secrets)
}

// because is what the conditions of a row read, or "".
func because(reads []libkurel.ConditionRead, secrets []string) string {
	if len(reads) == 0 {
		return ""
	}
	parts := make([]string, len(reads))
	for i, r := range reads {
		parts[i] = shown(r.Name+" = "+r.Value, secrets)
	}
	return ", because " + strings.Join(parts, ", ")
}

// condition is what an entry of a package declares about being built.
func condition(when, forEach string, secrets []string) string {
	var parts []string
	// The white space around an expression says nothing: a block scalar ends in a
	// line break.
	if forEach != "" {
		parts = append(parts, "forEach "+shown(strings.TrimSpace(forEach), secrets))
	}
	if when != "" {
		parts = append(parts, "when "+shown(strings.TrimSpace(when), secrets))
	}
	return strings.Join(parts, ", ")
}

// shown is text that the package or a person wrote, as a cell, or a note that it
// is left out where it holds a value of a Secret, by the rule of description.
func shown(text string, secrets []string) string {
	if holdsSecret(text, secrets) {
		return "(left out: it holds a value of a Secret)"
	}
	return cell(text)
}

// cell is s as one cell of a table: quoted where it would break the line or the
// columns, or where white space around it would not be seen.
func cell(s string) string {
	// Text that is no UTF-8 is quoted too: the table writer takes the byte 0xff
	// for an escape.
	breaks := func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) }
	if strings.ContainsFunc(s, breaks) || !utf8.ValidString(s) || s != strings.TrimSpace(s) {
		return strconv.Quote(s)
	}
	return s
}

// classRows are the class each class property got, a row that says the same as
// an earlier one left out.
func classRows(report libkurel.BuildReport) []string {
	var rows []string
	for _, c := range report.Classes {
		property := c.Path
		if c.Trait != "" {
			property = c.Trait + " " + c.Path
		}
		kind := c.Kind[strings.LastIndex(c.Kind, "/")+1:]
		alias, class := c.Alias, c.Class
		if alias == "" {
			alias = "-"
		}
		if class == "" {
			class = "(none)"
		}
		row := c.Component + "\t" + property + "\t" + kind + "\t" + alias + "\t-> " + class + "\t" + string(c.How)
		if !slices.Contains(rows, row) {
			rows = append(rows, row)
		}
	}
	return rows
}

func questionRows(questions []libkurel.PlatformQuestion, secrets []string) []string {
	var rows []string
	for _, q := range questions {
		answer := q.Answer
		switch {
		case answer == "":
			answer = "(none)"
		case q.Function == "fact":
			// A fact is what a person stated, so it can be a value of a Secret.
			answer = shown(answer, secrets)
		}
		row := questionText(q.Function, q.Args) + "\t" + answer
		if q.Source != "" {
			row += "\t" + cell("(from "+q.Source+")")
		}
		rows = append(rows, row)
	}
	return rows
}

// questionText writes a question to the platform as the call that asks it.
func questionText(function string, args []string) string {
	args = slices.Clone(args)
	// A domain asked with no alias is that of the default class; a class type
	// asked with no alias is written as the call with one argument.
	if function == "domain" && len(args) == 1 && args[0] == "" {
		args[0] = "the default class"
	}
	for len(args) > 0 && args[len(args)-1] == "" {
		args = args[:len(args)-1]
	}
	return cell("platform." + function + "(" + strings.Join(args, ", ") + ")")
}

func warningRows(warnings []libkurel.Warning) []string {
	var rows []string
	for _, w := range warnings {
		if w.Path != "" {
			rows = append(rows, cell(w.Path+": "+w.Text))
			continue
		}
		rows = append(rows, cell(w.Text))
	}
	return rows
}
