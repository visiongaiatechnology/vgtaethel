// STATUS: DIAMANT VGT SUPREME
package main

// KERNEL SKILL COMPOSITION
//
// This is the single place where the agent's tool surface is assembled. It is
// deliberately separated from startup so it can be verified without booting the
// application: the composition is exactly the contract the model sees, and a
// tool that is listed in agent.RuntimeCapabilities but never registered here is
// invisible to the agent, while a tool that is registered without a
// security.SecurityGuard mapping silently falls through to the default allow
// path.
//
// `kernel_composition_test.go` asserts both directions of that contract.

import (
	"go-aethel/agent"
	"go-aethel/handlers"
	"go-aethel/memory"
	"go-aethel/osint"
	"go-aethel/personal"
	"go-aethel/skills"
	"go-aethel/system"
)

// kernelSkillDeps carries the stateful stores a few skills need. Every field may
// be nil: a skill that needs a store fails closed at execution time with an
// explicit message, which is preferable to refusing to compose the tool surface.
type kernelSkillDeps struct {
	memoryStore     *memory.LocalMemoryStore
	personalStore   *personal.PersonalStore
	operationsStore *personal.OperationsStore
	shadowService   *osint.ShadowService
	taskEngine      *agent.TaskEngine
	sphereRuntime   *handlers.SphereRuntime
	// planStore is the durable plan-mode record. A nil store makes plan_propose
	// fail closed at execution time; the composition itself must still succeed.
	planStore *agent.PlanStore
}

// registerKernelSkills registers every tool the runtime can execute.
func registerKernelSkills(registry *skills.SkillRegistry, deps kernelSkillDeps) {
	// ── Host and workspace ───────────────────────────────────────────
	registry.Register(&skills.ExecuteCommandSkill{})
	registry.Register(&skills.ReadFileSkill{})
	registry.Register(&skills.WriteFileSkill{})
	registry.Register(&skills.ReplaceFileContentSkill{})
	registry.Register(&system.RestoreSnapshotSkill{Store: system.DefaultFileSnapshots})
	registry.Register(&skills.ListDirSkill{})
	registry.Register(&skills.MountFolderSkill{})
	registry.Register(&skills.CodeCartographySkill{})

	// ── Tasks, memory, knowledge ─────────────────────────────────────
	registry.Register(&skills.SetChecklistSkill{})
	registry.Register(&skills.UpdateChecklistSkill{})
	registry.Register(&agent.TaskListScheduledSkill{Engine: deps.taskEngine})
	registry.Register(&agent.TaskScheduleSkill{Engine: deps.taskEngine})
	registry.Register(&skills.MemorySaveSkill{Store: deps.memoryStore})
	registry.Register(&skills.MemoryRecallSkill{Store: deps.memoryStore})
	registry.Register(&skills.PersonalMemorySaveSkill{Store: deps.personalStore})
	registry.Register(&skills.PersonalMemoryRecallSkill{Store: deps.personalStore})
	registry.Register(&skills.PersonalOperationsSkill{Store: deps.personalStore, Inbox: deps.operationsStore})

	// ── Web, data and media ──────────────────────────────────────────
	// The browser skills drive a real UI and are for pages that need one. The fetch
	// skills read public documents over HTTP without a browser, which is what most
	// URL work actually needs — cheaper, faster, and with a URL jail instead of a
	// rendered page. Both exist because neither covers the other.
	registry.Register(&skills.WebBrowserSkill{})
	registry.Register(&skills.WebFetchSkill{})
	registry.Register(&skills.WebResearchSkill{})
	registry.Register(&skills.WeatherSkill{})
	registry.Register(&skills.MarketSkill{})
	registry.Register(&skills.MediaControlSkill{})
	registry.Register(&skills.YouTubeControlSkill{})
	registry.Register(&skills.VisionContextSkill{})

	// ── Host GUI (approval-gated) ────────────────────────────────────
	registry.Register(&skills.GUIControlSkill{})
	registry.Register(&skills.GUIWindowControlSkill{})

	// ── Sphere workspace apps ────────────────────────────────────────
	// The Sphere tools act on the same persisted store the Sphere UI reads. They
	// were registered with nil engines, so trip/plan/research/document writes
	// reported success without persisting anything; the runtime comes from the
	// one initialisation the HTTP handlers also use (handlers.SphereEngines).
	sphere := deps.sphereRuntime
	registry.Register(&skills.SphereWriteDocumentSkill{Engine: sphere.DocumentEngine()})
	registry.Register(&skills.SphereProposeDocumentChangeSkill{DocEngine: sphere.DocumentEngine()})
	registry.Register(&skills.SphereManageTripSkill{TravelEngine: sphere.TravelEngine()})
	registry.Register(&skills.SphereManagePlanSkill{PlannerEngine: sphere.PlannerEngine()})
	registry.Register(&skills.SphereResearchCaptureSkill{ResearchEngine: sphere.ResearchEngine()})
	registry.Register(&skills.SphereSendToSkill{Service: sphere.SendToService()})
	// The relations layer is reachable from the agent: one narrow write tool (provenance is
	// forced to "agent") and one bounded read tool.
	registry.Register(&skills.SphereLinkObjectsSkill{Engine: sphere.RelationsEngine()})
	registry.Register(&skills.SphereListRelationsSkill{Engine: sphere.RelationsEngine()})
	// Read-only store search: the audit found no way for the agent to find an object it had
	// created. Metadata projection only; see skills_sphere_search.go.
	registry.Register(&skills.SphereSearchObjectsSkill{Store: sphere.Store()})
	// Attaching a workspace file is the copy half of SPH-035; the path jail is the read half.
	registry.Register(&skills.SphereAttachFileSkill{Engine: sphere.AttachmentsEngine()})
	registry.Register(&skills.SphereListAttachmentsSkill{Engine: sphere.AttachmentsEngine()})
	// The Sphere market overview was fully implemented but never composed, so
	// every profile that advertised it selected a tool that did not exist.
	registry.Register(&skills.SphereMarketOverviewSkill{})

	// ── Unified intelligence and Global Watch ────────────────────────
	registry.Register(&skills.IntelligenceStatusSkill{})
	registry.Register(&skills.GlobalWatchNexusContextSkill{})
	registry.Register(&skills.GlobalWatchNaturalHazardsContextSkill{})
	registry.Register(&skills.GlobalWatchScheduleBriefingSkill{})
	registry.Register(&skills.GlobalWatchFocusSkill{})
	registry.Register(&skills.GlobalWatchFocusRegionSkill{})
	registry.Register(&skills.GlobalWatchTimeWindowSkill{})
	registry.Register(&skills.GlobalWatchOpenReportSkill{})
	registry.Register(&skills.GlobalWatchObserveSkill{})
	registry.Register(&skills.GlobalWatchToggleLayerSkill{})
	registry.Register(&skills.IntelligenceProposeObservationSkill{})
	registry.Register(&skills.IntelligenceAddEntitySkill{})
	registry.Register(&skills.IntelligenceLinkEntitiesSkill{})
	registry.Register(&skills.IntelligenceCollectSkill{})
	registry.Register(&skills.IntelligenceCreateCaseSkill{})
	registry.Register(&skills.IntelligenceCreateWatchlistSkill{})
	registry.Register(&skills.IntelligenceCreateAlertRuleSkill{})
	registry.Register(&skills.IntelligenceRegionStatusSkill{})
	registry.Register(&skills.IntelligenceRegionCompareSkill{})
	registry.Register(&skills.IntelligenceExplainScoreSkill{})
	registry.Register(&skills.IntelligenceGenerateBriefSkill{})
	registry.Register(&skills.IntelligenceSourceHealthSkill{})
	registry.Register(&skills.IntelligenceGlobalStatusSkill{})
	registry.Register(&skills.IntelligenceRecentChangesSkill{})
	registry.Register(&skills.IntelligenceMarketSummarySkill{})
	registry.Register(&skills.IntelligenceInfrastructureSummarySkill{})
	registry.Register(&skills.IntelligenceConflictSummarySkill{})
	registry.Register(&skills.IntelligenceCyberSummarySkill{})
	registry.Register(&skills.IntelligenceSyncPersonalSkill{})
	registry.Register(&skills.IntelligencePersonalImpactSkill{})
	registry.Register(&skills.IntelligenceConnectorFetchSkill{})
	registry.Register(&skills.IntelligenceIdentityStatusSkill{})
	registry.Register(&skills.IntelligenceSetAssessmentStatusSkill{})
	registry.Register(&skills.IntelligenceRequestReIDSkill{})
	registry.Register(&skills.IntelligenceApproveReIDSkill{})

	// ── OSINT case work ──────────────────────────────────────────────
	registry.Register(&skills.OSINTAddCustomFeedSkill{})
	registry.Register(&skills.OSINTSetBriefingPromptSkill{})
	registry.Register(&skills.OSINTCaseCreateSkill{})
	registry.Register(&skills.OSINTEvidenceCaptureSkill{})
	registry.Register(&skills.OSINTEntityProposeSkill{})
	registry.Register(&skills.OSINTRelationProposeSkill{})
	registry.Register(&skills.OSINTTimelineGenerateSkill{})
	registry.Register(&skills.OSINTReportGenerateSkill{})

	// ── SHADOW OSINT ─────────────────────────────────────────────────
	// A nil *osint.ShadowService assigned to an interface field produces a non-nil
	// interface holding a nil pointer, so the skill's `s.Service == nil` guard does
	// not fire and the first method call dereferences nil. Convert only when the
	// concrete service exists, so the interface is genuinely nil and the guard works.
	var shadowIntel skills.ShadowIntelSource
	var shadowCollector skills.ShadowCollector
	if deps.shadowService != nil {
		shadowIntel = deps.shadowService
		shadowCollector = deps.shadowService
	}
	registry.Register(&skills.ShadowReadSkill{Service: shadowIntel})
	registry.Register(&skills.ShadowCollectSkill{Service: shadowCollector})
	registry.Register(&skills.ShadowAnalyzeSkill{})

	// ── GEOINT ───────────────────────────────────────────────────────
	registry.Register(&skills.GeoContactsNearestSkill{})
	registry.Register(&skills.GeoFocusSkill{})
	registry.Register(&skills.GeoTrackSkill{})
	registry.Register(&skills.GeoLayerEnableSkill{})
	registry.Register(&skills.GeoCorrelateSkill{})
	registry.Register(&skills.GeoCCTVLookupSkill{})

	// ── Mail ─────────────────────────────────────────────────────────
	registry.Register(&skills.MailListMessagesSkill{})
	registry.Register(&skills.MailSendMessageSkill{})
	registry.Register(&skills.MailReadMessageSkill{})
	registry.Register(&skills.MailManageSkill{})

	// ── Aethel self-control ──────────────────────────────────────────
	// Reviewed planning (plan mode): the proposal is approval-gated by the policy
	// engine (Moderate) and becomes a durable record the operator approves or
	// rejects in the Plan-Review surface.
	registry.Register(&agent.PlanProposeSkill{Store: deps.planStore})

	registry.Register(&skills.NavigateUISkill{})
	registry.Register(&skills.ExternalAgentHandoffSkill{})
	// Delegation is executed by the run engine; the skill carries the schema.
	registry.Register(&agent.DelegateObjectiveSkill{})
}
