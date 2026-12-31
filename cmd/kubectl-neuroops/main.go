// Command kubectl-neuroops is the kubectl plugin for NeuroOps: it lists the
// incidents the operator detected, explains one, shows the remediation
// policies, and offers a live view of both.
//
//	kubectl neuroops tui
//	kubectl neuroops demo
//	kubectl neuroops doctor
//	kubectl neuroops incidents -A
//	kubectl neuroops explain 3f2a91c
//	kubectl neuroops policies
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
	noColor       bool
}

func (o *options) theme() cli.Theme {
	if o.noColor {
		return cli.Theme{}
	}
	return cli.ThemeFor(os.Stdout)
}

// cluster is the name of the kubeconfig context in use.
func (o *options) cluster() string {
	raw, err := o.clientConfig().RawConfig()
	if err != nil {
		return ""
	}
	if o.overrides.CurrentContext != "" {
		return o.overrides.CurrentContext
	}
	return raw.CurrentContext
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

func (o *options) loadIncidents(ctx context.Context) ([]cli.Incident, error) {
	c, ns, err := o.kubeClient()
	if err != nil {
		return nil, err
	}
	return cli.LoadIncidents(ctx, c, ns)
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

	flags.BoolVar(&o.noColor, "no-color", false, "print plain text (also with NO_COLOR, or when piped)")

	const see, try, setup = "see", "try", "setup"
	root.AddGroup(&cobra.Group{ID: see, Title: "See what happened"}, &cobra.Group{ID: try, Title: "Try it"},
		&cobra.Group{ID: setup, Title: "Set up"})
	add := func(group string, commands ...*cobra.Command) {
		for _, c := range commands {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add(see, tuiCmd(o), incidentsCmd(o, o.loadIncidents), explainCmd(o), policiesCmd(o))
	add(try, demoCmd(o))
	add(setup, doctorCmd(o))
	root.SetCompletionCommandGroupID(setup)

	// The root command shows the home screen, the others keep the standard help.
	standard := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd != root {
			standard(cmd, args)
			return
		}
		_ = cli.Home(cmd.OutOrStdout(), o.theme(), version, homeCommands(root), cli.Columns(os.Stdout))
	})
	return root
}

// homeCommands lists the commands group by group, so that a new one always shows up.
func homeCommands(root *cobra.Command) []cli.Command {
	var out []cli.Command
	for _, g := range root.Groups() {
		for _, c := range root.Commands() {
			if c.GroupID == g.ID && c.IsAvailableCommand() {
				out = append(out, cli.Command{Group: g.Title, Name: c.Name(), Short: c.Short})
			}
		}
	}
	return out
}

func incidentsCmd(o *options, load func(context.Context) ([]cli.Incident, error)) *cobra.Command {
	var since time.Duration
	cmd := &cobra.Command{
		Use:     "incidents",
		Aliases: []string{"incident", "inc"},
		Short:   "List the failures NeuroOps detected, their status and pull request",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("since") && since <= 0 {
				return fmt.Errorf("--since must be a positive duration (for example 30m)")
			}
			if err := o.checkOutput(); err != nil {
				return err
			}
			incidents, err := load(cmd.Context())
			if err != nil {
				return err
			}
			now := time.Now()
			if since > 0 {
				incidents = cli.IncidentsSince(incidents, now.Add(-since))
			}
			return cli.WriteIncidents(cmd.OutOrStdout(), o.theme(), incidents, o.output, now)
		},
	}
	cmd.Flags().DurationVar(&since, "since", 0, "Only show incidents last seen within a duration (e.g. 30m or 2h)")
	return cmd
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
			incidents, err := o.loadIncidents(cmd.Context())
			if err != nil {
				return err
			}
			inc, err := cli.Find(incidents, args[0])
			if err != nil {
				return err
			}
			return cli.Explain(cmd.OutOrStdout(), o.theme(), inc, o.output, time.Now())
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
			return cli.WritePolicies(cmd.OutOrStdout(), o.theme(), policies, o.output, time.Now())
		},
	}
}

func tuiCmd(o *options) *cobra.Command {
	var interval time.Duration
	cmd := &cobra.Command{
		Use:     "tui",
		Aliases: []string{"watch"},
		Short:   "Full-screen live view: incidents, AI diagnosis, pull requests, policies",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, ns, err := o.kubeClient()
			if err != nil {
				return err
			}
			// A live view of one empty namespace helps nobody: all of them, unless -n is given.
			if !cmd.Flags().Changed("namespace") {
				ns = ""
			}
			scope := ns
			if scope == "" {
				scope = "all namespaces"
			}
			screen := &cli.Screen{Theme: o.theme(), Cluster: o.cluster(), Scope: scope}
			return cli.Run(cmd.Context(), screen, c, ns, interval)
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 2*time.Second, "refresh interval")
	return cmd
}

func demoCmd(o *options) *cobra.Command {
	demo := cli.Demo{}
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Break a test app, and watch NeuroOps find and fix it (2 min)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := o.kubeClient()
			if err != nil {
				return err
			}
			demo.Client, demo.Steps = c, cli.Steps{W: cmd.OutOrStdout(), Theme: o.theme()}
			return demo.Run(cmd.Context())
		},
	}
	cmd.Flags().StringVar(&demo.Image, "image", cli.DemoImage, "a web server that answers / on port 80")
	cmd.Flags().StringVar(&demo.Report, "report", "", "also write the final report to this file, in Markdown")
	cmd.Flags().DurationVar(&demo.Pause, "pause", 0, "time to read the diagnosis before the report, for a recording")
	cmd.Flags().BoolVar(&demo.Keep, "keep", false, "do not delete the namespace at the end")
	return cmd
}

func doctorCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check that NeuroOps is installed and ready",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := o.checkOutput(); err != nil {
				return err
			}
			c, _, err := o.kubeClient()
			if err != nil {
				return err
			}
			return cli.WriteChecks(cmd.OutOrStdout(), o.theme(), cli.Doctor(cmd.Context(), c), o.output)
		},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newRoot().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
