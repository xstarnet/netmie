package cmd

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

var vconfigRemoveCmd = &cobra.Command{
	Use:   "remove <index>",
	Short: "Remove a URL by index",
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

		if index < 0 || index >= len(store.URLs) {
			return fmt.Errorf("index %d out of range (0-%d)", index, len(store.URLs)-1)
		}

		removed := store.URLs[index]
		if err := store.Remove(index); err != nil {
			return err
		}

		if err := store.Save(); err != nil {
			return fmt.Errorf("failed to save store: %w", err)
		}

		cmd.Printf("Removed [%d]: %s\n", index, removed.Remarks)
		return nil
	},
}

func init() {
	vconfigCmd.AddCommand(vconfigRemoveCmd)
}
