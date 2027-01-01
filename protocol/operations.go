package protocol

// OperationKind defines the delivery and idempotency semantics of a public
// Mnemo operation. All mutating RPC operations are durable commands. Events
// retain their own durable event stream and event identity.
type OperationKind string

const (
	KindQuery   OperationKind = "query"
	KindCommand OperationKind = "command"
	KindEvent   OperationKind = "event"
)

// OperationSpec is a copyable description of an operation in mnemo/1.
// It is not a controller action name or an authorization grant.
type OperationSpec struct {
	Name            Operation
	Kind            OperationKind
	RequiresPayload bool
}

// The list is the complete externally supported mnemo/1 operation inventory
// approved in ADR-0006. Its dispatch coverage is verified by contract tests.
const (
	OperationHealth Operation = "health"
	OperationLimitsGet Operation = "limits.get"
	OperationExtensionSchemaList Operation = "extension.schema.list"
	OperationObservationCreate Operation = "observation.create"
	OperationObservationGet Operation = "observation.get"
	OperationObservationSearch Operation = "observation.search"
	OperationObservationList Operation = "observation.list"
	OperationObservationUpdate Operation = "observation.update"
	OperationObservationDelete Operation = "observation.delete"
	OperationObservationTimeline Operation = "observation.timeline"
	OperationContextBuild Operation = "context.build"
	OperationSessionResolve Operation = "session.resolve"
	OperationSessionWrite Operation = "session.write"
	OperationSessionClose Operation = "session.close"
	OperationSessionMCPInstancesList Operation = "session.mcp_instances.list"
	OperationDeliveryFailuresCheck Operation = "delivery.failures.check"
	OperationExecutionBindingsCheck Operation = "execution.bindings.check"
	OperationExecutionBindingsRepair Operation = "execution.bindings.repair"
	OperationSessionExists Operation = "session.exists"
	OperationSessionObservationCount Operation = "session.observation_count"
	OperationSessionProjectObservationCount Operation = "session.project_observation_count"
	OperationPromptCreate Operation = "prompt.create"
	OperationCapturePassive Operation = "capture.passive"
	OperationTagList Operation = "tag.list"
	OperationTagStats Operation = "tag.stats"
	OperationTagRelated Operation = "tag.related"
	OperationTagMerge Operation = "tag.merge"
	OperationMemoryReview Operation = "memory.review"
	OperationMemoryMarkReviewed Operation = "memory.mark_reviewed"
	OperationMemoryMarkStale Operation = "memory.mark_stale"
	OperationMemorySupersede Operation = "memory.supersede"
	OperationMemoryConsolidationPlan Operation = "memory.consolidation.plan"
	OperationMemoryConsolidate Operation = "memory.consolidate"
	OperationProjectList Operation = "project.list"
	OperationProjectOwnershipCheck Operation = "project.ownership.check"
	OperationProjectMergePlan Operation = "project.merge.plan"
	OperationProjectMerge Operation = "project.merge"
	OperationProjectRenamePlan Operation = "project.rename.plan"
	OperationProjectRename Operation = "project.rename"
	OperationProjectPrunePlan Operation = "project.prune.plan"
	OperationProjectPrune Operation = "project.prune"
	OperationProjectIdentityMigrate Operation = "project.identity.migrate"
	OperationStatsGet Operation = "stats.get"
	OperationArchiveExport Operation = "archive.export"
	OperationArchiveImport Operation = "archive.import"
	OperationEventPublish Operation = "event.publish"
)

var operationCatalog = [...]OperationSpec{
	{Name: OperationHealth, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationLimitsGet, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationExtensionSchemaList, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationObservationCreate, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationObservationGet, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationObservationSearch, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationObservationList, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationObservationUpdate, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationObservationDelete, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationObservationTimeline, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationContextBuild, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationSessionResolve, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationSessionWrite, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationSessionClose, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationSessionMCPInstancesList, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationDeliveryFailuresCheck, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationExecutionBindingsCheck, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationExecutionBindingsRepair, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationSessionExists, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationSessionObservationCount, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationSessionProjectObservationCount, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationPromptCreate, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationCapturePassive, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationTagList, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationTagStats, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationTagRelated, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationTagMerge, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationMemoryReview, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationMemoryMarkReviewed, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationMemoryMarkStale, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationMemorySupersede, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationMemoryConsolidationPlan, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationMemoryConsolidate, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationProjectList, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationProjectOwnershipCheck, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationProjectMergePlan, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationProjectMerge, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationProjectRenamePlan, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationProjectRename, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationProjectPrunePlan, Kind: KindQuery, RequiresPayload: true},
	{Name: OperationProjectPrune, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationProjectIdentityMigrate, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationStatsGet, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationArchiveExport, Kind: KindQuery, RequiresPayload: false},
	{Name: OperationArchiveImport, Kind: KindCommand, RequiresPayload: true},
	{Name: OperationEventPublish, Kind: KindEvent, RequiresPayload: true},
}

// Operations returns the published operation catalog as an independent slice.
func Operations() []OperationSpec {
	return append([]OperationSpec(nil), operationCatalog[:]...)
}

// Spec returns the normative kind and input requirements of an operation.
func (o Operation) Spec() (OperationSpec, bool) {
	for _, spec := range operationCatalog {
		if spec.Name == o {
			return spec, true
		}
	}
	return OperationSpec{}, false
}
