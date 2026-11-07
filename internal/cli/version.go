package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"

	"github.com/spf13/cobra"
)

func newVersionCmd(version, commit, date string) *cobra.Command {
	return skipPrepare(&cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Long: `Print the build version, commit, build date, Go version and platform.

Use -o json for machine-readable output.`,
		Example: "  soit version\n  soit version -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := map[string]string{
				"version":  version,
				"commit":   commit,
				"built":    date,
				"go":       runtime.Version(),
				"platform": runtime.GOOS + "/" + runtime.GOARCH,
			}
			if output, _ := cmd.Flags().GetString("output"); output == "json" {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(info)
			}
			fmt.Printf("soit %s\n", version)
			fmt.Printf("commit:   %s\n", commit)
			fmt.Printf("built:    %s\n", date)
			fmt.Printf("go:       %s\n", runtime.Version())
			fmt.Printf("platform: %s/%s\n", runtime.GOOS, runtime.GOARCH)
			return nil
		},
	})
}
