package orchestrator

import (
	"regexp"
)

type Task struct {
	Title          string           `json:"title"`
	Description    string           `json:"description"`
	Track          string           `json:"track"`
	Base           string           `json:"base"`
	Ref            string           `json:"ref"`
	Models         map[string]Model `json:"models"`
	Mode           string           `json:"mode"`
	Profile        string           `json:"profile,omitempty"`
	Timeout        int              `json:"phase_timeout_seconds,omitempty"`
	EvidencePolicy int              `json:"evidence_policy,omitempty"`
}
type Report struct {
	Status           string    `json:"status"`
	Summary          string    `json:"summary"`
	Steps            []string  `json:"steps,omitempty"`
	Checks           []string  `json:"checks,omitempty"`
	Paths            []string  `json:"paths,omitempty"`
	Findings         []string  `json:"findings,omitempty"`
	ReleaseGates     []string  `json:"release_gates,omitempty"`
	Complexity       string    `json:"complexity,omitempty"`
	ComplexityReason string    `json:"complexity_reason,omitempty"`
	Evidence         *Evidence `json:"evidence,omitempty"`
}
type Entry struct {
	Phase     string `json:"phase"`
	Iteration int    `json:"iteration"`
	Report    Report `json:"report"`
}
type Result struct {
	Status       string   `json:"status"`
	History      []Entry  `json:"history"`
	Summary      string   `json:"summary,omitempty"`
	ReleaseGates []string `json:"release_gates,omitempty"`
}

const automaticRounds = 2
const maximumRounds = 3

type ReworkApproval struct {
	Round        int    `json:"round"`
	AuthorizedAt string `json:"authorized_at"`
	Previous     Result `json:"previous"`
}

var idRE = regexp.MustCompile("^LAB-[0-9a-f]{12}$")
var shaRE = regexp.MustCompile("^([0-9a-f]{40}|[0-9a-f]{64})$")
var phases = []string{"plan", "execute", "review"}
