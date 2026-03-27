package cmd

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

var vconfigPortCmd = &cobra.Command{
	Use:   "port <index> <port>",
	Short: "Set inbound proxy port for a URL",
	Long:  "Set the inbound HTTP proxy port override for a saved URL entry.",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())

		index, err := strconv.Atoi(args[0])
		if err != nil {
			return fmt.Errorf("invalid index: %s", args[0])
		}

		port, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("invalid port: %s", args[1])
		}

		store, err := loadVConfigStore()
		if err != nil {
			return fmt.Errorf("failed to load store: %w", err)
		}

		if err := store.SetEntryPort(index, port); err != nil {
			return err
		}

		if err := store.Save(); err != nil {
			return fmt.Errorf("failed to save store: %w", err)
		}

		cmd.Printf("[%d] Port set to %d\n", index, port)
		if index == store.ActiveIndex {
			cmd.Println("Change will take effect on next vup")
		}

		return nil
	},
}

func init() {
	vconfigCmd.AddCommand(vconfigPortCmd)
}
