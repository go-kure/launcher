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

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
)

type describeOptions struct {
	buildOptions
	defaults bool
}

func newDescribeCommand() *cobra.Command {
	opts := &describeOptions{}

	cmd := &cobra.Command{
		Use:   "describe <package>",
		Short: "Say what one install of a package produces",
		Long: `Describe builds a package as build does, with the values and the platform file
given, and writes to stdout what that build decided: the components, the class
each class property got, what the package asked the platform, the Secrets or
store keys to fill, and the objects by name. It writes no manifests.

It describes one install, so it takes --values or --set, or --defaults for an
install with the package's defaults only. A refused build writes nothing to
stdout.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDescribe(cmd, args[0], opts)
		},
	}

	addInstallFlags(cmd, &opts.buildOptions)
	cmd.Flags().BoolVar(&opts.defaults, "defaults", false, "describe the install with the package's defaults only")

	return cmd
}

func runDescribe(cmd *cobra.Command, dir string, opts *describeOptions) error {
	given := len(opts.values) > 0 || len(opts.set) > 0
	switch {
	case !given && !opts.defaults:
		return errors.New("describe says what one install produces: give --values, --set or --defaults")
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
		describeHead(report),
		section("Components", componentRows(report.Components, secrets)),
		section("Not built", notBuiltRows(report.NotBuilt, secrets)),
		section("Classes", classRows(report)),
		section("Platform questions", questionRows(report.Questions, secrets)),
	}

	var filled, unrestarted bytes.Buffer
	printSecrets(&filled, report.Secrets, secrets)
	printUnrestarted(&unrestarted, report.UnrestartedSecrets)

	var each, warnings, objects []string
	for _, w := range report.ReadsEachRun {
		each = append(each, w.Kind+" "+w.Name)
	}
	for _, w := range report.Warnings {
		if w.Path != "" {
			warnings = append(warnings, cell(w.Path+": "+w.Text))
			continue
		}
		warnings = append(warnings, cell(w.Text))
	}
	for _, o := range res.Objects {
		objects = append(objects, (*o).GetObjectKind().GroupVersionKind().Kind+" "+(*o).GetName())
	}

	sections = append(sections,
		filled.String(),
		unrestarted.String(),
		section("Read at each run", each),
		section("Left out of the NetworkPolicy rules", report.OmittedPeers),
		section("Warnings", warnings),
		section("API kinds", report.APIs),
		// The count is said also where there is no object to list.
		cmp.Or(section(sprintf("Objects (%d)", len(objects)), objects), "Objects (0)\n"),
	)
	return strings.Join(slices.DeleteFunc(sections, func(s string) bool { return s == "" }), "\n")
}

func describeHead(report libkurel.BuildReport) string {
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
		values += ", then " + strings.Join(report.ValueSources, ", ")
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

func componentRows(components []libkurel.BuiltComponent, secrets []string) []string {
	var rows []string
	for _, c := range components {
		row := c.ID + "\t" + c.Type + "\t" + c.Name
		if condition := condition(c.When, c.ForEach, secrets); condition != "" {
			row += "\t" + condition
		}
		rows = append(rows, row)
	}
	return rows
}

func notBuiltRows(skipped []libkurel.SkippedComponent, secrets []string) []string {
	var rows []string
	for _, c := range skipped {
		rows = append(rows, c.ID+"\t"+condition(c.When, c.ForEach, secrets))
	}
	return rows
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
	if strings.ContainsFunc(s, unicode.IsControl) || s != strings.TrimSpace(s) {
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
		args := slices.Clone(q.Args)
		// A domain asked with no alias is that of the default class; a class
		// type asked with no alias is written as the call with one argument.
		if q.Function == "domain" && len(args) == 1 && args[0] == "" {
			args[0] = "the default class"
		}
		for len(args) > 0 && args[len(args)-1] == "" {
			args = args[:len(args)-1]
		}
		answer := q.Answer
		switch {
		case answer == "":
			answer = "(none)"
		case q.Function == "fact":
			// A fact is what a person stated, so it can be a value of a Secret.
			answer = shown(answer, secrets)
		}
		row := cell("platform."+q.Function+"("+strings.Join(args, ", ")+")") + "\t" + answer
		if q.Source != "" {
			row += "\t" + cell("(from "+q.Source+")")
		}
		rows = append(rows, row)
	}
	return rows
}
