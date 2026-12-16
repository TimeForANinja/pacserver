package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/internal"
	"github.com/timeforaninja/pacserver/internal/admin"
	"github.com/timeforaninja/pacserver/internal/storage"
)

var version = "dev"

func main() {
	defer func() {
		if r := recover(); r != nil {
			log.Errorf("fatal startup panic: %v\n%s", r, debug.Stack())
			os.Exit(1)
		}
	}()

	// Define command-line flags
	serveFlag := flag.Bool("serve", false, "Start the PAC server (rolls staging to prod, falls back to prod if staging is invalid)")
	testFlag := flag.Bool("test", false, "Validate the staging data without starting the server")
	testProdFlag := flag.Bool("test-prod", false, "Validate the prod data without starting the server")
	reloadFlag := flag.Bool("reload", false, "Make the running server validate staging and roll it to prod")
	versionFlag := flag.Bool("version", false, "Print version information and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("pacserver version %s\n", version)
		return
	}

	// If no flags are provided, show usage
	if !*serveFlag && !*testFlag && !*testProdFlag && !*reloadFlag {
		fmt.Println("Please specify one of the following flags:")
		flag.PrintDefaults()
		os.Exit(1)
	}

	// Load configuration
	err := internal.LoadConfig("config.yaml")
	if err != nil {
		log.Errorf("Unable to load config.yaml: %v", err)
		os.Exit(1)
	}
	conf := internal.GetConfig()

	switch {
	case *reloadFlag:
		// The running server does the validation; this only reports its verdict.
		if err := admin.TriggerAdminReload(conf.Port, conf.AdminSecret); err != nil {
			log.Errorf("Reload failed, the server keeps serving the previous data: %v", err)
			os.Exit(1)
		}
		log.Info("Reload completed: staging rolled to prod")

	case *testFlag || *testProdFlag:
		// Tests are strict and report every problem, regardless of ignoreMinors.
		// They only read the data and never change prod or a running server.
		conf.IgnoreMinors = false
		label, dir := "staging", conf.StagingDir
		if *testProdFlag {
			label, dir = "prod", conf.ProdDir
		}
		if err := storage.Validate(conf.ToStorageConfig(), dir, label); err != nil {
			log.Errorf("Validation failed: %v", err)
			os.Exit(1)
		}
		log.Infof("The %s data in %s is valid", label, dir)

	case *serveFlag:
		// Logging to file should only be done if we're actually serving;
		// the test / reload commands write to stdout.
		internal.InitEventLogger()
		if err := storage.Startup(conf.ToStorageConfig()); err != nil {
			log.Errorf("Unable to load PAC data: %v", err)
			os.Exit(1)
		}
		internal.LaunchServer()
	}
}
