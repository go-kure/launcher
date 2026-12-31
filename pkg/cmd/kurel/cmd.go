package kurel

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/cmd/shared"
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

// Execute runs the root command
func Execute() {
	if err := execute(NewKurelCommand()); err != nil {
		os.Exit(1)
	}
}

// execute runs cmd and writes the error it ends with to its stderr.
func execute(cmd *cobra.Command) error {
	err := cmd.Execute()
	if err != nil {
		fmt.Fprint(cmd.ErrOrStderr(), errorReport([]error{err}))
	}
	return err
}
