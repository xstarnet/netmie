package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/netbirdio/netbird/client/internal/v2ray"
)

var vconfigGeoCmd = &cobra.Command{
	Use:   "geo",
	Short: "Manage geo data (geoip/geosite)",
}

var vconfigGeoUpdateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update geo data (geoip.dat + geosite.dat)",
	Long: `Force download the latest geoip.dat and geosite.dat files.
These files are used for routing rules (e.g., China IPs/domains -> direct).
Data source: Loyalsoldier/v2ray-rules-dat (updated daily).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())
		return runGeoUpdate(cmd)
	},
}

// runGeoUpdate is shared between 'netmie geo-update' and 'netmie vconfig geo update'.
func runGeoUpdate(cmd *cobra.Command) error {
	manager := v2ray.NewGeoDataManager(v2ray.GeoDataConfig{})

	if last := manager.LastUpdated(); !last.IsZero() {
		cmd.Printf("Last updated: %s\n", last.Format("2006-01-02 15:04:05"))
	} else {
		cmd.Println("Geo data not found locally")
	}

	cmd.Println("Downloading latest geo data...")
	if err := manager.ForceUpdate(); err != nil {
		return fmt.Errorf("failed to update geo data: %w", err)
	}

	cmd.Printf("Geo data updated successfully\n")
	cmd.Printf("  Directory: %s\n", manager.GetDataDir())
	return nil
}

func init() {
	vconfigCmd.AddCommand(vconfigGeoCmd)
	vconfigGeoCmd.AddCommand(vconfigGeoUpdateCmd)
}
