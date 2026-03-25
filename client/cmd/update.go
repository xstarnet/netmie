//go:build !windows && !darwin

package cmd

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
)

const defaultDownloadBaseURL = "https://www.miemie.tech/netmie/release"

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update Netmie to the latest version",
	Long:  "Download the latest binary, replace the current one, and reinstall the service.",
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())
		return runUpdate(cmd)
	},
}

func init() {
	rootCmd.AddCommand(updateCmd)
}

func isUpdateBinary() bool {
	return false
}

func runUpdate(cmd *cobra.Command) error {
	osType := runtime.GOOS
	arch := runtime.GOARCH
	filename := fmt.Sprintf("netbird-%s-%s.gz", osType, arch)
	downloadURL := fmt.Sprintf("%s/%s", defaultDownloadBaseURL, filename)

	cmd.Printf("OS: %s/%s\n", osType, arch)
	cmd.Printf("URL: %s\n", downloadURL)

	// Find current binary path
	execPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to find current binary: %w", err)
	}
	cmd.Printf("Binary: %s\n\n", execPath)

	// Download
	cmd.Println("Downloading...")
	tmpFile, err := downloadGzBinary(downloadURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer os.Remove(tmpFile)

	info, _ := os.Stat(tmpFile)
	cmd.Printf("Downloaded: %.1f MB\n\n", float64(info.Size())/1024/1024)

	// Stop service
	cmd.Println("Stopping service...")
	execCmd(cmd, execPath, "service", "stop")

	// Replace binary
	cmd.Println("Replacing binary...")
	if err := replaceBinary(tmpFile, execPath); err != nil {
		return fmt.Errorf("failed to replace binary: %w", err)
	}
	cmd.Println("Binary replaced")

	// Reinstall service
	cmd.Println("\nReinstalling service...")
	execCmd(cmd, execPath, "service", "uninstall")
	execCmd(cmd, execPath, "service", "install")
	execCmd(cmd, execPath, "service", "start")

	cmd.Println("\nUpdate complete!")
	return nil
}

// downloadGzBinary downloads a .gz file, decompresses it, and returns the temp file path.
func downloadGzBinary(url string) (string, error) {
	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	// Wrap body with progress tracking
	body := io.Reader(resp.Body)
	totalSize := resp.ContentLength
	pr := &downloadProgress{
		total:     totalSize,
		startTime: time.Now(),
	}
	body = io.TeeReader(body, pr)

	gz, err := gzip.NewReader(body)
	if err != nil {
		return "", fmt.Errorf("gzip error: %w", err)
	}
	defer gz.Close()

	tmpFile, err := os.CreateTemp("", "netmie-update-*")
	if err != nil {
		return "", err
	}

	if _, err := io.Copy(tmpFile, gz); err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		return "", err
	}
	tmpFile.Close()

	pr.finish()
	return tmpFile.Name(), nil
}

// downloadProgress tracks and prints download progress to stdout.
type downloadProgress struct {
	total     int64
	written   int64
	startTime time.Time
	lastPrint time.Time
}

func (p *downloadProgress) Write(data []byte) (int, error) {
	n := len(data)
	p.written += int64(n)

	now := time.Now()
	if now.Sub(p.lastPrint) >= 2*time.Second {
		p.lastPrint = now
		p.printProgress(false)
	}
	return n, nil
}

func (p *downloadProgress) finish() {
	p.printProgress(true)
}

func (p *downloadProgress) printProgress(done bool) {
	elapsed := time.Since(p.startTime).Seconds()
	if elapsed < 0.01 {
		return
	}

	speed := float64(p.written) / elapsed
	speedStr := formatBytesF(speed) + "/s"
	writtenStr := formatBytesF(float64(p.written))

	if p.total > 0 {
		pct := float64(p.written) / float64(p.total) * 100
		totalStr := formatBytesF(float64(p.total))
		if done {
			fmt.Printf("\r  %s / %s (100%%) %s\n", totalStr, totalStr, speedStr)
		} else {
			fmt.Printf("\r  %s / %s (%.0f%%) %s", writtenStr, totalStr, pct, speedStr)
		}
	} else {
		if done {
			fmt.Printf("\r  %s %s\n", writtenStr, speedStr)
		} else {
			fmt.Printf("\r  %s %s", writtenStr, speedStr)
		}
	}
}

func formatBytesF(b float64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", b/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", b/float64(1<<10))
	default:
		return fmt.Sprintf("%.0f B", b)
	}
}

// replaceBinary replaces the target binary using rename (atomic, avoids "text file busy").
func replaceBinary(src, dst string) error {
	// Copy to a temp file in the same directory as dst (so rename works across filesystems)
	dir := filepath.Dir(dst)
	tmpFile, err := os.CreateTemp(dir, ".netmie-update-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()

	srcFile, err := os.Open(src)
	if err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return err
	}

	if _, err := io.Copy(tmpFile, srcFile); err != nil {
		srcFile.Close()
		tmpFile.Close()
		os.Remove(tmpPath)
		return err
	}
	srcFile.Close()
	tmpFile.Close()

	if err := os.Chmod(tmpPath, 0755); err != nil {
		os.Remove(tmpPath)
		return err
	}

	// Atomic rename
	if err := os.Rename(tmpPath, dst); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename failed: %w", err)
	}

	return nil
}

// runCmd runs a command and prints output inline.
func execCmd(cmd *cobra.Command, name string, args ...string) {
	c := exec.Command(name, args...)
	c.Stdout = cmd.OutOrStdout()
	c.Stderr = cmd.OutOrStderr()
	if err := c.Run(); err != nil {
		cmd.Printf("  warning: %s %v: %v\n", name, args, err)
	}
}
