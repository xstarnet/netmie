package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/netbirdio/netbird/client/internal/v2ray"
)

var (
	vconfigAddNode    int
	vconfigAddAllNode bool
	vconfigAddHost    string
	vconfigAddPort    int
	vconfigAddName    string
)

var vconfigAddCmd = &cobra.Command{
	Use:   "add <url>",
	Short: "Add a proxy URL",
	Long: `Add a proxy URL to the configuration list.

Supported URL formats:
  Share URL:        vless://uuid@server:443?security=reality&...
  Subscription URL: https://subscribe.example.com/sub
  Encrypted API:    https://api.example.com/v2ray/config

For subscription URLs, use --node to select a specific node or --all for balancer.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())
		rawURL := args[0]

		store, err := loadVConfigStore()
		if err != nil {
			return fmt.Errorf("failed to load store: %w", err)
		}

		// Override host/port if provided
		if cmd.Flags().Changed("host") {
			store.Host = vconfigAddHost
		}
		if cmd.Flags().Changed("port") {
			store.Port = vconfigAddPort
		}

		// Detect URL type
		urlType := v2ray.DetectURLType(rawURL)

		// Extract remarks
		remarks := vconfigAddName
		if remarks == "" {
			remarks = v2ray.ExtractRemarks(rawURL, urlType)
		}

		// Add to store
		idx := store.Add(rawURL, urlType, remarks, vconfigAddNode, vconfigAddAllNode)
		cmd.Printf("[%d] Added: %s\n", idx, remarks)

		// Generate config and apply
		entry := store.GetActive()
		if entry == nil {
			return store.Save()
		}

		port, portErr := effectiveEntryPort(store, store.ActiveIndex)
		if portErr != nil {
			_ = store.Save()
			return portErr
		}
		fullConfig, err := generateConfigFromEntry(cmd, entry, store.Host, port)
		if err != nil {
			// Save store even if config generation fails
			_ = store.Save()
			return fmt.Errorf("failed to generate config: %w", err)
		}

		// Update entry type in store if it was corrected during generation
		store.URLs[store.ActiveIndex].Type = entry.Type

		if err := applyConfig(cmd, fullConfig, store.RouteMode); err != nil {
			_ = store.Save()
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
	vconfigCmd.AddCommand(vconfigAddCmd)
	vconfigAddCmd.Flags().IntVar(&vconfigAddNode, "node", 0, "Node index for subscription (0-based)")
	vconfigAddCmd.Flags().BoolVar(&vconfigAddAllNode, "all", false, "Use all subscription nodes with balancer")
	vconfigAddCmd.Flags().StringVar(&vconfigAddHost, "host", "127.0.0.1", "Inbound listen host")
	vconfigAddCmd.Flags().IntVar(&vconfigAddPort, "port", 10808, "Inbound HTTP proxy port")
	vconfigAddCmd.Flags().StringVar(&vconfigAddName, "name", "", "Custom display name for this URL")
}
