package kurel

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing/fstest"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
)

// The package init writes: the smallest one of design §3.2.
const (
	initPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: %s
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      required: true
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
  examples:
    default:
      values:
        - values.yaml
      profile: profile.yaml
`
	// A ClusterProfile that states nothing.
	initProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: empty
spec: {}
`
	initValues = "image: example.org/%s:1.0.0\n"
)

func newInitCommand() *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:   "init <dir>",
		Short: "Start a package in an empty directory",
		Long: `Init writes the smallest package into a directory: package.yaml with one image
input and one web service, values.yaml with an image, and profile.yaml, the empty
platform file of its one example. It makes the directory where there is none, and
writes into one that holds nothing but hidden entries, such as .git.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInit(cmd, args[0], name)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "package name, <name>.<domain> (required)")

	return cmd
}

func runInit(cmd *cobra.Command, dir, name string) error {
	if name == "" {
		return errors.New("init needs --name <package name>, such as hello.example.org")
	}
	files, err := initFiles(cmd.Context(), name)
	if err != nil {
		return err
	}
	if err := checkInitTarget(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return errors.Wrapf(err, "making %q", dir)
	}
	// Again: "a/missing/.." names nothing before missing is made, and a after.
	if err := checkInitTarget(dir); err != nil {
		return err
	}
	out := cmd.ErrOrStderr()
	for _, file := range []string{"package.yaml", "values.yaml", "profile.yaml"} {
		path := fileIn(dir, file)
		if err := createFile(path, files[file].Data); err != nil {
			return err
		}
		printf(out, "wrote %s\n", path)
	}
	word := shellWord(dir)
	printf(out, "next:\n  kurel validate %s\n  kurel build %s --values %s\n", word, word, shellWord(fileIn(dir, "values.yaml")))
	return nil
}

// fileIn is the file name in dir, with dir read as the system reads it:
// filepath.Join would take a "link/.." out of dir, and name a directory other
// than the one that was checked.
func fileIn(dir, name string) string {
	return strings.TrimRight(dir, "/") + "/" + name
}

// plainWord is a word a shell takes as it is written.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// shellWord is the path s as one word of a command to copy. A leading dash
// would be read as a flag.
func shellWord(s string) string {
	if strings.HasPrefix(s, "-") {
		s = "./" + s
	}
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// initFiles is the package name gets, loaded once so that a name no package can
// have is refused before anything is written.
func initFiles(ctx context.Context, name string) (fstest.MapFS, error) {
	label, _, _ := strings.Cut(name, ".")
	files := fstest.MapFS{
		"package.yaml": {Data: fmt.Appendf(nil, initPackage, name)},
		"values.yaml":  {Data: fmt.Appendf(nil, initValues, label)},
		"profile.yaml": {Data: []byte(initProfile)},
	}
	pkg, err := libkurel.Load(ctx, files)
	if err != nil {
		return nil, errors.Wrapf(err, "--name %q", name)
	}
	// What YAML reads as something else than was given, such as a comment.
	if pkg.Metadata.Name != name {
		return nil, errors.Errorf("--name %q is not a package name: it would be read as %q", name, pkg.Metadata.Name)
	}
	return files, nil
}

// checkInitTarget refuses a dir that init would not write into: a file, or a
// directory that holds an entry that is not hidden.
func checkInitTarget(dir string) error {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.Wrapf(err, "%q", dir)
	}
	if !info.IsDir() {
		return errors.Errorf("%q is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.Wrapf(err, "reading %q", dir)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") {
			return errors.Errorf("%q holds %q: init writes into an empty directory", dir, entry.Name())
		}
	}
	return nil
}

// createFile writes a file that is not there yet.
func createFile(path string, data []byte) (err error) {
	// A package's files are source a person edits and shares, so they are 0644.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // G302: as G306, which .golangci.yml leaves out for the same reason
	if err != nil {
		return errors.Wrapf(err, "creating %q", path)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = errors.Wrapf(closeErr, "writing %q", path)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return errors.Wrapf(err, "writing %q", path)
	}
	return nil
}
