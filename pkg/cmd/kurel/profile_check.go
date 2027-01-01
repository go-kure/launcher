package kurel

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// openPointsStatus is the exit status of `profile check` for a file with open
// points. A file it cannot read ends in 1, like every other error.
const openPointsStatus = exitStatus(2)

func newProfileCheckCommand() *cobra.Command {
	var output string

	cmd := &cobra.Command{
		Use:   "check <file>",
		Short: "Print what a platform file leaves open",
		Long: `Check reads a platform file, a ClusterProfile, and prints what a build would
miss in it: kurel profile check platform.yaml. It reads that file only: it asks
no cluster and changes nothing.

An open point is something the file has and leaves incomplete. What the file does
not have at all is listed after them, one line each: that is right for a cluster
that has none. Where the file has a suggestion for something, a line with a
single "#", its line number is named.

The exit status is 0 with no open point, 2 with open points, and 1 where the
file is refused or cannot be read. With -o yaml every entry is written with its
line and the places that can take it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("output") && output != "yaml" {
				return errors.Errorf(`-o %q: profile check takes "yaml" only; leave the flag out for text`, output)
			}
			return runProfileCheck(cmd.OutOrStdout(), args[0], output == "yaml")
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", `"yaml" gives each entry with its line and its fixes (default: text)`)

	return cmd
}

func runProfileCheck(out io.Writer, path string, asYAML bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return errors.Wrapf(err, "reading profile file %q", path)
	}
	points, err := oam.OpenProfilePoints(data)
	if err != nil {
		return refusedProfile(path, data, err)
	}

	var text []byte
	if asYAML {
		if points == nil {
			points = []oam.ProfileOpenPoint{}
		}
		if text, err = yaml.Marshal(points); err != nil {
			return errors.Wrap(err, "encoding the entries")
		}
	} else {
		text = []byte(openPointsText(filepath.Base(path), points))
	}
	if _, err := out.Write(text); err != nil {
		return errors.Wrap(err, "writing to stdout")
	}
	for _, p := range points {
		if !p.NotOffered {
			return openPointsStatus
		}
	}
	return nil
}

var (
	// namedLine matches a line that a refusal already names.
	namedLine = regexp.MustCompile(`\bline [0-9]+`)
	// quotedValue matches a value that a refusal quotes from the file, which can
	// read as a line.
	quotedValue = regexp.MustCompile(`"(\\.|[^"\\])*"`)
)

// refusedProfile is the refusal a build gives for the file, with the line where
// the refusal names a field and no line.
func refusedProfile(path string, data []byte, err error) error {
	named := namedLine.MatchString(quotedValue.ReplaceAllString(err.Error(), ""))
	err = errors.Wrapf(err, "parsing profile file %q", path)
	var invalid *errors.ValidationError
	if named || !errors.As(err, &invalid) {
		return err
	}
	if line := oam.ProfileFieldLine(data, invalid.Field); line > 0 {
		return errors.Errorf("%w (line %d)", err, line)
	}
	return err
}

// openPointsText writes the open points in full, and then one line for each
// thing the file does not offer.
func openPointsText(name string, points []oam.ProfileOpenPoint) string {
	var open, absent []oam.ProfileOpenPoint
	for _, p := range points {
		if p.NotOffered {
			absent = append(absent, p)
		} else {
			open = append(open, p)
		}
	}

	// The points come in the order of their lines, so those of one subject stand
	// together and are written under one head.
	var heads []string
	under := map[string][]oam.ProfileOpenPoint{}
	for _, p := range open {
		head := fmt.Sprintf("line %d, %s", p.Line, p.Subject)
		if _, ok := under[head]; !ok {
			heads = append(heads, head)
		}
		under[head] = append(under[head], p)
	}

	var b strings.Builder
	switch len(open) {
	case 0:
		fmt.Fprintf(&b, "%s: no open points", name)
	case 1:
		fmt.Fprintf(&b, "%s: 1 open point", name)
	default:
		fmt.Fprintf(&b, "%s: %d open points", name, len(open))
	}
	switch {
	case len(heads) == len(open):
	case len(heads) == 1:
		b.WriteString(" in 1 place")
	default:
		fmt.Fprintf(&b, " in %d places", len(heads))
	}
	b.WriteString("\n")
	for _, head := range heads {
		fmt.Fprintf(&b, "\n%s\n", head)
		for _, p := range under[head] {
			fmt.Fprintf(&b, "  - %s: %s\n", p.Missing, p.Effect)
			fmt.Fprintf(&b, "    %s\n", strings.ReplaceAll(p.Advice, "\n", "\n    "))
		}
	}
	if len(absent) > 0 {
		b.WriteString("\nNot in this file (fine if the cluster has none):\n")
		for _, p := range absent {
			fmt.Fprintf(&b, "  %s: %s", p.Missing, p.Effect)
			if p.Advice != "" {
				b.WriteString(" " + p.Advice)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}
