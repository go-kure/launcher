package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/cmd/kurel"
)

func TestMain_Integration(t *testing.T) {
	originalArgs := os.Args
	defer func() { os.Args = originalArgs }()

	os.Args = []string{"kurel", "--help"}

	cmd := kurel.NewKurelCommand()
	if cmd == nil {
		t.Fatal("NewKurelCommand returned nil")
	}

	if cmd.Use != "kurel" {
		t.Errorf("Command name = %s, want kurel", cmd.Use)
	}

	if cmd.Short == "" {
		t.Error("Command should have a short description")
	}

	if cmd.Long == "" {
		t.Error("Command should have a long description")
	}
}

func TestMain_HelpCommand(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)

	cmd.SetArgs([]string{"--help"})
	if err := cmd.Execute(); err != nil {
		t.Errorf("Help command failed: %v", err)
	}

	output := buf.String()
	if output == "" {
		t.Error("Help command produced no output")
	}

	for _, content := range []string{"kurel", "Usage:", "Available Commands:", "Flags:"} {
		if !strings.Contains(output, content) {
			t.Errorf("Help output missing expected content: %s", content)
		}
	}
}

func TestMain_VersionCommand(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)

	cmd.SetArgs([]string{"version"})
	if err := cmd.Execute(); err != nil {
		t.Errorf("Version command failed: %v", err)
	}
}

func TestMain_InvalidCommand(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)

	cmd.SetArgs([]string{"invalid-command"})
	if err := cmd.Execute(); err == nil {
		t.Error("Expected error for invalid command, got nil")
	}
}

func TestMain_CommandStructure(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	commandNames := make(map[string]bool)
	for _, subCmd := range cmd.Commands() {
		parts := strings.Fields(subCmd.Use)
		if len(parts) > 0 {
			commandNames[parts[0]] = true
		}
	}

	for _, expectedCmd := range []string{"build", "validate", "completion", "version"} {
		if !commandNames[expectedCmd] {
			t.Errorf("Expected subcommand %s not found", expectedCmd)
		}
	}
}

func TestMain_PersistentFlags(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	if cmd.PersistentFlags().HasFlags() {
		t.Errorf("kurel has global flags:\n%s", cmd.PersistentFlags().FlagUsages())
	}
}

func TestMain_CommandDefaults(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	if !cmd.SilenceUsage {
		t.Error("Expected SilenceUsage to be true")
	}

	if !cmd.SilenceErrors {
		t.Error("Expected SilenceErrors to be true")
	}
}

func TestMain_FlagValidation(t *testing.T) {
	for _, flag := range []string{"--config=x", "--output=yaml", "--verbose", "--debug"} {
		t.Run(flag, func(t *testing.T) {
			cmd := kurel.NewKurelCommand()

			var buf bytes.Buffer
			cmd.SetOut(&buf)
			cmd.SetErr(&buf)

			cmd.SetArgs([]string{flag, "version"})
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "unknown flag: ") {
				t.Errorf("error = %v, want an unknown flag", err)
			}
		})
	}
}

func TestMain_CompletionCommand(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)

	cmd.SetArgs([]string{"completion", "bash"})
	if err := cmd.Execute(); err != nil {
		t.Errorf("Completion command failed: %v", err)
	}
}

func TestMain_ExecuteFunction(t *testing.T) {
	cmd := kurel.NewKurelCommand()
	if cmd == nil {
		t.Fatal("kurel.NewKurelCommand() returned nil")
	}

	if cmd.Use != "kurel" {
		t.Errorf("Expected command use 'kurel', got %s", cmd.Use)
	}

	cmd.SetArgs([]string{"--help"})

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)

	if err := cmd.Execute(); err != nil {
		t.Errorf("Command execution failed: %v", err)
	}
}

func TestMain_CommandUsage(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	usage := cmd.UsageString()
	if usage == "" {
		t.Error("Command usage string is empty")
	}

	if !strings.Contains(usage, "kurel") {
		t.Error("Usage string should contain 'kurel'")
	}
}

func TestMain_ConfigCommand(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)

	cmd.SetArgs([]string{"config"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), `unknown command "config"`) {
		t.Errorf("error = %v, want an unknown command", err)
	}
}

func TestMain_CommandAliases(t *testing.T) {
	cmd := kurel.NewKurelCommand()

	for _, subCmd := range cmd.Commands() {
		for _, alias := range subCmd.Aliases {
			if alias == "" {
				t.Errorf("Command %s has empty alias", subCmd.Use)
			}
		}
	}
}
