package main

import (
	"log"
	_ "ras-runner/internal/actions/extract/hdf"
	_ "ras-runner/internal/actions/link"
	_ "ras-runner/internal/actions/run"
	_ "ras-runner/internal/actions/utils"

	"ras-runner/internal/actions"

	"github.com/usace-cloud-compute/cc-go-sdk"
)

func main() {
	actions.InitLogger()
	pm, err := cc.InitPluginManager()
	if err != nil {
		log.Fatalf("unable to initialize the CC plugin manager: %s\n", err)
	}
	err = pm.RunActions()
	if err != nil {
		log.Fatalf("Error running actions: %s\n", err)
	}
	log.Println("Finished")
}
