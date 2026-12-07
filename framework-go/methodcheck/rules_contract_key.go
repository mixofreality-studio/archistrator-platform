package methodcheck

// AcceptancePlanKey is the key the acceptance plan answers to wherever a plan is named by key: its plan
// form (testplan.Form dispatches it), its check and its write gate. No contract may take it
// (CONTRACT-KEY-RESERVED), so a plan key names one plan.
const AcceptancePlanKey = "acceptance"

// ruleContractKeyReserved: no serviceContracts key is AcceptancePlanKey.
const ruleContractKeyReserved RuleID = "CONTRACT-KEY-RESERVED"

// contractKeyReservedFindings is CONTRACT-KEY-RESERVED (Error): a contract filed under the acceptance
// plan's key. Its plan and the acceptance plan would answer to one key, so the plan form, the plan check
// and the plan write gate could not tell them apart.
func contractKeyReservedFindings(p Project) ([]Finding, error) {
	if _, taken := p.ServiceContracts[AcceptancePlanKey]; !taken {
		return nil, nil
	}
	return []Finding{errorFinding(ruleContractKeyReserved, loc(0, "serviceContracts."+AcceptancePlanKey),
		"serviceContracts key %q is reserved: the acceptance plan answers to it wherever a plan is named by key (its form, its check, its write gate); file the contract under another key",
		AcceptancePlanKey)}, nil
}
