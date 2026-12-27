package kurel

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// ifNeeded leads what a build says where it needs a thing that it cannot have.
// Nothing here says that a build fails: only a build says that.
const ifNeeded = "if needed, a build says: "

// runDescribePackage is describe without values: what the package can do.
func runDescribePackage(cmd *cobra.Command, dir string, opts *describeOptions) error {
	// An unset variable of a script gives an empty flag, which the library
	// reads as one not given.
	if cmd.Flags().Changed("name") && opts.name == "" {
		return errors.New("--name needs a name; leave the flag out to see {name}")
	}
	if cmd.Flags().Changed("namespace") && opts.namespace == "" {
		return errors.New("-n needs a namespace; leave the flag out to see {namespace}")
	}

	pkg, err := loadPackage(cmd.Context(), cmd.CommandPath(), dir)
	if err != nil {
		return err
	}
	in := libkurel.DescribeInput{Package: pkg, Name: opts.name, Namespace: opts.namespace}
	if cmd.Flags().Changed("profile") {
		if in.Profile, err = readProfile(opts.profile); err != nil {
			return err
		}
	}
	d, err := libkurel.Describe(cmd.Context(), in)
	if err != nil {
		return err
	}

	if _, err := io.WriteString(cmd.OutOrStdout(), describePackage(d, in.Name, in.Namespace)); err != nil {
		return errors.Wrap(err, "writing to stdout")
	}
	return nil
}

// describePackage renders what the library says a package can do, a section
// after another. It takes all it says from d; name and namespace are what was
// given, "" for none.
func describePackage(d *libkurel.Description, name, namespace string) string {
	sections := []string{
		packageHead(d, name, namespace),
		sectionWith("Inputs", inputRows(d), nil),
		sectionWith("Classes", classUseRows(d.Classes), func(i int) string { return choiceLines(d.Classes[i]) }),
		section("Depends on a condition", conditionRows(d.Conditions)),
		section("Secrets", secretRows(d.Secrets)),
		sectionWith("Platform questions", describedQuestionRows(d.Questions), func(i int) string { return refusalLine(d.Questions[i].Refusal) }),
		section("Warnings", warningRows(d.Warnings)),
		section("Documents", sourceRows(d.Sources)),
	}
	return strings.Join(slices.DeleteFunc(sections, func(s string) bool { return s == "" }), "\n")
}

func packageHead(d *libkurel.Description, name, namespace string) string {
	out := sprintf("Package      %s %s\n", cell(d.PackageName), cell(d.PackageVersion))
	if d.Text != "" {
		out += sprintf("Description  %s\n", cell(d.Text))
	}
	if name != "" || namespace != "" {
		out += sprintf("Application  %s in namespace %s\n", cmp.Or(name, "{name}"), cmp.Or(namespace, "{namespace}"))
	}
	return out + sprintf("Profile      %s\n", cell(cmp.Or(d.Profile, "none given")))
}

// tableLines are the rows, each indented and its tab-separated cells in columns,
// as one line each.
func tableLines(indent string, rows []string) []string {
	var out bytes.Buffer
	table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		printf(table, "%s%s\n", indent, row)
	}
	// A buffer takes every write.
	_ = table.Flush()
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return lines
}

// sectionWith is section, with what under returns after each row: lines of
// their own, which leave the columns of the rows as they are.
func sectionWith(heading string, rows []string, under func(int) string) string {
	if len(rows) == 0 {
		return ""
	}
	out := heading + "\n"
	for i, line := range tableLines("  ", rows) {
		out += line + "\n"
		if under != nil {
			out += under(i)
		}
	}
	return out
}

// refusalLine is the line under what a refusal is about, "" where there is none.
func refusalLine(refusal string) string {
	if refusal == "" {
		return ""
	}
	return "        " + cell(ifNeeded+refusal) + "\n"
}

// inputRows are the inputs by name, and then the exclusive groups. Below an
// object are its fields, below an array "[]" for each item, and below an open
// map "*" for each value.
func inputRows(d *libkurel.Description) []string {
	images := map[string]string{}
	for _, image := range d.Images {
		for _, input := range image.Inputs {
			images[input] = image.Reference
		}
	}
	var rows []string
	var row func(key, at, indent string, field oam.PropertySchema, element bool)
	below := func(at, indent string, fields map[string]oam.PropertySchema) {
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			row(key, strings.TrimPrefix(at+"."+key, "."), indent, fields[key], false)
		}
	}
	// element says that the row is what an item or a value is, which is there
	// by being written and so misses no default.
	row = func(key, at, indent string, field oam.PropertySchema, element bool) {
		kind, state := string(field.Type), ""
		if len(field.Types) > 0 {
			types := make([]string, len(field.Types))
			for i, t := range field.Types {
				types[i] = string(t)
			}
			kind = strings.Join(types, " or ")
		}
		switch {
		// A feature is an object that says whether it is on.
		case field.EnabledByDefault != nil:
			kind, state = "feature", "off by default"
			if *field.EnabledByDefault {
				state = "on by default"
			}
		case images[at] != "":
			state = "default " + cell(images[at])
		case field.Default != nil:
			state = "default " + valueText(field.Default)
		case field.Required:
			state = "required"
		case field.Type != oam.PropertyTypeObject && !element:
			state = "no default"
		}
		var notes []string
		if len(field.Enum) > 0 {
			values := make([]string, len(field.Enum))
			for i, value := range field.Enum {
				values[i] = valueText(value)
			}
			notes = append(notes, "one of "+strings.Join(values, ", "))
		}
		notes = append(notes, declarationNotes(field)...)
		if field.Description != "" {
			notes = append(notes, cell(field.Description))
		}
		// The empty cells keep the notes of all rows in one column.
		rows = append(rows, indent+cell(key)+"\t"+kind+"\t"+state+"\t"+strings.Join(notes, "; "))
		below(at, indent+"  ", field.Properties)
		if field.Items != nil {
			row("[]", at+"[]", indent+"  ", *field.Items, true)
		}
		if field.AdditionalPropertiesSchema != nil {
			row("*", at+".*", indent+"  ", *field.AdditionalPropertiesSchema, true)
		}
	}
	below("", "", d.Inputs)
	for _, group := range d.Exclusive {
		word := "At most one of"
		if group.Required {
			word = "Exactly one of"
		}
		rows = append(rows, word+": "+nameList(group.Keys))
	}
	return rows
}

// nameList is the names of a group, as one cell.
func nameList(names []string) string {
	cells := make([]string, len(names))
	for i, name := range names {
		cells[i] = cell(name)
	}
	return strings.Join(cells, ", ")
}

// valueText writes a declared value: a list or a map as JSON, which tells one
// text with a space in it from two. A text that would read as one of those is
// quoted.
func valueText(value any) string {
	switch v := value.(type) {
	case []any, map[string]any:
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(value); err == nil {
			return cell(strings.TrimSuffix(out.String(), "\n"))
		}
	case string:
		if v == "" || strings.HasPrefix(v, "[") || strings.HasPrefix(v, "{") {
			return strconv.Quote(v)
		}
	}
	return cell(sprintf("%v", value))
}

// declarationNotes are what a schema says beyond type, default and values.
func declarationNotes(field oam.PropertySchema) []string {
	var notes []string
	if field.Type == oam.PropertyTypeObject && field.AdditionalProperties && field.AdditionalPropertiesSchema == nil {
		notes = append(notes, "takes other keys")
	}
	for _, group := range field.Exclusive {
		word := "at most one of: "
		if group.Required {
			word = "exactly one of: "
		}
		notes = append(notes, word+nameList(group.Keys))
	}
	for _, group := range field.AtLeastOne {
		notes = append(notes, "at least one of: "+nameList(group.Keys))
	}
	if when := field.RequiredWhen; when != nil {
		state := "set"
		switch equals := when.Equals.(type) {
		case nil:
		case string:
			// Quoted, so the text "set" does not read as the rule of presence.
			state = strconv.Quote(equals)
		default:
			state = valueText(equals)
		}
		notes = append(notes, "required when "+cell(when.Key)+" is "+state)
	}
	return notes
}

// kindName is an API kind without its group and version.
func kindName(kind string) string {
	return kind[strings.LastIndex(kind, "/")+1:]
}

// aliasCell is an alias as written, the empty one in quotes.
func aliasCell(alias string) string {
	if alias == "" {
		return `""`
	}
	return cell(alias)
}

// classUseRows are the places that take a class alias, in the column order of
// the report of a build: component, property, kind, alias.
func classUseRows(uses []libkurel.ClassUse) []string {
	var rows []string
	for _, use := range uses {
		component, property := use.Component, use.Property
		switch {
		case use.Input != "":
			component, property = "inputs", use.Input
		case use.Trait != "":
			property = use.Trait + " " + use.Property
		}
		kinds := make([]string, len(use.Kinds))
		for i, kind := range use.Kinds {
			kinds[i] = cell(kindName(kind))
		}
		aliases := make([]string, len(use.Aliases))
		for i, alias := range use.Aliases {
			aliases[i] = aliasCell(alias)
		}
		takes := strings.Join(aliases, ", ")
		// The aliases of a computed property are all that it takes, not what it
		// can come to.
		if !use.Bounded {
			takes = strings.TrimSuffix("computed; takes "+takes, "; takes ")
		}
		if use.MayBeUnset {
			takes = strings.TrimPrefix(takes+", or the cluster's default class", ", ")
		}
		row := cell(component) + "\t" + cell(property) + "\t" + strings.Join(kinds, " or ") + "\t" + takes
		if strings.Contains(use.Written, "${") {
			row += "\t" + cell("= "+strings.TrimSpace(use.Written))
		}
		rows = append(rows, row)
	}
	return rows
}

// choiceLines are what each alias of one place gets: the alias, the class, its
// kind, the rule, and what host names it takes.
func choiceLines(use libkurel.ClassUse) string {
	if len(use.Choices) == 0 {
		return ""
	}
	rows := make([]string, len(use.Choices))
	for i, choice := range use.Choices {
		// The choices are one for each alias, and then the one for none, so a
		// written empty alias does not read as none set.
		alias := "(not set)"
		if i < len(use.Aliases) {
			alias = aliasCell(choice.Alias)
		}
		var hosts []string
		if len(choice.Hosts) > 0 {
			hosts = append(hosts, "hosts "+strings.Join(choice.Hosts, ", "))
		}
		if len(choice.CertificateZones) > 0 {
			hosts = append(hosts, "certificate zones "+strings.Join(choice.CertificateZones, ", "))
		}
		rows[i] = alias + "\t-> " + cell(cmp.Or(choice.Class, "(none)")) + "\t" + cell(kindName(choice.Kind)) + "\t" +
			string(choice.How) + "\t" + cell(strings.Join(hosts, "; "))
	}
	var out string
	for i, line := range tableLines("      ", rows) {
		out += line + "\n" + refusalLine(use.Choices[i].Refusal)
	}
	return out
}

func conditionRows(conditions []libkurel.Condition) []string {
	var rows []string
	for _, c := range conditions {
		what := c.Component
		if c.Trait != "" {
			what += " " + c.Trait
		}
		// No values are given, so there is no value of a Secret to leave out.
		rows = append(rows, cell(what)+"\t"+condition(c.When, c.ForEach, nil))
	}
	return rows
}

// secretRows are each Secret a build can ask to fill: its name and keys, where
// the store holds it, and what reads it.
func secretRows(secrets []libkurel.DescribedSecret) []string {
	var rows []string
	for _, secret := range secrets {
		row := cell(secret.SecretName)
		if secret.Optional {
			row += " (optional)"
		}
		if secret.Description != "" {
			row += "\t" + cell(oneLine(secret.Description))
		}
		rows = append(rows, row)
		if len(secret.Keys) > 0 {
			rows = append(rows, "  keys "+keyList(secret.Keys, func(k oam.RequiredSecretKey) string { return cell(k.Key) }, "optional"))
		}
		if secret.ComputedKeys {
			rows = append(rows, "  more keys, or whether one is required, are computed by a build")
		}
		switch {
		case secret.Store != "":
			rows = append(rows, "  "+cell("in store "+secret.Store+" at "+secret.RemoteKey))
		case secret.Refusal != "":
			rows = append(rows, "  "+cell(ifNeeded+secret.Refusal))
		case secret.RemoteKey != "":
			rows = append(rows, "  "+cell("store key "+secret.RemoteKey))
		default:
			rows = append(rows, "  no secret store in the platform file")
		}
		for _, use := range secret.Uses {
			line := "  read by " + cell(use.Component)
			if c := condition(use.When, use.ForEach, nil); c != "" {
				line += ", " + c
			}
			rows = append(rows, line)
		}
	}
	return rows
}

// describedQuestionRows are the questions, each with its answer where there is a
// platform file.
func describedQuestionRows(questions []libkurel.DescribedQuestion) []string {
	var rows []string
	for _, q := range questions {
		row := questionText(q.Function, q.Args)
		var notes []string
		if q.Answer != nil {
			row += "\t" + cell(cmp.Or(q.Answer.Answer, "(none)"))
			if q.Answer.Source != "" {
				notes = append(notes, "(from "+q.Answer.Source+")")
			}
		}
		if q.Input != "" {
			notes = append(notes, "for inputs."+q.Input)
		}
		if q.HasDefault {
			notes = append(notes, "has a default")
		}
		if len(notes) > 0 {
			row += "\t" + cell(strings.Join(notes, "; "))
		}
		rows = append(rows, row)
	}
	return rows
}

func sourceRows(sources []libkurel.Source) []string {
	var rows []string
	for _, s := range sources {
		rows = append(rows, cell(s.Kind)+"\t"+cell(s.Name)+"\t"+cell(s.File))
	}
	return rows
}
