package kurel

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/cmd/shared"
	"github.com/go-kure/launcher/pkg/errors"
)

// NewKurelCommand creates the root command for kurel CLI
func NewKurelCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "kurel",
		Short: "Kurel - OAM-native Kubernetes package manager",
		Long: `Kurel is an OAM-inspired package manager for Kubernetes.

A package is a directory with one Package document. Built with values and a
platform file, it gives static, GitOps-ready Kubernetes manifests.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.AddCommand(
		newBuildCommand(),
		newDescribeCommand(),
		newImagesCommand(),
		newInitCommand(),
		newProfileCommand(),
		newValidateCommand(),
		shared.NewCompletionCommand(),
		shared.NewVersionCommand("kurel"),
	)

	return cmd
}

// exitStatus ends a command that has printed its answer with a status of its
// own and no error.
type exitStatus int

func (s exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(s)) }

// Execute runs the root command
func Execute() {
	if err := execute(NewKurelCommand()); err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			os.Exit(int(status))
		}
		os.Exit(1)
	}
}

// execute runs cmd and writes the error it ends with to its stderr. An
// exitStatus is not written: the command has printed its answer.
func execute(cmd *cobra.Command) error {
	err := cmd.Execute()
	var status exitStatus
	if err != nil && !errors.As(err, &status) {
		printf(cmd.ErrOrStderr(), "%s", errorReport([]error{err}))
	}
	return err
}
