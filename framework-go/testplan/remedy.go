package testplan

// Remedy is one change that would clear a finding. Remedies are typed by the owner of the finding
// (SPEC §5.10, A6): a plan finding offers only PlanRemedy variants, so a plan agent is never asked to
// change a contract. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type Remedy interface{ remedy() }

// PlanRemedy is the sub-sum of Remedy a finding owned by the plan may offer: FillHole and PickOption.
//
//sumtype:decl
type PlanRemedy interface {
	Remedy
	planRemedy()
}

// FillHole is the plan remedy "fill this hole (subject to Constraint)".
type FillHole struct {
	Hole       HoleID
	Constraint string
}

// PickOption is the plan remedy "pick one of these options for this hole".
type PickOption struct {
	Hole    HoleID
	Options []OptionID
}

// AmendContract is the detailed-design remedy "change this contract op".
type AmendContract struct {
	Contract, Op string
	Change       ContractChange
}

// AmendView is the architecture remedy "change this node of the use case's dynamic view".
type AmendView struct {
	UseCase, Node string
	Change        ViewChange
}

// AmendUseCase is the use-case remedy "change this node of the use case".
type AmendUseCase struct {
	UseCase, Node string
	Change        UseCaseChange
}

// PlatformGap is the platform remedy: the harness lacks Capability.
type PlatformGap struct{ Capability string }

func (FillHole) remedy()      {}
func (PickOption) remedy()    {}
func (AmendContract) remedy() {}
func (AmendView) remedy()     {}
func (AmendUseCase) remedy()  {}
func (PlatformGap) remedy()   {}

func (FillHole) planRemedy()   {}
func (PickOption) planRemedy() {}

// ContractChange is a change to a contract that clears a design (∃) finding.
//
//sumtype:decl
type ContractChange interface{ contractChange() }

// AddReadOp adds a non-blocking read over this state and draws its call where the finding's op is drawn:
// an op no view calls is CONTRACT-OP-REACHED's. AddMintOp and AddWriterOp draw theirs too (ApplyRemedy).
type AddReadOp struct{ Over string }

// MarkNonBlocking marks the existing read non-blocking.
type MarkNonBlocking struct{}

// AddMintOp adds an op that creates this id definition.
type AddMintOp struct{ Def string }

// AddWriterOp adds an op that writes this state.
type AddWriterOp struct{ Over string }

// WidenResult widens the result: the answer must be able to differ between branches.
type WidenResult struct{}

// WidenParam widens a parameter whose schema admits no value.
type WidenParam struct{ Param string }

// AddEntryRoute gives a browser surface's UI design (its frontend's detailed design) a screen with a route
// a test can enter at and observe replies on: a route, and an element the page shows when the design has
// none: a status element named "Outcome of the last operation", whose stated meaning (in the design's
// content) is the server's answer to the user's last operation, so the frontend binds it to that answer.
// A browser step states no outcome of its own, so this is also how a browser op becomes killable (a
// navigate to the route, then that element's text: killGesture). Whether such an observation of an
// element the gesture does not touch can hold under the null too stays ESCALATED to the founder (6.3
// review, ownState in disc_ui.go).
type AddEntryRoute struct{}

// MarkReadOnly flags Op readOnly: it is a read the contract declares as a write (a SPEC §5.10 erratum:
// a read declared as a write owes an effect nothing can observe, and adding a read would not help).
type MarkReadOnly struct{ Op string }

func (AddReadOp) contractChange()       {}
func (MarkNonBlocking) contractChange() {}
func (AddMintOp) contractChange()       {}
func (AddWriterOp) contractChange()     {}
func (WidenResult) contractChange()     {}
func (WidenParam) contractChange()      {}
func (AddEntryRoute) contractChange()   {}
func (MarkReadOnly) contractChange()    {}

// ViewChange is a change to a use case's dynamic view.
//
//sumtype:decl
type ViewChange interface{ viewChange() }

// DrawRead draws a non-blocking read of this state into component Into (the component the finding is
// about, in the same layer): a view node can draw calls into several components, so the remedy names it.
// Into a Manager it draws the read's chain through the leaf holding the state, and it declares the read on
// every contracted component it draws it into (ApplyRemedy).
type DrawRead struct{ Into, Over string }

// Relabel relabels the drawn call (its scenario provenance, "<useCase>/<node>/<index>") so that it names
// Op. A finding offers one Relabel per operation the callee's contract declares, as alternatives, ranked
// (relabelRemedies): ops whose name matches a name the label leads with (normalized, or by leading word:
// ShowList → ShowAll), then ops whose access matches what the drawn chain classifies that name as, then
// ops the use case draws into the callee at no call, then the rest. A prose label (no op name) is never
// read (gate 7), so its order rests on the drawing alone and is only an existence proof: tooling must not
// auto-apply it, and the finding stays the architecture's to decide. A callee with no contract is offered
// the name the label leads with, else the ops other calls draw into it, else the placeholder "Operation",
// the same existence proof; with the placeholder the finding asks for the op this call invokes.
type Relabel struct{ Call, Op string }

// DrawWriter draws a call into component Into that writes this state in the same layer.
type DrawWriter struct{ Into, Over string }

// DrawActorAct draws the node's act from Actor (one of the use case's actors), when the node's lane names
// no actor: the node's calls from a caller that is neither a component nor an actor are redrawn from
// Actor; failing those, Actor's call is drawn into the Client whose call opens the node's chain.
type DrawActorAct struct{ Actor string }

func (DrawRead) viewChange()     {}
func (Relabel) viewChange()      {}
func (DrawWriter) viewChange()   {}
func (DrawActorAct) viewChange() {}

// UseCaseChange is a change to a use case.
//
//sumtype:decl
type UseCaseChange interface{ useCaseChange() }

// LinkActor links the actor to the node, and draws the node's act from it as DrawActorAct does when no
// call at the node touches it.
type LinkActor struct{ Actor string }

// DeclareActor declares Actor (with Role) as an actor of the use case, of kind "system" (an external party,
// owed no door and no outcome of its own: UC-ACTOR-UNSERVED), as the node's lane by Role: a system actor is
// never linked (UC-SYSTEM-ACTOR). It serves the sender of an event whose lane names no actor of the use case
// (a webhook's caller).
type DeclareActor struct{ Actor, Role string }

func (LinkActor) useCaseChange()    {}
func (DeclareActor) useCaseChange() {}
