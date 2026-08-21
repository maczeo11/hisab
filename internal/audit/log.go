package audit

import "time"

type Entry struct {
	EntityID    string `json:"entity_id"`
	Action      string `json:"action"`
	Actor       string `json:"actor"`
	BeforeState any    `json:"before_state"`
	AfterState  any    `json:"after_state"`
	Timestamp   time.Time `json:"timestamp"`
}
