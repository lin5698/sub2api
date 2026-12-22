//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveOldBalanceUsesCommittedQuantizedDeduction(t *testing.T) {
	newBalance := 9.99992187
	p := &postUsageBillingParams{Cost: &CostBreakdown{ActualCost: 0.000078125}}
	got, _ := resolveBalanceTransition(p, &UsageBillingApplyResult{NewBalance: &newBalance})
	require.GreaterOrEqual(t, got, 10.0, "quantized deduction crossed the threshold from exactly 10")
}
