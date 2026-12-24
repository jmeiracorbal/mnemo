package doctor

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
)

func checkExecutionBindings(dataDir, agent string) Check {
	const id = "execution_bindings"
	api, err := client.New(dataDir)
	if err != nil {
		return errorCheck(id, "cannot inspect execution bindings: "+err.Error(), "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := api.CheckExecutionBindings(ctx)
	if err != nil {
		return errorCheck(id, "cannot inspect execution bindings: "+err.Error(), "")
	}
	if len(result.Problems) == 0 {
		return okCheck(id, "execution bindings are consistent", "")
	}
	repairable := 0
	details := make(map[string]string, len(result.Problems)+2)
	for _, problem := range result.Problems {
		if problem.RepairSessionID != "" && !problem.OrphanSession {
			repairable++
		}
		details["binding."+problem.ProjectID+"/"+problem.ExecutionKey] = problem.SessionID+": "+problem.Reason
	}
	details["repairable"] = strconv.Itoa(repairable)
	details["unresolved"] = strconv.Itoa(len(result.Problems)-repairable)
	check := errorCheck(id, fmt.Sprintf("inconsistent execution bindings: %d (%d repairable, %d require investigation)", len(result.Problems), repairable, len(result.Problems)-repairable), "")
	check.Details = details
	check.ExecutionBindings = result.Problems
	check.Fix = controllerHealthFix(agent)
	return check
}
