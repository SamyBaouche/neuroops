// Command kubectl-neuroops is the kubectl plugin for NeuroOps: it lists the
// incidents the operator detected, explains one, shows the remediation
// policies, and offers a live view of both.
//
//	kubectl neuroops incidents -A
//	kubectl neuroops explain 3f2a91c
//	kubectl neuroops policies
//	kubectl neuroops tui
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/internal/cli"
)

// version is set at build time by GoReleaser.
var version = "dev"

type options struct {
	loading       *clientcmd.ClientConfigLoadingRules
	overrides     *clientcmd.ConfigOverrides
	allNamespaces bool
	output        string
}

func (o *options) clientConfig() clientcmd.ClientConfig {
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(o.loading, o.overrides)
}

// kubeClient returns a Kubernetes client and the namespace to read ("" for all).
func (o *options) kubeClient() (client.Client, string, error) {
	cc := o.clientConfig()
	cfg, err := cc.ClientConfig()
	if err != nil {
		return nil, "", fmt.Errorf("loading kubeconfig: %w", err)
	}
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, "", err
	}
	if err := remediationv1alpha1.AddToScheme(scheme); err != nil {
		return nil, "", err
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, "", err
	}
	if o.allNamespaces {
		return c, "", nil
	}
	ns, _, err := cc.Namespace()
	return c, ns, err
}

func (o *options) checkOutput() error {
	if o.output != cli.FormatTable && o.output != cli.FormatJSON {
		return fmt.Errorf("--output must be %s or %s", cli.FormatTable, cli.FormatJSON)
	}
	return nil
}

func newRoot() *cobra.Command {
	o := &options{loading: clientcmd.NewDefaultClientConfigLoadingRules(), overrides: &clientcmd.ConfigOverrides{}}
	root := &cobra.Command{
		Use:           "kubectl-neuroops",
		Short:         "See what NeuroOps detected and fixed in your cluster",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Annotations:   map[string]string{cobra.CommandDisplayNameAnnotation: "kubectl neuroops"},
	}
	flags := root.PersistentFlags()
	flags.StringVar(&o.loading.ExplicitPath, "kubeconfig", "", "path to the kubeconfig file")
	clientcmd.BindOverrideFlags(o.overrides, flags, clientcmd.RecommendedConfigOverrideFlags(""))
	flags.BoolVarP(&o.allNamespaces, "all-namespaces", "A", false, "read every namespace")
	flags.StringVarP(&o.output, "output", "o", cli.FormatTable, "output format: table or json")

	root.AddCommand(incidentsCmd(o), explainCmd(o), policiesCmd(o), tuiCmd(o))
	return root
}

func incidentsCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:     "incidents",
		Aliases: []string{"incident", "inc"},
		Short:   "List the failures NeuroOps detected, their status and pull request",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := o.checkOutput(); err != nil {
				return err
			}
			c, ns, err := o.kubeClient()
			if err != nil {
				return err
			}
			incidents, err := cli.LoadIncidents(cmd.Context(), c, ns)
			if err != nil {
				return err
			}
			return cli.WriteIncidents(cmd.OutOrStdout(), incidents, o.output, time.Now())
		},
	}
}

func explainCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "explain <incident-id | workload>",
		Short: "Show the root cause, the proposed change and the timeline of an incident",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.checkOutput(); err != nil {
				return err
			}
			c, ns, err := o.kubeClient()
			if err != nil {
				return err
			}
			incidents, err := cli.LoadIncidents(cmd.Context(), c, ns)
			if err != nil {
				return err
			}
			inc, err := cli.Find(incidents, args[0])
			if err != nil {
				return err
			}
			return cli.Explain(cmd.OutOrStdout(), inc, o.output, time.Now())
		},
	}
}

func policiesCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:     "policies",
		Aliases: []string{"policy", "rp"},
		Short:   "List the RemediationPolicies, their mode and last action",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := o.checkOutput(); err != nil {
				return err
			}
			c, _, err := o.kubeClient()
			if err != nil {
				return err
			}
			policies, err := cli.LoadPolicies(cmd.Context(), c)
			if err != nil {
				return err
			}
			return cli.WritePolicies(cmd.OutOrStdout(), policies, o.output, time.Now())
		},
	}
}

func tuiCmd(o *options) *cobra.Command {
	var interval time.Duration
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Live view of incidents and policies (Ctrl-C to quit)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, ns, err := o.kubeClient()
			if err != nil {
				return err
			}
			return cli.Watch(cmd.Context(), cmd.OutOrStdout(), c, ns, interval)
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 2*time.Second, "refresh interval")
	return cmd
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newRoot().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
