// STATUS: DIAMANT VGT SUPREME
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"go-aethel/agent"
	"go-aethel/coder"
	"go-aethel/geoint"
	"go-aethel/handlers"
	"go-aethel/intelligence"
	"go-aethel/mailbox"
	"go-aethel/memory"
	"go-aethel/osint"
	"go-aethel/personal"
	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
	"go-aethel/system"
	"go-aethel/voice"
)

// App is the Wails application struct
type App struct {
	ctx        context.Context
	operations *personal.OperationsService
	geoint     *geoint.GeoIntService
	codeMu     sync.Mutex
	codePath   string
}

func NewApp() *App {
	return &App{}
}

// APIRouter holds all API handlers — set up in startup(), used by APIHandler
var APIRouter *http.ServeMux

// APIHandler is used as the assetserver.Handler fallback and HTTP server API handler.
var APIHandler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w = secureResponseWriter{ResponseWriter: w}
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024*1024)
	if APIRouter == nil {
		http.Error(w, `{"error":"starting"}`, http.StatusServiceUnavailable)
		return
	}
	if ServerAuth != nil && ServerAuth.IsAuthRequired() && !isPublicAuthPath(r.URL.Path) {
		if _, ok := ServerAuth.ValidateRequest(r); !ok {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprintf(w, `{"error":"authentication required","auth_required":true,"configured":%t}`, ServerAuth.IsConfigured())
			return
		}
	}
	APIRouter.ServeHTTP(w, r)
})

// startup initialises all AETHEL state and registers API handlers.
// Runs synchronously before the window is shown.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	log.Println("🛡️ VGT AETHEL :: STARTUP")

	memoryStore := memory.NewLocalMemoryStore()
	personalStore := personal.NewPersonalStore("./vgt_workspace/personal")
	operationsStore := personal.NewOperationsStore("./vgt_workspace/personal/operations.enc")
	if err := operationsStore.Load(); err != nil {
		log.Printf("Personal Operations inbox unavailable: %v", err)
	}
	operationsService := personal.NewOperationsService(operationsStore, personalStore)
	operationsService.SetWeatherProvider(func(city string) (string, string, error) {
		snapshot, err := skills.LookupWeather(city)
		if err != nil {
			return "", "", err
		}
		body := fmt.Sprintf("%s · %.1f °C · Wind %.1f km/h\nStand: %s", snapshot.Summary, snapshot.Temperature, snapshot.WindSpeed, snapshot.ObservedAt)
		return "Wetter · " + snapshot.City, body, nil
	})
	a.operations = operationsService
	releaseService := system.NewReleaseService("./vgt_workspace/release")
	registry := skills.NewSkillRegistry()
	providers := provider.NewProviderRegistry()

	gKey, oKey, dsKey, gemKey, claudeKey, mDirs, mounts, permMode := loadConfig()
	uiPrefs, localProviderCfg := loadExtendedConfig()
	provider.ConfigureLocalEndpoints(localProviderCfg.OllamaBaseURL, localProviderCfg.LocalOpenAIBaseURL, localProviderCfg.LocalOpenAIAPIKey)

	guard := security.NewSecurityGuard()
	leases := security.NewLeaseManager("./vgt_workspace/active_leases.json")
	audit := security.NewAuditLogger("./vgt_workspace/security_audit.json")
	policy := security.NewPolicyEngine(guard, leases, audit)
	if permMode != "" {
		policy.SetMode(security.PermissionMode(permMode))
	}
	approvals := security.NewApprovalManager("./vgt_workspace/approval_grants.json")

	// ─── Sherpa-ONNX Offline TTS (PRIMÄR) ───
	sherpaEngine := voice.NewSherpaVoiceEngine("./vgt_workspace/models/sherpa", "./vgt_workspace/audio")
	if err := sherpaEngine.Init(); err != nil {
		log.Printf("⚠️ Sherpa-ONNX Init-Fehler: %v", err)
	} else {
		log.Printf("✅ Sherpa-ONNX: %d Stimmen erkannt", len(sherpaEngine.ListVoices()))
	}

	voiceRegistry := voice.NewVoiceRegistry(sherpaEngine)

	vault, err := security.NewSecretVault("./vgt_workspace/secret_vault.enc", "./vgt_workspace/vault.key")
	if err != nil {
		log.Fatalf("Failed to initialize secret vault: %v", err)
	}
	mailbox.SharedService = mailbox.NewService("./vgt_workspace/mail_account.enc", vault)

	taskEngine := agent.NewTaskEngine("./vgt_workspace/tasks.json")
	_ = taskEngine.Load()
	taskEngine.SetNotificationSink(func(task agent.TaskItem) {
		priority := "normal"
		if task.Status == "failed" || task.Status == "blocked" {
			priority = "high"
		}
		_, _ = operationsStore.Enqueue(personal.OperationNotice{
			Kind: "task_update", Priority: priority, Title: task.Text,
			Body: task.LastReport, Source: "task_engine", RequireAck: task.Status != "done",
			Metadata: map[string]string{"task_id": task.ID, "status": task.Status},
		})
	})
	runEngine := agent.NewRunEngine("./vgt_workspace/agent_runs.json")
	// Plan mode: the durable record of agent-proposed, operator-reviewed plans.
	// The store loads once at startup; a load fault must not take the application
	// down, because every plan operation then fails closed with an explicit error.
	planStore := agent.NewPlanStore(agent.DefaultPlanStorePath())
	if fault := planStore.Fault(); fault != nil {
		log.Printf("[PLAN] Plan-Store nicht verfuegbar (fail closed): %v", fault)
	}
	// Tool-output spill files are convenience copies for the agent; keep the directory
	// bounded at startup (age and count). The durable run state keeps the result.
	if removed, pruneErr := agent.PruneToolOutputSpills(agent.ToolOutputSpillRoot(), agent.ToolOutputSpillMaxAge, agent.ToolOutputSpillMaxFiles); pruneErr != nil {
		log.Printf("[AGENT] Spill-Bereinigung fehlgeschlagen: %v", pruneErr)
	} else if removed > 0 {
		log.Printf("[AGENT] %d alte Tool-Spill-Dateien bereinigt", removed)
	}
	coderManager := coder.NewManager("./vgt_workspace/coder_sessions.sealed")

	// Intelligence + OSINT + GEOINT before InitState (skills/handlers need them)
	osintEngine := osint.NewOSINTEngine("./vgt_workspace/osint_feeds.json")
	shadowService := osint.NewShadowService("./vgt_workspace/shadow_osint.enc")
	geointService := geoint.NewGeoIntService("./vgt_workspace/geoint", "")
	geointService.AttachShadow(shadowService)
	geointService.Start(ctx)
	a.geoint = geointService
	// Sphere is initialised before the tool surface, not on the first HTTP
	// request: the agent's Sphere tools need the same engines the UI reads.
	// A failure is logged and not fatal — the tools then fail closed with an
	// explicit "not available" message, and the HTTP path retries lazily.
	if _, err := handlers.InitSphereServices(security.WorkspaceDir); err != nil {
		log.Printf("[SPHERE] Workspace beim Start nicht verfuegbar: %v", err)
	}
	if err := handlers.StartSphereMaintenance(ctx); err != nil {
		log.Printf("[MAINTENANCE] Start fehlgeschlagen: %v", err)
	}
	// The complete agent tool surface is composed in one testable place:
	// kernel_skills.go. SHADOW becomes reachable from the chat agent with
	// exactly the same boundaries as the SHADOW workspace, and scheduled
	// background work uses the same read-only autonomous capability set as the
	// operator UI.
	registerKernelSkills(registry, kernelSkillDeps{
		memoryStore:     memoryStore,
		personalStore:   personalStore,
		operationsStore: operationsStore,
		shadowService:   shadowService,
		taskEngine:      taskEngine,
		sphereRuntime:   handlers.SphereEngines(),
		planStore:       planStore,
	})
	skills.SetShadowAnalysisRunner(handlers.ShadowAnalyzeOnce)
	sharedIntelBus := intelligence.NewEventBus()
	intelligence.SharedIntelStore = intelligence.NewStore("./vgt_workspace/intel_shared.json", sharedIntelBus)
	geointService.AttachIntelligence(intelligence.SharedIntelStore)
	if err := intelligence.MigrateLegacyIntelligence("./vgt_workspace/intelligence_core.json", intelligence.SharedIntelStore); err != nil {
		log.Printf("[INTELLIGENCE] Legacy migration failed closed: %v", err)
	}
	intelStore := intelligence.NewCanonicalIntelligenceAdapter(intelligence.SharedIntelStore)
	intelStore.ChatEvaluator = func(systemPrompt, userPrompt string) (string, error) {
		msg := map[string]any{"role": "user", "content": userPrompt}
		rawMsg, _ := json.Marshal(msg)
		chatReq := struct {
			ModelID      string            `json:"model_id"`
			Messages     []json.RawMessage `json:"messages"`
			SystemPrompt string            `json:"system_prompt"`
			Temperature  float64           `json:"temperature"`
		}{
			// The background evaluator must never depend on one vendor: it runs
			// with whatever model the operator configured.
			ModelID:      agent.ResolveRuntimeModel("", false, false),
			Messages:     []json.RawMessage{rawMsg},
			SystemPrompt: systemPrompt,
			Temperature:  0.2,
		}
		payload, err := json.Marshal(chatReq)
		if err != nil {
			return "", err
		}
		req := httptest.NewRequest("POST", "/v1/chat", bytes.NewReader(payload))
		recorder := httptest.NewRecorder()
		handlers.HandleChat(recorder, req)
		result := agent.ParseAgentSSE(recorder.Body.String())
		if result.Err != nil {
			return "", result.Err
		}
		return result.Text, nil
	}
	intelStore.StartBackgroundEvaluationWorker()
	intelSources := intelligence.NewIntelligenceSourceRegistry(intelStore)
	intelMonitor := osint.NewGlobalWatchMonitor(intelStore, "./vgt_workspace/global_watch_schedule.json", "./vgt_workspace/intelligence_reports")
	intelMonitor.Start()

	intelligence.SharedIntelStore.StartProactiveLoop(2 * time.Minute)
	if pc := personal.BuildSharedPersonalContext(personalStore); pc.OperatorID != "" || len(pc.Interests) > 0 || len(pc.Goals) > 0 {
		intelligence.SharedIntelStore.SetPersonalContext(pc)
	}
	osint.RegisterAllConnectors()
	osint.StartWebsiteMonitorScheduler(ctx, intelligence.SharedIntelStore)

	osintEngine.SetRefreshHook(func(events []intelligence.OSINTEvent) {
		for _, ev := range events {
			// Preserve hazard source labels so Live Globe can classify earthquakes / volcanoes.
			srcID := "rss-" + strings.ReplaceAll(ev.Source, " ", "_")
			srcLower := strings.ToLower(ev.Source + " " + ev.Title + " " + ev.Summary)
			switch {
			case strings.Contains(srcLower, "usgs") || strings.Contains(srcLower, "[earthquake]"):
				srcID = "usgs-earthquakes"
			case strings.Contains(srcLower, "eonet") || strings.Contains(srcLower, "[volcano"):
				srcID = "nasa-eonet-volcano"
			}
			obs := intelligence.Observation{
				ID: "obs-" + ev.ID, SourceID: srcID,
				RawText: ev.Title + " " + ev.Summary, ObservedAt: ev.Timestamp,
				Latitude: ev.Lat, Longitude: ev.Lon, Domain: string(ev.Domain),
				OriginalURL: ev.SourceURL, FinalURL: ev.URL, PublishedAt: ev.Timestamp,
				FetchedAt: time.Now().UTC(), MIMEType: "application/feed+json", ParserVersion: "osint-event-v2",
			}
			intelligence.SharedIntelStore.IngestObservation(obs)
		}
	})
	osintEngine.Start()

	state = &AppState{
		apiKey: gKey, openaiAPIKey: oKey, deepseekAPIKey: dsKey, geminiAPIKey: gemKey, claudeAPIKey: claudeKey,
		ollamaBaseURL: localProviderCfg.OllamaBaseURL, localOpenAIBaseURL: localProviderCfg.LocalOpenAIBaseURL, localOpenAIAPIKey: localProviderCfg.LocalOpenAIAPIKey,
		preferences: uiPrefs, mountedDirs: mDirs, mounts: mounts,
		guard: guard, leases: leases, audit: audit, policy: policy, approvals: approvals,
		skills: registry, providers: providers, memory: memoryStore, voice: voiceRegistry, vault: vault,
		tasks: taskEngine, runs: runEngine, personal: personalStore, release: releaseService,
		osint: osintEngine, intel: intelStore, intelSources: intelSources, intelMonitor: intelMonitor,
	}

	// Dependency injection into packages (after all services exist)
	security.InitState(state.MountAllows, func() string {
		root, _ := handlers.CurrentCodeWorkspaceRoot()
		return root
	})
	skills.InitState(state.intelSources, state.personal, state.intelMonitor, state.intel, state.osint, state.GetMounts, state.AddMount, state.MountAllows, handlers.RecordFileChange)
	agent.InitState(state.runs, state.policy, state.skills, state.providers, state.audit, state.GetAPIKey, state)
	osint.InitState(state.osint)
	personal.InitState(state.personal, state.GetAPIKey, state.GetOpenAIKey, state.GetDeepSeekKey, state.GetGeminiKey, state.GetClaudeKey)
	voice.InitState(state.GetAPIKey)
	handlers.InitState(
		state.guard, state.leases, state.audit, state.policy, state.approvals,
		state.skills, state.providers, state.memory, state.voice, state.vault,
		state.tasks, state.runs, state.personal, state.release, state.osint,
		state.intel, state.intelSources, state.intelMonitor,
		state.GetAPIKey, state.GetOpenAIKey, state.GetDeepSeekKey, state.GetGeminiKey, state.GetClaudeKey,
		state.saveConfig, state.GetMountedDirs, state.GetMounts,
	)
	handlers.InitOperations(operationsStore)
	handlers.InitWorkspacePreferences(state.GetPreferences, state.SavePreferences, state.GetLocalProviders, state.SaveLocalProviders)
	// The operator plan-review API reads the same store the plan_propose skill
	// writes; one instance, one location (AGENTS.md rule 5).
	handlers.InitPlanMode(planStore)
	handlers.InitCoderManager(coderManager)
	handlers.InitCodeProjectHooks(
		func(p string) error { return state.AddMount(p, security.MountWrite, 24*time.Hour) },
		func(p string) { _ = state.RemoveMount(p, security.MountWrite) },
	)
	handlers.InitShadowService(shadowService)
	handlers.InitGeoInt(geointService)
	skills.SetGeoIntService(geointService)
	// Agent chat loop reuses HTTP chat handler without importing handlers (avoids cycle).
	agent.ChatHandler = handlers.HandleChat

	state.tasks.Start()
	operationsService.Start()
	// Seed sentinel home from Personal Core so emergency popups only fire for the operator location.
	if profile, err := personalStore.LoadProfile(); err == nil {
		agent.SharedSentinel.SetLocation(profile.LocationCity, profile.LocationCountry)
	}
	agent.SharedSentinel.Start()

	// Install operator drop-in Earth basemap (1.jpg → frontend/assets/earth_day.jpg) if needed
	handlers.EnsureEarthTextureOnDisk()

	// Wire all API handlers — done before the window shows
	APIRouter = http.NewServeMux()
	registerAuthRoutes(APIRouter)
	APIRouter.HandleFunc("/health", handlers.HandleHealth)
	APIRouter.HandleFunc("/v1/assets/earth-texture", handlers.HandleEarthTexture)
	APIRouter.HandleFunc("/assets/earth_day.jpg", handlers.HandleEarthTexture)
	APIRouter.HandleFunc("/v1/intelligence/", handlers.HandleIntelligence)
	APIRouter.HandleFunc("/v1/setup", handlers.HandleSetup)
	APIRouter.HandleFunc("/v1/models", handlers.HandleModels)
	APIRouter.HandleFunc("/v1/providers/health", handlers.HandleProviderHealth)
	APIRouter.HandleFunc("/v1/diagnostics/export", handlers.HandleDiagnosticsExport)
	APIRouter.HandleFunc("/v1/release/info", handlers.HandleReleaseInfo)
	APIRouter.HandleFunc("/v1/release/preferences", handlers.HandleReleasePreferences)
	APIRouter.HandleFunc("/v1/release/check", handlers.HandleReleaseCheck)
	APIRouter.HandleFunc("/v1/chat", handlers.HandleChat)
	APIRouter.HandleFunc("/v1/chat/runs", handlers.HandleChatAgentRuns)
	APIRouter.HandleFunc("/v1/code/workspace/project", handlers.HandleCodeWorkspaceProject)
	APIRouter.HandleFunc("/v1/code/workspace/tree", handlers.HandleCodeWorkspaceTree)
	APIRouter.HandleFunc("/v1/code/workspace/file", handlers.HandleCodeWorkspaceFile)
	APIRouter.HandleFunc("/v1/coder/sessions", handlers.HandleCoderSessions)
	APIRouter.HandleFunc("/v1/coder/sessions/", handlers.HandleCoderSessionPath)
	APIRouter.HandleFunc("/v1/chat/checklist", handlers.HandleChecklist)
	APIRouter.HandleFunc("/v1/tools/execute", handlers.HandleToolExecute)
	// Plan-Mode-Review: operator endpoints for agent-proposed plans. They sit
	// behind the same global server auth gate as every other /v1 path.
	APIRouter.HandleFunc("/v1/agent/plans", handlers.HandleAgentPlans)
	APIRouter.HandleFunc("/v1/agent/plan", handlers.HandleAgentPlan)
	APIRouter.HandleFunc("/v1/agent/plan/approve", handlers.HandleAgentPlanApprove)
	APIRouter.HandleFunc("/v1/agent/plan/reject", handlers.HandleAgentPlanReject)
	APIRouter.HandleFunc("/browser/screenshot.png", handlers.HandleBrowserScreenshot)
	APIRouter.HandleFunc("/v1/audio/speech", handlers.HandleAudioSpeech)
	APIRouter.HandleFunc("/v1/audio/voices", handlers.HandleAudioVoices)
	APIRouter.HandleFunc("/v1/audio/transcribe", handlers.HandleAudioTranscribe)
	APIRouter.HandleFunc("/v1/kernel/logs", handlers.HandleKernelLogs)
	APIRouter.HandleFunc("/v1/chat/history", handlers.HandleChatHistory)
	APIRouter.HandleFunc("/v1/chat/sessions", handlers.HandleChatSessions)
	APIRouter.HandleFunc("/v1/chat/sessions/load", handlers.HandleChatSessionsLoad)
	APIRouter.HandleFunc("/v1/chat/sessions/save", handlers.HandleChatSessionsSave)
	APIRouter.HandleFunc("/v1/chat/sessions/delete", handlers.HandleChatSessionsDelete)
	APIRouter.HandleFunc("/v1/kernel/tasks/", handlers.HandleKernelTasksPath)
	APIRouter.HandleFunc("/v1/runs", handlers.HandleRuns)
	APIRouter.HandleFunc("/v1/runs/", handlers.HandleRunsPath)
	APIRouter.HandleFunc("/v1/artifacts", handlers.HandleArtifacts)
	APIRouter.HandleFunc("/v1/security/leases", handlers.HandleSecurityLeases)
	APIRouter.HandleFunc("/v1/security/audit", handlers.HandleSecurityAudit)
	APIRouter.HandleFunc("/v1/security/status", handlers.HandleSecurityStatus)
	APIRouter.HandleFunc("/v1/security/mode", handlers.HandleSecurityMode)
	APIRouter.HandleFunc("/v1/memory", handlers.HandleMemory)
	APIRouter.HandleFunc("/v1/memory/explain", handlers.HandleMemoryExplain)
	APIRouter.HandleFunc("/v1/memory/export", handlers.HandleMemoryExport)
	APIRouter.HandleFunc("/v1/memory/search", handlers.HandleMemorySearch)
	APIRouter.HandleFunc("/v1/audio/health", handlers.HandleAudioHealth)
	APIRouter.HandleFunc("/v1/audio/test", handlers.HandleAudioTest)
	APIRouter.HandleFunc("/v1/sentinel/alerts", agent.HandleSentinelAlerts)
	APIRouter.HandleFunc("/v1/space/weather", handlers.HandleSpaceWeather)
	APIRouter.HandleFunc("/v1/space/sdo_image", handlers.HandleSdoImageProxy)
	APIRouter.HandleFunc("/v1/space/analysis", handlers.HandleSpaceAnalysis)
	APIRouter.HandleFunc("/v1/viewport/screenshot", handlers.HandleViewportScreenshot)
	APIRouter.HandleFunc("/v1/viewport/status", handlers.HandleViewportStatus)
	APIRouter.HandleFunc("/v1/weather", handlers.HandleWeather)
	APIRouter.HandleFunc("/v1/markets", handlers.HandleMarketQuotes)
	APIRouter.HandleFunc("/v1/sphere/document", handlers.HandleSphereDocument)
	APIRouter.HandleFunc("/v1/sphere/workspace", handlers.HandleSphereWorkspace)
	APIRouter.HandleFunc("/v1/sphere/state", handlers.HandleSphereState)
	APIRouter.HandleFunc("/v1/sphere/objects", handlers.HandleSphereObjects)
	APIRouter.HandleFunc("/v1/sphere/context", handlers.HandleSphereContext)
	APIRouter.HandleFunc("/v1/sphere/send_to", handlers.HandleSphereSendTo)
	APIRouter.HandleFunc("/v1/sphere/search", handlers.HandleSphereSearch)
	APIRouter.HandleFunc("/v1/sphere/notes", handlers.HandleSphereNotes)
	APIRouter.HandleFunc("/v1/sphere/relations", handlers.HandleSphereRelations)
	APIRouter.HandleFunc("/v1/sphere/attachments", handlers.HandleSphereAttachments)
	APIRouter.HandleFunc("/v1/sphere/dashboard", handlers.HandleSphereDashboard)
	APIRouter.HandleFunc("/v1/sphere/dashboard/manifest", handlers.HandleSphereDashboardManifest)
	APIRouter.HandleFunc("/v1/sphere/dashboard/layout", handlers.HandleSphereDashboardLayout)
	APIRouter.HandleFunc("/v1/sphere/dashboard/stream", handlers.HandleSphereDashboardStream)
	APIRouter.HandleFunc("/v1/sphere/trips", handlers.HandleSphereTrips)
	APIRouter.HandleFunc("/v1/sphere/trips/impact", handlers.HandleSphereTripImpact)
	APIRouter.HandleFunc("/v1/sphere/documents", handlers.HandleSphereDocuments)
	APIRouter.HandleFunc("/v1/sphere/documents/export", handlers.HandleSphereDocumentExport)
	APIRouter.HandleFunc("/v1/sphere/documents/versions", handlers.HandleSphereDocumentVersions)
	APIRouter.HandleFunc("/v1/sphere/documents/restore_version", handlers.HandleSphereDocumentRestoreVersion)
	APIRouter.HandleFunc("/v1/sphere/documents/propose_change", handlers.HandleSphereDocumentProposeChange)
	APIRouter.HandleFunc("/v1/sphere/documents/apply_change", handlers.HandleSphereDocumentApplyChange)
	APIRouter.HandleFunc("/v1/sphere/plans", handlers.HandleSpherePlans)
	APIRouter.HandleFunc("/v1/sphere/plans/task", handlers.HandleSpherePlanTask)
	APIRouter.HandleFunc("/v1/sphere/research", handlers.HandleSphereResearch)
	APIRouter.HandleFunc("/v1/sphere/research/clips", handlers.HandleSphereResearchClips)
	APIRouter.HandleFunc("/v1/sphere/research/briefing", handlers.HandleSphereResearchBriefing)
	APIRouter.HandleFunc("/v1/sphere/browser/tabs", handlers.HandleSphereBrowserTabs)
	APIRouter.HandleFunc("/v1/sphere/browser/action", handlers.HandleSphereBrowserTabAction)
	APIRouter.HandleFunc("/v1/sphere/browser/screenshot", handlers.HandleSphereBrowserScreenshot)
	APIRouter.HandleFunc("/v1/sphere/browser/view", handlers.HandleSphereBrowserView)
	APIRouter.HandleFunc("/v1/sphere/kernel", handlers.HandleSphereKernel)
	APIRouter.HandleFunc("/v1/sphere/commands", handlers.HandleSphereCommands)
	APIRouter.HandleFunc("/v1/sphere/events", handlers.HandleSphereEvents)
	APIRouter.HandleFunc("/v1/secrets", handlers.HandleSecrets)
	APIRouter.HandleFunc("/v1/settings", handlers.HandleSettings)
	APIRouter.HandleFunc("/v1/settings/preferences", handlers.HandleSettingsPreferences)
	APIRouter.HandleFunc("/v1/settings/local-providers", handlers.HandleLocalProviderSettings)
	APIRouter.HandleFunc("/v1/settings/reset", handlers.HandleSettingsReset)
	APIRouter.HandleFunc("/v1/settings/costs", handlers.HandleCosts)
	APIRouter.HandleFunc("/v1/settings/personas", handlers.HandlePersonas)
	APIRouter.HandleFunc("/v1/personal/status", handlers.HandlePersonalStatus)
	APIRouter.HandleFunc("/v1/personal/config", handlers.HandlePersonalConfig)
	APIRouter.HandleFunc("/v1/personal/profile", handlers.HandlePersonalProfile)
	APIRouter.HandleFunc("/v1/personal/memories", handlers.HandlePersonalMemories)
	APIRouter.HandleFunc("/v1/personal/setup/questions", handlers.HandlePersonalSetupQuestions)
	APIRouter.HandleFunc("/v1/personal/setup", handlers.HandlePersonalSetup)
	APIRouter.HandleFunc("/v1/personal/learn", handlers.HandlePersonalLearn)
	APIRouter.HandleFunc("/v1/personal/operations", handlers.HandlePersonalOperations)
	APIRouter.HandleFunc("/v1/osint/feeds", handlers.HandleOSINTFeeds)
	APIRouter.HandleFunc("/v1/osint/briefing", handlers.HandleOSINTBriefing)
	APIRouter.HandleFunc("/v1/osint/article", handlers.HandleOSINTArticleReader)
	APIRouter.HandleFunc("/v1/osint/collectors", handlers.HandleOSINTCollectors)
	APIRouter.HandleFunc("/v1/shadow/", handlers.HandleShadow)
	// Additive read surface: structured filters, pagination, dossier provenance and
	// the derived-state cache live in their own handler file and never touch the
	// write/analysis routes above.
	handlers.RegisterShadowQueryRoutes(APIRouter)
	APIRouter.HandleFunc("/v1/mail/config", handlers.HandleMailConfig)
	APIRouter.HandleFunc("/v1/mail/test", handlers.HandleMailTest)
	APIRouter.HandleFunc("/v1/mail/folders", handlers.HandleMailFolders)
	APIRouter.HandleFunc("/v1/mail/messages", handlers.HandleMailMessages)
	APIRouter.HandleFunc("/v1/mail/message", handlers.HandleMailMessage)
	APIRouter.HandleFunc("/v1/mail/attachments", handlers.HandleMailAttachments)
	APIRouter.HandleFunc("/v1/mail/action", handlers.HandleMailAction)
	APIRouter.HandleFunc("/v1/mail/policies", handlers.HandleMailPolicies)
	APIRouter.HandleFunc("/v1/mail/calendar", handlers.HandleMailCalendar)
	APIRouter.HandleFunc("/v1/geoint/entities", handlers.HandleGeoIntEntities)
	APIRouter.HandleFunc("/v1/geoint/relations", handlers.HandleGeoIntRelations)
	APIRouter.HandleFunc("/v1/geoint/contacts", handlers.HandleGeoIntContacts)
	APIRouter.HandleFunc("/v1/geoint/aircraft", handlers.HandleGeoIntAircraft)
	APIRouter.HandleFunc("/v1/geoint/satellites", handlers.HandleGeoIntSatellites)
	APIRouter.HandleFunc("/v1/geoint/vessels", handlers.HandleGeoIntVessels)
	APIRouter.HandleFunc("/v1/geoint/cctv", handlers.HandleGeoIntCCTV)
	APIRouter.HandleFunc("/v1/geoint/cctv/frame", handlers.HandleGeoIntCCTVFrame)
	APIRouter.HandleFunc("/v1/geoint/hazards", handlers.HandleGeoIntHazards)
	APIRouter.HandleFunc("/v1/geoint/correlations", handlers.HandleGeoIntCorrelations)
	APIRouter.HandleFunc("/v1/geoint/status", handlers.HandleGeoIntStatus)
	APIRouter.HandleFunc("/v1/geoint/tiles/", handlers.HandleGeoIntTileProxy)
	initMCPSubsystem(ctx, registry, APIRouter)

	log.Println("✅ VGT AETHEL :: API-ROUTER BEREIT")

	// SHADOW collection rotates bounded sources; AI analysis triggers at 40-60 pending items.
	go security.ProtectBackgroundWorker("shadow.autonomy_loop", func() {
		collect := func() {
			security.ProtectBackgroundTask("shadow.autonomy_cycle", func() {
				if enabled, _ := shadowService.Autonomy(); !enabled {
					return
				}
				if _, err := shadowService.Collect(ctx, 8); err != nil {
					log.Printf("[SHADOW] collection: %v", err)
				}
				if shadowService.Status().PendingItems >= osint.ShadowBatchMin {
					if err := handlers.RunShadowAutoAnalysis(); err != nil {
						log.Printf("[SHADOW] analysis: %v", err)
					}
				}
			})
		}
		collect()
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				collect()
			}
		}
	})
	if dsKey != "" {
		agent.WarmupDeepSeekCache(dsKey)
	}
}

// domReady is called when the frontend DOM is loaded — no navigation needed
func (a *App) domReady(ctx context.Context) {
	log.Println("🌐 VGT AETHEL :: DOM BEREIT")
}

// beforeClose is called when the user closes the window. Return false to terminate the process.
func (a *App) beforeClose(ctx context.Context) bool {
	log.Println("🔴 VGT AETHEL :: USER CLOSED WINDOW - TERMINATING PROCESS")
	return false
}
