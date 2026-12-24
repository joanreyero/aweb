package main

import (
	"testing"

	"github.com/awebai/aw/aweb/internal/grantapps"
	"github.com/awebai/aw/aweb/internal/olderclient"
)

// The records in a home that a client decodes with unknown members refused.
func TestAnOlderClientReadsTheRecordsOfAHome(t *testing.T) {
	for file, record := range map[string]any{
		"seat-create.json":                 guardedCreateRecord{},
		"admissions/BINDING.json":          admissionRecord{},
		"admissions/hosted/BINDING.json":   hostedAcceptDisk{},
		"app-approvals.json":               appApprovalCatalog{},
		"grants/GRANT/app-tools.json":      grantapps.Snapshot{},
		"grants/permanent-runs/RUN.json":   permanentRunIntent{},
		"hosted-join/INVITATION/join.json": hostedJoinContext{},
	} {
		olderclient.CheckKeys(t, file, record)
	}
}
