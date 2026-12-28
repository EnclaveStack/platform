package cli

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/pkg/api"
)

// connectionsShown is how many names of what uses a connection a row has.
const connectionsShown = 3

// connectionsCmd lists the outside providers in use (L2-019 CLI-84).
func (a *app) connectionsCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{Use: "connections", Short: "List the providers outside EnclaveStack that your resources use: storage, DNS, mail, registries and more", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			project := cmp.Or(c.Project, api.DefaultProject)
			if all {
				project = ""
			}
			items, err := c.Connections(cmd.Context(), project)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(api.ConnectionList{Items: items})
			}
			if len(items) == 0 {
				if all {
					fmt.Fprintln(a.io.Out, "Nothing uses a provider outside EnclaveStack.")
				} else {
					fmt.Fprintf(a.io.Out, "Nothing in the project %s uses a provider outside EnclaveStack. Look in every project with -A\n", project)
				}
				return nil
			}
			header := []string{"PROVIDER", "FOR", "WHERE", "KEYS", "USED BY"}
			if all {
				header = append([]string{"PROJECT"}, header...)
			}
			rows := [][]string{}
			for _, x := range items {
				var by []string
				for i, r := range x.Resources {
					if i == connectionsShown {
						by = append(by, fmt.Sprintf("and %d more", len(x.Resources)-i))
						break
					}
					by = append(by, string(r.Kind)+"/"+r.Name)
				}
				row := []string{x.Title, strings.ReplaceAll(x.Use, "-", " "), cmp.Or(x.Target, "—"), cmp.Or(x.CredentialsSecret, "—"), strings.Join(by, ", ")}
				if all {
					row = append([]string{x.Project}, row...)
				}
				rows = append(rows, row)
			}
			a.table(header, rows)
			return nil
		}}
	cmd.Flags().BoolVarP(&all, "all-projects", "A", false, "every project you can see, with a PROJECT column")
	return cmd
}
