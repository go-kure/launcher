package kurel

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/go-kure/launcher/pkg/discover"
	"github.com/go-kure/launcher/pkg/discover/cluster"
	"github.com/go-kure/launcher/pkg/errors"
)

type profileDiscoverOptions struct {
	context    string
	kubeconfig string
	name       string
}

func newProfileCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Work with platform files",
	}
	cmd.AddCommand(newProfileCheckCommand(), newProfileDiscoverCommand(), newProfileTuneCommand())
	return cmd
}

func newProfileDiscoverCommand() *cobra.Command {
	opts := &profileDiscoverOptions{}

	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Write a draft platform file from a cluster",
		Long: `Discover reads a cluster and writes a draft platform file, a ClusterProfile, to
stdout: kurel profile discover > platform.yaml. Finish it by hand: its "##"
lines say what was guessed, what could not be read and what was left out, and a
line with a single "#" is a suggestion, switched on by removing that "#".
"kurel profile check platform.yaml" prints what is still open.

It only reads: the server's version, the APIs the server serves, and the objects
of the kinds classes and facts come from. It asks for no Secret. The cluster is
the one of the current context of your kubeconfig.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runProfileDiscover(cmd, opts)
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.context, "context", "", "kubeconfig context (default: the current one)")
	flags.StringVar(&opts.kubeconfig, "kubeconfig", "", "kubeconfig file (default: KUBECONFIG, then ~/.kube/config)")
	flags.StringVar(&opts.name, "name", "", `the draft's metadata.name (default "discovered")`)

	return cmd
}

func runProfileDiscover(cmd *cobra.Command, opts *profileDiscoverOptions) error {
	config, err := kubeConfig(opts)
	if err != nil {
		return err
	}
	read, err := cluster.Read(cmd.Context(), config)
	if err != nil {
		return err
	}
	read.Name = opts.name
	draft, err := discover.FromCluster(read)
	if err != nil {
		return err
	}
	text, err := draft.YAML()
	if err != nil {
		return err
	}
	if _, err := cmd.OutOrStdout().Write(text); err != nil {
		return errors.Wrap(err, "writing to stdout")
	}
	return nil
}

// kubeConfig is how to reach the cluster, found as kubectl finds it: the file
// of --kubeconfig, else those of KUBECONFIG, else the one in the home
// directory, and the pod's own service account where there is none.
func kubeConfig(opts *profileDiscoverOptions) (*rest.Config, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = opts.kubeconfig
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules,
		&clientcmd.ConfigOverrides{CurrentContext: opts.context})
	config, err := loader.ClientConfig()
	switch {
	case clientcmd.IsEmptyConfig(err):
		return nil, errors.New("no kubeconfig: set KUBECONFIG, give --kubeconfig, or write ~/.kube/config")
	case err != nil:
		// The library quotes a proxy-url it cannot use, password and all.
		if strings.Contains(err.Error(), "'proxy-url'") {
			return nil, errors.Errorf("loading the kubeconfig: %s is not an http, https or socks5 URL", proxySetting(loader, opts.context))
		}
		// For a name used twice the library prints the whole list the name
		// stands in, tokens and passwords with it: the list is cut off.
		if text, _, found := strings.Cut(err.Error(), " in list: "); found {
			return nil, errors.Errorf("loading the kubeconfig: %s in list", text)
		}
		return nil, errors.Wrap(err, "loading the kubeconfig")
	}
	return config, nil
}

// proxySetting names the proxy-url the library refused: the one of the cluster
// of the context in use, the only cluster it checks there. The name comes from
// the loaded file, never from the library's error, which quotes the URL.
func proxySetting(loader clientcmd.ClientConfig, context string) string {
	if raw, err := loader.RawConfig(); err == nil {
		if context == "" {
			context = raw.CurrentContext
		}
		if used := raw.Contexts[context]; used != nil && used.Cluster != "" {
			return fmt.Sprintf("the proxy-url of cluster %q", used.Cluster)
		}
	}
	return "a cluster's proxy-url"
}
