// Package main is the entry point for copperline, which writes KiCad
// schematics and boards from a parts list in YAML.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/fd1x/go-cli-app/cli"
	"github.com/fd1x/go-cli-app/config"
	"github.com/fd1x/go-cli-app/logging"

	"github.com/fd1x/copperline/internal/lcsc"
)

// envPrefix: kicad.cli is overridden with COPPERLINE_KICAD_CLI.
const envPrefix = "COPPERLINE"

func setDefaults(v *viper.Viper) {
	v.SetDefault("dir", ".")
	v.SetDefault("kicad.share", "/Applications/KiCad/KiCad.app/Contents/SharedSupport")
	v.SetDefault("kicad.cli", "kicad-cli")
	v.SetDefault("java", "java")
	v.SetDefault("freerouting.passes", 40)
	v.SetDefault("lcsc.url", lcsc.DefaultURL)
	v.SetDefault("lcsc.delay", "500ms")
}

func newRoot(cfg *config.Config) *cobra.Command {
	root := cli.NewRoot("copperline", "Write KiCad schematics and boards from a parts list")
	root.Long = `copperline reads a hardware folder's copperline.yml and one <board>.yml per board,
and writes the KiCad symbol and footprint library, schematics and boards. Boards
are routed with Freerouting; the routes are kept in <board>.ses, so building
again gives the same board.`
	root.PersistentFlags().String("dir", ".", "Hardware folder holding copperline.yml")
	bind(cfg, "dir", root.PersistentFlags().Lookup("dir"))

	root.AddCommand(newBuildCmd(cfg), newLibraryCmd(cfg), newSchematicCmd(cfg), newBoardCmd(cfg), newFootprintCmd(cfg), newPartsCmd(cfg))
	return root
}

// bind ties a flag to a config key, so the flag wins over COPPERLINE_*. It
// fails only on a flag that does not exist, which the root-command test catches.
func bind(cfg *config.Config, key string, f *pflag.Flag) {
	if err := cfg.BindPFlag(key, f); err != nil {
		panic(fmt.Sprintf("bind %s: %v", key, err))
	}
}

func main() {
	logger, err := logging.New(logging.Options{Format: "text", Writer: os.Stderr})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err = newRoot(config.New(envPrefix, setDefaults)).ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
