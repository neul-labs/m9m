package scheduler

import (
	"encoding/json"

	"github.com/neul-labs/m9m/internal/ids"
)

// generateScheduleID generates a unique schedule ID
func generateScheduleID() string {
	return ids.New("sched")
}

// generateExecutionID generates a unique execution ID
func generateExecutionID() string {
	return ids.New("exec")
}

// ToJSON converts schedule config to JSON
func (c *ScheduleConfig) ToJSON() ([]byte, error) {
	return json.Marshal(c)
}

// FromJSON creates schedule config from JSON
func (c *ScheduleConfig) FromJSON(data []byte) error {
	return json.Unmarshal(data, c)
}
