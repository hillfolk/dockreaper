package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/hillfolk/dockreaper/app/config"
)

var (
	configOut   string
	configForce bool
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage dockreaper YAML configuration files",
}

var configInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Generate a starter dockreaper.yaml configuration file",
	RunE: func(_ *cobra.Command, _ []string) error {
		if !configForce {
			if _, err := os.Stat(configOut); err == nil {
				return fmt.Errorf("config file %q already exists (use --force to overwrite)", configOut)
			}
		}
		if err := os.WriteFile(configOut, []byte(config.DefaultExampleYAML()), 0o600); err != nil {
			return fmt.Errorf("write config %q: %w", configOut, err)
		}
		fmt.Fprintf(os.Stdout, "wrote %s\n", configOut)
		return nil
	},
}

var configValidateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Load and validate a dockreaper configuration file",
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := loadConfig(cmd, nil)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stdout, "config valid (docker_host=%s, interval=%s, dry_run=%v)\n",
			cfg.DockerHost, cfg.Interval, cfg.DryRun,
		)
		return nil
	},
}

func init() {
	configInitCmd.Flags().StringVarP(&configOut, "output", "o", "dockreaper.yaml", "output file path")
	configInitCmd.Flags().BoolVar(&configForce, "force", false, "overwrite existing output file")

	configCmd.AddCommand(configInitCmd, configValidateCmd)
	rootCmd.AddCommand(configCmd)
}
