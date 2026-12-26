package doctor

import (
	"context"
	"fmt"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func checkDeliveryFailures(dataDir string) Check {
	const id = "durable_deliveries"
	api, err := client.New(dataDir)
	if err != nil {
		return errorCheck(id, "cannot inspect durable deliveries: "+err.Error(), "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := api.CheckDeliveryFailures(ctx)
	if err != nil {
		return errorCheck(id, "cannot inspect durable deliveries: "+err.Error(), "")
	}
	return deliveryFailureCheck(result)
}

func deliveryFailureCheck(result protocol.DeliveryFailuresCheckOutput) Check {
	const id = "durable_deliveries"
	var check Check
	switch {
	case result.Dependency + result.Transient > 0:
		check = errorCheck(id, fmt.Sprintf("recorded pending delivery failures: %d dependencies, %d transient; %d permanent rejections", result.Dependency, result.Transient, result.Permanent), "")
	case result.Permanent > 0:
		check = warningCheck(id, fmt.Sprintf("recorded permanent delivery rejections: %d; no recorded pending failures", result.Permanent), "")
	default:
		check = okCheck(id, "no recorded durable delivery failures", "")
	}
	check.DeliveryFailures = &result
	// No generic Fix: existing controller and execution-binding diagnostics
	// authorize specific repairs. A delivery record itself never does.
	return check
}
