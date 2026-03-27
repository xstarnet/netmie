package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var vconfigRouteCmd = &cobra.Command{
	Use:   "route <auto|all>",
	Short: "Set routing mode",
	Long: `Set the routing mode for V2Ray traffic:

  auto  Split routing based on geo data (CN direct, others proxy)
  all   Route all traffic through the proxy`,
	Args:      cobra.ExactArgs(1),
	ValidArgs: []string{"auto", "all"},
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())
		mode := args[0]

		store, err := loadVConfigStore()
		if err != nil {
			return fmt.Errorf("failed to load store: %w", err)
		}

		if err := store.SetRouteMode(mode); err != nil {
			return err
		}

		// If there's an active entry, regenerate and apply config
		if entry := store.GetActive(); entry != nil {
			port, err := effectiveEntryPort(store, store.ActiveIndex)
			if err != nil {
				_ = store.Save()
				return err
			}

			fullConfig, err := generateConfigFromEntry(cmd, entry, store.Host, port)
			if err != nil {
				_ = store.Save()
				return fmt.Errorf("failed to generate config: %w", err)
			}

			// Update entry type in store if it was corrected during generation
			store.URLs[store.ActiveIndex].Type = entry.Type

			if err := applyConfig(cmd, fullConfig, store.RouteMode); err != nil {
				_ = store.Save()
				return err
			}
		}

		if err := store.Save(); err != nil {
			return fmt.Errorf("failed to save store: %w", err)
		}

		switch mode {
		case "auto":
			cmd.Println("Route mode: auto (CN direct, others proxy)")
		case "all":
			cmd.Println("Route mode: all (proxy all traffic)")
		}
		return nil
	},
}

func init() {
	vconfigCmd.AddCommand(vconfigRouteCmd)
}
