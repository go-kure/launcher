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
	cmd := NewKurelCommand()
	if err := cmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
