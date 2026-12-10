package model

import "time"

type ActionAuditQuery struct {
	Cluster   string
	Namespace string
	Kind      string
	Workload  string
	From      time.Time
	To        time.Time
	Limit     int
}

type ActionAudit struct {
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Actor     string    `json:"actor"`
	Provider  string    `json:"provider"`
	Action    string    `json:"action"`
	Cluster   string    `json:"cluster"`
	Namespace string    `json:"namespace"`
	Kind      string    `json:"kind"`
	Workload  string    `json:"workload"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	Before    string    `json:"before,omitempty"`
	After     string    `json:"after,omitempty"`
}
