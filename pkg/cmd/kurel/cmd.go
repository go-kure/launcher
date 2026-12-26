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
		Use:           "kurel",
		Short:         "Kurel - OAM-native Kubernetes package manager",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.AddCommand(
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
