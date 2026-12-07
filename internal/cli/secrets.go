package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/secrets"
	"github.com/robertoplancarte/neptuno/internal/state"
	"github.com/spf13/cobra"
)

func newSecretsCommand() *cobra.Command {
	var (
		check, noPrompt bool
		set             []string
	)
	cmd := &cobra.Command{
		Use:   "secrets [repo|service...]",
		Short: "Fill in the git-ignored *.local.env files from their committed examples",
		Long: "Projects commit environments/<repo>/<name>.local.env.example files with\n" +
			"blank values and git-ignore the <name>.local.env files that hold the real\n" +
			"ones. `neptuno secrets` walks you through each key a *.local.env lacks or\n" +
			"holds a placeholder for: type or paste it (input is hidden), reuse the value\n" +
			"another repo's *.local.env has for the same key, or skip it, which writes\n" +
			"CHANGEME_<KEY> and a comment. The comments above a key in the example are\n" +
			"shown as its description; a trailing `# optional` means it is never asked\n" +
			"for, and `# empty-ok` that its placeholder is empty.\n\n" +
			"With no names it covers every example in the project; name repos or services\n" +
			"for theirs (and _shared's). It never prints values, appends only the missing\n" +
			"keys to a file that exists, writes files with mode 0600, and makes sure git\n" +
			"ignores them.\n\n" +
			"`neptuno up` and `neptuno add` do the same for what they start or add. Without\n" +
			"a terminal (agents, CI) nothing is asked: missing keys get placeholders and\n" +
			"the command goes on. --set KEY=value fills keys without asking, and --check\n" +
			"only reports missing and placeholder keys, exiting non-zero if there are any.",
		Example: "  neptuno secrets                      # every example in the project\n" +
			"  neptuno secrets api                  # api's and _shared's\n" +
			"  neptuno secrets api --set NPM_TOKEN=$NPM_TOKEN\n" +
			"  neptuno secrets --check              # for CI and agents\n" +
			"  neptuno secrets init                 # write examples from your *.local.env files",
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := loadProject()
			if err != nil {
				return err
			}
			examples, err := secrets.FindExamples(p.Root, args, p.IsRepo)
			if err != nil {
				return err
			}
			if err := checkSecretNames(p, args, examples); err != nil {
				return err
			}
			out := cmd.ErrOrStderr()
			if len(examples) == 0 {
				fmt.Fprintln(out, "No *.local.env.example files under environments/ for this; `neptuno secrets init` writes them.")
				return nil
			}
			if check {
				return checkSecrets(cmd.OutOrStdout(), p.Root, examples)
			}
			extra, err := env.ParseAssignments(set)
			if err != nil {
				return err
			}
			_, err = secrets.Fill(secrets.FillOptions{
				Root:         p.Root,
				Examples:     examples,
				Prompter:     secretsPrompter(noPrompt),
				Set:          extra,
				Placeholders: true,
				Out:          out,
			})
			if errors.Is(err, secrets.ErrCancelled) {
				return nil
			}
			if err != nil {
				return err
			}
			st, err := state.Load(p.Root)
			if err != nil {
				return err
			}
			lines := secrets.Reminders(p.Root, examples, st.PlaceholderSecrets)
			for _, l := range lines {
				fmt.Fprintln(out, l)
			}
			if len(lines) == 0 {
				fmt.Fprintln(out, "Every *.local.env is filled in.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "report missing and placeholder keys without changing anything, and exit non-zero if there are any")
	cmd.Flags().StringArrayVar(&set, "set", nil, "fill KEY=value without asking (repeatable)")
	cmd.Flags().BoolVar(&noPrompt, "no-secrets-prompt", false, "don't ask, as without a terminal: write placeholders for missing keys")
	cmd.AddCommand(newSecretsInitCommand())
	return cmd
}

// checkSecretNames refuses names that are neither a repo nor a service
// and have no examples, such as a typo.
func checkSecretNames(p *project.Project, names []string, examples []*secrets.Example) error {
	owners := map[string]bool{}
	for _, e := range examples {
		owners[e.Owner] = true
	}
	for _, n := range names {
		if _, ok := p.Services[n]; !ok && !p.IsRepo(n) && !owners[n] && n != secrets.SharedOwner {
			return fmt.Errorf("unknown repo or service %q", n)
		}
	}
	return nil
}

// checkSecrets prints each file's missing and placeholder keys and fails
// when there are any.
func checkSecrets(out io.Writer, root string, examples []*secrets.Example) error {
	st, err := state.Load(root)
	if err != nil {
		return err
	}
	bad := 0
	for _, e := range examples {
		s, err := secrets.Check(root, e, st.PlaceholderSecrets[e.Target])
		if err != nil {
			return err
		}
		var missing []string
		for _, k := range s.Missing {
			missing = append(missing, k.Name)
		}
		var parts []string
		switch {
		case !s.Exists:
			parts = append(parts, "missing (needs "+strings.Join(missing, ", ")+")")
		case len(missing) > 0:
			parts = append(parts, "lacks "+strings.Join(missing, ", "))
		}
		if len(s.Placeholders) > 0 {
			parts = append(parts, "placeholders: "+strings.Join(s.Placeholders, ", "))
		}
		if len(parts) == 0 {
			fmt.Fprintf(out, "%s: ok\n", e.Target)
			continue
		}
		bad++
		fmt.Fprintf(out, "%s: %s\n", e.Target, strings.Join(parts, "; "))
	}
	if bad > 0 {
		return fmt.Errorf("%d of %d secrets files need values; run `neptuno secrets` in a terminal, or pass --set KEY=value", bad, len(examples))
	}
	return nil
}

func newSecretsInitCommand() *cobra.Command {
	var (
		yes      bool
		blank    []string
		describe []string
	)
	cmd := &cobra.Command{
		Use:   "init [file...]",
		Short: "Write *.local.env.example files from your *.local.env files, for authors to commit",
		Long: "Writes a <name>.local.env.example next to each environments/*/<name>.local.env\n" +
			"that has none (or the files named), keeping its comments and key order.\n" +
			"Keys whose names match SECRET, TOKEN, KEY, PASSWORD or LICENSE get blank\n" +
			"values; you confirm or change that list first, and can give each blanked\n" +
			"key a description, written as a comment above it and shown to whoever is\n" +
			"asked for it. Other keys keep their values, which you then commit.\n" +
			"Existing examples are never overwritten.",
		Example: "  neptuno secrets init\n" +
			"  neptuno secrets init environments/api/secrets.local.env --yes \\\n" +
			"    --describe 'NPM_TOKEN=GitHub token with read:packages, for private npm packages'",
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := loadProject()
			if err != nil {
				return err
			}
			descriptions, err := env.ParseAssignments(describe)
			if err != nil {
				return err
			}
			opts := secrets.InitOptions{
				Root:     p.Root,
				Files:    args,
				Prompter: secretsPrompter(false),
				Yes:      yes,
				Describe: descriptions,
				Out:      cmd.ErrOrStderr(),
			}
			if cmd.Flags().Changed("blank") {
				opts.Blank = append([]string{}, blank...)
			}
			err = secrets.Init(opts)
			if errors.Is(err, secrets.ErrCancelled) {
				return nil
			}
			return err
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "blank the default keys (or --blank's) without asking")
	cmd.Flags().StringSliceVar(&blank, "blank", nil, "the keys to blank, instead of those matching SECRET|TOKEN|KEY|PASSWORD|LICENSE")
	cmd.Flags().StringArrayVar(&describe, "describe", nil, "KEY=what it is for, written as a comment above it (repeatable)")
	return cmd
}

// secretsPrompter asks in the terminal, or returns nil, which writes
// placeholders, when there is none or off is set.
func secretsPrompter(off bool) secrets.Prompter {
	if off || !secrets.Interactive() {
		return nil
	}
	return secrets.NewTerminalPrompter()
}

// fillSecrets runs the walkthrough for names before up or after add.
func fillSecrets(cmd *cobra.Command, p *project.Project, names []string, set map[string]string, noPrompt bool) error {
	examples, err := secrets.FindExamples(p.Root, names, p.IsRepo)
	if err != nil || len(examples) == 0 {
		return err
	}
	_, err = secrets.Fill(secrets.FillOptions{
		Root:     p.Root,
		Examples: examples,
		Prompter: secretsPrompter(noPrompt),
		Set:      set,
		Out:      cmd.ErrOrStderr(),
	})
	return err
}

// firstRun reports whether the project has never been run here, as in a
// fresh clone: it has no .neptuno/state.json.
func firstRun(p *project.Project) bool {
	_, err := os.Stat(state.Path(p.Root))
	return errors.Is(err, os.ErrNotExist)
}
