package cmd

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

var vconfigUseCmd = &cobra.Command{
	Use:   "use <index>",
	Short: "Switch to a URL by index",
	Long:  "Switch active proxy to the URL at the given index. Regenerates config and applies it.",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())

		index, err := strconv.Atoi(args[0])
		if err != nil {
			return fmt.Errorf("invalid index: %s", args[0])
		}

		store, err := loadVConfigStore()
		if err != nil {
			return fmt.Errorf("failed to load store: %w", err)
		}

		if err := store.SetActive(index); err != nil {
			return err
		}

		entry := store.GetActive()
		cmd.Printf("Switching to [%d]: %s\n", index, entry.Remarks)

		port, err := effectiveEntryPort(store, index)
		if err != nil {
			return err
		}

		fullConfig, err := generateConfigFromEntry(cmd, entry, store.Host, port)
		if err != nil {
			return fmt.Errorf("failed to generate config: %w", err)
		}

		// Update entry type in store if it was corrected during generation (e.g. subscription -> encrypted)
		store.URLs[index].Type = entry.Type

		if err := applyConfig(cmd, fullConfig, store.RouteMode); err != nil {
			return err
		}

		if err := store.Save(); err != nil {
			return fmt.Errorf("failed to save store: %w", err)
		}

		cmd.Println("Configuration updated successfully")
		return nil
	},
}

func init() {
	vconfigCmd.AddCommand(vconfigUseCmd)
}
