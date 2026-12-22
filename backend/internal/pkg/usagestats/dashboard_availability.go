package usagestats

import "encoding/json"

// DashboardVerifiedTotals covers a contiguous set of published, closed days.
// Both dates are inclusive in Timezone. It never replaces the all-time fields.
type DashboardVerifiedTotals struct {
	StartDate         string  `json:"start_date"`
	EndDate           string  `json:"end_date"`
	Timezone          string  `json:"timezone"`
	AcceptedDate      string  `json:"accepted_date,omitempty"` // Boundary day explicitly based on surviving logs.
	TotalRequests     int64   `json:"total_requests"`
	TotalTokens       int64   `json:"total_tokens"`
	TotalCost         float64 `json:"total_cost"`
	TotalActualCost   float64 `json:"total_actual_cost"`
	TotalAccountCost  float64 `json:"total_account_cost"`
	AverageDurationMs float64 `json:"average_duration_ms"`
}

// Each flag describes completeness, independently of aggregation freshness.
// Strict responses hide unverified values. Local responses include stored rows
// while retaining these same verification flags.
type DashboardUsageAvailability struct {
	Total       bool              `json:"total"`
	Today       bool              `json:"today"`
	Hourly      bool              `json:"hourly"`
	Performance bool              `json:"performance"`
	Reasons     map[string]string `json:"reasons,omitempty"`
}

func (s DashboardStats) MarshalJSON() ([]byte, error) {
	type plain DashboardStats
	data, err := json.Marshal(plain(s))
	if err != nil || s.UsageAvailability == nil || s.UsageBasis == "local" {
		return data, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	clear := func(available bool, names ...string) {
		if !available {
			for _, name := range names {
				fields[name] = json.RawMessage("null")
			}
		}
	}
	a := s.UsageAvailability
	clear(a.Total, "total_requests", "total_input_tokens", "total_output_tokens", "total_cache_creation_tokens", "total_cache_read_tokens", "total_tokens", "total_cost", "total_actual_cost", "total_account_cost", "average_duration_ms")
	clear(a.Today, "today_requests", "today_input_tokens", "today_output_tokens", "today_cache_creation_tokens", "today_cache_read_tokens", "today_tokens", "today_cost", "today_actual_cost", "today_account_cost", "active_users")
	clear(a.Hourly, "hourly_active_users")
	clear(a.Performance, "rpm", "tpm")
	return json.Marshal(fields)
}
