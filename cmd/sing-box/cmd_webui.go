package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/sagernet/sing-box/experimental/webui"
	"github.com/sagernet/sing-box/log"

	"github.com/spf13/cobra"
)

var (
	webuiListen      string
	webuiSecret      string
	webuiSelector    string
	webuiNoCore      bool
)

var commandWebUI = &cobra.Command{
	Use:   "webui",
	Short: "Run sing-box with embedded Web GUI for managing and switching nodes",
	Run: func(cmd *cobra.Command, args []string) {
		if err := runWebUI(); err != nil {
			log.Fatal(err)
		}
	},
}

func init() {
	commandWebUI.Flags().StringVarP(&webuiListen, "listen", "l", "0.0.0.0:9091", "Web GUI listen address (e.g. 0.0.0.0:9091 or 127.0.0.1:9091)")
	commandWebUI.Flags().StringVar(&webuiSecret, "secret", "", "Optional password/token for Web GUI authentication (or set SING_BOX_WEBUI_SECRET)")
	commandWebUI.Flags().StringVar(&webuiSelector, "selector", "", "Primary selector outbound tag (auto-detected if omitted)")
	commandWebUI.Flags().BoolVar(&webuiNoCore, "no-core", false, "Serve Web GUI only without running the embedded sing-box core")
	mainCommand.AddCommand(commandWebUI)
}

func runWebUI() error {
	secret := webuiSecret
	if secret == "" {
		secret = os.Getenv("SING_BOX_WEBUI_SECRET")
	}

	configPath := "config.json"
	if len(configPaths) > 0 {
		configPath = configPaths[0]
	}

	srv := webui.NewServer(webui.Options{
		Context:       globalCtx,
		ConfigPath:    configPath,
		ListenAddr:    webuiListen,
		Secret:        secret,
		SelectorTag:   webuiSelector,
		NoCore:        webuiNoCore,
		DisableColor:  disableColor,
		NetnsHoldArgs: []string{"/proc/self/exe", commandNetnsHolder.Use},
	})
	if err := srv.Start(); err != nil {
		return err
	}

	osSignals := make(chan os.Signal, 1)
	signal.Notify(osSignals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(osSignals)

	for sig := range osSignals {
		if sig == syscall.SIGHUP {
			log.Info("received SIGHUP, reloading sing-box core...")
			if err := srv.ReloadCore(); err != nil {
				log.Error("reload failed: ", err)
			}
			continue
		}
		break
	}
	return srv.Close()
}
