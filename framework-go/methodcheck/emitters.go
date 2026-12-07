package methodcheck

import "sort"

// emitters.go is the AUTHORITATIVE registry of every RuleID the validator can
// actually emit — one entry per rule ID a suite constructs a Finding for. It is
// the executable answer to "does this rule have an emitter?": the coverage matrix
// (DefaultCoverage) binds App-C items to rule IDs, and a platform test asserts
// every AUTOMATED coverage item's RuleID appears here. A coverage entry marked
// automated whose rule was never wired to an emitter (the SYS-5a/b/c phantom that
// motivated this registry) therefore fails the platform's own tests rather than
// silently pretending to be enforced.
//
// DISCIPLINE: when a rule func starts (or stops) emitting a rule ID, update this
// registry in the same change. Grouped by the suite that owns the emitter so the
// mapping stays reviewable.

// EmittedRuleIDs is every rule ID the validator can emit, sorted. It is the exported view of
// emittedRuleIDs: the doctrine registry (method-assets/doctrine) cites methodcheck rules by id and
// its conformance test resolves each citation against this list.
func EmittedRuleIDs() []RuleID {
	set := emittedRuleIDs()
	out := make([]RuleID, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// emittedRuleIDs returns the set of every rule ID the validator emits.
func emittedRuleIDs() map[RuleID]bool {
	ids := []RuleID{
		// ---- Phase-1 design predicates (rules.go) ----
		ruleVolTrace, ruleVolGloss, ruleVolAxis, ruleVolNOB,
		ruleCucCard, ruleUcActDiagram, ruleCucNameUniq, ruleCucActorUniq, ruleCucActorReq, ruleCucActorID,
		ruleUcNodeIDUniq,
		ruleOpcObjRef,
		ruleStdWaive,

		// ---- Architecture / whole-graph (rules_system.go) ----
		ruleSysNoUp, ruleSysNoSide, ruleSysNoSkip,
		ruleSysPubOrig, ruleSysPubDest, ruleSysDontMtoM, ruleSysDontCli,
		ruleSysCardMgr, ruleSysCardRatio, ruleSysCardTotal,
		ruleArchChainCov, ruleSysNameUniq, ruleUseCaseDynamicMissing,
		ruleSystemLayerDegenerate,

		// ---- State-validation twins (rules_statevalidation.go) ----
		ruleSysRAOrphan, ruleSysEncapsulates, ruleSysRelDup, ruleSysClientSurface,
		ruleSysClientOpLabel, ruleSysClientMachineCall,
		ruleUCActPresent, ruleUCGuardLabel, ruleUCVariationRef,
		ruleVolAxisExplicit, ruleStdStatusExplicit, ruleStdFailOpen,
		ruleGlossFourQ, ruleSRIDUnique, ruleOPCTopicCoverage,

		// ---- Dynamic views (rules_dynamic.go) ----
		// DV-PART-EXIST / DV-PART-USED / DV-CHAIN-CONNECTED were RETIRED 2026-07-30
		// (callchain-realization Task 5) — the CC-* family below subsumes all three.
		ruleDVEdgeEnds, ruleDVEdgeInModel, ruleDVSingleMgr,
		ruleDVMode, ruleDVKeyUnique,
		ruleDVStaticCoverage, ruleDVRelCoverage,
		ruleDVPlannedSkipped, ruleDVRelUtilityExempt, ruleCCEdgeRealized,

		// ---- Call-chain correspondence (rules_callchain.go) ----
		ruleCCViewUseCase,
		ruleCCStepNode, ruleCCStepUnique, ruleCCCoverage, ruleCCStepNonempty,
		ruleCCEndpoint, ruleCCActorEdge, ruleCCActorLane, ruleCCTriggerEvent,
		ruleCCPathConnected, ruleCCDecidedBy, ruleCCDecidedByActorStep,

		// ---- Deployment (rules_deployment.go) ----
		ruleDepContainerRef, ruleDepMemberExist, ruleDepProfileSet,
		ruleDepGraphIdentity, ruleDepCoverage, ruleDepNodeWellformed,
		ruleDepContainerUsed, ruleDepMemberExclusive, ruleDepResourcePresent,
		ruleDepPlannedSkipped,
		// rules_deployment_edges.go
		ruleDepKeyUnique, ruleDepEdgeRef, ruleDepEdgeIsolated, ruleDepFrontendPresent, ruleDepEdgeGateway,

		// ---- Appendix-C (rules_appc.go) ----
		ruleAppcDontClientMultiMgr, ruleAppcDontMgrMultiQueue, ruleAppcDontEngineQueue,
		ruleAppcDontRAQueue, ruleAppcDontClientPub, ruleAppcDontEnginePub,
		ruleAppcDontRAPub, ruleAppcDontResourcePub, ruleAppcDontNonMgrSub,
		ruleAppcArchOpen, ruleAppcArchSemiOpen, ruleAppcCardSubMgr,
		ruleAppcSvcSingle, ruleAppcSvcStrive, ruleAppcSvcAvoid12, ruleAppcSvcReject20,

		// ---- Design↔code alignment (align.go) ----
		ruleAlignMissingPkg, ruleAlignExtraPkg, ruleAlignLayerMismate,
		ruleAlignStalePlanned, ruleAlignExternalNonUtility, ruleAlignExternalUnwired,

		// ---- Code↔model conformance (rules_conformance.go) ----
		ruleCodeEdgeNotInModel, ruleModelEdgeNotInCode,

		// ---- Per-component test plans (rules_testplan.go) ----
		ruleTPKey, ruleTPBound, ruleTPStep, ruleTPStepOp, ruleTPArgName, ruleTPArgType,
		ruleTPExpect, ruleTPProbe, ruleTPState, ruleContractOpReached, ruleTPSkip,
		ruleTPHook, ruleTPExpectRequired, ruleTPArgRef, ruleTPArrange, ruleTPActorObserved, ruleTPPrincipal, ruleTPPrincipalResolves,
		ruleContractClientOps, ruleContractLabelOp, ruleClientMachineMirror, ruleContractOpError, // rules_contract_error.go
		ruleContractKeyReserved, // rules_contract_key.go
		ruleTPProbeSelf, ruleTPProbePolling, ruleTPPrincipalDelegation, ruleTPExpectZero, ruleTPNullSatisfied, ruleTPFalsifiable,

		// ---- Use-case I/O kinds (rules_usecase_io.go) ----
		ruleUCIOKinds, ruleUCNoIO, ruleUCStartRedundant,
		ruleContractClient,
	}
	set := make(map[RuleID]bool, len(ids))
	for _, id := range append(append(append(append(ids, uiDesignRuleIDs...), acceptanceRuleIDs...), surfaceRuleIDs...), ucPathRuleIDs...) {
		set[id] = true
	}
	return set
}
