package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/netbirdio/netbird/client/internal/v2ray"
)

var geoUpdateCmd = &cobra.Command{
	Use:   "geo-update",
	Short: "Update V2Ray geo data (geoip.dat + geosite.dat)",
	Long: `Force download the latest geoip.dat and geosite.dat files.
These files are used for routing rules (e.g., China IPs/domains → direct).
Data source: Loyalsoldier/v2ray-rules-dat (updated daily).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())

		manager := v2ray.NewGeoDataManager(v2ray.GeoDataConfig{})

		// Show current status
		if last := manager.LastUpdated(); !last.IsZero() {
			cmd.Printf("Last updated: %s\n", last.Format("2006-01-02 15:04:05"))
		} else {
			cmd.Println("Geo data not found locally")
		}

		cmd.Println("Downloading latest geo data...")
		if err := manager.ForceUpdate(); err != nil {
			return fmt.Errorf("failed to update geo data: %w", err)
		}

		cmd.Printf("✓ Geo data updated successfully\n")
		cmd.Printf("  Directory: %s\n", manager.GetDataDir())
		return nil
	},
}

var geoStatusCmd = &cobra.Command{
	Use:   "geo-status",
	Short: "Show V2Ray geo data status",
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())

		manager := v2ray.NewGeoDataManager(v2ray.GeoDataConfig{})

		cmd.Printf("Data directory: %s\n", manager.GetDataDir())

		if manager.IsAvailable() {
			cmd.Println("Status: available")
			if last := manager.LastUpdated(); !last.IsZero() {
				cmd.Printf("Last updated: %s\n", last.Format("2006-01-02 15:04:05"))
			}
		} else {
			cmd.Println("Status: not downloaded")
			cmd.Println("Run 'netmie geo-update' to download")
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(geoUpdateCmd)
	rootCmd.AddCommand(geoStatusCmd)
}
