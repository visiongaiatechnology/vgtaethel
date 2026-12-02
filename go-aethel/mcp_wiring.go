// STATUS: DIAMANT VGT SUPREME
package main

import (
	"context"
	"net/http"
	"time"

	"go-aethel/handlers"
	"go-aethel/mcp"
	"go-aethel/security"
	"go-aethel/skills"
)

func initMCPSubsystem(ctx context.Context, registry *skills.SkillRegistry, router *http.ServeMux) {
	manager := mcp.NewManager(nil, registry)
	handlers.InitMCPManager(manager)
	router.HandleFunc("/v1/mcp/servers", handlers.HandleMCPServers)
	router.HandleFunc("/v1/mcp/servers/sync", handlers.HandleMCPSync)

	go security.ProtectBackgroundTask("mcp.startup_sync", func() {
		syncCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_ = manager.SyncAll(syncCtx)
	})
	go security.ProtectBackgroundWorker("mcp.shutdown_watcher", func() {
		<-ctx.Done()
		manager.Close()
	})
}
