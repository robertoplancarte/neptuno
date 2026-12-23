package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/mattn/go-isatty"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/state"
	"github.com/robertoplancarte/neptuno/internal/ticket"
	"github.com/spf13/cobra"
)

func newTicketCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ticket",
		Short: "Work on a change that spans several repos, on a branch in each",
		Long: "A ticket is a branch of the same name in each repo you change, plus env\n" +
			"values those repos get while you work on it. One is active at a time.\n" +
			"Tickets are yours alone: they live in tickets/<name>/, which git ignores.",
	}
	cmd.AddCommand(newTicketNewCommand(), newTicketUseCommand(), newTicketListCommand(), newTicketCloseCommand())
	return cmd
}

func newTicketNewCommand() *cobra.Command {
	var branch, from string
	var use, yes bool
	cmd := &cobra.Command{
		Use:   "new <ticket> <repo>...",
		Short: "Create a ticket and its branch in each repo",
		Long: "Creates the branch in each named repo, without checking it out, and\n" +
			"tickets/<ticket>/ with an env file per repo. A branch origin has already,\n" +
			"such as a teammate's, is tracked; a new one starts from the latest default\n" +
			"branch, or from --from. `neptuno ticket use` then switches to it.",
		Example: "  neptuno ticket new ABC-123 api web --use\n" +
			"  neptuno ticket new login api web --branch feature/login --from develop",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			t := ticket.Ticket{Name: args[0], Branch: branch, Change: args[1:]}
			if t.Branch == "" {
				t.Branch = t.Name
			}
			if err := o.NewTicket(t, from); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created ticket %s. Its env files are in %s/%s/.\n", t.Name, ticket.Dir, t.Name)
			if use {
				return useTicket(cmd, o, t.Name, yes)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Switch to it with `neptuno ticket use %s`.\n", t.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "", "the branch's name, if not the ticket's")
	cmd.Flags().StringVar(&from, "from", "", "branch or commit new branches start from (default: each repo's default branch)")
	cmd.Flags().BoolVar(&use, "use", false, "switch to the ticket too")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "with --use, switch without asking")
	return cmd
}

func newTicketUseCommand() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "use <ticket>",
		Short: "Switch the repos to a ticket's branches and restart them",
		Long: "Stops the ticket's repos, checks out its branch in each, and starts them\n" +
			"with the ticket's env. That env has NEPTUNO_RESET_DB=1 unless you remove\n" +
			"it, so repos whose entrypoint.sh handles it, as the rails stack's does,\n" +
			"start from a fresh database: dropped, migrated and seeded.\n\n" +
			"Repos that only the previous ticket changes go back to the branch they\n" +
			"were on before it. Nothing is switched while a repo that has to move has\n" +
			"uncommitted changes. It shows what it will do and asks first.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			return useTicket(cmd, o, args[0], yes)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "switch without asking")
	return cmd
}

func useTicket(cmd *cobra.Command, o *orchestrate.Orchestrator, name string, yes bool) error {
	plan, err := o.PlanTicket(name)
	if err != nil {
		return err
	}
	printTicketPlan(cmd, plan)
	if ok, err := confirm(cmd, yes, "Switch to "+name+"?"); err != nil || !ok {
		return err
	}
	if err := o.SwitchTicket(plan); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Now on ticket %s.\n", name)
	return nil
}

// printTicketPlan shows what a switch does to each repo.
func printTicketPlan(cmd *cobra.Command, plan orchestrate.TicketPlan) {
	out := cmd.ErrOrStderr()
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, m := range plan.Moves {
		move := "stays on " + m.From
		if m.From != m.To {
			move = m.From + " → " + m.To
		}
		var does []string
		if m.Start {
			does = append(does, "restarts")
		}
		if m.ResetDB {
			does = append(does, "database reset")
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\n", m.Repo, move, strings.Join(does, ", "))
	}
	w.Flush()
	for _, m := range plan.Moves {
		if m.Note != "" {
			fmt.Fprintf(out, "note: %s: %s\n", m.Repo, m.Note)
		}
	}
	if resets := plan.Resets(); len(resets) > 0 {
		fmt.Fprintf(out, "All data in the databases of %s will be lost.\n", strings.Join(resets, ", "))
	}
}

// confirm asks a yes or no question, unless yes answers it already.
func confirm(cmd *cobra.Command, yes bool, question string) (bool, error) {
	if yes {
		return true, nil
	}
	if !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return false, errors.New("no terminal to confirm on: pass --yes to go ahead")
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question)
	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a == "y" || a == "yes" {
		return true, nil
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "Nothing changed.")
	return false, nil
}

func newTicketListCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List your tickets; * marks the active one",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := loadProject()
			if err != nil {
				return err
			}
			names, err := ticket.List(p.Root)
			if err != nil {
				return err
			}
			st, err := state.Load(p.Root)
			if err != nil {
				return err
			}
			if len(names) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No tickets. Create one with `neptuno ticket new <ticket> <repo>...`.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "\tTICKET\tBRANCH\tREPOS")
			for _, name := range names {
				mark := ""
				if st.Ticket != nil && st.Ticket.Name == name {
					mark = "*"
				}
				t, err := ticket.Load(p.Root, name)
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %v\n", err)
					continue
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", mark, name, t.Branch, strings.Join(t.Change, ", "))
			}
			return w.Flush()
		},
	}
}

func newTicketCloseCommand() *cobra.Command {
	var yes, deleteBranches bool
	cmd := &cobra.Command{
		Use:   "close [ticket]",
		Short: "Delete a ticket, and leave it first if it is the active one",
		Long: "Deletes tickets/<ticket>/ with its env files; the ticket defaults to the\n" +
			"active one. Closing the active ticket first puts its repos back on the\n" +
			"branches they were on before it, and restarts the running ones with a\n" +
			"fresh database, since theirs has the ticket's migrations.\n\n" +
			"The branches stay. --delete-branches deletes those merged into their\n" +
			"repo's default branch, and never one that isn't.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			root := o.Project.Root
			st, err := state.Load(root)
			if err != nil {
				return err
			}
			var name string
			switch {
			case len(args) == 1:
				name = args[0]
			case st.Ticket != nil:
				name = st.Ticket.Name
			default:
				return errors.New("no ticket is active; name the one to close")
			}
			active := st.Ticket != nil && st.Ticket.Name == name
			t, err := ticket.Load(root, name)
			if err != nil {
				// An active ticket can be left even without its files.
				if !active || ticket.Exists(root, name) {
					return err
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "note: %s/%s is gone already\n", ticket.Dir, name)
				t = ticket.Ticket{Name: name, Branch: st.Ticket.Branch}
				for repo := range st.Ticket.Return {
					t.Change = append(t.Change, repo)
				}
			}
			var plan orchestrate.TicketPlan
			if active {
				if plan, err = o.PlanTicket(""); err != nil {
					return err
				}
				printTicketPlan(cmd, plan)
			}
			if ok, err := confirm(cmd, yes, fmt.Sprintf("Close %s and delete %s/%s?", name, ticket.Dir, name)); err != nil || !ok {
				return err
			}
			if active {
				if err := o.SwitchTicket(plan); err != nil {
					return err
				}
			}
			if deleteBranches {
				o.DeleteTicketBranches(t)
			}
			if err := ticket.Remove(root, name); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Closed ticket %s.\n", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&deleteBranches, "delete-branches", false, "delete the ticket's merged branches")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "close without asking")
	return cmd
}
