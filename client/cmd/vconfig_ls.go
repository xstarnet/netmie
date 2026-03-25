package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var vconfigLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List all saved proxy URLs",
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())

		store, err := loadVConfigStore()
		if err != nil {
			return fmt.Errorf("failed to load store: %w", err)
		}

		if store.IsEmpty() {
			cmd.Println("No URLs configured. Use 'netmie vconfig add <url>' to add one.")
			return nil
		}

		for i, entry := range store.URLs {
			marker := "  "
			if i == store.ActiveIndex {
				marker = "* "
			}

			typeLabel := entry.Type
			extra := ""
			if entry.Type == "subscription" {
				if entry.AllNodes {
					extra = " (all nodes, balancer)"
				} else {
					extra = fmt.Sprintf(" (node #%d)", entry.NodeIndex)
				}
			}

			cmd.Printf("%s[%d] %-5s %s%s\n", marker, i, typeLabel, entry.Remarks, extra)
		}

		cmd.Printf("\nRoute: %s\n", store.RouteMode)
		cmd.Printf("Proxy: %s:%d\n", store.Host, store.Port)
		return nil
	},
}

func init() {
	vconfigCmd.AddCommand(vconfigLsCmd)
}
